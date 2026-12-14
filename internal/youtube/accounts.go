package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/oauth"
)

// Each signed-in channel gets its own token file: youtube-<account>.json.
// A plain youtube.json (from before accounts existed) counts as the "default" account.

func TokenPath(account string) (string, error) {
	if account == "" {
		account = "default"
	}
	p, err := config.Path("youtube-" + account + ".json")
	if err != nil {
		return "", err
	}
	if account == "default" {
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			if old, _ := config.Path("youtube.json"); fileExists(old) {
				return old, nil
			}
		}
	}
	return p, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Account is one saved login and the channel it posts to.
type Account struct {
	Name    string
	Channel string // "Post Grad Process (@postgradprocess)", from the token's Subject
}

func Accounts() ([]Account, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Account
	add := func(name, path string) {
		if seen[name] {
			return
		}
		seen[name] = true
		a := Account{Name: name}
		if t, err := oauth.LoadInfo(path); err == nil {
			a.Channel = t.Subject
		}
		out = append(out, a)
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "youtube-*.json"))
	for _, p := range paths {
		add(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), "youtube-"), ".json"), p)
	}
	if p := filepath.Join(dir, "youtube.json"); fileExists(p) {
		add("default", p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Resolve picks the account to use: the one asked for, $POSTR_YT_ACCOUNT, or the only one there is.
func Resolve(account string) (string, error) {
	if account != "" {
		return account, nil
	}
	if a := os.Getenv("POSTR_YT_ACCOUNT"); a != "" {
		return a, nil
	}
	accs, err := Accounts()
	if err != nil {
		return "", err
	}
	switch len(accs) {
	case 0:
		return "", fmt.Errorf("%w: no YouTube account yet, run postr auth youtube --account NAME", oauth.ErrReauth)
	case 1:
		return accs[0].Name, nil
	}
	names := make([]string, len(accs))
	for i, a := range accs {
		names[i] = a.Name
	}
	return "", fmt.Errorf("several YouTube accounts (%s), pick one with -a NAME", strings.Join(names, ", "))
}

// Open returns a client for a signed-in account.
func Open(account string) (*Client, error) {
	name, err := Resolve(account)
	if err != nil {
		return nil, err
	}
	path, err := TokenPath(name)
	if err != nil {
		return nil, err
	}
	src, err := oauth.NewSource(path)
	if err != nil {
		return nil, fmt.Errorf("account %q: %w (run postr auth youtube --account %s)", name, err, name)
	}
	c := New(src)
	c.Account = name
	return c, nil
}

// ClientSecret finds Google OAuth client credentials: env vars first, then a downloaded
// client_secret.json in postr's state dir or ~/.config/yt/.
func ClientSecret(file string) (id, secret string, err error) {
	id, secret = os.Getenv("POSTR_YOUTUBE_CLIENT_ID"), os.Getenv("POSTR_YOUTUBE_CLIENT_SECRET")
	if id != "" && secret != "" {
		return id, secret, nil
	}
	var tried []string
	if file != "" {
		tried = []string{file}
	} else {
		if p, err := config.Path("client_secret.json"); err == nil {
			tried = append(tried, p)
		}
		if home, err := os.UserHomeDir(); err == nil {
			tried = append(tried, filepath.Join(home, ".config", "yt", "client_secret.json"))
		}
	}
	for _, p := range tried {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var f struct {
			Installed, Web *struct {
				ClientID     string `json:"client_id"`
				ClientSecret string `json:"client_secret"`
			}
		}
		if err := json.Unmarshal(b, &f); err != nil {
			return "", "", fmt.Errorf("%s: %w", p, err)
		}
		c := f.Installed
		if c == nil {
			c = f.Web
		}
		if c != nil && c.ClientID != "" {
			return c.ClientID, c.ClientSecret, nil
		}
	}
	return "", "", fmt.Errorf("no Google OAuth client: set POSTR_YOUTUBE_CLIENT_ID/SECRET, pass --secret FILE, or save the downloaded JSON as %s", strings.Join(tried, " or "))
}

// Channel describes the channel a token posts to.
type Channel struct {
	ID, Title, Handle string
}

func (c Channel) String() string {
	if c.Handle == "" {
		return c.Title
	}
	return c.Title + " (" + c.Handle + ")"
}

func (c *Client) Channel(ctx context.Context) (Channel, error) {
	var r struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title     string `json:"title"`
				CustomURL string `json:"customUrl"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := c.call(ctx, http.MethodGet, apiBase+"/channels?part=snippet&mine=true", nil, &r); err != nil {
		return Channel{}, err
	}
	if len(r.Items) == 0 {
		return Channel{}, errors.New("this login has no YouTube channel")
	}
	it := r.Items[0]
	h := it.Snippet.CustomURL
	if h != "" && !strings.HasPrefix(h, "@") {
		h = "@" + h
	}
	return Channel{ID: it.ID, Title: it.Snippet.Title, Handle: h}, nil
}
