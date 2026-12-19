package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func fullTestCredentials(r *http.Request) bool {
	role := r.Header.Get("X-Persona-Role")
	return role == "" || role == "full"
}

func proposalRequestForTest(todoID, action string, proposalID any, role string) (*httptest.ResponseRecorder, *http.Request) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+todoID+"/reconcile/"+action,
		strings.NewReader(`{"proposal_id":`+strconvQuote(fmt.Sprint(proposalID))+`}`))
	req.SetPathValue("id", todoID)
	req.Header.Set("X-Persona-Role", role)
	return httptest.NewRecorder(), req
}

func strconvQuote(s string) string {
	encoded, _ := json.Marshal(s)
	return string(encoded)
}

func TestDismissIsFullCredentialAndIdempotentAcrossSweeps(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
	h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now.Add(-time.Minute)}}
	if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeRepair, false); err != nil {
		t.Fatal(err)
	}
	proposal := h.store.proposal(t)
	handler := DismissHandler(h.store, fullTestCredentials)
	w, req := proposalRequestForTest("todo_1", "dismiss", proposal.ID, "extension")
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || h.store.proposal(t).State != db.TodoReconcileProposalProposed {
		t.Fatalf("extension dismiss status=%d state=%s", w.Code, h.store.proposal(t).State)
	}
	w, req = proposalRequestForTest("todo_1", "dismiss", proposal.ID, "full")
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("dismiss status=%d body=%s", w.Code, w.Body.String())
	}
	var first proposalAction
	if err := json.Unmarshal(w.Body.Bytes(), &first); err != nil || !first.Changed || first.Proposal.State != db.TodoReconcileProposalDismissed {
		t.Fatalf("first dismiss=%+v err=%v", first, err)
	}
	decidedAt := first.Proposal.DecidedAt
	for range 3 {
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeAuto, true); err != nil {
			t.Fatalf("later sweep: %v", err)
		}
		w, req = proposalRequestForTest("todo_1", "dismiss", proposal.ID, "full")
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("dismiss replay status=%d", w.Code)
		}
		var replay proposalAction
		if err := json.Unmarshal(w.Body.Bytes(), &replay); err != nil || replay.Changed || replay.Proposal.DecidedAt.IsZero() || !replay.Proposal.DecidedAt.Equal(decidedAt) {
			t.Fatalf("replay=%+v err=%v want decided_at=%v", replay, err, decidedAt)
		}
	}
	if len(h.store.proposals) != 1 || len(h.closes) != 0 || h.store.todos["todo_1"].DoneAt != nil {
		t.Fatalf("dismissal was not idempotent: proposals=%d closes=%d", len(h.store.proposals), len(h.closes))
	}
}

func TestConfirmRunsOwnerPathOnceAndNotAfterReopen(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
	proposal, err := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, h.attestation("todo_1"))
	if err != nil || proposal == nil {
		t.Fatalf("proposal=%+v err=%v", proposal, err)
	}
	recordCalls, closeCalls := 0, 0
	handler := ConfirmHandler(h.store, fullTestCredentials, func(_ context.Context, decision db.TodoDecisionRow) error {
		recordCalls++
		if got := h.store.proposal(t).State; got != db.TodoReconcileProposalProposed {
			t.Fatalf("record ran after confirmation: %q", got)
		}
		return nil
	}, func(_ context.Context, todoID, reason string) error {
		closeCalls++
		if reason == "" || h.store.proposal(t).State != db.TodoReconcileProposalProposed {
			t.Fatalf("close ran before record/confirmation or lost reason: %q", reason)
		}
		row := h.store.todos[todoID]
		row.DoneAt, row.DoneReason = &now, reason
		h.store.todos[todoID] = row
		return nil
	})
	w, req := proposalRequestForTest("todo_1", "confirm", proposal.ID, "extension")
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || recordCalls != 0 || closeCalls != 0 {
		t.Fatalf("extension confirm status=%d record=%d close=%d", w.Code, recordCalls, closeCalls)
	}
	w, req = proposalRequestForTest("todo_1", "confirm", proposal.ID, "full")
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || recordCalls != 1 || closeCalls != 1 {
		t.Fatalf("confirm status=%d body=%s record=%d close=%d", w.Code, w.Body.String(), recordCalls, closeCalls)
	}
	var action proposalAction
	if err := json.Unmarshal(w.Body.Bytes(), &action); err != nil || !action.Changed || action.Proposal.State != db.TodoReconcileProposalConfirmed {
		t.Fatalf("action=%+v err=%v", action, err)
	}
	reopened := now.Add(time.Minute)
	row := h.store.todos["todo_1"]
	row.DoneAt, row.ReopenedAt = nil, &reopened
	h.store.todos["todo_1"] = row
	for range 2 {
		w, req = proposalRequestForTest("todo_1", "confirm", proposal.ID, "full")
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK || recordCalls != 1 || closeCalls != 1 {
			t.Fatalf("confirmed replay status=%d record=%d close=%d", w.Code, recordCalls, closeCalls)
		}
	}
	if h.store.todos["todo_1"].DoneAt != nil {
		t.Fatal("confirmed evidence replay closed the reopened todo")
	}
}

func TestConfirmRecordAndCloseFailuresRemainRetryable(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name          string
		recordErr     error
		firstCloseErr error
	}{
		{name: "record failure", recordErr: errors.New("decision store unavailable")},
		{name: "close failure", firstCloseErr: errors.New("todo store unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
			proposal, _ := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, h.attestation("todo_1"))
			recordCalls, closeCalls, attempts := 0, 0, 0
			handler := ConfirmHandler(h.store, fullTestCredentials, func(context.Context, db.TodoDecisionRow) error {
				recordCalls++
				return tc.recordErr
			}, func(_ context.Context, id, reason string) error {
				closeCalls++
				attempts++
				if attempts == 1 && tc.firstCloseErr != nil {
					return tc.firstCloseErr
				}
				row := h.store.todos[id]
				row.DoneAt, row.DoneReason = &now, reason
				h.store.todos[id] = row
				return nil
			})
			w, req := proposalRequestForTest("todo_1", "confirm", proposal.ID, "full")
			handler.ServeHTTP(w, req)
			if w.Code != http.StatusInternalServerError || h.store.proposal(t).State != db.TodoReconcileProposalProposed || h.store.todos["todo_1"].DoneAt != nil {
				t.Fatalf("failed confirm status=%d state=%s row=%+v", w.Code, h.store.proposal(t).State, h.store.todos["todo_1"])
			}
			if tc.recordErr != nil && closeCalls != 0 {
				t.Fatal("close ran after record failure")
			}
			// The injected errors are one-shot; record failure is consumed here, close failure was consumed above.
			tc.recordErr = nil
			w, req = proposalRequestForTest("todo_1", "confirm", proposal.ID, "full")
			handler.ServeHTTP(w, req)
			if w.Code != http.StatusOK || h.store.proposal(t).State != db.TodoReconcileProposalConfirmed || h.store.todos["todo_1"].DoneAt == nil {
				t.Fatalf("retry status=%d state=%s row=%+v", w.Code, h.store.proposal(t).State, h.store.todos["todo_1"])
			}
			wantClose := 1
			if tc.firstCloseErr != nil {
				wantClose = 2
			}
			if recordCalls != 2 || closeCalls != wantClose {
				t.Fatalf("record=%d close=%d, want close=%d", recordCalls, closeCalls, wantClose)
			}
		})
	}
}

func TestConfirmCASFailureAfterCloseFinalizesWithoutDuplicateWork(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
	proposal, _ := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, h.attestation("todo_1"))
	h.store.decideErr = errors.New("confirmation store unavailable")
	recordCalls, closeCalls := 0, 0
	handler := ConfirmHandler(h.store, fullTestCredentials, func(context.Context, db.TodoDecisionRow) error {
		recordCalls++
		return nil
	}, func(_ context.Context, id, reason string) error {
		closeCalls++
		row := h.store.todos[id]
		row.DoneAt, row.DoneReason = &now, reason
		h.store.todos[id] = row
		return nil
	})
	w, req := proposalRequestForTest("todo_1", "confirm", proposal.ID, "full")
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError || recordCalls != 1 || closeCalls != 1 || h.store.todos["todo_1"].DoneAt == nil {
		t.Fatalf("first confirm status=%d record=%d close=%d", w.Code, recordCalls, closeCalls)
	}
	h.store.decideErr = nil
	w, req = proposalRequestForTest("todo_1", "confirm", proposal.ID, "full")
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || h.store.proposal(t).State != db.TodoReconcileProposalConfirmed || recordCalls != 1 || closeCalls != 1 {
		t.Fatalf("retry status=%d state=%s record=%d close=%d", w.Code, h.store.proposal(t).State, recordCalls, closeCalls)
	}
}

func TestConfirmRejectsRemovedWakeEvidenceKinds(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, kind := range []Kind{Kind("blocker_resolved"), Kind("machine_online")} {
		t.Run(string(kind), func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
			proposal, _ := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, h.attestation("todo_1"))
			key := h.store.byID["todo_1\x00"+string(proposal.ID)]
			stored := h.store.proposals[key]
			var payload Proposal
			if err := json.Unmarshal(stored.Payload, &payload); err != nil {
				t.Fatal(err)
			}
			payload.EvidenceKind = kind
			stored.Payload, _ = json.Marshal(payload)
			h.store.proposals[key] = stored
			called := false
			handler := ConfirmHandler(h.store, fullTestCredentials, func(context.Context, db.TodoDecisionRow) error { called = true; return nil },
				func(context.Context, string, string) error { called = true; return nil })
			w, req := proposalRequestForTest("todo_1", "confirm", proposal.ID, "full")
			handler.ServeHTTP(w, req)
			if w.Code != http.StatusConflict || called {
				t.Fatalf("removed evidence %s confirmed: status=%d called=%v", kind, w.Code, called)
			}
		})
	}
}

func TestDismissedProposalCannotBeConfirmed(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
	proposal, _ := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, h.attestation("todo_1"))
	w, req := proposalRequestForTest("todo_1", "dismiss", proposal.ID, "full")
	DismissHandler(h.store, fullTestCredentials).ServeHTTP(w, req)
	called := false
	w, req = proposalRequestForTest("todo_1", "confirm", proposal.ID, "full")
	ConfirmHandler(h.store, fullTestCredentials, func(context.Context, db.TodoDecisionRow) error { called = true; return nil }, nil).ServeHTTP(w, req)
	if w.Code != http.StatusConflict || called {
		t.Fatalf("dismissed confirm status=%d called=%v", w.Code, called)
	}
}

func TestProposalHandlersFailClosedWithoutCredentialsOrStore(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"proposal_id":"rcp_1"}`))
	req.SetPathValue("id", "todo_1")
	w := httptest.NewRecorder()
	ConfirmHandler(nil, nil, nil, nil).ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("nil credentials status=%d", w.Code)
	}
	w = httptest.NewRecorder()
	DismissHandler(nil, fullTestCredentials).ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil store status=%d", w.Code)
	}
}

func TestListProposalsProjectsOnlyProposedRows(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
	in := h.attestation("todo_1")
	first, _ := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, in)
	in.ExternalRef, in.ProofURL = "run-2", "https://proof.example/run-2"
	second, _ := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, in)
	list, err := ListProposals(context.Background(), h.store, "todo_1")
	if err != nil || len(list) != 2 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	w, req := proposalRequestForTest("todo_1", "dismiss", first.ID, "full")
	DismissHandler(h.store, fullTestCredentials).ServeHTTP(w, req)
	list, err = ListProposals(context.Background(), h.store, "todo_1")
	if err != nil || len(list) != 1 || list[0].ID != second.ID {
		t.Fatalf("after dismiss list=%+v err=%v", list, err)
	}
}

func TestProposalDecisionUsesManualOwnerEvidence(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
	proposal, _ := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, h.attestation("todo_1"))
	decision := OwnerDecision(*proposal, "dec_owner", now)
	if decision.Source != db.DecisionManual || decision.SourceMachine != "" || decision.SourceSession != "" ||
		decision.SourceMessage != "reconcile:"+string(proposal.ID) || !strings.Contains(decision.Reason, proposal.ProofRef) {
		t.Fatalf("decision=%+v", decision)
	}
}
