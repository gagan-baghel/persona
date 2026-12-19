package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Store is the small database surface used by reconcile. Production *db.DB satisfies it directly; tests can keep every
// observable write in one fake. No root Service interface is widened.
type Store interface {
	GetTodo(ctx context.Context, id string) (*db.TodoRow, error)
	ListTodoBlockersByTodo(ctx context.Context, todoID string) ([]db.TodoBlockerRow, error)
	ListTodoPRMergeObservations(ctx context.Context, todoID string) ([]db.TodoPRMergeObservation, error)
	TodoReconcileProposalByFingerprint(ctx context.Context, todoID, fingerprint string) (*db.TodoReconcileProposal, error)
	TodoReconcileProposalByID(ctx context.Context, todoID, id string) (*db.TodoReconcileProposal, error)
	CreateTodoReconcileProposal(ctx context.Context, p db.TodoReconcileProposal) (bool, error)
	LockTodoReconcileDecision(ctx context.Context, todoID, id string) (func(), error)
	DecideTodoReconcileProposal(ctx context.Context, todoID, id, from, to string, at time.Time) (*db.TodoReconcileProposal, bool, error)
	ListTodoReconcileProposals(ctx context.Context, todoID, state string) ([]db.TodoReconcileProposal, error)
	MarkTodoRecipientInvalid(ctx context.Context, id string, at time.Time) (bool, error)
}

// config connects a thin root snapshot and the existing auto-close behavior. Nil Snapshot or Close fails closed.
type config struct {
	Snapshot SnapshotProbe
	Close    CloseFunc
	Now      func() time.Time
}

var errReconcileCloseSuppressed = errors.New("reconcile close suppressed by live protection")

type Reconciler struct {
	store    Store
	snapshot SnapshotProbe
	close    CloseFunc
	clock    func() time.Time
	machines machineResources
}

func newReconciler(store Store, cfg config) *Reconciler {
	clock := cfg.Now
	if clock == nil {
		clock = time.Now
	}
	return &Reconciler{store: store, snapshot: cfg.Snapshot, close: cfg.Close, clock: clock}
}

// NewRoot is the one-call adapter used by the existing lifecycle startup line.
func NewRoot(store any, snapshot SnapshotProbe, close CloseFunc, machines ...machineResources) *Reconciler {
	st, _ := store.(Store)
	r := newReconciler(st, config{Snapshot: snapshot, Close: close})
	if len(machines) != 0 {
		r.machines = machines[0]
	}
	return r
}

func (r *Reconciler) now() time.Time {
	if r == nil || r.clock == nil {
		return time.Now().UTC()
	}
	return r.clock().UTC()
}

// Reconcile is installed into the lifecycle runner. Probe failures are intentionally swallowed after becoming C-level;
// durable proposal/close failures are returned for lifecycle diagnostics. No path here sets done_at directly.
func (r *Reconciler) Reconcile(ctx context.Context, row db.TodoRow, mode string, autoCloseGradeA bool) error {
	if r == nil || r.store == nil || mode != ModeRepair && mode != ModeAuto || row.DoneAt != nil || row.Kind == db.KindConcern {
		return nil
	}
	if _, err := r.EvaluateCondition(ctx, row.ID); err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	evidence, ok := r.probe(probeCtx, row)
	cancel()
	if !ok || !actionableEvidence(evidence, row, r.now(), false) {
		return nil
	}
	_, err := r.apply(ctx, row, evidence, mode, autoCloseGradeA, false)
	return err
}

// ExternalAttestation accepts a server-called, explicitly bound generic receipt. B/C, malformed, old, or unverifiable
// attestations return no proposal and no error because they are ordinary inconclusive evidence, not retryable failures.
func (r *Reconciler) ExternalAttestation(ctx context.Context, mode string, autoCloseGradeA bool, in ExternalAttestation) (*Proposal, error) {
	if r == nil || r.store == nil || strings.TrimSpace(string(in.TodoID)) == "" {
		return nil, errInvalidAttestation
	}
	if mode == ModeObserve || mode == ModeOff {
		return nil, nil
	}
	if mode != ModeRepair && mode != ModeAuto {
		return nil, errInvalidAttestation
	}
	if in.Grade != GradeA || in.Kind != "" && in.Kind != KindExternalComplete {
		return nil, nil
	}
	row, err := r.store.GetTodo(ctx, strings.TrimSpace(string(in.TodoID)))
	if errors.Is(err, db.ErrTodoNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	evidence := attestationEvidence(in)
	if row == nil || !actionableEvidence(evidence, *row, r.now(), true) {
		return nil, nil
	}
	return r.apply(ctx, *row, evidence, mode, autoCloseGradeA, true)
}

// RecipientInvalid is the event-driven Lark loop. It is valid only in repair/auto and only for the exact permanent
// person-recipient codes; 230002/232009 are chat-wide refusals, and transient 429/5xx never reach this method.
func (r *Reconciler) RecipientInvalid(ctx context.Context, todoID, mode string, code int) error {
	if r == nil || r.store == nil || mode != ModeRepair && mode != ModeAuto || !permanentRecipientCode(code) {
		return nil
	}
	row, err := r.store.GetTodo(ctx, strings.TrimSpace(todoID))
	if errors.Is(err, db.ErrTodoNotFound) {
		return nil
	}
	if err != nil || row == nil || row.DoneAt != nil {
		return err
	}
	_, err = r.store.MarkTodoRecipientInvalid(ctx, row.ID, r.now())
	return err
}

// Proposal aliases the contract read model. Fingerprint and Evidence stay out of JSON; the envelope persists identity.
type Proposal = assistantwire.ReconcileProposal

func newProposal(row db.TodoRow, evidence Evidence, at time.Time) Proposal {
	evidence = normalizeEvidence(evidence)
	fingerprint := evidenceFingerprint(evidence, row.ID)
	return Proposal{ID: assistantwire.ReconcileProposalID("rcp_" + fingerprint[:24]), TodoID: wireids.TodoID(row.ID),
		EvidenceFingerprint: fingerprint, EvidenceGrade: evidence.Grade, EvidenceKind: evidence.Kind, Source: evidence.Source,
		ExternalRef: evidence.ExternalRef, Summary: evidence.Summary, ProofRef: evidenceProofRef(evidence), ObservedAt: evidence.ObservedAt,
		CreatedAt: at.UTC(), State: assistantwire.ReconcileProposalProposed, Evidence: evidence}
}

func proposalFromRow(row *db.TodoReconcileProposal) (*Proposal, error) {
	if row == nil {
		return nil, nil
	}
	var p Proposal
	if err := json.Unmarshal(row.Payload, &p); err != nil {
		return nil, fmt.Errorf("decode reconcile proposal: %w", err)
	}
	if string(p.ID) != row.ID || string(p.TodoID) != row.TodoID {
		return nil, errors.New("reconcile proposal payload identity mismatch")
	}
	p.EvidenceFingerprint = row.EvidenceFingerprint
	p.Evidence = Evidence{Grade: p.EvidenceGrade, Kind: p.EvidenceKind, Source: p.Source, ExternalRef: p.ExternalRef,
		Summary: p.Summary, ObservedAt: p.ObservedAt}
	if validHTTPSProof(p.ProofRef) {
		p.Evidence.ProofURL = p.ProofRef
	}
	p.State, p.CreatedAt = assistantwire.ReconcileProposalState(row.State), row.CreatedAt.UTC()
	if row.DecidedAt != nil {
		p.DecidedAt = row.DecidedAt.UTC()
	}
	return &p, nil
}

func proposalRow(p Proposal) (db.TodoReconcileProposal, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return db.TodoReconcileProposal{}, err
	}
	return db.TodoReconcileProposal{ID: string(p.ID), TodoID: string(p.TodoID), EvidenceFingerprint: p.EvidenceFingerprint,
		Payload: payload, State: db.TodoReconcileProposalProposed, CreatedAt: p.CreatedAt}, nil
}

func (r *Reconciler) apply(ctx context.Context, row db.TodoRow, evidence Evidence, mode string, autoCloseGradeA, external bool) (*Proposal, error) {
	if !actionableEvidence(evidence, row, r.now(), external) {
		return nil, nil
	}
	fingerprint := evidenceFingerprint(evidence, row.ID)
	protection := Protection{Protected: true}
	if mode == ModeAuto && autoCloseGradeA && evidence.Grade == GradeA {
		protection = r.autoProtection(ctx, row)
	}
	existing, err := r.store.TodoReconcileProposalByFingerprint(ctx, row.ID, fingerprint)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		p, err := proposalFromRow(existing)
		if err != nil || p.State != db.TodoReconcileProposalProposed {
			return nil, err
		}
		// A proposal from an earlier open round remains visible for owner review, but can never auto-close that round.
		if row.ReopenedAt != nil && !row.ReopenedAt.Before(p.CreatedAt) {
			return p, nil
		}
		if err := r.maybeAutoClose(ctx, row, p, mode, autoCloseGradeA, protection); err != nil {
			return p, err
		}
		return p, nil
	}
	p := newProposal(row, evidence, r.now())
	stored, err := proposalRow(p)
	if err != nil {
		return nil, err
	}
	created, err := r.store.CreateTodoReconcileProposal(ctx, stored)
	if err != nil || !created {
		return nil, err
	}
	if err := r.maybeAutoClose(ctx, row, &p, mode, autoCloseGradeA, protection); err != nil {
		return &p, err
	}
	return &p, nil
}

func autoCloseAllowed(row db.TodoRow, current *Proposal, protection Protection, now time.Time) bool {
	if !actionableEvidence(current.Evidence, row, now, false) {
		return false
	}
	why := strings.TrimSpace(protection.WhyOwner)
	return !row.LifecycleProtected && !protection.Protected && why != "irreversible" && why != "visible_to_others" &&
		(row.ReopenedAt == nil || row.ReopenedAt.Before(current.ObservedAt) && row.ReopenedAt.Before(current.CreatedAt))
}

func (r *Reconciler) autoCloseLive(ctx context.Context, current *Proposal) (*db.TodoRow, bool) {
	live, err := r.store.GetTodo(ctx, string(current.TodoID))
	if err != nil || live == nil || live.DoneAt != nil || live.Kind == db.KindConcern {
		return nil, false
	}
	if !actionableEvidence(current.Evidence, *live, r.now(), false) {
		return nil, false
	}
	protection := r.autoProtection(ctx, *live)
	if !autoCloseAllowed(*live, current, protection, r.now()) {
		return nil, false
	}
	return live, true
}

func (r *Reconciler) maybeAutoClose(ctx context.Context, row db.TodoRow, p *Proposal, mode string, subSwitch bool, protection Protection) error {
	if p == nil || mode != ModeAuto || !subSwitch || p.EvidenceGrade != GradeA || !closeEvidenceKind(p.EvidenceKind) || r.close == nil {
		return nil
	}
	why := strings.TrimSpace(protection.WhyOwner)
	if row.LifecycleProtected || protection.Protected || why == "irreversible" || why == "visible_to_others" ||
		row.Kind == db.KindConcern || row.ReopenedAt != nil && !row.ReopenedAt.Before(p.ObservedAt) {
		return nil
	}
	unlock, err := r.store.LockTodoReconcileDecision(ctx, row.ID, string(p.ID))
	if err != nil {
		return err
	}
	defer unlock()
	stored, err := r.store.TodoReconcileProposalByID(ctx, row.ID, string(p.ID))
	if errors.Is(err, db.ErrTodoReconcileProposalNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	current, err := proposalFromRow(stored)
	if err != nil || current == nil || current.State != db.TodoReconcileProposalProposed {
		return err
	}
	live, err := r.store.GetTodo(ctx, row.ID)
	if errors.Is(err, db.ErrTodoNotFound) {
		return nil
	}
	if err != nil || live == nil {
		return err
	}
	// Preserve legacy terminal settlement when the todo completed before this automatic pass; close is then a no-op.
	if live.DoneAt != nil {
		_, _, err = r.store.DecideTodoReconcileProposal(ctx, live.ID, string(current.ID), db.TodoReconcileProposalProposed,
			db.TodoReconcileProposalConfirmed, r.now())
		return err
	}
	live, ok := r.autoCloseLive(ctx, current)
	if !ok {
		return nil
	}
	// Keep the legacy automatic order: confirm first, then close. Confirmed rows never enter this proposed-only path again.
	_, changed, err := r.store.DecideTodoReconcileProposal(ctx, live.ID, string(current.ID), db.TodoReconcileProposalProposed,
		db.TodoReconcileProposalConfirmed, r.now())
	if err != nil || !changed {
		return err
	}
	_, err = r.close(ctx, live.ID, evidenceDoneReason(current.Evidence, r.now()), current.ObservedAt, db.TodoProtectionGuard(func(ctx context.Context, tx pgx.Tx, row db.TodoRow) error {
		if tx == nil {
			if _, ok := r.autoCloseLive(ctx, current); !ok {
				return errReconcileCloseSuppressed
			}
			return nil
		}
		reader, ok := r.store.(db.TodoProtectionReader)
		if !ok {
			return errors.New("reconcile store lacks transaction-scoped protection reads")
		}
		snapshot, blockers, err := reader.ReadTodoReconcileProtectionTx(ctx, tx, row.ID)
		if err != nil {
			return err
		}
		protection := autoProtectionFromParts(row, snapshot, blockers)
		if !autoCloseAllowed(row, current, protection, r.now()) {
			return errReconcileCloseSuppressed
		}
		return nil
	}))
	if errors.Is(err, errReconcileCloseSuppressed) {
		return nil
	}
	return err
}

// ListProposals is the read-only detail projection source. Decided and dismissed rows never reappear as proposals.
func ListProposals(ctx context.Context, store Store, todoID string) ([]Proposal, error) {
	if store == nil {
		return []Proposal{}, nil
	}
	rows, err := store.ListTodoReconcileProposals(ctx, todoID, db.TodoReconcileProposalProposed)
	if err != nil {
		return nil, err
	}
	out := make([]Proposal, 0, len(rows))
	for i := range rows {
		p, err := proposalFromRow(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, nil
}

// OwnerDecision converts an explicit full-credential confirmation into the existing manual-decision payload.
func OwnerDecision(p Proposal, id string, at time.Time) db.TodoDecisionRow {
	return db.TodoDecisionRow{ID: id, TodoID: string(p.TodoID), Question: "Reconcile evidence confirms completion", Choice: "Close",
		Reason: fmt.Sprintf("%s; evidence=%s source=%s ref=%s proof=%s", p.Summary, p.EvidenceKind, p.Source, p.ExternalRef, p.ProofRef),
		Source: db.DecisionManual, SourceMessage: "reconcile:" + string(p.ID), CreatedAt: at}
}
