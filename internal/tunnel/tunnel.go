// Package tunnel gives local files a short-lived public https URL, for APIs like
// Instagram's that fetch media from a URL instead of accepting an upload.
//
// It serves the files from 127.0.0.1 and runs a Cloudflare quick tunnel
// (`cloudflared tunnel --url`, no account needed) in front of that. Each file
// sits under a random path, and everything shuts down when Close is called.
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

type Tunnel struct {
	URLs    map[string]string // local path -> public URL
	srv     *http.Server
	cmd     *exec.Cmd
	fetched atomic.Int64
}

var quickURL = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

// Open serves files publicly until Close. It waits until the URL actually answers,
// since a fresh quick tunnel takes a few seconds to resolve.
func Open(ctx context.Context, files ...string) (*Tunnel, error) {
	bin, err := exec.LookPath("cloudflared")
	if err != nil {
		return nil, errors.New("cloudflared not found: brew install cloudflared")
	}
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

	t.cmd = exec.Command(bin, "tunnel", "--no-autoupdate", "--url", "http://"+ln.Addr().String())
	stderr, err := t.cmd.StderrPipe()
	if err != nil {
		t.srv.Close()
		return nil, err
	}
	if err := t.cmd.Start(); err != nil {
		t.srv.Close()
		return nil, err
	}
	found := make(chan string, 1)
	registered := make(chan struct{}, 1)
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			line := sc.Text()
			if m := quickURL.FindString(line); m != "" {
				select {
				case found <- m:
				default:
				}
			}
			if strings.Contains(line, "Registered tunnel connection") {
				select {
				case registered <- struct{}{}:
				default:
				}
			}
		}
	}()

	var base string
	timeout := time.After(45 * time.Second)
	for base == "" || registered != nil {
		select {
		case base = <-found:
		case <-registered:
			registered = nil
		case <-timeout:
			t.Close()
			return nil, errors.New("cloudflared didn't come up within 45s")
		case <-ctx.Done():
			t.Close()
			return nil, ctx.Err()
		}
	}
	for f, p := range paths {
		t.URLs[f] = base + p
	}
	if err := waitUp(ctx, base+"/ping"); err != nil {
		t.Close()
		return nil, err
	}
	log.Printf("tunnel: serving %d file(s) at %s", len(files), base)
	return t, nil
}

// probe resolves through 1.1.1.1 directly. The system resolver caches the
// "no such host" it gets if asked before the brand-new hostname exists, which
// would make a working tunnel look dead for minutes.
var probe = &http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{DialContext: (&net.Dialer{
		Resolver: &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "1.1.1.1:53")
		}},
	}).DialContext},
}

func waitUp(ctx context.Context, u string) error {
	deadline := time.Now().Add(60 * time.Second)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		resp, err := probe.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("tunnel URL never came up: %v", err)
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Fetches counts how many times the files were requested, for error messages.
func (t *Tunnel) Fetches() int64 { return t.fetched.Load() }

func (t *Tunnel) Close() {
	if t.cmd != nil && t.cmd.Process != nil {
		t.cmd.Process.Kill()
		t.cmd.Wait()
	}
	if t.srv != nil {
		t.srv.Close()
	}
}
