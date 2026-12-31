package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var settingNames = map[string]string{
	"theme": "Theme", "charts": "Charts", "images": "Thumbnails", "keys": "Keys panel", "start": "Starts in",
	"layout": "Layout", "every": "Queue check", "notify": "Notifications", "webhook": "Webhook", "tunnels": "Instagram tunnels",
}

// sections in the order they show, with a line on what each covers
var sections = []struct{ name, note string }{
	{"Window", "This window. Changes show straight away."},
	{"Terminal app", "postr in the terminal: how it looks and how it opens."},
	{"Scheduler", "The background process that does the posting."},
	{"Posting", "How posts reach the platforms."},
	{"", "Other settings."},
}

var setMsg = ui.NewSignal("")

func settingsPage(rev *ui.Signal[int]) {
	d := get()
	if d.settingErr != "" {
		card(0, func() { empty(d.settingErr) })
		return
	}
	ui.Row().Style(rowS).Children(func() {
		ui.Text("Shared with postr config in the terminal and the TUI's Settings tab.").Style(small)
		ui.Spacer()
		ui.Text(setMsg).Style(small)
	})
	for _, sec := range sections {
		var list []setting
		for _, st := range d.settings {
			if st.Section == sec.name {
				list = append(list, st)
			}
		}
		if len(list) == 0 {
			continue
		}
		card(0, func() {
			ui.Column().Style(s.Gap(2), s.Padding(0, 0, 4, 0)).Children(func() {
				title := sec.name
				if title == "" {
					title = "Other"
				}
				ui.Text(title).Style(h2)
				ui.Text(sec.note).Style(small)
			})
			for i, st := range list {
				if i > 0 {
					ui.Divider()
				}
				settingRow(st, rev)
			}
		})
	}
}

func settingRow(st setting, rev *ui.Signal[int]) {
	ui.Row().Style(rowS, s.Gap(16), s.Padding(6, 0)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(3)).Children(func() {
			name := settingNames[st.Key]
			if name == "" {
				name = st.Key
			}
			ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(ink))
			ui.Text(st.Help).Style(small, s.MaxLines(2))
			if st.From == "env" {
				ui.Text("set by "+st.Env+", which wins over this").Style(s.FontSize(11.5), s.TextColor(warn))
			}
		})
		if st.Key == "webhook" {
			ui.Text(st.Value).Style(body)
			ui.Text("postr config set webhook URL").Style(tiny)
			return
		}
		opts := st.Choices
		found := false
		for _, c := range opts {
			found = found || c == st.Value
		}
		if !found {
			opts = append([]string{st.Value}, opts...)
		}
		sel := ui.NewSignal(st.Value)
		ui.Select(sel, opts).Style(s.Width(220))
		ui.Effect(func() {
			v := sel.Get()
			if v == st.Value {
				return
			}
			go func() {
				err := setSetting(st.Key, v)
				uiCtx.Post(func() {
					if err != nil {
						setMsg.Set(err.Error())
					} else {
						setMsg.Set(settingNames[st.Key] + " set to " + v)
					}
					update(loadSettings)
					rev.Set(rev.Peek() + 1)
				})
			}()
		})
	})
}
