package tunnel

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fake registers a provider that runs sh with script, which gets PORT set to
// the local server's port. It prints a plain http URL so no network is needed.
func fake(t *testing.T, name, script string, start time.Duration) {
	t.Helper()
	providers[name] = provider{
		name: name, bin: "sh", install: "it's sh",
		args: func(port string) []string { return []string{"-c", "PORT=" + port + "; " + script} },
		url: func(port string) *regexp.Regexp {
			return regexp.MustCompile(`http://127\.0\.0\.1:` + port)
		},
		ready: "READY", start: start, up: 5 * time.Second,
	}
	t.Cleanup(func() { delete(providers, name) })
}

const good = `echo "http://127.0.0.1:$PORT"; echo READY; exec sleep 30`

func order(t *testing.T, names ...string) {
	t.Helper()
	old := Order
	Order = func() []string { return names }
	t.Cleanup(func() { Order = old })
}

func file(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "clip.txt")
	if err := os.WriteFile(p, []byte("clip"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func get(t *testing.T, u string) string {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatalf("GET %s: %v", u, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: HTTP %d", u, resp.StatusCode)
	}
	return string(b)
}

func TestFallsBackWhenFirstExits(t *testing.T) {
	fake(t, "dies", `echo boom; exit 1`, 5*time.Second)
	fake(t, "works", good, 5*time.Second)
	order(t, "dies", "works")
	f := file(t)

	tn, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	defer tn.Close()
	if tn.Provider != "works" {
		t.Fatalf("provider = %q, want works", tn.Provider)
	}
	if got := get(t, tn.URLs[f]); got != "clip" {
		t.Fatalf("body = %q", got)
	}
	if tn.Fetches() != 1 {
		t.Fatalf("fetches = %d, want 1", tn.Fetches())
	}
}

func TestFirstInOrderWins(t *testing.T) {
	fake(t, "a", good, 5*time.Second)
	fake(t, "b", good, 5*time.Second)
	for _, want := range []string{"a", "b"} {
		other := map[string]string{"a": "b", "b": "a"}[want]
		order(t, want, other)
		tn, err := Open(context.Background(), file(t))
		if err != nil {
			t.Fatal(err)
		}
		tn.Close()
		if tn.Provider != want {
			t.Fatalf("order %s,%s used %q", want, other, tn.Provider)
		}
	}
}

func TestSilentProviderTimesOut(t *testing.T) {
	fake(t, "silent", `exec sleep 30`, time.Second)
	fake(t, "works", good, 5*time.Second)
	order(t, "silent", "works")

	start := time.Now()
	tn, err := Open(context.Background(), file(t))
	if err != nil {
		t.Fatal(err)
	}
	defer tn.Close()
	if tn.Provider != "works" {
		t.Fatalf("provider = %q, want works", tn.Provider)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("took %s; the silent one should give up after 1s", d)
	}
}

func TestErrorsNameEachProvider(t *testing.T) {
	fake(t, "dies", `echo boom; exit 1`, 5*time.Second)
	fake(t, "silent", `exec sleep 30`, 500*time.Millisecond)
	order(t, "dies", "silent")

	_, err := Open(context.Background(), file(t))
	if err == nil {
		t.Fatal("want an error")
	}
	for _, s := range []string{"dies: exited before it was up: boom", "silent: didn't come up within 500ms"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q is missing %q", err, s)
		}
	}
}

func TestNothingEnabled(t *testing.T) {
	for _, names := range [][]string{{}, {""}, {"nope", "also-nope"}} {
		order(t, names...)
		_, err := Open(context.Background(), file(t))
		if err == nil || !strings.Contains(err.Error(), "no tunnels enabled") {
			t.Errorf("order %q: err = %v, want no tunnels enabled", names, err)
		}
	}
}

func TestUnknownNamesAreSkipped(t *testing.T) {
	fake(t, "works", good, 5*time.Second)
	order(t, "nope", " works ")
	tn, err := Open(context.Background(), file(t))
	if err != nil {
		t.Fatal(err)
	}
	tn.Close()
	if tn.Provider != "works" {
		t.Fatalf("provider = %q", tn.Provider)
	}
}

func TestCloseStopsEverything(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	fake(t, "works", `echo $$ > `+pidFile+`; `+good, 5*time.Second)
	order(t, "works")
	f := file(t)

	tn, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	tn.Close()

	if err := syscall.Kill(pid, 0); err == nil {
		t.Errorf("provider process %d still running after Close", pid)
	}
	if resp, err := http.Get(tn.URLs[f]); err == nil {
		resp.Body.Close()
		t.Error("file server still answering after Close")
	}
}

func TestCancelStops(t *testing.T) {
	fake(t, "silent", `exec sleep 30`, 30*time.Second)
	order(t, "silent")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Open(ctx, file(t)); err != context.DeadlineExceeded {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %s to notice the cancel", d)
	}
}

// Lines copied from real runs on 2026-12-30/31.
func TestURLPatterns(t *testing.T) {
	cases := []struct {
		provider, port, line, want string
	}{
		{"devtunnel", "8000", "Connect via browser: https://09d9jvb5.inc1.devtunnels.ms:8000, https://09d9jvb5-8000.inc1.devtunnels.ms",
			"https://09d9jvb5-8000.inc1.devtunnels.ms"},
		{"devtunnel", "8000", "Inspect network activity: https://09d9jvb5-8000-inspect.inc1.devtunnels.ms", ""},
		{"devtunnel", "8000", "Connect via browser: https://09d9jvb5.inc1.devtunnels.ms:8000", ""},
		{"devtunnel", "52686", "Connect via browser: https://455j6lnf.inc1.devtunnels.ms:52686, https://455j6lnf-52686.inc1.devtunnels.ms",
			"https://455j6lnf-52686.inc1.devtunnels.ms"},
		{"devtunnel", "8000", "https://455j6lnf-52686.inc1.devtunnels.ms", ""}, // another port
		{"cloudflared", "8000", "2026-12-30T09:27:58Z INF |  https://merchants-raise-mentioned-saskatchewan.trycloudflare.com                          |",
			"https://merchants-raise-mentioned-saskatchewan.trycloudflare.com"},
		{"cloudflared", "8000", "2026-12-30T09:27:53Z INF Requesting new quick Tunnel on trycloudflare.com...", ""},
		{"cloudflared", "8000", "2026-12-30T09:27:58Z INF Starting metrics server on 127.0.0.1:20241/metrics", ""},
	}
	for _, c := range cases {
		got := providers[c.provider].url(c.port).FindString(c.line)
		if got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.provider, c.line, got, c.want)
		}
	}
}

func TestEveryNameHasAProvider(t *testing.T) {
	for _, n := range Names {
		if _, ok := providers[n]; !ok {
			t.Errorf("%s is in Names but has no provider", n)
		}
	}
}

func TestCheck(t *testing.T) {
	if err := Check("nope"); err == nil || !strings.Contains(err.Error(), "unknown tunnel") {
		t.Errorf("unknown: err = %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	for _, n := range Names {
		if err := Check(n); err == nil || !strings.Contains(err.Error(), "not installed") {
			t.Errorf("%s with empty PATH: err = %v", n, err)
		}
	}
}

// TestLiveDevtunnel opens a real Dev Tunnel. It needs devtunnel installed and
// logged in, and the network: POSTR_LIVE_TUNNEL=1 go test ./internal/tunnel
func TestLiveDevtunnel(t *testing.T) {
	if os.Getenv("POSTR_LIVE_TUNNEL") == "" {
		t.Skip("set POSTR_LIVE_TUNNEL=1 to open a real devtunnel")
	}
	order(t, "devtunnel")
	f := file(t)
	tn, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	defer tn.Close()
	// what Meta's fetcher sends; Accept without text/html skips the warning page
	req, _ := http.NewRequest("GET", tn.URLs[f], nil)
	req.Header.Set("User-Agent", "facebookexternalhit/1.1")
	req.Header.Set("Accept", "*/*")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(b) != "clip" {
		t.Fatalf("HTTP %d %q", resp.StatusCode, b)
	}
}
