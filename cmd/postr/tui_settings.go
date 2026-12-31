package main

// The Settings tab: every setting in settings.json, changed in place.

import (
	"fmt"
	"image/color"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

func (m *app) viewSettings(mw, mh int) string {
	head := m.st.section.Render("Settings") + "  " +
		m.st.muted.Render("enter or right for the next choice, left for the one before, r for the default. Saved as you go")
	rows := make([][]string, len(settingDefs))
	from := make([]string, len(settingDefs))
	for i, d := range settingDefs {
		v, src := setting(d.key)
		from[i] = src
		where := map[string]string{"env": d.env + " is set", "file": "saved", "default": "default"}[src]
		if d.key == "webhook" {
			v = maskURL(v) // the path is the secret
		}
		sec := ""
		if i == 0 || settingDefs[i-1].section != d.section {
			sec = strings.ToUpper(d.section)
		}
		rows[i] = []string{sec, d.key, v, where, d.help}
	}
	table := m.rowsView([]string{"", "SETTING", "VALUE", "FROM", "WHAT IT DOES"}, rows, mw, mh-6,
		func(r, c int) color.Color {
			switch {
			case c == 0:
				return m.st.mutedC
			case c == 2:
				return m.st.accentC
			case c == 3 && from[r] == "env":
				return m.st.warnC
			case c == 3 || c == 4:
				return m.st.mutedC
			}
			return nil
		})
	p, _ := settingsPath()
	return head + "\n\n" + table + "\n" + m.st.muted.Render("in "+shortPath(p)+", also postr config. An environment variable wins over the file.")
}

func (m *app) keySettings(key string) tea.Cmd {
	if m.moveSel(key, len(settingDefs)) {
		return nil
	}
	d := settingDefs[min(m.sel[tabSettings], len(settingDefs)-1)]
	if d.key == "webhook" && key != "r" {
		if key == "enter" || key == "right" || key == "l" || key == "space" {
			return m.webhookForm()
		}
		return nil
	}
	var next string
	switch key {
	case "enter", "right", "l", "space":
		next = cycle(d.choices, settingValue(d.key), 1)
	case "left", "h":
		next = cycle(d.choices, settingValue(d.key), -1)
	case "r":
		next = d.choices[0]
	default:
		return nil
	}
	if _, src := setting(d.key); src == "env" {
		m.flash = fmt.Sprintf("%s is set in your environment, which wins. Unset it to change %s here", d.env, d.key)
		return nil
	}
	if err := saveSetting(d.key, next); err != nil {
		return m.fail("Settings", err)
	}
	return m.applySetting(d.key, next)
}

// cycle steps through choices; a value that isn't one (a custom every)
// starts from the default.
func cycle(choices []string, cur string, step int) string {
	i := slices.Index(choices, cur)
	if i < 0 {
		return choices[0]
	}
	return choices[(i+step+len(choices))%len(choices)]
}

// applySetting makes a saved change show now where it can.
func (m *app) applySetting(key, v string) tea.Cmd {
	m.flash = key + " = " + v
	switch key {
	case "theme":
		theme = v
		m.st = newStyles(m.st.dark)
	case "charts":
		chartMode = chartsMode(v)
	case "images":
		m.imgs = imageMode()
		m.flash += ", pictures redraw as they load"
	case "keys":
		m.showKeys = v == "shown"
	case "start":
		m.flash += ", from the next time postr opens. D switches now"
	case "layout":
		m.flash += ", the window (postr gui) switches to it"
	case "every":
		// one restart when you're done picking, not one per step
		if ok, known := m.scheduler(); known && ok {
			m.restartEvery = v
			m.flash += ", the scheduler restarts on it when you leave Settings"
			return nil
		}
		m.flash += ", used when the scheduler starts"
	}
	return nil
}

// restartForEvery restarts the scheduler once for a changed every, then
// runs then (nil, or tea.Quit when quitting).
func (m *app) restartForEvery(then func() tea.Cmd) tea.Cmd {
	v := m.restartEvery
	m.restartEvery = ""
	m.schedAt = m.schedAt.AddDate(-1, 0, 0) // check again after the restart
	return m.run("Restarting the scheduler to check every "+v, scrMain,
		func() error { return cmdDaemon([]string{"install"}) }, then)
}

// webhookForm takes a URL; empty turns it off. Saving sends a test message.
// The description stays one line: in huh a wrapped one hides the input.
func (m *app) webhookForm() tea.Cmd {
	if _, src := setting("webhook"); src == "env" {
		m.flash = "POSTR_WEBHOOK is set in your environment, which wins. Unset it to change webhook here"
		return nil
	}
	v := webhookURL()
	return m.showForm("Webhook", scrMain,
		func() tea.Cmd {
			v = strings.TrimSpace(v)
			if v == "" {
				if err := saveSetting("webhook", ""); err != nil {
					return m.fail("Settings", err)
				}
				m.flash = "webhook = off"
				return nil
			}
			if err := saveSetting("webhook", v); err != nil {
				return m.fail("Settings", err)
			}
			return m.run("Sending a test message to "+maskURL(v), scrMain, testWebhook, nil)
		},
		huh.NewGroup(huh.NewInput().Title("Webhook URL").
			Description("ntfy, Slack, Discord or your own URL. Empty turns it off.").
			Value(&v).Validate(func(s string) error {
			if s = strings.TrimSpace(s); s == "" {
				return nil
			}
			return validWebhook(s)
		})))
}
