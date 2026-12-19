//go:build persona_without_weekly_review || persona_core_only

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/appointments"
	"github.com/nwverse/persona/server/internal/assistant/reviews"
	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt/integration"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/db"
)

type reviewReminders struct {
	appointments.Host
	store *db.DB
}

func (h reviewReminders) Insert(ctx context.Context, row db.TodoRow) error {
	return h.store.CreateTodo(ctx, row)
}
func (h reviewReminders) Change(context.Context, db.TodoAppointment, *db.TodoEdit) error {
	return fmt.Errorf("unexpected edit")
}

func TestWeeklyPackageWithoutBuiltin(t *testing.T) {
	const id, list, settings = reviews.WeeklyID, "/api/v1/weekly-reviews", "/api/v1/weekly-review/settings"
	if _, ok := builtinext.LookupProgram(id); ok {
		t.Fatal("unexpected weekly program")
	}
	ctx := t.Context()
	store := moduleSettingsStore(t)
	put := func(key, raw string) { integration.Check(t, store.PutSetting(ctx, key, json.RawMessage(raw))) }
	put("extension_sandbox", `{"seeded":true,"on":{"weekly-review":false}}`)
	put("assistant", `{"weekly_review":{"time":"11:12","enabled":true}}`)
	put("weekly_review.index", `{"reviews":[{"id":"2025-W40"}]}`)
	put("weekly_review.review.2025-W40", `{"id":"2025-W40","state":"ready","title":"Previously saved","meeting":{"state":"offered"}}`)
	dir, err := os.MkdirTemp("", "wr-")
	integration.Check(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	ca := integration.SignedMarket(t, store, "../../../..", id)
	request := func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		if method == assistantwire.AssistantExtensionReadMethod.Name {
			return json.Marshal(wire.ActivityReadResult{Selector: wire.ActivityReadResultSelector(wire.ActivityReadParamsOwnerActivity), Hours: []wire.ActivityHour{{Date: time.Now().UTC().Format(time.DateOnly), Hour: 12, Count: 1}}})
		}
		value, err := appointments.Request(ctx, method, params, reviewReminders{store: store}, store, "", time.UTC, "en")
		if err != nil {
			return nil, err
		}
		return json.Marshal(value)
	}
	host, stop := integration.StartPackage(t, store, dir, ca, id, request)
	service := newBatchService(t, newBatchTestHub("en", false), store)
	service.SetExtensions(host)
	send := func(method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		req.Header.Set(assistantwire.RoleHeader, "full")
		req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
		resp := httptest.NewRecorder()
		service.ServeHTTP(resp, req)
		if resp.Code != status {
			t.Fatalf("%s %s: %d want %d: %.300s", method, path, resp.Code, status, resp.Body)
		}
		return resp.Body.String()
	}
	legacy := func() {
		t.Helper()
		if raw := send("GET", list+"/2025-W40", "", 200); !strings.Contains(raw, "Previously saved") || strings.Contains(raw, "meeting") {
			t.Fatalf("legacy archive: %s", raw)
		}
	}
	legacy()
	integration.Install(t, host, id, "community")
	legacy()
	send("POST", list, "", 405)
	if _, err := host.BuiltinInstallation(ctx, id); err == nil {
		t.Fatal("community package was accepted")
	}
	integration.Admin(t, host, "DELETE", "/api/v1/extensions/"+id+"/-/?keep_data=false", "", 200)
	integration.Install(t, host, id, "official")
	// Purging the first package also reset the sandbox choice for this test executable.
	integration.Admin(t, host, "PUT", "/api/v1/extensions/"+id+"/-/sandbox", `{"enabled":false}`, 200)
	slot, err := host.BuiltinInstallation(ctx, id)
	integration.Check(t, err)
	if !slot.FreshOfficial() || slot.AppointmentRevision().TrustedBuiltin {
		t.Fatal("fresh package inherited a predecessor")
	}
	integration.Check(t, slot.SetEnabled(ctx, true, "test"))
	slot, err = host.BuiltinInstallation(ctx, id)
	integration.Check(t, err)
	var index assistantwire.WeeklyReviewList
	_, err = slot.CallJSON(ctx, "GET", list, nil, "", &index)
	integration.Check(t, err)
	if len(index.Reviews) != 0 || strings.Contains(send("GET", settings, "", 200), "11:12") {
		t.Fatal("old settings or reviews reached the package")
	}
	legacy()
	send("PUT", settings, `{"enabled":false,"time":"14:30","weekday":2,"sources":{"knowledge":false},"call":"notify"}`, 200)
	var review assistantwire.WeeklyReview
	integration.Check(t, json.Unmarshal([]byte(send("POST", list, "", 202)), &review))
	detail := list + "/" + review.ID.String()
	deadline := time.After(30 * time.Second)
	for review.State == "preparing" {
		select {
		case <-deadline:
			t.Fatal("weekly review did not finish")
		case <-time.After(50 * time.Millisecond):
		}
		integration.Check(t, json.Unmarshal([]byte(send("GET", detail, "", 200)), &review))
	}
	if review.State != "ready" || review.Meeting == nil || len(review.Meeting.Slots) == 0 {
		t.Fatalf("missing review or meeting: %s %s", review.State, review.Problem)
	}
	booked := send("POST", detail+"/meeting", fmt.Sprintf(`{"choice":"slot","at":%q}`, review.Meeting.Slots[0]), 200)
	if !strings.Contains(booked, `"state":"booked"`) || !strings.Contains(booked, `"todo_id"`) {
		t.Fatalf("booking: %.500s", booked)
	}
	archive := func() {
		t.Helper()
		legacy()
		raw := send("GET", list, "", 200)
		if !strings.Contains(raw, review.ID.String()) || !strings.Contains(raw, "2025-W40") {
			t.Fatalf("archive: %s", raw)
		}
		if strings.Contains(send("GET", detail, "", 200), `"meeting"`) {
			t.Fatal("archive offered meeting actions")
		}
		send("POST", list, "", 405)
		send("GET", settings, "", 404)
		send("POST", detail+"/meeting", `{"choice":"skip"}`, 404)
	}
	integration.Check(t, slot.SetEnabled(ctx, false, "test"))
	archive()
	integration.Admin(t, host, "DELETE", "/api/v1/extensions/"+id+"/-/", "", 200)
	archive()
	stop()
	host, _ = integration.StartPackage(t, store, dir, ca, id, request)
	service = newBatchService(t, newBatchTestHub("en", false), store)
	service.SetExtensions(host)
	archive()
}
