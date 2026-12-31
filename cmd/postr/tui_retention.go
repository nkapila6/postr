package main

// Audience retention on a video's page: how many viewers are still
// watching at each point, from YouTube Analytics. Fetched when the page
// opens and kept for the session.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"tuios.dev/plot"

	"github.com/nkapila6/postr/internal/cache"
	"github.com/nkapila6/postr/internal/youtube"
)

type retentionMsg struct {
	id  string
	pts []youtube.RetentionPoint
	err error
}

type retention struct {
	pts []youtube.RetentionPoint
	err error
}

// fetchRetention starts the fetch the last opened video asked for, if any.
func (m *app) fetchRetention() tea.Cmd {
	v, c := m.retWant, m.yt
	m.retWant = nil
	if v == nil || c == nil {
		return nil
	}
	ctx := m.ctx
	return func() tea.Msg {
		var pts []youtube.RetentionPoint
		if cache.Get("retention-"+v.ID, cache.RetTTL, &pts) {
			return retentionMsg{v.ID, pts, nil}
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		pts, err := c.Retention(ctx, v.ID, v.Published)
		if err == nil {
			cache.Set("retention-"+v.ID, pts)
		}
		return retentionMsg{v.ID, pts, err}
	}
}

func (m *app) gotRetention(msg retentionMsg) {
	if m.retention == nil {
		m.retention = map[string]retention{}
	}
	m.retention[msg.id] = retention{msg.pts, msg.err}
	// redraw the page if it's still the one on screen, keeping the cursor
	if m.scr == scrDetail && m.video.ID == msg.id {
		sel, back := m.dsel, m.detBack
		m.openVideo(m.video)
		m.dsel, m.detBack = sel, back
	}
}

// retentionFacts is the chart and a line reading it, or a note on why not.
func (m *app) retentionFacts(v youtube.Video) []string {
	r, ok := m.retention[v.ID]
	if !ok {
		vv := v
		m.retWant = &vv
		return []string{m.st.muted.Render("audience retention: loading...")}
	}
	switch {
	case errors.Is(r.err, youtube.ErrNoAnalytics):
		return []string{m.st.muted.Render("audience retention: log in to this YouTube account again to allow analytics")}
	case r.err != nil:
		return []string{m.st.muted.Render("audience retention: " + r.err.Error())}
	case len(r.pts) == 0:
		return []string{m.st.muted.Render("audience retention: no data yet. YouTube needs a couple of days and some views")}
	}
	vals := make([]float64, len(r.pts))
	labels := make([]string, len(r.pts))
	half, rel := "", 0.0
	for i, p := range r.pts {
		vals[i] = p.Watch * 100
		labels[i] = clock(int(p.At * float64(v.Seconds)))
		if half == "" && p.Watch < 0.5 {
			half = labels[i]
		}
		rel += p.Relative
	}
	rel /= float64(len(r.pts))
	ln := plot.Line{
		Series: []plot.Series{{Name: "still watching", Values: vals, Role: platformRole("youtube")}},
		Labels: labels, Axis: true, Fill: true, Min: 0,
		Format: func(f float64) string { return fmt.Sprintf("%.0f%%", f) },
	}
	out := []string{m.st.section.Render("Audience retention") + m.st.muted.Render("   % of viewers still watching, over 100% means rewatches")}
	for _, l := range splitLines(m.draw(ln.Draw(60, 8, chartMode))) {
		out = append(out, "  "+l)
	}
	note := fmt.Sprintf("  holds viewers better than about %.0f%% of similar YouTube videos", rel*100)
	if half != "" {
		note = fmt.Sprintf("  half the viewers are gone by %s.", half) + note
	} else {
		note = "  most viewers stay to the end." + note
	}
	return append(out, m.st.muted.Render(note))
}

func splitLines(s string) []string { return strings.Split(s, "\n") }
