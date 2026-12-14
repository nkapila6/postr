// Package oauth implements the OAuth 2.0 authorization code flow for a CLI:
// open a browser, catch the redirect on localhost, swap the code for tokens.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nkapila6/postr/internal/secret"
)

// Provider describes one OAuth server. Everything platform specific lives here
// so the flow itself stays generic.
type Provider struct {
	Name     string
	AuthURL  string
	TokenURL string
	Scopes   []string
	// PKCE adds a code_verifier so an intercepted code is useless on its own.
	PKCE bool
	// RedirectURL must exactly match what's registered with the provider.
	// Empty means "any free port on 127.0.0.1", which Google allows for desktop apps.
	RedirectURL string
	AuthParams  map[string]string
}

// Token is what we persist. Client credentials are stored alongside so the
// daemon can refresh without needing the shell environment.
type Token struct {
	Provider      string    `json:"provider"`
	ClientID      string    `json:"client_id"`
	ClientSecret  string    `json:"client_secret"`
	TokenURL      string    `json:"token_url"`
	AccessToken   string    `json:"access_token"`
	RefreshToken  string    `json:"refresh_token,omitempty"`
	Expiry        time.Time `json:"expiry"`
	RefreshExpiry time.Time `json:"refresh_expiry,omitzero"`
	// Subject is the platform's id for the logged-in account, e.g. a LinkedIn person URN.
	Subject string `json:"subject,omitempty"`
	// Label is a human name for the account, e.g. "Luxtron" or "@postgradprocess".
	Label string `json:"label,omitempty"`
	// Keychain means the secrets live in the macOS Keychain and this file is just the index.
	Keychain bool `json:"keychain,omitempty"`
}

// ErrReauth means the token is dead and only a fresh browser login will fix it.
var ErrReauth = errors.New("login expired")

type tokenResponse struct {
	AccessToken           string `json:"access_token"`
	RefreshToken          string `json:"refresh_token"`
	ExpiresIn             int64  `json:"expires_in"`
	RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
	Error                 string `json:"error"`
	ErrorDescription      string `json:"error_description"`
}

// Login runs the interactive browser flow and returns a fresh token.
func Login(ctx context.Context, p Provider, clientID, clientSecret string) (*Token, error) {
	ln, redirect, err := listen(p.RedirectURL)
	if err != nil {
		return nil, err
	}
	defer ln.Close()

	state := randString(16)
	verifier := randString(32)

	q := url.Values{
		"response_type": {"code"},
		"client_id":     {clientID},
		"redirect_uri":  {redirect},
		"scope":         {strings.Join(p.Scopes, " ")},
		"state":         {state},
	}
	if p.PKCE {
		sum := sha256.Sum256([]byte(verifier))
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		q.Set("code_challenge_method", "S256")
	}
	for k, v := range p.AuthParams {
		q.Set(k, v)
	}
	authURL := p.AuthURL + "?" + q.Encode()

	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)

	cbPath := "/"
	if u, err := url.Parse(redirect); err == nil && u.Path != "" {
		cbPath = u.Path
	}
	mux := http.NewServeMux()
	mux.HandleFunc(cbPath, func(w http.ResponseWriter, r *http.Request) {
		v := r.URL.Query()
		var res result
		switch {
		case v.Get("state") != state:
			// a mismatched state means this redirect wasn't started by us
			res.err = errors.New("state mismatch, possible CSRF")
		case v.Get("error") != "":
			res.err = fmt.Errorf("%s: %s", v.Get("error"), v.Get("error_description"))
		default:
			res.code = v.Get("code")
		}
		if res.err != nil {
			http.Error(w, res.err.Error(), http.StatusBadRequest)
		} else {
			fmt.Fprintln(w, "postr: login complete, you can close this tab.")
		}
		select {
		case done <- res:
		default:
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()

	fmt.Fprintf(os.Stderr, "Opening browser for %s login. If it doesn't open, visit:\n\n%s\n\n", p.Name, authURL)
	OpenBrowser(authURL)

	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(5 * time.Minute):
		return nil, errors.New("timed out waiting for browser login")
	}
	if res.err != nil {
		return nil, res.err
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {res.code},
		"redirect_uri":  {redirect},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
	}
	if p.PKCE {
		form.Set("code_verifier", verifier)
	}
	tr, err := postToken(ctx, p.TokenURL, form)
	if err != nil {
		return nil, err
	}
	t := &Token{
		Provider:     p.Name,
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenURL:     p.TokenURL,
	}
	t.apply(tr)
	return t, nil
}

func (t *Token) apply(tr *tokenResponse) {
	now := time.Now()
	t.AccessToken = tr.AccessToken
	t.Expiry = now.Add(time.Duration(tr.ExpiresIn) * time.Second)
	// Google omits refresh_token on refresh, so keep the old one
	if tr.RefreshToken != "" {
		t.RefreshToken = tr.RefreshToken
	}
	if tr.RefreshTokenExpiresIn > 0 {
		t.RefreshExpiry = now.Add(time.Duration(tr.RefreshTokenExpiresIn) * time.Second)
	}
}

func (t *Token) refresh(ctx context.Context) error {
	if t.RefreshToken == "" {
		return ErrReauth
	}
	if !t.RefreshExpiry.IsZero() && time.Now().After(t.RefreshExpiry) {
		return ErrReauth
	}
	tr, err := postToken(ctx, t.TokenURL, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {t.RefreshToken},
		"client_id":     {t.ClientID},
		"client_secret": {t.ClientSecret},
	})
	if err != nil {
		return err
	}
	t.apply(tr)
	return nil
}

func postToken(ctx context.Context, tokenURL string, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var tr tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil, fmt.Errorf("token endpoint: HTTP %d, unreadable body: %w", resp.StatusCode, err)
	}
	if tr.Error != "" || resp.StatusCode != http.StatusOK {
		if tr.Error == "invalid_grant" {
			return nil, fmt.Errorf("%w: %s", ErrReauth, tr.ErrorDescription)
		}
		return nil, fmt.Errorf("token endpoint: HTTP %d %s: %s", resp.StatusCode, tr.Error, tr.ErrorDescription)
	}
	return &tr, nil
}

func listen(redirect string) (net.Listener, string, error) {
	if redirect == "" {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, "", err
		}
		return ln, fmt.Sprintf("http://%s/", ln.Addr()), nil
	}
	u, err := url.Parse(redirect)
	if err != nil {
		return nil, "", fmt.Errorf("bad redirect url %q: %w", redirect, err)
	}
	ln, err := net.Listen("tcp", u.Host)
	if err != nil {
		return nil, "", fmt.Errorf("can't listen on %s (is something else using the port?): %w", u.Host, err)
	}
	return ln, redirect, nil
}

// OpenBrowser opens u in the default browser. POSTR_NO_BROWSER turns it off.
func OpenBrowser(u string) {
	// for tiling WMs, ssh sessions, or anyone who'd rather click the printed link
	if os.Getenv("POSTR_NO_BROWSER") != "" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start() // best effort, the URL is printed anyway
}

func randString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Save stores the token. On macOS the secrets go to the Keychain and the file keeps
// only what listing accounts needs (names, expiry), so ls-ing the state dir leaks nothing.
func Save(path string, t *Token) error {
	disk := *t
	if secret.Available() {
		full := *t
		full.Keychain = false
		b, err := json.Marshal(full)
		if err != nil {
			return err
		}
		if err := secret.Put(keyName(path), b); err != nil {
			return err
		}
		disk.Keychain = true
		disk.AccessToken, disk.RefreshToken, disk.ClientSecret = "", "", ""
	}
	return writeFile(path, &disk)
}

func keyName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".json")
}

// writeFile writes atomically with owner-only permissions.
func writeFile(path string, t *Token) error {
	data, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".token-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// rename is atomic, so a crash mid-write never leaves a half-written token
	return os.Rename(tmp.Name(), path)
}

// Load reads a saved token.
func Load(path string) (*Token, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t Token
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if t.Keychain {
		b, err := secret.Get(keyName(path))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrReauth, err)
		}
		var full Token
		if err := json.Unmarshal(b, &full); err != nil {
			return nil, fmt.Errorf("keychain %s: %w", keyName(path), err)
		}
		return &full, nil
	}
	return &t, nil
}

// LoadInfo reads only the on-disk index: names and expiry, no secrets, no keychain access.
func LoadInfo(path string) (*Token, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t Token
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &t, nil
}

// Source hands out valid access tokens, refreshing and persisting as needed.
// Safe for concurrent use.
type Source struct {
	path string
	mu   sync.Mutex
	tok  *Token
}

// NewSource loads the token at path. hint is shown when the user must log in again.
func NewSource(path string) (*Source, error) {
	t, err := Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: not logged in", ErrReauth)
		}
		return nil, err
	}
	return &Source{path: path, tok: t}, nil
}

// Subject returns the stored account id.
func (s *Source) Subject() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tok.Subject
}

// AccessToken returns a token valid for at least another minute.
func (s *Source) AccessToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tok.AccessToken != "" && time.Until(s.tok.Expiry) > time.Minute {
		return s.tok.AccessToken, nil
	}
	if err := s.tok.refresh(ctx); err != nil {
		return "", err
	}
	if err := Save(s.path, s.tok); err != nil {
		return "", fmt.Errorf("saving refreshed token: %w", err)
	}
	return s.tok.AccessToken, nil
}

// Client returns an http.Client that adds the bearer token to every request.
// timeout 0 means none, which uploads need.
func (s *Source) Client(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: &bearer{src: s, base: http.DefaultTransport},
	}
}

type bearer struct {
	src  *Source
	base http.RoundTripper
}

func (b *bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	tok, err := b.src.AccessToken(req.Context())
	if err != nil {
		return nil, err
	}
	// RoundTrippers must not mutate the caller's request, so clone first
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+tok)
	return b.base.RoundTrip(r)
}
