package meetings

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/meetingwire"
)

// The assistant's chat tools over the bookings (docs/protocol/protocol.md "Meetings: joining and booking ahead",
// "Assistant tools"): what the owner asks in a conversation ("send the bot to the 10:30 meeting", "go to every weekly
// sync from now on", "don't go to Friday's one", "what are you booked for?") goes through the same layer as the apps'
// routes: Upcoming, Book (source chat), Join, Bookings, Cancel and Skip. Nothing here keeps state of its own.
//
//   - A meeting is named by its event id (from meeting_upcoming), or described (title words, a start, a day or a
//     window) and found in the calendar. Occurrences of one repeating meeting count as one match (the next one, or the
//     series); a description that matches more than one meeting books nothing and answers the candidates, so the
//     assistant asks the owner which one.
//   - A meeting going on now is joined at once (Join); one ahead is booked (Book), and the loop joins it shortly before
//     it starts. A series whose meeting goes on now joins that one at once and books the series from the next.
//   - A calendar the owner has not allowed answers the one-tap authorization's link (AskCalendarGrant, or the one
//     already open), never an empty list.
//   - Every answer is what the layer said: booked, waiting, joined, the provider's refusal with its words, or the
//     routes' refusal code with their message in the owner's language. A booking that covered the meeting already is
//     answered as such, and as changed when the passcode given now replaced its own; the once bookings a series took
//     over are named.
//   - Booking and cancelling act for the owner: the assistant runs them only on a turn the owner started in their own
//     conversation (OwnerOnly).

// The chat tools, by name (prompts/mcp/meetings/<name>.md).
const (
	ToolUpcoming = "meeting_upcoming"
	ToolBook     = "meeting_book"
	ToolBookings = "meeting_bookings"
	ToolCancel   = "meeting_cancel"
)

// ToolNames are the chat tools, in the order they are offered.
func ToolNames() []string { return []string{ToolUpcoming, ToolBook, ToolBookings, ToolCancel} }

// CanJoin reports whether some provider can join meetings here now, for its account: the chat tools are offered then
// (not while a provider cannot tell yet, nor while joining is off).
func (s *Service) CanJoin() bool { return s != nil && len(readyOf(s.bindings())) > 0 }

// OwnerOnly reports whether chat tool name acts for the owner (sends the assistant into a meeting, books, skips or
// cancels). The assistant runs it only on a turn the owner started in their own conversation, with nothing from outside
// in it; on any other turn it answers OwnerOnlyRefusal and does nothing.
func OwnerOnly(name string) bool { return name == ToolBook || name == ToolCancel }

// OwnerOnlyRefusal is an OwnerOnly tool's answer on a turn that is not the owner's own: refused (forbidden), with the
// reason in lang.
func OwnerOnlyRefusal(lang i18n.Lang) []byte {
	out, _ := json.Marshal(chatAnswer{Status: chatRefused, Code: string(meetingwire.MeetingsErrorCodeForbidden),
		Message: i18n.T(lang, "hub-meetings.err_owner_turn")})
	return out
}

// ToolReads reports whether chat tool name only reads (meeting_upcoming may start the calendar's one-tap
// authorization, which changes nothing until the owner allows it on the provider's page).
func ToolReads(name string) bool { return name == ToolUpcoming || name == ToolBookings }

const (
	chatListMax       = 40 // the most meetings or bookings one answer lists
	chatCandidatesMax = 10 // the most candidates an ambiguous request answers
)

// What a chat tool's answer says happened (its status).
const (
	chatOK              = "ok"
	chatBooked          = "booked"
	chatAlreadyBooked   = "already_booked"
	chatPasscodeChanged = "passcode_changed" // already booked, and the passcode given now replaced its own
	chatJoined          = "joined"
	chatWaiting         = "waiting"
	chatJoinFailed      = "join_failed"
	chatAlreadyJoining  = "already_joining"
	chatAmbiguous       = "ambiguous"
	chatNoMatch         = "no_match"
	chatNotRepeating    = "not_repeating"
	chatNeedsGrant      = "needs_calendar_grant"
	chatNoCalendar      = "calendar_unavailable"
	chatCancelled       = "cancelled"
	chatSkipped         = "skipped"
	chatNotSeries       = "not_series"
	chatRefused         = "refused"
)

// chatAnswer is a chat tool's answer, as JSON for the model: status, and only what goes with it. Times are in the
// owner's time zone.
type chatAnswer struct {
	Status   string `json:"status"`
	Code     string `json:"code,omitempty"`    // a refusal's (meetingwire.MeetingsErrorCode)
	Message  string `json:"message,omitempty"` // a refusal's reason, in the owner's language
	TimeZone string `json:"time_zone,omitempty"`
	From     string `json:"from,omitempty"` // the window read
	To       string `json:"to,omitempty"`
	// MoreFrom: more meetings than listed; ask again from here.
	MoreFrom   string                           `json:"more_from,omitempty"`
	Meetings   *[]meetingwire.MeetingOccurrence `json:"meetings,omitempty"`
	Candidates []meetingwire.MeetingOccurrence  `json:"candidates,omitempty"`
	Meeting    *meetingwire.MeetingOccurrence   `json:"meeting,omitempty"`
	Join       *meetingwire.MeetingJoin         `json:"join,omitempty"`
	Booking    *meetingwire.MeetingBooking      `json:"booking,omitempty"`
	Bookings   *[]meetingwire.MeetingBooking    `json:"bookings,omitempty"`
	// Truncated: more bookings than listed (the first by their next meeting's start).
	Truncated bool `json:"truncated,omitempty"`
	// Replaced are the once bookings of its meetings a series booking took over (their passcode and place in the
	// overlap order go on in it).
	Replaced []meetingwire.MeetingBooking `json:"replaced,omitempty"`
	// SeriesRefused: the series could not be booked after its meeting going on now was joined. SkipRefused: that
	// meeting, not joined, could not be left out of the series booked (the booking may still try it).
	SeriesRefused *chatRefusal   `json:"series_refused,omitempty"`
	SkipRefused   *chatRefusal   `json:"skip_refused,omitempty"`
	Calendars     []chatCalendar `json:"calendars,omitempty"`
}

// chatRefusal is a refusal of the layer: its code and its reason in the owner's language.
type chatRefusal struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// chatCalendar is a provider's calendar that is not ready: needs_grant with the link the owner taps to allow it
// (GrantAsked: this call started that authorization), or unavailable (a link or number is pasted instead).
type chatCalendar struct {
	Provider   meetingwire.MeetingProviderID     `json:"provider"`
	Access     meetingwire.MeetingCalendarAccess `json:"access"`
	GrantLink  string                            `json:"grant_link,omitempty"`
	GrantAsked bool                              `json:"grant_asked,omitempty"`
	Refused    *chatRefusal                      `json:"refused,omitempty"`
}

// chatCall is one call's owner time zone and language.
type chatCall struct {
	loc  *time.Location
	lang i18n.Lang
}

// Tool runs chat tool name with its JSON args for the owner's own conversation, and answers JSON for the model.
// refused is true when nothing was done for a reason the answer gives (its code, and its message in the owner's
// language). loc is the owner's time zone: the answer's times are in it, and a day or a time without an offset is read
// in it.
func (s *Service) Tool(ctx context.Context, name string, args json.RawMessage, loc *time.Location) (answer []byte, refused bool) {
	if loc == nil {
		loc = time.UTC
	}
	c := chatCall{loc: loc, lang: i18n.From(ctx).Or(s.host.UserLang())}
	var a chatAnswer
	switch name {
	case ToolUpcoming:
		a = s.chatUpcoming(ctx, c, args)
	case ToolBook:
		a = s.chatBook(ctx, c, args)
	case ToolBookings:
		a = s.chatBookings(ctx, c, args)
	case ToolCancel:
		a = s.chatCancel(ctx, c, args)
	default:
		a = c.refuse(meetingwire.ErrBadInput)
	}
	if zone := loc.String(); zone != "" && zone != "Local" {
		a.TimeZone = zone
	}
	out, err := json.Marshal(a)
	if err != nil {
		out, _ = json.Marshal(c.refuse(err))
	}
	return out, a.Status == chatRefused
}

// ---- meeting_upcoming ----

type chatUpcomingArgs struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Title string `json:"title"`
}

func (s *Service) chatUpcoming(ctx context.Context, c chatCall, args json.RawMessage) chatAnswer {
	var in chatUpcomingArgs
	if !chatArgs(args, &in) {
		return c.refuse(meetingwire.ErrBadInput)
	}
	from, to, err := c.window(s.clock(), in.From, in.To)
	if err != nil {
		return c.refuse(err)
	}
	found, cals, err := s.chatFind(ctx, c, from, to)
	if err != nil {
		return c.refuse(err)
	}
	words := titleWords(in.Title)
	list := []meetingwire.MeetingOccurrence{}
	more := ""
	for _, m := range found {
		if !titleHasAll(m.Title, words) {
			continue
		}
		if len(list) == chatListMax {
			more = c.stamp(m.Start)
			break
		}
		list = append(list, c.occurrence(m))
	}
	return chatAnswer{Status: calendarsStatus(cals, len(list) > 0), From: c.stamp(from), To: c.stamp(to), MoreFrom: more,
		Meetings: &list, Calendars: cals}
}

// ---- meeting_book ----

type chatBookArgs struct {
	Provider string `json:"provider"`
	EventID  string `json:"event_id"`
	Title    string `json:"title"`
	Start    string `json:"start"`
	From     string `json:"from"`
	To       string `json:"to"`
	Meeting  string `json:"meeting"`
	Passcode string `json:"passcode"`
	Repeat   string `json:"repeat"`
}

func (s *Service) chatBook(ctx context.Context, c chatCall, args json.RawMessage) chatAnswer {
	var in chatBookArgs
	if !chatArgs(args, &in) {
		return c.refuse(meetingwire.ErrBadInput)
	}
	repeat := meetingwire.MeetingBookingRepeat(strings.TrimSpace(in.Repeat))
	if repeat == "" {
		repeat = meetingwire.MeetingBookingRepeatOnce
	}
	if !repeat.Valid() {
		return c.refuse(meetingwire.ErrBadInput)
	}
	provider := meetingwire.MeetingProviderID(strings.TrimSpace(in.Provider))
	event := meetingwire.MeetingEventID(strings.TrimSpace(in.EventID))
	typed, title := strings.TrimSpace(in.Meeting), strings.TrimSpace(in.Title)
	in.From, in.To = strings.TrimSpace(in.From), strings.TrimSpace(in.To)
	windowed := in.From != "" || in.To != ""
	start, startDay, err := c.when(in.Start, false)
	if err != nil {
		return c.refuse(err)
	}
	switch {
	case typed != "":
		if event != "" || repeat == meetingwire.MeetingBookingRepeatSeries || startDay || windowed {
			return c.refuse(meetingwire.ErrBadInput) // a link or number is one meeting: now, or at the time given
		}
		return s.chatTyped(ctx, c, provider, typed, start, in.Passcode)
	case event != "":
		m, series, err := s.chatEvent(ctx, provider, event)
		if err != nil {
			return c.refuse(err)
		}
		return s.chatAct(ctx, c, m, series, repeat, in.Passcode)
	case title == "" && start.IsZero() && !windowed:
		return c.refuse(meetingwire.ErrBadInput) // which meeting: say it
	}

	// A described meeting: found in the calendar in the window given, or around its start, or on its day (within the
	// window when one is given too), or in the next 14 days.
	var from, to time.Time
	if windowed || start.IsZero() || startDay {
		if from, to, err = c.window(s.clock(), in.From, in.To); err != nil {
			return c.refuse(err)
		}
	} else {
		from, to = start, start.Add(time.Minute)
	}
	if startDay {
		dayFrom, dayTo, err := c.window(s.clock(), in.Start, in.Start)
		if err != nil {
			return c.refuse(err)
		}
		if windowed {
			dayFrom = later(dayFrom, from)
			if to.Before(dayTo) {
				dayTo = to
			}
			if !dayTo.After(dayFrom) {
				return c.refuse(meetingwire.ErrBadInput) // a day outside the window given
			}
		}
		from, to, start = dayFrom, dayTo, time.Time{}
	}
	found, cals, err := s.chatFind(ctx, c, from, to)
	if err != nil {
		return c.refuse(err)
	}
	words := titleWords(title)
	var matches []meetingwire.MeetingOccurrence
	for _, m := range found {
		if (provider == "" || m.Provider == provider) && titleHasAll(m.Title, words) && (start.IsZero() || sameMinute(m.Start, start)) {
			matches = append(matches, m)
		}
	}
	if len(matches) == 0 {
		status := chatNoMatch
		if st := calendarsStatus(cals, false); st != chatOK {
			status = st // a calendar not read: its authorization, not "nothing found"
		}
		return chatAnswer{Status: status, From: c.stamp(from), To: c.stamp(to), Calendars: cals}
	}
	// One match a meeting: occurrences of one repeating meeting are that meeting (its next one, or its series).
	type match struct {
		m      meetingwire.MeetingOccurrence
		series meetingwire.MeetingSeriesID
	}
	var distinct []match
	for _, m := range matches {
		series := meetingwire.MeetingSeriesID("")
		if m.Repeating {
			if bd, err := s.readyProvider(m.Provider); err == nil {
				if o, err := s.occurrence(ctx, bd, m.EventID); err == nil {
					series = o.o.Series
				}
			}
		}
		if series != "" && slices.ContainsFunc(distinct, func(d match) bool { return d.m.Provider == m.Provider && d.series == series }) {
			continue // a later occurrence of a meeting matched already
		}
		distinct = append(distinct, match{m, series})
	}
	if len(distinct) > 1 {
		var candidates []meetingwire.MeetingOccurrence
		for _, d := range distinct[:min(len(distinct), chatCandidatesMax)] {
			candidates = append(candidates, c.occurrence(d.m))
		}
		return chatAnswer{Status: chatAmbiguous, From: c.stamp(from), To: c.stamp(to), Candidates: candidates}
	}
	return s.chatAct(ctx, c, distinct[0].m, distinct[0].series, repeat, in.Passcode)
}

// chatTyped joins a pasted link or typed number now (no start, or one going on now: started less than its length
// ago), or books it for its start. A start whose time is over is refused: never joined now for a time that passed.
func (s *Service) chatTyped(ctx context.Context, c chatCall, provider meetingwire.MeetingProviderID, input string, start time.Time,
	passcode string) chatAnswer {
	now := s.clock()
	if !start.IsZero() && !start.Add(typedLength).After(now) {
		return c.refuse(meetingwire.ErrBadInput)
	}
	if start.IsZero() || !start.After(now) {
		j, err := s.Join(ctx, meetingwire.MeetingJoinRequest{Provider: provider, Input: input, Passcode: passcode})
		if err != nil {
			return c.refuse(err)
		}
		j = c.join(j)
		return chatAnswer{Status: joinStatus(j), Join: &j}
	}
	r, err := s.book(ctx, Booking(meetingwire.MeetingBookingSourceChat, meetingwire.MeetingBookingRequest{Provider: provider,
		Input: input, Start: start, Passcode: passcode}))
	if err != nil {
		return c.refuse(err)
	}
	return c.booked(r)
}

// chatEvent is the calendar occurrence event of provider (the only one that can join, when none is named) as the
// owner's meetings list it, with the series it belongs to.
func (s *Service) chatEvent(ctx context.Context, provider meetingwire.MeetingProviderID, event meetingwire.MeetingEventID) (
	meetingwire.MeetingOccurrence, meetingwire.MeetingSeriesID, error) {
	var none meetingwire.MeetingOccurrence
	if provider == "" {
		ready := readyOf(s.bindings())
		if len(ready) != 1 {
			return none, "", s.whyNotReady(ready)
		}
		provider = ready[0].p.ID()
	}
	bd, err := s.readyProvider(provider)
	if err != nil {
		return none, "", err
	}
	o, err := s.occurrence(ctx, bd, event)
	switch {
	case errors.Is(err, meetingwire.ErrAccountChanged):
		return none, "", meetingwire.ErrNotReady
	case err != nil:
		return none, "", meetingwire.ErrNotFound
	}
	now := s.clock()
	if !o.o.End.After(now) {
		return none, "", meetingwire.ErrNotFound // over
	}
	view := []meetingwire.MeetingOccurrence{listed(provider, o.o, now)}
	s.markBooked(view, []meetingwire.Occurrence{o.o}, now)
	return view[0], o.o.Series, nil
}

// whyNotReady is why no single provider can take an event without its provider: none can join (off, or cannot tell
// yet), or more than one can (the event names its provider then).
func (s *Service) whyNotReady(ready []bound) error {
	if len(ready) > 1 {
		return meetingwire.ErrBadInput
	}
	for _, b := range s.bindings() {
		if b.b.State == meetingwire.BindingUnknown {
			return meetingwire.ErrNotReady
		}
	}
	return meetingwire.ErrOff
}

// chatAct sends the assistant into calendar meeting m as asked: the series it belongs to (series), or that one
// meeting. A meeting going on now is joined at once; one ahead is booked.
func (s *Service) chatAct(ctx context.Context, c chatCall, m meetingwire.MeetingOccurrence, series meetingwire.MeetingSeriesID,
	repeat meetingwire.MeetingBookingRepeat, passcode string) chatAnswer {
	shown := c.occurrence(m)
	whole := repeat == meetingwire.MeetingBookingRepeatSeries
	if whole && series == "" {
		return chatAnswer{Status: chatNotRepeating, Meeting: &shown}
	}
	if m.JoinState != "" && !whole {
		return chatAnswer{Status: chatAlreadyJoining, Meeting: &shown} // waiting for it, or in it, already
	}
	req := meetingwire.MeetingBookingRequest{Provider: m.Provider, EventID: m.EventID, Repeat: repeat, Passcode: passcode}
	now := s.clock()
	live := m.JoinState == "" && m.BookingID == "" && !m.Start.After(now) && m.End.After(now)
	if live && !(whole && s.seriesBooked(m.Provider, series)) {
		// Going on now, and no booking hands it over: joined at once, and a series booked from the next one (Book
		// leaves the one the assistant is at). A booking that covers it, or a series booked already that left this one
		// out (skipped, or tried), is answered as it is (Book below): never joined behind it.
		j, err := s.Join(ctx, meetingwire.MeetingJoinRequest{Provider: m.Provider, EventID: m.EventID, Passcode: passcode})
		if err != nil {
			return c.refuse(err)
		}
		j = c.join(j)
		a := chatAnswer{Status: joinStatus(j), Meeting: &shown, Join: &j}
		if !whole {
			return a
		}
		r, err := s.book(ctx, Booking(meetingwire.MeetingBookingSourceChat, req))
		if err != nil {
			x := c.refusal(err)
			a.SeriesRefused = &x
			return a
		}
		b := r.booking
		if j.State != meetingwire.MeetingJoinStateJoined && j.State != meetingwire.MeetingJoinStateWaiting {
			// Not joined now (refused, or the assistant is busy): the series goes on from the next one, never trying
			// this one again behind the owner's back.
			if skipped, err := s.Skip(ctx, b.ID, m.EventID); err != nil {
				x := c.refusal(err)
				a.SkipRefused = &x
			} else {
				b = skipped
			}
		}
		b = c.booking(b)
		a.Booking, a.Replaced = &b, c.bookings(r.folded)
		return a
	}
	r, err := s.book(ctx, Booking(meetingwire.MeetingBookingSourceChat, req))
	if err != nil {
		return c.refuse(err)
	}
	a := c.booked(r)
	a.Meeting = &shown
	return a
}

// seriesBooked reports whether a series booking of the account now covers provider's series.
func (s *Service) seriesBooked(provider meetingwire.MeetingProviderID, series meetingwire.MeetingSeriesID) bool {
	snap := s.snapshot()
	if snap == nil || series == "" {
		return false
	}
	for _, b := range snap.bookings {
		if b.series() && b.Provider == provider && b.Series == series && snap.shown(b) {
			return true
		}
	}
	return false
}

// ---- meeting_bookings ----

func (s *Service) chatBookings(ctx context.Context, c chatCall, args json.RawMessage) chatAnswer {
	var none struct{}
	if !chatArgs(args, &none) {
		return c.refuse(meetingwire.ErrBadInput)
	}
	out, err := s.Bookings(ctx)
	if err != nil {
		return c.refuse(err)
	}
	n := min(len(out.Bookings), chatListMax)
	list := append([]meetingwire.MeetingBooking{}, c.bookings(out.Bookings[:n])...)
	return chatAnswer{Status: chatOK, Bookings: &list, Truncated: len(out.Bookings) > n}
}

// ---- meeting_cancel ----

type chatCancelArgs struct {
	BookingID string `json:"booking_id"`
	EventID   string `json:"event_id"`
	Scope     string `json:"scope"`
}

// The scopes of a cancel: one meeting (a once booking's, or one meeting of a series), or a whole series.
const (
	scopeMeeting = "meeting"
	scopeSeries  = "series"
)

func (s *Service) chatCancel(ctx context.Context, c chatCall, args json.RawMessage) chatAnswer {
	var in chatCancelArgs
	if !chatArgs(args, &in) {
		return c.refuse(meetingwire.ErrBadInput)
	}
	id := meetingwire.MeetingBookingID(strings.TrimSpace(in.BookingID))
	event := meetingwire.MeetingEventID(strings.TrimSpace(in.EventID))
	scope := strings.TrimSpace(in.Scope)
	if id == "" || (scope != scopeMeeting && scope != scopeSeries) {
		return c.refuse(meetingwire.ErrBadInput)
	}
	all, err := s.Bookings(ctx)
	if err != nil {
		return c.refuse(err)
	}
	i := slices.IndexFunc(all.Bookings, func(b meetingwire.MeetingBooking) bool { return b.ID == id })
	if i < 0 {
		return c.refuse(meetingwire.ErrNotFound)
	}
	b := c.booking(all.Bookings[i])
	switch {
	case scope == scopeSeries && b.Repeat != meetingwire.MeetingBookingRepeatSeries:
		return chatAnswer{Status: chatNotSeries, Booking: &b} // it covers one meeting: nothing wider is cancelled
	case scope == scopeMeeting && b.Repeat == meetingwire.MeetingBookingRepeatSeries:
		if err := s.skippable(ctx, b, event); err != nil {
			return c.refuse(err)
		}
		skipped, err := s.Skip(ctx, id, event)
		if err != nil {
			return c.refuse(err)
		}
		skipped = c.booking(skipped)
		return chatAnswer{Status: chatSkipped, Booking: &skipped}
	case scope == scopeMeeting && event != "" && (b.Next == nil || b.Next.EventID != event):
		return c.refuse(meetingwire.ErrNotFound) // the booking covers another meeting than the one named (or a link)
	}
	if _, err := s.Cancel(ctx, id, b.Repeat); err != nil {
		return c.refuse(err) // booking_changed: it is not what was read a moment ago, so nothing is cancelled
	}
	return chatAnswer{Status: chatCancelled, Booking: &b}
}

// skippable checks that series booking b (as shown) has the meeting event names, or a next one when none is named:
// its next, or one of its series' meetings that is not over. meetingwire.ErrNotFound when not: nothing is skipped.
func (s *Service) skippable(ctx context.Context, b meetingwire.MeetingBooking, event meetingwire.MeetingEventID) error {
	switch {
	case b.Next != nil && b.Next.EventID != "" && (event == "" || event == b.Next.EventID):
		return nil
	case event == "":
		return meetingwire.ErrNotFound // no next meeting known
	}
	snap := s.snapshot()
	if snap == nil || snap.bookings[b.ID] == nil {
		return meetingwire.ErrNotFound
	}
	series := snap.bookings[b.ID].Series
	bd, err := s.readyProvider(b.Provider)
	if err != nil {
		return err
	}
	o, err := s.occurrence(ctx, bd, event)
	switch {
	case errors.Is(err, meetingwire.ErrNotFound), err == nil && (o.o.Series != series || !o.o.End.After(s.clock())):
		return meetingwire.ErrNotFound
	case err != nil:
		return err
	}
	return nil
}

// ---- reading the calendar ----

// chatFind is the owner's meetings that overlap from..to (with those going on now when from is not ahead), and the
// calendars that are not ready: the one-tap authorization is asked for one the owner has not allowed (or the one open
// is given again).
func (s *Service) chatFind(ctx context.Context, c chatCall, from, to time.Time) ([]meetingwire.MeetingOccurrence, []chatCalendar, error) {
	read := later(from, s.clock())
	days := int((to.Sub(read) + 24*time.Hour - 1) / (24 * time.Hour))
	up, err := s.Upcoming(ctx, from, min(max(days, 1), maxDays))
	if err != nil {
		return nil, nil, err
	}
	var cals []chatCalendar
	for _, p := range up.Providers {
		switch p.Calendar {
		case meetingwire.MeetingCalendarAccessReady:
			continue
		case meetingwire.MeetingCalendarAccessNeedsGrant:
			cal := chatCalendar{Provider: p.Provider, Access: p.Calendar, GrantLink: p.GrantLink}
			if !p.GrantPending || p.GrantLink == "" {
				grant, err := s.AskCalendarGrant(ctx, p.Provider)
				if err != nil {
					r := c.refusal(err)
					cal.Refused = &r
				} else {
					cal.GrantLink, cal.GrantAsked = grant.Link, true
				}
			}
			cals = append(cals, cal)
		default:
			cals = append(cals, chatCalendar{Provider: p.Provider, Access: p.Calendar})
		}
	}
	var out []meetingwire.MeetingOccurrence
	for _, m := range up.Events {
		if m.End.After(from) && m.Start.Before(to) {
			out = append(out, m)
		}
	}
	return out, cals, nil
}

// calendarsStatus is a calendar answer's status: a calendar to allow first, one that cannot be read here when nothing
// was found, else ok.
func calendarsStatus(cals []chatCalendar, found bool) string {
	for _, cal := range cals {
		if cal.Access == meetingwire.MeetingCalendarAccessNeedsGrant {
			return chatNeedsGrant
		}
	}
	if len(cals) > 0 && !found {
		return chatNoCalendar
	}
	return chatOK
}

// listed is occurrence o of provider as the owner's meetings list it at now (as Upcoming does).
func listed(provider meetingwire.MeetingProviderID, o meetingwire.Occurrence, now time.Time) meetingwire.MeetingOccurrence {
	return meetingwire.MeetingOccurrence{Provider: provider, EventID: o.Event, Title: o.Title, Start: o.Start, End: o.End,
		MeetingDisplay: o.Display, IsOrganizer: o.IsOrganizer, OrganizerName: o.OrganizerName, InProgress: !o.Start.After(now),
		Private: o.Private, Repeating: o.Series != ""}
}

// ---- the answers ----

// booked is Book's answer: booked (made now), already_booked, or passcode_changed (already booked, with the passcode
// given now), and the once bookings a series took over.
func (c chatCall) booked(r booked) chatAnswer {
	status := chatBooked
	switch {
	case r.passcodeChanged:
		status = chatPasscodeChanged
	case !r.made:
		status = chatAlreadyBooked
	}
	b := c.booking(r.booking)
	return chatAnswer{Status: status, Booking: &b, Replaced: c.bookings(r.folded)}
}

// joinStatus is a join's answer: joined, waiting for the meeting to start, or not joined (the provider's reason).
func joinStatus(j meetingwire.MeetingJoin) string {
	switch j.State {
	case meetingwire.MeetingJoinStateJoined:
		return chatJoined
	case meetingwire.MeetingJoinStateWaiting:
		return chatWaiting
	}
	return chatJoinFailed
}

// refusal is err as the routes refuse it (writeMeetingsErr in extmgr): its code, and its reason in the owner's language.
func (c chatCall) refusal(err error) chatRefusal {
	code, key := meetingwire.MeetingsErrorCodeCalendarFailed, "hub-meetings.err_calendar"
	switch {
	case errors.Is(err, meetingwire.ErrOff):
		code, key = meetingwire.MeetingsErrorCodeMeetingsOff, "hub-meetings.err_off"
	case errors.Is(err, meetingwire.ErrBadInput):
		code, key = meetingwire.MeetingsErrorCodeInvalidRequest, "hub-meetings.err_input"
	case errors.Is(err, meetingwire.ErrNotFound):
		code, key = meetingwire.MeetingsErrorCodeNotFound, "hub-meetings.err_not_found"
	case errors.Is(err, meetingwire.ErrGrantUnavailable):
		code, key = meetingwire.MeetingsErrorCodeCalendarGrantUnavailable, "hub-meetings.err_grant_unavailable"
	case errors.Is(err, meetingwire.ErrNotReady), errors.Is(err, meetingwire.ErrAccountChanged):
		code, key = meetingwire.MeetingsErrorCodeUnavailable, "hub-meetings.err_unavailable"
	case errors.Is(err, meetingwire.ErrChanged):
		code, key = meetingwire.MeetingsErrorCodeBookingChanged, "hub-meetings.err_changed"
	case errors.Is(err, meetingwire.ErrLimit):
		code, key = meetingwire.MeetingsErrorCodeLimitReached, "hub-meetings.err_limit"
	}
	return chatRefusal{Code: string(code), Message: i18n.T(c.lang, key)}
}

func (c chatCall) refuse(err error) chatAnswer {
	r := c.refusal(err)
	return chatAnswer{Status: chatRefused, Code: r.Code, Message: r.Message}
}

// occurrence, booking and join are a meeting, a booking and a join with their times in the owner's time zone.
func (c chatCall) occurrence(m meetingwire.MeetingOccurrence) meetingwire.MeetingOccurrence {
	m.Start, m.End = m.Start.In(c.loc), m.End.In(c.loc)
	m.Overlaps = slices.Clone(m.Overlaps)
	return m
}

func (c chatCall) booking(b meetingwire.MeetingBooking) meetingwire.MeetingBooking {
	b.CreatedAt = b.CreatedAt.In(c.loc)
	if b.Next != nil {
		next := *b.Next
		next.Start = next.Start.In(c.loc)
		if !next.End.IsZero() {
			next.End = next.End.In(c.loc)
		}
		b.Next = &next
	}
	b.Overlaps = slices.Clone(b.Overlaps)
	return b
}

func (c chatCall) bookings(bs []meetingwire.MeetingBooking) []meetingwire.MeetingBooking {
	var out []meetingwire.MeetingBooking
	for _, b := range bs {
		out = append(out, c.booking(b))
	}
	return out
}

func (c chatCall) join(j meetingwire.MeetingJoin) meetingwire.MeetingJoin {
	if !j.GiveUpAt.IsZero() {
		j.GiveUpAt = j.GiveUpAt.In(c.loc)
	}
	return j
}

func (c chatCall) stamp(t time.Time) string { return t.In(c.loc).Format(time.RFC3339) }

// ---- reading the arguments ----

// chatArgs reads a tool's JSON arguments into out (none: as they are).
func chatArgs(args json.RawMessage, out any) bool {
	raw := strings.TrimSpace(string(args))
	return raw == "" || raw == "null" || json.Unmarshal(args, out) == nil
}

// The forms of a time without an offset, read in the owner's time zone.
var localLayouts = []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"}

// when reads a time: RFC 3339, a date and time without an offset, or a day alone (its start; with end, the start of
// the day after), in the owner's time zone. Empty is the zero time.
func (c chatCall) when(raw string, end bool) (t time.Time, day bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, false, nil
	}
	for _, layout := range localLayouts {
		if t, err := time.ParseInLocation(layout, raw, c.loc); err == nil {
			return t, false, nil
		}
	}
	if t, err := time.ParseInLocation(time.DateOnly, raw, c.loc); err == nil {
		if end {
			t = t.AddDate(0, 0, 1)
		}
		return t, true, nil
	}
	return time.Time{}, false, meetingwire.ErrBadInput
}

// window is from..to as given: from defaults to now (the meetings going on then included), to to 14 days after from;
// at most 38 days.
func (c chatCall) window(now time.Time, fromRaw, toRaw string) (from, to time.Time, err error) {
	if from, _, err = c.when(fromRaw, false); err != nil {
		return from, to, err
	}
	if to, _, err = c.when(toRaw, true); err != nil {
		return from, to, err
	}
	if from.IsZero() {
		from = now
	}
	if to.IsZero() {
		to = later(from, now).Add(defaultDays * 24 * time.Hour)
	}
	if !to.After(from) {
		return from, to, meetingwire.ErrBadInput
	}
	if latest := later(from, now).Add(maxDays * 24 * time.Hour); to.After(latest) {
		to = latest
	}
	return from, to, nil
}

// titleWords are the words a title is looked for by, lower-cased.
func titleWords(title string) []string { return strings.Fields(strings.ToLower(title)) }

// titleHasAll reports whether title holds every word.
func titleHasAll(title string, words []string) bool {
	title = strings.ToLower(title)
	for _, w := range words {
		if !strings.Contains(title, w) {
			return false
		}
	}
	return true
}

// sameMinute reports whether a and b are in the same minute.
func sameMinute(a, b time.Time) bool { return a.Truncate(time.Minute).Equal(b.Truncate(time.Minute)) }
