// Package linkedin talks to LinkedIn's versioned REST API (api.linkedin.com/rest).
package linkedin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/oauth"
)

const restBase = "https://api.linkedin.com/rest"

// Versions are sunset about a year after release, so this must be bumped periodically.
func apiVersion() string { return config.Env("202609", "POSTR_LINKEDIN_VERSION") }

const defaultRedirect = "http://localhost:8723/callback"

// Provider returns the OAuth config. org adds Community Management scopes,
// which only work once LinkedIn has approved the app.
func Provider(org bool) oauth.Provider {
	scopes := []string{"openid", "profile", "w_member_social"}
	name := "linkedin"
	if org {
		// r_organization_social lets the app list the page's posts
		scopes = []string{"w_member_social", "w_organization_social", "r_organization_social", "rw_organization_admin"}
		if v := config.Env("", "POSTR_LINKEDIN_ORG_SCOPES"); v != "" {
			scopes = strings.Fields(strings.ReplaceAll(v, ",", " "))
		}
		name = "linkedin-org"
	}
	return oauth.Provider{
		Name:     name,
		AuthURL:  "https://www.linkedin.com/oauth/v2/authorization",
		TokenURL: "https://www.linkedin.com/oauth/v2/accessToken",
		Scopes:   scopes,
		// LinkedIn only accepts redirect URLs registered on the app, so the port is fixed
		RedirectURL: config.Env(defaultRedirect, "POSTR_LINKEDIN_REDIRECT"),
	}
}

type Client struct {
	src *oauth.Source
	api *http.Client
	// raw has no bearer token: video part URLs are pre-signed
	raw *http.Client
}

func New(src *oauth.Source) *Client {
	return &Client{
		src: src,
		api: src.Client(60 * time.Second),
		raw: &http.Client{},
	}
}

type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("linkedin: HTTP %d %s: %s", e.Status, e.Code, e.Message)
}

func (e *APIError) Temporary() bool {
	return e.Status >= 500 || e.Status == http.StatusTooManyRequests || e.Status == http.StatusConflict
}

func readError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var env struct {
		Message     string `json:"message"`
		Code        string `json:"code"`
		ServiceCode int    `json:"serviceErrorCode"`
	}
	e := &APIError{Status: resp.StatusCode, Message: string(body)}
	if json.Unmarshal(body, &env) == nil && env.Message != "" {
		e.Message, e.Code = env.Message, env.Code
	}
	if e.Status == http.StatusUnauthorized {
		// expired or revoked: retrying won't help, a fresh login will
		return fmt.Errorf("%w: %v", oauth.ErrReauth, e)
	}
	return e
}

// call does one REST request with LinkedIn's required headers and returns the
// response headers, since created ids come back in x-restli-id rather than the body.
func (c *Client) call(ctx context.Context, method, path string, restliMethod string, in, out any) (http.Header, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, restBase+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("LinkedIn-Version", apiVersion())
	req.Header.Set("X-Restli-Protocol-Version", "2.0.0")
	if restliMethod != "" {
		req.Header.Set("X-RestLi-Method", restliMethod)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.api.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, readError(resp)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return nil, err
		}
	}
	return resp.Header, nil
}

// urn escapes a URN for use in a URL path. url.PathEscape leaves ':' alone, LinkedIn wants it encoded.
func urn(u string) string { return url.QueryEscape(u) }

// Me fetches the logged-in member's person URN via OpenID userinfo.
func Me(ctx context.Context, src *oauth.Source) (string, error) {
	urn, _, err := MeWithName(ctx, src)
	return urn, err
}

// MeWithName also returns the member's display name.
func MeWithName(ctx context.Context, src *oauth.Source) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.linkedin.com/v2/userinfo", nil)
	if err != nil {
		return "", "", err
	}
	resp, err := src.Client(30 * time.Second).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", readError(resp)
	}
	var v struct {
		Sub  string `json:"sub"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", "", err
	}
	return "urn:li:person:" + v.Sub, v.Name, nil
}

type OrgRole struct {
	Org   string
	Role  string
	State string
}

// Orgs lists the company pages this member has a role on.
func (c *Client) Orgs(ctx context.Context) ([]OrgRole, error) {
	var resp struct {
		Elements []struct {
			Organization string `json:"organization"`
			Role         string `json:"role"`
			State        string `json:"state"`
		} `json:"elements"`
	}
	if _, err := c.call(ctx, http.MethodGet, "/organizationAcls?q=roleAssignee", "", nil, &resp); err != nil {
		return nil, err
	}
	out := make([]OrgRole, 0, len(resp.Elements))
	for _, e := range resp.Elements {
		out = append(out, OrgRole{e.Organization, e.Role, e.State})
	}
	return out, nil
}

// Post is a post as the Posts API returns it.
type Post struct {
	ID         string
	Text       string
	Visibility string
	State      string
	Published  time.Time
}

// Posts lists an organization's recent posts. Needs r_organization_social;
// LinkedIn doesn't let apps read a member's own posts.
func (c *Client) Posts(ctx context.Context, author string, n int) ([]Post, error) {
	var resp struct {
		Elements []struct {
			ID          string `json:"id"`
			Commentary  string `json:"commentary"`
			Visibility  string `json:"visibility"`
			State       string `json:"lifecycleState"`
			PublishedAt int64  `json:"publishedAt"`
		} `json:"elements"`
	}
	q := fmt.Sprintf("/posts?author=%s&q=author&count=%d&sortBy=LAST_MODIFIED", urn(author), n)
	if _, err := c.call(ctx, http.MethodGet, q, "", nil, &resp); err != nil {
		return nil, err
	}
	out := make([]Post, 0, len(resp.Elements))
	for _, e := range resp.Elements {
		out = append(out, Post{e.ID, e.Commentary, e.Visibility, e.State, time.UnixMilli(e.PublishedAt)})
	}
	return out, nil
}
