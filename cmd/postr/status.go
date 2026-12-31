package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

// The state files themselves live in internal/status; these are the bits
// that need this binary's version or its notifications.

// markPublishing is the engine's Publishing hook.
func markPublishing(j *queue.Job, on bool) {
	if m, ok := status.SetPublishing(j, on); ok {
		desktopNotify("Posting", m.What)
	}
}

func writeDaemonState() { status.WriteDaemon(version) }

// fullVersion tells apart two builds with the same version number, like a
// release rebuilt in place.
func fullVersion() string { return status.WithCommit(version, status.BuildCommit()) }

// pendingSummary is the "what's waiting" line sent when the scheduler starts.
func pendingSummary(jobs []*queue.Job, now time.Time) string {
	var waiting, failed int
	var next *queue.Job
	for _, j := range jobs {
		switch j.Status {
		case queue.Pending:
			waiting++
			if next == nil || j.At.Before(next.At) {
				next = j
			}
		case queue.Failed:
			failed++
		}
	}
	if waiting == 0 && failed == 0 {
		return "nothing waiting"
	}
	msg := fmt.Sprintf("%d waiting", waiting)
	if next != nil {
		when := next.At.Local().Format("Mon 15:04")
		if !next.At.After(now) {
			when = "now (overdue)"
		}
		msg += fmt.Sprintf(", next: %s at %s", strings.Join(next.Accounts(), ", "), when)
	}
	if failed > 0 {
		msg += fmt.Sprintf(", %d failed or held", failed)
	}
	return msg
}

// cmpVersion compares "v1.2.3" style versions. ok is false when either
// isn't one, like a "dev" build.
func cmpVersion(a, b string) (c int, ok bool) {
	pa, oka := parseVersion(a)
	pb, okb := parseVersion(b)
	if !oka || !okb {
		return 0, false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
