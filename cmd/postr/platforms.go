package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/nkapila6/postr/internal/linkedin"
)

func cmdLI(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: postr li orgs|delete")
	}
	sub, args := args[0], args[1:]

	// org features prefer the Community Management login when there is one
	open := func() (*linkedin.Client, error) {
		if c, err := liClient("linkedin-org"); err == nil {
			return c, nil
		}
		return liClient("linkedin")
	}

	switch sub {
	case "orgs":
		c, err := open()
		if err != nil {
			return err
		}
		orgs, err := c.Orgs(ctx)
		if err != nil {
			return err
		}
		if len(orgs) == 0 {
			fmt.Println("no company pages found for this login")
			return nil
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ORG\tROLE\tSTATE\tUSE IN SPEC")
		for _, o := range orgs {
			id := strings.TrimPrefix(o.Org, "urn:li:organization:")
			fmt.Fprintf(w, "%s\t%s\t%s\t\"as\": \"org:%s\"\n", o.Org, o.Role, o.State, id)
		}
		return w.Flush()

	case "delete":
		fs := flag.NewFlagSet("li delete", flag.ExitOnError)
		yes := fs.Bool("yes", false, "skip confirmation")
		pos := parse(fs, args)
		if err := need(pos, 1, "postr li delete POST_URN [--yes]"); err != nil {
			return err
		}
		if !*yes && !confirm("Delete LinkedIn post "+pos[0]+"?") {
			return errors.New("cancelled")
		}
		c, err := open()
		if err != nil {
			return err
		}
		return c.Delete(ctx, pos[0])
	}
	return fmt.Errorf("unknown li command %q", sub)
}
