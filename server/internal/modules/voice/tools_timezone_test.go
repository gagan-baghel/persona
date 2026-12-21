package voice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestReadToolsFormatTimesInOwnerTimezone(t *testing.T) {
	var mu sync.Mutex
	tz := "Asia/Shanghai"
	dueUTC := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	followupUTC := time.Date(2026, 12, 17, 16, 30, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/assistant":
			mu.Lock()
			zone := tz
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"machine_id": "m", "main": "s", "timezone": zone})
		case "/api/v1/todos":
			_ = json.NewEncoder(w).Encode(map[string]any{"todos": []map[string]any{
				{"id": "t1", "title": "Book flights", "due_at": dueUTC},
			}})
		case "/api/v1/assistant/followups":
			_ = json.NewEncoder(w).Encode(map[string]any{"followups": []map[string]any{
				{"title": "Check the deploy", "at": followupUTC},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	hub := newHubClient(srv.URL, "t")
	ctx := t.Context()

	// Asia/Shanghai (UTC+8): 01:00 UTC -> 09:00 same day; 16:30 UTC -> 00:30 next day.
	if out := runTool(ctx, hub, i18n.En, "todo_list", `{}`); !strings.Contains(out, "- Book flights · due Fri 2026-12-18 09:00") {
		t.Fatalf("todo_list in Asia/Shanghai = %s", out)
	}
	if out := runTool(ctx, hub, i18n.En, "schedule_list", ``); !strings.Contains(out, "- Check the deploy · Fri 2026-12-18 00:30") {
		t.Fatalf("schedule_list in Asia/Shanghai = %s", out)
	}

	// Switch owner zone to America/Los_Angeles (UTC-8): 01:00 UTC on Fri -> 17:00 Thu.
	mu.Lock()
	tz = "America/Los_Angeles"
	mu.Unlock()
	if out := runTool(ctx, hub, i18n.En, "todo_list", `{}`); !strings.Contains(out, "- Book flights · due Thu 2026-12-17 17:00") {
		t.Fatalf("todo_list in America/Los_Angeles = %s", out)
	}
	if out := runTool(ctx, hub, i18n.En, "schedule_list", ``); !strings.Contains(out, "- Check the deploy · Thu 2026-12-17 08:30") {
		t.Fatalf("schedule_list in America/Los_Angeles = %s", out)
	}
}

func TestReadToolsFallbackToExplicitUTCWhenTimezoneUnknown(t *testing.T) {
	dueUTC := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	followupUTC := time.Date(2026, 12, 17, 16, 30, 0, 0, time.UTC)

	cases := []struct {
		name     string
		status   int
		timezone string
		wantDue  string
		wantAt   string
	}{
		{name: "empty", status: http.StatusOK, timezone: "", wantDue: "Fri 2026-12-18 01:00 UTC", wantAt: "Thu 2026-12-17 16:30 UTC"},
		{name: "invalid", status: http.StatusOK, timezone: "Invalid/Zone", wantDue: "Fri 2026-12-18 01:00 UTC", wantAt: "Thu 2026-12-17 16:30 UTC"},
		{name: "local_placeholder", status: http.StatusOK, timezone: "Local", wantDue: "Fri 2026-12-18 01:00 UTC", wantAt: "Thu 2026-12-17 16:30 UTC"},
		{name: "assistant_error", status: http.StatusInternalServerError, wantDue: "Fri 2026-12-18 01:00 UTC", wantAt: "Thu 2026-12-17 16:30 UTC"},
		{name: "explicit_utc", status: http.StatusOK, timezone: "UTC", wantDue: "Fri 2026-12-18 01:00", wantAt: "Thu 2026-12-17 16:30"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/assistant":
					if tc.status != http.StatusOK {
						http.Error(w, `{"error":"unavailable"}`, tc.status)
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"timezone": tc.timezone})
				case "/api/v1/todos":
					_ = json.NewEncoder(w).Encode(map[string]any{"todos": []map[string]any{
						{"id": "t1", "title": "Book flights", "due_at": dueUTC},
					}})
				case "/api/v1/assistant/followups":
					_ = json.NewEncoder(w).Encode(map[string]any{"followups": []map[string]any{
						{"title": "Check the deploy", "at": followupUTC},
					}})
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			hub := newHubClient(srv.URL, "t")
			ctx := t.Context()

			todoOut := runTool(ctx, hub, i18n.En, "todo_list", `{}`)
			if !strings.Contains(todoOut, "- Book flights · due "+tc.wantDue+"\n") {
				t.Fatalf("todo_list = %s, want due %q", todoOut, tc.wantDue)
			}
			schedOut := runTool(ctx, hub, i18n.En, "schedule_list", ``)
			if !strings.Contains(schedOut, "- Check the deploy · "+tc.wantAt+"\n") {
				t.Fatalf("schedule_list = %s, want at %q", schedOut, tc.wantAt)
			}
		})
	}
}

func TestReadExtrasFormatsTodoDueInOwnerTimezone(t *testing.T) {
	var assistantCalls atomic.Int32
	dueUTC := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/assistant":
			assistantCalls.Add(1)
			// Even before a main conversation exists, the owner's timezone is used for snapshot todos.
			_ = json.NewEncoder(w).Encode(map[string]any{"timezone": "Asia/Shanghai"})
		case "/api/v1/todos":
			_ = json.NewEncoder(w).Encode(map[string]any{"todos": []map[string]any{
				{"id": "t1", "title": "Book flights", "due_at": dueUTC},
			}})
		case "/api/v1/kb/topics":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c := &conversation{pl: &Plugin{hub: newHubClient(srv.URL, "t")}, lang: i18n.En}
	x := c.readExtras(t.Context())()
	if len(x.todos) != 1 || x.todos[0].Due != "Fri 2026-12-18 09:00" {
		t.Fatalf("readExtras todos = %+v, want Due %q", x.todos, "Fri 2026-12-18 09:00")
	}
	if got := assistantCalls.Load(); got != 1 {
		t.Fatalf("GET /api/v1/assistant calls = %d, want 1", got)
	}
}
