package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nkapila6/postr/internal/accounts"
	"github.com/nkapila6/postr/internal/queue"
)

var platformName = map[string]string{"youtube": "YouTube", "instagram": "Instagram", "linkedin": "LinkedIn"}

func accountsPage(rev *ui.Signal[int]) {
	d := get()
	if len(d.accts) == 0 {
		card(0, func() { empty("No accounts yet. Log in with postr auth youtube, instagram or linkedin in a terminal.") })
		return
	}
	ui.Row().Style(s.Gap(14), s.Wrap(true), s.Align(s.Stretch)).Children(func() {
		for i, a := range d.accts {
			acctTile(d, a, acctPalette[i%len(acctPalette)], rev)
		}
	})
	ui.Text("Logins are shared with postr in the terminal. To add an account or renew a login, run postr auth PLATFORM there.").Style(small)
}

func acctTile(d snap, a accounts.Account, col s.Color, rev *ui.Signal[int]) {
	ui.Column().Style(cardS, s.Grow(1), s.Basis(300), s.MinWidth(280)).Children(func() {
		ui.Row().Style(rowS, s.Gap(10)).Children(func() {
			ui.Box().Style(s.Width(36), s.Height(36), s.Radius(10), s.Background(col.Alpha(0.18)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(platformShort(a.Platform)).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(col))
			})
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
				ui.Text(a.Name).Style(h2, s.SingleLine(true))
				ui.Text(platformName[a.Platform]+"  ·  "+a.Who).Style(small, s.SingleLine(true))
			})
		})
		ui.Row().Style(rowS).Children(func() {
			ui.Text("Login").Style(small, s.Width(70))
			switch a.State {
			case accounts.Expired:
				chip(a.Login, bad, badBg)
			case accounts.RenewSoon:
				chip(a.Login, warn, warnBg)
			default:
				chip(a.Login, good, goodBg)
			}
		})
		if a.State != accounts.Fine {
			ui.Text("Renew in a terminal: postr auth "+a.Platform+" "+a.Name).Style(s.FontSize(11.5), s.TextColor(sub))
		}
		queued, last := 0, ""
		for _, j := range d.jobs {
			if j.Status == queue.Pending && jobPlatform(j) == a.Platform && jobAccount(j) == a.Name {
				queued++
			}
		}
		for _, e := range d.hist {
			if e.Platform == a.Platform && e.Account == a.Name {
				last = rel(e.At)
				break
			}
		}
		ui.Row().Style(rowS).Children(func() {
			ui.Text("Queued").Style(small, s.Width(70))
			ui.Text(fmt.Sprint(queued)).Style(body)
		})
		ui.Row().Style(rowS).Children(func() {
			ui.Text("Last post").Style(small, s.Width(70))
			if last == "" {
				last = "never from postr"
			}
			ui.Text(last).Style(body)
		})
		ui.Divider()
		pausedAt, paused := d.paused[a.Key()]
		ui.Row().Style(rowS).Children(func() {
			if paused {
				ui.Text("Paused since "+pausedAt.Local().Format("Jan 2 15:04")+". Its queue waits.").Style(s.FontSize(12), s.TextColor(warn), s.Grow(1), s.Basis(0))
				btn("Resume posting", true, func() { setPaused(rev, a, false) })
			} else {
				ui.Text("Posting normally").Style(small, s.Grow(1), s.Basis(0))
				btn("Pause", false, func() { setPaused(rev, a, true) })
			}
		})
	})
}

func setPaused(rev *ui.Signal[int], a accounts.Account, on bool) {
	if _, err := queue.SetPaused(a.Key(), on); err != nil {
		flash.Set("couldn't: " + err.Error())
	}
	update(loadLocal)
	rev.Set(rev.Peek() + 1)
}
