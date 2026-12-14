package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/nkapila6/postr/internal/youtube"
)

// A tiny terminal UI kit: an arrow-key picker and line prompts. Raw mode goes
// through stty so there's no dependency; without a tty it falls back to numbers.

var stdin = bufio.NewReader(os.Stdin)

func isTTY() bool {
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	// /dev/null is a char device too
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(fi, null)
}

func stty(args ...string) error {
	c := exec.Command("stty", args...)
	c.Stdin = os.Stdin // stty acts on its stdin, so hand it the real terminal
	return c.Run()
}

var bold, dim, cyan, reset = "\x1b[1m", "\x1b[2m", "\x1b[36m", "\x1b[0m"

func init() {
	// no colour codes when piped, or when asked not to (no-color.org)
	if !isTTY() || os.Getenv("NO_COLOR") != "" {
		bold, dim, cyan, reset = "", "", "", ""
	}
}

// pick shows options and returns the chosen index, or -1 for back/quit.
func pick(title string, options []string) int {
	if len(options) == 0 {
		return -1
	}
	if !isTTY() || stty("raw", "-echo") != nil {
		return pickNumbered(title, options)
	}
	defer stty("-raw", "echo")
	fmt.Print("\x1b[?25l")       // hide cursor
	defer fmt.Print("\x1b[?25h") // and bring it back

	sel, top := 0, 0
	height := min(len(options), 15)
	drawn := 0
	draw := func() {
		if drawn > 0 {
			fmt.Printf("\x1b[%dA", drawn) // back to the top of our block
		}
		fmt.Printf("\r\x1b[J%s%s%s  %s(arrows/jk, enter, q back)%s\r\n", bold, title, reset, dim, reset)
		if sel < top {
			top = sel
		} else if sel >= top+height {
			top = sel - height + 1
		}
		for i := top; i < top+height; i++ {
			if i == sel {
				fmt.Printf("%s> %s%s\r\n", cyan, options[i], reset)
			} else {
				fmt.Printf("  %s\r\n", options[i])
			}
		}
		drawn = height + 1
	}
	draw()
	buf := make([]byte, 3)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return -1
		}
		switch k := string(buf[:n]); k {
		case "\x1b[A", "k":
			sel = (sel - 1 + len(options)) % len(options)
		case "\x1b[B", "j":
			sel = (sel + 1) % len(options)
		case "\r", "\n":
			clearBlock(drawn)
			fmt.Printf("%s%s%s %s\r\n", dim, title, reset, options[sel])
			return sel
		case "q", "\x1b", "\x03", "\x7f":
			clearBlock(drawn)
			return -1
		default:
			// digits jump straight to an item
			if d, err := strconv.Atoi(k); err == nil && d >= 1 && d <= len(options) {
				sel = d - 1
			}
		}
		draw()
	}
}

func clearBlock(lines int) {
	fmt.Printf("\x1b[%dA\r\x1b[J", lines)
}

func pickNumbered(title string, options []string) int {
	fmt.Println(title)
	for i, o := range options {
		fmt.Printf("  %d) %s\n", i+1, o)
	}
	n, err := strconv.Atoi(ask("number (empty to go back)", ""))
	if err != nil || n < 1 || n > len(options) {
		return -1
	}
	return n - 1
}

// ask reads one line; def is used when the answer is empty.
func ask(prompt, def string) string {
	if def != "" {
		fmt.Printf("%s %s[%s]%s: ", prompt, dim, def, reset)
	} else {
		fmt.Printf("%s: ", prompt)
	}
	line, _ := stdin.ReadString('\n')
	if line = strings.TrimSpace(line); line == "" {
		return def
	}
	return line
}

func yesNo(prompt string) bool {
	return strings.EqualFold(ask(prompt+" (y/N)", ""), "y")
}

func pause() {
	ask(dim+"enter to continue"+reset, "")
}

func pickAccount(accs []youtube.Account) (youtube.Account, error) {
	names := make([]string, len(accs))
	for i, a := range accs {
		names[i] = fmt.Sprintf("%-10s %s", a.Name, a.Channel)
	}
	i := pick("Which YouTube channel?", names)
	if i < 0 {
		return youtube.Account{}, errors.New("no channel picked")
	}
	return accs[i], nil
}

// unescape turns a typed \n into a real line break, for one-line prompts and flags.
func unescape(s string) string {
	return strings.ReplaceAll(s, `\n`, "\n")
}
