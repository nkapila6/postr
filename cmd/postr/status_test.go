package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

func TestCmpVersion(t *testing.T) {
	cases := []struct {
		a, b string
		c    int
		ok   bool
	}{
		{"v0.0.3", "v0.0.3", 0, true},
		{"v0.0.4", "v0.0.3", 1, true},
		{"v0.0.3", "v0.1.0", -1, true},
		{"0.10.0", "v0.9.9", 1, true},
		{"dev", "v0.0.3", 0, false},
		{"v0.0.3", "unknown", 0, false},
	}
	for _, c := range cases {
		got, ok := cmpVersion(c.a, c.b)
		if got != c.c || ok != c.ok {
			t.Errorf("cmpVersion(%q, %q) = %d, %v", c.a, c.b, got, ok)
		}
	}
}

func TestPendingSummary(t *testing.T) {
	now := time.Now()
	mk := func(acct, status string, at time.Time) *queue.Job {
		j := queue.NewJob(&post.Spec{Targets: []string{"instagram"}, Instagram: &post.InstagramOpts{Account: acct, Media: "/x/a.jpg"}})
		j.Status, j.At = status, at
		return j
	}
	jobs := []*queue.Job{
		mk("luxtronsystems", queue.Pending, now.Add(3*time.Hour)),
		mk("nkyapsai", queue.Pending, now.Add(time.Hour)),
		mk("nkyapsai", queue.Failed, now),
		mk("nkyapsai", queue.Done, now),
	}
	got := pendingSummary(jobs, now)
	for _, want := range []string{"2 waiting", "next: instagram:nkyapsai", "1 failed or held"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q missing %q", got, want)
		}
	}
	if got := pendingSummary(nil, now); got != "nothing waiting" {
		t.Errorf("empty queue: %q", got)
	}
	if got := pendingSummary([]*queue.Job{mk("nkyapsai", queue.Pending, now.Add(-time.Hour))}, now); !strings.Contains(got, "overdue") {
		t.Errorf("overdue job: %q", got)
	}
}

func TestCurrentPublishing(t *testing.T) {
	testHome(t)
	now := time.Now()
	p, _ := config.Path("publishing.json")
	if _, ok := status.Publishing(now); ok {
		t.Fatal("no mark, nothing posting")
	}
	status.WriteJSON(p, status.Mark{Job: "a1", What: "x", PID: os.Getpid(), Started: now})
	if _, ok := status.Publishing(now); !ok {
		t.Fatal("live mark not seen")
	}
	if _, ok := status.Publishing(now.Add(status.PublishingStale + time.Minute)); ok {
		t.Fatal("stale mark counted")
	}
	status.WriteJSON(p, status.Mark{Job: "a1", PID: 999999, Started: now})
	if _, ok := status.Publishing(now); ok {
		t.Fatal("mark from a dead process counted")
	}
}

func TestMarkPublishing(t *testing.T) {
	testHome(t)
	j := queue.NewJob(&post.Spec{Targets: []string{"instagram"}, Instagram: &post.InstagramOpts{Account: "nkyapsai", Caption: "My side project"}})
	markPublishing(j, true)
	m, ok := status.Publishing(time.Now())
	if !ok || m.Job != j.ID || !strings.Contains(m.What, "instagram:nkyapsai") {
		t.Fatalf("got %+v, %v", m, ok)
	}
	markPublishing(j, false)
	if _, ok := status.Publishing(time.Now()); ok {
		t.Fatal("mark not cleared")
	}
}

// A reinstall restarts the scheduler on purpose; that start isn't a crash.
func TestPlannedRestartSkipsCrashLoopGuard(t *testing.T) {
	testHome(t)
	store, _ := queue.Open()
	store.Add(queue.NewJob(&post.Spec{Targets: []string{"instagram"}, Instagram: &post.InstagramOpts{Account: "nkyapsai", Media: "/x/a.jpg"}}))
	now := time.Now()
	for i := range 6 {
		status.MarkPlannedRestart()
		crashLoopGuard(store, now.Add(time.Duration(i)*time.Second))
	}
	if p, _ := queue.Paused(); len(p) != 0 {
		t.Fatalf("planned restarts paused accounts: %v", p)
	}
	if status.PlannedRestart(time.Now()) {
		t.Fatal("the marker should be used up")
	}
}

func TestPlannedRestartExpires(t *testing.T) {
	testHome(t)
	status.MarkPlannedRestart()
	if status.PlannedRestart(time.Now().Add(5 * time.Minute)) {
		t.Fatal("an old marker shouldn't count")
	}
}

// Install waits for a post in progress, and holds new ones until released.
func TestQuiesceWaitsForPost(t *testing.T) {
	testHome(t)
	p, _ := config.Path("publishing.json")
	status.WriteJSON(p, status.Mark{Job: "a1", What: "x", PID: os.Getpid(), Started: time.Now()})
	go func() {
		time.Sleep(300 * time.Millisecond)
		os.Remove(p)
	}()
	start := time.Now()
	release, err := quiesce(false)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 300*time.Millisecond {
		t.Fatal("didn't wait for the post")
	}
	if !installing() {
		t.Fatal("new jobs should be held until release")
	}
	release()
	if installing() {
		t.Fatal("release should lift the hold")
	}
}

func TestQuiesceForceDoesNotWait(t *testing.T) {
	testHome(t)
	p, _ := config.Path("publishing.json")
	status.WriteJSON(p, status.Mark{Job: "a1", PID: os.Getpid(), Started: time.Now()})
	start := time.Now()
	release, err := quiesce(true)
	defer release()
	if err != nil || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("force should skip the wait: %v", err)
	}
}

func TestInstallingIgnoresOldMark(t *testing.T) {
	testHome(t)
	p, _ := config.Path("install.json")
	status.WriteJSON(p, time.Now().Add(-time.Hour))
	if installing() {
		t.Fatal("a mark from a dead install shouldn't hold the queue forever")
	}
}

func TestChecksumFor(t *testing.T) {
	sums := "aaa  postr_darwin_amd64.tar.gz\nbbb  postr_darwin_arm64.tar.gz\n"
	if got := checksumFor(sums, "postr_darwin_arm64.tar.gz"); got != "bbb" {
		t.Errorf("got %q", got)
	}
	if got := checksumFor(sums, "postr_darwin_arm64.tar"); got != "" {
		t.Errorf("partial name matched: %q", got)
	}
}

func TestUntarFile(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range map[string]string{"README.md": "readme", "postr": "binary"} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	zw.Close()
	got, err := untarFile(buf.Bytes(), "postr")
	if err != nil || string(got) != "binary" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := untarFile(buf.Bytes(), "missing"); err == nil {
		t.Fatal("missing file should error")
	}
}

// The docs site's CLI reference comes from this, so every command has to
// survive the parse with its wrapped flags.
func TestParseUsage(t *testing.T) {
	doc := parseUsage(usage)
	if doc.Summary == "" || len(doc.Env) == 0 {
		t.Fatalf("summary or env missing: %+v", doc)
	}
	for _, c := range doc.Commands {
		if !strings.HasPrefix(c.Usage, "postr") {
			t.Errorf("bad usage %q", c.Usage)
		}
	}
	var upload, update *helpCmd
	for i, c := range doc.Commands {
		if strings.HasPrefix(c.Usage, "postr yt upload") {
			upload = &doc.Commands[i]
		}
		if strings.HasPrefix(c.Usage, "postr update") {
			update = &doc.Commands[i]
		}
	}
	if upload == nil || !strings.Contains(upload.Usage, "--thumbnail IMG") || upload.Group != "yt" {
		t.Errorf("yt upload lost its wrapped flags: %+v", upload)
	}
	if update == nil || update.Desc == "" {
		t.Errorf("update missing or undescribed: %+v", update)
	}
	if strings.Count(usage, "\n  postr ") != len(doc.Commands) {
		t.Errorf("parsed %d commands, usage has %d", len(doc.Commands), strings.Count(usage, "\n  postr "))
	}
}

// 2026-12-15: the API was rate limited, so update used the redirect instead.
func TestTagFromURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/nkapila6/postr/releases/tag/v0.0.4":     "v0.0.4",
		"https://github.com/nkapila6/postr/releases/tag/v0.0.4?x=1": "",
		"https://github.com/nkapila6/postr/releases":                "",
		"https://github.com/nkapila6/postr/releases/tag/latest":     "",
		"": "",
	}
	for in, want := range cases {
		if got := tagFromURL(in); got != want {
			t.Errorf("tagFromURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// 2026-12-15: two different v0.0.4 builds both said "postr v0.0.4".
func TestVersionWithCommit(t *testing.T) {
	cases := []struct {
		rev   string
		dirty bool
		want  string
	}{
		{"19d00e7222942bbd8d197e6f5c23c1e43328f460", false, "v0.0.4 (19d00e7)"},
		{"19d00e7222942bbd8d197e6f5c23c1e43328f460", true, "v0.0.4 (19d00e7-dirty)"},
		{"", false, "v0.0.4"},
	}
	for _, c := range cases {
		if got := status.WithCommit("v0.0.4", status.ShortCommit(c.rev, c.dirty)); got != c.want {
			t.Errorf("rev %q dirty %v: got %q, want %q", c.rev, c.dirty, got, c.want)
		}
	}
	a := status.State{Version: "v0.0.4", Commit: "4f8dbfa"}
	b := status.State{Version: "v0.0.4", Commit: "19d00e7"}
	if a.Label() == b.Label() {
		t.Fatal("same version, different commits must not look the same")
	}
}

func TestSameBuild(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.0.4 (19d00e7)", "v0.0.4 (19d00e7)", true},
		{"v0.0.4 (19d00e7)", "v0.0.4 (4f8dbfa)", false},
		{"v0.0.4", "v0.0.4 (66f8874)", true}, // scheduler from before commits were recorded
		{"v0.0.3", "v0.0.4 (66f8874)", false},
	}
	for _, c := range cases {
		if got := status.SameBuild(c.a, c.b); got != c.want {
			t.Errorf("status.SameBuild(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// 2026-12-15: a post held as a duplicate showed as "failed".
func TestJobStateHeld(t *testing.T) {
	j := &queue.Job{Status: queue.Failed, Duplicate: true}
	if got := jobState(j); got != "held" {
		t.Fatalf("held duplicate shows as %q", got)
	}
	j.Duplicate = false
	if got := jobState(j); got != "failed" {
		t.Fatalf("plain failure shows as %q", got)
	}
}

// tiles in a row fill the width exactly, so rows line up edge to edge
func TestSpread(t *testing.T) {
	for _, c := range [][2]int{{158, 5}, {158, 4}, {100, 3}, {31, 1}} {
		ws := spread(c[0], c[1])
		sum := len(ws) - 1
		for _, w := range ws {
			sum += w
		}
		if sum != c[0] {
			t.Errorf("spread(%d, %d) = %v, uses %d columns", c[0], c[1], ws, sum)
		}
	}
}

// 2026-12-15: five tiles at 132 columns went 4 and 1, the last one stretched
func TestTileRowsBalance(t *testing.T) {
	tile := func(w int) string { return strings.Repeat("x", w) }
	var five []func(int) string
	for range 5 {
		five = append(five, tile)
	}
	rows := strings.Split(tileRows(132, 30, five), "\n")
	if len(rows) != 2 || strings.Count(rows[0], " ")+1 != 3 || strings.Count(rows[1], " ")+1 != 2 {
		t.Fatalf("want rows of 3 and 2, got %q", rows)
	}
}
