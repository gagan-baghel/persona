package github

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/extensions/github/internal/wire"
)

const (
	SourceMachine = "machine"
	SourceDevice  = "device"
)

type AuthSource = wire.AuthSource
type AccountRecord = wire.AccountRecord

func DefaultSource(machine string) AuthSource {
	if machine == "" {
		return AuthSource{Source: SourceDevice}
	}
	return AuthSource{Source: SourceMachine, Machine: machine}
}

// AllowsMachine restricts a granted program to the selected computer and GitHub host.
func AllowsMachine(a AuthSource, machine, requested, configured string) bool {
	return a.Source == SourceMachine && a.Machine != "" && a.Machine == machine && Host(requested) == Host(configured)
}

// Account is protected by the connector lock, together with its account-scoped
// caches. Generation fences late responses. Epoch counts changes of identity,
// so a token rotation for the same login preserves read positions.
type Account struct {
	source            AuthSource
	token             string
	generation, epoch uint64
	known             bool
	login, host       string
}

func NewAccount(source AuthSource) Account { return Account{source: source} }

func (a Account) Source() string     { return a.source.Source }
func (a Account) Machine() string    { return a.source.Machine }
func (a Account) Token() string      { return a.token }
func (a Account) Generation() uint64 { return a.generation }
func (a Account) Epoch() uint64      { return a.epoch }
func (a Account) Known() bool        { return a.known }
func (a Account) Login() string      { return a.login }

// Choose forgets the current token even if the selected machine is the same.
// Its gh login may have changed since the last request.
func (a *Account) Choose(source AuthSource) {
	a.source = source
	a.Replace("")
}

func (a *Account) Replace(token string) uint64 {
	a.token, a.known = token, false
	a.generation++
	return a.generation
}

// Restore reports when the caller must initialize its caches from the saved epoch.
func (a *Account) Restore(r *AccountRecord) bool {
	if r == nil || r.Login == "" {
		return false
	}
	switch {
	case r.Epoch > a.epoch || r.Epoch == a.epoch && a.login == "":
		a.login, a.host, a.epoch, a.known = r.Login, r.Host, r.Epoch, false
	case r.Epoch == a.epoch && !a.same(r.Login, r.Host):
		// Two owners used the same epoch for different accounts. Neither
		// owner's cached items may be answered under the next login.
		a.epoch++
		a.login, a.known = "", false
	default:
		return false
	}
	return true
}

func (a *Account) same(login, host string) bool {
	return SameAccount(a.login, login) && Host(a.host) == Host(host)
}

// Adopt accepts a /user answer only for the credential that made the request.
// A changed epoch requires retiring the previous account's data under the same lock.
func (a *Account) Adopt(generation uint64, login, host string) bool {
	if a.generation != generation || login == "" {
		return false
	}
	host = Host(host)
	if a.login != "" && !a.same(login, host) {
		a.epoch++
	}
	a.login, a.host, a.known = login, host, true
	return true
}

func (a *Account) Record(unsettled bool) AccountRecord {
	host := a.host
	if host == "github.com" {
		host = ""
	}
	return AccountRecord{Login: a.login, Host: host, Epoch: a.epoch, Unsettled: unsettled}
}

var (
	ErrAccountChanged = errors.New("the GitHub account changed: read it again")
	ErrUnauthorized   = errors.New("GitHub says the token is not valid (401)")
)

// Resolve can use an unscoped token, require a known account, or always check /user.
const (
	AsIs = iota
	Known
	Ask
)

// CanRefresh permits a single retry from the machine after GitHub refuses
// its token. The device flow has no refresh credential.
func (a Account) CanRefresh(err error, retried bool) bool {
	return a.source.Source == SourceMachine && !retried && errors.Is(err, ErrUnauthorized)
}

// Resolve retries a 401 once with a refreshed credential. A competing source
// change can supersede either a token fetch or a /user response.
func Resolve(ctx context.Context, retry bool, need int,
	current func(context.Context) (Account, error),
	identify func(context.Context, Account) (Account, error)) (Account, error) {
	for range 4 {
		c, err := current(ctx)
		if err == nil && (need == Ask || need == Known && !c.known) {
			c, err = identify(ctx, c)
			if c.CanRefresh(err, retry) {
				retry = true
				continue
			}
		}
		if errors.Is(err, ErrAccountChanged) {
			continue
		}
		if err != nil {
			return Account{generation: c.generation}, err
		}
		return c, nil
	}
	return Account{}, ErrAccountChanged
}

type epochKey struct{}

// AsEpoch binds everything asked under the returned context to the account epoch: a request is refused
// (ErrAccountChanged) before it is sent once the connector reads as another account, so one poll, one thread page
// or one reply is all one account's or fails. A context bound already keeps its epoch.
func AsEpoch(ctx context.Context, epoch uint64) context.Context {
	if _, bound := BoundEpoch(ctx); bound {
		return ctx
	}
	return context.WithValue(ctx, epochKey{}, epoch)
}

func BoundEpoch(ctx context.Context) (uint64, bool) {
	epoch, ok := ctx.Value(epochKey{}).(uint64)
	return epoch, ok
}
