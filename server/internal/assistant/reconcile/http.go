package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/db"
)

type FullCredentials func(*http.Request) bool
type RecordDecisionFunc func(context.Context, db.TodoDecisionRow) error
type CloseOwnerFunc func(context.Context, string, string) error

type proposalRequest struct {
	ProposalID string `json:"proposal_id"`
}

// proposalAction is the typed confirm/dismiss response. Changed=false is an idempotent replay and never invokes close.
type proposalAction struct {
	Proposal Proposal `json:"proposal"`
	Changed  bool     `json:"changed"`
}

func decodeProposalRequest(w http.ResponseWriter, r *http.Request) (string, bool) {
	var in proposalRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return "", false
	}
	id := strings.TrimSpace(in.ProposalID)
	if id == "" {
		apierr.Write(w, http.StatusBadRequest, errors.New("proposal_id is required"))
		return "", false
	}
	return id, true
}

func actionAllowed(w http.ResponseWriter, r *http.Request, store Store, full FullCredentials) (string, bool) {
	if full == nil || !full(r) {
		apierr.Write(w, http.StatusForbidden, errors.New("reconcile decisions require full credentials"))
		return "", false
	}
	if store == nil {
		apierr.Write(w, http.StatusServiceUnavailable, errors.New("reconcile proposals are unavailable"))
		return "", false
	}
	return strings.TrimSpace(r.PathValue("id")), true
}

func writeProposalError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrTodoReconcileProposalNotFound), errors.Is(err, db.ErrTodoNotFound):
		apierr.Write(w, http.StatusNotFound, err)
	case errors.Is(err, db.ErrTodoReconcileDecisionBusy):
		apierr.Write(w, http.StatusServiceUnavailable, err)
	default:
		apierr.Write(w, http.StatusInternalServerError, err)
	}
}

// ConfirmHandler runs the owner decision and error-returning close before persisting confirmation. Failures leave the
// proposal proposed and retryable; a repeated confirmed request, including after reopen, never records or closes again.
func ConfirmHandler(store Store, full FullCredentials, record RecordDecisionFunc, closeOwner CloseOwnerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		todoID, ok := actionAllowed(w, r, store, full)
		if !ok {
			return
		}
		proposalID, ok := decodeProposalRequest(w, r)
		if !ok {
			return
		}
		stored, err := store.TodoReconcileProposalByID(r.Context(), todoID, proposalID)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		proposal, err := proposalFromRow(stored)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		if proposal.State == db.TodoReconcileProposalConfirmed {
			apierr.WriteJSON(w, proposalAction{Proposal: *proposal})
			return
		}
		if proposal.State != db.TodoReconcileProposalProposed || proposal.EvidenceGrade != GradeA || !closeEvidenceKind(proposal.EvidenceKind) {
			apierr.Write(w, http.StatusConflict, errors.New("only proposed grade-A completion evidence can be confirmed"))
			return
		}
		unlock, err := store.LockTodoReconcileDecision(r.Context(), todoID, proposalID)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		defer unlock()
		// A compatibility writer reloads after locking, then keeps the entire legacy record/close/CAS order unchanged.
		stored, err = store.TodoReconcileProposalByID(r.Context(), todoID, proposalID)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		proposal, err = proposalFromRow(stored)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		if proposal.State == db.TodoReconcileProposalConfirmed {
			apierr.WriteJSON(w, proposalAction{Proposal: *proposal})
			return
		}
		if proposal.State != db.TodoReconcileProposalProposed || proposal.EvidenceGrade != GradeA || !closeEvidenceKind(proposal.EvidenceKind) {
			apierr.Write(w, http.StatusConflict, errors.New("only proposed grade-A completion evidence can be confirmed"))
			return
		}
		row, err := store.GetTodo(r.Context(), todoID)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		if row == nil || row.Kind == db.KindConcern {
			apierr.Write(w, http.StatusConflict, errors.New("this todo cannot be closed through reconciliation"))
			return
		}
		isAsk := strings.HasPrefix(todoID, "todo_ask_")
		if row.DoneAt == nil && (record == nil || !isAsk && closeOwner == nil) {
			apierr.Write(w, http.StatusServiceUnavailable, errors.New("owner confirmation is unavailable"))
			return
		}
		if row.DoneAt == nil {
			decision := OwnerDecision(*proposal, "dec_"+proposalID, time.Now().UTC())
			if err := record(r.Context(), decision); err != nil {
				writeProposalError(w, err)
				return
			}
			if !isAsk {
				if err := closeOwner(r.Context(), todoID, decision.Reason); err != nil {
					writeProposalError(w, err)
					return
				}
			}
		}
		stored, changed, err := store.DecideTodoReconcileProposal(r.Context(), todoID, proposalID,
			db.TodoReconcileProposalProposed, db.TodoReconcileProposalConfirmed, time.Now().UTC())
		if err != nil {
			writeProposalError(w, err)
			return
		}
		proposal, err = proposalFromRow(stored)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		apierr.WriteJSON(w, proposalAction{Proposal: *proposal, Changed: changed})
	}
}

// DismissHandler durably suppresses only (todo_id, evidence_fingerprint). A new external ref/proof gets a new proposal;
// a replayed dismissal and subsequent sweeps make no writes and no close calls.
func DismissHandler(store Store, full FullCredentials) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		todoID, ok := actionAllowed(w, r, store, full)
		if !ok {
			return
		}
		proposalID, ok := decodeProposalRequest(w, r)
		if !ok {
			return
		}
		stored, err := store.TodoReconcileProposalByID(r.Context(), todoID, proposalID)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		proposal, err := proposalFromRow(stored)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		if proposal.State == db.TodoReconcileProposalDismissed {
			apierr.WriteJSON(w, proposalAction{Proposal: *proposal})
			return
		}
		if proposal.State != db.TodoReconcileProposalProposed {
			apierr.Write(w, http.StatusConflict, errors.New("a confirmed reconciliation cannot be dismissed"))
			return
		}
		unlock, err := store.LockTodoReconcileDecision(r.Context(), todoID, proposalID)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		defer unlock()
		stored, err = store.TodoReconcileProposalByID(r.Context(), todoID, proposalID)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		proposal, err = proposalFromRow(stored)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		if proposal.State == db.TodoReconcileProposalDismissed {
			apierr.WriteJSON(w, proposalAction{Proposal: *proposal})
			return
		}
		if proposal.State != db.TodoReconcileProposalProposed {
			apierr.Write(w, http.StatusConflict, errors.New("a confirmed reconciliation cannot be dismissed"))
			return
		}
		stored, changed, err := store.DecideTodoReconcileProposal(r.Context(), todoID, proposalID,
			db.TodoReconcileProposalProposed, db.TodoReconcileProposalDismissed, time.Now().UTC())
		if err != nil {
			writeProposalError(w, err)
			return
		}
		proposal, err = proposalFromRow(stored)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		apierr.WriteJSON(w, proposalAction{Proposal: *proposal, Changed: changed})
	}
}
