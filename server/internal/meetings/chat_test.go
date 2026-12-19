package meetings

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/meetingwire"
)

// The assistant's chat tools (chat.go), driven as the model calls them, over the fake provider and clock.

// chat calls chat tool name with args (JSON) for the owner, whose time zone is UTC.
func (r *rig) chat(t *testing.T, name, args string) chatAnswer {
	t.Helper()
	return r.chatIn(t, time.UTC, name, args)
}

func (r *rig) chatIn(t *testing.T, loc *time.Location, name, args string) chatAnswer {
	t.Helper()
	out, refused := r.svc.Tool(i18n.With(context.Background(), i18n.En), name, json.RawMessage(args), loc)
	var a chatAnswer
	if err := json.Unmarshal(out, &a); err != nil {
		t.Fatalf("%s(%s) answered %s: %v", name, args, out, err)
	}
	if refused != (a.Status == chatRefused) {
		t.Fatalf("%s(%s): refused %v with status %s", name, args, refused, a.Status)
	}
	return a
}

func stamp(t time.Time) string { return t.Format(time.RFC3339) }

func TestChatBookAsksWhichMeetingWhenTwoMatch(t *testing.T) {
	r := newRig(t)
	at := base.Add(26*time.Hour + 30*time.Minute) // tomorrow 10:30
	r.setCalendar(occ("a_0", "", "Budget review", at, time.Hour, "111111111"),
		occ("b_0", "", "Hiring sync", at, 30*time.Minute, "222222222"),
		occ("c_0", "", "Budget review", at.Add(2*time.Hour), time.Hour, "333333333"))

	a := r.chat(t, ToolBook, `{"start":"`+stamp(at)+`"}`)
	if a.Status != chatAmbiguous || len(a.Candidates) != 2 || a.Candidates[0].EventID != "a_0" || a.Candidates[1].EventID != "b_0" {
		t.Fatalf("two meetings at 10:30 = %+v; want both as candidates", a)
	}
	if list := r.bookings(t); len(list) != 0 {
		t.Fatalf("an ambiguous request booked %+v", list)
	}
	// The title tells them apart; so does the event id of the one the owner picks.
	if a := r.chat(t, ToolBook, `{"title":"budget","start":"`+stamp(at)+`"}`); a.Status != chatBooked || a.Booking == nil ||
		a.Booking.Next.EventID != "a_0" || a.Booking.Source != meetingwire.MeetingBookingSourceChat || a.Meeting == nil {
		t.Fatalf("budget review at 10:30 = %+v", a)
	}
	if a := r.chat(t, ToolBook, `{"provider":"fake","event_id":"b_0"}`); a.Status != chatBooked || a.Booking.Next.EventID != "b_0" {
		t.Fatalf("the picked one = %+v", a)
	}
	// Two meetings of one title, not of one series, at different times: still two meetings.
	if a := r.chat(t, ToolBook, `{"title":"Budget Review"}`); a.Status != chatAmbiguous || len(a.Candidates) != 2 ||
		a.Candidates[0].BookingID == "" || a.Candidates[1].BookingID != "" {
		t.Fatalf("two budget reviews = %+v; want both, the booked one marked", a)
	}
	// Nothing at that time: nothing found, nothing booked.
	if a := r.chat(t, ToolBook, `{"start":"`+stamp(at.Add(time.Hour))+`"}`); a.Status != chatNoMatch || a.From == "" {
		t.Fatalf("no meeting at 11:30 = %+v", a)
	}
	if list := r.bookings(t); len(list) != 2 {
		t.Fatalf("bookings = %+v", list)
	}
}

func TestChatBookOneOccurrenceOrTheWholeSeries(t *testing.T) {
	r := newRig(t)
	first := base.Add(2 * 24 * time.Hour)
	r.setCalendar(occ("w_1", "w_0", "Weekly sync", first, time.Hour, "444444444"),
		occ("w_2", "w_0", "Weekly sync", first.Add(7*24*time.Hour), time.Hour, "444444444"),
		occ("o_1", "", "Offsite", first.Add(3*time.Hour), time.Hour, "555555555"))

	// Occurrences of one repeating meeting are one meeting: its next one.
	a := r.chat(t, ToolBook, `{"title":"weekly sync"}`)
	if a.Status != chatBooked || a.Booking.Repeat != meetingwire.MeetingBookingRepeatOnce || a.Booking.Next.EventID != "w_1" ||
		!a.Meeting.Repeating {
		t.Fatalf("the weekly sync = %+v; want its next one", a)
	}
	once := a.Booking.ID
	// Asked again: the booking that covers it.
	if a := r.chat(t, ToolBook, `{"title":"weekly sync"}`); a.Status != chatAlreadyBooked || a.Booking.ID != once {
		t.Fatalf("booked again = %+v", a)
	}
	// Every occurrence from now on: the series, which folds in the once booking of its first.
	a = r.chat(t, ToolBook, `{"title":"weekly sync","repeat":"series"}`)
	if a.Status != chatBooked || a.Booking.Repeat != meetingwire.MeetingBookingRepeatSeries || a.Booking.Source != meetingwire.MeetingBookingSourceChat {
		t.Fatalf("the series = %+v", a)
	}
	list := r.chat(t, ToolBookings, `{}`)
	if list.Status != chatOK || list.Bookings == nil || len(*list.Bookings) != 1 || (*list.Bookings)[0].ID != a.Booking.ID ||
		(*list.Bookings)[0].Source != meetingwire.MeetingBookingSourceChat {
		t.Fatalf("bookings = %+v", list)
	}
	// A meeting that does not repeat has no series to book.
	if a := r.chat(t, ToolBook, `{"title":"offsite","repeat":"series"}`); a.Status != chatNotRepeating || a.Meeting.EventID != "o_1" {
		t.Fatalf("series of a one-off = %+v", a)
	}
	if n := len(r.bookings(t)); n != 1 {
		t.Fatalf("%d bookings after a refused series", n)
	}
}

func TestChatBookJoinsAMeetingGoingOnNow(t *testing.T) {
	r := newRig(t)
	now := base.Add(10 * time.Minute)
	r.clock.set(now)
	r.setCalendar(occ("live_1", "live_0", "Standup", base, 30*time.Minute, "666666666"),
		occ("live_2", "live_0", "Standup", base.Add(24*time.Hour), 30*time.Minute, "666666666"))

	a := r.chat(t, ToolBook, `{"title":"standup"}`)
	if a.Status != chatJoined || a.Join == nil || a.Join.State != meetingwire.MeetingJoinStateJoined || a.Booking != nil ||
		a.Meeting.EventID != "live_1" {
		t.Fatalf("the standup going on = %+v; want joined now", a)
	}
	joins := r.p.joined()
	if len(joins) != 1 || joins[0].Event != "live_1" || joins[0].Background || joins[0].Meeting != "666666666" {
		t.Fatalf("joins = %+v", joins)
	}
	// Asked again while the assistant is in it: nothing more is done.
	if a := r.chat(t, ToolBook, `{"title":"standup"}`); a.Status != chatAlreadyJoining || len(r.p.joined()) != 1 {
		t.Fatalf("again = %+v", a)
	}
	// Every standup from now on: the series goes on from tomorrow's, the one going on is not joined twice.
	a = r.chat(t, ToolBook, `{"title":"standup","repeat":"series"}`)
	if a.Status != chatBooked || a.Booking.Repeat != meetingwire.MeetingBookingRepeatSeries {
		t.Fatalf("the series while in it = %+v", a)
	}
	r.at(now.Add(time.Minute))
	if n := len(r.p.joined()); n != 1 {
		t.Fatalf("joined %d times", n)
	}
	if list := r.bookings(t); len(list) != 1 || list[0].Next == nil || list[0].Next.EventID != "live_2" {
		t.Fatalf("the series' next = %+v; want tomorrow's", list)
	}
}

// A meeting going on that a booking covers is that booking's to hand over: asked in the chat, the booking is answered
// and no second join is asked.
func TestChatBookAMeetingGoingOnThatABookingCoversAnswersTheBooking(t *testing.T) {
	r := newRig(t)
	start := base.Add(2 * time.Minute)
	r.setCalendar(occ("h_0", "", "Handover", start, time.Hour, "121212121"))
	owners := r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "h_0"})
	r.clock.set(start.Add(time.Minute)) // going on; the loop has not handed it over yet
	a := r.chat(t, ToolBook, `{"title":"handover"}`)
	if a.Status != chatAlreadyBooked || a.Booking == nil || a.Booking.ID != owners.ID || a.Booking.Source != meetingwire.MeetingBookingSourceOwner {
		t.Fatalf("answer = %+v; want the owner's booking", a)
	}
	if n := len(r.p.joined()); n != 0 {
		t.Fatalf("joined %d times beside the booking", n)
	}
	r.at(start.Add(2 * time.Minute))
	if joins := r.p.joined(); len(joins) != 1 || !joins[0].Background {
		t.Fatalf("the booking's hand-over = %+v", joins)
	}
}

func TestChatBookSeriesWhoseMeetingGoingOnCannotBeJoinedStartsFromTheNext(t *testing.T) {
	r := newRig(t)
	now := base.Add(5 * time.Minute)
	r.clock.set(now)
	r.setCalendar(occ("rv_1", "rv_0", "Review", base, time.Hour, "777777777"),
		occ("rv_2", "rv_0", "Review", base.Add(7*24*time.Hour), time.Hour, "777777777"))
	r.p.set(func(p *fakeProvider) { p.joinState = meetingwire.MeetingJoinStateFailed })

	a := r.chat(t, ToolBook, `{"title":"review","repeat":"series"}`)
	if a.Status != chatJoinFailed || a.Join == nil || a.Booking == nil || a.Booking.Repeat != meetingwire.MeetingBookingRepeatSeries ||
		a.Booking.Next == nil || a.Booking.Next.EventID != "rv_2" {
		t.Fatalf("answer = %+v; want the join's failure and the series from the next one", a)
	}
	r.at(now.Add(time.Minute))
	if joins := r.p.joined(); len(joins) != 1 {
		t.Fatalf("the meeting going on was tried again behind the owner's back: %+v", joins)
	}
}

func TestChatTypedMeetingJoinsNowOrIsBookedForItsStart(t *testing.T) {
	r := newRig(t)
	a := r.chat(t, ToolBook, `{"meeting":"888 888 888"}`)
	if a.Status != chatJoined || a.Join.JoinID == "" {
		t.Fatalf("a number now = %+v", a)
	}
	later := base.Add(5 * time.Hour)
	a = r.chat(t, ToolBook, `{"meeting":"999999999","start":"`+stamp(later)+`","passcode":"1357"}`)
	if a.Status != chatBooked || a.Booking.Next == nil || !a.Booking.Next.Start.Equal(later) || a.Booking.Source != meetingwire.MeetingBookingSourceChat {
		t.Fatalf("a number for later = %+v", a)
	}
	if stored := r.host.stored(); !strings.Contains(stored, "sealed:1357") {
		t.Fatalf("the passcode is not kept sealed: %s", stored)
	}
	for _, args := range []string{`{"meeting":"999999999","repeat":"series","start":"` + stamp(later) + `"}`,
		`{"meeting":"999999999","start":"2026-12-16"}`, `{"meeting":"not a meeting"}`, `{}`, `{"repeat":"weekly","title":"x"}`} {
		if a := r.chat(t, ToolBook, args); a.Status != chatRefused || a.Code != "invalid_request" || a.Message == "" {
			t.Fatalf("%s = %+v; want invalid_request", args, a)
		}
	}
}

// grantProvider is the fake provider whose calendar the owner has not allowed yet.
type grantProvider struct {
	*fakeProvider
	pending bool
	asked   int
}

func (g *grantProvider) Calendar(ctx context.Context, account string, from, to time.Time) (meetingwire.CalendarRead, error) {
	if _, err := g.fakeProvider.Calendar(ctx, account, from, to); err != nil {
		return meetingwire.CalendarRead{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	out := meetingwire.CalendarRead{Access: meetingwire.MeetingCalendarAccessNeedsGrant}
	if g.pending {
		out.GrantPending, out.GrantLink = true, "https://example.com/open-grant"
	}
	return out, nil
}

func (g *grantProvider) AskCalendarGrant(context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked++
	g.pending = true
	return "https://example.com/grant", nil
}

func TestChatToolsAskForTheCalendarWhenItIsNotAllowed(t *testing.T) {
	r := newRig(t)
	g := &grantProvider{fakeProvider: r.p}
	r.host.mu.Lock()
	r.host.providers = []meetingwire.Provider{g}
	r.host.mu.Unlock()
	r.setCalendar(occ("x_0", "", "Planning", base.Add(3*time.Hour), time.Hour, "123123123"))

	a := r.chat(t, ToolUpcoming, `{}`)
	if a.Status != chatNeedsGrant || len(a.Calendars) != 1 || a.Calendars[0].GrantLink != "https://example.com/grant" ||
		!a.Calendars[0].GrantAsked || a.Meetings == nil || len(*a.Meetings) != 0 {
		t.Fatalf("upcoming without the calendar = %+v", a)
	}
	// The authorization is open now: its link again, never a second authorization.
	a = r.chat(t, ToolBook, `{"title":"planning"}`)
	if a.Status != chatNeedsGrant || len(a.Calendars) != 1 || a.Calendars[0].GrantLink != "https://example.com/open-grant" ||
		a.Calendars[0].GrantAsked || g.asked != 1 {
		t.Fatalf("book without the calendar = %+v (asked %d)", a, g.asked)
	}
	// A pasted number needs no calendar.
	if a := r.chat(t, ToolBook, `{"meeting":"123123123"}`); a.Status != chatJoined {
		t.Fatalf("a number without the calendar = %+v", a)
	}
}

func TestChatToolsWithJoiningOffRefuseAndChangeNothing(t *testing.T) {
	r := newRig(t)
	r.setCalendar(occ("y_0", "", "Retro", base.Add(3*time.Hour), time.Hour, "321321321"))
	r.p.set(func(p *fakeProvider) { p.state = meetingwire.BindingOff })
	for _, call := range [][2]string{{ToolUpcoming, `{}`}, {ToolBook, `{"title":"retro"}`}, {ToolBook, `{"meeting":"321321321"}`},
		{ToolBook, `{"event_id":"y_0"}`}, {ToolBookings, `{}`}, {ToolCancel, `{"booking_id":"b","scope":"meeting"}`}} {
		a := r.chat(t, call[0], call[1])
		if a.Status != chatRefused || a.Code != string(meetingwire.MeetingsErrorCodeMeetingsOff) ||
			a.Message != i18n.T(i18n.En, "hub-meetings.err_off") {
			t.Fatalf("%s(%s) with joining off = %+v", call[0], call[1], a)
		}
	}
	if n := len(r.p.joined()); n != 0 {
		t.Fatalf("joined %d times with joining off", n)
	}
}

func TestChatCancelSkipsOneMeetingOrCancelsTheSeries(t *testing.T) {
	r := newRig(t)
	first := base.Add(3 * 24 * time.Hour)
	r.setCalendar(occ("f_1", "f_0", "Friday demo", first, time.Hour, "135135135"),
		occ("f_2", "f_0", "Friday demo", first.Add(7*24*time.Hour), time.Hour, "135135135"),
		occ("t_0", "", "Town hall", first.Add(2*time.Hour), time.Hour, "246246246"))
	series := r.chat(t, ToolBook, `{"title":"friday demo","repeat":"series"}`).Booking
	single := r.chat(t, ToolBook, `{"title":"town hall"}`).Booking
	if series == nil || single == nil {
		t.Fatal("not booked")
	}

	// "Don't go to Friday's one": that meeting of the series, the series kept.
	a := r.chat(t, ToolCancel, `{"booking_id":"`+string(series.ID)+`","scope":"meeting","event_id":"f_1"}`)
	if a.Status != chatSkipped || a.Booking.Next == nil || a.Booking.Next.EventID != "f_2" {
		t.Fatalf("skip = %+v", a)
	}
	if up := r.chat(t, ToolUpcoming, `{"title":"friday"}`); len(*up.Meetings) != 2 || (*up.Meetings)[0].BookingID != "" ||
		(*up.Meetings)[1].BookingID != series.ID {
		t.Fatalf("after the skip = %+v", up)
	}
	// A whole series is not cancelled through a booking of one meeting.
	if a := r.chat(t, ToolCancel, `{"booking_id":"`+string(single.ID)+`","scope":"series"}`); a.Status != chatNotSeries {
		t.Fatalf("series of a once booking = %+v", a)
	}
	// A once booking names its own meeting.
	if a := r.chat(t, ToolCancel, `{"booking_id":"`+string(single.ID)+`","scope":"meeting","event_id":"f_2"}`); a.Status != chatRefused ||
		a.Code != "not_found" {
		t.Fatalf("another meeting = %+v", a)
	}
	if a := r.chat(t, ToolCancel, `{"booking_id":"`+string(single.ID)+`","scope":"meeting"}`); a.Status != chatCancelled ||
		a.Booking.ID != single.ID {
		t.Fatalf("cancel one = %+v", a)
	}
	if a := r.chat(t, ToolCancel, `{"booking_id":"`+string(series.ID)+`","scope":"series"}`); a.Status != chatCancelled {
		t.Fatalf("cancel the series = %+v", a)
	}
	if list := r.bookings(t); len(list) != 0 {
		t.Fatalf("bookings left = %+v", list)
	}
	for _, args := range []string{`{"booking_id":"` + string(series.ID) + `","scope":"series"}`, `{"booking_id":"nope","scope":"meeting"}`} {
		if a := r.chat(t, ToolCancel, args); a.Status != chatRefused || a.Code != "not_found" {
			t.Fatalf("%s = %+v", args, a)
		}
	}
	if a := r.chat(t, ToolCancel, `{"booking_id":"x"}`); a.Status != chatRefused || a.Code != "invalid_request" {
		t.Fatalf("no scope = %+v", a)
	}
}

func TestChatUpcomingListsTheOwnersMeetingsInTheirTimeZone(t *testing.T) {
	r := newRig(t)
	shanghai := time.FixedZone("UTC+8", 8*60*60)
	tomorrow := time.Date(2026, 12, 16, 0, 0, 0, 0, shanghai)
	r.setCalendar(occ("m_1", "", "Design review", tomorrow.Add(10*time.Hour+30*time.Minute), time.Hour, "112233445"),
		occ("m_2", "s_0", "Weekly", tomorrow.Add(14*time.Hour), time.Hour, "556677889"),
		occ("m_3", "", "Later", tomorrow.Add(3*24*time.Hour), time.Hour, "998877665"))
	r.p.set(func(p *fakeProvider) {
		p.calendar[0].OrganizerName = "Alex"
		p.calendar[1].IsOrganizer = true
	})

	a := r.chatIn(t, shanghai, ToolUpcoming, `{"from":"2026-12-16","to":"2026-12-16"}`)
	if a.Status != chatOK || a.TimeZone != "UTC+8" || a.Meetings == nil || len(*a.Meetings) != 2 {
		t.Fatalf("tomorrow = %+v", a)
	}
	first := (*a.Meetings)[0]
	if first.EventID != "m_1" || first.Start.Format(time.RFC3339) != "2026-12-16T10:30:00+08:00" || first.OrganizerName != "Alex" ||
		first.Repeating || !(*a.Meetings)[1].Repeating || !(*a.Meetings)[1].IsOrganizer {
		t.Fatalf("meetings = %+v", *a.Meetings)
	}
	// A local time without an offset is the owner's.
	if b := r.chatIn(t, shanghai, ToolBook, `{"start":"2026-12-16T10:30"}`); b.Status != chatBooked || b.Booking.Next.EventID != "m_1" ||
		b.Booking.Next.Start.Format(time.RFC3339) != "2026-12-16T10:30:00+08:00" {
		t.Fatalf("10:30 tomorrow = %+v", b)
	}
	// A day alone is that day's meetings.
	if b := r.chatIn(t, shanghai, ToolBook, `{"title":"weekly","start":"2026-12-16"}`); b.Status != chatBooked || b.Booking.Next.EventID != "m_2" {
		t.Fatalf("tomorrow's weekly = %+v", b)
	}
	if a := r.chatIn(t, shanghai, ToolUpcoming, `{"title":"later"}`); len(*a.Meetings) != 1 || (*a.Meetings)[0].EventID != "m_3" {
		t.Fatalf("by title = %+v", a)
	}
	if a := r.chat(t, ToolUpcoming, `{"from":"tomorrow"}`); a.Status != chatRefused || a.Code != "invalid_request" {
		t.Fatalf("a day that is not a date = %+v", a)
	}
	list := r.chatIn(t, shanghai, ToolBookings, `{}`)
	if list.Bookings == nil || len(*list.Bookings) != 2 || !slices.ContainsFunc(*list.Bookings, func(b meetingwire.MeetingBooking) bool {
		return b.Next != nil && b.Next.Start.Format(time.RFC3339) == "2026-12-16T14:00:00+08:00"
	}) {
		t.Fatalf("bookings = %+v", list)
	}
}

func TestChatToolNamesAndAccess(t *testing.T) {
	if got := ToolNames(); !slices.Equal(got, []string{"meeting_upcoming", "meeting_book", "meeting_bookings", "meeting_cancel"}) {
		t.Fatalf("names = %v", got)
	}
	for name, reads := range map[string]bool{ToolUpcoming: true, ToolBookings: true, ToolBook: false, ToolCancel: false} {
		if ToolReads(name) != reads {
			t.Errorf("ToolReads(%s) = %v", name, !reads)
		}
	}
	for name, acts := range map[string]bool{ToolUpcoming: false, ToolBookings: false, ToolBook: true, ToolCancel: true} {
		if OwnerOnly(name) != acts {
			t.Errorf("OwnerOnly(%s) = %v", name, !acts)
		}
	}
	var refusal chatAnswer
	if err := json.Unmarshal(OwnerOnlyRefusal(i18n.En), &refusal); err != nil || refusal.Status != chatRefused || refusal.Code != "forbidden" ||
		refusal.Message == "" {
		t.Fatalf("OwnerOnlyRefusal = %+v, %v", refusal, err)
	}
	r := newRig(t)
	if a := r.chat(t, "meeting_unknown", `{}`); a.Status != chatRefused {
		t.Fatalf("an unknown tool = %+v", a)
	}
	if a := r.chat(t, ToolBook, `not json`); a.Status != chatRefused || a.Code != "invalid_request" {
		t.Fatalf("bad arguments = %+v", a)
	}
}

// Skipping names a meeting of the booking's own series (its next when none is named); a once booking, a link's or a
// number's included, is cancelled only for its own meeting. Anything else is not_found, and nothing changes.
func TestChatCancelActsOnlyOnTheBookingsOwnMeetings(t *testing.T) {
	r := newRig(t)
	first := base.Add(3 * 24 * time.Hour)
	r.setCalendar(occ("w_1", "w_0", "Weekly sync", first, time.Hour, "111111111"),
		occ("w_2", "w_0", "Weekly sync", first.Add(7*24*time.Hour), time.Hour, "111111111"),
		occ("f_1", "f_0", "Friday demo", first.Add(2*time.Hour), time.Hour, "222222222"),
		occ("o_1", "o_0", "Offsite", first.Add(4*time.Hour), time.Hour, "333333333"))
	series := r.chat(t, ToolBook, `{"title":"weekly","repeat":"series"}`).Booking
	once := r.chat(t, ToolBook, `{"meeting":"444444444","start":"`+stamp(base.Add(5*time.Hour))+`"}`).Booking
	if series == nil || once == nil {
		t.Fatal("not booked")
	}
	stored := r.host.stored()
	for _, args := range []string{
		`{"booking_id":"` + string(series.ID) + `","scope":"meeting","event_id":"f_1"}`,     // another series' meeting
		`{"booking_id":"` + string(series.ID) + `","scope":"meeting","event_id":"nowhere"}`, // no such meeting
		`{"booking_id":"` + string(once.ID) + `","scope":"meeting","event_id":"w_1"}`,       // a number's booking
	} {
		if a := r.chat(t, ToolCancel, args); a.Status != chatRefused || a.Code != "not_found" {
			t.Fatalf("%s = %+v; want not_found", args, a)
		}
	}
	if r.host.stored() != stored || len(r.bookings(t)) != 2 {
		t.Fatalf("a refused cancel changed the bookings: %s", r.host.stored())
	}
	// A meeting of the series past its next one is skipped; the next one with no event named.
	if a := r.chat(t, ToolCancel, `{"booking_id":"`+string(series.ID)+`","scope":"meeting","event_id":"w_2"}`); a.Status != chatSkipped ||
		a.Booking.Next.EventID != "w_1" {
		t.Fatalf("skip the one after = %+v", a)
	}
	if a := r.chat(t, ToolCancel, `{"booking_id":"`+string(series.ID)+`","scope":"meeting"}`); a.Status != chatSkipped || a.Booking.Next != nil {
		t.Fatalf("skip the next = %+v", a)
	}
	// No next meeting left: nothing to skip.
	if a := r.chat(t, ToolCancel, `{"booking_id":"`+string(series.ID)+`","scope":"meeting"}`); a.Status != chatRefused || a.Code != "not_found" {
		t.Fatalf("skip with no next meeting = %+v", a)
	}
}

// A day and a window are both kept: the day within the window, never the window alone.
func TestChatBookADayWithinTheWindowGiven(t *testing.T) {
	r := newRig(t)
	day16 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	r.setCalendar(occ("d_16", "", "Design review", day16, time.Hour, "121212121"),
		occ("d_18", "", "Design review", day16.Add(48*time.Hour), time.Hour, "131313131"))
	for _, args := range []string{`{"title":"design","start":"2026-12-17","from":"2026-12-16","to":"2026-12-20"}`,
		`{"title":"design","start":"2026-12-17","from":"2026-12-16"}`} {
		if a := r.chat(t, ToolBook, args); a.Status != chatNoMatch || len(r.bookings(t)) != 0 {
			t.Fatalf("%s = %+v; want no meeting on the 17th", args, a)
		}
	}
	if a := r.chat(t, ToolBook, `{"title":"design","start":"2026-12-16","from":"2026-12-17"}`); a.Status != chatRefused || a.Code != "invalid_request" {
		t.Fatalf("a day outside the window = %+v", a)
	}
	if a := r.chat(t, ToolBook, `{"title":"design","start":"2026-12-18","from":"2026-12-16","to":"2026-12-20"}`); a.Status != chatBooked ||
		a.Booking.Next.EventID != "d_18" {
		t.Fatalf("the 18th in the window = %+v", a)
	}
}

// A link or number is joined now only while its time is on (started less than its length ago); a time that is over,
// or a window instead of a time, is refused and joins nothing.
func TestChatTypedMeetingWhoseTimeIsOverIsRefused(t *testing.T) {
	r := newRig(t)
	for _, args := range []string{`{"meeting":"888888888","start":"` + stamp(base.Add(-24*time.Hour)) + `"}`,
		`{"meeting":"888888888","start":"` + stamp(base.Add(-3*time.Hour)) + `"}`,
		`{"meeting":"888888888","from":"2026-12-16T09:00","to":"2026-12-16T10:00"}`} {
		if a := r.chat(t, ToolBook, args); a.Status != chatRefused || a.Code != "invalid_request" {
			t.Fatalf("%s = %+v; want invalid_request", args, a)
		}
	}
	if joins := r.p.joined(); len(joins) != 0 {
		t.Fatalf("joined %+v", joins)
	}
	if a := r.chat(t, ToolBook, `{"meeting":"888888888","start":"`+stamp(base.Add(-30*time.Minute))+`"}`); a.Status != chatJoined {
		t.Fatalf("started half an hour ago = %+v", a)
	}
}

// A series booked already that left out its meeting going on now (skipped by the owner) is answered as it is: that
// meeting is never joined behind the skip.
func TestChatBookSeriesBookedAlreadyNeverJoinsTheMeetingItLeftOut(t *testing.T) {
	r := newRig(t)
	r.clock.set(base.Add(10 * time.Minute))
	r.setCalendar(occ("s_1", "s_0", "Standup", base, 30*time.Minute, "666666666"),
		occ("s_2", "s_0", "Standup", base.Add(24*time.Hour), 30*time.Minute, "666666666"))
	owners := r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "s_1", Repeat: meetingwire.MeetingBookingRepeatSeries})
	if _, err := r.svc.Skip(context.Background(), owners.ID, "s_1"); err != nil {
		t.Fatal(err)
	}
	a := r.chat(t, ToolBook, `{"title":"standup","repeat":"series"}`)
	if a.Status != chatAlreadyBooked || a.Booking.ID != owners.ID || a.Join != nil {
		t.Fatalf("answer = %+v; want the owner's series", a)
	}
	if joins := r.p.joined(); len(joins) != 0 {
		t.Fatalf("joined the skipped meeting: %+v", joins)
	}
}

// A series takes over the once bookings of its meetings with their passcode and place in the overlap order, and names
// them; a passcode given for a booking that has one is answered as changed.
func TestChatSeriesTakesOverOnceBookingsAndSaysWhatChanged(t *testing.T) {
	r := newRig(t)
	slot := base.Add(26 * time.Hour)
	r.setCalendar(occ("w_1", "w_0", "Weekly sync", slot, time.Hour, "444444444"),
		occ("w_2", "w_0", "Weekly sync", slot.Add(7*24*time.Hour), time.Hour, "444444444"),
		occ("x_1", "", "Other sync", slot, time.Hour, "555555555"))
	owners := r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "w_1", Passcode: "1234"})
	r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "x_1"})

	a := r.chat(t, ToolBook, `{"title":"weekly sync","repeat":"series"}`)
	if a.Status != chatBooked || len(a.Replaced) != 1 || a.Replaced[0].ID != owners.ID || a.Replaced[0].Source != meetingwire.MeetingBookingSourceOwner {
		t.Fatalf("answer = %+v; want the owner's booking named as replaced", a)
	}
	if !a.Booking.OverlapFirst || !strings.Contains(r.host.stored(), "sealed:1234") {
		t.Fatalf("the series lost the owner's place or passcode: %+v %s", a.Booking, r.host.stored())
	}

	if a := r.chat(t, ToolBook, `{"event_id":"x_1","passcode":"9999"}`); a.Status != chatPasscodeChanged || !strings.Contains(r.host.stored(), "sealed:9999") {
		t.Fatalf("a new passcode = %+v", a)
	}
	if a := r.chat(t, ToolBook, `{"event_id":"x_1","passcode":"9999"}`); a.Status != chatAlreadyBooked {
		t.Fatalf("the same passcode again = %+v", a)
	}
}

func TestChatBookingsSaysWhenTheListIsCut(t *testing.T) {
	r := newRig(t)
	for i := range chatListMax + 1 {
		r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", Input: "777777777", Start: base.Add(time.Duration(i+1) * time.Hour)})
	}
	if a := r.chat(t, ToolBookings, `{}`); a.Bookings == nil || len(*a.Bookings) != chatListMax || !a.Truncated {
		t.Fatalf("answer = %d bookings, truncated %v", len(*a.Bookings), a.Truncated)
	}
	if a := r.chat(t, ToolBookings, `[1]`); a.Status != chatRefused || a.Code != "invalid_request" {
		t.Fatalf("bad arguments = %+v", a)
	}
}

// A series takes the earliest readable passcode of the once bookings it takes over: one whose key is gone stands only
// when none can be read.
func TestChatSeriesTakesAReadablePasscodeOverOneThatCannotBeRead(t *testing.T) {
	r := newRig(t)
	w1 := base.Add(26 * time.Hour)
	r.setCalendar(occ("w_1", "w_0", "Weekly sync", w1, time.Hour, "444444444"),
		occ("w_2", "w_0", "Weekly sync", w1.Add(7*24*time.Hour), time.Hour, "444444444"))
	r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "w_1", Passcode: "1111"})
	r.host.mu.Lock()
	r.host.settings[bookingsKey] = []byte(strings.ReplaceAll(string(r.host.settings[bookingsKey]), `"sealed:1111"`, `"corrupt:oldkey"`))
	r.host.mu.Unlock()
	r.svc = r.restart() // w_1's passcode can no longer be read
	r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "w_2", Passcode: "5678"})

	a := r.chat(t, ToolBook, `{"title":"weekly sync","repeat":"series"}`)
	if a.Status != chatBooked || len(a.Replaced) != 2 || a.Booking.PasscodeUnreadable || !strings.Contains(r.host.stored(), "sealed:5678") {
		t.Fatalf("answer = %+v; want the readable passcode kept: %s", a, r.host.stored())
	}
}

// The once booking that holds the assistant goes on as it is; the series after it keeps its passcode.
func TestChatSeriesKeepsThePasscodeOfTheBookingHoldingTheAssistant(t *testing.T) {
	r := newRig(t)
	w1 := base.Add(20 * time.Minute)
	r.setCalendar(occ("w_1", "w_0", "Ops sync", w1, time.Hour, "333444555"),
		occ("w_2", "w_0", "Ops sync", w1.Add(7*24*time.Hour), time.Hour, "333444555"))
	r.p.set(func(p *fakeProvider) { p.joinState = meetingwire.MeetingJoinStateWaiting })
	held := r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "w_1", Passcode: "1234"})
	if r.at(w1.Add(-3 * time.Minute)); len(r.p.joined()) != 1 {
		t.Fatalf("w_1 was not handed over: %+v", r.p.joined())
	}
	a := r.chat(t, ToolBook, `{"title":"ops sync","repeat":"series"}`)
	if a.Status != chatBooked || len(a.Replaced) != 0 || r.svc.kept().bookings[held.ID] == nil || r.svc.kept().bookings[a.Booking.ID].passcode != "1234" {
		t.Fatalf("answer = %+v; want the holder kept and its passcode in the series", a)
	}
}

// A meeting going on that the owner's series left out is joined when asked for once; a series answers the series.
func TestChatBookOnceJoinsTheMeetingASeriesLeftOut(t *testing.T) {
	r := newRig(t)
	r.clock.set(base.Add(10 * time.Minute))
	r.setCalendar(occ("s_1", "s_0", "Standup", base, 45*time.Minute, "666666666"),
		occ("s_2", "s_0", "Standup", base.Add(24*time.Hour), 45*time.Minute, "666666666"))
	owners := r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "s_1", Repeat: meetingwire.MeetingBookingRepeatSeries})
	if _, err := r.svc.Skip(context.Background(), owners.ID, "s_1"); err != nil {
		t.Fatal(err)
	}
	if a := r.chat(t, ToolBook, `{"title":"standup","repeat":"series"}`); a.Status != chatAlreadyBooked || len(r.p.joined()) != 0 {
		t.Fatalf("series = %+v, joins %+v", a, r.p.joined())
	}
	if a := r.chat(t, ToolBook, `{"title":"standup","repeat":"once"}`); a.Status != chatJoined || len(r.p.joined()) != 1 {
		t.Fatalf("once = %+v, joins %+v", a, r.p.joined())
	}
}

// A booking waiting to try its meeting again after a failed read answers already_booked: the loop retries it, the chat
// does not join it a second way.
func TestChatBookAMeetingItsBookingRetriesAnswersTheBooking(t *testing.T) {
	r := newRig(t)
	start := base.Add(30 * time.Minute)
	r.setCalendar(occ("b_1", "", "Incident bridge", start, time.Hour, "555666777"))
	r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "b_1"})
	r.clock.set(start.Add(10 * time.Minute))
	r.p.set(func(p *fakeProvider) { p.calendarErr = errors.New("temporary 503") })
	r.svc.Sweep(context.Background())
	r.p.set(func(p *fakeProvider) { p.calendarErr = nil })
	if a := r.chat(t, ToolBook, `{"event_id":"b_1"}`); a.Status != chatAlreadyBooked || len(r.p.joined()) != 0 {
		t.Fatalf("answer = %+v, joins %+v", a, r.p.joined())
	}
}

// A passcode read back after a restart is compared as it was given: the same one changes nothing, a new one is changed.
func TestChatPasscodeAfterARestart(t *testing.T) {
	r := newRig(t)
	r.setCalendar(occ("p_1", "", "Passcode sync", base.Add(26*time.Hour), time.Hour, "123123123"))
	r.book(t, meetingwire.MeetingBookingRequest{Provider: "fake", EventID: "p_1", Passcode: "1234"})
	r.svc = r.restart()
	if a := r.chat(t, ToolBook, `{"event_id":"p_1","passcode":"1234"}`); a.Status != chatAlreadyBooked {
		t.Fatalf("the same passcode = %+v", a)
	}
	if a := r.chat(t, ToolBook, `{"event_id":"p_1","passcode":"9999"}`); a.Status != chatPasscodeChanged || !strings.Contains(r.host.stored(), "sealed:9999") {
		t.Fatalf("a new passcode = %+v %s", a, r.host.stored())
	}
}

func TestChatCancelRefusesAnEndedMeetingOfTheSeries(t *testing.T) {
	r := newRig(t)
	r.setCalendar(occ("d_0", "d_s", "Daily sync", base.Add(-2*time.Hour), time.Hour, "111111111"),
		occ("d_1", "d_s", "Daily sync", base.Add(24*time.Hour), time.Hour, "111111111"))
	booked := r.chat(t, ToolBook, `{"title":"daily sync","repeat":"series"}`)
	before := r.host.stored()
	if a := r.chat(t, ToolCancel, `{"booking_id":"`+string(booked.Booking.ID)+`","scope":"meeting","event_id":"d_0"}`); a.Code != "not_found" || r.host.stored() != before {
		t.Fatalf("answer = %+v; stored %s", a, r.host.stored())
	}
}

func TestChatTypedMeetingAndArgumentEdges(t *testing.T) {
	r := newRig(t)
	if a := r.chat(t, ToolBook, `{"meeting":"888888888","start":"`+stamp(base.Add(-time.Hour))+`"}`); a.Code != "invalid_request" || len(r.p.joined()) != 0 {
		t.Fatalf("a slot that ended just now = %+v", a)
	}
	if a := r.chat(t, ToolBook, `{"meeting":"888888888","start":"`+stamp(base.Add(-59*time.Minute))+`"}`); a.Status != chatJoined || len(r.p.joined()) != 1 {
		t.Fatalf("a slot still going on = %+v", a)
	}
	if a := r.chat(t, ToolBook, `{"title":"   ","start":"   ","from":"   ","to":"   "}`); a.Code != "invalid_request" {
		t.Fatalf("blank arguments = %+v", a)
	}
}

// skipFailHost fails the write that would leave a meeting out of a series.
type skipFailHost struct{ *fakeHost }

func (h skipFailHost) PutSetting(ctx context.Context, key string, v any) error {
	if raw, err := json.Marshal(v); err == nil && strings.Contains(string(raw), `"skipped"`) {
		return context.DeadlineExceeded
	}
	return h.fakeHost.PutSetting(ctx, key, v)
}

// A series whose meeting going on could not be joined, and then not left out of it, says so (skip_refused).
func TestChatBookSeriesSaysWhenTheMeetingItFailedToJoinCouldNotBeLeftOut(t *testing.T) {
	r := newRig(t)
	r.clock.set(base.Add(10 * time.Minute))
	r.setCalendar(occ("o_1", "o_s", "Ops room", base, time.Hour, "999111222"),
		occ("o_2", "o_s", "Ops room", base.Add(24*time.Hour), time.Hour, "999111222"))
	r.p.set(func(p *fakeProvider) { p.joinState = meetingwire.MeetingJoinStateFailed })
	r.svc = New(skipFailHost{r.host})
	r.svc.noLoop = true
	r.svc.SetClock(r.clock.Now)
	r.svc.Start(context.Background())
	if a := r.chat(t, ToolBook, `{"title":"ops room","repeat":"series"}`); a.Status != chatJoinFailed || a.Booking == nil || a.SkipRefused == nil || a.SkipRefused.Message == "" {
		t.Fatalf("answer = %+v", a)
	}
}

// What one of the owner's auto-join rules booked is the chat's once the chat books it (its meeting, or its series, which
// names the rule's booking as replaced); one the chat cancels is never booked again by a rule.
func TestChatTakesOverWhatARuleBooked(t *testing.T) {
	r := newRig(t)
	day := base.Add(26 * time.Hour)
	r.setCalendar(mine(occ("a_0", "", "Planning", day, time.Hour, "111111111")),
		mine(occ("b_0", "", "Design", day.Add(2*time.Hour), time.Hour, "222222222")),
		mine(occ("w_1", "w_0", "Weekly sync", day.Add(4*time.Hour), time.Hour, "333333333")))
	r.setRules(t, rulesOn(nil, meetingwire.MeetingRuleKindOrganizer))
	r.at(base.Add(time.Minute))
	ruled := r.ruleBookings(t)
	if !slices.Equal(eventsOf(ruled), []string{"a_0", "b_0", "w_1"}) {
		t.Fatalf("rule bookings = %v", eventsOf(ruled))
	}

	if a := r.chat(t, ToolBook, `{"event_id":"a_0"}`); a.Status != chatAlreadyBooked || a.Booking.ID != ruled["a_0"].ID ||
		a.Booking.Source != meetingwire.MeetingBookingSourceChat || a.Booking.Rule != "" {
		t.Fatalf("booking a rule's meeting = %+v; want it the chat's", a)
	}
	a := r.chat(t, ToolBook, `{"event_id":"w_1","repeat":"series"}`)
	if a.Status != chatBooked || a.Booking.Source != meetingwire.MeetingBookingSourceChat || len(a.Replaced) != 1 ||
		a.Replaced[0].ID != ruled["w_1"].ID || a.Replaced[0].Source != meetingwire.MeetingBookingSourceRule {
		t.Fatalf("the series = %+v; want the rule's booking named as replaced", a)
	}
	if a := r.chat(t, ToolCancel, `{"booking_id":"`+string(ruled["b_0"].ID)+`","scope":"meeting"}`); a.Status != chatCancelled {
		t.Fatalf("cancelling a rule's booking = %+v", a)
	}
	r.at(base.Add(refresh + 2*time.Minute))
	if got := r.ruleBookings(t); len(got) != 0 {
		t.Fatalf("rule bookings = %v; want none (the chat's now, or cancelled)", eventsOf(got))
	}
	if list := r.bookings(t); len(list) != 2 { // the chat's a_0 and its series
		t.Fatalf("bookings = %+v", list)
	}
}
