package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/feedwindow"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
)

const (
	chat     = "tail-chat"
	machine  = "tail-machine"
	feedPath = "/api/v1/assistant/conversations/" + chat + "/feed"
)

type tailHub struct{ assistant.Hub }

func (tailHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Assistant: assistant.Placement{MachineID: machine, Machines: []string{machine}}}, nil
}

func (tailHub) DeviceCall(context.Context, assistant.DeviceCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tailHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tailHub) Broadcast(context.Context, assistant.Broadcast) {}
func (tailHub) Tell(string, any) error                         { return nil }

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func openTailService(t *testing.T, main string) (*assistant.Service, *db.DB) {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	database, err := db.Open(t.Context(), dsn, db.ManagerSet)
	must(t, err)
	t.Cleanup(database.Close)
	must(t, database.TruncateForTest(t.Context()))
	must(t, database.PutSetting(t.Context(), "assistant", assistant.Settings{Main: main, MachineID: machine}))
	store := repositorystore.New(database)
	service := assistant.New(assistant.Options{Hub: tailHub{}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	return service, database
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func seedItem(t *testing.T, database *db.DB, id, kind, ref string, at time.Time) {
	t.Helper()
	must(t, database.AppendFeed(t.Context(), db.FeedRow{ID: id, Conversation: chat, Kind: kind, Ref: ref, At: at}))
}

func seedPlan(t *testing.T, database *db.DB, id, conversation, state string, at time.Time, tasks json.RawMessage) {
	t.Helper()
	must(t, database.CreateTaskPlan(t.Context(), db.TaskPlanRow{ID: id, Conversation: conversation, State: state,
		CreatedAt: at, UpdatedAt: at, Tasks: tasks}))
}

type tailResponse struct {
	Items          []assistantwire.FeedItem      `json:"items"`
	PendingItems   []assistantwire.FeedItem      `json:"pending_items"`
	Plans          map[string]assistant.TaskPlan `json:"plans"`
	TaskCards      []assistantwire.TaskCard      `json:"task_cards"`
	PendingPlanIDs []string                      `json:"pending_plan_ids"`
	Watermark      time.Time                     `json:"watermark"`
	ClearFloor     time.Time                     `json:"clear_floor_at"`
	OlderCursor    string                        `json:"older_cursor"`
	PendingCursor  string                        `json:"pending_cursor"`
	NextCursor     string                        `json:"next_cursor"`
	Views          json.RawMessage               `json:"views"`
	ViewActions    json.RawMessage               `json:"view_actions"`
	ViewBlocks     json.RawMessage               `json:"view_blocks"`
}

func getFeed(t *testing.T, service *assistant.Service, query string, status int) []byte {
	t.Helper()
	r := httptest.NewRequest("GET", feedPath+"?"+query, nil)
	r.Header.Set("Accept-Language", "en")
	r.Header.Set(feedwindow.Header, feedwindow.Feature)
	w := httptest.NewRecorder()
	service.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("feed?%s returned %d, want %d: %s", query, w.Code, status, w.Body)
	}
	return w.Body.Bytes()
}

func tailFeed(t *testing.T, service *assistant.Service, query string) tailResponse {
	t.Helper()
	var out tailResponse
	must(t, json.Unmarshal(getFeed(t, service, query, 200), &out))
	return out
}

func checkIDs(t *testing.T, items []assistantwire.FeedItem, want ...string) {
	t.Helper()
	var got []string
	for _, item := range items {
		got = append(got, item.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
}

func TestFeedTailTimelineAndWatermark(t *testing.T) {
	service, database := openTailService(t, chat)
	now := time.Now().UTC().Truncate(time.Microsecond)
	old, recent := now.Add(-72*time.Hour), now.Add(-time.Hour)
	seedPlan(t, database, "open-plan", chat, "open", old, json.RawMessage(`[]`))
	seedPlan(t, database, "other-plan", "other-chat", "open", old, json.RawMessage(`[]`))
	seedPlan(t, database, "health-plan", "health-chat", "open", old, json.RawMessage(`[]`))
	must(t, database.NoteConversationSpaces(t.Context(), []db.ConversationSpace{{MachineID: machine, SessionID: "health-chat", Space: "health"}}))
	seedPlan(t, database, "started-plan", chat, "started", old, json.RawMessage(`[{"title":"Active","todo_id":"todo-active"}]`))
	must(t, database.CreateTodo(t.Context(), db.TodoRow{ID: "todo-active", Title: "Active", Origin: chat,
		PlanID: "started-plan", ItemType: db.ItemTypeTask, CreatedAt: old, UpdatedAt: old}))
	seedItem(t, database, "open-card", "plan", "open-plan", old)
	seedItem(t, database, "start-card", "plan", "started-plan", old)
	seedItem(t, database, "task", "task", "todo-active", old)
	seedItem(t, database, "draft", "message", "draft-ref", old)
	seedItem(t, database, "receipt-1", "receipt", "todo-active", old)
	seedItem(t, database, "receipt-2", "receipt", "todo-active", old)
	seedItem(t, database, "report", "report", "todo-active", recent.Add(time.Minute))
	for _, id := range []string{"d", "b", "a", "c"} {
		seedItem(t, database, id, "answered", "", recent)
	}

	tail := tailFeed(t, service, "tail=2&snapshot=0")
	checkIDs(t, tail.Items, "c", "d")
	checkIDs(t, tail.PendingItems, "draft", "open-card", "receipt-2", "task", "report")
	if tail.OlderCursor == "" || tail.PendingCursor != "" || !tail.Watermark.After(tail.Items[1].At) ||
		len(tail.Views) == 0 || len(tail.ViewActions) == 0 || len(tail.ViewBlocks) == 0 {
		t.Fatalf("missing first page data: %+v", tail)
	}
	slices.Sort(tail.PendingPlanIDs)
	if !slices.Equal(tail.PendingPlanIDs, []string{"open-plan", "other-plan"}) || tail.Plans["started-plan"].ID != "started-plan" ||
		tail.Plans["health-plan"].ID != "" {
		t.Fatalf("pending plans %v, hydrated plans %v", tail.PendingPlanIDs, tail.Plans)
	}
	if !slices.ContainsFunc(tail.TaskCards, func(c assistantwire.TaskCard) bool {
		return c.TodoID == "todo-active" && c.PlanID == "started-plan" && c.ReceiptID == "receipt-2" && c.ReportID == "report"
	}) {
		t.Fatalf("missing active task card: %+v", tail.TaskCards)
	}

	change := tail.Watermark.Add(time.Microsecond)
	changed, err := database.UpdateTaskPlan(t.Context(), "open-plan", "open", "dismissed", json.RawMessage(`[]`), change)
	if err != nil || !changed {
		t.Fatalf("edit old plan: %v %v", changed, err)
	}
	seedItem(t, database, "later", "answered", "", change)
	older := tailFeed(t, service, "older_cursor="+url.QueryEscape(tail.OlderCursor))
	checkIDs(t, older.Items, "a", "b")
	if len(older.Views) != 0 || older.PendingItems != nil || older.PendingPlanIDs != nil || !older.Watermark.IsZero() {
		t.Fatalf("older page carried a fresh snapshot: %+v", older)
	}
	for _, prefix := range []string{"since=", "paginate=1&since="} {
		delta := tailFeed(t, service, prefix+url.QueryEscape(tail.Watermark.Format(time.RFC3339Nano)))
		checkIDs(t, delta.Items, "open-card", "later")
		if delta.Plans["open-plan"].State != "dismissed" || delta.Watermark.Before(change) {
			t.Fatalf("delta missing the edited old plan or its change boundary: %+v", delta)
		}
	}
}

func TestFeedSinceWatermark(t *testing.T) {
	for _, mode := range []string{"unpaged", "paginated"} {
		t.Run(mode, func(t *testing.T) {
			service, database := openTailService(t, "")
			start := time.Now().UTC().Truncate(time.Microsecond).Add(-2 * time.Hour)
			old := start.Add(-time.Hour)
			seedPlan(t, database, "old-plan", chat, "open", old, json.RawMessage(`[]`))
			seedItem(t, database, "old-plan-card", "plan", "old-plan", old)
			seedItem(t, database, "old-draft", "message", "draft-ref", old)
			seedItem(t, database, "first", "answered", "", start.Add(time.Hour))
			seedItem(t, database, "future", "answered", "", start.Add(24*time.Hour))
			read := func(since time.Time) tailResponse {
				query := "since=" + url.QueryEscape(since.Format(time.RFC3339Nano))
				if mode == "paginated" {
					query += "&paginate=1"
				}
				return tailFeed(t, service, query)
			}
			first := read(start)
			checkIDs(t, first.Items, "first")
			if !first.Watermark.After(first.Items[0].At) {
				t.Fatalf("first watermark %v did not cover the change window", first.Watermark)
			}

			change := first.Watermark.Add(time.Microsecond)
			updated, err := database.UpdateTaskPlan(t.Context(), "old-plan", "open", "dismissed", json.RawMessage(`[]`), change)
			must(t, err)
			if !updated {
				t.Fatal("old plan was not updated")
			}
			patch := json.RawMessage(fmt.Sprintf(`{"sent_at":%q}`, change.Format(time.RFC3339Nano)))
			sent, err := database.MarkFeedSent(t.Context(), "message", "draft-ref", change, patch)
			must(t, err)
			if len(sent) != 1 {
				t.Fatalf("marked %d drafts sent, want 1", len(sent))
			}
			seedItem(t, database, "second", "answered", "", change)

			second := read(first.Watermark)
			checkIDs(t, second.Items, "old-draft", "old-plan-card", "second")
			if !second.Items[0].At.Equal(old) || !second.Items[1].At.Equal(old) ||
				second.Plans["old-plan"].State != "dismissed" || second.Watermark.Before(change) {
				t.Fatalf("second read did not cover the updated cards at their original positions: %+v", second)
			}
			watermark := second.Watermark
			for range 2 {
				empty := read(watermark)
				if empty.Items == nil || len(empty.Items) != 0 || empty.Watermark.Before(watermark) {
					t.Fatalf("read since %v without changes: %+v", watermark, empty)
				}
				watermark = empty.Watermark
			}
		})
	}
}

func TestFeedSinceWatermarkAcrossPages(t *testing.T) {
	service, database := openTailService(t, "")
	start := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Hour)
	for i := range 501 {
		seedItem(t, database, fmt.Sprintf("page-%03d", i), "answered", "", start.Add(time.Minute))
	}
	query := "since=" + url.QueryEscape(start.Format(time.RFC3339Nano))
	legacy := tailFeed(t, service, query)
	if len(legacy.Items) != 500 || legacy.NextCursor != "" || !legacy.Watermark.Equal(start) {
		t.Fatalf("truncated unpaged read returned %d items, cursor %q, watermark %v", len(legacy.Items), legacy.NextCursor, legacy.Watermark)
	}
	first := tailFeed(t, service, query+"&paginate=1")
	cursor, err := feedwindow.Resume(first.NextCursor, chat, nil, false)
	must(t, err)
	if len(first.Items) != 500 || !first.Watermark.After(start) || !first.Watermark.Equal(cursor.Until()) {
		t.Fatalf("first page returned %d items, watermark %v, cursor bound %v", len(first.Items), first.Watermark, cursor.Until())
	}
	seedItem(t, database, "later", "answered", "", first.Watermark.Add(time.Microsecond))
	last := tailFeed(t, service, "cursor="+url.QueryEscape(first.NextCursor))
	checkIDs(t, last.Items, "page-500")
	if last.NextCursor != "" || !last.Watermark.IsZero() {
		t.Fatalf("unexpected continuation fields: %+v", last)
	}
	next := tailFeed(t, service, "since="+url.QueryEscape(first.Watermark.Format(time.RFC3339Nano))+"&paginate=1")
	checkIDs(t, next.Items, "later")
}

func TestFeedTailPendingContinuationAndClear(t *testing.T) {
	service, database := openTailService(t, chat)
	old := time.Now().UTC().Add(-48 * time.Hour)
	for i := range feedwindow.PendingLimit {
		seedPlan(t, database, fmt.Sprintf("p-%03d", i), chat, "open", old, json.RawMessage(`[]`))
	}
	seedPlan(t, database, "z-cross-plan", "other-chat", "open", old, json.RawMessage(`[]`))
	seedItem(t, database, "old-draft", "message", "old-ref", old)
	seedItem(t, database, "old-answer", "answered", "", old.Add(time.Hour))
	seedItem(t, database, "newer-answer", "answered", "", old.Add(2*time.Hour))
	must(t, database.AdoptConversation(t.Context(), machine, chat, "tail-source", "claude", "tail-source-history"))

	tail := tailFeed(t, service, "tail=1")
	checkIDs(t, tail.Items, "newer-answer")
	checkIDs(t, tail.PendingItems)
	if len(tail.PendingPlanIDs) != feedwindow.PendingLimit || tail.PendingCursor == "" || tail.OlderCursor == "" {
		t.Fatalf("expected capped pending set and both continuations: %+v", tail)
	}
	pendingQuery := "pending_cursor=" + url.QueryEscape(tail.PendingCursor)
	pending := tailFeed(t, service, pendingQuery)
	checkIDs(t, pending.Items)
	checkIDs(t, pending.PendingItems, "old-draft")
	if pending.PendingCursor != "" || !slices.Equal(pending.PendingPlanIDs, []string{"z-cross-plan"}) || len(pending.Views) != 0 {
		t.Fatalf("pending continuation should finish the open set: %+v", pending)
	}

	ctx := t.Context()
	op := db.ConversationSwitch{OperationID: "clear-tail-op", ExpectedEpoch: 1, SourceSegment: "tail-source",
		Request: json.RawMessage(`{"direction_clear":{}}`)}
	must(t, database.BeginConversationSwitch(ctx, machine, chat, op))
	var target logwire.Segment
	target.ID = "tail-target"
	target.MachineID = machine
	target.SessionID = "tail-target-session"
	target.Engine = "claude"
	target.SourceHistory = "tail-target-history"
	must(t, database.PrepareConversationSegment(ctx, machine, chat, op.OperationID, target, db.SegmentRoute{}, 0))
	must(t, database.ActivateClearedConversationSegment(ctx, machine, chat, op.OperationID, 1, 0))
	logical, err := database.LogicalConversation(ctx, machine, chat)
	if err != nil || logical == nil || logical.ClearFloorAt == nil {
		t.Fatalf("clear floor: %+v %v", logical, err)
	}
	seedItem(t, database, "on-floor", "answered", "", *logical.ClearFloorAt)
	seedItem(t, database, "after-clear", "answered", "", logical.ClearFloorAt.Add(time.Microsecond))
	getFeed(t, service, "older_cursor="+url.QueryEscape(tail.OlderCursor), 400)
	getFeed(t, service, pendingQuery, 400)
	cleared := tailFeed(t, service, "tail=2")
	checkIDs(t, cleared.Items, "after-clear")
	checkIDs(t, cleared.PendingItems)
	if cleared.ClearFloor.IsZero() || cleared.OlderCursor != "" || cleared.PendingCursor != "" ||
		!slices.Equal(cleared.PendingPlanIDs, []string{"z-cross-plan"}) {
		t.Fatalf("cleared tail: %+v", cleared)
	}
}

func TestFeedTailPlanReferences(t *testing.T) {
	service, database := openTailService(t, chat)
	at := time.Now().UTC().Add(-time.Hour)
	for i := range feedwindow.PendingLimit {
		seedPlan(t, database, fmt.Sprintf("p-%03d", i), chat, "open", at, json.RawMessage(`[]`))
	}
	seedPlan(t, database, "zz-cross", "other-chat", "open", at, json.RawMessage(`[]`))
	for i, plan := range []struct {
		id    string
		state string
	}{
		{"z-pending", "open"},
		{"older", "dismissed"},
		{"latest", "dismissed"},
	} {
		cardAt := at.Add(time.Duration(i) * time.Minute)
		seedPlan(t, database, plan.id, chat, plan.state, cardAt, json.RawMessage(`[{"title":"Check the build"}]`))
		body := json.RawMessage(fmt.Sprintf(`{"plan":{"id":%q,"conversation":%q,"state":"open","tasks":[]}}`, plan.id, chat))
		must(t, database.AppendFeed(t.Context(), db.FeedRow{ID: plan.id + "-card", Conversation: chat, Kind: "plan", Ref: plan.id, Body: body, At: cardAt}))
	}

	checkPlanRef := func(t *testing.T, items []assistantwire.FeedItem, page tailResponse, ref, state string) {
		t.Helper()
		checkIDs(t, items, ref+"-card")
		if items[0].Ref != ref || len(items[0].Body) != 0 {
			t.Fatalf("want a plan reference without a body, got %+v", items[0])
		}
		if plan := page.Plans[ref]; plan.ID != ref || plan.Conversation != chat || plan.State != state || len(plan.Tasks) != 1 {
			t.Fatalf("missing projected plan %s: %+v", ref, plan)
		}
	}
	tail := tailFeed(t, service, "tail=1&plans=ref")
	t.Run("tail", func(t *testing.T) {
		checkPlanRef(t, tail.Items, tail, "latest", "dismissed")
		if !slices.ContainsFunc(tail.TaskCards, func(card assistantwire.TaskCard) bool {
			return card.PlanID == "latest" && card.State == "cancelled"
		}) {
			t.Fatalf("missing projected task card: %+v", tail.TaskCards)
		}
	})
	if tail.PendingCursor == "" || tail.OlderCursor == "" {
		t.Fatal("expected both tail continuations")
	}
	t.Run("pending_cursor", func(t *testing.T) {
		pending := tailFeed(t, service, "pending_cursor="+url.QueryEscape(tail.PendingCursor)+"&plans=ref")
		checkIDs(t, pending.Items)
		checkPlanRef(t, pending.PendingItems, pending, "z-pending", "open")
		slices.Sort(pending.PendingPlanIDs)
		if !slices.Equal(pending.PendingPlanIDs, []string{"z-pending", "zz-cross"}) ||
			pending.Plans["zz-cross"].Conversation != "other-chat" || pending.Plans["zz-cross"].State != "open" {
			t.Fatalf("pending page lost a cross-conversation plan: ids %v, plans %v", pending.PendingPlanIDs, pending.Plans)
		}
	})
	t.Run("older_cursor", func(t *testing.T) {
		older := tailFeed(t, service, "older_cursor="+url.QueryEscape(tail.OlderCursor)+"&plans=ref")
		checkPlanRef(t, older.Items, older, "older", "dismissed")
	})
}

func TestFeedTailLegacyResponseBytes(t *testing.T) {
	service, database := openTailService(t, "")
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	seedItem(t, database, "answer", "answered", "", at)
	seedPlan(t, database, "plan", chat, "dismissed", at, json.RawMessage(`[]`))
	must(t, database.AppendFeed(t.Context(), db.FeedRow{ID: "plan-card", Conversation: chat, Kind: "plan", Ref: "plan", At: at,
		Body: json.RawMessage(`{"plan":{"state":"open"}}`)}))
	const plan = `{"id":"plan","conversation":"tail-chat","tasks":[],"state":"dismissed","created_at":"2026-01-02T12:00:00Z","updated_at":"2026-01-02T12:00:00Z"}`
	const items = `{"items":[{"id":"answer","conversation":"tail-chat","at":"2026-01-02T12:00:00Z","kind":"answered","body":{}},` +
		`{"id":"plan-card","conversation":"tail-chat","at":"2026-01-02T12:00:00Z","kind":"plan","ref":"plan","body":{"plan":` + plan + `}}]`
	const rest = `,"plans":{"plan":` + plan + `},"task_cards":[],"view_actions":{},"view_blocks":[],"views":{}}` + "\n"
	for query, want := range map[string]string{
		"": items + rest, "since=": items + rest, "plans=unknown": items + rest, "paginate=1": items + `,"next_cursor":""` + rest,
	} {
		if got := string(getFeed(t, service, query, 200)); got != want {
			t.Fatalf("feed?%s = %s, want %s", query, got, want)
		}
	}
}
