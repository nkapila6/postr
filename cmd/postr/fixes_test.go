package main

import (
	"context"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
)

func testHome(t *testing.T) {
	t.Helper()
	t.Setenv("POSTR_HOME", t.TempDir())
	t.Setenv("POSTR_NOTIFY", "off")
}

// bce8525: launchd's default PATH has no Homebrew dirs, so the daemon said
// "cloudflared not found" with cloudflared installed.
func TestAgentPathFindsTools(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "cloudflared"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	dirs := strings.Split(agentPath(), ":")
	if dirs[0] != bin {
		t.Errorf("cloudflared's dir should come first, got %v", dirs)
	}
	for _, want := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"} {
		if !contains(dirs, want) {
			t.Errorf("missing %s in %v", want, dirs)
		}
	}
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d] {
			t.Errorf("%s listed twice", d)
		}
		seen[d] = true
	}
}

func TestAgentPlistHasPath(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("POSTR_HOME", "/tmp/a&b") // escaped, or the plist breaks
	out := agentPlist("/opt/homebrew/bin/postr", "/tmp/postr.log")
	s := string(out)
	if !strings.Contains(s, "<key>PATH</key><string>/opt/homebrew/bin:") {
		t.Fatalf("no PATH in plist:\n%s", s)
	}
	if !strings.Contains(s, "/tmp/a&amp;b") {
		t.Fatalf("POSTR_HOME not escaped:\n%s", s)
	}
	d := xml.NewDecoder(strings.NewReader(s))
	d.Strict = true
	for {
		if _, err := d.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("plist isn't valid XML: %v", err)
		}
	}
}

// ae68e6d: a brew install keeps the stable bin/ link, since the Cellar path
// goes away on upgrade. Anything else resolves to the real file.
func TestAgentExe(t *testing.T) {
	root := t.TempDir()
	cellar := filepath.Join(root, "Cellar", "postr", "0.0.3", "bin", "postr")
	other := filepath.Join(root, "opt", "postr")
	for _, f := range []string{cellar, other} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, nil, 0o755)
	}
	brewLink := filepath.Join(root, "bin", "postr")
	otherLink := filepath.Join(root, "bin", "postr-other")
	os.MkdirAll(filepath.Dir(brewLink), 0o755)
	os.Symlink(cellar, brewLink)
	os.Symlink(other, otherLink)

	if got, err := agentExe(brewLink); err != nil || got != brewLink {
		t.Errorf("brew: got %q, %v; want the link %q", got, err, brewLink)
	}
	realOther, _ := filepath.EvalSymlinks(other)
	if got, err := agentExe(otherLink); err != nil || got != realOther {
		t.Errorf("non-brew: got %q, %v; want %q", got, err, realOther)
	}
	if _, err := agentExe("/var/folders/x/go-build123/b001/exe/postr"); err == nil {
		t.Error("a go run binary should be refused")
	}
}

// 9e92f3b: bootout returns before the job is gone, bootstrapping over it
// failed with "Bootstrap failed: 5".
func TestWaitUnloaded(t *testing.T) {
	n := 0
	if !waitUnloaded(func() bool { n++; return n < 4 }, time.Second, time.Millisecond) {
		t.Fatal("should report unloaded")
	}
	if n != 4 {
		t.Fatalf("polled %d times, want 4", n)
	}
	start := time.Now()
	if waitUnloaded(func() bool { return true }, 30*time.Millisecond, time.Millisecond) {
		t.Fatal("should time out")
	}
	if time.Since(start) > time.Second {
		t.Fatal("didn't stop at the timeout")
	}
}

// c350dcd, and tripped today by back to back reinstalls: 4 starts in 5
// minutes pauses every account with queued posts.
func TestCrashLoopGuard(t *testing.T) {
	testHome(t)
	store, err := queue.Open()
	if err != nil {
		t.Fatal(err)
	}
	j := queue.NewJob(&post.Spec{Targets: []string{"instagram"}, Instagram: &post.InstagramOpts{Account: "nkyapsai", Media: "/x/a.jpg"}})
	if err := store.Add(j); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range 3 {
		crashLoopGuard(store, now.Add(time.Duration(i)*time.Second))
	}
	if p, _ := queue.Paused(); len(p) != 0 {
		t.Fatalf("paused after 3 starts: %v", p)
	}
	crashLoopGuard(store, now.Add(3*time.Second))
	p, _ := queue.Paused()
	if _, ok := p["instagram:nkyapsai"]; !ok {
		t.Fatalf("not paused after 4 starts: %v", p)
	}
}

func TestCrashLoopGuardIgnoresOldStarts(t *testing.T) {
	testHome(t)
	store, _ := queue.Open()
	store.Add(queue.NewJob(&post.Spec{Targets: []string{"instagram"}, Instagram: &post.InstagramOpts{Account: "nkyapsai", Media: "/x/a.jpg"}}))
	now := time.Now()
	for i := range 4 {
		crashLoopGuard(store, now.Add(time.Duration(i)*2*time.Minute))
	}
	if p, _ := queue.Paused(); len(p) != 0 {
		t.Fatalf("starts spread over 6 minutes shouldn't pause: %v", p)
	}
}

// 2026-12-15: the real guard, offline. With no Instagram login the live
// lookup fails and the queue check alone has to hold the copy.
func TestDupeGuard(t *testing.T) {
	testHome(t)
	spec := post.Spec{Targets: []string{"instagram"}, Instagram: &post.InstagramOpts{
		Account: "nkyapsai", Caption: "My side project, 21 months later.",
		Carousel: []string{"/x/posts/14-mcpsurfr-journey/slide-01.png", "/x/posts/14-mcpsurfr-journey/slide-02.png"},
	}}
	done := queue.NewJob(&spec)
	done.Status = queue.Done
	done.Results["instagram"] = post.Result{ID: "18140751667733748"}
	queued := queue.NewJob(&spec)
	cp := queue.NewJob(&spec)

	if why := dupeGuard(context.Background(), cp, []*queue.Job{queued, cp}); why != "" {
		t.Fatalf("held by a queued copy: %s", why)
	}
	why := dupeGuard(context.Background(), cp, []*queue.Job{done, queued, cp})
	if !strings.Contains(why, done.ID) {
		t.Fatalf("not held by the posted job: %q", why)
	}

	// already posted to instagram, only linkedin left: instagram doesn't count
	partial := queue.NewJob(&spec)
	partial.Spec.Targets = []string{"instagram", "linkedin"}
	partial.Spec.LinkedIn = &post.LinkedInOpts{Text: "different"}
	partial.Results["instagram"] = post.Result{ID: "1"}
	if why := dupeGuard(context.Background(), partial, []*queue.Job{done, partial}); why != "" {
		t.Fatalf("held for a platform it isn't posting to: %s", why)
	}
}

// 2026-12-15: "Post again" stayed on the review after queueing, and every
// extra enter queued another copy. Four presses, four posts.
func TestReviewSendsOnce(t *testing.T) {
	sends := 0
	m := &app{}
	m.review(review{send: func() tea.Cmd { sends++; return nil }, back: scrMain})
	for range 4 {
		m.updateReview(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	if sends != 1 {
		t.Fatalf("sent %d times, want 1", sends)
	}
	if m.scr != scrMain {
		t.Fatalf("still on screen %v after sending", m.scr)
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
