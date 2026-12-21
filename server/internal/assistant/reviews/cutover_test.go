package reviews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/appointments"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestWeeklyCutoverCompetingWriters(test *testing.T) {
	ctx := test.Context()
	first := reviewDatabase(test)
	second, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
	if err != nil {
		test.Fatal(err)
	}
	defer second.Close()
	lease := first.WriterLease()
	if other, err := second.AcquireManagerWriterLease(ctx, "next", time.Minute); err != nil || other != nil {
		test.Fatalf("second writer admitted before drain: %v, %v", other, err)
	}
	putLegacy(test, first, "assistant", json.RawMessage(`{"weekly_review":`+custom+`}`))
	if err := first.ReleaseManagerWriterLease(ctx, lease); err != nil {
		test.Fatal(err)
	}
	next, err := second.AcquireManagerWriterLease(ctx, "next", time.Minute)
	if err != nil || next == nil || next.Epoch <= lease.Epoch {
		test.Fatalf("new lease: %v, %v", next, err)
	}
	second.SetWriterLease(next)
	stale, current := weeklyRegistry(test, first), weeklyRegistry(test, second)
	finished := make(chan error, 1)
	go func() { finished <- stale.Load(ctx) }()
	if err := current.Load(ctx); err != nil {
		test.Fatal(err)
	}
	if err := <-finished; err != nil {
		test.Fatal(err)
	}
	old, live := stale.SnapshotExact(WeeklyID), current.SnapshotExact(WeeklyID)
	if old.Record.Enabled || old.Problem == "" || !live.Record.Enabled || live.Problem != "" {
		test.Fatalf("competing activation: stale=%v/%q, live=%v/%q", old.Record.Enabled, old.Problem, live.Record.Enabled, live.Problem)
	}
	state := savedState(test, second)
	raw, err := state.ReadArchive(live.Record.Granted.Storage, "settings", nil)
	var settings assistantwire.WeeklyReviewSettings
	if err != nil || json.Unmarshal(raw, &settings) != nil || settings.Time != "14:30" {
		test.Fatalf("last admitted write missing: %s, %v", raw, err)
	}
}

func TestWeeklyReviewArchiveWorksWithoutAnyModules(test *testing.T) {
	database := reviewDatabase(test)
	client := &weeklyClient{mux: http.NewServeMux()}
	BindWeekly(func() WeeklyCompat { return WeeklyCompat{} }, func(pattern string, fn http.HandlerFunc) { client.mux.HandleFunc(pattern, fn) }, func() platform.Store { return database })
	var list assistantwire.WeeklyReviewList
	if json.Unmarshal(client.send(test, "GET", collection, "", "answer", 200), &list) != nil || list.Reviews == nil || len(list.Reviews) != 0 {
		test.Fatal("empty archive must be a list")
	}
	review := assistantwire.WeeklyReview{ID: "2026-W40", State: "ready", Pages: []assistantwire.WeeklyReviewPage{{Title: "Saved"}}, Meeting: &assistantwire.WeeklyReviewMeeting{State: "offered"}}
	putLegacy(test, database, "weekly_review.review.2026-W40", review)
	for _, migrated := range []bool{false, true} {
		if migrated {
			installedWeekly(test, database, true)
			putLegacy(test, database, "weekly_review.review.2026-W40", json.RawMessage(`null`))
		}
		client.rejectForeignRead(test)
		var saved assistantwire.WeeklyReview
		if err := json.Unmarshal(client.send(test, "GET", detail, "", "answer", 200), &saved); err != nil || saved.ID != review.ID || len(saved.Pages) != 1 || saved.Pages[0].Title != "Saved" || saved.Meeting != nil {
			test.Fatalf("archive after migration=%v: %+v, %v", migrated, saved, err)
		}
		client.send(test, "POST", collection, "", "full", 405)
		client.send(test, "GET", weeklySettingsPath, "", "full", 404)
	}
}

type cutoverPhone struct {
	replayPhone
	rings atomic.Int32
}

func (phone *cutoverPhone) Ringer() urgentcall.CallRinger              { return phone }
func (*cutoverPhone) NorthStarNoted()                                  {}
func (*cutoverPhone) Event(context.Context, map[string]any)            {}
func (*cutoverPhone) WorkEvent(string, string, string, map[string]any) {}
func (phone *cutoverPhone) CallRing(context.Context, assistantwire.CallRing) (assistantwire.CallRingResult, error) {
	phone.rings.Add(1)
	return assistantwire.CallRingResult{Devices: 1}, nil
}

type cutoverHost struct {
	appointments.Host
	phone           *cutoverPhone
	zone            *time.Location
	reads           atomic.Int32
	reading, resume chan struct{}
}

func (host *cutoverHost) Calls() *urgentcall.Component { return urgentcall.New(host.phone) }
func (*cutoverHost) StartConversation(context.Context, assistantwire.WeeklyReviewID, string, string, time.Time) (string, string) {
	return "assistant", "meeting"
}

func (host *cutoverHost) request(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if method == assistantwire.AssistantExtensionReadMethod.Name {
		var read assistantwire.AssistantExtensionRead
		var query wire.ActivityReadParams
		if json.Unmarshal(params, &read) != nil || read.Method != assistantwire.MethodActivityRead || json.Unmarshal(read.Params, &query) != nil || query.Selector != wire.ActivityReadParamsOwnerActivity {
			return nil, errors.New("unexpected activity request")
		}
		if query.To.Sub(query.From) <= 7*24*time.Hour && host.reads.Add(1) == 1 {
			close(host.reading)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-host.resume:
			}
		}
		return json.Marshal(wire.ActivityReadResult{Selector: wire.ActivityReadResultSelector(query.Selector), Hours: []wire.ActivityHour{{Date: query.From.Format(time.DateOnly), Hour: 12, Count: 1}}})
	}
	value, err := appointments.Request(ctx, method, params, host, host.phone.database, "", host.zone, "en")
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func TestWeeklyCutoverDueRestartAndManualCollision(test *testing.T) {
	test.Run("resume preparing", func(test *testing.T) {
		checkDueCutover(test, assistantwire.WeeklyReviewStatePreparing, 7)
	})
	test.Run("schedule next version", func(test *testing.T) {
		checkDueCutover(test, assistantwire.WeeklyReviewStateReady, 6)
	})
}

func checkDueCutover(test *testing.T, previousState assistantwire.WeeklyReviewState, previousVersion int) {
	database := reviewDatabase(test)
	zone := time.UTC
	if hour := time.Now().UTC().Hour(); hour < 2 || hour == 23 {
		var err error
		zone, err = time.LoadLocation("Etc/GMT-6")
		if err != nil {
			test.Fatal(err)
		}
	}
	due := time.Now().In(zone).Truncate(time.Minute).Add(-time.Minute)
	year, week := due.ISOWeek()
	id := assistantwire.WeeklyReviewID(fmt.Sprintf("%04d-W%02d", year, week))
	todo := appointments.PersonalTodo("Meeting", "", due)
	if err := database.CreateTodo(test.Context(), todo); err != nil {
		test.Fatal(err)
	}
	preferences := assistantwire.WeeklyReviewSettings{Enabled: true, Weekday: (int(due.Weekday())+6)%7 + 1, Time: due.Format("15:04"), Call: "ring", Sources: assistantwire.WeeklyReviewSettingsSources{Assistant: true}}
	putLegacy(test, database, "assistant", struct {
		Review assistantwire.WeeklyReviewSettings `json:"weekly_review"`
	}{preferences})
	putLegacy(test, database, weeklyReviewKeys+"review."+id.String(), assistantwire.WeeklyReview{
		ID: id, State: previousState, Version: previousVersion, Title: "Previous review", UpdatedAt: due.Add(-time.Hour).Format(time.RFC3339),
		From: due.AddDate(0, 0, -6).Format(time.RFC3339), To: due.Format(time.RFC3339),
		Meeting: &assistantwire.WeeklyReviewMeeting{State: "booked", TodoID: wireids.TodoID(todo.ID), At: due.Format(time.RFC3339), Minutes: 30},
	})
	host := &cutoverHost{phone: &cutoverPhone{replayPhone: replayPhone{database: database}}, zone: zone, reading: make(chan struct{}), resume: make(chan struct{})}
	for _, phase := range []string{"cutover", "restart"} {
		if phase == "restart" {
			previous := database.WriterLease()
			if err := database.ReleaseManagerWriterLease(test.Context(), previous); err != nil {
				test.Fatal(err)
			}
			lease, err := database.AcquireManagerWriterLease(test.Context(), "restart", time.Minute)
			if err != nil || lease == nil || lease.Epoch <= previous.Epoch {
				test.Fatalf("restart lease: %v, %v", lease, err)
			}
			database.SetWriterLease(lease)
		}
		if !test.Run(phase, func(test *testing.T) {
			client := startWeeklyWith(test, database, zone, host.request)
			client.checkAlias(test, true)
			if phase == "cutover" {
				select {
				case <-host.reading:
				case <-time.After(10 * time.Second):
					test.Fatal("preparing review did not resume")
				}
				var started assistantwire.WeeklyReview
				if err := json.Unmarshal(client.send(test, "POST", collection, "", "full", 202), &started); err != nil || started.ID != id || started.Version != 7 || started.State != "preparing" || started.Meeting == nil {
					test.Fatalf("manual run did not coalesce: %+v, %v", started, err)
				}
				close(host.resume)
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				var review assistantwire.WeeklyReview
				if err := json.Unmarshal(client.send(test, "GET", collection+"/"+id.String(), "", "answer", 200), &review); err != nil {
					test.Fatal(err)
				}
				if review.State == "ready" && review.Version == 7 && review.Meeting != nil && review.Meeting.State == "booked" && review.Meeting.Call == "ringing" {
					break
				}
				if time.Now().After(deadline) {
					test.Fatalf("review=%s v%d meeting=%+v rings=%d reads=%d", review.State, review.Version, review.Meeting, host.phone.rings.Load(), host.reads.Load())
				}
				<-time.After(25 * time.Millisecond)
			}
		}) {
			return
		}
	}
	var receipts, bookings int
	if err := database.QueryRow(test.Context(), `SELECT (SELECT count(*) FROM appointment_call_receipts), (SELECT count(*) FROM todo_appointments)`).Scan(&receipts, &bookings); err != nil || receipts != 1 || bookings != 1 || host.phone.rings.Load() != 1 || host.reads.Load() != 1 {
		test.Fatalf("receipts=%d bookings=%d rings=%d reads=%d: %v", receipts, bookings, host.phone.rings.Load(), host.reads.Load(), err)
	}
	state := savedState(test, database)
	if _, ok := state.Entries["schedule"]; !ok {
		test.Fatal("due schedule was not consumed")
	}
}
