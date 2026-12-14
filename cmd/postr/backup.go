package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/nkapila6/postr/internal/backup"
	"github.com/nkapila6/postr/internal/config"
)

// cmdBackup: postr backup export FILE [--no-tokens] [--force]
//
//	postr backup import FILE [--force] [--with-queue] [--dry-run]
func cmdBackup(args []string) error {
	if len(args) == 0 {
		return errors.New("postr backup export FILE | import FILE")
	}
	sub := args[0]
	fs := flag.NewFlagSet("backup "+sub, flag.ExitOnError)
	noTokens := fs.Bool("no-tokens", false, "export: leave out logins, keep account names and app ids only")
	force := fs.Bool("force", false, "export: overwrite FILE; import: replace logins and files that exist here")
	withQueue := fs.Bool("with-queue", false, "import: take the queued posts too")
	dry := fs.Bool("dry-run", false, "import: say what would change, change nothing")
	pos := parse(fs, args[1:])
	if len(pos) != 1 {
		return fmt.Errorf("postr backup %s FILE", sub)
	}
	file := expandHome(pos[0])
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	switch sub {
	case "export":
		if _, err := os.Stat(file); err == nil && !*force {
			return fmt.Errorf("%s exists (--force overwrites it)", file)
		}
		b, err := backup.Collect(dir, !*noTokens)
		if err != nil {
			return err
		}
		pass, err := passphrase(true)
		if err != nil {
			return err
		}
		data, err := backup.Seal(b, pass)
		if err != nil {
			return err
		}
		if err := os.WriteFile(file, data, 0o600); err != nil {
			return err
		}
		fmt.Printf("wrote %s: %s\n", file, describeBackup(b))
		if !*noTokens {
			fmt.Println("it can post to all these accounts: keep it like a password, and don't lose the passphrase")
		}
		return nil
	case "import":
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		pass, err := passphrase(false)
		if err != nil {
			return err
		}
		b, err := backup.Open(data, pass)
		if err != nil {
			return err
		}
		fmt.Printf("backup from %s: %s\n", b.Created.Local().Format("Mon Jan 02 2006 15:04"), describeBackup(b))
		lines, err := backup.Restore(b, dir, backup.RestoreOpts{Force: *force, WithQueue: *withQueue, DryRun: *dry})
		for _, l := range lines {
			fmt.Println("  " + l)
		}
		if err == nil && !*dry {
			fmt.Println("done. postr accounts lists them; postr daemon install starts the scheduler here")
		}
		return err
	}
	return fmt.Errorf("unknown backup command %q (export, import)", sub)
}

func describeBackup(b *backup.Bundle) string {
	parts := []string{}
	if n := len(b.Tokens); n > 0 {
		parts = append(parts, fmt.Sprintf("%d login(s)", n))
	}
	if n := len(b.Accounts); n > 0 {
		parts = append(parts, fmt.Sprintf("%d account name(s), no logins", n))
	}
	for _, f := range []string{"client_secret.json", "queue.json", "history.jsonl"} {
		if _, ok := b.Files[f]; ok {
			parts = append(parts, strings.TrimSuffix(strings.TrimSuffix(f, ".json"), ".jsonl"))
		}
	}
	return strings.Join(parts, ", ")
}

// passphrase reads it hidden from the terminal, twice when making a backup.
// POSTR_BACKUP_PASSPHRASE is for scripts.
func passphrase(confirm bool) (string, error) {
	if p := os.Getenv("POSTR_BACKUP_PASSPHRASE"); p != "" {
		return p, nil
	}
	if !isTTY() {
		return "", errors.New("needs a terminal for the passphrase (or POSTR_BACKUP_PASSPHRASE)")
	}
	read := func(prompt string) string {
		fmt.Fprint(os.Stderr, prompt)
		stty("-echo")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		stty("echo")
		fmt.Fprintln(os.Stderr)
		return strings.TrimRight(line, "\r\n")
	}
	if !confirm {
		return read("Backup passphrase: "), nil
	}
	p := read(fmt.Sprintf("Passphrase for the backup (%d+ characters, a few random words works): ", backup.MinPassphrase))
	if len([]rune(p)) < backup.MinPassphrase {
		return "", fmt.Errorf("passphrase needs at least %d characters", backup.MinPassphrase)
	}
	if read("Again: ") != p {
		return "", errors.New("passphrases don't match")
	}
	return p, nil
}

// backupName is the default file for a backup made today.
func backupName() string {
	return "~/postr-backup-" + time.Now().Format("2006-01-02") + ".postr"
}

// --- in the app ---

func (m *app) backupForm() tea.Cmd {
	file, pass, again, logins := backupName(), "", "", true
	return m.showForm("Back up postr", scrMain, func() tea.Cmd {
		path := expandHome(strings.TrimSpace(file))
		dir, _ := config.Dir()
		return m.run("Backing up to "+path, scrMain, func() error {
			if _, err := os.Stat(path); err == nil {
				return fmt.Errorf("%s exists; pick another name", path)
			}
			b, err := backup.Collect(dir, logins)
			if err != nil {
				return err
			}
			data, err := backup.Seal(b, pass)
			if err != nil {
				return err
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				return err
			}
			fmt.Printf("wrote %s: %s\n", path, describeBackup(b))
			if logins {
				fmt.Println("It can post to all these accounts: keep it like a password, and don't lose the passphrase.")
			}
			fmt.Println("On the other machine: postr backup import FILE, or Accounts then B.")
			return nil
		}, nil)
	}, huh.NewGroup(
		huh.NewInput().Title("Save to").Value(&file).Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				return errors.New("required")
			}
			return nil
		}),
		huh.NewConfirm().Title("Include the logins?").
			Description("Yes: the other machine is ready to post. No: just account names and the YouTube app file; you log in again there.").
			Affirmative("Include").Negative("Names only").Value(&logins),
		huh.NewInput().Title("Passphrase").Description(fmt.Sprintf("%d+ characters; a few random words works", backup.MinPassphrase)).
			EchoMode(huh.EchoModePassword).Value(&pass).Validate(func(s string) error {
			if len([]rune(s)) < backup.MinPassphrase {
				return fmt.Errorf("at least %d characters", backup.MinPassphrase)
			}
			return nil
		}),
		huh.NewInput().Title("Passphrase again").EchoMode(huh.EchoModePassword).Value(&again).Validate(func(s string) error {
			if s != pass {
				return errors.New("doesn't match")
			}
			return nil
		}),
	))
}

func (m *app) restoreForm() tea.Cmd {
	var file, pass string
	withQueue := false
	return m.showForm("Restore a backup", scrMain, func() tea.Cmd {
		path := expandHome(strings.TrimSpace(file))
		data, err := os.ReadFile(path)
		if err != nil {
			return m.fail("Restore", err)
		}
		b, err := backup.Open(data, pass)
		if err != nil {
			return m.fail("Restore", err)
		}
		dir, _ := config.Dir()
		o := backup.RestoreOpts{WithQueue: withQueue, DryRun: true}
		plan, err := backup.Restore(b, dir, o)
		if err != nil {
			return m.fail("Restore", err)
		}
		facts := []string{m.fact("from", b.Created.Local().Format("Mon Jan 02 2006 15:04")), m.fact("has", describeBackup(b)), ""}
		for _, l := range plan {
			facts = append(facts, " "+l)
		}
		return m.review(review{
			title: "Restore " + filepath.Base(path), facts: facts, back: scrMain, local: true,
			send: func() tea.Cmd {
				o.DryRun = false
				return m.run("Restoring", scrMain, func() error {
					lines, err := backup.Restore(b, dir, o)
					for _, l := range lines {
						fmt.Println(l)
					}
					return err
				}, func() tea.Cmd { return tea.Batch(loadHome(m.dir), loadJobs, m.loadAll(true)) })
			},
		})
	}, huh.NewGroup(
		huh.NewInput().Title("Backup file").Value(&file).Validate(validFile),
		huh.NewInput().Title("Passphrase").EchoMode(huh.EchoModePassword).Value(&pass),
		huh.NewConfirm().Title("Take the queued posts too?").
			Description("Only if the old machine stops running the scheduler, or every post goes out twice.").
			Affirmative("Take them").Negative("Leave them").Value(&withQueue),
	))
}
