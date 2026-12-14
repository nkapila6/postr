package linkedin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/oauth"
)

// Each LinkedIn identity you post as is a named account with its own token file,
// linkedin-<name>.json. Its Subject is the author URN: your person URN, or a
// company page's organization URN. A bare linkedin.json counts as "default".

// ProfileName is the token file stem for an account.
func ProfileName(account string) string {
	if account == "default" {
		if p, _ := config.Path("linkedin-default.json"); !exists(p) {
			return "linkedin"
		}
	}
	return "linkedin-" + account
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

type Account struct {
	Name    string
	Author  string // urn:li:person:... or urn:li:organization:...
	Label   string
	Expires time.Time
}

// Page reports whether this account posts as a company page.
func (a Account) Page() bool { return strings.HasPrefix(a.Author, "urn:li:organization:") }

func Accounts() ([]Account, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	var out []Account
	add := func(name, path string) {
		t, err := oauth.LoadInfo(path)
		if err != nil {
			return
		}
		exp := t.Expiry
		if !t.RefreshExpiry.IsZero() {
			exp = t.RefreshExpiry
		}
		out = append(out, Account{Name: name, Author: t.Subject, Label: t.Label, Expires: exp})
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "linkedin-*.json"))
	for _, p := range paths {
		add(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), "linkedin-"), ".json"), p)
	}
	if p := filepath.Join(dir, "linkedin.json"); exists(p) && !exists(filepath.Join(dir, "linkedin-default.json")) {
		add("default", p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Resolve picks the account: the one asked for, $POSTR_LI_ACCOUNT, or the only one.
func Resolve(account string) (string, error) {
	if account != "" {
		return account, nil
	}
	if a := os.Getenv("POSTR_LI_ACCOUNT"); a != "" {
		return a, nil
	}
	accs, err := Accounts()
	if err != nil {
		return "", err
	}
	switch len(accs) {
	case 0:
		return "", fmt.Errorf("%w: no LinkedIn account yet, run postr auth linkedin --account NAME", oauth.ErrReauth)
	case 1:
		return accs[0].Name, nil
	}
	names := make([]string, len(accs))
	for i, a := range accs {
		names[i] = a.Name
	}
	return "", fmt.Errorf("several LinkedIn accounts (%s), pick one with -a NAME", strings.Join(names, ", "))
}

// OrgName looks up a page's display name. Needs rw_organization_admin.
func (c *Client) OrgName(ctx context.Context, orgURN string) (string, error) {
	id := strings.TrimPrefix(orgURN, "urn:li:organization:")
	var o struct {
		LocalizedName string `json:"localizedName"`
	}
	if _, err := c.call(ctx, http.MethodGet, "/organizations/"+id, "", nil, &o); err != nil {
		return "", err
	}
	if o.LocalizedName == "" {
		return "", errors.New("no name returned")
	}
	return o.LocalizedName, nil
}

// sleep waits d unless ctx is cancelled first.
func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
