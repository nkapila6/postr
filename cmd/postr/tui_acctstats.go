package main

// Account-level numbers for the Home dashboard: subscribers and followers,
// YouTube watch time, and Instagram post insights when the logins allow it.

import (
	tea "charm.land/bubbletea/v2"

	"github.com/nkapila6/postr/internal/feed"
	"github.com/nkapila6/postr/internal/instagram"
)

type acctStatsMsg feed.AccountStats

func (m *app) loadAcctStats(force bool) tea.Cmd {
	ctx := m.ctx
	media := map[string][]instagram.Media{}
	for k, v := range m.igMedia {
		media[k] = v
	}
	known := map[string]bool{}
	for _, vids := range m.ytVids {
		for _, v := range vids {
			known[v.ID] = true
		}
	}
	return func() tea.Msg {
		return acctStatsMsg(feed.Stats(ctx, force, media, known))
	}
}

func (m *app) anyLoading() bool {
	for _, v := range m.loading {
		if v {
			return true
		}
	}
	return false
}
