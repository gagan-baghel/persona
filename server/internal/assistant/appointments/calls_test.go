package appointments

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/todo/statestore"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMain(main *testing.M) { os.Exit(dbtest.Main(main)) }

type testPhone struct {
	urgentcall.Host
	database *db.DB
	rings    atomic.Int32
	onRing   func(context.Context, assistantwire.CallRing) assistantwire.CallRingResult
}

func (phone *testPhone) Store() platform.Store                      { return phone.database }
func (phone *testPhone) Ringer() urgentcall.CallRinger              { return phone }
func (*testPhone) NorthStarNoted()                                  {}
func (*testPhone) Event(context.Context, map[string]any)            {}
func (*testPhone) WorkEvent(string, string, string, map[string]any) {}
func (phone *testPhone) CallRing(ctx context.Context, ring assistantwire.CallRing) (assistantwire.CallRingResult, error) {
	phone.rings.Add(1)
	return phone.onRing(ctx, ring), nil
}

type callHost struct {
	Host
	phone  *testPhone
	starts atomic.Int32
}

func (host *callHost) Calls() *urgentcall.Component { return urgentcall.New(host.phone) }
func (host *callHost) StartConversation(_ context.Context, review assistantwire.WeeklyReviewID, _, _ string, _ time.Time) (string, string) {
	host.starts.Add(1)
	return "assistant", "conversation-" + string(review)
}
func (host *callHost) Ask(ctx context.Context, summary string, raw json.RawMessage) (string, error) {
	now := time.Now().UTC()
	card := proto.Interaction{ID: CardPrefix + rand.Text(), Summary: summary, ToolInput: raw, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	return card.ID, host.phone.database.InsertInteraction(ctx, card)
}

func callDatabase(t *testing.T) *db.DB {
	t.Helper()
	url := os.Getenv(dbtest.Env)
	if url == "" {
		t.Skip(dbtest.Env + " not set")
	}
	database, err := db.Open(t.Context(), url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	database.UseTodoState(statestore.Machine{})
	if err := database.TruncateForTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	return database
}

func approvedOccurrence(t *testing.T, database *db.DB, ctx context.Context, ref wire.AppointmentRef, due time.Time) wire.AppointmentOccurrence {
	t.Helper()
	owner, _ := assistantwire.AppointmentCaller(ctx)
	row := PersonalTodo("Planning meeting", "", due)
	row.Appointment = &db.TodoAppointment{Owner: owner, Ref: ref, Binding: wire.AppointmentBinding(rand.Text()), Approval: wire.AppointmentApprovalID(CardPrefix + rand.Text())}
	if err := database.CreateTodo(ctx, row); err != nil {
		t.Fatal(err)
	}
	return wire.AppointmentOccurrence{ExternalRef: ref, Binding: row.Appointment.Binding, ExpectedDueAt: due}
}

func callRequest(ctx context.Context, host *callHost, method string, request any) (any, error) {
	return requestWithHost(ctx, host, host.phone.database, method, request)
}

func requestWithHost(ctx context.Context, host Host, store Store, method string, request any) (any, error) {
	raw, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	result, err := Request(ctx, method, raw, host, store, "", time.UTC, "en")
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return result, wire.ValidateResult(method, encoded)
}

func TestAppointmentCallsPostgres(t *testing.T) {
	database := callDatabase(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: now.Add(-time.Hour)}
	var disabled atomic.Bool
	enabled := func() bool { return !disabled.Load() }
	ctx := assistantwire.WithAppointmentCaller(t.Context(), owner, enabled)
	phone := &testPhone{database: database}
	host := &callHost{phone: phone}
	due := now.Add(-time.Minute)
	request := wire.AppointmentRingParams{Mode: wire.AppointmentRingModeAutomatic, Brief: strings.Repeat("é", 16000), Occurrence: approvedOccurrence(t, database, ctx, "visit-opaque", due)}
	request.Occurrence.NavigationRef = "2026-W49"
	ring := func(input wire.AppointmentRingParams) wire.AppointmentRingResult {
		t.Helper()
		result, err := callRequest(ctx, host, "appointments.ring", input)
		if err != nil {
			t.Fatal(err)
		}
		return result.(wire.AppointmentRingResult)
	}
	fail := func(caller context.Context, method string, input any, want error) {
		t.Helper()
		if _, err := callRequest(caller, host, method, input); !errors.Is(err, want) {
			t.Fatalf("%s: got %v, want %v", method, err, want)
		}
	}
	for index, at := range []time.Time{now.Add(time.Hour), now.Add(-10 * time.Minute)} {
		bad := request
		bad.Occurrence = approvedOccurrence(t, database, ctx, []wire.AppointmentRef{"2026-W01", "2026-W02"}[index], at)
		fail(ctx, "appointments.ring", bad, changed)
	}
	bad := request
	bad.Brief += "x"
	fail(ctx, "appointments.ring", bad, invalid)
	bad = request
	bad.Occurrence.ExpectedDueAt = now
	fail(ctx, "appointments.ring", bad, changed)
	bad = request
	bad.ApprovalID = "bypass"
	fail(ctx, "appointments.ring", bad, invalid)
	caller, cancel := context.WithCancel(ctx)
	defer cancel()
	var id string
	phone.onRing = func(delivery context.Context, event assistantwire.CallRing) assistantwire.CallRingResult {
		id = event.ID.String()
		disabled.Store(true)
		cancel()
		if delivery.Err() != nil || event.Kind != "" || event.Title != "Planning meeting" || event.ConversationID != "" {
			t.Fatalf("wrong extension ring: %+v, %v", event, delivery.Err())
		}
		return assistantwire.CallRingResult{Devices: 1}
	}
	accepted, err := callRequest(caller, host, "appointments.ring", request)
	if err != nil {
		t.Fatal(err)
	}
	first := accepted.(wire.AppointmentRingResult)
	if first.Outcome != wire.AppointmentRingOutcomeAccepted || first.Receipt == "" || string(first.Receipt) == id {
		t.Fatal(first)
	}
	status := wire.AppointmentStatusParams{Occurrence: request.Occurrence, Receipt: first.Receipt}
	for _, principal := range []assistantwire.AppointmentInstallation{owner, {StorageID: "foreign", Extension: owner.Extension, InstalledAt: owner.InstalledAt}, {StorageID: owner.StorageID, Extension: owner.Extension, InstalledAt: now}} {
		stranger := assistantwire.WithAppointmentCaller(t.Context(), principal, func() bool { return principal != owner })
		fail(stranger, "appointments.ring", request, denied)
		fail(stranger, "appointments.status", status, denied)
	}
	disabled.Store(false)
	read := func(params wire.AppointmentStatusParams) wire.AppointmentCallStatus {
		t.Helper()
		result, err := callRequest(ctx, host, "appointments.status", params)
		if err != nil {
			t.Fatal(err)
		}
		return result.(wire.AppointmentCallStatus)
	}
	if got := read(status); !got.Found || got.State != wire.AppointmentCallStateRinging {
		t.Fatal(got)
	}
	other := request
	other.Occurrence = approvedOccurrence(t, database, ctx, "2026-W48", due)
	if got := read(wire.AppointmentStatusParams{Occurrence: other.Occurrence, Receipt: first.Receipt}); got.Found || got.State != "" {
		t.Fatal(got)
	}
	if got := ring(other); got.Outcome != wire.AppointmentRingOutcomeBusy {
		t.Fatal(got)
	}
	call, ok, err := database.UrgentCall(ctx, id)
	if err != nil || !ok || call.Why != urgentcall.WhyAppointment || call.Matter != "appointment:sample:"+string(request.Occurrence.Binding) || urgentcall.CountedMatters([]db.UrgentCall{call}) != 0 {
		t.Fatal(call, err)
	}
	for _, state := range []struct {
		stored string
		want   wire.AppointmentCallState
	}{{urgentcall.CallAnswered, wire.AppointmentCallStateAnswered}, {urgentcall.CallEnded, wire.AppointmentCallStateEnded}, {urgentcall.CallDeclined, wire.AppointmentCallStateMissed}} {
		call.State = state.stored
		if ok, err := database.UpdateUrgentCall(ctx, call); err != nil || !ok {
			t.Fatal(err)
		}
		call.Version++
		if got := read(status); !got.Found || got.State != state.want {
			t.Fatal(got)
		}
	}
	reopened, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	phone.database = reopened
	if ring(request) != first || ring(other).Outcome != wire.AppointmentRingOutcomeBusy || phone.rings.Load() != 1 {
		t.Fatal("replayed an accepted occurrence")
	}
	manual := request
	manual.Mode = wire.AppointmentRingModeManual
	pending := ring(manual)
	if pending.Outcome != wire.AppointmentRingOutcomePending || pending.ApprovalID == "" || phone.rings.Load() != 1 {
		t.Fatal(pending)
	}
	manual.ApprovalID = pending.ApprovalID
	if got := ring(manual); got != pending {
		t.Fatal(got)
	}
	allow := true
	if err := database.FinishInteraction(ctx, string(manual.ApprovalID), "resolved", &proto.Resolution{Allow: &allow}); err != nil {
		t.Fatal(err)
	}
	forged := manual
	forged.Brief = "different"
	fail(ctx, "appointments.ring", forged, denied)
	phone.onRing = func(context.Context, assistantwire.CallRing) assistantwire.CallRingResult {
		return assistantwire.CallRingResult{}
	}
	retry := ring(manual)
	if retry.Outcome != wire.AppointmentRingOutcomeNoDevice || retry.Receipt == first.Receipt || ring(manual) != retry || ring(request) != first || phone.rings.Load() != 2 || host.starts.Load() != 0 {
		t.Fatalf("manual receipt or conversation reuse: %+v, rings %d, starts %d", retry, phone.rings.Load(), host.starts.Load())
	}
	if got := read(wire.AppointmentStatusParams{Occurrence: request.Occurrence, Receipt: retry.Receipt}); !got.Found || got.State != wire.AppointmentCallStateMissed {
		t.Fatalf("no-device receipt: %+v", got)
	}
	settings := urgentcall.DefaultCallSettings()
	settings.Quiet = &urgentcall.Quiet{Start: now.Add(-time.Hour).Format("15:04"), End: now.Add(time.Hour).Format("15:04")}
	if err := database.PutSetting(ctx, urgentcall.SettingsKey, settings); err != nil {
		t.Fatal(err)
	}
	other.Occurrence = approvedOccurrence(t, database, ctx, "2026-W47", due)
	if got := ring(other); got.Outcome != wire.AppointmentRingOutcomeQuiet || phone.rings.Load() != 2 {
		t.Fatal(got)
	}
}

func TestAppointmentCallWindowsAndOwnerEdits(t *testing.T) {
	database := callDatabase(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "weekly-review", StorageID: "weekly-review", InstalledAt: now.Add(-time.Hour)}
	ctx := scopedCaller(t, database, owner, "appointments.call")
	request := wire.AppointmentRingParams{Mode: wire.AppointmentRingModeAutomatic, Brief: "Brief",
		Occurrence: approvedOccurrence(t, database, ctx, "2026-W52", now.Add(-time.Minute))}
	var callID string
	phone := &testPhone{database: database, onRing: func(_ context.Context, event assistantwire.CallRing) assistantwire.CallRingResult {
		if event.Kind != assistantwire.UrgentCallKindReview || event.ConversationID != "conversation-2026-W52" {
			t.Fatalf("incompatible weekly ring: %+v", event)
		}
		callID = event.ID.String()
		return assistantwire.CallRingResult{Devices: 1}
	}}
	host := &callHost{phone: phone}
	result, err := callRequest(ctx, host, "appointments.ring", request)
	if err != nil {
		t.Fatal(err)
	}
	status := wire.AppointmentStatusParams{Occurrence: request.Occurrence, Receipt: result.(wire.AppointmentRingResult).Receipt}
	row, err := database.Appointment(ctx, owner, request.Occurrence.ExternalRef)
	if err != nil {
		t.Fatal(err)
	}
	first, found, err := database.UrgentCall(ctx, callID)
	if err != nil || !found || first.RangAt == nil || first.Conversation == "" {
		t.Fatalf("missing admitted call: %+v, %v", first, err)
	}
	rollback := errors.New("discard simulated admission")
	for _, check := range []struct {
		at    time.Time
		busy  bool
		reuse bool
	}{
		{first.RangAt.Add(15*time.Minute - time.Second), true, false},
		{first.RangAt.Add(15 * time.Minute), false, true},
		{first.CreatedAt.Add(14 * 24 * time.Hour), false, true},
		{first.CreatedAt.Add(14*24*time.Hour + time.Second), false, false},
	} {
		err := database.Transaction(ctx, func(tx pgx.Tx) error {
			call, err := admit(ctx, tx, row, callOrigin(ctx, row, ""), check.at)
			if err != nil {
				return err
			}
			if (call.ID == "") != check.busy || (call.Conversation == first.Conversation) != check.reuse {
				t.Errorf("unexpected admission at %v: %+v", check.at, call)
			}
			return rollback
		})
		if !errors.Is(err, rollback) {
			t.Fatal(err)
		}
	}
	refuse := func() {
		t.Helper()
		if _, err := callRequest(ctx, host, "appointments.ring", request); !errors.Is(err, changed) {
			t.Fatalf("old ring replay after edit: %v", err)
		}
		if _, err := callRequest(ctx, host, "appointments.status", status); !errors.Is(err, changed) {
			t.Fatalf("old receipt after edit: %v", err)
		}
	}
	moved := now.Add(-2 * time.Minute)
	if _, err := database.EditTodo(ctx, row.TodoID, db.TodoEdit{SetDue: true, DueAt: &moved}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	refuse()
	request.Occurrence.ExpectedDueAt, status.Occurrence.ExpectedDueAt = moved, moved
	if got, err := callRequest(ctx, host, "appointments.status", status); err != nil || got != (wire.AppointmentCallStatus{}) {
		t.Fatalf("old receipt visible in a different occurrence: %+v, %v", got, err)
	}
	done := true
	if _, err := database.EditTodo(ctx, row.TodoID, db.TodoEdit{Done: &done}, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	refuse()
	if err := database.DeleteTodo(ctx, row.TodoID); err != nil {
		t.Fatal(err)
	}
	refuse()
	if phone.rings.Load() != 1 {
		t.Fatal("editing a booking retriggered its previous call")
	}
}

func TestAppointmentCrashAfterAcceptance(t *testing.T) {
	database := callDatabase(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: now.Add(-time.Hour)}
	ctx := assistantwire.WithAppointmentCaller(t.Context(), owner, func() bool { return true })
	request := wire.AppointmentRingParams{Mode: wire.AppointmentRingModeAutomatic, Brief: "Brief",
		Occurrence: approvedOccurrence(t, database, ctx, "2026-W51", now.Add(-time.Minute))}
	interrupted := errors.New("lost acknowledgement")
	phone := &testPhone{database: database, onRing: func(context.Context, assistantwire.CallRing) assistantwire.CallRingResult {
		panic(interrupted)
	}}
	func() {
		defer func() {
			if recovered := recover(); recovered != interrupted {
				t.Fatalf("expected interruption at delivery, got %v", recovered)
			}
		}()
		_, _ = callRequest(ctx, &callHost{phone: phone}, "appointments.ring", request)
	}()
	reopened, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restarted := &callHost{phone: &testPhone{database: reopened}}
	result, err := callRequest(ctx, restarted, "appointments.ring", request)
	if err != nil {
		t.Fatal(err)
	}
	replay := result.(wire.AppointmentRingResult)
	if replay.Outcome != wire.AppointmentRingOutcomeAccepted || replay.Receipt == "" || restarted.starts.Load() != 0 || restarted.phone.rings.Load() != 0 {
		t.Fatalf("retried an ambiguous call: %+v", replay)
	}
	status := wire.AppointmentStatusParams{Occurrence: request.Occurrence, Receipt: replay.Receipt}
	if got, err := callRequest(ctx, restarted, "appointments.status", status); err != nil || got != (wire.AppointmentCallStatus{Found: true, State: wire.AppointmentCallStateRinging}) {
		t.Fatalf("receipt does not identify the admitted call: %+v, %v", got, err)
	}
}

func TestAppointmentCallLockFenceAndConcurrentReplay(t *testing.T) {
	database := callDatabase(t)
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: time.Now().UTC().Truncate(time.Microsecond)}
	ctx := assistantwire.WithAppointmentCaller(t.Context(), owner, func() bool { return true })
	target := approvedOccurrence(t, database, ctx, "2026-W50", owner.InstalledAt.Add(-time.Minute))
	request := wire.AppointmentRingParams{Occurrence: target, Mode: wire.AppointmentRingModeAutomatic, Brief: "Brief"}
	phone := &testPhone{database: database, onRing: func(context.Context, assistantwire.CallRing) assistantwire.CallRingResult {
		return assistantwire.CallRingResult{Devices: 1}
	}}
	host := &callHost{phone: phone}
	testFence := func(method string, input any) {
		t.Helper()
		var retired atomic.Bool
		stale := assistantwire.WithAppointmentCaller(ctx, owner, func() bool { return !retired.Load() })
		result := make(chan error, 1)
		err := database.Transaction(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT id FROM todos WHERE id = (SELECT todo_id FROM todo_appointments WHERE binding = $1) FOR UPDATE`, target.Binding); err != nil {
				return err
			}
			go func() { _, err := callRequest(stale, host, method, input); result <- err }()
			wait, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			for {
				var blocked bool
				if err := database.QueryRow(wait, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database()
					AND $1::int = ANY(pg_blocking_pids(pid)))`, tx.Conn().PgConn().PID()).Scan(&blocked); err != nil {
					return err
				}
				if blocked {
					retired.Store(true)
					return nil
				}
				select {
				case <-tick.C:
				case <-wait.Done():
					return wait.Err()
				case err := <-result:
					return errors.Join(errors.New("did not wait for the appointment lock"), err)
				}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := <-result; !errors.Is(err, denied) {
			t.Fatalf("%s after retirement: %v", method, err)
		}
	}
	testFence("appointments.ring", request)
	if phone.rings.Load() != 0 {
		t.Fatal("retired runtime rang")
	}
	type reply struct {
		result any
		err    error
	}
	results := make(chan reply, 8)
	for range cap(results) {
		go func() {
			result, err := callRequest(ctx, host, "appointments.ring", request)
			results <- reply{result, err}
		}()
	}
	var receipt wire.AppointmentCallReceipt
	for range cap(results) {
		answer := <-results
		if answer.err != nil {
			t.Fatal(answer.err)
		}
		next := answer.result.(wire.AppointmentRingResult)
		if next.Outcome != wire.AppointmentRingOutcomeAccepted || next.Receipt == "" || receipt != "" && next.Receipt != receipt {
			t.Fatal(next)
		}
		receipt = next.Receipt
	}
	if phone.rings.Load() != 1 || host.starts.Load() != 0 {
		t.Fatal("automatic occurrence delivered twice or opened a review conversation")
	}
	testFence("appointments.status", wire.AppointmentStatusParams{Occurrence: target, Receipt: receipt})
}
