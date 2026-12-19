package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/attentionmetrics"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The HTTP assembly remains useful on a storeless hub: it returns a typed, honest empty projection,
// not a 503, and both windows retain their requested bounds and source coverage.
func TestHandlerAssemblyStoreless(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	handler := attentionmetrics.Handler(func() any { return nil }, func() time.Time { return now })
	req := httptest.NewRequest(http.MethodGet, "/api/v1/overview/attention-metrics", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var got w.AttentionMetrics
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v body=%s", err, rec.Body.String())
	}
	if !got.GeneratedAt.Equal(now) || got.Window7.Days != 7 || got.Window30.Days != 30 {
		t.Fatalf("assembly answer = %+v", got)
	}
	if got.Window7.Sources.Interruptions != w.AttentionSourceUnavailable || got.Window30.Sources.Reconcile != w.AttentionSourceUnavailable {
		t.Fatalf("storeless sources = %+v/%+v", got.Window7.Sources, got.Window30.Sources)
	}
	if got.Window7.Guardrails.AutoClose.Available || got.Window7.Guardrails.Reconcile.Available {
		t.Fatalf("storeless guardrails cannot claim availability: %+v", got.Window7.Guardrails)
	}
}

func TestManagerRouteRealPostgresAssembly(t *testing.T) {
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, row := range []db.TodoRow{
		{ID: "todo_ask_open", Title: "private ask", CreatedAt: now.Add(-6 * time.Hour), UpdatedAt: now.Add(-6 * time.Hour)},
		{ID: "todo_decision", Title: "private decision", CreatedAt: now.Add(-8 * time.Hour), UpdatedAt: now.Add(-8 * time.Hour)},
		{ID: "todo_pending", Title: "private pending", CreatedAt: now.Add(-3 * time.Hour), UpdatedAt: now.Add(-3 * time.Hour)},
		{ID: "todo_auto", Title: "private auto", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-time.Hour), DoneAt: attentionAssemblyTime(now.Add(-time.Hour)), DoneBy: db.DoneByAuto},
	} {
		if err := database.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	askedAt := now.Add(-5 * time.Hour)
	ix := proto.Interaction{ID: "ix_attention", MachineID: "private-machine", SessionID: "private-session", Kind: proto.IxQuestion, CreatedAt: askedAt}
	if err := database.InsertInteraction(ctx, ix); err != nil {
		t.Fatal(err)
	}
	if err := database.MarkConfirmationNotified(ctx, ix.ID, askedAt, now.Add(-4*time.Hour), "todo_decision"); err != nil {
		t.Fatal(err)
	}
	answeredAt := now.Add(-3 * time.Hour)
	if inserted, err := database.InsertTodoDecision(ctx, db.TodoDecisionRow{ID: "dec_attention", TodoID: "todo_decision", Question: "private question", Choice: "private choice", Source: db.DecisionCard, SourceMessage: ix.ID, CreatedAt: answeredAt}); err != nil || !inserted {
		t.Fatalf("decision inserted=%v err=%v", inserted, err)
	}
	autoAt := now.Add(-6 * time.Hour)
	if err := database.InsertInteraction(ctx, proto.Interaction{ID: "ix_auto_authorization", MachineID: "private-machine", Kind: proto.IxPermission, CreatedAt: autoAt}); err != nil {
		t.Fatal(err)
	}
	if err := database.MarkConfirmationAutoAuthorized(ctx, "ix_auto_authorization", autoAt, now.Add(-2*time.Hour), "todo_decision", "grant_attention"); err != nil {
		t.Fatal(err)
	}
	if err := database.PutSetting(ctx, "assistant.acceptance", map[string]any{
		"todo_decision": map[string]any{"asked_at": askedAt, "accepted_at": answeredAt, "why_owner": "irreversible"},
		"todo_pending":  map[string]any{"asked_at": now.Add(-2 * time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.PutSetting(ctx, "assistant.ask_todos", []any{map[string]any{"todo_id": "todo_ask_open", "asked_at": now.Add(-6 * time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if err := database.AddWorkEvent(ctx, db.WorkEvent{At: now.Add(-30 * time.Minute), Kind: "todo_reopened", Detail: map[string]any{"todo": "todo_auto", "done_by": db.DoneByAuto}}); err != nil {
		t.Fatal(err)
	}
	decided := now
	for i, state := range []string{db.TodoReconcileProposalConfirmed, db.TodoReconcileProposalDismissed} {
		row := db.TodoReconcileProposal{ID: "rcp_attention_" + state, TodoID: "todo_decision", EvidenceFingerprint: strings.Repeat(string(rune('a'+i)), 64), Payload: json.RawMessage(`{"private":"evidence"}`), State: state, CreatedAt: now.Add(-time.Hour), DecidedAt: &decided}
		if created, err := database.CreateTodoReconcileProposal(ctx, row); err != nil || !created {
			t.Fatalf("reconcile created=%v err=%v", created, err)
		}
	}

	hub := assistant.NewBusHub(assistant.BusOptions{Hub: "http://127.0.0.1:1", Token: "jb_test", Logf: func(string, ...any) {}})
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return database }, Logf: func(string, ...any) {}})
	request := func(role string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/overview/attention-metrics", nil)
		if role != "" {
			req.Header.Set(w.RoleHeader, role)
		}
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		return rec
	}
	for _, role := range []string{"readonly", "extension", "answer"} {
		if rec := request(role); rec.Code != http.StatusForbidden {
			t.Fatalf("role %s = %d %s, want 403", role, rec.Code, rec.Body.String())
		}
	}
	rec := request("full")
	if rec.Code != http.StatusOK {
		t.Fatalf("full role = %d %s", rec.Code, rec.Body.String())
	}
	var got w.AttentionMetrics
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	window := got.Window7
	if window.Sources.Confirmations != w.AttentionSourceAvailable || window.Sources.Todos != w.AttentionSourceAvailable ||
		window.Sources.Decisions != w.AttentionSourceAvailable || window.Sources.Acceptance != w.AttentionSourceAvailable ||
		window.Sources.Reopens != w.AttentionSourceAvailable || window.Sources.Reconcile != w.AttentionSourceAvailable ||
		window.Sources.Interruptions != w.AttentionSourceUnavailable {
		t.Fatalf("manager sources = %+v", window.Sources)
	}
	if window.Confirmations.AutoAuthorized != 1 || window.Confirmations.UserNotified != 1 || window.Todos.AutoClosed != 1 ||
		window.Queue.DecisionPending != 1 || window.Queue.AcceptancePending != 1 || window.Queue.ResponseSamples != 1 ||
		!window.Guardrails.AutoClose.Available || window.Guardrails.AutoClose.Reopened != 1 ||
		!window.Guardrails.Reconcile.Available || window.Guardrails.Reconcile.Confirmed != 1 || window.Guardrails.Reconcile.Dismissed != 1 {
		t.Fatalf("assembled manager metrics = %+v", window)
	}
	body := rec.Body.String()
	for _, private := range []string{"private", "todo_decision", "ix_attention", "dec_attention", "rcp_attention", "grant_attention"} {
		if strings.Contains(body, private) {
			t.Fatalf("response leaked %q: %s", private, body)
		}
	}
}

func attentionAssemblyTime(at time.Time) *time.Time { return &at }
