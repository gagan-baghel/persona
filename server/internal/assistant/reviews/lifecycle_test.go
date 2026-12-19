package reviews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/appointments"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

func weeklyRow(test *testing.T, database *db.DB, source string, enabled bool) extension.Record {
	test.Helper()
	rows, err := database.Extensions(test.Context())
	checkWeekly(test, err)
	for _, row := range rows {
		if row.ID != WeeklyID {
			continue
		}
		if row.StorageKey() != WeeklyID || row.Source != source || row.Enabled != enabled || row.InstalledAt.IsZero() ||
			(source == extension.SourceInstalled) != row.VerifiedBuiltinPredecessor() {
			test.Fatalf("unexpected installation: %s, enabled=%t, origin=%s", row.Source, row.Enabled, row.Origin)
		}
		return row
	}
	test.Fatal("installation missing")
	return extension.Record{}
}

func weeklyScope(test *testing.T, database *db.DB, row extension.Record) extension.StorageScope {
	test.Helper()
	scope := extension.StorageScope{Plugin: row.StorageKey(), PublicID: row.ID, InstalledAt: row.InstalledAt, UpdatedAt: row.UpdatedAt, Granted: row.Granted.Storage}
	checkWeekly(test, database.QueryRow(test.Context(), `SELECT runtime FROM extension_storage_spaces WHERE plugin=$1`, WeeklyID).Scan(&scope.Run))
	if scope.Run == "" {
		test.Fatal("missing live runtime")
	}
	return scope
}

func checkRetired(test *testing.T, database *db.DB, scope extension.StorageScope) {
	test.Helper()
	_, err := database.ExtensionStorage(test.Context(), scope, json.RawMessage(`{}`), func(json.RawMessage, string) (json.RawMessage, any, bool, error) {
		return json.RawMessage(`{}`), nil, true, nil
	})
	if !errors.Is(err, extension.ErrStorageScope) {
		test.Fatalf("retired runtime write: %v", err)
	}
}

func checkWorker(test *testing.T, dir string, running bool) {
	test.Helper()
	conn, err := net.DialTimeout("unix", filepath.Join(dir, "extensions", WeeklyID+".sock"), time.Second)
	if err == nil {
		conn.Close()
	}
	if (err == nil) != running {
		test.Fatalf("expected worker listening=%t, dial: %v", running, err)
	}
}

func checkUninstalled(test *testing.T, database *db.DB, dir string, retained int) {
	test.Helper()
	checkWorker(test, dir, false)
	var active, spaces, settings, bindings, receipts int
	checkWeekly(test, database.QueryRow(test.Context(), `SELECT
		(SELECT count(*) FROM plugins WHERE id=$1) + (SELECT count(*) FROM plugin_secrets WHERE plugin=$1) +
		(SELECT count(*) FROM plugin_identities WHERE plugin=$1) +
		(SELECT count(*) FROM extension_storage_spaces WHERE plugin=$1 OR extension_key=$1 AND (NOT retained OR runtime<>'')),
		(SELECT count(*) FROM extension_storage_spaces WHERE extension_key=$1 AND retained),
		(SELECT count(*) FROM extension_retained_settings WHERE extension_key=$1),
		(SELECT count(*) FROM todo_appointments WHERE installation=$1), (SELECT count(*) FROM appointment_call_receipts)`, WeeklyID).
		Scan(&active, &spaces, &settings, &bindings, &receipts))
	if active != 0 || spaces != retained || settings != retained || bindings != 0 || receipts != 0 {
		test.Fatalf("after uninstall: active=%d retained=%d settings=%d bindings=%d receipts=%d", active, spaces, settings, bindings, receipts)
	}
	if retained == 0 {
		for _, name := range []string{"data", "installed", "backups", "tools"} {
			if _, err := os.Stat(filepath.Join(dir, "extensions", name, WeeklyID)); !errors.Is(err, os.ErrNotExist) {
				test.Fatalf("purge left %s: %v", name, err)
			}
		}
	}
}

func (client *weeklyClient) readyReview(test *testing.T, id string) assistantwire.WeeklyReview {
	test.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var review assistantwire.WeeklyReview
		checkWeekly(test, json.Unmarshal(client.send(test, "GET", collection+"/"+id, "", "answer", 200), &review))
		if review.State == "ready" && review.ID.String() == id {
			return review
		}
		if time.Now().After(deadline) || review.State != "preparing" {
			test.Fatalf("review %s: %s %s", id, review.State, review.Problem)
		}
		<-time.After(25 * time.Millisecond)
	}
}

func TestWeeklyMarketLifecycle(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	dir := weeklyHome(test)
	lead := strings.Repeat("preserved history ", 5000)
	putLegacy(test, database, "modules", db.ModuleSwitch{Enabled: []string{WeeklyID}})
	putLegacy(test, database, "assistant", json.RawMessage(`{"weekly_review":`+custom+`}`))
	putLegacy(test, database, "weekly_review.review.2026-W40", assistantwire.WeeklyReview{ID: "2026-W40", State: "ready", Version: 2,
		Pages: []assistantwire.WeeklyReviewPage{{Kind: "summary", Lead: lead}}})
	due := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	todo := appointments.PersonalTodo("Meeting", "", due)
	checkWeekly(test, database.CreateTodo(ctx, todo))
	call := urgentcall.NewReviewCall("2026-W41", "Meeting", "Review", due)
	call.State, call.Conversation = urgentcall.CallAnswered, "prior-conversation"
	checkWeekly(test, database.InsertUrgentCall(ctx, call))
	putLegacy(test, database, "weekly_review.meeting", meetingClock{Review: "2026-W41", At: due.Format(time.RFC3339), Call: wire.AppointmentCallReceipt(call.ID)})
	putLegacy(test, database, "weekly_review.review.2026-W41", assistantwire.WeeklyReview{
		ID: "2026-W41", State: "preparing", Version: 7, From: due.AddDate(0, 0, -6).Format(time.RFC3339), To: due.Format(time.RFC3339),
		Meeting: &assistantwire.WeeklyReviewMeeting{State: "booked", TodoID: wireids.TodoID(todo.ID), At: due.Format(time.RFC3339), Minutes: 30},
	})
	host := &cutoverHost{phone: &cutoverPhone{replayPhone: replayPhone{database: database}}, zone: time.UTC, reading: make(chan struct{}), resume: make(chan struct{})}
	if !test.Run("offline upgrade", func(test *testing.T) {
		client := startWeeklyAt(test, database, time.UTC, host.request, dir, "")
		select {
		case <-host.reading:
		case <-time.After(15 * time.Second):
			test.Fatal("preparation did not start")
		}
		var review assistantwire.WeeklyReview
		checkWeekly(test, json.Unmarshal(client.send(test, "GET", collection+"/2026-W41", "", "answer", 200), &review))
		var migrated bool
		_, err := database.Setting(test.Context(), weeklyMarker, &migrated)
		checkWeekly(test, err)
		if !migrated || review.State != "preparing" || review.Meeting == nil || len(savedState(test, database).Blobs) != 1 {
			test.Fatal("incomplete offline migration")
		}
	}) {
		return
	}
	first := weeklyRow(test, database, extension.SourceBuiltin, true)
	identity := func(test *testing.T) (string, string, string) {
		test.Helper()
		var booked, accepted, storage string
		checkWeekly(test, database.QueryRow(ctx, `SELECT a.binding,r.receipt,s.id FROM todo_appointments a JOIN appointment_call_receipts r USING(binding)
			JOIN extension_storage_spaces s ON s.plugin=a.installation AND s.installed_at=a.installed_at
			WHERE a.installation=$1 AND a.installed_at=$2 AND a.todo_id=$3 AND r.call_id=$4 AND r.due_at=$5`, WeeklyID, first.InstalledAt, todo.ID, call.ID, due).Scan(&booked, &accepted, &storage))
		return booked, accepted, storage
	}
	binding, receipt, space := identity(test)
	ca := weeklyMarket(test, database, weeklyPackage(test), true)
	if !test.Run("handoff through purge", func(test *testing.T) {
		client := startWeeklyAt(test, database, time.UTC, host.request, dir, ca)
		checkHistory := func() {
			test.Helper()
			var list assistantwire.WeeklyReviewList
			checkWeekly(test, json.Unmarshal(client.send(test, "GET", collection, "", "answer", 200), &list))
			if !slices.ContainsFunc(list.Reviews, func(item assistantwire.WeeklyReviewSummary) bool { return item.ID == "2026-W41" && item.Version == 7 }) {
				test.Fatalf("missing resumed review: %+v", list)
			}
			review := client.readyReview(test, "2026-W40")
			if review.Version != 2 || len(review.Pages) != 1 || review.Pages[0].Lead != lead {
				test.Fatal("oversized history changed")
			}
		}
		checkSettings := func(want string) {
			test.Helper()
			var settings assistantwire.WeeklyReviewSettings
			checkWeekly(test, json.Unmarshal(client.send(test, "GET", weeklySettingsPath, "", "answer", 200), &settings))
			if settings.Time != want || settings.Weekday != 2 || settings.Call != "notify" || settings.Sources.Knowledge {
				test.Fatalf("settings changed: %+v", settings)
			}
		}
		checkLive := func(source, want string) extension.StorageScope {
			test.Helper()
			row := weeklyRow(test, database, source, true)
			booked, accepted, storage := identity(test)
			review := client.readyReview(test, "2026-W41")
			if !row.InstalledAt.Equal(first.InstalledAt) || row.GrantedDigest != first.GrantedDigest || booked != binding || accepted != receipt || storage != space ||
				review.Meeting == nil || review.Meeting.State != "booked" || review.Meeting.At != due.Format(time.RFC3339) || host.phone.rings.Load() != 0 {
				test.Fatalf("handoff changed identity, grants or appointment: %+v", review.Meeting)
			}
			checkHistory()
			checkSettings(want)
			client.checkAlias(test, true)
			checkWorker(test, dir, true)
			return weeklyScope(test, database, row)
		}
		builtin := checkLive(extension.SourceBuiltin, "14:30")
		var catalog struct {
			Extensions []extmgr.CatalogItem `json:"extensions"`
		}
		checkWeekly(test, json.Unmarshal(client.admin(test, "GET", "/api/v1/extensions/-/catalog?market=removed", "", 200), &catalog))
		if len(catalog.Extensions) != 1 || catalog.Extensions[0].Upgradable || catalog.Extensions[0].Problem != "" || slices.Contains(catalog.Extensions[0].Contributes["ui"], "reviews") {
			test.Fatalf("expected an otherwise valid catalog entry missing the required UI: %+v", catalog.Extensions)
		}
		client.preview(test, "removed", 400)
		grants := client.preview(test, "grants", 200)
		if !grants.MorePermissions || grants.Digest == first.GrantedDigest {
			test.Fatal("increased grants did not require fresh consent")
		}
		client.admin(test, "POST", weeklyAdmin+"upgrade", fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, grants.ID, first.GrantedDigest), 400)
		checkLive(extension.SourceBuiltin, "14:30")
		client.handoff(test)
		installed := checkLive(extension.SourceInstalled, "14:30")
		checkRetired(test, database, builtin)
		client.send(test, "PUT", weeklySettingsPath, strings.Replace(custom, "14:30", "16:20", 1), "full", 200)
		var started assistantwire.WeeklyReview
		checkWeekly(test, json.Unmarshal(client.send(test, "POST", collection, "", "full", 202), &started))
		client.readyReview(test, started.ID.String())
		client.send(test, "POST", collection+"/"+started.ID.String()+"/meeting", `{"choice":"skip"}`, "full", 200)
		client.admin(test, "POST", weeklyAdmin+"rollback", `{}`, 200)
		rolledBack := checkLive(extension.SourceBuiltin, "16:20")
		checkRetired(test, database, installed)
		checkWeekly(test, client.Switch(ctx, assistantwire.ModuleSwitchUpdate{Module: WeeklyID, State: "disabled"}, "test"))
		checkRetired(test, database, rolledBack)
		for _, source := range []string{extension.SourceBuiltin, extension.SourceInstalled} {
			if source == extension.SourceInstalled {
				client.handoff(test)
			}
			weeklyRow(test, database, source, false)
			checkHistory()
			client.send(test, "POST", collection, "", "full", 405)
			client.send(test, "POST", meeting, `{}`, "full", 404)
			client.send(test, "GET", weeklySettingsPath, "", "answer", 404)
			client.send(test, "PUT", weeklySettingsPath, custom, "full", 404)
			var info extmgr.ExtensionDetail
			checkWeekly(test, json.Unmarshal(client.admin(test, "GET", weeklyAdmin, "", 200), &info))
			if info.Status != "disabled" || info.Enabled {
				test.Fatalf("disabled provider: %s", info.Status)
			}
			client.checkAlias(test, false)
			checkWorker(test, dir, false)
		}
		identity(test)
		before := savedState(test, database)
		client.admin(test, "DELETE", weeklyAdmin, "", 200)
		checkUninstalled(test, database, dir, 1)
		checkHistory()
		client.rejectForeignRead(test)
		client.handoff(test)
		checkHistory()
		reinstalled := weeklyRow(test, database, extension.SourceInstalled, false)
		var retained struct {
			Items []db.ExtensionStorageRetained `json:"items"`
		}
		checkWeekly(test, json.Unmarshal(client.admin(test, "GET", weeklyAdmin+"storage/retained", "", 200), &retained))
		if reinstalled.InstalledAt.Equal(first.InstalledAt) || len(retained.Items) != 1 || retained.Items[0].ID != space {
			test.Fatal("reinstallation did not isolate retained storage")
		}
		client.admin(test, "POST", weeklyAdmin+"storage/restore", fmt.Sprintf(`{"source":%q,"request_id":"restore"}`, space), 200)
		restored := savedState(test, database)
		if !reflect.DeepEqual(before.Entries, restored.Entries) || !reflect.DeepEqual(before.Blobs, restored.Blobs) {
			test.Fatal("restore changed the saved entries or oversized pages")
		}
		client.admin(test, "PUT", weeklyAdmin+"sandbox", `{"enabled":false}`, 200)
		checkWeekly(test, client.Switch(ctx, assistantwire.ModuleSwitchUpdate{Module: WeeklyID, State: "enabled"}, "test"))
		checkSettings("16:20")
		checkHistory()
		client.readyReview(test, started.ID.String())
		client.admin(test, "DELETE", weeklyAdmin+"?keep_data=false", "", 200)
		checkUninstalled(test, database, dir, 0)
		var preserved bool
		checkWeekly(test, database.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM todos WHERE id=$1) AND EXISTS(SELECT 1 FROM urgent_calls WHERE id=$2)`, todo.ID, call.ID).Scan(&preserved))
		if !preserved {
			test.Fatal("purge removed the owner's personal to-do or call history")
		}
	}) {
		return
	}
	checkPreviousManager(test, database)
	test.Run("fresh reinstall after restart", func(test *testing.T) {
		client := startWeeklyAt(test, database, time.UTC, host.request, dir, ca)
		fresh := weeklyRow(test, database, extension.SourceBuiltin, false)
		var marked, legacy bool
		checkWeekly(test, database.QueryRow(ctx, `SELECT (SELECT value='true' FROM settings WHERE key=$1), EXISTS(SELECT 1 FROM extension_import_sources WHERE extension_key=$2)`, weeklyMarker, WeeklyID).Scan(&marked, &legacy))
		if !marked || legacy || fresh.InstalledAt.Equal(first.InstalledAt) {
			test.Fatal("purge lost its migration fence, retained old data or reused the installation")
		}
		client.handoff(test)
		client.admin(test, "PUT", weeklyAdmin+"sandbox", `{"enabled":false}`, 200)
		checkWeekly(test, client.Switch(ctx, assistantwire.ModuleSwitchUpdate{Module: WeeklyID, State: "enabled"}, "test"))
		weeklyRow(test, database, extension.SourceInstalled, true)
		var list assistantwire.WeeklyReviewList
		var settings assistantwire.WeeklyReviewSettings
		checkWeekly(test, json.Unmarshal(client.send(test, "GET", collection, "", "answer", 200), &list))
		checkWeekly(test, json.Unmarshal(client.send(test, "GET", weeklySettingsPath, "", "answer", 200), &settings))
		client.send(test, "GET", detail, "", "answer", 404)
		if len(list.Reviews) != 0 || settings.Time != "17:00" || len(savedState(test, database).Blobs) != 0 {
			test.Fatalf("purged data returned: %+v %+v", list, settings)
		}
	})
}

func TestWeeklyMarketRollbackDuringCall(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	due := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	todo := appointments.PersonalTodo("Meeting", "", due)
	checkWeekly(test, database.CreateTodo(ctx, todo))
	putLegacy(test, database, "modules", db.ModuleSwitch{Disabled: []string{WeeklyID}})
	putLegacy(test, database, "weekly_review.review.2026-W40", assistantwire.WeeklyReview{
		ID: "2026-W40", State: "ready", Version: 1, Title: "Booked review",
		Meeting: &assistantwire.WeeklyReviewMeeting{State: "booked", TodoID: wireids.TodoID(todo.ID), At: due.Format(time.RFC3339), Minutes: 30},
	})
	ca := weeklyMarket(test, database, weeklyPackage(test), false)
	host := &cutoverHost{phone: &cutoverPhone{replayPhone: replayPhone{database: database}}, zone: time.UTC}
	type admittedCall struct {
		caller context.Context
		params json.RawMessage
		result json.RawMessage
	}
	accepted := make(chan admittedCall, 1)
	var attempts atomic.Int32
	request := func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		if method == assistantwire.AssistantExtensionReadMethod.Name {
			return nil, errors.New("activity unavailable")
		}
		result, err := host.request(ctx, method, params)
		if method == assistantwire.MethodAppointmentsRing && err == nil && attempts.Add(1) == 1 {
			accepted <- admittedCall{context.WithoutCancel(ctx), params, result}
			deadline := time.After(15 * time.Second)
			for _, live := assistantwire.AppointmentCaller(ctx); live; _, live = assistantwire.AppointmentCaller(ctx) {
				select {
				case <-deadline:
					err := errors.New("rollback did not retire the admitted caller")
					test.Error(err)
					return nil, err
				case <-time.After(10 * time.Millisecond):
				}
			}
		}
		return result, err
	}
	client := startWeeklyAt(test, database, time.UTC, request, weeklyHome(test), ca)
	client.handoff(test)
	checkWeekly(test, client.Switch(ctx, assistantwire.ModuleSwitchUpdate{Module: WeeklyID, State: "enabled"}, "test"))
	var call admittedCall
	select {
	case call = <-accepted:
	case <-time.After(15 * time.Second):
		test.Fatal("no admitted call")
	}
	var result wire.AppointmentRingResult
	checkWeekly(test, json.Unmarshal(call.result, &result))
	if _, live := assistantwire.AppointmentCaller(call.caller); !live || result.Outcome != wire.AppointmentRingOutcomeAccepted || result.Receipt == "" || host.phone.rings.Load() != 1 {
		test.Fatalf("call was not acknowledged: %+v", result)
	}
	scope := weeklyScope(test, database, weeklyRow(test, database, extension.SourceInstalled, true))
	client.admin(test, "POST", weeklyAdmin+"rollback", `{}`, 200)
	row := weeklyRow(test, database, extension.SourceBuiltin, true)
	checkRetired(test, database, scope)
	_, err := host.request(call.caller, assistantwire.MethodAppointmentsRing, call.params)
	var refused *rpc.Error
	if !errors.As(err, &refused) || refused.Code != extension.CodePermissionDenied {
		test.Fatalf("retired caller replay: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		state := savedState(test, database)
		raw, err := state.ReadArchive(row.Granted.Storage, "meeting", nil)
		checkWeekly(test, err)
		var clock meetingClock
		if len(raw) > 0 && json.Unmarshal(raw, &clock) == nil && clock.Call == result.Receipt && clock.State == "ringing" {
			break
		}
		if time.Now().After(deadline) {
			test.Fatalf("compiled runtime did not recover receipt: %s", raw)
		}
		<-time.After(25 * time.Millisecond)
	}
	var receipts, calls int
	checkWeekly(test, database.QueryRow(ctx, `SELECT (SELECT count(*) FROM appointment_call_receipts), (SELECT count(*) FROM urgent_calls)`).Scan(&receipts, &calls))
	if receipts != 1 || calls != 1 || host.phone.rings.Load() != 1 || attempts.Load() < 2 {
		test.Fatalf("receipts=%d calls=%d rings=%d attempts=%d", receipts, calls, host.phone.rings.Load(), attempts.Load())
	}
}

func TestWeeklyPurgeRetainedOffline(test *testing.T) {
	bundle := weeklyPackage(test)
	for _, scenario := range []string{"immediate", "restart", "reinstall"} {
		test.Run(scenario, func(test *testing.T) {
			database := reviewDatabase(test)
			dir := weeklyHome(test)
			putLegacy(test, database, "modules", db.ModuleSwitch{Disabled: []string{WeeklyID}})
			putLegacy(test, database, "weekly_review.review.2026-W40", assistantwire.WeeklyReview{
				ID: "2026-W40", State: "ready", Version: 1, Title: "Saved review",
			})
			ca, offline := weeklyMarketServer(test, database, bundle, false)
			var installed extension.Record
			purge := func(test *testing.T, client *weeklyClient) {
				test.Helper()
				var retained struct {
					Items []db.ExtensionStorageRetained
				}
				checkWeekly(test, json.Unmarshal(client.admin(test, "GET", weeklyAdmin+"storage/retained", "", 200), &retained))
				if len(retained.Items) != 1 || !retained.Items[0].Generation.Equal(installed.InstalledAt) {
					test.Fatalf("missing retired installation: %+v", retained.Items)
				}
				item := retained.Items[0]
				body := fmt.Sprintf(`{"source":%q,"generation":%q}`, item.ID, item.Generation.Format(time.RFC3339Nano))
				for _, want := range []bool{true, false} {
					var result struct{ Purged bool }
					checkWeekly(test, json.Unmarshal(client.admin(test, "POST", weeklyAdmin+"storage/purge", body, 200), &result))
					if result.Purged != want {
						test.Fatalf("purged=%t, want %t", result.Purged, want)
					}
				}
				var clear bool
				checkWeekly(test, database.QueryRow(test.Context(), `SELECT NOT EXISTS(SELECT FROM extension_storage_spaces WHERE extension_key=$1 AND retained)
					AND NOT EXISTS(SELECT FROM extension_retained_settings WHERE extension_key=$1)
					AND NOT EXISTS(SELECT FROM extension_import_sources WHERE extension_key=$1)
					AND EXISTS(SELECT FROM settings WHERE key=$2 AND value='true')`, WeeklyID, weeklyMarker).Scan(&clear))
				if !clear {
					test.Fatal("retained state survived purge or migration marker lost")
				}
				if scenario == "reinstall" {
					return
				}
				for _, root := range []string{"data", "backups"} {
					if _, err := os.Stat(filepath.Join(dir, "extensions", root, WeeklyID)); !errors.Is(err, os.ErrNotExist) {
						test.Fatalf("purge left %s: %v", root, err)
					}
				}
				client.checkAlias(test, false)
				checkWorker(test, dir, false)
			}
			if !test.Run("handoff", func(test *testing.T) {
				client := startWeeklyAt(test, database, time.UTC, nil, dir, ca)
				client.handoff(test)
				installed = weeklyRow(test, database, extension.SourceInstalled, false)
				if scenario != "reinstall" {
					offline()
				}
				for _, root := range []string{"data", "backups"} {
					path := filepath.Join(dir, "extensions", root, WeeklyID)
					checkWeekly(test, os.MkdirAll(path, 0700))
					checkWeekly(test, os.WriteFile(filepath.Join(path, "history"), []byte("saved"), 0600))
				}
				client.admin(test, "DELETE", weeklyAdmin, "", 200)
				checkUninstalled(test, database, dir, 1)
				switch scenario {
				case "immediate":
					purge(test, client)
				case "reinstall":
					client.handoff(test)
					offline()
					client.admin(test, "PUT", weeklyAdmin+"sandbox", `{"enabled":false}`, 200)
					checkWeekly(test, client.Switch(test.Context(), assistantwire.ModuleSwitchUpdate{Module: WeeklyID, State: "enabled"}, "test"))
					client.send(test, "PUT", weeklySettingsPath, custom, "full", 200)
					live := weeklyRow(test, database, extension.SourceInstalled, true)
					scope := weeklyScope(test, database, live)
					for _, root := range []string{"data", "backups"} {
						checkWeekly(test, os.WriteFile(filepath.Join(dir, "extensions", root, WeeklyID, "current"), []byte("live"), 0600))
					}
					purge(test, client)
					if !reflect.DeepEqual(live, weeklyRow(test, database, extension.SourceInstalled, true)) || scope.Run != weeklyScope(test, database, live).Run {
						test.Fatal("purge changed the new installation or restarted its worker")
					}
					var settings assistantwire.WeeklyReviewSettings
					checkWeekly(test, json.Unmarshal(client.send(test, "GET", weeklySettingsPath, "", "answer", 200), &settings))
					if settings.Time != "14:30" {
						test.Fatal("purge lost the new preferences")
					}
					for _, root := range []string{"data", "backups"} {
						b, err := os.ReadFile(filepath.Join(dir, "extensions", root, WeeklyID, "current"))
						if err != nil || string(b) != "live" {
							test.Fatal("purge changed new files", root, err)
						}
					}
				}
			}) || scenario != "restart" {
				return
			}
			client := startWeeklyAt(test, database, time.UTC, nil, dir, "")
			before := weeklyRow(test, database, extension.SourceBuiltin, false)
			purge(test, client)
			if !reflect.DeepEqual(before, weeklyRow(test, database, extension.SourceBuiltin, false)) {
				test.Fatal("purge changed the disabled built-in")
			}
		})
	}
}
