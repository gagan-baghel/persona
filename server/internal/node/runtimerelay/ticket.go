// Package runtimerelay is the node-side security relay that lets an extension
// node program reach the computer's RuntimeHost runtime.sock without ever
// seeing the host socket itself.
//
// For every agent_runtimes run the node opens a private 0600 Unix socket in
// the program's run directory (a named pipe on Windows), injects
// PERSONA_RUNTIME_SOCKET, and joins each accepted connection to the
// RuntimeHost target dialer with plain bidirectional byte copying. The relay
// never parses the runtime protocol: identity is carried by a short-lived,
// HMAC-signed relay ticket the node mints for that exact run and the
// RuntimeHost hello path verifies against the active grant.
//
// Connection admission is bounded per program (16) and across every relay of
// one node (128); closing a run tears down its listener and every forwarded
// connection and removes the socket file. The package imports only the
// standard library so it stays node-root-free and can be tested in isolation.
//
//persona:layer library
package runtimerelay

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// TicketLifetime is the default upper bound on a relay ticket's validity. The
// ticket only has to survive the program's first runtime.hello; a reconnect is
// a new connection through the same live relay and presents the same ticket
// until it expires, after which a fresh run is started by the node.
const TicketLifetime = 5 * time.Minute

// TicketVersion prefixes the signed token so a future format can be rejected
// deterministically rather than misparsed.
const TicketVersion = "v1"

// ErrTicket is the fail-closed family of ticket verification failures. Every
// rejection wraps it so callers can errors.Is without string matching.
var ErrTicket = errors.New("runtimerelay: invalid relay ticket")

// Claims are the exact run binding a ticket carries. There is no untyped
// payload: the RuntimeHost checks each field against the active grant. Fields
// stay unexported; the package exposes read accessors and signs the private
// claimsWire encoding, so a ticket cannot be hand-built by another package.
type Claims struct {
	extID       string
	installID   string
	revision    int64
	attempt     int64
	expiresUnix int64
}

// ExtID is the extension id the ticket binds.
func (c Claims) ExtID() string { return c.extID }

// InstallID is the storage/install identity the run started under.
func (c Claims) InstallID() string { return c.installID }

// Revision is the extension identity revision the run started under.
func (c Claims) Revision() int64 { return c.revision }

// Attempt is the per-extension run attempt.
func (c Claims) Attempt() int64 { return c.attempt }

// ExpiresUnix is the expiry instant as Unix seconds.
func (c Claims) ExpiresUnix() int64 { return c.expiresUnix }

// claimsWire is the signed JSON encoding; it is private so the domain guard
// does not count it as an exported record.
type claimsWire struct {
	ExtID       string `json:"ext"`
	InstallID   string `json:"install"`
	Revision    int64  `json:"rev"`
	Attempt     int64  `json:"attempt"`
	ExpiresUnix int64  `json:"exp"`
}

func (c Claims) MarshalJSON() ([]byte, error) {
	return json.Marshal(claimsWire{c.extID, c.installID, c.revision, c.attempt, c.expiresUnix})
}

func (c *Claims) UnmarshalJSON(b []byte) error {
	var w claimsWire
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	c.extID, c.installID, c.revision, c.attempt, c.expiresUnix = w.ExtID, w.InstallID, w.Revision, w.Attempt, w.ExpiresUnix
	return nil
}

// grant is the node's record of the one live run of an extension.
type grant struct {
	InstallID string
	Revision  int64
	Attempt   int64
	// expiresUnix is the renewable end of this attempt's ticket window. It
	// starts at the minted ticket's expiry and is extended by lease renewals
	// (Renew). The signed claims carry the original window; the grant is the
	// server-side authority for how long the fixed env ticket stays usable.
	expiresUnix int64
}

// Authority mints and verifies relay tickets and holds the active run grants.
// It is safe for concurrent use. One node process owns one Authority (the
// package default is used by the root wiring); tests build isolated ones.
type Authority struct {
	secret []byte
	now    func() time.Time

	mu     sync.Mutex
	grants map[string]grant
	next   map[string]int64
}

// NewAuthority returns an Authority with a random 32-byte signing key.
func NewAuthority() *Authority {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		// rand.Read on a healthy host cannot fail; panic rather than run with a
		// predictable key.
		panic(fmt.Sprintf("runtimerelay: cannot seed ticket key: %v", err))
	}
	return NewAuthorityWithSecret(secret, time.Now)
}

// NewAuthorityWithSecret returns an Authority with an explicit key and clock.
// It is intended for deterministic tests and for callers that persist a key.
// The key must be at least 16 bytes; it is copied.
func NewAuthorityWithSecret(secret []byte, now func() time.Time) *Authority {
	if len(secret) < 16 {
		panic("runtimerelay: ticket secret must be at least 16 bytes")
	}
	key := append([]byte(nil), secret...)
	if now == nil {
		now = time.Now
	}
	return &Authority{secret: key, now: now, grants: map[string]grant{}, next: map[string]int64{}}
}

// BeginRun registers the live run of ext and returns its attempt. A new start
// replaces the previous grant for the extension, which invalidates the old
// attempt's ticket even if its signature and expiry are still valid.
func (a *Authority) BeginRun(extID, installID string, revision int64) int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	attempt := a.next[extID] + 1
	a.next[extID] = attempt
	a.grants[extID] = grant{InstallID: installID, Revision: revision, Attempt: attempt}
	return attempt
}

// EndRun withdraws the grant only when it still belongs to attempt, so a close
// of an older run cannot revoke a newer replacement run.
func (a *Authority) EndRun(extID string, attempt int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if g, ok := a.grants[extID]; ok && g.Attempt == attempt {
		delete(a.grants, extID)
	}
}

// ActiveGrant reports the current grant for ext.
func (a *Authority) ActiveGrant(extID string) (grant, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	g, ok := a.grants[extID]
	return g, ok
}

// Mint issues a signed ticket for an already-registered run. The returned
// Claims are the exact binding embedded in the token.
func (a *Authority) Mint(extID, installID string, revision, attempt int64, ttl time.Duration) (string, Claims, error) {
	if extID == "" || attempt <= 0 {
		return "", Claims{}, fmt.Errorf("%w: missing extension or attempt", ErrTicket)
	}
	if ttl <= 0 {
		ttl = TicketLifetime
	}
	c := Claims{
		extID:       extID,
		installID:   installID,
		revision:    revision,
		attempt:     attempt,
		expiresUnix: a.now().Add(ttl).Unix(),
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", Claims{}, fmt.Errorf("%w: encode claims: %v", ErrTicket, err)
	}
	pb := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(TicketVersion + "." + pb))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	a.mu.Lock()
	if g, ok := a.grants[extID]; ok && g.Attempt == attempt {
		g.expiresUnix = c.expiresUnix
		a.grants[extID] = g
	}
	a.mu.Unlock()
	return TicketVersion + "." + pb + "." + sig, c, nil
}

// Renew extends the ticket window of the live attempt to now+ttl. It is called
// from the plugin lease renewal path so the same env-injected ticket keeps
// working across a transient relay reconnect after the original short lifetime.
// It reports false when the attempt is no longer the active grant (stopped,
// replaced or withdrawn), in which case the caller must not keep the relay.
func (a *Authority) Renew(extID string, attempt int64, ttl time.Duration) bool {
	if ttl <= 0 {
		ttl = TicketLifetime
	}
	deadline := a.now().Add(ttl).Unix()
	a.mu.Lock()
	defer a.mu.Unlock()
	g, ok := a.grants[extID]
	if !ok || g.Attempt != attempt {
		return false
	}
	g.expiresUnix = deadline
	a.grants[extID] = g
	return true
}

// RenewUntil extends the ticket window of the live attempt to the absolute
// deadline (the plugin lease's expiry). It reports false when the attempt is
// no longer the active grant.
func (a *Authority) RenewUntil(extID string, attempt int64, until time.Time) bool {
	if until.IsZero() {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	g, ok := a.grants[extID]
	if !ok || g.Attempt != attempt {
		return false
	}
	g.expiresUnix = until.Unix()
	a.grants[extID] = g
	return true
}

// Verify checks the signature, expiry and that the claims match the active
// grant revision and attempt. Any failure returns an error wrapping ErrTicket;
// callers reject the hello deterministically (fail closed).
func (a *Authority) Verify(token string) (Claims, error) {
	var c Claims
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != TicketVersion {
		return c, fmt.Errorf("%w: malformed ticket", ErrTicket)
	}
	pb, sigB64 := parts[1], parts[2]
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return c, fmt.Errorf("%w: bad signature encoding", ErrTicket)
	}
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(TicketVersion + "." + pb))
	if !hmac.Equal(mac.Sum(nil), sig) {
		return c, fmt.Errorf("%w: signature mismatch", ErrTicket)
	}
	payload, err := base64.RawURLEncoding.DecodeString(pb)
	if err != nil {
		return c, fmt.Errorf("%w: bad claims encoding", ErrTicket)
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		return c, fmt.Errorf("%w: bad claims: %v", ErrTicket, err)
	}
	if c.extID == "" || c.attempt <= 0 {
		return c, fmt.Errorf("%w: incomplete claims", ErrTicket)
	}
	a.mu.Lock()
	g, ok := a.grants[c.extID]
	a.mu.Unlock()
	if !ok {
		return c, fmt.Errorf("%w: no active run for %s", ErrTicket, c.extID)
	}
	if g.Attempt != c.attempt || g.Revision != c.revision || g.InstallID != c.installID {
		return c, fmt.Errorf("%w: grant revision/attempt mismatch", ErrTicket)
	}
	// The grant deadline is the renewable window lease renewals extend. It
	// starts at the signed expiry (set by Mint); a renewal moves it forward.
	// A zero deadline falls back to the signed claim for grants minted before
	// the field existed.
	deadline := g.expiresUnix
	if deadline == 0 {
		deadline = c.expiresUnix
	}
	if a.now().Unix() >= deadline {
		return c, fmt.Errorf("%w: expired", ErrTicket)
	}
	return c, nil
}

// DefaultAuthority is the process-wide authority the node root wiring and the
// RuntimeHost hello gate share. Production runs one node process; tests that
// need isolation construct their own Authority.
var DefaultAuthority = NewAuthority()
