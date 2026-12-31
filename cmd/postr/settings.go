package main

// Settings live in POSTR_HOME/settings.json, written by the Settings tab and
// `postr config`. An environment variable, where a setting has one, wins over
// the file, so scripts and one-off runs keep working.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/status"
	"github.com/nkapila6/postr/internal/tunnel"
)

type settingDef struct {
	section        string // where it's listed: Terminal app, Window, Scheduler, Posting
	key, env, help string
	choices        []string // the first is the default
	// valid accepts values outside choices, for free-form settings
	valid func(string) error
	// restart: the scheduler reads it only when it starts
	restart bool
}

var settingDefs = []settingDef{
	{section: "Terminal app", key: "theme", env: "POSTR_THEME", help: "colours", choices: themeOrder},
	{section: "Terminal app", key: "charts", env: "POSTR_CHARTS", help: "how charts are drawn; blocks or ascii for fonts that draw braille badly",
		choices: []string{"braille", "blocks", "ascii"}},
	{section: "Terminal app", key: "images", env: "POSTR_IMAGES", help: "thumbnails: auto picks kitty graphics in kitty and Ghostty",
		choices: []string{"auto", "kitty", "blocks", "off"}},
	{section: "Terminal app", key: "keys", help: "the keys panel when postr opens; ? toggles it", choices: []string{"hidden", "shown"}},
	{section: "Terminal app", key: "start", help: "the mode postr opens in; D switches", choices: []string{"dry-run", "live"}},
	{section: "Window", key: "layout", env: "POSTR_LAYOUT", help: "the window's frame: sidebar, a bar across the top, a slim icon rail, or a soft sidebar",
		choices: []string{"sidebar", "top", "rail", "side"}},
	{section: "Scheduler", key: "every", help: "how often the scheduler checks the queue", choices: []string{"30s", "1m", "5m", "15m", "30m", "1h", "15s"},
		valid: validEvery, restart: true},
	{section: "Scheduler", key: "notify", env: "POSTR_NOTIFY", help: "desktop notifications from the scheduler", choices: []string{"on", "off"}},
	{section: "Scheduler", key: "webhook", env: "POSTR_WEBHOOK", help: "a URL that gets posted, failed and held notices too: ntfy, Slack, Discord or your own",
		choices: []string{"off"}, valid: validWebhook},
	{section: "Posting", key: "tunnels", env: "POSTR_TUNNELS", help: "where Instagram gets a temporary public link for media, tried left to right until one works",
		choices: []string{"devtunnel,cloudflared", "cloudflared,devtunnel", "devtunnel", "cloudflared"}, valid: validTunnels},
}

func validTunnels(v string) error {
	seen := map[string]bool{}
	for _, n := range strings.Split(v, ",") {
		n = strings.TrimSpace(n)
		if !slices.Contains(tunnel.Names, n) {
			return fmt.Errorf("%q isn't a tunnel; use %s, comma-separated, in the order to try them", n, strings.Join(tunnel.Names, ", "))
		}
		if seen[n] {
			return fmt.Errorf("%s is listed twice", n)
		}
		seen[n] = true
	}
	return nil
}

// the tunnel package asks for the order on every upload, so a change in the
// app reaches a running scheduler without a restart
func init() {
	tunnel.Order = func() []string { return strings.Split(settingValue("tunnels"), ",") }
}

func validEvery(v string) error {
	d, err := time.ParseDuration(v)
	if err != nil {
		return fmt.Errorf("%q isn't a duration like 30s or 2m", v)
	}
	if d < 10*time.Second || d > time.Hour {
		return errors.New("between 10s and 1h")
	}
	return nil
}

func settingFor(key string) (settingDef, bool) {
	for _, d := range settingDefs {
		if d.key == key {
			return d, true
		}
	}
	return settingDef{}, false
}

func (d settingDef) check(v string) error {
	if slices.Contains(d.choices, v) {
		return nil
	}
	if d.valid != nil {
		return d.valid(v)
	}
	return fmt.Errorf("%s is one of: %s", d.key, strings.Join(d.choices, ", "))
}

// the file is read again when it changes, so a long-running scheduler sees
// edits from the app without a restart
var settingsCache struct {
	sync.Mutex
	path string
	mod  time.Time
	vals map[string]string
}

func settingsPath() (string, error) { return config.Path("settings.json") }

func savedSettings() map[string]string {
	settingsCache.Lock()
	defer settingsCache.Unlock()
	p, err := settingsPath()
	if err != nil {
		return map[string]string{}
	}
	fi, err := os.Stat(p)
	if err != nil {
		settingsCache.vals, settingsCache.mod = map[string]string{}, time.Time{}
		return settingsCache.vals
	}
	if settingsCache.vals == nil || p != settingsCache.path || !fi.ModTime().Equal(settingsCache.mod) {
		vals := map[string]string{}
		status.ReadJSON("settings.json", &vals)
		settingsCache.vals, settingsCache.mod, settingsCache.path = vals, fi.ModTime(), p
	}
	return settingsCache.vals
}

// setting is the value in effect and where it came from: "env", "file" or
// "default".
func setting(key string) (string, string) {
	d, ok := settingFor(key)
	if !ok {
		return "", "default"
	}
	if d.env != "" {
		if v := os.Getenv(d.env); v != "" && d.check(v) == nil {
			return v, "env"
		}
	}
	if v, ok := savedSettings()[key]; ok && d.check(v) == nil {
		return v, "file"
	}
	return d.choices[0], "default"
}

func settingValue(key string) string {
	v, _ := setting(key)
	return v
}

// saveSetting writes one setting; "" puts it back to its default.
func saveSetting(key, v string) error {
	d, ok := settingFor(key)
	if !ok {
		return fmt.Errorf("no setting %q; postr config lists them", key)
	}
	if v != "" {
		if err := d.check(v); err != nil {
			return err
		}
	}
	p, err := settingsPath()
	if err != nil {
		return err
	}
	vals := map[string]string{}
	for k, x := range savedSettings() {
		vals[k] = x
	}
	if v == "" || v == d.choices[0] {
		delete(vals, key)
	} else {
		vals[key] = v
	}
	// settings.json is for people too, so it's indented
	data, err := json.MarshalIndent(vals, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(p+".tmp", append(data, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return err
	}
	settingsCache.Lock()
	settingsCache.vals = nil // read it back on next use
	settingsCache.Unlock()
	return nil
}

// cmdConfig is `postr config`: list, get, set or reset settings.
// configJSON is `postr config --json`, what the GUI's Settings page reads.
type configJSON struct {
	Key     string   `json:"key"`
	Value   string   `json:"value"`
	From    string   `json:"from"`
	Env     string   `json:"env,omitempty"`
	Help    string   `json:"help"`
	Choices []string `json:"choices"`
	Free    bool     `json:"free,omitempty"` // takes values outside choices
	Section string   `json:"section"`
}

func cmdConfig(args []string) error {
	if len(args) == 1 && args[0] == "--json" {
		var out []configJSON
		for _, d := range settingDefs {
			v, from := setting(d.key)
			if d.key == "webhook" {
				v = maskURL(v)
			}
			out = append(out, configJSON{d.key, v, from, d.env, d.help, d.choices, d.valid != nil, d.section})
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	}
	if len(args) == 0 {
		last := ""
		for _, d := range settingDefs {
			if d.section != last {
				if last != "" {
					fmt.Println()
				}
				fmt.Println(strings.ToLower(d.section))
				last = d.section
			}
			v, from := setting(d.key)
			note := ""
			switch from {
			case "env":
				note = "  (from " + d.env + ")"
			case "default":
				note = "  (default)"
			}
			if d.key == "webhook" {
				v = maskURL(v)
			}
			fmt.Printf("  %-7s %-9s%s\n", d.key, v, note)
		}
		return nil
	}
	switch args[0] {
	case "get":
		if len(args) != 2 {
			return errors.New("usage: postr config get KEY")
		}
		if _, ok := settingFor(args[1]); !ok {
			return fmt.Errorf("no setting %q; postr config lists them", args[1])
		}
		fmt.Println(settingValue(args[1]))
		return nil
	case "set":
		if len(args) != 3 {
			return errors.New("usage: postr config set KEY VALUE")
		}
		if err := saveSetting(args[1], args[2]); err != nil {
			return err
		}
		if err := configNote(args[1]); err != nil || args[1] != "webhook" || args[2] == "off" {
			return err
		}
		return testWebhook()
	case "reset":
		if len(args) != 2 {
			return errors.New("usage: postr config reset KEY")
		}
		if err := saveSetting(args[1], ""); err != nil {
			return err
		}
		return configNote(args[1])
	}
	return errors.New("usage: postr config [get KEY | set KEY VALUE | reset KEY]")
}

// configNote says when a saved setting won't show yet.
func configNote(key string) error {
	d, _ := settingFor(key)
	v, from := setting(key)
	fmt.Printf("%s = %s\n", key, v)
	if from == "env" {
		fmt.Printf("note: %s is set, and wins over the file\n", d.env)
	}
	if d.restart {
		fmt.Println("the scheduler reads this when it starts: postr daemon install restarts it")
	}
	return nil
}

func testWebhook() error {
	u := webhookURL()
	if u == "" {
		return nil
	}
	if err := sendWebhook(u, "Webhook works", "postr will send posted, failed and held notices here"); err != nil {
		return fmt.Errorf("saved, but the test message didn't go through: %v", err)
	}
	fmt.Println("sent a test message")
	return nil
}
