package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/todo/topology"
	"github.com/nwverse/persona/server/internal/db"
)

const maxReorganizeIDs = 100

// todoReorganizeRequest is the body of POST /api/v1/todos/reorganize (#14704).
// It allows reorganizing any to-do (or parent/child subtree) in any state without interrupting running Agents
// or mutating origin / todo_agents.
type todoReorganizeRequest struct {
	IDs                 []string `json:"ids"`
	PartOf              *string  `json:"part_of"`
	DirectionID         *string  `json:"direction_id"`
	IncludeChildren     bool     `json:"include_children"`
	TransferSupervision bool     `json:"transfer_supervision"`
}

// todoReorganizeResponse is the answer of POST /api/v1/todos/reorganize (#14704).
type todoReorganizeResponse struct {
	Updated        []Todo   `json:"updated"`
	TransferredIDs []string `json:"transferred_ids,omitempty"`
}

type reorganizeBadRequestError struct{ err error }

func (e reorganizeBadRequestError) Error() string { return e.err.Error() }
func (e reorganizeBadRequestError) Unwrap() error { return e.err }

// todoReorganizeRoute registers POST /api/v1/todos/reorganize (#14704).
func (s *Service) todoReorganizeRoute() {
	s.handle("POST /api/v1/todos/reorganize", func(w http.ResponseWriter, r *http.Request) {
		if !fullRole(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot modify todos"))
			return
		}
		if !s.todosReadable(r.Context(), w) {
			return
		}
		var in todoReorganizeRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		res, err := s.reorganizeTodos(r.Context(), in)
		if err != nil {
			var badReq reorganizeBadRequestError
			var conflict topologyConflictError
			switch {
			case errors.As(err, &badReq):
				apierr.Write(w, http.StatusBadRequest, err)
			case errors.As(err, &conflict):
				apierr.Write(w, http.StatusConflict, err)
			case errors.Is(err, db.ErrTodoNotFound):
				apierr.Write(w, http.StatusNotFound, err)
			default:
				apierr.Write(w, http.StatusInternalServerError, err)
			}
			return
		}
		apierr.WriteJSON(w, res)
	})
}

// reorganizeTodos validates and applies a batch part_of / direction_id reorganization, then optionally hands over
// runtime supervision for open supervised tasks when explicitly requested and targeting an active direction leader.
func (s *Service) reorganizeTodos(ctx context.Context, in todoReorganizeRequest) (todoReorganizeResponse, error) {
	ids := cleanIDs(in.IDs)
	if len(ids) == 0 || len(ids) > maxReorganizeIDs {
		return todoReorganizeResponse{}, reorganizeBadRequestError{
			err: fmt.Errorf("ids must contain between 1 and %d todo ids", maxReorganizeIDs),
		}
	}
	if in.PartOf == nil && in.DirectionID == nil {
		return todoReorganizeResponse{}, reorganizeBadRequestError{
			err: errors.New("at least one of part_of or direction_id must be specified"),
		}
	}

	var targetPartOf *string
	if in.PartOf != nil {
		p := strings.TrimSpace(*in.PartOf)
		targetPartOf = &p
	}
	var targetDirection *string
	lead := ""
	if in.DirectionID != nil {
		d := strings.TrimSpace(*in.DirectionID)
		if in.TransferSupervision && d != "" {
			cfg := s.settings(ctx)
			if !s.supervises(ctx, d) {
				return todoReorganizeResponse{}, reorganizeBadRequestError{s.checkTodoDirectionLabel(ctx, d)}
			}
			if err := s.transferTarget(ctx, cfg, d); err != nil {
				return todoReorganizeResponse{}, reorganizeBadRequestError{err}
			}
			lead = d
			if seat, _ := s.activeSupervisor(ctx, d); !seat.IsDirection() {
				d = ""
			}
			s.supervise.routingMu.Lock()
			defer s.supervise.routingMu.Unlock()
		} else if err := s.checkTodoDirectionLabel(ctx, d); err != nil {
			return todoReorganizeResponse{}, reorganizeBadRequestError{err}
		}
		targetDirection = &d
	}

	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}

	var transferred []string
	updated, err := s.writeTodoTopology(ctx, nil, func(w *todoTopologyWrite) error {
		hierarchy := s.todoHierarchy()
		affected, err := hierarchy.Reorganize(ids, targetPartOf, targetDirection != nil && in.IncludeChildren)
		if err != nil {
			if errors.Is(err, db.ErrTodoNotFound) {
				return err
			}
			return reorganizeBadRequestError{err}
		}
		checkIDs := slices.Clone(affected)
		if targetPartOf != nil {
			checkIDs = append(checkIDs, hierarchy.Ancestors(*targetPartOf)...)
		}
		if err := w.lockTodos(ctx, checkIDs); err != nil {
			return err
		}
		w.ledgers = make(map[string]*Supervision)
		var command topology.RelationCommand
		for _, tid := range affected {
			cur, _ := s.todoNow(tid)
			edit := db.TodoEdit{DirectionID: targetDirection}
			if targetPartOf != nil && idSet[tid] {
				edit.PartOf = targetPartOf
			}
			command.Edit(todoRowOf(cur), edit)
			if lead == "" || cur.closedForGood() || cur.Origin == "" || cur.Supervision == nil || cur.Supervision.Supervisor == lead {
				continue
			}
			if w.pg != nil {
				if err := w.pg.Transfer(ctx, cur.Supervision.row(tid), lead); err != nil {
					return err
				}
			}
			v := cur.Supervision.clone()
			v.Supervisor, v.SupervisorSource, v.UpdatedAt = lead, "explicit", w.at
			w.ledgers[tid] = v
			transferred = append(transferred, tid)
		}
		return command.Apply(ctx, w, w.at, newTodoBlockerID)
	})
	if err != nil {
		return todoReorganizeResponse{}, err
	}

	// The ledger is durable. These effects retarget work already in the supervision queues.
	for _, tid := range transferred {
		if cur, ok := s.todoNow(tid); ok && !cur.closedForGood() && cur.Supervision != nil && cur.Supervision.Supervisor == lead {
			s.taskCard(ctx, lead, tid, wakeActive)
			if err := s.transferPendingAsks(ctx, cur); err != nil {
				s.logf("todo %s: reorganize supervision routing: %v", tid, err)
			}
		}
	}
	return todoReorganizeResponse{Updated: updated, TransferredIDs: transferred}, nil
}
