package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
)

func openClaimsTestDB(t *testing.T) *DB {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip("test database is required")
	}
	store, err := Open(context.Background(), dsn, AllSets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func hashTestToken(raw string) string {
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

func TestCandidateCreationTriggerAndConfirmation(t *testing.T) {
	ctx := context.Background()
	store := openClaimsTestDB(t)

	issuer := "issuer-" + rand.Text()
	machine := "m-" + rand.Text()
	gen := "gen-" + rand.Text()
	subjectA := "10000000-0000-4000-8000-000000000011"
	subjectB := "10000000-0000-4000-8000-000000000022"
	auth := devicewire.ShareAuthority{Issuer: issuer, Machine: machine, Generation: gen}
	callerA := devicewire.Caller{
		Kind:            devicewire.CallerKindDevice,
		Issuer:          issuer,
		CredentialID:    "cred-a",
		OwnerSubject:    subjectA,
		BindingRevision: 1,
		AdmissionID:     "adm-a",
	}
	callerB := devicewire.Caller{
		Kind:            devicewire.CallerKindDevice,
		Issuer:          issuer,
		CredentialID:    "cred-b",
		OwnerSubject:    subjectB,
		BindingRevision: 1,
		AdmissionID:     "adm-b",
	}

	// 1. BeginSessionCreationCandidate writes claim intent; node_sessions trigger
	// reconciles into session_share_claim_candidates and NEVER session_share_ownership.
	intent, err := store.BeginSessionCreationCandidate(ctx, machine, callerA, auth)
	if err != nil {
		t.Fatalf("BeginSessionCreationCandidate: %v", err)
	}
	sid := "sess-" + rand.Text()
	if err := store.PutNodeSession(ctx, machine, sid, NodeSession{
		Launcher:       "claude",
		Cwd:            "/work",
		StartedAt:      time.Now().UTC(),
		CreationID:     intent.CreationID,
		Incarnation:    intent.Incarnation,
		TodoCreationID: "todo_claim1",
	}); err != nil {
		t.Fatalf("PutNodeSession: %v", err)
	}
	owner, err := store.SessionShareOwner(ctx, machine, sid)
	if err != nil || owner != nil {
		t.Fatalf("candidate intent must NOT establish direct ownership: owner=%+v err=%v", owner, err)
	}
	cand, err := store.SessionShareClaimCandidate(ctx, machine, sid)
	if err != nil || cand == nil {
		t.Fatalf("expected reconciled claim candidate: cand=%+v err=%v", cand, err)
	}
	if cand.Issuer != issuer || cand.CandidateSubject != subjectA || cand.Incarnation != intent.Incarnation || cand.Generation != gen || cand.CreationID != intent.CreationID {
		t.Fatalf("unexpected candidate fields: %+v", cand)
	}

	// Verify TodoCreationID persisted immutably in node_model and MergeNodeSession matches.
	loaded, err := store.NodeSessions(ctx, machine)
	if err != nil {
		t.Fatalf("NodeSessions: %v", err)
	}
	if loaded[sid].TodoCreationID != "todo_claim1" {
		t.Fatalf("TodoCreationID = %q, want todo_claim1", loaded[sid].TodoCreationID)
	}
	if err := store.PutNodeSession(ctx, machine, sid, NodeSession{
		Launcher:       "claude",
		Cwd:            "/work",
		StartedAt:      time.Now().UTC(),
		TodoCreationID: "todo_mutated",
	}); err != nil {
		t.Fatalf("second PutNodeSession: %v", err)
	}
	loaded, err = store.NodeSessions(ctx, machine)
	if err != nil {
		t.Fatalf("NodeSessions reload: %v", err)
	}
	if loaded[sid].TodoCreationID != "todo_claim1" {
		t.Fatalf("TodoCreationID mutated to %q, want immutable todo_claim1", loaded[sid].TodoCreationID)
	}

	// 2. Non-candidate B cannot confirm A's candidate.
	if _, err := store.ConfirmSessionClaim(ctx, machine, sid, callerB, auth, cand.Incarnation, "ckpt-1"); !errors.Is(err, ErrClaimNotFound) {
		t.Fatalf("non-candidate confirm err = %v, want ErrClaimNotFound", err)
	}

	// 3. Mismatched generation or incarnation must be rejected.
	wrongGen := auth
	wrongGen.Generation = "gen-rotated"
	if _, err := store.ConfirmSessionClaim(ctx, machine, sid, callerA, wrongGen, cand.Incarnation, "ckpt-1"); !errors.Is(err, ErrClaimChanged) {
		t.Fatalf("stale generation confirm err = %v, want ErrClaimChanged", err)
	}
	if _, err := store.ConfirmSessionClaim(ctx, machine, sid, callerA, auth, "wrong-incarnation", "ckpt-1"); !errors.Is(err, ErrClaimChanged) {
		t.Fatalf("wrong incarnation confirm err = %v, want ErrClaimChanged", err)
	}

	// 4. Candidate A confirms -> immutable ownership + audit row (actor_kind='candidate_device').
	confirmed, err := store.ConfirmSessionClaim(ctx, machine, sid, callerA, auth, cand.Incarnation, "ckpt-1")
	if err != nil {
		t.Fatalf("ConfirmSessionClaim: %v", err)
	}
	if confirmed.Subject != subjectA || confirmed.Incarnation != cand.Incarnation || confirmed.AuditID == "" {
		t.Fatalf("unexpected confirmed ownership: %+v", confirmed)
	}
	var actorKind, credID string
	var bindRev int64
	if err := store.pool.QueryRow(ctx, `SELECT actor_kind, credential_id, binding_revision FROM session_attribution_audit WHERE id=$1::uuid`, confirmed.AuditID).Scan(&actorKind, &credID, &bindRev); err != nil {
		t.Fatalf("audit row lookup: %v", err)
	}
	if actorKind != "candidate_device" || credID != "cred-a" || bindRev != 1 {
		t.Fatalf("unexpected audit metadata: actor_kind=%q cred=%q rev=%d", actorKind, credID, bindRev)
	}

	// 5. Second confirmation fails with ErrEnrollmentConflict (immutable ownership).
	if _, err := store.ConfirmSessionClaim(ctx, machine, sid, callerA, auth, cand.Incarnation, "ckpt-1"); !errors.Is(err, ErrEnrollmentConflict) {
		t.Fatalf("second confirm err = %v, want ErrEnrollmentConflict", err)
	}

	// 6. Forged node receipt with no matching intent writes neither ownership nor candidate.
	forgedSID := "sess-forged-" + rand.Text()
	if err := store.PutNodeSession(ctx, machine, forgedSID, NodeSession{
		Launcher:    "claude",
		Cwd:         "/work",
		StartedAt:   time.Now().UTC(),
		CreationID:  "forged-creation",
		Incarnation: "forged-incarnation",
	}); err != nil {
		t.Fatalf("PutNodeSession forged: %v", err)
	}
	if o, _ := store.SessionShareOwner(ctx, machine, forgedSID); o != nil {
		t.Fatalf("forged receipt created ownership: %+v", o)
	}
	if c, _ := store.SessionShareClaimCandidate(ctx, machine, forgedSID); c != nil {
		t.Fatalf("forged receipt created candidate: %+v", c)
	}

	// 7. Existing owned session never receives a candidate even if node_sessions updates with a claim intent.
	ownedSID := "sess-owned-" + rand.Text()
	if _, err := store.AttributeSession(ctx, SessionShareOwnership{
		Machine: machine, SessionID: ownedSID, Issuer: issuer, Subject: subjectB, Incarnation: "inc-b", Generation: gen,
	}, "admin", "pre-owned", "ckpt-pre"); err != nil {
		t.Fatalf("AttributeSession: %v", err)
	}
	intent2, err := store.BeginSessionCreationCandidate(ctx, machine, callerA, auth)
	if err != nil {
		t.Fatalf("BeginSessionCreationCandidate 2: %v", err)
	}
	if err := store.PutNodeSession(ctx, machine, ownedSID, NodeSession{
		Launcher: "claude", Cwd: "/work", StartedAt: time.Now().UTC(),
		CreationID: intent2.CreationID, Incarnation: intent2.Incarnation,
	}); err != nil {
		t.Fatalf("PutNodeSession owned: %v", err)
	}
	if c, _ := store.SessionShareClaimCandidate(ctx, machine, ownedSID); c != nil {
		t.Fatalf("already-owned session must not gain candidate: %+v", c)
	}

	// 8. Plan share origin round-trip.
	planID := "plan_" + rand.Text()
	if err := store.PutTaskPlanShareOrigin(ctx, planID, issuer, subjectA); err != nil {
		t.Fatalf("PutTaskPlanShareOrigin: %v", err)
	}
	orig, err := store.TaskPlanShareOrigin(ctx, planID)
	if err != nil || orig == nil || orig.Issuer != issuer || orig.OwnerSubject != subjectA {
		t.Fatalf("TaskPlanShareOrigin = %+v, %v", orig, err)
	}
}

func TestShareDelegationTurnReplayExpiryRevocation(t *testing.T) {
	ctx := context.Background()
	store := openClaimsTestDB(t)

	issuer := "issuer-" + rand.Text()
	subj, err := store.CreateOwnerSubject(ctx, issuer, "Owner A", "admin", "test")
	if err != nil {
		t.Fatalf("CreateOwnerSubject: %v", err)
	}
	credID := "dev-" + rand.Text()
	devRaw := "tok-" + rand.Text()
	if err := store.CreateDeviceToken(ctx, DeviceToken{ID: credID, Name: "Laptop", Role: "full", Kind: "web"}, hashTestToken(devRaw)); err != nil {
		t.Fatalf("CreateDeviceToken: %v", err)
	}
	binding, err := store.EnrollOwner(ctx, issuer, credID, subj.Subject, "admin", "enroll", 0)
	if err != nil {
		t.Fatalf("EnrollOwner: %v", err)
	}

	// 1. Happy path up to max_claims=2, then 3rd call rejected (replay limit).
	rawTok := rand.Text() + rand.Text()
	if err := store.PutShareDelegationTurn(ctx, rawTok, ShareDelegationTurn{
		ManagerID:           "assistant",
		ConversationMachine: "m1",
		ConversationSession: "conv-1",
		ClientMsgID:         "msg-1",
		Issuer:              issuer,
		CredentialID:        credID,
		OwnerSubject:        subj.Subject,
		BindingRevision:     binding.Revision,
		AdmissionID:         "adm-1",
		MaxClaims:           2,
		ExpiresAt:           time.Now().UTC().Add(30 * time.Minute),
	}); err != nil {
		t.Fatalf("PutShareDelegationTurn: %v", err)
	}
	for i := range 2 {
		id, ok, err := store.VerifyShareDelegationTurn(ctx, rawTok, "assistant", "m1", "conv-1", "msg-1", issuer)
		if err != nil || !ok || id.OwnerSubject != subj.Subject || id.CredentialID != credID {
			t.Fatalf("verify #%d: ok=%v id=%+v err=%v", i+1, ok, id, err)
		}
	}
	if _, ok, err := store.VerifyShareDelegationTurn(ctx, rawTok, "assistant", "m1", "conv-1", "msg-1", issuer); err != nil || ok {
		t.Fatalf("3rd verify past max_claims should fail: ok=%v err=%v", ok, err)
	}

	// 2. Wrong manager / conversation / client_msg_id rejected.
	rawTok2 := rand.Text() + rand.Text()
	if err := store.PutShareDelegationTurn(ctx, rawTok2, ShareDelegationTurn{
		ManagerID: "assistant", ConversationMachine: "m1", ConversationSession: "conv-2", ClientMsgID: "msg-2",
		Issuer: issuer, CredentialID: credID, OwnerSubject: subj.Subject, BindingRevision: binding.Revision,
		AdmissionID: "adm-2", MaxClaims: 16, ExpiresAt: time.Now().UTC().Add(30 * time.Minute),
	}); err != nil {
		t.Fatalf("PutShareDelegationTurn 2: %v", err)
	}
	if _, ok, _ := store.VerifyShareDelegationTurn(ctx, rawTok2, "other-mgr", "m1", "conv-2", "msg-2", issuer); ok {
		t.Fatal("wrong manager accepted")
	}
	if _, ok, _ := store.VerifyShareDelegationTurn(ctx, rawTok2, "assistant", "m1", "conv-other", "msg-2", issuer); ok {
		t.Fatal("wrong conversation accepted")
	}
	if _, ok, _ := store.VerifyShareDelegationTurn(ctx, rawTok2, "assistant", "m1", "conv-2", "msg-other", issuer); ok {
		t.Fatal("wrong client_msg_id accepted")
	}

	// 3. Revoked token rejected.
	if err := store.RevokeShareDelegationTurn(ctx, rawTok2); err != nil {
		t.Fatalf("RevokeShareDelegationTurn: %v", err)
	}
	if _, ok, _ := store.VerifyShareDelegationTurn(ctx, rawTok2, "assistant", "m1", "conv-2", "msg-2", issuer); ok {
		t.Fatal("revoked turn token accepted")
	}

	// 4. Expired token rejected.
	rawExpired := rand.Text() + rand.Text()
	if err := store.PutShareDelegationTurn(ctx, rawExpired, ShareDelegationTurn{
		ManagerID: "assistant", ConversationMachine: "m1", ConversationSession: "conv-3", ClientMsgID: "msg-3",
		Issuer: issuer, CredentialID: credID, OwnerSubject: subj.Subject, BindingRevision: binding.Revision,
		AdmissionID: "adm-3", MaxClaims: 16, ExpiresAt: time.Now().UTC().Add(-time.Minute),
	}); err != nil {
		t.Fatalf("PutShareDelegationTurn expired: %v", err)
	}
	if _, ok, _ := store.VerifyShareDelegationTurn(ctx, rawExpired, "assistant", "m1", "conv-3", "msg-3", issuer); ok {
		t.Fatal("expired turn token accepted")
	}

	// 5. Device revocation invalidates live turn token immediately.
	rawTokLive := rand.Text() + rand.Text()
	if err := store.PutShareDelegationTurn(ctx, rawTokLive, ShareDelegationTurn{
		ManagerID: "assistant", ConversationMachine: "m1", ConversationSession: "conv-4", ClientMsgID: "msg-4",
		Issuer: issuer, CredentialID: credID, OwnerSubject: subj.Subject, BindingRevision: binding.Revision,
		AdmissionID: "adm-4", MaxClaims: 16, ExpiresAt: time.Now().UTC().Add(30 * time.Minute),
	}); err != nil {
		t.Fatalf("PutShareDelegationTurn live: %v", err)
	}
	if _, err := store.WithdrawOwner(ctx, issuer, credID, "admin", "compromised", binding.Revision); err != nil {
		t.Fatalf("WithdrawOwner: %v", err)
	}
	if _, ok, _ := store.VerifyShareDelegationTurn(ctx, rawTokLive, "assistant", "m1", "conv-4", "msg-4", issuer); ok {
		t.Fatal("turn token accepted after device revocation")
	}
}

func TestSharePlanStartGrantOneTimeExpiryAndRevocation(t *testing.T) {
	store := openClaimsTestDB(t)
	ctx := context.Background()
	issuer := "hub-plan-" + rand.Text()

	subj, err := store.CreateOwnerSubject(ctx, issuer, "Owner A", "admin", "test")
	if err != nil {
		t.Fatalf("CreateOwnerSubject: %v", err)
	}
	credID := "dev-" + rand.Text()
	devRaw := "tok-" + rand.Text()
	if err := store.CreateDeviceToken(ctx, DeviceToken{
		ID: credID, Name: "Phone", Role: "full", Kind: "web",
	}, hashTestToken(devRaw)); err != nil {
		t.Fatalf("CreateDeviceToken: %v", err)
	}
	binding, err := store.EnrollOwner(ctx, issuer, credID, subj.Subject, "admin", "enroll", 0)
	if err != nil {
		t.Fatalf("EnrollOwner: %v", err)
	}

	// 1. One-time grant bound to (manager, plan, task_index, todo): succeeds once, replay fails.
	tok0 := rand.Text() + rand.Text()
	tok1 := rand.Text() + rand.Text()
	err = store.PutSharePlanStartGrants(ctx, []SharePlanStartGrant{
		{
			RawToken: tok0, ManagerID: "assistant", PlanID: "plan-1", TaskIndex: 0, TodoID: "todo_a",
			Issuer: issuer, CredentialID: credID, OwnerSubject: subj.Subject, BindingRevision: binding.Revision,
			AdmissionID: "adm-p1", ExpiresAt: time.Now().UTC().Add(5 * time.Minute),
		},
		{
			RawToken: tok1, ManagerID: "assistant", PlanID: "plan-1", TaskIndex: 1, TodoID: "todo_b",
			Issuer: issuer, CredentialID: credID, OwnerSubject: subj.Subject, BindingRevision: binding.Revision,
			AdmissionID: "adm-p1", ExpiresAt: time.Now().UTC().Add(5 * time.Minute),
		},
	})
	if err != nil {
		t.Fatalf("PutSharePlanStartGrants: %v", err)
	}
	// Duplicate (manager, plan, task_index, todo) must fail UNIQUE constraint.
	if dupErr := store.PutSharePlanStartGrants(ctx, []SharePlanStartGrant{{
		RawToken: rand.Text() + rand.Text(), ManagerID: "assistant", PlanID: "plan-1", TaskIndex: 0, TodoID: "todo_a",
		Issuer: issuer, CredentialID: credID, OwnerSubject: subj.Subject, BindingRevision: binding.Revision,
		AdmissionID: "adm-dup", ExpiresAt: time.Now().UTC().Add(5 * time.Minute),
	}}); dupErr == nil {
		t.Fatal("duplicate grant for same plan item succeeded; expected UNIQUE violation")
	}

	// Wrong manager / plan / index / todo / issuer must fail without consuming.
	if _, ok, err := store.ConsumeSharePlanStartGrant(ctx, tok0, "other-mgr", "plan-1", 0, "todo_a", issuer, "m1"); err != nil || ok {
		t.Fatalf("wrong manager accepted: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.ConsumeSharePlanStartGrant(ctx, tok0, "assistant", "plan-other", 0, "todo_a", issuer, "m1"); err != nil || ok {
		t.Fatalf("wrong plan accepted: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.ConsumeSharePlanStartGrant(ctx, tok0, "assistant", "plan-1", 1, "todo_a", issuer, "m1"); err != nil || ok {
		t.Fatalf("wrong task_index accepted: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.ConsumeSharePlanStartGrant(ctx, tok0, "assistant", "plan-1", 0, "todo_b", issuer, "m1"); err != nil || ok {
		t.Fatalf("wrong todo_id accepted: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.ConsumeSharePlanStartGrant(ctx, tok0, "assistant", "plan-1", 0, "todo_a", "other-issuer", "m1"); err != nil || ok {
		t.Fatalf("wrong issuer accepted: ok=%v err=%v", ok, err)
	}

	// Exact match succeeds once.
	ident, ok, err := store.ConsumeSharePlanStartGrant(ctx, tok0, "assistant", "plan-1", 0, "todo_a", issuer, "m1")
	if err != nil || !ok || ident.OwnerSubject != subj.Subject || ident.CredentialID != credID || ident.BindingRevision != binding.Revision {
		t.Fatalf("ConsumeSharePlanStartGrant #1: ok=%v ident=%+v err=%v", ok, ident, err)
	}
	// Replay of same plan item token fails immediately.
	if _, ok, err := store.ConsumeSharePlanStartGrant(ctx, tok0, "assistant", "plan-1", 0, "todo_a", issuer, "m1"); err != nil || ok {
		t.Fatalf("replay of consumed grant succeeded: ok=%v err=%v", ok, err)
	}

	// 2. Expired grant rejected.
	tokExp := rand.Text() + rand.Text()
	if err := store.PutSharePlanStartGrants(ctx, []SharePlanStartGrant{{
		RawToken: tokExp, ManagerID: "assistant", PlanID: "plan-exp", TaskIndex: 0, TodoID: "todo_exp",
		Issuer: issuer, CredentialID: credID, OwnerSubject: subj.Subject, BindingRevision: binding.Revision,
		AdmissionID: "adm-exp", ExpiresAt: time.Now().UTC().Add(-time.Second),
	}}); err != nil {
		t.Fatalf("PutSharePlanStartGrants expired: %v", err)
	}
	if _, ok, err := store.ConsumeSharePlanStartGrant(ctx, tokExp, "assistant", "plan-exp", 0, "todo_exp", issuer, "m1"); err != nil || ok {
		t.Fatalf("expired grant accepted: ok=%v err=%v", ok, err)
	}

	// 3. Live revocation between Start click and dispatch rejects grant immediately.
	if _, err := store.WithdrawOwner(ctx, issuer, credID, "admin", "lost device", binding.Revision); err != nil {
		t.Fatalf("WithdrawOwner: %v", err)
	}
	if _, ok, err := store.ConsumeSharePlanStartGrant(ctx, tok1, "assistant", "plan-1", 1, "todo_b", issuer, "m1"); err != nil || ok {
		t.Fatalf("grant accepted after device revocation: ok=%v err=%v", ok, err)
	}
}

func TestAdminSessionClaimCandidatesBatch(t *testing.T) {
	store := openClaimsTestDB(t)
	ctx := context.Background()
	issuer := "issuer-batch-" + rand.Text()
	otherIssuer := "issuer-other-" + rand.Text()
	subA := "10000000-0000-4000-8000-000000000101"
	subB := "10000000-0000-4000-8000-000000000102"
	m1 := "m-batch-1-" + rand.Text()
	m2 := "m-batch-2-" + rand.Text()
	gen := "gen-1"

	recordCand := func(iss, machine, sid, subj string) {
		t.Helper()
		caller := devicewire.Caller{Kind: devicewire.CallerKindDevice, Issuer: iss, CredentialID: "c1", OwnerSubject: subj, BindingRevision: 1, AdmissionID: "a1"}
		auth := devicewire.ShareAuthority{Issuer: iss, Machine: machine, Generation: gen}
		intent, err := store.BeginSessionCreationCandidate(ctx, machine, caller, auth)
		if err != nil {
			t.Fatalf("BeginSessionCreationCandidate: %v", err)
		}
		if err := store.PutNodeSession(ctx, machine, sid, NodeSession{CreationID: intent.CreationID, Incarnation: intent.Incarnation}); err != nil {
			t.Fatalf("PutNodeSession: %v", err)
		}
	}
	recordCand(issuer, m1, "s-cand-1", subA)
	recordCand(issuer, m2, "s-cand-2", subB)
	recordCand(otherIssuer, m1, "s-other-iss", subA)

	all, err := store.AdminSessionClaimCandidates(ctx, issuer, "")
	if err != nil || len(all) != 2 {
		t.Fatalf("AdminSessionClaimCandidates(all) = %+v, err=%v; want 2", all, err)
	}
	onlyM1, err := store.AdminSessionClaimCandidates(ctx, issuer, m1)
	if err != nil || len(onlyM1) != 1 || onlyM1[0].SessionID != "s-cand-1" || onlyM1[0].CandidateSubject != subA {
		t.Fatalf("AdminSessionClaimCandidates(m1) = %+v, err=%v", onlyM1, err)
	}
	// Once confirmed, session must no longer appear in AdminSessionClaimCandidates.
	callerA := devicewire.Caller{Kind: devicewire.CallerKindDevice, Issuer: issuer, CredentialID: "c1", OwnerSubject: subA, BindingRevision: 1, AdmissionID: "a1"}
	auth1 := devicewire.ShareAuthority{Issuer: issuer, Machine: m1, Generation: gen}
	if _, err := store.ConfirmSessionClaim(ctx, m1, "s-cand-1", callerA, auth1, onlyM1[0].Incarnation, "ckpt-1"); err != nil {
		t.Fatalf("ConfirmSessionClaim: %v", err)
	}
	afterM1, err := store.AdminSessionClaimCandidates(ctx, issuer, m1)
	if err != nil || len(afterM1) != 0 {
		t.Fatalf("confirmed session still returned as candidate: %+v, err=%v", afterM1, err)
	}
}
