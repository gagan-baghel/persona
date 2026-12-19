package weeklyreview

import (
	"context"
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

func (svc *service) signal() {
	select {
	case svc.wake <- struct{}{}:
	default:
	}
}

func (svc *service) run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		current := svc.current(ctx)
		if err := current.schedule(ctx); err != nil {
			log.Printf("schedule: %v", err)
		}
		if err := current.prepareWaiting(ctx); err != nil {
			log.Printf("prepare: %v", err)
		}
		if err := current.announce(ctx); err != nil {
			log.Printf("announce: %v", err)
		}
		current.digestDaily(ctx)
		select {
		case <-ctx.Done():
			return
		case <-svc.wake:
		case <-tick.C:
		}
	}
}

func (svc *service) schedule(ctx context.Context) error {
	settings, _, err := svc.settings(ctx)
	if err != nil || !settings.Enabled {
		return err
	}
	minutes, _ := clockOf(settings.Time)
	now := svc.now().In(svc.loc)
	due := dueIn(now, svc.loc, settings.Weekday, minutes)
	if now.Before(due) {
		due = dueIn(now.AddDate(0, 0, -7), svc.loc, settings.Weekday, minutes)
	}
	if now.Before(due) || now.Sub(due) > scheduledLate {
		return nil
	}
	_, err = svc.begin(ctx, due, true)
	return err
}

func (svc *service) begin(ctx context.Context, end time.Time, scheduled bool) (reviewData, error) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	from, to, id, week := windowAt(end, svc.loc)
	for attempt := 0; ; attempt++ {
		var marker weekMarker
		rev, err := svc.read(ctx, scheduleKey, &marker)
		if err != nil || scheduled && marker.Week == id {
			return reviewData{}, err
		}
		old, err := svc.review(ctx, id)
		if err != nil {
			return reviewData{}, err
		}
		updated, _ := time.Parse(time.RFC3339, old.UpdatedAt)
		coalesce := old.State == reviewStatePreparing || scheduled && !updated.Before(end)
		if coalesce && !scheduled {
			return old.reviewData, nil
		}
		op := wire.StorageOperation{Kind: "check", Key: scheduleKey, Revision: &rev}
		if scheduled {
			op, err = put(scheduleKey, weekMarker{Week: id}, &rev)
			if err != nil {
				return reviewData{}, err
			}
		}
		if coalesce {
			err = svc.commit(ctx, op, wire.StorageOperation{Kind: "check", Key: reviewKey(id), Revision: &old.revision})
		} else {
			old.reviewData = reviewData{ID: id, State: reviewStatePreparing, From: stamp(from, svc.loc), To: stamp(to, svc.loc), Version: old.Version + 1,
				Title: textFor(svc.lang, "title", arguments{"week": strconv.Itoa(week)}), UpdatedAt: stamp(svc.now(), svc.loc), Meeting: old.Meeting}
			err = svc.saveReview(ctx, old, op)
		}
		if rpcCode(err) == "storage_conflict" && attempt < 2 {
			continue
		}
		if err == nil && !scheduled {
			svc.signal()
		}
		return old.reviewData, err
	}
}

func (svc *service) prepareWaiting(ctx context.Context) error {
	index, _, err := svc.list(ctx)
	if err != nil {
		return err
	}
	for _, line := range index.Reviews {
		if line.State == reviewStatePreparing {
			if err := svc.prepare(ctx, line.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (svc *service) prepare(ctx context.Context, id reviewID) error {
	record, err := svc.review(ctx, id)
	if err != nil || record.State != reviewStatePreparing {
		return err
	}
	result := record.reviewData
	from, fromErr := time.Parse(time.RFC3339, result.From)
	to, toErr := time.Parse(time.RFC3339, result.To)
	if fromErr != nil || toErr != nil {
		result.State, result.Problem = reviewStateFailed, textFor(svc.lang, "problem_window")
	} else {
		settings, _, err := svc.settings(ctx)
		if err != nil {
			return err
		}
		from, to = from.In(svc.loc), to.In(svc.loc)
		inputs := svc.gather(ctx, settings.Sources, from, to)
		result.Pages, result.Sources = pagesOf(svc.lang, svc.loc, from, to, inputs)
		result.State = reviewStateReady
		if inputs.narrate() {
			result.Pages = svc.narrate(ctx, svc.lang, result.Pages, inputs.digests)
		}
		if inputs.nothingRead() {
			result.State, result.Problem, result.Pages = reviewStateFailed, textFor(svc.lang, "problem_unreadable"), nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	current, err := svc.review(ctx, id)
	if err != nil || current.Version != result.Version || current.State != reviewStatePreparing {
		return err
	}
	result.UpdatedAt, result.Meeting = stamp(svc.now(), svc.loc), current.Meeting
	current.reviewData = result
	return svc.saveReview(ctx, current)
}

func (svc *service) announce(ctx context.Context) error {
	var scheduled, pushed weekMarker
	if _, err := svc.read(ctx, scheduleKey, &scheduled); err != nil || scheduled.Week == (reviewID{}) {
		return err
	}
	rev, err := svc.read(ctx, pushedKey, &pushed)
	if err != nil || pushed.Week == scheduled.Week {
		return err
	}
	record, err := svc.review(ctx, scheduled.Week)
	if err != nil || record.State != reviewStateReady {
		return err
	}
	if err = svc.push(ctx, record.reviewData, "ready", time.Time{}, "ready_push_title", "ready_push_body", false); err != nil {
		return err
	}
	return svc.save(ctx, pushedKey, scheduled, rev)
}

func (svc *service) gather(ctx context.Context, sources reviewSettingsSources, from, to time.Time) facts {
	inputs := facts{todosOn: sources.Todos, assistantOn: sources.Assistant, content: contentOf(sources)}
	if inputs.content.any() {
		until := to
		if now := svc.now(); now.Before(until) {
			until = now
		}
		inputs.digests, inputs.digestErr = svc.weekDigests(ctx, inputs.content, svc.lang, svc.loc, from, until)
	}
	if inputs.todosOn {
		inputs.todos, inputs.todosErr = svc.todos(ctx)
	}
	if inputs.assistantOn {
		result, err := svc.activity(ctx, wire.ActivityReadParamsOwnerActivity, from, to)
		if err == nil && result.Truncated {
			// Partial hour counts would understate the week's rhythm, so they count as unread.
			result, err = wire.ActivityReadResult{}, errIncompleteActivity
		}
		inputs.messages, inputs.messagesErr = result.Hours, err
	}
	return inputs
}

func messageCount(hours []wire.ActivityHour) int {
	total := 0
	for _, hour := range hours {
		total += hour.Count
	}
	return total
}

type todo struct {
	ID                       string
	Title, Project           string
	Created, Updated, Closed time.Time
	Cancelled                bool
}

var errHTTPUnavailable = errors.New("no scoped hub HTTP client")

// todos reads the owner's complete ledger through the two strict domains
// (#34745 W2-S4): Core Tasks with include=owner_rows (so standalone concerns
// and ask questions are included) plus the personal-todos checklist items,
// merged by ID. An N-1 hub or manager that does not honor the owner_rows marker
// is strictly below the contract and falls back to the legacy /todos ledger; a
// personal-todos module that is absent (pre-handler 404/405) degrades to tasks
// only. The legacy completeness guard is retained on the fallback path.
func (svc *service) todos(ctx context.Context) ([]todo, error) {
	if svc.client == nil {
		return nil, errHTTPUnavailable
	}
	ledger, err := svc.ownerLedger(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]todo, 0, len(ledger))
	for _, row := range ledger {
		item := todo{ID: row.ID, Title: row.Title, Project: row.Project, Created: row.CreatedAt, Updated: row.UpdatedAt}
		if row.DoneAt != nil {
			item.Closed = *row.DoneAt
		}
		if row.CancelledAt != nil {
			item.Cancelled, item.Closed = true, *row.CancelledAt
		}
		items = append(items, item)
	}
	return items, nil
}

func (svc *service) ownerLedger(ctx context.Context) ([]ext.OwnerLedgerRow, error) {
	read, err := ext.ReadOwnerLedger(ctx, ext.OwnerLedgerSource{
		Tasks: func(ctx context.Context, o ext.ListTasksOptions) (ext.TaskListResult, error) {
			return svc.client.ListTasks(ctx, o)
		},
		Personal: func(ctx context.Context) (ext.PersonalTodoListResult, error) {
			return svc.client.ListPersonalTodoItems(ctx)
		},
		Todos: func(ctx context.Context, o ext.ListTodosOptions) (ext.TodoListResult, error) {
			return svc.client.ListTodos(ctx, o)
		},
	}, ext.OwnerLedgerOptions{LegacyFallback: true})
	if err != nil {
		return nil, err
	}
	// The fallback must be the complete legacy ledger, as the weekly digest
	// summarises the whole week; a truncated page is an error, not a partial
	// report. The dual path pages Tasks to exhaustion itself.
	if !read.Dual && read.Legacy != nil {
		if read.Legacy.Partial || read.Legacy.HasMore || read.Legacy.ClosedHasMore || read.Legacy.Oversized {
			return nil, errors.New("incomplete to-do list")
		}
	}
	return read.Rows, nil
}
