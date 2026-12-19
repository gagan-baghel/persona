package program

import (
	"context"
	"errors"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/nwverse/persona/sdk/go/mailwire"
	portable "github.com/nwverse/persona/server/extensions/mail"
)

// conn is a cached, logged-in IMAP client.
type conn struct {
	c         *imapclient.Client
	createdAt time.Time
	lastUsed  time.Time
}

func (c *conn) aged(now time.Time, maxAge time.Duration) bool {
	return !c.createdAt.IsZero() && now.Sub(c.createdAt) >= maxAge
}

// connProbe is when getConn checks a cached connection before handing it out: one unused for longer than after
// must answer a NOOP within wait, or it is dropped and dialed again. A NAT or firewall that silently forgot an idle
// flow would otherwise leave the next command hanging for the whole networkTimeout.
type connProbe struct {
	after, wait time.Duration
}

var defaultConnProbe = connProbe{after: time.Minute, wait: 5 * time.Second}

func (*proxyError) ProxyFailure() {}

// Keep the host's account snapshots and revocation lock shared with the
// remaining write paths. Only this adapter knows about Service.
type imapHost struct{ *Service }

func (h imapHost) Account(id string) (*MailAccount, error) { return h.account(id) }
func (h imapHost) Accounts() []*MailAccount {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snapshotLocked()
}
func (h imapHost) Grant(a *MailAccount) (*portable.Grant, error) { return h.grant(a) }
func (h imapHost) RecordLogin(a *MailAccount, err error) bool    { return h.recordLogin(a, err) }
func (h imapHost) Dial(ctx context.Context, a *MailAccount) (*imapclient.Client, error) {
	return h.dialIMAP(ctx, a)
}
func (h imapHost) Turn(id string) portable.AccountLock {
	return portable.AccountLock(h.accountLock(id))
}
func (imapHost) Logf(format string, args ...any) { logf(format, args...) }
func (h imapHost) Now() time.Time                { return h.now() }

// The cache is shared with revocation, account deletion and the idle sweeper.
// Preserve the entry when touching the same connection.
func (s imapHost) UpdateSession(id string, update func(*portable.Session)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.conns[id]
	var entry portable.Session
	if c != nil {
		entry = portable.RestoreSession(c.c, c.createdAt, c.lastUsed)
	}
	update(&entry)
	client, created, used := entry.Snapshot()
	switch {
	case client == nil:
		delete(s.conns, id)
	case c != nil && c.c == client:
		c.lastUsed = used
	default:
		s.conns[id] = &conn{c: client, createdAt: created, lastUsed: used}
	}
}

func (s *Service) imap() *portable.IMAP {
	return portable.NewIMAP(imapHost{s}, portable.IMAPLimits{
		MaxAge:      s.connMaxAge(),
		IdleTimeout: idleTimeout,
		ProbeAfter:  s.probe.after,
		ProbeWait:   s.probe.wait,
		Scan:        portable.LocalScan{Batch: s.scan.batch, Budget: s.scan.budget, Time: s.scan.time},
		Fetch:       portable.PageFetch{Batch: s.fetch.batch, Reserve: s.fetch.reserve},
	})
}

func hostError(err error) error {
	var lost *portable.UnreachableError
	switch {
	case errors.As(err, &lost):
		return &UnreachableError{account: lost.AccountID().String(), err: lost.Unwrap()}
	case errors.Is(err, portable.ErrTimedOut):
		return ErrTimedOut
	case errors.Is(err, portable.ErrIncompleteSearch):
		return &IncompleteSearchError{}
	case errors.Is(err, portable.ErrLoginRefused):
		return loginRefusal{err}
	}
	return err
}

type loginRefusal struct{ error }

func (e loginRefusal) Unwrap() error { return e.error }

func (e loginRefusal) Is(target error) bool { return target == mailwire.ErrLoginRefused }

func (s *Service) getConn(ctx context.Context, a *MailAccount) (*imapclient.Client, error) {
	return s.imap().GetConn(ctx, a)
}

func (s *Service) releaseAccount(id string, l accountLock, used bool) {
	s.imap().ReleaseAccount(id, portable.AccountLock(l), used)
}

// dropConn removes the cached connection for an account, closing it.
func (s *Service) dropConn(id string) {
	s.mu.Lock()
	c := s.conns[id]
	delete(s.conns, id)
	s.mu.Unlock()
	if c != nil {
		c.c.Close()
	}
}

const connTries = portable.ConnTries

type stepError = portable.StepError

var (
	ended       = portable.Ended
	isConnError = portable.IsConnError
)

func (s *Service) withConn(ctx context.Context, a *MailAccount, op string, fn func(*imapclient.Client) error) error {
	return s.withConnAtRetry(ctx, a, op, func(c *imapclient.Client, _ time.Time) error { return fn(c) }, nil)
}

func (s *Service) withConnAtRetry(ctx context.Context, a *MailAccount, op string, fn func(c *imapclient.Client, deadline time.Time) error, canRetry func() bool) error {
	return s.withConnTimeoutRetry(ctx, a, op, networkTimeout, fn, canRetry)
}

func (s *Service) withConnTimeoutRetry(ctx context.Context, a *MailAccount, op string, timeout time.Duration, fn func(c *imapclient.Client, deadline time.Time) error, canRetry func() bool) error {
	return hostError(s.imap().WithConnTimeoutRetry(ctx, a, op, timeout, fn, canRetry))
}
