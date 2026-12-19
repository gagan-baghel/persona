package runtimerelay

import (
	"errors"
	"testing"
	"time"
)

func testAuthority(t *testing.T) (*Authority, *time.Time) {
	t.Helper()
	base := time.Unix(1_700_000_000, 0)
	now := base
	a := NewAuthorityWithSecret([]byte("0123456789abcdef0123456789abcdef"), func() time.Time { return now })
	return a, &now
}

func TestTicketRoundTrip(t *testing.T) {
	a, _ := testAuthority(t)
	attempt := a.BeginRun("ext.example", "install-1", 7)
	tok, claims, err := a.Mint("ext.example", "install-1", 7, attempt, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.Verify(tok)
	if err != nil {
		t.Fatalf("valid ticket rejected: %v", err)
	}
	if got != claims {
		t.Fatalf("claims mismatch: %+v vs %+v", got, claims)
	}
}

func TestTicketForgedAndTampered(t *testing.T) {
	a, _ := testAuthority(t)
	other := NewAuthorityWithSecret([]byte("fedcba9876543210fedcba9876543210"), time.Now)
	attempt := a.BeginRun("ext.example", "install-1", 1)
	tok, _, err := a.Mint("ext.example", "install-1", 1, attempt, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// A ticket signed by another node's key is forged.
	if _, err := other.Verify(tok); !errors.Is(err, ErrTicket) {
		t.Fatalf("foreign-key ticket must fail ErrTicket, got %v", err)
	}
	// Flip a byte in the payload.
	tampered := tok[:len(tok)-2] + "AA"
	if _, err := a.Verify(tampered); !errors.Is(err, ErrTicket) {
		t.Fatalf("tampered ticket must fail ErrTicket, got %v", err)
	}
	if _, err := a.Verify("garbage"); !errors.Is(err, ErrTicket) {
		t.Fatalf("malformed ticket must fail ErrTicket, got %v", err)
	}
}

func TestTicketExpiry(t *testing.T) {
	a, now := testAuthority(t)
	attempt := a.BeginRun("ext.example", "i", 1)
	tok, _, err := a.Mint("ext.example", "i", 1, attempt, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(61 * time.Second)
	if _, err := a.Verify(tok); !errors.Is(err, ErrTicket) {
		t.Fatalf("expired ticket must fail ErrTicket, got %v", err)
	}
}

func TestTicketWrongRevisionAttemptAndRevoke(t *testing.T) {
	a, _ := testAuthority(t)
	attempt := a.BeginRun("ext.example", "i", 1)
	tok1, _, _ := a.Mint("ext.example", "i", 1, attempt, time.Minute)

	// A new start replaces the grant: attempt increments and revision may change.
	attempt2 := a.BeginRun("ext.example", "i", 2)
	if attempt2 != attempt+1 {
		t.Fatalf("attempt should increment: %d", attempt2)
	}
	if _, err := a.Verify(tok1); !errors.Is(err, ErrTicket) {
		t.Fatalf("old attempt ticket must be rejected after replacement, got %v", err)
	}
	tok2, _, err := a.Mint("ext.example", "i", 2, attempt2, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Verify(tok2); err != nil {
		t.Fatalf("current ticket rejected: %v", err)
	}

	// Lease stop withdraws the grant.
	a.EndRun("ext.example", attempt2)
	if _, err := a.Verify(tok2); !errors.Is(err, ErrTicket) {
		t.Fatalf("ticket after EndRun must be rejected, got %v", err)
	}
}

func TestTicketEndRunDoesNotRevokeNewerAttempt(t *testing.T) {
	a, _ := testAuthority(t)
	old := a.BeginRun("ext.example", "i", 1)
	cur := a.BeginRun("ext.example", "i", 2)
	a.EndRun("ext.example", old) // a stale close must not remove the current grant
	if _, ok := a.ActiveGrant("ext.example"); !ok {
		t.Fatal("stale EndRun removed the current grant")
	}
	_ = cur
}
