package db

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestOwnerEnrollmentAndRevocationFence(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	subject, err := d.CreateOwnerSubject(ctx, "synthetic-authority", "Synthetic owner", "synthetic-admin", "Synthetic acceptance")
	if err != nil {
		t.Fatal(err)
	}
	other, err := d.CreateOwnerSubject(ctx, "synthetic-authority", "Other owner", "synthetic-admin", "Synthetic acceptance")
	if err != nil {
		t.Fatal(err)
	}
	id := "synthetic-owner-credential"
	if err := d.CreateDeviceToken(ctx, DeviceToken{ID: id, Name: "Synthetic device", Role: "full", Kind: "web"}, "synthetic-owner-hash"); err != nil {
		t.Fatal(err)
	}
	bound, err := d.EnrollOwner(ctx, "synthetic-authority", id, subject.Subject, "synthetic-admin", "Synthetic enrollment", 0)
	if err != nil || bound.Revision != 1 {
		t.Fatalf("enroll: %+v %v", bound, err)
	}
	if _, err := d.EnrollOwner(ctx, "synthetic-authority", id, other.Subject, "synthetic-admin", "Reassignment denied", 1); !errors.Is(err, ErrEnrollmentConflict) {
		t.Fatalf("reassigned: %v", err)
	}
	admission, release, err := d.AdmitOwner(ctx, "synthetic-authority", "synthetic-owner-hash")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if admission.Subject == nil || *admission.Subject != subject.Subject {
		t.Fatal("wrong subject")
	}
	revokeCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	_, err = d.RevokeDeviceToken(revokeCtx, id)
	cancel()
	if err == nil {
		t.Fatal("revocation bypassed admission lock")
	}
	release()
	if ok, err := d.RevokeDeviceToken(ctx, id); !ok || err != nil {
		t.Fatalf("revoke: %v %v", ok, err)
	}
	retired, err := d.OwnerBinding(ctx, "synthetic-authority", id)
	if err != nil || !retired.Revoked || retired.Revision != 2 {
		t.Fatalf("retirement: %+v %v", retired, err)
	}
	if _, _, err := d.AdmitOwner(ctx, "synthetic-authority", "synthetic-owner-hash"); !errors.Is(err, ErrOwnerAdmission) {
		t.Fatal("revoked admission succeeded")
	}
	var count int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM owner_enrollment_audit WHERE credential_id=$1 AND action='credential_revoked'`, id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("audit: %d %v", count, err)
	}
}
func TestOwnerSubjectsAreAuthorityScoped(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	s, err := d.CreateOwnerSubject(ctx, "issuer-a", "Synthetic owner", "synthetic-admin", "Synthetic acceptance")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"web", "watch", "link"} {
		id := "synthetic-authority-" + kind
		role := "full"
		if kind == "watch" {
			role = "answer"
		}
		if kind == "link" {
			role = "link"
		}
		if err := d.CreateDeviceToken(ctx, DeviceToken{ID: id, Kind: kind, Role: role}, id+"-hash"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.EnrollOwner(ctx, "issuer-b", id, s.Subject, "synthetic-admin", "Wrong authority", 0); !errors.Is(err, ErrEnrollmentConflict) {
			t.Fatalf("cross authority: %v", err)
		}
		_, err = d.EnrollOwner(ctx, "issuer-a", id, s.Subject, "synthetic-admin", "Synthetic enrollment", 0)
		if kind == "web" && err != nil {
			t.Fatal(err)
		}
		if kind != "web" && !errors.Is(err, ErrEnrollmentConflict) {
			t.Fatalf("enrolled %s", kind)
		}
	}
}
func TestOwnerWithdrawalAndSameSubjectDevices(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	s, err := d.CreateOwnerSubject(ctx, "withdrawal-authority", "Synthetic owner", "synthetic-admin", "Synthetic acceptance")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"synthetic-device-a", "synthetic-device-b"} {
		if err := d.CreateDeviceToken(ctx, DeviceToken{ID: id, Kind: "ios", Role: "full"}, id+"-hash"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.EnrollOwner(ctx, "withdrawal-authority", id, s.Subject, "synthetic-admin", "Synthetic enrollment", 0); err != nil {
			t.Fatal(err)
		}
	}
	b, err := d.WithdrawOwner(ctx, "withdrawal-authority", "synthetic-device-a", "synthetic-admin", "Synthetic withdrawal", 1)
	if err != nil || !b.Revoked || b.Revision != 2 {
		t.Fatalf("withdrawal: %+v %v", b, err)
	}
	if _, err := d.EnrollOwner(ctx, "withdrawal-authority", "synthetic-device-a", s.Subject, "synthetic-admin", "No revival", 2); !errors.Is(err, ErrEnrollmentConflict) {
		t.Fatal("revived binding")
	}
	_, release, err := d.AdmitOwner(ctx, "withdrawal-authority", "synthetic-device-b-hash")
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestOwnerBindingsBatchAndEligibility(t *testing.T) {
	for _, tc := range []struct {
		role, kind string
		want       bool
	}{
		{"full", "phone", true},
		{"full", "ios", true},
		{"full", "web", true},
		{"full", "other", true},
		{"answer", "watch", false},
		{"link", "link", false},
		{"readonly", "readonly", false},
		{"scoped", "web", false},
		{"full", "link", false},
		{"full", "peer", false},
		{"full", "extension", false},
		{"full", "pair", false},
		{"full", "master", false},
		{"full", "manager", false},
	} {
		if got := OrdinaryOwnerCredential(tc.role, tc.kind); got != tc.want {
			t.Errorf("OrdinaryOwnerCredential(%q, %q) = %v, want %v", tc.role, tc.kind, got, tc.want)
		}
	}

	d := open(t)
	ctx := context.Background()
	subA, err := d.CreateOwnerSubject(ctx, "batch-issuer-a", "Owner A", "synthetic-admin", "Synthetic acceptance")
	if err != nil {
		t.Fatal(err)
	}
	subB, err := d.CreateOwnerSubject(ctx, "batch-issuer-b", "Owner B", "synthetic-admin", "Synthetic acceptance")
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []DeviceToken{
		{ID: "batch-enrolled", Name: "Phone", Role: "full", Kind: "phone"},
		{ID: "batch-retired", Name: "Old phone", Role: "full", Kind: "phone"},
		{ID: "batch-other-issuer", Name: "Foreign phone", Role: "full", Kind: "phone"},
		{ID: "batch-unbound", Name: "Browser", Role: "full", Kind: "other"},
	} {
		if err := d.CreateDeviceToken(ctx, tok, tok.ID+"-hash"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.EnrollOwner(ctx, "batch-issuer-a", "batch-enrolled", subA.Subject, "synthetic-admin", "Enroll", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.EnrollOwner(ctx, "batch-issuer-a", "batch-retired", subA.Subject, "synthetic-admin", "Enroll", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.WithdrawOwner(ctx, "batch-issuer-a", "batch-retired", "synthetic-admin", "Withdraw", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := d.EnrollOwner(ctx, "batch-issuer-b", "batch-other-issuer", subB.Subject, "synthetic-admin", "Enroll other", 0); err != nil {
		t.Fatal(err)
	}

	rows, err := d.OwnerBindings(ctx, "batch-issuer-a")
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]OwnerBinding{}
	for _, r := range rows {
		byID[r.CredentialID] = r
	}
	if b, ok := byID["batch-enrolled"]; !ok || b.Subject == nil || *b.Subject != subA.Subject || b.Revision != 1 || b.Revoked || b.Issuer != "batch-issuer-a" {
		t.Fatalf("enrolled binding mismatch: %+v", b)
	}
	if b, ok := byID["batch-retired"]; !ok || b.Subject == nil || *b.Subject != subA.Subject || b.Revision != 2 || !b.Revoked || b.Issuer != "batch-issuer-a" {
		t.Fatalf("retired binding mismatch: %+v", b)
	}
	if b, ok := byID["batch-other-issuer"]; !ok || b.Subject != nil || b.Revision != 0 || b.Issuer != "batch-issuer-b" {
		t.Fatalf("foreign-authority binding should hide foreign subject and keep issuer: %+v", b)
	}
	if _, ok := byID["batch-unbound"]; ok {
		t.Fatalf("unbound credential unexpectedly returned in OwnerBindings")
	}
}

func TestOwnerSubjectRenameAndAudit(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	sub, err := d.CreateOwnerSubject(ctx, "rename-issuer", "Initial Name", "admin-1", "Initial creation")
	if err != nil {
		t.Fatal(err)
	}
	if sub.Revision != 1 || sub.Label != "Initial Name" {
		t.Fatalf("unexpected initial subject: %+v", sub)
	}

	// Valid rename increments revision and writes a subject_renamed audit record.
	renamed, err := d.RenameOwnerSubject(ctx, "rename-issuer", sub.Subject, "Updated Name", "admin-2", "Renamed in test", 1)
	if err != nil {
		t.Fatalf("RenameOwnerSubject: %v", err)
	}
	if renamed.Subject != sub.Subject || renamed.Label != "Updated Name" || renamed.Revision != 2 {
		t.Fatalf("unexpected renamed subject: %+v", renamed)
	}

	// Stale expected_revision fails with ErrEnrollmentConflict.
	if _, err := d.RenameOwnerSubject(ctx, "rename-issuer", sub.Subject, "Stale Name", "admin-2", "Stale write", 1); !errors.Is(err, ErrEnrollmentConflict) {
		t.Fatalf("stale rename: got %v, want ErrEnrollmentConflict", err)
	}

	// Wrong authority cannot see or rename the subject.
	if _, err := d.RenameOwnerSubject(ctx, "other-issuer", sub.Subject, "Hijack", "admin-2", "Cross authority", 2); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("cross-authority rename: got %v, want pgx.ErrNoRows", err)
	}

	// Invalid label or empty reason rejected.
	if _, err := d.RenameOwnerSubject(ctx, "rename-issuer", sub.Subject, "   ", "admin-2", "Blank label", 2); !errors.Is(err, ErrEnrollmentConflict) {
		t.Fatalf("blank label: got %v, want ErrEnrollmentConflict", err)
	}
	if _, err := d.RenameOwnerSubject(ctx, "rename-issuer", sub.Subject, "Valid", "admin-2", "", 2); !errors.Is(err, ErrEnrollmentConflict) {
		t.Fatalf("empty reason: got %v, want ErrEnrollmentConflict", err)
	}

	// Audit table records subject_renamed with new revision, administrator, and reason.
	var action, admin, reason string
	var rev int64
	if err := d.pool.QueryRow(ctx,
		`SELECT action, administrator, reason, revision FROM owner_enrollment_audit WHERE issuer=$1 AND subject=$2::uuid AND action='subject_renamed'`,
		"rename-issuer", sub.Subject,
	).Scan(&action, &admin, &reason, &rev); err != nil {
		t.Fatalf("query subject_renamed audit: %v", err)
	}
	if action != "subject_renamed" || admin != "admin-2" || reason != "Renamed in test" || rev != 2 {
		t.Fatalf("unexpected audit row: action=%q admin=%q reason=%q rev=%d", action, admin, reason, rev)
	}
}

func TestAdminSharingInventoryQueries(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	subA := "20000000-0000-4000-8000-000000000001"
	subB := "20000000-0000-4000-8000-000000000002"

	o1, err := d.AttributeSession(ctx, SessionShareOwnership{
		Machine: "inv-box-1", SessionID: "inv-sess-1", Issuer: "inv-issuer-a",
		Subject: subA, Incarnation: "inc-1", Generation: "gen-1",
	}, "admin-1", "Claimed in test", "chk-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.AttributeSession(ctx, SessionShareOwnership{
		Machine: "inv-box-2", SessionID: "inv-sess-2", Issuer: "inv-issuer-a",
		Subject: subA, Incarnation: "inc-2", Generation: "gen-2",
	}, "admin-1", "Claimed in test", "chk-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AttributeSession(ctx, SessionShareOwnership{
		Machine: "inv-box-1", SessionID: "inv-sess-other", Issuer: "inv-issuer-b",
		Subject: subB, Incarnation: "inc-3", Generation: "gen-3",
	}, "admin-1", "Other issuer", "chk-3"); err != nil {
		t.Fatal(err)
	}

	// Save a share for issuer A and one for issuer B.
	secretHash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	otherHash := "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	err = d.ShareTransaction(ctx, func(tx *ShareTx) error {
		if err := tx.SaveShare(ShareRow{
			ID: "share-inv-a", Issuer: "inv-issuer-a", Subject: subA,
			Machine: o1.Machine, Session: o1.SessionID, Hash: secretHash,
			Expires: time.Now().Add(24 * time.Hour), Live: false, Active: true,
			Header: json.RawMessage(`{"Meta":{"share_id":"share-inv-a","status":"active"}}`),
			Body:   json.RawMessage(`{"secret_body":"must_not_load"}`),
		}); err != nil {
			return err
		}
		return tx.SaveShare(ShareRow{
			ID: "share-inv-b", Issuer: "inv-issuer-b", Subject: subB,
			Machine: "inv-box-1", Session: "inv-sess-other", Hash: otherHash,
			Expires: time.Now().Add(24 * time.Hour), Live: false, Active: true,
			Header: json.RawMessage(`{"Meta":{"share_id":"share-inv-b","status":"active"}}`),
			Body:   json.RawMessage(`{"secret_body":"other_issuer"}`),
		})
	})
	if err != nil {
		t.Fatal(err)
	}

	allA, err := d.AdminSessionOwnerships(ctx, "inv-issuer-a", "")
	if err != nil {
		t.Fatalf("AdminSessionOwnerships all: %v", err)
	}
	if len(allA) != 2 {
		t.Fatalf("expected 2 ownerships for inv-issuer-a, got %d: %+v", len(allA), allA)
	}
	if allA[0].AttributedAt.IsZero() {
		t.Fatalf("expected non-zero AttributedAt: %+v", allA[0])
	}

	box1Only, err := d.AdminSessionOwnerships(ctx, "inv-issuer-a", "inv-box-1")
	if err != nil {
		t.Fatalf("AdminSessionOwnerships machine filter: %v", err)
	}
	if len(box1Only) != 1 || box1Only[0].SessionID != "inv-sess-1" {
		t.Fatalf("expected only inv-sess-1 for inv-box-1, got %+v", box1Only)
	}

	sharesA, err := d.AdminShareHeaders(ctx, "inv-issuer-a")
	if err != nil {
		t.Fatalf("AdminShareHeaders: %v", err)
	}
	if len(sharesA) != 1 || sharesA[0].ID != "share-inv-a" {
		t.Fatalf("expected 1 share for inv-issuer-a, got %+v", sharesA)
	}
	if sharesA[0].Hash != "" || len(sharesA[0].Body) != 0 {
		t.Fatalf("AdminShareHeaders must never load token_hash or full body: hash=%q bodyLen=%d", sharesA[0].Hash, len(sharesA[0].Body))
	}
}
