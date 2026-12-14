// Package instagram publishes to Instagram professional accounts. It speaks
// both setups Meta offers for this:
//   - Instagram API with Instagram Login: an Instagram user token, graph.instagram.com,
//     60-day tokens that refresh themselves.
//   - Instagram API with Unified Login (new apps only get this): a business
//     system-user token, graph.facebook.com, expiry chosen in the app's configuration.
//
// The endpoints for posting, listing and the daily limit are the same on both hosts.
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

// unifiedProvider marks a saved token as a Unified Login one.
const unifiedProvider = "instagram-unified"

func igBase() string {
	return "https://graph.instagram.com/" + config.Env("v27.0", "POSTR_IG_VERSION")
}

func fbBase() string {
	return "https://graph.facebook.com/" + config.Env("v27.0", "POSTR_IG_VERSION")
}

func (c *Client) unified() bool { return c.tok.Provider == unifiedProvider }

func (c *Client) base() string {
	if c.unified() {
		return fbBase()
	}
	return igBase()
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
	Expires  time.Time // zero for a Unified token set to never expire
	Unified  bool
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
			Username: t.Label, Expires: t.Expiry, Unified: t.Provider == unifiedProvider,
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

// Login checks a dashboard token and saves it. It works out which setup the
// token is from: Instagram Login first, then Unified Login. pick chooses when a
// Unified token covers several Instagram accounts; nil takes the first.
func Login(ctx context.Context, account, token, appSecret string, pick func([]Me) (Me, error)) (*oauth.Token, error) {
	p, err := tokenPath(account)
	if err != nil {
		return nil, err
	}
	t, igErr := loginInstagram(ctx, account, p, token, appSecret)
	if igErr == nil {
		return t, oauth.Save(p, t)
	}
	t, fbErr := loginUnified(ctx, account, p, token, pick)
	if fbErr == nil {
		return t, oauth.Save(p, t)
	}
	return nil, fmt.Errorf("token didn't work as an Instagram Login token (%v) or a Unified Login token (%v)", igErr, fbErr)
}

func loginInstagram(ctx context.Context, account, p, token, appSecret string) (*oauth.Token, error) {
	t := &oauth.Token{Provider: "instagram", AccessToken: token, Expiry: time.Now().Add(60 * 24 * time.Hour)}
	if appSecret != "" {
		// a short-lived token (from your own OAuth flow) becomes a 60-day one
		if lt, exp, err := exchange(ctx, token, appSecret); err == nil {
			t.AccessToken, t.Expiry = lt, exp
		}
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
	return t, nil
}

// loginUnified handles a business system-user token. Its /me is the system
// user, so the Instagram accounts come from /me/assigned_instagram_accounts.
// Meta doesn't tell the token holder its expiry without the app secret, so it's
// left unknown; an expired token shows up as a login error when used.
func loginUnified(ctx context.Context, account, p, token string, pick func([]Me) (Me, error)) (*oauth.Token, error) {
	t := &oauth.Token{Provider: unifiedProvider, AccessToken: token}
	c := &Client{Account: account, path: p, tok: t, hc: &http.Client{Timeout: time.Minute}}
	accs, err := c.Assigned(ctx)
	if err != nil {
		return nil, err
	}
	if len(accs) == 0 {
		return nil, errors.New("the token has no Instagram accounts assigned; add one under API setup with Unified login")
	}
	me := accs[0]
	if len(accs) > 1 && pick != nil {
		if me, err = pick(accs); err != nil {
			return nil, err
		}
	}
	t.Subject, t.Label = me.ID, "@"+me.Username
	return t, nil
}

// Assigned lists the Instagram accounts a Unified Login token can act for.
func (c *Client) Assigned(ctx context.Context) ([]Me, error) {
	var r struct {
		Data []struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/me/assigned_instagram_accounts", url.Values{"fields": {"id,username"}}, &r); err != nil {
		return nil, err
	}
	out := make([]Me, len(r.Data))
	for i, a := range r.Data {
		out[i] = Me{ID: a.ID, Username: a.Username}
	}
	return out, nil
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
	if c.unified() {
		// expiry is set in Meta's configuration and can't be refreshed from here
		if !c.tok.Expiry.IsZero() && time.Now().After(c.tok.Expiry) {
			return "", fmt.Errorf("%w: instagram %s token expired", oauth.ErrReauth, c.Account)
		}
		return c.tok.AccessToken, nil
	}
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
	u := c.base() + path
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
	if c.unified() {
		var r struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		}
		if err := c.do(ctx, http.MethodGet, "/"+c.userID(), url.Values{"fields": {"id,username"}}, &r); err != nil {
			return Me{}, err
		}
		return Me{ID: r.ID, Username: r.Username, AccountType: "BUSINESS"}, nil
	}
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
	MediaURL  string `json:"media_url"`     // the image itself for photos
	ThumbURL  string `json:"thumbnail_url"` // cover image for videos and reels
}

// Preview is the still to show for a post: the cover for video, the image otherwise.
func (m Media) Preview() string {
	if m.ThumbURL != "" {
		return m.ThumbURL
	}
	if m.Type == "VIDEO" {
		return ""
	}
	return m.MediaURL
}

func (c *Client) List(ctx context.Context, n int) ([]Media, error) {
	var r struct {
		Data []Media `json:"data"`
	}
	q := url.Values{"fields": {"id,caption,media_type,media_product_type,permalink,timestamp,like_count,comments_count,media_url,thumbnail_url"},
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

// Exists reports whether a media id is still up. Instagram answers code 100
// for media that was deleted.
func (c *Client) Exists(ctx context.Context, id string) (bool, error) {
	var out struct{ ID string }
	err := c.do(ctx, http.MethodGet, "/"+id, url.Values{"fields": {"id"}}, &out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Code == 100 {
		return false, nil
	}
	return err == nil, err
}

type Comment struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Username  string `json:"username"`
	Timestamp string `json:"timestamp"`
}

// Comments returns a post's top-level comments.
func (c *Client) Comments(ctx context.Context, mediaID string, n int) ([]Comment, error) {
	var r struct {
		Data []Comment `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/"+mediaID+"/comments",
		url.Values{"fields": {"id,text,username,timestamp"}, "limit": {fmt.Sprint(n)}}, &r)
	return r.Data, err
}

// Reply answers a comment.
func (c *Client) Reply(ctx context.Context, commentID, text string) error {
	return c.do(ctx, http.MethodPost, "/"+commentID+"/replies", url.Values{"message": {text}}, nil)
}

// Profile is an account's follower and post counts.
type Profile struct {
	Followers int64 `json:"followers_count"`
	Follows   int64 `json:"follows_count"`
	Media     int64 `json:"media_count"`
}

func (c *Client) Profile(ctx context.Context) (Profile, error) {
	var p Profile
	id := c.userID()
	if c.unified() {
		me, err := c.Me(ctx)
		if err != nil {
			return p, err
		}
		id = me.ID
	}
	err := c.do(ctx, http.MethodGet, "/"+id, url.Values{"fields": {"followers_count,follows_count,media_count"}}, &p)
	return p, err
}

// Insights are a post's numbers that need the insights permission.
type Insights struct {
	Views, Reach, Saved, Shares int64
}

// ErrNoInsights means the token wasn't given the insights permission.
var ErrNoInsights = errors.New("views, reach and saves need a token with the insights permission")

func (c *Client) Insights(ctx context.Context, mediaID string) (Insights, error) {
	var r struct {
		Data []struct {
			Name   string `json:"name"`
			Values []struct {
				Value int64 `json:"value"`
			} `json:"values"`
		} `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/"+mediaID+"/insights", url.Values{"metric": {"views,reach,saved,shares"}}, &r)
	var ae *APIError
	if errors.As(err, &ae) && ae.Code == 10 {
		return Insights{}, ErrNoInsights
	}
	if err != nil {
		return Insights{}, err
	}
	var in Insights
	for _, d := range r.Data {
		if len(d.Values) == 0 {
			continue
		}
		v := d.Values[0].Value
		switch d.Name {
		case "views":
			in.Views = v
		case "reach":
			in.Reach = v
		case "saved":
			in.Saved = v
		case "shares":
			in.Shares = v
		}
	}
	return in, nil
}
