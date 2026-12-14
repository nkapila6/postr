// Package instagram publishes to Instagram professional accounts through the
// Instagram API with Instagram Login (graph.instagram.com).
//
// Instagram fetches media from a URL rather than taking an upload. Reels first try
// Meta's direct upload (rupload); if this login type doesn't allow that, and for
// every image, the file gets a temporary public URL through internal/tunnel.
package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/oauth"
)

func base() string {
	return "https://graph.instagram.com/" + config.Env("v27.0", "POSTR_IG_VERSION")
}

// APIError is the Graph API error envelope.
type APIError struct {
	Status  int
	Code    int
	Subcode int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("instagram: HTTP %d code %d/%d: %s", e.Status, e.Code, e.Subcode, e.Message)
}

func readError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var env struct {
		Error struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
			Subcode int    `json:"error_subcode"`
		} `json:"error"`
	}
	e := &APIError{Status: resp.StatusCode, Message: strings.TrimSpace(string(body))}
	if json.Unmarshal(body, &env) == nil && env.Error.Message != "" {
		e.Message, e.Code, e.Subcode = env.Error.Message, env.Error.Code, env.Error.Subcode
	}
	if e.Code == 190 { // OAuthException: token expired or revoked
		return fmt.Errorf("%w: %v", oauth.ErrReauth, e)
	}
	return e
}

// --- accounts and tokens ---

func tokenPath(account string) (string, error) { return config.Path("instagram-" + account + ".json") }

type Account struct {
	Name     string
	Username string
	Expires  time.Time
}

func Accounts() ([]Account, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "instagram-*.json"))
	var out []Account
	for _, p := range paths {
		t, err := oauth.LoadInfo(p)
		if err != nil {
			continue
		}
		out = append(out, Account{
			Name:     strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), "instagram-"), ".json"),
			Username: t.Label, Expires: t.Expiry,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func Resolve(account string) (string, error) {
	if account != "" {
		return account, nil
	}
	if a := os.Getenv("POSTR_IG_ACCOUNT"); a != "" {
		return a, nil
	}
	accs, err := Accounts()
	if err != nil {
		return "", err
	}
	switch len(accs) {
	case 0:
		return "", fmt.Errorf("%w: no Instagram account yet, run postr auth instagram --account NAME", oauth.ErrReauth)
	case 1:
		return accs[0].Name, nil
	}
	names := make([]string, len(accs))
	for i, a := range accs {
		names[i] = a.Name
	}
	return "", fmt.Errorf("several Instagram accounts (%s), pick one with -a NAME", strings.Join(names, ", "))
}

// Client holds one account's token. Instagram tokens have no refresh token:
// a long-lived token is itself swapped for a fresh 60-day one.
type Client struct {
	Account string
	path    string
	mu      sync.Mutex
	tok     *oauth.Token
	hc      *http.Client
}

func Open(account string) (*Client, error) {
	name, err := Resolve(account)
	if err != nil {
		return nil, err
	}
	p, err := tokenPath(name)
	if err != nil {
		return nil, err
	}
	t, err := oauth.Load(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: instagram account %q isn't logged in", oauth.ErrReauth, name)
		}
		return nil, err
	}
	return &Client{Account: name, path: p, tok: t, hc: &http.Client{Timeout: 2 * time.Minute}}, nil
}

// Login checks a dashboard token, upgrades it to long-lived if needed, and saves it.
func Login(ctx context.Context, account, token, appSecret string) (*oauth.Token, error) {
	t := &oauth.Token{Provider: "instagram", AccessToken: token, Expiry: time.Now().Add(60 * 24 * time.Hour)}
	if appSecret != "" {
		// a short-lived token (from your own OAuth flow) becomes a 60-day one
		if lt, exp, err := exchange(ctx, token, appSecret); err == nil {
			t.AccessToken, t.Expiry = lt, exp
		}
	}
	p, err := tokenPath(account)
	if err != nil {
		return nil, err
	}
	c := &Client{Account: account, path: p, tok: t, hc: &http.Client{Timeout: time.Minute}}
	me, err := c.Me(ctx)
	if err != nil {
		return nil, err
	}
	t.Subject, t.Label = me.ID, "@"+me.Username
	// learn the real expiry: refreshing returns expires_in (fails harmlessly if the token is under 24h old)
	if lt, exp, err := refresh(ctx, t.AccessToken); err == nil {
		t.AccessToken, t.Expiry = lt, exp
	}
	return t, oauth.Save(p, t)
}

func exchange(ctx context.Context, short, secret string) (string, time.Time, error) {
	q := url.Values{"grant_type": {"ig_exchange_token"}, "client_secret": {secret}, "access_token": {short}}
	return tokenCall(ctx, "https://graph.instagram.com/access_token?"+q.Encode())
}

func refresh(ctx context.Context, long string) (string, time.Time, error) {
	q := url.Values{"grant_type": {"ig_refresh_token"}, "access_token": {long}}
	return tokenCall(ctx, "https://graph.instagram.com/refresh_access_token?"+q.Encode())
}

func tokenCall(ctx context.Context, u string) (string, time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, readError(resp)
	}
	var v struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", time.Time{}, err
	}
	return v.AccessToken, time.Now().Add(time.Duration(v.ExpiresIn) * time.Second), nil
}

// token returns a usable token, refreshing once it's past its first 10 days.
// Refreshing needs the token to be at least 24h old and not expired, so this
// window is always safe, and any use (including the daemon's daily check) keeps it alive.
func (c *Client) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().After(c.tok.Expiry) {
		return "", fmt.Errorf("%w: instagram %s token expired %s", oauth.ErrReauth, c.Account, c.tok.Expiry.Format("Jan 02"))
	}
	if time.Until(c.tok.Expiry) < 50*24*time.Hour {
		if lt, exp, err := refresh(ctx, c.tok.AccessToken); err == nil {
			c.tok.AccessToken, c.tok.Expiry = lt, exp
			if err := oauth.Save(c.path, c.tok); err != nil {
				return "", err
			}
		}
	}
	return c.tok.AccessToken, nil
}

// KeepAlive refreshes the token if it's due. The daemon calls it daily so
// accounts you rarely post to don't quietly expire.
func (c *Client) KeepAlive(ctx context.Context) error {
	_, err := c.token(ctx)
	return err
}

func (c *Client) Expiry() time.Time { return c.tok.Expiry }

func (c *Client) userID() string { return c.tok.Subject }

// --- requests ---

func (c *Client) do(ctx context.Context, method, path string, params url.Values, out any) error {
	tok, err := c.token(ctx)
	if err != nil {
		return err
	}
	u := base() + path
	var body io.Reader
	if method == http.MethodGet {
		if len(params) > 0 {
			u += "?" + params.Encode()
		}
	} else if params != nil {
		body = strings.NewReader(params.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return readError(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type Me struct {
	ID, Username, AccountType string
}

func (c *Client) Me(ctx context.Context) (Me, error) {
	// the docs show this both bare and wrapped in "data", so accept either
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/me", url.Values{"fields": {"user_id,username,account_type"}}, &raw); err != nil {
		return Me{}, err
	}
	type me struct {
		UserID      string `json:"user_id"`
		Username    string `json:"username"`
		AccountType string `json:"account_type"`
	}
	var m me
	var wrapped struct{ Data []me }
	if json.Unmarshal(raw, &wrapped) == nil && len(wrapped.Data) > 0 {
		m = wrapped.Data[0]
	} else if err := json.Unmarshal(raw, &m); err != nil {
		return Me{}, err
	}
	if m.UserID == "" {
		return Me{}, errors.New("instagram: /me returned no user_id")
	}
	return Me{m.UserID, m.Username, m.AccountType}, nil
}

type Media struct {
	ID        string `json:"id"`
	Caption   string `json:"caption"`
	Type      string `json:"media_type"`
	Product   string `json:"media_product_type"`
	Permalink string `json:"permalink"`
	Timestamp string `json:"timestamp"`
	Likes     int64  `json:"like_count"`
	Comments  int64  `json:"comments_count"`
}

func (c *Client) List(ctx context.Context, n int) ([]Media, error) {
	var r struct {
		Data []Media `json:"data"`
	}
	q := url.Values{"fields": {"id,caption,media_type,media_product_type,permalink,timestamp,like_count,comments_count"},
		"limit": {fmt.Sprint(min(n, 100))}}
	err := c.do(ctx, http.MethodGet, "/"+c.userID()+"/media", q, &r)
	return r.Data, err
}

// Quota returns posts used in the last 24h and the allowance (50 at the time of writing).
func (c *Client) Quota(ctx context.Context) (used, total int, err error) {
	var r struct {
		Data []struct {
			Usage  int `json:"quota_usage"`
			Config struct {
				Total int `json:"quota_total"`
			} `json:"config"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/"+c.userID()+"/content_publishing_limit",
		url.Values{"fields": {"quota_usage,config"}}, &r); err != nil {
		return 0, 0, err
	}
	if len(r.Data) == 0 {
		return 0, 0, errors.New("instagram: empty publishing limit response")
	}
	return r.Data[0].Usage, r.Data[0].Config.Total, nil
}
