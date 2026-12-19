package reviews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	weeklyreview "github.com/nwverse/persona/server/extensions/weekly-review"
	"github.com/nwverse/persona/server/internal/assistant/appointments"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/todo/statestore"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

func TestMain(main *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == WeeklyID {
		if err := weeklyreview.Run(context.Background(), "dev"); err != nil {
			panic(err)
		}
		return
	}
	extension.Official = extension.OfficialMarket{}
	digestNow = func() time.Time { return time.Date(2026, time.October, 24, 20, 0, 0, 0, time.UTC) }
	builtinext.RegisterStandard(builtinext.StandardExtension{Module: WeeklyID, Subcommand: WeeklyID, Manifest: weeklyreview.Manifest, Locales: weeklyreview.Locales, Run: weeklyreview.Run})
	os.Exit(dbtest.Main(main))
}

func reviewDatabase(test *testing.T) *db.DB {
	test.Helper()
	database := freshReviewDatabase(test)
	putLegacy(test, database, "extension_sandbox", json.RawMessage(`{"seeded":true}`))
	return database
}

func freshReviewDatabase(test *testing.T) *db.DB {
	test.Helper()
	address := os.Getenv(dbtest.Env)
	if address == "" {
		test.Skip(dbtest.Env + " not set")
	}
	ctx := test.Context()
	database, err := db.Open(ctx, address, db.ManagerSet)
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(database.Close)
	database.UseTodoState(statestore.Machine{})
	if err := database.TruncateForTest(ctx); err != nil {
		test.Fatal(err)
	}
	lease, err := database.AcquireManagerWriterLease(ctx, "upgrade-test", 5*time.Minute)
	if err != nil || lease == nil {
		test.Fatalf("lease: %v", err)
	}
	database.SetWriterLease(lease)
	return database
}

func putLegacy(test *testing.T, database *db.DB, key string, value any) {
	test.Helper()
	if err := database.PutSetting(test.Context(), key, value); err != nil {
		test.Fatal(err)
	}
}

func weeklyRegistry(test *testing.T, database *db.DB) *extension.Registry {
	test.Helper()
	registry := extension.NewRegistry(test.TempDir(), database, nil, 0)
	manifest, err := extension.Parse(weeklyreview.Manifest)
	if err != nil {
		test.Fatal(err)
	}
	if err := registry.AddStandardBuiltin(manifest, false, nil); err != nil {
		test.Fatal(err)
	}
	registry.AllowBuiltinHandoff(WeeklyID)
	registry.Bootstraps = map[string]extension.BuiltinBootstrap{WeeklyID: WeeklyBootstrap(time.UTC)}
	return registry
}

func loadWeekly(test *testing.T, database *db.DB) *extension.Registry {
	test.Helper()
	registry := weeklyRegistry(test, database)
	if err := registry.Load(test.Context()); err != nil {
		test.Fatal(err)
	}
	return registry
}

func TestWeeklyUpgradeConcurrentLoad(test *testing.T) {
	database := reviewDatabase(test)
	putLegacy(test, database, "weekly_review.review.2026-W40", json.RawMessage(`{"id":"2026-W40","state":"ready"}`))
	first, second := weeklyRegistry(test, database), weeklyRegistry(test, database)
	results := make(chan error, 2)
	for _, registry := range []*extension.Registry{first, second} {
		go func() { results <- registry.Load(test.Context()) }()
	}
	for range 2 {
		if err := <-results; err != nil {
			test.Error(err)
		}
	}
	left, right := first.SnapshotExact(WeeklyID), second.SnapshotExact(WeeklyID)
	if left.Problem != "" || right.Problem != "" || !left.Record.Enabled || !right.Record.Enabled || !left.Record.InstalledAt.Equal(right.Record.InstalledAt) {
		test.Fatalf("competing loads disagreed: %v %v %s %s", left.Problem, right.Problem, left.Record.InstalledAt, right.Record.InstalledAt)
	}
}

func installedWeekly(test *testing.T, database *db.DB, enabled bool) extension.Record {
	test.Helper()
	provider := loadWeekly(test, database).SnapshotExact(WeeklyID)
	if provider.Problem != "" || provider.Record.Enabled != enabled || !provider.Record.TrustedBuiltin() {
		test.Fatalf("bootstrap problem %q, enabled=%v, installed=%v", provider.Problem, provider.Record.Enabled, provider.Record.InstalledAt)
	}
	return provider.Record
}

func savedState(test *testing.T, database *db.DB) storage.State {
	test.Helper()
	var state storage.State
	if err := database.QueryRow(test.Context(), `SELECT state FROM extension_storage_spaces WHERE plugin=$1`, WeeklyID).Scan(&state); err != nil {
		test.Fatal(err)
	}
	if err := state.Validate(); err != nil {
		test.Fatal(err)
	}
	return state
}

func TestWeeklyUpgradeChoices(test *testing.T) {
	for _, choice := range []struct {
		name     string
		legacy   bool
		enabled  bool
		switches db.ModuleSwitch
	}{
		{"fresh", false, false, db.ModuleSwitch{}},
		{"existing defaults", true, true, db.ModuleSwitch{}},
		{"explicit disable", true, false, db.ModuleSwitch{Disabled: []string{WeeklyID}}},
		{"explicit enable", false, true, db.ModuleSwitch{Enabled: []string{WeeklyID}}},
	} {
		test.Run(choice.name, func(test *testing.T) {
			database := freshReviewDatabase(test)
			if choice.legacy {
				putLegacy(test, database, "extension_sandbox", json.RawMessage(`{"seeded":true}`))
			}
			putLegacy(test, database, "assistant", json.RawMessage(`{"other":true}`))
			putLegacy(test, database, "modules", choice.switches)
			putLegacy(test, database, "weekly_review.review.2026-W34", json.RawMessage(`null`))
			first := installedWeekly(test, database, choice.enabled)
			var saved db.ModuleSwitch
			_, err := database.Setting(test.Context(), db.ModulesSettingKey, &saved)
			checkWeekly(test, err)
			if !slices.Contains(saved.Disabled, WeeklyID) || slices.Contains(saved.Enabled, WeeklyID) {
				test.Fatalf("legacy scheduler still enabled: %+v", saved)
			}
			second := installedWeekly(test, database, choice.enabled)
			if !first.InstalledAt.Equal(second.InstalledAt) || !first.UpdatedAt.Equal(second.UpdatedAt) {
				test.Fatal("repeat import changed the installation")
			}
		})
	}
}

func TestWeeklyUpgradeInterruptedFirstStart(test *testing.T) {
	ctx := test.Context()
	first := freshReviewDatabase(test)
	if first.WriterLease().Epoch != 1 {
		test.Fatal("expected the first manager lease")
	}
	putLegacy(test, first, "modules.tasks_kernel_seeded", true)
	first.Close()
	restarted, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
	if err != nil {
		test.Fatal(err)
	}
	defer restarted.Close()
	lease, err := restarted.TakeoverManagerWriterLease(ctx, "restart", time.Minute)
	if err != nil || lease.Epoch != 2 {
		test.Fatalf("restart lease: %v, %v", lease, err)
	}
	restarted.SetWriterLease(lease)
	installedWeekly(test, restarted, false)
}

func TestWeeklyUpgradeNameCollision(test *testing.T) {
	for _, collision := range []struct {
		name, id, storageID string
		aliases             []string
		predecessor         bool
	}{
		{"same ID", WeeklyID, "", nil, false},
		{"wrong signing key", WeeklyID, "", nil, true},
		{"public ID", WeeklyID, "other", nil, false},
		{"alias", "other", "", []string{WeeklyID}, false},
	} {
		test.Run(collision.name, func(test *testing.T) {
			ctx := test.Context()
			database := reviewDatabase(test)
			putLegacy(test, database, "weekly_review.review.2026-W40", json.RawMessage(`{"id":"2026-W40","state":"ready"}`))
			row := extension.Record{ID: collision.id, StorageID: collision.storageID, Aliases: collision.aliases,
				Source: extension.SourceInstalled, Manifest: weeklyreview.Manifest, InstalledAt: time.Now().UTC(),
				BuiltinPredecessor: collision.predecessor, Origin: "market:other/" + collision.id, MarketKey: "untrusted"}
			if err := database.PutExtension(ctx, row); err != nil {
				test.Fatal(err)
			}
			registry := loadWeekly(test, database)
			var marker bool
			if found, err := database.Setting(ctx, weeklyMarker, &marker); err != nil || found {
				test.Fatalf("collision consumed migration: %v %v", found, err)
			}
			if err := registry.Uninstall(ctx, row.ID, false, "test"); err != nil {
				test.Fatal(err)
			}
			installedWeekly(test, database, true)
			if found, err := database.Setting(ctx, weeklyMarker, &marker); err != nil || !found || !marker || savedState(test, database).Entries["review.2026-W40"].Revision == "" {
				test.Fatalf("missing import after removal: %v %v", marker, err)
			}
		})
	}
}

func TestWeeklyUpgradeVerifiedPredecessor(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	previous := extension.Official
	test.Cleanup(func() { extension.Official = previous })
	extension.Official = extension.OfficialMarket{SigningKey: "trusted"}
	row := extension.Record{ID: WeeklyID, Source: extension.SourceInstalled, Manifest: weeklyreview.Manifest,
		InstalledAt: time.Now().UTC(), BuiltinPredecessor: true, Origin: "market:catalog/" + WeeklyID, MarketKey: "trusted"}
	if err := database.PutExtension(ctx, row); err != nil {
		test.Fatal(err)
	}
	putLegacy(test, database, "weekly_review.review.2026-W40", json.RawMessage(`{"id":"2026-W40","state":"ready"}`))
	loadWeekly(test, database)
	var marker bool
	if found, err := database.Setting(ctx, weeklyMarker, &marker); err != nil || !found || !marker {
		test.Fatalf("trusted owner did not seal migration: %v %v", marker, err)
	}
	if err := database.DeleteExtension(ctx, row.StorageKey()); err != nil {
		test.Fatal(err)
	}
	installedWeekly(test, database, false)
}

func TestWeeklyUpgradePreservesAuthorityAndPurge(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	row := installedWeekly(test, database, true)
	var removed string
	if err := database.QueryRow(ctx, `DELETE FROM settings WHERE key=$1 RETURNING key`, weeklyMarker).Scan(&removed); err != nil {
		test.Fatal(err)
	}
	putLegacy(test, database, "weekly_review.review.2026-W40", json.RawMessage(`{"id":"2026-W40","state":"ready"}`))
	putLegacy(test, database, "modules", db.ModuleSwitch{Disabled: []string{WeeklyID}})
	next := installedWeekly(test, database, true)
	if !next.UpdatedAt.Equal(row.UpdatedAt) || len(savedState(test, database).Entries) != 1 {
		test.Fatal("authoritative installation overwritten")
	}
	putLegacy(test, database, "weekly_review.schedule", json.RawMessage(`{"week":"2026-W40"}`))
	installedWeekly(test, database, true)
	var retired int
	checkWeekly(test, database.QueryRow(ctx, `SELECT count(*) FROM extension_import_sources WHERE extension_key=$1`, WeeklyID).Scan(&retired))
	if retired != 2 || len(savedState(test, database).Entries) != 1 {
		test.Fatal("an existing marker must retire old records without importing them again")
	}
	if err := database.DeleteExtensionRecordRetainingData(ctx, next, false); err != nil {
		test.Fatal(err)
	}
	reinstalled := installedWeekly(test, database, false)
	data, err := database.DormantBuiltinStorage(ctx, reinstalled)
	if err != nil || data != nil || reinstalled.InstalledAt.Equal(row.InstalledAt) {
		test.Fatalf("purge restored old data: %s %v", data, err)
	}
}

type replayHost struct {
	appointments.Host
	phone *replayPhone
}

type replayPhone struct {
	urgentcall.Host
	database *db.DB
}

func (phone replayPhone) Store() platform.Store      { return phone.database }
func (host replayHost) Calls() *urgentcall.Component { return urgentcall.New(host.phone) }

func TestWeeklyUpgradeBookingAndRing(test *testing.T) {
	for _, interrupted := range []bool{false, true} {
		database := reviewDatabase(test)
		ctx := test.Context()
		due := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
		todo := appointments.PersonalTodo("Meeting", "", due)
		if err := database.CreateTodo(ctx, todo); err != nil {
			test.Fatal(err)
		}
		call := urgentcall.NewReviewCall("2026-W40", "Meeting", "Review", due)
		call.State, call.Conversation = urgentcall.CallAnswered, "prior-conversation"
		if err := database.InsertUrgentCall(ctx, call); err != nil {
			test.Fatal(err)
		}
		putLegacy(test, database, "weekly_review.review.2026-W40", json.RawMessage(`{"id":"2026-W40","state":"ready","meeting":{"state":"booked","todo_id":"`+todo.ID+`","at":"2026-10-01T12:00:00Z"}}`))
		if !interrupted {
			putLegacy(test, database, "weekly_review.meeting", meetingClock{Review: "2026-W40", At: due.Format(time.RFC3339), Call: wire.AppointmentCallReceipt(call.ID)})
		}
		row := installedWeekly(test, database, true)
		installedWeekly(test, database, true)
		owner := assistantwire.AppointmentInstallation{Extension: WeeklyID, StorageID: WeeklyID, InstalledAt: row.InstalledAt}
		ctx = assistantwire.WithAppointmentCaller(ctx, owner, func() bool { return true })
		booking, err := database.Appointment(ctx, owner, "2026-W40")
		if err != nil || booking.TodoID != todo.ID || booking.Binding == "" || !booking.DueAt.Equal(due) {
			test.Fatalf("adopted booking: %+v %v", booking, err)
		}
		state := savedState(test, database)
		raw, err := state.ReadArchive(row.Granted.Storage, "meeting", nil)
		var clock meetingClock
		if err != nil || json.Unmarshal(raw, &clock) != nil || clock.Call == "" || string(clock.Call) == call.ID || clock.At != due.Format(time.RFC3339) || clock.State != "answered" {
			test.Fatalf("clock: %s %v", raw, err)
		}
		occurrence := wire.AppointmentOccurrence{ExternalRef: booking.Ref, Binding: booking.Binding, ExpectedDueAt: due}
		request, _ := json.Marshal(wire.AppointmentRingParams{Occurrence: occurrence, Mode: wire.AppointmentRingModeAutomatic, Brief: "Weekly review"})
		host := replayHost{phone: &replayPhone{database: database}}
		result, err := appointments.Request(ctx, "appointments.ring", request, host, database, "", time.UTC, "en")
		if err != nil || result.(wire.AppointmentRingResult).Receipt != clock.Call {
			test.Fatalf("automatic replay: %+v %v", result, err)
		}
	}
}

func TestWeeklyUpgradeBoundsHistory(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	today := digestNow().UTC()
	var count int
	if err := database.QueryRow(ctx, `WITH days AS (
		SELECT to_char($1::date - offset_days, 'YYYY-MM-DD') AS day FROM generate_series(-1, 365) offset_days
	), added AS (
		INSERT INTO settings(key,value) SELECT 'weekly_review.digest.' || day, jsonb_build_object('date', day) FROM days RETURNING key
	) SELECT count(*) FROM added`, today.Format(time.DateOnly)).Scan(&count); err != nil || count != 367 {
		test.Fatalf("seed digests: %d %v", count, err)
	}
	for week := 1; week <= 40; week++ {
		id := fmt.Sprintf("2026-W%02d", week)
		review := assistantwire.WeeklyReview{ID: assistantwire.WeeklyReviewID(id), State: "ready", Problem: strings.Repeat("x", storage.ValueMost)}
		switch week {
		case 1:
			review.State = "preparing"
		case 2:
			review.Meeting = &assistantwire.WeeklyReviewMeeting{State: "booked", TodoID: "stale"}
		}
		putLegacy(test, database, "weekly_review.review."+id, review)
	}
	putLegacy(test, database, "weekly_review.meeting", meetingClock{Review: "2026-W03", At: today.Format(time.RFC3339)})
	row := installedWeekly(test, database, true)
	state := savedState(test, database)
	if len(state.Blobs) != 26 || len(state.Entries) != 26+35+2 {
		test.Fatalf("entries=%d blobs=%d", len(state.Entries), len(state.Blobs))
	}
	omitted := make(map[string]string)
	for week := 4; week <= 17; week++ {
		omitted[fmt.Sprintf("2026-W%02d", week)] = "history_limit"
	}
	checkHistoryImport(test, database, 26, omitted)
	for days := range 35 {
		key := "digest." + today.AddDate(0, 0, -days).Format(time.DateOnly)
		if state.Entries[key].Revision == "" {
			test.Fatalf("missing %s", key)
		}
	}
	raw, err := state.ReadArchive(row.Granted.Storage, "index", nil)
	var index assistantwire.WeeklyReviewList
	if err != nil || json.Unmarshal(raw, &index) != nil || len(index.Reviews) != 26 {
		test.Fatalf("index: %s %v", raw, err)
	}
	for pos, summary := range index.Reviews {
		week := 40 - pos
		if pos >= 23 {
			week = 26 - pos
		}
		if summary.ID.String() != fmt.Sprintf("2026-W%02d", week) || state.Entries["review."+summary.ID.String()].Revision == "" {
			test.Fatalf("unexpected index entry %d: %s", pos, summary.ID)
		}
	}
}

func TestWeeklyUpgradeStorageBudget(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	for week, size := range map[int]int{43: storage.DataMost, 42: storage.DataMost / 2, 41: storage.DataMost / 2, 40: 20} {
		id := fmt.Sprintf("2026-W%02d", week)
		var saved string
		if err := database.QueryRow(ctx, `INSERT INTO settings(key,value) VALUES('weekly_review.review.' || $1::text,
			jsonb_build_object('id',$1::text,'state','ready','problem',repeat('x',$2))) RETURNING key`, id, size).Scan(&saved); err != nil {
			test.Fatal(err)
		}
	}
	day := digestNow().UTC().Format(time.DateOnly)
	putLegacy(test, database, "weekly_review.review.2026-W44", assistantwire.WeeklyReview{ID: "2026-W44", State: "ready", Title: strings.Repeat("x", storage.ValueMost)})
	putLegacy(test, database, "weekly_review.digest."+day, json.RawMessage(`{"date":"`+day+`","text":"`+strings.Repeat("a", storage.ValueMost)+`"}`))
	row := installedWeekly(test, database, true)
	state := savedState(test, database)
	raw, err := state.ReadArchive(row.Granted.Storage, "index", nil)
	var list assistantwire.WeeklyReviewList
	if err != nil || json.Unmarshal(raw, &list) != nil || len(list.Reviews) != 2 || list.Reviews[0].ID != "2026-W42" || list.Reviews[1].ID != "2026-W40" || len(state.Blobs) != 1 || len(state.Entries) != 3 {
		test.Fatalf("quota selection: %s, %v; entries=%d blobs=%d", raw, err, len(state.Entries), len(state.Blobs))
	}
	checkHistoryImport(test, database, 2, map[string]string{
		"2026-W44": "index_limit", "2026-W43": "data_limit", "2026-W41": "data_limit",
	})
	var originals int
	if err := database.QueryRow(ctx, `SELECT count(*) FROM extension_import_sources WHERE extension_key=$1 AND starts_with(setting,'weekly_review.review.')`, WeeklyID).Scan(&originals); err != nil || originals != 5 {
		test.Fatalf("unrecoverable originals: %d %v", originals, err)
	}
}

func TestWeeklyUpgradeLocalDigestDays(test *testing.T) {
	database := reviewDatabase(test)
	for _, day := range []string{"2026-09-20", "2026-09-21", "2026-10-25", "2026-10-26"} {
		putLegacy(test, database, "weekly_review.digest."+day, json.RawMessage(`{"date":"`+day+`"}`))
	}
	registry := weeklyRegistry(test, database)
	registry.Bootstraps[WeeklyID] = WeeklyBootstrap(time.FixedZone("east", 8*60*60))
	if err := registry.Load(test.Context()); err != nil {
		test.Fatal(err)
	}
	state := savedState(test, database)
	if len(state.Entries) != 3 || state.Entries["digest.2026-09-21"].Revision == "" || state.Entries["digest.2026-10-25"].Revision == "" {
		test.Fatalf("wrong local digest window: %v", state.Entries)
	}
}

func TestWeeklyUpgradeFailedBooking(test *testing.T) {
	database := freshReviewDatabase(test)
	ctx := test.Context()
	todo := appointments.PersonalTodo("Meeting", "", time.Now().UTC().Add(time.Hour))
	if err := database.CreateTodo(ctx, todo); err != nil {
		test.Fatal(err)
	}
	putLegacy(test, database, "weekly_review.review.2026-W42", json.RawMessage(`{"id":"2026-W42","state":"failed","meeting":{"state":"booked","todo_id":"`+todo.ID+`"}}`))
	putLegacy(test, database, "weekly_review.review.2026-W39", json.RawMessage(`{"id":"2026-W39","state":"failed","meeting":{"state":"booked","todo_id":"`+todo.ID+`"}}`))
	row := installedWeekly(test, database, true)
	state := savedState(test, database)
	raw, err := state.ReadArchive(row.Granted.Storage, "review.2026-W42", readBlobReference)
	var review assistantwire.WeeklyReview
	if err != nil || json.Unmarshal(raw, &review) != nil || review.State != "failed" || review.Meeting == nil || review.Meeting.State != "booked" {
		test.Fatalf("failed booking lost: %s %v", raw, err)
	}
	var ref, owner string
	var bindings, calls int
	if err := database.QueryRow(ctx, `SELECT external_ref, todo_id, count(*) OVER (), (SELECT count(*) FROM urgent_calls) FROM todo_appointments`).Scan(&ref, &owner, &bindings, &calls); err != nil || ref != "2026-W42" || owner != todo.ID || bindings != 1 || calls != 0 {
		test.Fatalf("adoption: %q %q, bindings=%d calls=%d err=%v", ref, owner, bindings, calls, err)
	}
}

func TestWeeklyUpgradePartialHistory(test *testing.T) {
	database := reviewDatabase(test)
	putLegacy(test, database, "weekly_review.review.2026-W41", json.RawMessage(`{"id":"2026-W45","state":"ready"}`))
	putLegacy(test, database, "weekly_review.review.2026-W99", json.RawMessage(`{"id":"2026-W99","state":"failed"}`))
	putLegacy(test, database, "weekly_review.review.2026-W40", json.RawMessage(`{"id":"2026-W40","state":"ready","title":"Healthy"}`))
	putLegacy(test, database, "weekly_review.digest.2026-10-21", json.RawMessage(`{"date":"invalid"}`))
	putLegacy(test, database, "assistant", json.RawMessage(`{"weekly_review":{"enabled":"unknown"}}`))
	client := startWeekly(test, database)
	checkHistoryImport(test, database, 1, map[string]string{"2026-W41": "invalid_review", "2026-W99": "invalid_week"})
	if client.Enabled(test.Context()) {
		test.Fatal("unreadable preferences enabled the producer")
	}
	var list assistantwire.WeeklyReviewList
	if err := json.Unmarshal(client.send(test, "GET", collection, "", "answer", 200), &list); err != nil || len(list.Reviews) != 1 || list.Reviews[0].Title != "Healthy" {
		test.Fatalf("partial archive: %+v %v", list, err)
	}
	client.send(test, "GET", detail, "", "answer", 200)
}

func TestWeeklyUpgradeAtomicRetry(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	key := "weekly_review.review.2026-W43"
	todo := appointments.PersonalTodo("Meeting", "", time.Now().UTC().Add(time.Hour))
	if err := database.CreateTodo(ctx, todo); err != nil {
		test.Fatal(err)
	}
	putLegacy(test, database, key, json.RawMessage(`{"id":"2026-W43","state":"ready","meeting":{"state":"booked","todo_id":"`+todo.ID+`"}}`))
	registry := weeklyRegistry(test, database)
	bootstrap := registry.Bootstraps[WeeklyID]
	registry.Bootstraps[WeeklyID] = func(ctx context.Context, store extension.Store, row extension.Record, _ func() error) error {
		return bootstrap(ctx, store, row, func() error { return errors.New("activation refused") })
	}
	if err := registry.Load(ctx); err != nil {
		test.Fatal(err)
	}
	failed := registry.SnapshotExact(WeeklyID)
	if failed.Problem == "" || failed.Record.Enabled || registry.CanHandoffBuiltin(WeeklyID) || registry.SetEnabled(ctx, WeeklyID, true, "test") == nil {
		test.Fatal("failed import admitted a producer")
	}
	var marker bool
	if found, err := database.Setting(ctx, weeklyMarker, &marker); found || err != nil {
		test.Fatalf("failure left a marker: %t %v", found, err)
	}
	if rows, err := database.Extensions(ctx); err != nil || len(rows) != 0 {
		test.Fatalf("partial install: %d rows, %v", len(rows), err)
	}
	var bindings int
	if err := database.QueryRow(ctx, `SELECT count(*) FROM todo_appointments`).Scan(&bindings); err != nil || bindings != 0 {
		test.Fatalf("partial booking after rollback: %d %v", bindings, err)
	}
	var legacy assistantwire.WeeklyReview
	if found, err := database.Setting(ctx, key, &legacy); !found || err != nil || legacy.ID != "2026-W43" {
		test.Fatalf("lost legacy data: %+v, %v", legacy, err)
	}
	registry.Bootstraps[WeeklyID] = bootstrap
	if err := registry.Load(ctx); err != nil || !registry.SnapshotExact(WeeklyID).Record.Enabled {
		test.Fatalf("retry did not activate: %v", err)
	}
	if _, err := database.TakeoverManagerWriterLease(ctx, "successor", time.Minute); err != nil {
		test.Fatal(err)
	}
	stale := loadWeekly(test, database).SnapshotExact(WeeklyID)
	if stale.Record.Enabled || !strings.Contains(stale.Problem, db.ErrWriterLeaseLost.Error()) {
		test.Fatalf("retired writer activated: %v", stale.Problem)
	}
}

func TestWeeklyUpgradeRejectsWrongOwner(test *testing.T) {
	database := reviewDatabase(test)
	var id string
	if err := database.QueryRow(test.Context(), `INSERT INTO todos(id,title,item_type,origin,due_at) VALUES('task','Task','task','conversation',now()) RETURNING id`).Scan(&id); err != nil {
		test.Fatal(err)
	}
	putLegacy(test, database, "weekly_review.review.2026-W42", json.RawMessage(`{"id":"2026-W42","state":"ready","meeting":{"state":"booked","todo_id":"task"}}`))
	installedWeekly(test, database, true)
	var count int
	if err := database.QueryRow(test.Context(), `SELECT count(*) FROM todo_appointments`).Scan(&count); err != nil || count != 0 {
		test.Fatalf("wrong booking owner: %d %v", count, err)
	}
}

func TestWeeklyUpgradeFencesCallByReviewAndDueTime(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	due := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	todo := appointments.PersonalTodo("Meeting", "", due)
	if err := database.CreateTodo(ctx, todo); err != nil {
		test.Fatal(err)
	}
	call := urgentcall.NewReviewCall("2026-W41", "Older meeting", "Review", due)
	if err := database.InsertUrgentCall(ctx, call); err != nil {
		test.Fatal(err)
	}
	putLegacy(test, database, "weekly_review.review.2026-W42", json.RawMessage(`{"id":"2026-W42","state":"ready","meeting":{"state":"booked","todo_id":"`+todo.ID+`"}}`))
	clock := meetingClock{Review: "2026-W42", At: due.Format(time.RFC3339), Call: wire.AppointmentCallReceipt(call.ID), State: "ringing"}
	putLegacy(test, database, "weekly_review.meeting", clock)
	installedWeekly(test, database, true)
	var count int
	if err := database.QueryRow(ctx, `SELECT count(*) FROM todo_appointments`).Scan(&count); err != nil || count != 0 {
		test.Fatalf("unrelated call adopted: %d %v", count, err)
	}
}

func TestWeeklyUpgradeRescheduledBooking(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	due := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	todo := appointments.PersonalTodo("Meeting", "", due)
	if err := database.CreateTodo(ctx, todo); err != nil {
		test.Fatal(err)
	}
	putLegacy(test, database, "weekly_review.review.2026-W42", json.RawMessage(`{"id":"2026-W42","state":"ready","meeting":{"state":"booked","todo_id":"`+todo.ID+`"}}`))
	previous := urgentcall.NewReviewCall("2026-W42", "Before rescheduling", "Review", due.Add(-time.Hour))
	if err := database.InsertUrgentCall(ctx, previous); err != nil {
		test.Fatal(err)
	}
	clock := meetingClock{Review: "2026-W42", At: due.Add(-time.Hour).Format(time.RFC3339), Call: wire.AppointmentCallReceipt(previous.ID), State: "ringing"}
	putLegacy(test, database, "weekly_review.meeting", clock)
	row := installedWeekly(test, database, true)
	state := savedState(test, database)
	raw, err := state.ReadArchive(row.Granted.Storage, "meeting", nil)
	var saved meetingClock
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Call != "" {
		test.Fatalf("old call id escaped: %s %v", raw, err)
	}
	var count int
	if err := database.QueryRow(ctx, `SELECT count(*) FROM appointment_call_receipts`).Scan(&count); err != nil || count != 0 {
		test.Fatalf("old occurrence suppressed the new booking: %d %v", count, err)
	}
}

func checkHistoryImport(t *testing.T, database *db.DB, imported int, omitted map[string]string) {
	t.Helper()
	var report struct {
		Imported int               `json:"imported"`
		Omitted  map[string]string `json:"omitted"`
	}
	checkWeekly(t, database.QueryRow(t.Context(), `SELECT value FROM extension_import_sources
		WHERE extension_key=$1 AND setting=$2`, WeeklyID, weeklyMarker+".history").Scan(&report))
	if report.Imported != imported || !maps.Equal(report.Omitted, omitted) {
		t.Fatalf("unexpected history report: %+v", report)
	}
}

func TestWeeklyUpgradeActiveHistoryAndPreviousWriter(t *testing.T) {
	database := freshReviewDatabase(t)
	ctx := t.Context()
	due := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	todo := appointments.PersonalTodo("Meeting", "", due)
	checkWeekly(t, database.CreateTodo(ctx, todo))
	putLegacy(t, database, "weekly_review.review.2026-W01", json.RawMessage(`{"id":"2026-W01","state":"ready","meeting":{"state":"booked","todo_id":"`+todo.ID+`"}}`))
	putLegacy(t, database, "weekly_review.review.2026-W02", assistantwire.WeeklyReview{
		ID: "2026-W02", State: "preparing", Problem: strings.Repeat("x", storage.DataMost/2)})
	// Even a previous clock must not let an inactive blob crowd out active work.
	putLegacy(t, database, "weekly_review.meeting", meetingClock{Review: "2026-W40", At: due.Format(time.RFC3339)})
	var key string
	checkWeekly(t, database.QueryRow(ctx, `INSERT INTO settings(key,value) VALUES('weekly_review.review.2026-W40',
		jsonb_build_object('id','2026-W40','state','ready','problem',repeat('x',$1))) RETURNING key`,
		storage.DataMost/2).Scan(&key))
	row := installedWeekly(t, database, true)
	state := savedState(t, database)
	if state.Entries["review.2026-W01"].Revision == "" || state.Entries["review.2026-W02"].Revision == "" {
		t.Fatal("active reviews lost to older clock priority")
	}
	owner := assistantwire.AppointmentInstallation{Extension: WeeklyID, StorageID: WeeklyID, InstalledAt: row.InstalledAt}
	before, err := database.Appointment(ctx, owner, "2026-W01")
	checkWeekly(t, err)
	if before.Binding == "" || before.DueAt == nil || !before.DueAt.Equal(due) {
		t.Fatalf("missing adoption: %+v", before)
	}
	// v0.17.0 changes only the personal reminder. Its revision can predate ours.
	_, err = database.TakeoverManagerWriterLease(ctx, "previous", time.Minute)
	checkWeekly(t, err)
	moved := due.Add(time.Hour)
	checkWeekly(t, database.QueryRow(ctx, `UPDATE todos SET due_at=$2,updated_at=$3 WHERE id=$1 RETURNING id`,
		todo.ID, moved, due.Add(-2*time.Hour)).Scan(&key))
	lease, err := database.TakeoverManagerWriterLease(ctx, "returning", time.Minute)
	checkWeekly(t, err)
	database.SetWriterLease(lease)
	installedWeekly(t, database, true)
	after, err := database.Appointment(ctx, owner, before.Ref)
	checkWeekly(t, err)
	if after.Binding != before.Binding || after.TodoID != todo.ID || after.DueAt == nil || !after.DueAt.Equal(moved) {
		t.Fatalf("lost previous writer's edit: %+v", after)
	}
	checkHistoryImport(t, database, 2, map[string]string{"2026-W40": "data_limit"})
}

func TestWeeklyUpgradeRejectsUnimportableActiveReview(t *testing.T) {
	for reason, value := range map[string]any{
		"data_limit":     assistantwire.WeeklyReview{ID: "2026-W42", State: "ready", Meeting: &assistantwire.WeeklyReviewMeeting{State: "booked"}, Problem: strings.Repeat("x", storage.DataMost)},
		"invalid_review": json.RawMessage(`{"id":"2026-W41","state":"ready","meeting":{"state":"booked"}}`),
		"index_limit":    assistantwire.WeeklyReview{ID: "2026-W42", State: "preparing", Title: strings.Repeat("x", storage.ValueMost)},
	} {
		t.Run(reason, func(t *testing.T) {
			database := reviewDatabase(t)
			putLegacy(t, database, "weekly_review.review.2026-W43", json.RawMessage(`{"id":"2026-W43","state":"ready"}`))
			putLegacy(t, database, "weekly_review.review.2026-W42", value)
			slot := loadWeekly(t, database).SnapshotExact(WeeklyID)
			if slot.Record.Enabled || !strings.Contains(slot.Problem, "2026-W42") || !strings.Contains(slot.Problem, reason) {
				t.Fatalf("active omission did not block activation: %q", slot.Problem)
			}
			var intact bool
			checkWeekly(t, database.QueryRow(t.Context(), `SELECT count(*)=2 AND NOT EXISTS(SELECT FROM settings WHERE key=$1)
				FROM settings WHERE starts_with(key,'weekly_review.review.')`, weeklyMarker).Scan(&intact))
			if !intact {
				t.Fatal("failed import retired the originals or sealed the migration")
			}
		})
	}
}
