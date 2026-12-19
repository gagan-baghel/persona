package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	taskDecisionLatersKey = "assistant.task_decision_laters"
	decisionLaterDuration = 2 * time.Hour
)

var errDecisionLaterStale = i18n.ErrEnglish("assistant-tasks.decision_review_changed")

func (row listedTodo) decisionHidden() bool {
	return row.DecisionLater != nil || (row.DecisionReview != nil && row.DecisionReview.DismissalID != "")
}

// decisionLaterRound names the open ask itself when there is one. Older reviews may only have a note.
func decisionLaterRound(row listedTodo) time.Time {
	if r := row.DecisionReview; r != nil && r.DismissalID != "" {
		return time.Time{}
	}
	if a := row.Ask; a != nil {
		return a.AskedAt
	}
	if r := row.DecisionReview; r != nil {
		return r.ReviewAt
	}
	return time.Time{}
}

// The review book's lock protects this manager's settings record. The store enforces its writer lease.
func (s *Service) loadDecisionLatersLocked(ctx context.Context) error {
	b := &s.reviewDismissals
	if b.laterLoaded {
		return nil
	}
	if st := s.store(); st != nil {
		var rows map[string]assistantwire.TodoDecisionLater
		if _, err := st.Setting(ctx, taskDecisionLatersKey, &rows); err != nil {
			return errAcceptStore
		}
		b.laterByTodo = rows
	}
	b.laterLoaded = true
	return nil
}

func (s *Service) changeDecisionLater(ctx context.Context, id string, in assistantwire.TodoDecisionLaterRequest, undo bool) (assistantwire.TodoDecisionLater, bool, error) {
	var zero assistantwire.TodoDecisionLater
	b := &s.reviewDismissals
	b.actions.acquire(id)
	defer b.actions.release(id)

	todo, found, err := s.todo(ctx, id)
	if err != nil {
		return zero, false, errAcceptStore
	}
	if !found {
		return zero, false, errDecisionLaterStale
	}
	if _, err := s.acceptAskLocked(id); err != nil {
		return zero, false, err
	}
	row := []listedTodo{{Todo: todo}}
	if a, exists := s.todoAsksInZone(ctx, s.location(ctx), map[string]bool{id: true})[id]; exists {
		row[0].Ask = &a
	}
	if err := s.listDecisionReviews(ctx, row); err != nil {
		return zero, false, err
	}
	round := decisionLaterRound(row[0])
	if round.IsZero() || !round.Equal(in.RoundAt) {
		return zero, false, errDecisionLaterStale
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	now := s.todoViewNow().UTC()
	old := b.laterByTodo[id]
	active := old.RoundAt.Equal(round) && old.LaterUntil.After(now)
	switch {
	case undo && !active:
		return zero, false, nil
	case undo && old.Receipt != in.Receipt:
		return zero, false, errDecisionLaterStale
	case !undo && active:
		return old, false, nil
	}
	st := s.store()
	if st == nil {
		return zero, false, errAcceptStore
	}
	// Prune expired rows on writes. Publish the new snapshot only once Postgres has accepted it.
	next := make(map[string]assistantwire.TodoDecisionLater, len(b.laterByTodo)+1)
	for key, value := range b.laterByTodo {
		if key != id && value.LaterUntil.After(now) {
			next[key] = value
		}
	}
	state := zero
	if !undo {
		state = assistantwire.TodoDecisionLater{
			RoundAt: round, LaterUntil: now.Add(decisionLaterDuration),
			Receipt: assistantwire.DecisionLaterReceipt("later_" + randomHex(16)),
		}
		next[id] = state
	}
	if err := st.PutSetting(ctx, taskDecisionLatersKey, next); err != nil {
		return zero, false, errAcceptStore
	}
	b.laterByTodo = next
	return state, true, nil
}

func (s *Service) taskDecisionLaterRoutes() {
	for _, path := range []string{assistantwire.RouteTodoDecisionLater, assistantwire.RouteTodoUndoDecisionLater,
		assistantwire.RouteTaskDecisionLater, assistantwire.RouteTaskUndoDecisionLater} {
		s.handle(path, func(w http.ResponseWriter, r *http.Request) {
			if !fullRole(r) {
				apierr.Write(w, http.StatusForbidden, i18n.ErrEnglish("http-status.forbidden"))
				return
			}
			undo := r.Method == http.MethodDelete
			var in assistantwire.TodoDecisionLaterRequest
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || in.RoundAt.IsZero() || undo != (in.Receipt != "") {
				apierr.WriteCode(w, http.StatusBadRequest, "decision_later_fields", i18n.ErrEnglish("assistant-tasks.decision_later_fields"))
				return
			}
			state, changed, err := s.changeDecisionLater(r.Context(), r.PathValue("id"), in, undo)
			if errors.Is(err, errAcceptStore) {
				apierr.Write(w, http.StatusServiceUnavailable, err)
				return
			}
			if err != nil {
				apierr.WriteCode(w, http.StatusConflict, "decision_later_stale", err)
				return
			}
			if changed {
				s.askChanged(r.Context())
			}
			if undo {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			apierr.WriteJSON(w, state)
		})
	}
}
