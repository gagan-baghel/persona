package mail

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/nwverse/persona/server/extensions/mail/internal/wire"
)

// IMAPHost shares per-account turns and sessions with the host's other IMAP
// operations. UpdateSession runs synchronously under the lock used to retire
// grants, so a revoked login cannot install a connection. No network I/O
// runs under that lock.
type IMAPHost interface {
	Account(string) (*MailAccount, error)
	Accounts() []*MailAccount
	Grant(*MailAccount) (*Grant, error)
	RecordLogin(*MailAccount, error) bool
	Dial(context.Context, *MailAccount) (*imapclient.Client, error)
	DialTCP(context.Context, *MailAccount, string) (net.Conn, error)
	Authorize(context.Context, *MailAccount) (string, error)
	Turn(string) AccountLock
	UpdateSession(string, func(*Session))
	Logf(string, ...any)
	Now() time.Time
}

type (
	IMAPLimits = wire.IMAPLimits
	LocalScan  = wire.LocalScan
	PageFetch  = wire.PageFetch
)

type IMAP struct {
	host   IMAPHost
	limits IMAPLimits
}

func NewIMAP(host IMAPHost, limits IMAPLimits) *IMAP {
	return &IMAP{host: host, limits: limits}
}

// Session is one cached connection. The host retains its timestamps for
// eviction while the account is idle between operations.
type Session struct {
	client              *imapclient.Client
	createdAt, lastUsed time.Time
}

func RestoreSession(c *imapclient.Client, createdAt, lastUsed time.Time) Session {
	return Session{c, createdAt, lastUsed}
}

func (s Session) Snapshot() (*imapclient.Client, time.Time, time.Time) {
	return s.client, s.createdAt, s.lastUsed
}

const NetworkTimeout = 20 * time.Second

var (
	ErrTimedOut         = errors.New("mail: operation timed out")
	ErrIncompleteSearch = errors.New("mail: incomplete search")
	ErrLoginRefused     = errors.New("mail: login refused")
)

type UnreachableError struct {
	account MailAccountID
	err     error
}

func (e *UnreachableError) AccountID() MailAccountID { return e.account }

func (e *UnreachableError) Error() string { return "mail: server unreachable" }

func (e *UnreachableError) Unwrap() error { return e.err }

// alive reports whether c answers a NOOP within wait. A connection that doesn't is closed, which also ends the NOOP.
func alive(ctx context.Context, c *imapclient.Client, wait time.Duration) bool {
	done := make(chan error, 1)
	go func() { done <- c.Noop().Wait() }()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case err := <-done:
		return err == nil
	case <-t.C:
	case <-ctx.Done():
	}
	c.Close()
	return false
}

// GetConn returns a logged-in client while the caller holds the account turn.
func (s *IMAP) GetConn(ctx context.Context, a *MailAccount) (*imapclient.Client, error) {
	g, err := s.host.Grant(a)
	if err != nil {
		return nil, err
	}
	id, now := a.ID.String(), s.host.Now()
	var cached Session
	s.host.UpdateSession(id, func(entry *Session) {
		err = g.Check()
		cached = *entry
	})
	if err != nil {
		return nil, err
	}
	if c := cached.client; c != nil {
		idle, age := now.Sub(cached.lastUsed), now.Sub(cached.createdAt)
		gone := Ended(c)
		if !gone && age >= s.limits.MaxAge {
			s.host.Logf("mail: %s: rotating cached connection aged %v; reconnecting", id, age.Round(time.Second))
		} else if !gone && idle <= s.limits.IdleTimeout {
			if idle <= s.limits.ProbeAfter || alive(ctx, c, s.limits.ProbeWait) {
				var current bool
				s.host.UpdateSession(id, func(entry *Session) {
					current = entry.client == c
					if current {
						entry.lastUsed = s.host.Now()
					}
				})
				if current {
					return c, nil
				}
			} else {
				s.host.Logf("mail: %s: the connection idle for %v did not answer a NOOP; reconnecting", id, idle.Round(time.Second))
			}
		}
		why := s.Discard(id, c)
		if gone {
			s.host.Logf("mail: %s: the cached connection had ended (%s); reconnecting", id, why)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := g.Check(); err != nil {
			return nil, err
		}
	}
	type result struct {
		c   *imapclient.Client
		err error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := s.host.Dial(ctx, a)
		ch <- result{c, err}
	}()
	var c *imapclient.Client
	select {
	case <-ctx.Done():
		go func() {
			if r := <-ch; r.c != nil {
				r.c.Close()
			}
		}()
		return nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		c = r.c
	}

	s.host.UpdateSession(id, func(entry *Session) {
		if err = g.Check(); err == nil {
			now := s.host.Now()
			*entry = Session{c, now, now}
		}
	})
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// ReleaseAccount does not charge active command time against the idle timeout.
func (s *IMAP) ReleaseAccount(id string, l AccountLock, used bool) {
	now := s.host.Now()
	var expired *imapclient.Client
	s.host.UpdateSession(id, func(entry *Session) {
		if entry.client == nil {
			return
		}
		if now.Sub(entry.createdAt) >= s.limits.MaxAge {
			expired = entry.client
			*entry = Session{}
		} else if used {
			entry.lastUsed = now
		}
	})
	if expired != nil {
		expired.Close()
	}
	l.Release()
}

// ConnTries is the ordinary connection budget: the first try and one reconnect.
const ConnTries = 2

// reconnectForFallback lets a read change its request after a decoder failure even if a transport retry was used.
// It grants at most one extra reconnect within the same operation deadline.
type reconnectForFallback struct{ error }

func (e *reconnectForFallback) Unwrap() error { return e.error }

// withConn runs fn on the account's cached connection; op names the operation in the log. A connection that turns
// out to be gone is replaced and fn runs once more (withConnAt).
func (s *IMAP) withConn(ctx context.Context, a *MailAccount, op string, fn func(*imapclient.Client) error) error {
	return s.withConnAt(ctx, a, op, func(c *imapclient.Client, _ time.Time) error { return fn(c) })
}

// withConnAt is withConn handing fn the operation's deadline: NetworkTimeout after the account was free (connecting
// included), or the context's if that is sooner, and the same one when it retries. Work done in steps (a page of a
// slow mailbox) stops in time with it.
//
// A try that could not connect (a network error, not the server's answer) or whose connection ended under fn (the
// server hung up, a read or write failed, a reply could not be parsed) is tried once more on a new login, inside the
// same deadline. A read can request one additional reconnect when it changes its request after a decoder failure.
// fn starts over on a retry or carries on from what it kept of the first try. Every failed try is logged
// with the account, op, the step and the raw error. When the last try could not reach the server either, the caller
// gets an UnreachableError, which says so in words; the raw error stays in the log and in its chain.
func (s *IMAP) withConnAt(ctx context.Context, a *MailAccount, op string, fn func(c *imapclient.Client, deadline time.Time) error) error {
	return s.WithConnTimeoutRetry(ctx, a, op, NetworkTimeout, fn, nil)
}

// WithConnTimeoutRetry lets writes stop retries as soon as the first command
// might have reached the server. Broken connections are always discarded.
func (s *IMAP) WithConnTimeoutRetry(ctx context.Context, a *MailAccount, op string, timeout time.Duration, fn func(c *imapclient.Client, deadline time.Time) error, canRetry func() bool) error {
	if timeout <= 0 {
		timeout = NetworkTimeout
	}
	// IMAP is stateful (SELECT), so a cached connection can only serve one
	// command sequence at a time. The wait for the turn is the caller's ctx's:
	// a caller that gave up leaves the queue (#2344).
	mu := s.host.Turn(a.ID.String())
	if err := mu.Acquire(ctx); err != nil {
		return err
	}
	used := false
	defer func() { s.ReleaseAccount(a.ID.String(), mu, used) }()

	// The operation's own time starts once the account is free, on purpose: a
	// slow mailbox ahead in the queue must not eat it.
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline, _ := opCtx.Deadline()
	timeoutError := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return ErrTimedOut
	}
	run := func(c *imapclient.Client) error {
		done := make(chan error, 1)
		go func() { done <- fn(c, deadline) }()
		select {
		case err := <-done:
			return err
		case <-opCtx.Done():
			s.Discard(a.ID.String(), c)
			return timeoutError()
		}
	}

	maxTries := ConnTries
	for try := 1; ; try++ {
		used = false
		c, err := s.GetConn(opCtx, a)
		if opCtx.Err() != nil {
			return timeoutError()
		}
		changed := s.host.RecordLogin(a, err)
		// lost: the server could not be reached, or the connection ended under fn; retryable: a new login might do
		// better (as before, any connect failure that is not the server's answer).
		step, why := "connect", ""
		var lost, retryable bool
		if err == nil {
			used = true
			err = run(c)
			if err == nil {
				return nil
			}
			step = ""
			// A try past its time or given up on closed the connection itself: that is no news about the server.
			if !errors.Is(err, ErrTimedOut) && ctx.Err() == nil && ConnEnded(c, err) {
				why = s.Discard(a.ID.String(), c)
				lost, retryable = true, true
				var fallback *reconnectForFallback
				if maxTries == ConnTries && errors.As(err, &fallback) {
					maxTries++
				}
			}
		} else {
			retryable = IsConnError(err)
			lost = retryable && NetworkError(err)
		}
		retry := retryable && try < maxTries && opCtx.Err() == nil && (canRetry == nil || canRetry())
		// A refused login is logged when it starts or its answer changes, not again on every round.
		if !errors.Is(err, context.Canceled) && (step != "connect" || changed || !LoginRefused(err)) {
			LogTry(s.host.Logf, a.ID.String(), op, step, try, maxTries, retry, err, why)
		}
		switch {
		case retry:
			continue
		case lost:
			return &UnreachableError{account: a.ID, err: err}
		case step == "connect" && LoginRefused(err):
			return loginRefusal{err}
		}
		return err
	}
}

type loginRefusal struct{ error }

func (e loginRefusal) Unwrap() error { return e.error }

func (e loginRefusal) Is(target error) bool { return target == ErrLoginRefused }

// LogTry writes one line for a failed try: the account, the operation, the step that failed (the StepError in err,
// or connecting), what happens next, the raw error, and why the connection had ended when it had.
func LogTry(logf func(string, ...any), account, op, step string, try, maxTries int, retry bool, err error, why string) {
	cause := err
	var se *StepError
	if step == "" && errors.As(err, &se) {
		step, cause = se.step, se.err
	}
	at := ""
	if step != "" {
		at = " at " + step
	}
	next := "giving up"
	if retry {
		next = "reconnecting"
	}
	if why != "" {
		why = "; the connection had ended (" + why + ")"
	}
	logf("mail: %s: %s failed%s (try %d of %d, %s): %v%s", account, op, at, try, maxTries, next, cause, why)
}

// StepError is an operation's step that failed (select INBOX, search, fetch…), so the log can say which. Its text is
// the step and the error, as fmt.Errorf("%s: %w") gives.
type StepError struct {
	step string
	err  error
}

func (e *StepError) Error() string { return e.step + ": " + e.err.Error() }

func (e *StepError) Unwrap() error { return e.err }

// FailedAt is err, which happened at step.
func FailedAt(step string, err error) error { return &StepError{step: step, err: err} }

// Ended reports whether c's connection is over: go-imap's reader stopped (the server hung up, a read or write
// failed, a reply could not be parsed) and moved it to the logout state before failing the commands still waiting,
// so a command that failed on it sees this already.
func Ended(c *imapclient.Client) bool { return c.State() == imap.ConnStateLogout }

// ConnEnded reports whether err, from a try on c, means c can't be used again.
func ConnEnded(c *imapclient.Client, err error) bool {
	return Ended(c) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

// whyEnded closes c and says why its connection had ended: go-imap's reader's error, or that there was none (the
// server closed the connection, or a write failed and closed it).
func whyEnded(c *imapclient.Client) string {
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return "read: " + err.Error()
	}
	return "no read error: the server closed it, or a write failed"
}

func (s *IMAP) Discard(id string, c *imapclient.Client) string {
	s.host.UpdateSession(id, func(entry *Session) {
		if entry.client == c {
			*entry = Session{}
		}
	})
	return whyEnded(c)
}

// NetworkError reports whether err is the network failing (no answer, refused, reset, cut off), as opposed to the
// server's answer, a proxy's, TLS or a sign-in token.
func NetworkError(err error) bool {
	var (
		ne net.Error
		pe interface{ ProxyFailure() }
	)
	if errors.As(err, &pe) {
		return false
	}
	return errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET)
}

// IsConnError reports whether err means the connection is unusable, so a
// reconnect is worth trying.
func IsConnError(err error) bool {
	if err == nil {
		return false
	}
	var ie *imap.Error
	if errors.As(err, &ie) {
		// A tagged NO/BAD is a protocol answer, not a broken connection.
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return true
}
