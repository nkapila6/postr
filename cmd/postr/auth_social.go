package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/oauth"
)

// authLinkedIn logs in and pins the account to one author: you, or one company page.
// Pages need the Community Management app (--org), whose credentials are separate.
func authLinkedIn(ctx context.Context, account string, org bool, page string) error {
	if strings.ContainsAny(account, " /") {
		return fmt.Errorf("account names are short ids like me or luxtron, not %q", account)
	}
	if account == "" {
		account = "me"
		if org {
			return errors.New("name the page account, e.g. postr auth linkedin --org --account luxtron")
		}
	}
	var id, secret string
	if org {
		id = config.Env("", "POSTR_LINKEDIN_ORG_CLIENT_ID", "POSTR_LINKEDIN_CLIENT_ID")
		secret = config.Env("", "POSTR_LINKEDIN_ORG_CLIENT_SECRET", "POSTR_LINKEDIN_CLIENT_SECRET")
	} else {
		id = os.Getenv("POSTR_LINKEDIN_CLIENT_ID")
		secret = os.Getenv("POSTR_LINKEDIN_CLIENT_SECRET")
	}
	if (id == "" || secret == "") && isTTY() {
		// ask rather than make people export a secret into their shell history;
		// both end up in the Keychain with the token, so this is a one-time thing
		fmt.Fprintln(os.Stderr, "From your LinkedIn app's Auth tab:")
		if id == "" {
			id = ask("Client ID", "")
		}
		if secret == "" {
			fmt.Fprint(os.Stderr, "Primary Client Secret (hidden): ")
			stty("-echo")
			line, _ := stdin.ReadString('\n')
			stty("echo")
			fmt.Fprintln(os.Stderr)
			secret = strings.TrimSpace(line)
		}
	}
	if id == "" || secret == "" {
		which := "POSTR_LINKEDIN_CLIENT_ID and POSTR_LINKEDIN_CLIENT_SECRET"
		if org {
			which = "POSTR_LINKEDIN_ORG_CLIENT_ID and POSTR_LINKEDIN_ORG_CLIENT_SECRET"
		}
		return fmt.Errorf("no client id/secret: run this in a terminal to be asked, or set %s", which)
	}
	tok, err := oauth.Login(ctx, linkedin.Provider(org), id, secret)
	if err != nil {
		return err
	}
	path, err := config.Path(linkedin.ProfileName(account) + ".json")
	if err != nil {
		return err
	}
	if err := oauth.Save(path, tok); err != nil {
		return err
	}
	src, err := oauth.NewSource(path)
	if err != nil {
		return err
	}
	c := linkedin.New(src)

	if !org {
		urn, name, err := linkedin.MeWithName(ctx, src)
		if err != nil {
			return fmt.Errorf("logged in, but couldn't read your profile: %w", err)
		}
		tok.Subject, tok.Label = urn, name
	} else {
		orgURN, err := choosePage(ctx, c, page)
		if err != nil {
			return err
		}
		tok.Subject, tok.Label = orgURN, orgURN
		if name, err := c.OrgName(ctx, orgURN); err == nil {
			tok.Label = name
		}
	}
	if err := oauth.Save(path, tok); err != nil {
		return err
	}
	fmt.Printf("%s -> %s\n", account, tok.Label)
	fmt.Printf("expires %s; LinkedIn gives no refresh token, so run this again before then\n",
		tok.Expiry.Format("Mon Jan 02 2006"))
	return nil
}

func choosePage(ctx context.Context, c *linkedin.Client, page string) (string, error) {
	roles, err := c.Orgs(ctx)
	if err != nil {
		return "", fmt.Errorf("couldn't list your pages (is Community Management approved on this app?): %w", err)
	}
	var pages []string
	for _, r := range roles {
		if r.State == "APPROVED" && (r.Role == "ADMINISTRATOR" || r.Role == "CONTENT_ADMIN" || r.Role == "DIRECT_SPONSORED_CONTENT_POSTER") {
			pages = append(pages, r.Org)
		}
	}
	if page != "" {
		want := "urn:li:organization:" + strings.TrimPrefix(page, "urn:li:organization:")
		for _, p := range pages {
			if p == want {
				return p, nil
			}
		}
		return "", fmt.Errorf("you don't have a posting role on %s", want)
	}
	switch len(pages) {
	case 0:
		return "", errors.New("this login can't post to any company page (needs admin or content admin)")
	case 1:
		return pages[0], nil
	}
	labels := make([]string, len(pages))
	for i, p := range pages {
		labels[i] = p
		if n, err := c.OrgName(ctx, p); err == nil {
			labels[i] = n + "  " + p
		}
	}
	i := pick("Which page should this account post to?", labels)
	if i < 0 {
		return "", errors.New("no page picked")
	}
	return pages[i], nil
}

// expiringSoon lists LinkedIn accounts that will need a fresh login within d.
func expiringSoon(d time.Duration) []string {
	accs, _ := linkedin.Accounts()
	var out []string
	for _, a := range accs {
		if !a.Expires.IsZero() && time.Until(a.Expires) < d {
			out = append(out, fmt.Sprintf("linkedin %s (%s) expires %s", a.Name, a.Label, a.Expires.Format("Jan 02")))
		}
	}
	return out
}
