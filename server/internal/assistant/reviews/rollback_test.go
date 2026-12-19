package reviews

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/appointments"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/wireids"
)

func checkPreviousManager(test *testing.T, database *db.DB) {
	test.Helper()
	ctx := test.Context()
	checkWeekly(test, database.ReleaseManagerWriterLease(ctx, database.WriterLease()))
	previous, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
	checkWeekly(test, err)
	defer previous.Close()
	lease, err := previous.AcquireManagerWriterLease(ctx, "previous", time.Minute)
	checkWeekly(test, err)
	if lease == nil {
		test.Fatal("previous manager could not take over")
	}
	previous.SetWriterLease(lease)
	var switches db.ModuleSwitch
	_, err = previous.Setting(ctx, db.ModulesSettingKey, &switches)
	checkWeekly(test, err)
	if !slices.Contains(switches.Disabled, WeeklyID) || slices.Contains(switches.Enabled, WeeklyID) {
		test.Errorf("previous manager can start its own producer: %+v", switches)
	}
	var stale int
	checkWeekly(test, previous.QueryRow(ctx, `SELECT count(*) FROM settings WHERE starts_with(key,'weekly_review.') OR (key='assistant' AND value ? 'weekly_review')`).Scan(&stale))
	if stale != 0 {
		test.Errorf("previous manager can read %d stale records", stale)
	}
	checkWeekly(test, previous.ReleaseManagerWriterLease(ctx, lease))
	next, err := database.AcquireManagerWriterLease(ctx, "current", time.Minute)
	checkWeekly(test, err)
	if next == nil || next.Epoch <= lease.Epoch {
		test.Fatal("manager failed to reacquire the writer lease")
	}
	database.SetWriterLease(next)
}

func (client *weeklyClient) rejectForeignRead(test *testing.T) {
	test.Helper()
	for _, headers := range []http.Header{
		{},
		{assistantwire.RoleHeader: {"answer", "full"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.ExtensionHeader: {"other"}},
		{assistantwire.RoleHeader: {"answer"}, assistantwire.DeviceIDHeader: {"extension:other"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.DeviceIDHeader: {"phone", "other"}},
	} {
		request := httptest.NewRequest("GET", detail, nil)
		request.Header = headers
		reply := httptest.NewRecorder()
		client.mux.ServeHTTP(reply, request)
		if reply.Code != http.StatusForbidden {
			test.Errorf("review identity %v returned %d", headers, reply.Code)
		}
	}
}

type pausedReview struct {
	*httptest.ResponseRecorder
	entered, resume chan struct{}
}

func (reply *pausedReview) WriteHeader(code int) {
	close(reply.entered)
	<-reply.resume
	reply.ResponseRecorder.WriteHeader(code)
}

func TestWeeklyManagerRollbackAndCleanReinstall(test *testing.T) {
	database := reviewDatabase(test)
	ctx, dir := test.Context(), weeklyHome(test)
	old := appointments.PersonalTodo("Earlier meeting", "", time.Now().UTC().Add(time.Hour))
	checkWeekly(test, database.CreateTodo(ctx, old))
	putLegacy(test, database, "modules", db.ModuleSwitch{Disabled: []string{WeeklyID}})
	putLegacy(test, database, "assistant", json.RawMessage(`{"weekly_review":`+custom+`,"other":true}`))
	putLegacy(test, database, "weekly_review.review.2026-W39", assistantwire.WeeklyReview{ID: "2026-W39", State: "failed",
		Meeting: &assistantwire.WeeklyReviewMeeting{State: "booked", TodoID: wireids.TodoID(old.ID)}})
	putLegacy(test, database, "weekly_review.review.2026-W40", assistantwire.WeeklyReview{
		ID: "2026-W40", State: "ready", Version: 1, Title: "Private review", To: "2026-10-05T00:00:00Z"})
	ca := weeklyMarket(test, database, weeklyPackage(test), false)
	host := &meetingHost{cutoverHost: &cutoverHost{phone: &cutoverPhone{replayPhone: replayPhone{database: database}}, zone: time.Local}}
	start := func(test *testing.T) *weeklyClient {
		return startWeeklyAt(test, database, time.FixedZone("", 0), host.request, dir, ca)
	}
	var booked *assistantwire.WeeklyReviewMeeting
	var first extension.Record
	if !test.Run("upgrade and edit", func(test *testing.T) {
		client := start(test)
		client.checkAlias(test, false)
		client.rejectForeignRead(test)
		var adopted string
		checkWeekly(test, database.QueryRow(ctx, `SELECT todo_id FROM todo_appointments WHERE installation=$1 AND external_ref='2026-W39'`, WeeklyID).Scan(&adopted))
		if adopted != old.ID {
			test.Fatal("failed review lost its booking")
		}
		checkWeekly(test, client.Switch(ctx, assistantwire.ModuleSwitchUpdate{Module: WeeklyID, State: "enabled"}, "test"))
		client.checkAlias(test, true)
		client.rejectForeignRead(test)
		client.send(test, "PUT", weeklySettingsPath, strings.Replace(custom, "14:30", "16:20", 1), "full", 200)
		booked = client.exerciseOwnerMeeting(test, host)
		first = weeklyRow(test, database, extension.SourceBuiltin, true)
	}) {
		return
	}
	checkPreviousManager(test, database)
	if !test.Run("return and revoke", func(test *testing.T) {
		client := start(test)
		row := weeklyRow(test, database, extension.SourceBuiltin, true)
		settings, err := client.Setting(ctx)
		checkWeekly(test, err)
		var saved assistantwire.WeeklyReview
		checkWeekly(test, json.Unmarshal(client.send(test, "GET", detail, "", "full", 200), &saved))
		meeting := saved.Meeting
		if !first.InstalledAt.Equal(row.InstalledAt) || settings.Time != "16:20" || meeting == nil || meeting.TodoID != booked.TodoID {
			test.Fatalf("rollback lost identity, preference or booking: %s %+v", settings.Time, meeting)
		}
		live := client.preview(test, "official", 200)
		client.admin(test, "POST", weeklyAdmin+"upgrade?discard_retained=1", fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, live.ID, live.Digest), 400)
		client.handoff(test)
		client.rejectForeignRead(test)
		installed := weeklyRow(test, database, extension.SourceInstalled, true)
		scope := weeklyScope(test, database, installed)
		slot, err := client.host.BuiltinInstallation(ctx, WeeklyID)
		checkWeekly(test, err)
		paused := &pausedReview{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
		resume := sync.OnceFunc(func() { close(paused.resume) })
		defer resume()
		request := httptest.NewRequestWithContext(test.Context(), "GET", collection, nil)
		request.Header.Set(assistantwire.RoleHeader, "answer")
		done := make(chan error, 1)
		go func() { done <- slot.Dispatch(paused, request, collection) }()
		select {
		case <-paused.entered:
		case err := <-done:
			test.Fatalf("dispatch did not reach response: %v", err)
		case <-time.After(15 * time.Second):
			test.Fatal("dispatch did not start")
		}
		deadline := time.AfterFunc(15*time.Second, resume)
		defer deadline.Stop()
		client.admin(test, "DELETE", weeklyAdmin, "", 200)
		if !deadline.Stop() {
			test.Fatal("slow response blocked uninstall")
		}
		resume()
		checkWeekly(test, <-done)
		if paused.Code != http.StatusOK {
			test.Fatalf("expected an admitted response, got %d", paused.Code)
		}
		checkUninstalled(test, database, dir, 1)
		checkRetired(test, database, scope)
		preview := client.preview(test, "official", 200)
		body := fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview.ID, preview.Digest)
		remote := httptest.NewRequest("POST", weeklyAdmin+"upgrade?discard_retained=1", strings.NewReader(body))
		remote.Header.Set(assistantwire.RoleHeader, "full")
		denied := httptest.NewRecorder()
		client.host.(http.Handler).ServeHTTP(denied, remote)
		if denied.Code != http.StatusForbidden {
			test.Fatalf("non-owner discard: %d", denied.Code)
		}
		client.admin(test, "POST", weeklyAdmin+"upgrade?discard_retained=1", body, 200)
		fresh := weeklyRow(test, database, extension.SourceInstalled, false)
		var retained int
		checkWeekly(test, database.QueryRow(ctx, `SELECT (SELECT count(*) FROM extension_storage_spaces WHERE retained AND extension_key=$1)
			+ (SELECT count(*) FROM extension_import_sources WHERE extension_key=$1)`, WeeklyID).Scan(&retained))
		if retained != 0 || fresh.InstalledAt.Equal(first.InstalledAt) || !errors.Is(slot.Dispatch(httptest.NewRecorder(), request, collection), storage.ErrStale) {
			test.Fatalf("clean install kept %d retained spaces or old authority", retained)
		}
		client.admin(test, "DELETE", weeklyAdmin+"?keep_data=false", "", 200)
		checkUninstalled(test, database, dir, 0)
	}) {
		return
	}
	checkPreviousManager(test, database)
	client := start(test)
	client.checkAlias(test, false)
	client.send(test, "GET", detail, "", "answer", 404)
	var kept bool
	checkWeekly(test, database.QueryRow(ctx, `SELECT (SELECT count(*) FROM todos WHERE id IN ($1,$2))=2 AND (SELECT count(*) FROM urgent_calls)=1
		AND (SELECT value->'other'='true' FROM settings WHERE key='assistant')`, old.ID, booked.TodoID).Scan(&kept))
	if !kept || host.phone.rings.Load() != 1 {
		test.Fatalf("owner data kept=%t, rings=%d", kept, host.phone.rings.Load())
	}
}
