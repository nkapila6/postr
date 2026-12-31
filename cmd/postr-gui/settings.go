package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var settingNames = map[string]string{
	"theme": "TUI theme", "charts": "TUI charts", "images": "TUI thumbnails", "notify": "Notifications",
	"keys": "TUI keys panel", "start": "TUI starts in", "webhook": "Webhook", "every": "Queue check", "tunnels": "Instagram tunnels",
	"layout": "Window layout",
}

var setMsg = ui.NewSignal("")

func settingsPage(rev *ui.Signal[int]) {
	d := get()
	if d.settingErr != "" {
		card(0, func() { empty(d.settingErr) })
		return
	}
	card(0, func() {
		ui.Row().Style(rowS).Children(func() {
			ui.Text("Settings").Style(h2)
			ui.Spacer()
			ui.Text(setMsg).Style(small)
		})
		ui.Text("Shared with postr config in the terminal and the TUI's Settings tab.").Style(small)
		for i, st := range d.settings {
			if i > 0 {
				ui.Divider()
			}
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
	})
}
