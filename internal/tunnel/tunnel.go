// Package tunnel gives local files a short-lived public https URL, for APIs like
// Instagram's that fetch media from a URL instead of taking an upload.
//
// It serves the files from 127.0.0.1 and puts a tunnel service in front, trying
// each one in Order until one answers. Each file gets a random path so the URL
// can't be guessed, and everything goes away on Close.
package tunnel

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

// Names is every supported provider.
var Names = []string{"devtunnel", "cloudflared"}

// Order says which providers to try, first to last. main points it at the
// "tunnels" setting.
var Order = func() []string { return Names }

type provider struct {
	name, bin, install string
	args               func(port string) []string
	url                func(port string) *regexp.Regexp
	ready              string        // a line that means it's connected
	start              time.Duration // to print the URL and connect
	up                 time.Duration // for the URL to answer
}

var providers = map[string]provider{
	// Microsoft Dev Tunnels: fast (11 MB/s in testing) and reachable at once.
	// Needs `devtunnel user login -g` once; temporary tunnels are deleted on exit.
	"devtunnel": {
		name: "devtunnel", bin: "devtunnel", install: "brew install --cask devtunnel, then devtunnel user login -g",
		args: func(port string) []string { return []string{"host", "-p", port, "-a"} },
		url: func(port string) *regexp.Regexp {
			return regexp.MustCompile(`https://[a-z0-9-]+-` + port + `\.[a-z0-9.-]+\.devtunnels\.ms`)
		},
		ready: "Ready to accept connections", start: 45 * time.Second, up: 60 * time.Second,
	},
	// cloudflared quick tunnel: no account. Since Dec 2026 its DNS record can
	// take minutes to appear (108s in testing), hence the long up wait.
	"cloudflared": {
		name: "cloudflared", bin: "cloudflared", install: "brew install cloudflared",
		args: func(port string) []string {
			return []string{"tunnel", "--no-autoupdate", "--url", "http://127.0.0.1:" + port}
		},
		url:   func(string) *regexp.Regexp { return regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`) },
		ready: "Registered tunnel connection", start: 90 * time.Second, up: 10 * time.Minute,
	},
}

type Tunnel struct {
	URLs     map[string]string // local path -> public URL
	Provider string
	srv      *http.Server
	stop     func() // kills the tunnel process and waits for it
	fetched  atomic.Int64
}

// Open serves files publicly until Close. It tries each provider in Order and
// returns once one's URL actually answers.
func Open(ctx context.Context, files ...string) (*Tunnel, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	t := &Tunnel{URLs: map[string]string{}}
	mux := http.NewServeMux()
	paths := map[string]string{}
	for _, f := range files {
		b := make([]byte, 16)
		rand.Read(b)
		p := "/" + hex.EncodeToString(b) + "/" + filepath.Base(f)
		paths[f] = p
		file := f
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			t.fetched.Add(1)
			log.Printf("tunnel: %s fetched %s", r.Header.Get("User-Agent"), filepath.Base(file))
			http.ServeFile(w, r, file) // handles Range requests, which Meta's fetcher uses
		})
	}
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	t.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 30 * time.Second}
	go t.srv.Serve(ln)
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	var errs []string
	for _, name := range Order() {
		p, ok := providers[strings.TrimSpace(name)]
		if !ok {
			continue
		}
		base, stop, err := p.open(ctx, port)
		if err != nil {
			if ctx.Err() != nil {
				t.srv.Close()
				return nil, ctx.Err()
			}
			log.Printf("tunnel: %s didn't work (%v), trying the next one", p.name, err)
			errs = append(errs, p.name+": "+err.Error())
			continue
		}
		t.stop, t.Provider = stop, p.name
		for f, path := range paths {
			t.URLs[f] = base + path
		}
		log.Printf("tunnel: serving %d file(s) at %s via %s", len(files), base, p.name)
		return t, nil
	}
	t.srv.Close()
	if len(errs) == 0 {
		return nil, errors.New("no tunnels enabled: postr config set tunnels devtunnel,cloudflared")
	}
	return nil, errors.New("no tunnel came up: " + strings.Join(errs, "; "))
}

// open starts one provider and waits until its URL answers.
func (p provider) open(ctx context.Context, port string) (string, func(), error) {
	bin, err := exec.LookPath(p.bin)
	if err != nil {
		return "", nil, fmt.Errorf("%s not found: %s", p.bin, p.install)
	}
	cmd := exec.Command(bin, p.args(port)...)
	// devtunnel prints its URL on stdout, cloudflared on stderr
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return "", nil, err
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); pw.Close(); close(exited) }()
	stop := func() {
		cmd.Process.Kill()
		<-exited
	}

	re := p.url(port)
	found := make(chan string, 1)
	ready := make(chan struct{}, 1)
	var last atomic.Value          // last line, for the error if it exits early
	drained := make(chan struct{}) // output read to the end: the process is gone
	go func() {
		defer close(drained)
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			line := sc.Text()
			if strings.TrimSpace(line) != "" {
				last.Store(line)
			}
			if m := re.FindString(line); m != "" {
				select {
				case found <- m:
				default:
				}
			}
			if strings.Contains(line, p.ready) {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		}
		io.Copy(io.Discard, pr) // keep draining so the tool never blocks on output
	}()

	var base string
	readyCh := (<-chan struct{})(ready)
	timeout := time.After(p.start)
	for base == "" || readyCh != nil {
		select {
		case base = <-found:
		case <-readyCh:
			readyCh = nil
		case <-drained:
			<-exited
			l, _ := last.Load().(string)
			return "", nil, fmt.Errorf("exited before it was up: %s", strings.TrimSpace(l))
		case <-timeout:
			stop()
			return "", nil, fmt.Errorf("didn't come up within %s", p.start)
		case <-ctx.Done():
			stop()
			return "", nil, ctx.Err()
		}
	}
	if err := waitUp(ctx, base+"/ping", p.up); err != nil {
		stop()
		return "", nil, err
	}
	return base, stop, nil
}

// probe resolves through 1.1.1.1 directly. The system resolver caches the
// "no such host" it gets if asked before a brand-new hostname exists, which
// would make a working tunnel look dead for minutes.
var probe = &http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{DialContext: (&net.Dialer{
		Resolver: &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "1.1.1.1:53")
		}},
	}).DialContext},
}

func waitUp(ctx context.Context, u string, within time.Duration) error {
	deadline := time.Now().Add(within)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		resp, err := probe.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("tunnel URL never came up within %s: %v", within, err)
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Check says whether a provider looks usable, for postr doctor.
func Check(name string) error {
	p, ok := providers[name]
	if !ok {
		return fmt.Errorf("unknown tunnel %q", name)
	}
	if _, err := exec.LookPath(p.bin); err != nil {
		return fmt.Errorf("not installed: %s", p.install)
	}
	if name == "devtunnel" {
		out, _ := exec.Command(p.bin, "user", "show").CombinedOutput()
		if !strings.Contains(string(out), "Logged in") {
			return errors.New("not logged in: devtunnel user login -g")
		}
	}
	return nil
}

// Fetches counts how many times the files were requested, for error messages.
func (t *Tunnel) Fetches() int64 { return t.fetched.Load() }

func (t *Tunnel) Close() {
	if t.stop != nil {
		t.stop()
	}
	if t.srv != nil {
		t.srv.Close()
	}
}
