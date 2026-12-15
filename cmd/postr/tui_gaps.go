package main

// Fill the gaps: find the days an account has nothing going out and offer
// this folder's clips that haven't been posted there yet.

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

// usualTime is the time of day an account's upcoming posts most often use.
func usualTime(items []tlItem, acct string) string {
	count := map[string]int{}
	for _, it := range items {
		for _, p := range strings.Split(it.platform, ",") {
			if p+":"+it.account == acct && it.at.After(time.Now()) {
				count[it.at.Local().Format("15:04")]++
			}
		}
	}
	best, n := "18:00", 0
	for t, c := range count {
		if c > n || (c == n && t < best) {
			best, n = t, c
		}
	}
	return best
}

// gapDays lists the days from tomorrow on, within horizon, with nothing for acct.
func gapDays(items []tlItem, acct string, horizon int) []time.Time {
	cells := laneCells(items)[acct]
	var out []time.Time
	start := midnight(time.Now()).AddDate(0, 0, 1)
	for i := 0; i < horizon; i++ {
		d := start.AddDate(0, 0, i)
		if len(cells[dayKey(d)]) == 0 {
			out = append(out, d)
		}
	}
	return out
}

func (m *app) gapsForm() tea.Cmd {
	all := allDests()
	if len(all) == 0 {
		m.flash = "log in first"
		return nil
	}
	opts := make([]huh.Option[dest], len(all))
	for i, d := range all {
		opts[i] = huh.NewOption(accountLabel(d.Platform+":"+d.Account), d)
	}
	d := all[0]
	horizon, at := "14", ""
	return m.showForm("Fill the gaps", scrMain, func() tea.Cmd {
		items := m.timeline()
		key := d.Platform + ":" + d.Account
		if at == "" {
			at = usualTime(items, key)
		}
		h, _ := strconv.Atoi(horizon)
		days := gapDays(items, key, max(1, h))
		if len(days) == 0 {
			m.flash = fmt.Sprintf("%s has something every day for the next %d days", accountLabel(key), h)
			return nil
		}
		cands, _, err := planFolder(m.dir, []dest{d}, "")
		if err != nil || len(cands) == 0 {
			m.flash = "no clips left in " + m.dir + " that haven't gone to " + accountLabel(key)
			return nil
		}
		hh, mm := 18, 0
		fmt.Sscanf(at, "%d:%d", &hh, &mm)
		var slots []slot
		for i, day := range days {
			if i >= len(cands) {
				break
			}
			s := cands[i]
			s.At = time.Date(day.Year(), day.Month(), day.Day(), hh, mm, 0, 0, time.Local)
			slots = append(slots, s)
		}
		if len(days) > len(cands) {
			m.flash = fmt.Sprintf("%d empty day(s) but only %d clip(s) left to fill them", len(days), len(cands))
		}
		m.slots, m.schedNote = slots, ""
		return m.review(m.scheduleReview(slots))
	}, huh.NewGroup(
		huh.NewSelect[dest]().Title("Which account").Options(opts...).Value(&d),
		huh.NewInput().Title("Look how many days ahead").Value(&horizon).
			Validate(func(s string) error {
				if n, err := strconv.Atoi(s); err != nil || n < 1 || n > 90 {
					return fmt.Errorf("a number from 1 to 90")
				}
				return nil
			}),
		huh.NewInput().Title("At what time").Description("Empty uses the time this account usually posts at.").
			Placeholder("HH:MM").Value(&at).
			Validate(func(s string) error {
				var h, mi int
				if s == "" {
					return nil
				}
				if _, err := fmt.Sscanf(s, "%d:%d", &h, &mi); err != nil || h > 23 || mi > 59 {
					return fmt.Errorf("like 18:00")
				}
				return nil
			}),
	))
}
