package main

import (
	"testing"
	"time"
)

func TestBestSlots(t *testing.T) {
	loc := time.Local
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, loc)
	day := time.Date(2026, 12, 16, 0, 0, 0, 0, loc)
	hours := []int{18, 9, 13} // best first
	f := func(ts []time.Time) []string {
		var out []string
		for _, x := range ts {
			out = append(out, x.Format("Jan 02 15:04"))
		}
		return out
	}
	cases := []struct {
		name string
		day  time.Time
		gap  time.Duration
		hrs  []int
		want []string
	}{
		{"daily at the best hour", day, 24 * time.Hour, hours, []string{"Dec 16 18:00", "Dec 17 18:00", "Dec 18 18:00"}},
		{"twice a day, top two in clock order", day, 12 * time.Hour, hours, []string{"Dec 16 09:00", "Dec 16 18:00", "Dec 17 09:00"}},
		{"every other day", day, 48 * time.Hour, hours, []string{"Dec 16 18:00", "Dec 18 18:00", "Dec 20 18:00"}},
		{"three a day, one good hour, rest spaced 8h", day, 8 * time.Hour, []int{18}, []string{"Dec 16 02:00", "Dec 16 10:00", "Dec 16 18:00"}},
		{"a past first slot moves everything a day", now.AddDate(0, 0, -1), 24 * time.Hour, []int{9}, []string{"Dec 16 09:00", "Dec 17 09:00", "Dec 18 09:00"}},
	}
	for _, c := range cases {
		got := f(bestSlots(c.day, c.gap, 3, c.hrs, now))
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Errorf("%s: got %v, want %v", c.name, got, c.want)
				break
			}
		}
	}
}
