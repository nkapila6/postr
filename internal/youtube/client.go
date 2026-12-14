// Package youtube talks to the YouTube Data API v3 over plain net/http.
package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/nkapila6/postr/internal/oauth"
)

const (
	apiBase    = "https://www.googleapis.com/youtube/v3"
	uploadBase = "https://www.googleapis.com/upload/youtube/v3"
)

// Provider is Google's OAuth config for a "Desktop app" client.
var Provider = oauth.Provider{
	Name:     "youtube",
	AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
	TokenURL: "https://oauth2.googleapis.com/token",
	// force-ssl covers upload, edit, delete, playlists, captions and comments in one consent;
	// yt-analytics adds watch time. Logins from before it was added just don't get watch time.
	Scopes: []string{"https://www.googleapis.com/auth/youtube.force-ssl", "https://www.googleapis.com/auth/yt-analytics.readonly"},
	PKCE:   true,
	// offline + consent makes Google hand out a refresh token every time;
	// select_account lets you pick a Brand Account channel instead of the personal one
	AuthParams: map[string]string{"access_type": "offline", "prompt": "consent select_account"},
}

type Client struct {
	Account string // which signed-in channel this is, for messages
	api     *http.Client
	upload  *http.Client
}

func New(src *oauth.Source) *Client {
	up := src.Client(0)
	// the resumable protocol answers 308 without a Location; never treat it as a redirect
	up.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{api: src.Client(60 * time.Second), upload: up}
}

// APIError is Google's standard error envelope.
type APIError struct {
	Status  int
	Reason  string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("youtube: HTTP %d %s: %s", e.Status, e.Reason, e.Message)
}

// Temporary reports whether retrying later could succeed.
func (e *APIError) Temporary() bool {
	return e.Status >= 500 || e.Status == http.StatusTooManyRequests
}

func readError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var env struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	e := &APIError{Status: resp.StatusCode, Message: string(body)}
	if json.Unmarshal(body, &env) == nil && env.Error.Message != "" {
		e.Message = env.Error.Message
		if len(env.Error.Errors) > 0 {
			e.Reason = env.Error.Errors[0].Reason
		}
	}
	return e
}

// call does one JSON request. in and out may be nil.
func (c *Client) call(ctx context.Context, method, url string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.api.Do(req)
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
