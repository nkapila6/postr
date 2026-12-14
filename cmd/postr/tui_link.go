package main

import (
	"os"

	"github.com/nkapila6/postr/internal/oauth"
	"github.com/nkapila6/postr/internal/queue"
)

// jobURL is where a sent post ended up, if any part of it went out.
func jobURL(j *queue.Job) string {
	for _, t := range j.Spec.Targets {
		if r, ok := j.Results[t]; ok && r.URL != "" {
			return r.URL
		}
	}
	return ""
}

// selectedURL is the link of the post under the cursor on the current tab.
func (m *app) selectedURL() string {
	i := m.sel[m.tab]
	switch m.tab {
	case tabHome:
		if l := &m.lanes; m.homeLanes && l.row < len(l.accts) {
			its := laneCells(m.timeline())[l.accts[l.row]][dayKey(l.first.AddDate(0, 0, l.col))]
			for _, it := range its {
				if it.url != "" {
					return it.url
				}
			}
			return ""
		}
		if items := m.timeline(); !m.homeCal && i < len(items) {
			return items[i].url
		}
	case tabYT:
		if v, ok := m.vlist.SelectedItem().(videoItem); ok {
			return "https://youtu.be/" + v.v.ID
		}
	case tabIG:
		a, ok := m.curAcct("instagram")
		if !ok {
			break
		}
		qd := m.queuedFor("instagram", a.name)
		if i < len(qd) {
			return jobURL(qd[i])
		}
		if media := m.igMedia[a.name]; i-len(qd) < len(media) {
			return media[i-len(qd)].Permalink
		}
	case tabLI:
		a, ok := m.curAcct("linkedin")
		if !ok {
			break
		}
		qd := m.queuedFor("linkedin", a.name)
		if i < len(qd) {
			return jobURL(qd[i])
		}
		if rows := m.liRows[a.name]; i-len(qd) < len(rows) {
			return rows[i-len(qd)].url
		}
	case tabQueue:
		if rows := m.queueRows(); i < len(rows) {
			if rows[i].vid != nil {
				return "https://youtu.be/" + rows[i].vid.ID
			}
			return jobURL(rows[i].job)
		}
	}
	return ""
}

// openSelected opens the selected post in the browser, or shows its link
// when browsers are turned off.
func (m *app) openSelected() { m.openURL(m.selectedURL()) }

func (m *app) openURL(u string) {
	switch {
	case u == "":
		m.flash = "no link for that one yet (not posted, or the platform gave none)"
	case os.Getenv("POSTR_NO_BROWSER") != "":
		m.flash = u
	default:
		oauth.OpenBrowser(u)
		m.flash = "opened " + u
	}
}
