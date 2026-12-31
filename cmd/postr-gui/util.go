package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

func waiting(jobs []*queue.Job) int {
	n := 0
	for _, j := range jobs {
		if j.Status == queue.Pending {
			n++
		}
	}
	return n
}

func nextJob(jobs []*queue.Job) *queue.Job {
	for _, j := range jobs {
		if j.Status == queue.Pending {
			return j
		}
	}
	return nil
}

// jobAccount is the first account a job posts to, without its platform.
func jobAccount(j *queue.Job) string {
	acc := j.Accounts()
	if len(acc) == 0 {
		return "?"
	}
	_, name, _ := strings.Cut(acc[0], ":")
	return name
}

func jobPlatform(j *queue.Job) string {
	acc := j.Accounts()
	if len(acc) == 0 {
		return ""
	}
	p, _, _ := strings.Cut(acc[0], ":")
	return p
}

// jobText is the post's first line, without the "account: " JobLabel adds.
func jobText(j *queue.Job) string {
	_, t, _ := strings.Cut(status.JobLabel(j), ": ")
	return t
}

func jobVideo(j *queue.Job) bool {
	m := ""
	switch {
	case j.Spec.Instagram != nil:
		m = j.Spec.Instagram.Media
	case j.Spec.YouTube != nil:
		return true
	case j.Spec.LinkedIn != nil:
		m = j.Spec.LinkedIn.Media
	}
	m = strings.ToLower(m)
	return strings.HasSuffix(m, ".mp4") || strings.HasSuffix(m, ".mov")
}

// rel is "in 2h", "in 3d", "5m ago".
func rel(t time.Time) string {
	d := time.Until(t)
	suffix := ""
	prefix := "in "
	if d < 0 {
		d, prefix, suffix = -d, "", " ago"
	}
	var v string
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		v = fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		v = fmt.Sprintf("%dh", int(d.Hours()))
	default:
		v = fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	return prefix + v + suffix
}

func short(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func dayKey(t time.Time) string { return t.Local().Format("2006-01-02") }

// postDays counts history posts per local day.
func postDays(hist []history.Entry) map[string]int {
	out := map[string]int{}
	for _, e := range hist {
		out[dayKey(e.At)]++
	}
	return out
}

func platformShort(p string) string {
	switch p {
	case "youtube":
		return "YT"
	case "instagram":
		return "IG"
	case "linkedin":
		return "LI"
	}
	return strings.ToUpper(p)
}
