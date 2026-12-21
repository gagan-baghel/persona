// Package larkauth adapts the host's OAuth contract, app endpoints and token
// providers to the stateless Lark protocol. The sync service owns each grant.
//
//persona:layer application
package larkauth

import (
	"net/http"
	"strings"
	"time"

	auth "github.com/nwverse/persona/server/extensions/lark/larkauth"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/larksyncwire"
)

type UserAuth struct {
	http           *http.Client
	now            func() time.Time
	accounts, open string
}

var _ larksyncwire.UserAuth = (*UserAuth)(nil)

// NewUserAuth is the OAuth client. accounts and open, when not "", replace the accounts site and the open platform
// (tests); h, when not nil, replaces the HTTP client.
func NewUserAuth(accounts, open string, h *http.Client) *UserAuth {
	if h == nil {
		h = &http.Client{Timeout: 30 * time.Second}
	}
	return &UserAuth{
		http: h, now: time.Now,
		accounts: strings.TrimRight(strings.TrimSpace(accounts), "/"),
		open:     strings.TrimRight(strings.TrimSpace(open), "/"),
	}
}

// openBase is the open platform app's calls go to.
func (u *UserAuth) openBase(app larksyncwire.App) string {
	if u.open != "" {
		return u.open
	}
	return botcard.ResolveDomain(app.Domain)
}

// accountsBase is the accounts site of app's cloud: Feishu's or Lark's, and for a private deployment the deployment
// itself (its accounts pages are not known apart from it).
func (u *UserAuth) accountsBase(app larksyncwire.App) string {
	if u.accounts != "" {
		return u.accounts
	}
	switch d := botcard.ResolveDomain(app.Domain); d {
	case botcard.DomainFeishu:
		return botcard.AccountsHost("feishu")
	case botcard.DomainLark:
		return botcard.AccountsHost("lark")
	default:
		return d
	}
}

func (u *UserAuth) AuthorizeURL(r larksyncwire.AuthRequest) string {
	return auth.AuthorizeURL(u.accountsBase(r.App), r.App.AppID, r.RedirectURI, r.State, r.Verifier, r.Scopes)
}

func Challenge(verifier string) string { return auth.Challenge(verifier) }
