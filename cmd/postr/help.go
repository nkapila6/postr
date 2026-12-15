package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
)

// The usage text is the one list of commands. postr help --json turns it into
// data, so the docs site's CLI reference is generated from the binary and
// can't fall behind it.

type helpCmd struct {
	Group string `json:"group"`
	Usage string `json:"usage"`
	Desc  string `json:"desc,omitempty"`
}

type helpEnv struct {
	Name string `json:"name"`
	Desc string `json:"desc"`
}

type helpDoc struct {
	Version  string    `json:"version"`
	Summary  string    `json:"summary"`
	Commands []helpCmd `json:"commands"`
	Notes    []string  `json:"notes,omitempty"`
	Env      []helpEnv `json:"env"`
}

var gap = regexp.MustCompile(`\s{2,}`)

func parseUsage(text string) helpDoc {
	lines := strings.Split(text, "\n")
	doc := helpDoc{Version: version}
	if _, s, ok := strings.Cut(lines[0], " - "); ok {
		doc.Summary = s
	}
	inEnv := false
	for _, ln := range lines[1:] {
		t := strings.TrimSpace(ln)
		switch {
		case t == "":
		case t == "env:":
			inEnv = true
		case inEnv:
			parts := gap.Split(t, 2)
			e := helpEnv{Name: parts[0]}
			if len(parts) == 2 {
				e.Desc = parts[1]
			}
			doc.Env = append(doc.Env, e)
		case strings.HasPrefix(t, "postr"):
			parts := gap.Split(t, 2)
			c := helpCmd{Usage: parts[0], Group: "general"}
			if len(parts) == 2 {
				c.Desc = parts[1]
			}
			if f := strings.Fields(c.Usage); len(f) > 1 && !strings.HasPrefix(f[1], "[") {
				c.Group = f[1]
			}
			doc.Commands = append(doc.Commands, c)
		case strings.HasPrefix(ln, "      ") && len(doc.Commands) > 0:
			// a wrapped line of flags belongs to the command above
			last := &doc.Commands[len(doc.Commands)-1]
			last.Usage += " " + t
		default:
			doc.Notes = append(doc.Notes, t)
		}
	}
	return doc
}

func printHelp(args []string) error {
	if len(args) > 0 && args[0] == "--json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(parseUsage(usage))
	}
	os.Stdout.WriteString(usage)
	return nil
}
