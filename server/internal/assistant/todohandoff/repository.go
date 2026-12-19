package todohandoff

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Store is the persistence boundary for context handoff artifacts.
type Store interface {
	CreateTodoContextHandoff(ctx context.Context, r db.TodoContextHandoffRow) (*db.TodoContextHandoffRow, bool, error)
	UpdateTodoContextHandoffDelivery(ctx context.Context, id, targetMachine, targetSession, targetAgent, status, deliveryError string, at time.Time) (*db.TodoContextHandoffRow, error)
	GetTodoContextHandoff(ctx context.Context, id string) (*db.TodoContextHandoffRow, error)
	GetTodoContextHandoffByOperation(ctx context.Context, todoID, operationID string) (*db.TodoContextHandoffRow, error)
	ListTodoContextHandoffs(ctx context.Context, todoID string) ([]db.TodoContextHandoffRow, error)
}

var _ Store = (*db.DB)(nil)

var errStore = errors.New("to-do handoff store unavailable")

// Repository projects the persisted handoff rows to their HTTP representation.
type Repository struct{ store Store }

// NewRepository binds the handoff store used for the current operation.
func NewRepository(store Store) Repository { return Repository{store: store} }

// Save writes a new handoff or returns the recorded result of a racing request.
func (p Repository) Save(ctx context.Context, h assistantwire.TodoContextHandoff) (assistantwire.TodoContextHandoff, bool, error) {
	st := p.store
	if st == nil {
		return assistantwire.TodoContextHandoff{}, false, errStore
	}
	row, created, err := st.CreateTodoContextHandoff(ctx, todoContextHandoffToRow(h))
	if err != nil {
		return assistantwire.TodoContextHandoff{}, false, err
	}
	return todoContextHandoffFromRow(*row), created, nil
}

// RecordDelivery records the observed outcome at the supplied instant.
func (p Repository) RecordDelivery(ctx context.Context, id, machine, session, agent, status, detail string, at time.Time) (assistantwire.TodoContextHandoff, error) {
	st := p.store
	if st == nil {
		return assistantwire.TodoContextHandoff{}, errStore
	}
	row, err := st.UpdateTodoContextHandoffDelivery(ctx, id, machine, session, agent, status, detail, at)
	if err != nil {
		return assistantwire.TodoContextHandoff{}, err
	}
	if row == nil {
		return assistantwire.TodoContextHandoff{}, errors.New("to-do handoff disappeared before recording delivery")
	}
	return todoContextHandoffFromRow(*row), nil
}

// Get reads a handoff by its record id.
func (p Repository) Get(ctx context.Context, id string) (*assistantwire.TodoContextHandoff, error) {
	st := p.store
	if st == nil {
		return nil, errStore
	}
	return readTodoHandoff(st.GetTodoContextHandoff(ctx, id))
}

// GetByOperation reads a previously recorded attempt.
func (p Repository) GetByOperation(ctx context.Context, todoID, operationID string) (*assistantwire.TodoContextHandoff, error) {
	st := p.store
	if st == nil {
		return nil, errStore
	}
	return readTodoHandoff(st.GetTodoContextHandoffByOperation(ctx, todoID, operationID))
}

func readTodoHandoff(row *db.TodoContextHandoffRow, err error) (*assistantwire.TodoContextHandoff, error) {
	if row == nil || err != nil {
		return nil, err
	}
	h := todoContextHandoffFromRow(*row)
	return &h, nil
}

// List reads a to-do’s handoff history in storage order.
func (p Repository) List(ctx context.Context, todoID string) ([]assistantwire.TodoContextHandoff, error) {
	st := p.store
	if st == nil {
		return nil, errStore
	}
	rows, err := st.ListTodoContextHandoffs(ctx, todoID)
	if err != nil {
		return nil, err
	}
	out := make([]assistantwire.TodoContextHandoff, 0, len(rows))
	for _, row := range rows {
		out = append(out, todoContextHandoffFromRow(row))
	}
	return out, nil
}

// Latest returns the most recent handoff when available.
func (p Repository) Latest(ctx context.Context, todoID string) *assistantwire.TodoContextHandoff {
	list, err := p.List(ctx, todoID)
	if err != nil || len(list) == 0 {
		return nil
	}
	return &list[0]
}

func todoContextHandoffToRow(h assistantwire.TodoContextHandoff) db.TodoContextHandoffRow {
	sr, _ := json.Marshal(nonNilSlice(h.SourceRanges))
	ms, _ := json.Marshal(nonNilSlice(h.MissingSources))
	meta, _ := json.Marshal(h.TodoHandoffMetadata)
	var dr json.RawMessage
	if h.DiffRef != nil {
		dr, _ = json.Marshal(h.DiffRef)
	}
	return db.TodoContextHandoffRow{
		ID:             string(h.ID),
		OperationID:    string(h.OperationID),
		TodoID:         string(h.TodoID),
		SourceMachine:  h.SourceMachine.String(),
		SourceSession:  h.SourceSession.String(),
		SourceLauncher: h.SourceLauncher,
		SourceAgent:    h.SourceAgent,
		TargetMachine:  h.TargetMachine.String(),
		TargetSession:  h.TargetSession.String(),
		TargetLauncher: h.TargetLauncher,
		TargetAgent:    h.TargetAgent,
		SourceRanges:   sr,
		BriefRevision:  h.BriefRevision,
		DiffRef:        dr,
		Strategy:       h.Strategy,
		Generator:      h.Generator,
		Summary:        h.Summary,
		MissingSources: ms,
		Metadata:       meta,
		SupersedesID:   string(h.SupersedesID),
		DeliveryStatus: string(h.DeliveryStatus),
		DeliveryError:  string(h.DeliveryError),
		CreatedAt:      h.CreatedAt,
		UpdatedAt:      h.UpdatedAt,
		DeliveredAt:    deliveredAt(h.DeliveredAt),
	}
}

// deliveredAt is the row's delivered_at: NULL for a delivery never accepted (the wire's zero time).
func deliveredAt(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

func todoContextHandoffFromRow(r db.TodoContextHandoffRow) assistantwire.TodoContextHandoff {
	h := assistantwire.TodoContextHandoff{
		ID:             assistantwire.TodoHandoffID(r.ID),
		OperationID:    assistantwire.TodoHandoffOperationID(r.OperationID),
		TodoID:         wireids.TodoID(r.TodoID),
		SourceMachine:  wireids.MachineID(r.SourceMachine),
		SourceSession:  wireids.SessionID(r.SourceSession),
		SourceLauncher: r.SourceLauncher,
		SourceAgent:    r.SourceAgent,
		TargetMachine:  wireids.MachineID(r.TargetMachine),
		TargetSession:  wireids.SessionID(r.TargetSession),
		TargetLauncher: r.TargetLauncher,
		TargetAgent:    r.TargetAgent,
		SourceRanges:   []assistantwire.HandoffSourceRange{},
		BriefRevision:  r.BriefRevision,
		Strategy:       r.Strategy,
		Generator:      r.Generator,
		Summary:        r.Summary,
		MissingSources: []assistantwire.HandoffGap{},
		SupersedesID:   assistantwire.TodoHandoffID(r.SupersedesID),
		DeliveryStatus: assistantwire.TodoHandoffDeliveryStatus(r.DeliveryStatus),
		DeliveryError:  assistantwire.TodoHandoffDeliveryError(r.DeliveryError),
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
	if r.DeliveredAt != nil {
		h.DeliveredAt = *r.DeliveredAt
	}
	if len(r.SourceRanges) > 0 {
		_ = json.Unmarshal(r.SourceRanges, &h.SourceRanges)
		if h.SourceRanges == nil {
			h.SourceRanges = []assistantwire.HandoffSourceRange{}
		}
	}
	if len(r.DiffRef) > 0 && string(r.DiffRef) != "null" {
		var dr assistantwire.HandoffDiffRef
		if json.Unmarshal(r.DiffRef, &dr) == nil {
			h.DiffRef = &dr
		}
	}
	if len(r.MissingSources) > 0 {
		_ = json.Unmarshal(r.MissingSources, &h.MissingSources)
		if h.MissingSources == nil {
			h.MissingSources = []assistantwire.HandoffGap{}
		}
	}
	if len(r.Metadata) > 0 {
		_ = json.Unmarshal(r.Metadata, &h.TodoHandoffMetadata)
	}
	return h
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
