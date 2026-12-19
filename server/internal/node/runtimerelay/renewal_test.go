package runtimerelay

import (
	"errors"
	"os"
	"testing"
	"time"
)

// TestTicketRenewalSurvivesOriginalWindow proves the fixed env ticket stays
// usable across a transient reconnect after its original 5-minute lifetime once
// the plugin lease is renewed, while stopping/withdrawing revokes it at once.
// The clock is injected; there is no real sleeping.
func TestTicketRenewalSurvivesOriginalWindow(t *testing.T) {
	a, now := testAuthority(t)
	const ext, install, revision = "long-ext", "inst-1", int64(3)
	attempt := a.BeginRun(ext, install, revision)
	tok, _, err := a.Mint(ext, install, revision, attempt, TicketLifetime)
	if err != nil {
		t.Fatal(err)
	}

	// Past the original 5-minute window and before any lease renewal, the same
	// ticket is rejected (the bug: a reconnect here got relay_ticket_invalid).
	*now = now.Add(TicketLifetime + 30*time.Second)
	if _, err := a.Verify(tok); !errors.Is(err, ErrTicket) {
		t.Fatalf("unrenewed ticket past its window must be rejected, got %v", err)
	}

	// A lease renewal (plugin.node.start / plugin.node.renew) extends the live
	// attempt's window to the new lease horizon.
	if !a.RenewUntil(ext, attempt, now.Add(30*time.Minute)) {
		t.Fatal("RenewUntil must extend the active attempt")
	}
	// The runtime reconnects and re-presents the SAME env ticket: it now verifies.
	if _, err := a.Verify(tok); err != nil {
		t.Fatalf("same ticket after lease renewal must verify, got %v", err)
	}

	// Time advances well beyond the original 5 minutes but stays inside the
	// renewed lease window.
	*now = now.Add(20 * time.Minute)
	if _, err := a.Verify(tok); err != nil {
		t.Fatalf("ticket must remain valid inside the renewed window, got %v", err)
	}

	// A further lease renewal pushes the window forward again.
	if !a.Renew(ext, attempt, 30*time.Minute) {
		t.Fatal("second Renew must succeed")
	}
	*now = now.Add(25 * time.Minute)
	if _, err := a.Verify(tok); err != nil {
		t.Fatalf("ticket must survive repeated lease renewals, got %v", err)
	}

	// Once the plugin stops / the run is withdrawn, the ticket is rejected
	// immediately even though the renewed deadline is still far out.
	a.EndRun(ext, attempt)
	if _, err := a.Verify(tok); !errors.Is(err, ErrTicket) {
		t.Fatalf("ticket after withdraw must be rejected immediately, got %v", err)
	}
}

// TestTicketRenewalExpiresWithoutLease shows that renewal is not an open-ended
// extension: if renewals stop, the renewed window lapses and the ticket fails.
func TestTicketRenewalExpiresWithoutLease(t *testing.T) {
	a, now := testAuthority(t)
	attempt := a.BeginRun("lease-ext", "i", 1)
	tok, _, err := a.Mint("lease-ext", "i", 1, attempt, TicketLifetime)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(6 * time.Minute) // past the initial window
	if a.Renew("lease-ext", attempt, 2*time.Minute) != true {
		t.Fatal("renew should succeed for the active attempt")
	}
	if _, err := a.Verify(tok); err != nil {
		t.Fatalf("renewed ticket should verify, got %v", err)
	}
	*now = now.Add(2*time.Minute + time.Second)
	if _, err := a.Verify(tok); !errors.Is(err, ErrTicket) {
		t.Fatalf("ticket past the renewed window must fail closed, got %v", err)
	}
}

// TestTicketRenewRejectsStaleAttempt ensures a renewal for an old or replaced
// attempt cannot resurrect its ticket.
func TestTicketRenewRejectsStaleAttempt(t *testing.T) {
	a, _ := testAuthority(t)
	old := a.BeginRun("ext", "i", 1)
	if !a.Renew("ext", old, time.Minute) {
		t.Fatal("renew of current attempt should succeed")
	}
	cur := a.BeginRun("ext", "i", 2) // version/replacement starts a new attempt
	if a.Renew("ext", old, time.Minute) {
		t.Fatal("renew of a replaced attempt must be rejected")
	}
	if a.Renew("missing", cur, time.Minute) {
		t.Fatal("renew of an unknown extension must be rejected")
	}
}

// TestRelayRenewUntilWiresAttempt proves the Relay convenience method renews
// exactly its own attempt and is nil-safe.
func TestRelayRenewUntilWiresAttempt(t *testing.T) {
	a, now := testAuthority(t)
	dir := shortDir(t)
	target := startFakeTarget(t, dir, a)
	sock := dir + "/run/runtime.sock"
	if err := os.MkdirAll(dir+"/run", 0o700); err != nil {
		t.Fatal(err)
	}
	r, ticket, err := Start(Config{
		extID: "relay-ext", installID: "i", revision: 1,
		socketPath: sock, target: target.dial(), auth: a, now: func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	if (*Relay)(nil).RenewUntil(time.Now()) {
		t.Fatal("nil relay renewal must report false")
	}
	// Past the initial window the ticket is dead until the relay lease renews.
	*now = now.Add(TicketLifetime + time.Minute)
	if _, err := a.Verify(ticket); !errors.Is(err, ErrTicket) {
		t.Fatalf("ticket should be expired before renewal, got %v", err)
	}
	if !r.RenewUntil(now.Add(30 * time.Minute)) {
		t.Fatal("Relay.RenewUntil should renew its active attempt")
	}
	if _, err := a.Verify(ticket); err != nil {
		t.Fatalf("ticket should verify after Relay renewal, got %v", err)
	}
	// Closing withdraws the grant and rejects the ticket at once.
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Verify(ticket); !errors.Is(err, ErrTicket) {
		t.Fatalf("ticket must be rejected after Relay.Close, got %v", err)
	}
}

// TestRelayRenewDeadline is the expression helper the node lease path uses:
// it returns the deadline unchanged (so the lease assignment and ticket window
// are the same instant), renews the grant, and is nil-safe.
func TestRelayRenewDeadline(t *testing.T) {
	var nilRelay *Relay
	deadline := time.Unix(1_700_000_000, 0)
	if got := nilRelay.RenewDeadline(deadline); !got.Equal(deadline) {
		t.Fatalf("nil RenewDeadline = %v, want %v", got, deadline)
	}

	a, now := testAuthority(t)
	dir := shortDir(t)
	target := startFakeTarget(t, dir, a)
	sock := dir + "/run/runtime.sock"
	if err := os.MkdirAll(dir+"/run", 0o700); err != nil {
		t.Fatal(err)
	}
	r, ticket, err := Start(Config{
		extID: "deadline-ext", installID: "i", revision: 1,
		socketPath: sock, target: target.dial(), auth: a, now: func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	want := now.Add(30 * time.Minute)
	if got := r.RenewDeadline(want); !got.Equal(want) {
		t.Fatalf("RenewDeadline = %v, want %v", got, want)
	}
	*now = want.Add(-time.Minute) // inside the renewed window
	if _, err := a.Verify(ticket); err != nil {
		t.Fatalf("ticket must verify to the RenewDeadline horizon, got %v", err)
	}
}
