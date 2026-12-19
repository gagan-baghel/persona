package extmgr

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/meetings"
	"github.com/nwverse/persona/server/internal/meetingwire"
)

// weeklyProvider is a ready provider whose calendar has one weekly series of two meetings.
type weeklyProvider struct{ start time.Time }

func (p *weeklyProvider) ID() meetingwire.MeetingProviderID { return "fake" }
func (p *weeklyProvider) Binding() meetingwire.Binding {
	return meetingwire.Binding{State: meetingwire.BindingReady, Account: "acct-1", Gen: 1}
}
func (p *weeklyProvider) occs() []meetingwire.Occurrence {
	week := 7 * 24 * time.Hour
	return []meetingwire.Occurrence{
		{Event: "ev_w1", Series: "ser_w", Title: "SECRET_WEEKLY", Start: p.start, End: p.start.Add(time.Hour), Meeting: "555444333", Display: "555 444 333"},
		{Event: "ev_w2", Series: "ser_w", Title: "SECRET_WEEKLY", Start: p.start.Add(week), End: p.start.Add(week + time.Hour), Meeting: "555444333", Display: "555 444 333"},
	}
}
func (p *weeklyProvider) Calendar(context.Context, string, time.Time, time.Time) (meetingwire.CalendarRead, error) {
	return meetingwire.CalendarRead{Access: meetingwire.MeetingCalendarAccessReady, Occurrences: p.occs()}, nil
}
func (p *weeklyProvider) Event(_ context.Context, _ string, id meetingwire.MeetingEventID) (meetingwire.Occurrence, meetingwire.EventState, error) {
	for _, o := range p.occs() {
		if o.Event == id {
			return o, meetingwire.EventFound, nil
		}
	}
	return meetingwire.Occurrence{}, meetingwire.EventGone, nil
}
func (p *weeklyProvider) Series(context.Context, string, meetingwire.MeetingSeriesID, time.Time, time.Time) ([]meetingwire.Occurrence, error) {
	return p.occs(), nil
}
func (p *weeklyProvider) AskCalendarGrant(context.Context) (string, error) { return "", nil }
func (p *weeklyProvider) ParseMeeting(in string) (string, string, bool) {
	return "555444333", "555 444 333", strings.Contains(in, "555444333")
}
func (p *weeklyProvider) CheckPasscode(string) error { return nil }
func (p *weeklyProvider) Join(_ context.Context, o meetingwire.JoinOrder) (meetingwire.MeetingJoin, error) {
	return meetingwire.MeetingJoin{Provider: "fake", JoinID: o.JoinID, State: meetingwire.MeetingJoinStateJoined}, nil
}
func (p *weeklyProvider) JoinStatus(context.Context, meetingwire.MeetingJoinID) (meetingwire.MeetingJoin, bool) {
	return meetingwire.MeetingJoin{}, false
}
func (p *weeklyProvider) StopJoin(context.Context, meetingwire.MeetingJoinID) bool { return true }
func (p *weeklyProvider) Holds(context.Context, meetingwire.MeetingJoinID) meetingwire.HoldState {
	return meetingwire.HoldNone
}
func (p *weeklyProvider) TellOwner(context.Context, string, string, string) error { return nil }

// In Postgres: a chat series that takes over the owner's once booking audits replaced: 1; a new passcode audits
// passcode: "changed", the same one again nothing; no audit row holds a passcode, a title or a meeting number.
func TestMeetingToolsAuditWhatTheyReplacedAndChangedInPostgres(t *testing.T) {
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	w := newBotWorld(t)
	w.pair(t)
	ctx := t.Context()
	url, cleanup, err := dbtest.Own(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	pg, err := db.Open(ctx, url, db.ManagerSet, db.WithLogf(t.Logf))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pg.Close)
	w.h.store = pg
	installFakeMeetingService(w.h).provider = &weeklyProvider{start: time.Now().Add(26 * time.Hour).Truncate(time.Second)}
	if _, err := w.h.meetings().Book(ctx, meetings.OwnerBooking(meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "ev_w1", Passcode: "OWNER_SECRET_1111"})); err != nil {
		t.Fatal(err)
	}
	var rows []db.ExtensionAudit
	book := func(args, status string) map[string]any {
		t.Helper()
		if res, handled := w.h.CallTool(ctx, "mac", "sess-1", meetings.ToolBook, json.RawMessage(args), true); !handled || res.IsError || !strings.Contains(res.Content[0].Text, `"status":"`+status+`"`) {
			t.Fatalf("%s = %+v; want %s", args, res, status)
		}
		var detail map[string]any
		if rows, err = pg.ExtensionAudits(ctx, "", 50); err != nil || len(rows) == 0 || json.Unmarshal(rows[0].Detail, &detail) != nil {
			t.Fatalf("audits = %+v, %v", rows, err)
		}
		return detail
	}
	if d := book(`{"title":"SECRET_WEEKLY","repeat":"series"}`, "booked"); d["replaced"] != float64(1) {
		t.Fatalf("series audit = %v; want replaced: 1", d)
	}
	if d := book(`{"title":"SECRET_WEEKLY","repeat":"series","passcode":"NEW_SECRET_9999"}`, "passcode_changed"); d["passcode"] != "changed" || len(rows) != 2 {
		t.Fatalf("passcode audit = %v of %d rows; want passcode: changed, a second row", d, len(rows))
	}
	if book(`{"title":"SECRET_WEEKLY","repeat":"series","passcode":"NEW_SECRET_9999"}`, "already_booked"); len(rows) != 2 {
		t.Fatalf("the same passcode again wrote an audit: %d rows", len(rows))
	}
	for _, row := range rows {
		blob := row.Action + " " + row.Actor + " " + string(row.Detail)
		for _, secret := range []string{"OWNER_SECRET_1111", "NEW_SECRET_9999", "SECRET_WEEKLY", "555444333"} {
			if strings.Contains(blob, secret) {
				t.Errorf("audit %s holds %q", blob, secret)
			}
		}
	}
}
