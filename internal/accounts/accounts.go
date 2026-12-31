// Package accounts lists every logged-in account across platforms, with how
// long its login lasts.
package accounts

import (
	"time"

	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/youtube"
)

const (
	Fine = iota
	RenewSoon
	Expired
)

type Account struct {
	Platform, Name, Who, Login string
	Page                       bool   // LinkedIn company page
	URN                        string // LinkedIn author
	State                      int    // Fine, RenewSoon or Expired
}

func (a Account) Key() string { return a.Platform + ":" + a.Name }

func List() []Account {
	var out []Account
	yts, _ := youtube.Accounts()
	for _, x := range yts {
		who := x.Channel
		if who == "" {
			who = "?"
		}
		out = append(out, Account{Platform: "youtube", Name: x.Name, Who: who, Login: "renews itself"})
	}
	igs, _ := instagram.Accounts()
	for _, x := range igs {
		if x.Unified && x.Expires.IsZero() {
			out = append(out, Account{Platform: "instagram", Name: x.Name, Who: x.Username, Login: "set in Meta"})
			continue
		}
		out = append(out, expiry(Account{Platform: "instagram", Name: x.Name, Who: x.Username}, x.Expires))
	}
	lis, _ := linkedin.Accounts()
	for _, x := range lis {
		who := x.Label
		if who == "" {
			who = x.Author
		}
		if x.Page() {
			who += " (page)"
		}
		out = append(out, expiry(Account{Platform: "linkedin", Name: x.Name, Who: who, Page: x.Page(), URN: x.Author}, x.Expires))
	}
	return out
}

func expiry(a Account, t time.Time) Account {
	switch left := time.Until(t); {
	case t.IsZero():
		a.Login = "unknown"
	case left <= 0:
		a.Login, a.State = "expired "+Day(t), Expired
	case left < 7*24*time.Hour:
		a.Login, a.State = "until "+Day(t)+", renew", RenewSoon
	default:
		a.Login = "until " + Day(t)
	}
	return a
}

func Day(t time.Time) string {
	if t.IsZero() {
		return "?"
	}
	return t.Format("Jan 02 2006")
}
