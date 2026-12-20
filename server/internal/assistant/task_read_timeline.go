package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/task/events"
	"github.com/nwverse/persona/server/internal/assistant/task/events/eventsadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
)

func (s *Service) readTaskTimeline(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if !s.todosReadable(ctx, w) {
		return
	}
	t, found := s.todoNow(id)
	if !found {
		writeTaskNotFound(w)
		return
	}
	if !s.extensionTaskAllowed(w, r, t, nil) {
		return
	}
	result, err := s.taskTimeline(ctx, t, fullRole(r), r.Header.Get(RoleHeader) == roleExtension)
	if err != nil {
		s.logf("task %s: lifecycle feed: %v", id, err)
		apierr.Write(w, http.StatusServiceUnavailable, errTodosUnavailable)
		return
	}
	apierr.WriteJSON(w, result)
}

func (s *Service) taskTimeline(ctx context.Context, t Todo, includeLineage, forExtension bool) (assistantwire.TaskTimeline, error) {
	id := t.ID
	t = s.withBrief(t)
	feed, err := s.todoFeed(ctx, id, forExtension)
	if err != nil {
		return assistantwire.TaskTimeline{}, err
	}
	result := assistantwire.TaskTimeline{
		ID: assistantwire.TaskID(id), Manager: s.taskManagerID(), Events: []assistantwire.TaskLifecycleEvent{},
	}
	var predecessor string
	if includeLineage {
		for _, step := range t.Lineage {
			if step.Current {
				predecessor = step.Continues
				break
			}
		}
	}
	recordWithCause := func(kind events.Kind, at time.Time, causeKind events.CauseKind, causeID string) {
		// Legacy external runs can report times beyond the kernel's nanosecond range.
		if at.UnixNano() != 0 && time.Unix(0, at.UnixNano()).Equal(at) {
			result.Events = eventsadapt.Append(result.Events, kind, instant.At(at), causeKind, causeID)
		}
	}
	var noCause events.CauseKind
	record := func(kind events.Kind, at time.Time) { recordWithCause(kind, at, noCause, "") }
	recordWithCause(events.KindCreated(), t.CreatedAt, events.CauseKindTask(), predecessor)
	started, delivered := false, false
	if t.Brief != nil {
		for _, entry := range t.Brief.Log {
			if entry.Todo != id {
				continue
			}
			switch entry.Kind {
			case briefEventDispatch:
				record(events.KindStarted(), entry.At)
				started = true
			case briefEventCompletion:
				record(events.KindDelivered(), entry.At)
				delivered = true
			}
		}
	}
	if !started {
		for _, a := range t.Agents {
			if a.StartError == "" {
				record(events.KindStarted(), a.LinkedAt)
			}
		}
	}
	if !delivered {
		for _, item := range feed {
			if item.Kind == feedReceipt {
				var receipt receiptBody
				if json.Unmarshal(item.Body, &receipt) == nil && receipt.State == "done" {
					record(events.KindDelivered(), item.At)
				}
			}
		}
	}
	if run := t.ExternalRun; run != nil && run.Status == assistantwire.TodoExternalRunStatusDone {
		if runID := run.RunID.String(); strings.TrimSpace(run.Source) != "" && strings.TrimSpace(runID) != "" {
			recordWithCause(events.KindDelivered(), run.UpdatedAt, events.CauseKindExternalRun(), run.Source+"/"+runID)
		} else {
			record(events.KindDelivered(), run.UpdatedAt)
		}
	}
	if t.ReopenedAt != nil {
		record(events.KindReopened(), *t.ReopenedAt)
	}
	if t.Cancelled() {
		if at := cmp.Or(t.CancelledAt, t.DoneAt); at != nil {
			record(events.KindCancelled(), *at)
		}
	} else if t.closedForGood() {
		record(events.KindClosed(), *t.DoneAt)
	}
	slices.SortStableFunc(result.Events, func(a, b assistantwire.TaskLifecycleEvent) int { return a.At.Compare(b.At) })
	return result, nil
}
