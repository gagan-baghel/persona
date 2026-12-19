package northstar

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/feedwindow"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The north-star readout (docs/assistant/north-star.md): how often the owner was interrupted, and how often the main
// conversation and the leader conversations could be started or resumed. Read-only over what the manager records anyway:
// the interactions' first-dispatch markers (#4443, confirmation_metrics.go), the work events (session_work_events) and
// the scheduled runs. Recording adds two work events and one setting, no table:
//
//   - notifyEvent: a notify_user call, when it is sent; one that no device took says why (detail "missed").
//   - sendEvent: a start or a resume of the main or a leader conversation and how it went, from the manager's own sends
//     (call) and from an app's message the hub sent (ConversationSent).
//   - northStarSinceKey: when this build began recording, so what lies before it reads as unknown, not zero.

const (
	notifyEvent       = "notify_user"
	sendEvent         = "conversation_send"
	northStarSinceKey = "assistant.north_star_since"

	// The interruption categories.
	nsAskUser       = "ask_user"
	nsActionCard    = "action_card"
	nsNotifyUser    = "notify_user"
	nsAuthorization = "authorization"
	nsUrgentCall    = "urgent_call" // a matter that rang the owner's phone (assistant/urgentcall), once however often it rang

	// Where an interruption came from.
	nsFromDot     = "dot" // the main conversation or a leader conversation
	FromTask      = "task"
	nsFromSession = "session"

	// The roles of the conversations whose availability is read.
	RoleMain = "main"
	RoleDot  = "dot"

	// Where an attempt was recorded.
	originManager      = "manager"       // the manager's own send (relays, supervision, scheduled runs, new chats)
	OriginApp          = "app"           // an app's message the hub sent (ConversationSent)
	originScheduledRun = "scheduled_run" // assistant.runs, before recording began
	originAppOps       = "app_ops"       // the hub's client_ops, before recording began (the command only)

	OutcomeOK      = "ok"
	OutcomeFailed  = "failed"
	OutcomeUnknown = "unknown"
)

var nsCategories = []string{nsAskUser, nsActionCard, nsNotifyUser, nsAuthorization, nsUrgentCall}

// northStarSince is the setting saying when recording began, and by which build.
type northStarSince struct {
	At    time.Time `json:"at"`
	Build string    `json:"build,omitempty"`
}

// RecordingStarted notes, once for the database, when this build began recording (northStarSinceKey). A read or write
// that fails at start is tried again before each record (RecordingNoted), so RecordingSince never stays empty while
// records are being kept.
func (c *Component) RecordingStarted(ctx context.Context) {
	st := c.host.Store()
	if st == nil {
		return
	}
	var v northStarSince
	ok, err := st.Setting(ctx, northStarSinceKey, &v)
	if err != nil {
		c.host.Logf("north star: read %s: %v", northStarSinceKey, err)
		return
	}
	if !ok {
		if err := st.PutSetting(ctx, northStarSinceKey, northStarSince{At: time.Now().UTC(), Build: c.host.Build()}); err != nil {
			c.host.Logf("north star: save %s: %v", northStarSinceKey, err)
			return
		}
	}
	c.northStarOn.Store(true)
}

// RecordingNoted makes sure recording's start is saved before a record is kept.
func (c *Component) RecordingNoted() {
	if c.northStarOn.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.host.HistoryTimeout())
	defer cancel()
	c.RecordingStarted(ctx)
}

// ---- recording ----

// convRoles is which conversations availability reads: the main one and the registered leader conversations.
type convRoles struct {
	Main    string   `json:"main"`
	Leaders []string `json:"leaders"`
}

func (r convRoles) of(session string) string {
	switch {
	case session == "":
		return ""
	case session == r.Main:
		return RoleMain
	case slices.Contains(r.Leaders, session):
		return RoleDot
	}
	return ""
}

// rolesNow reads the registry as stored ("assistant"), not through the hub's defaults: the readout runs without a hub too.
func rolesNow(ctx context.Context, st interface {
	Setting(context.Context, string, any) (bool, error)
}) (convRoles, error) {
	var r convRoles
	_, err := st.Setting(ctx, settingsKey, &r)
	return r, err
}

// recordSendEvent keeps one start or resume of a main or leader conversation (sendEvent). main says the manager sent it
// with is_main (a new main conversation has no id yet when its start fails).
func (c *Component) recordSendEvent(ctx context.Context, machine, session, op, origin string, main bool, outcome, code, msg string) {
	st := c.host.Store()
	role := ""
	if main {
		role = RoleMain
	}
	if st != nil && role == "" {
		readCtx, cancel := context.WithTimeout(ctx, c.host.HistoryTimeout())
		r, err := rolesNow(readCtx, st)
		cancel()
		if err != nil {
			c.host.Logf("north star: roles: %v", err)
			return
		}
		role = r.of(session)
	}
	if role == "" {
		return
	}
	c.RecordingNoted()
	detail := map[string]any{"op": op, "origin": origin, "role": role, "outcome": outcome, "build": c.host.Build()}
	if outcome == OutcomeFailed {
		detail["reason"] = sendReason(code, msg)
		detail["error"] = textfmt.Clip(textfmt.OneLine(msg), 200)
	}
	c.host.WorkEventNow(ctx, machine, session, sendEvent, detail)
}

// RecordSend is the synchronous write for a hub report on its caller's stack.
func (c *Component) RecordSend(ctx context.Context, r assistantwire.ConversationSent, outcome string) {
	c.recordSendEvent(ctx, r.MachineID, r.SessionID, "resume", OriginApp, false, outcome, r.Code, r.Error)
}

// RecordManagerSend is call's: the manager's own assistant.send to machine, with params p and the node's answer (or
// the manager's own refusal before it was sent, such as a launcher out of the computer's scope).
func (c *Component) RecordManagerSend(machine string, p map[string]any, res []byte, err error) {
	id, _ := p["session_id"].(string)
	op := "resume"
	if id == "" {
		op = "start"
		// A start names its new conversation up front when it can; a failed one has no answer to read it from.
		if id, _ = p["new_session_id"].(string); id == "" {
			var out struct {
				SessionID string `json:"session_id"`
			}
			_ = json.Unmarshal(res, &out)
			id = out.SessionID
		}
	}
	main, _ := p["is_main"].(bool)
	outcome, code, msg := OutcomeOK, "", ""
	if err != nil {
		outcome, code, msg = OutcomeFailed, ErrCode(err), err.Error()
	}
	c.RecordSendAsync(machine, id, op, originManager, main, outcome, code, msg)
}

// RecordSendAsync keeps a start or resume in the background (StartEventWrite), so the send it follows does not wait
// for the record.
func (c *Component) RecordSendAsync(machine, session, op, origin string, main bool, outcome, code, msg string) {
	c.host.StartEventWrite(func() {
		// Role lookup and the final write are one accepted unit: teardown must not cut it in half at a second scheduling gate.
		c.recordSendEvent(context.Background(), machine, session, op, origin, main, outcome, code, msg)
	})
}

// ErrCode is the code a failed send's record keeps: the manager's RPC error code, else the node's (apierr.NodeCode).
func ErrCode(err error) string {
	var re *rpc.Error
	if errors.As(err, &re) && re.Code != "" {
		return re.Code
	}
	return apierr.NodeCode(err)
}

// RecordNotify keeps a notify_user call (notifyEvent): its task, whether it came from a test probe's directory, and
// why no device took it when none did (missed, notifyMissed; "" when one did or the hub did not say).
func (c *Component) RecordNotify(ctx context.Context, machine, session, missed string) {
	detail := map[string]any{}
	if missed != "" {
		detail["missed"] = missed
	}
	if id, ok := c.host.SessionTodo(ctx, machine, session); ok {
		detail["todo"] = id
	}
	if conv, ok := c.host.Session(ctx, machine, session); ok && ProbeDir(conv.Cwd) {
		detail["probe"] = true
	}
	c.RecordingNoted()
	c.host.WorkEvent(machine, session, notifyEvent, detail)
}

// sendReason groups a failed start or resume by why it failed.
func sendReason(code, msg string) string {
	m := strings.ToLower(msg)
	switch {
	case strings.Contains(m, "no conversation found"):
		return "conversation_not_found"
	case code == "timeout" || strings.Contains(m, "deadline exceeded") || strings.Contains(m, "timed out"):
		return "timeout"
	case code == "node_unreachable" || code == "offline" || code == "machine_offline" || code == "node_closed" ||
		strings.Contains(m, "offline"):
		return "machine_offline"
	case strings.Contains(m, "context canceled"):
		return "cancelled"
	case code != "" && code != "internal":
		return code
	}
	return "internal"
}

// ProbeDir: a card or notification from a session in a temporary directory, where local tests and live probes run.
func ProbeDir(cwd string) bool {
	if cwd == "" {
		return false
	}
	c := path.Clean(cwd)
	for _, root := range []string{"/tmp", "/private/tmp", "/var/folders", strings.TrimRight(os.TempDir(), "/")} {
		if root != "" && root != "." && (c == root || strings.HasPrefix(c, root+"/")) {
			return true
		}
	}
	return false
}

// ---- reading ----

// ReadoutStore is what the readout reads.
type ReadoutStore interface {
	Setting(context.Context, string, any) (bool, error)
	NorthStarCards(context.Context, time.Time, time.Time) ([]db.NorthStarCard, error)
	WorkEventsBetween(context.Context, time.Time, time.Time, []string) ([]db.WorkEvent, error)
}

// Readout is GET /api/v1/assistant/north-star's answer (docs/assistant/north-star.md "HTTP contract").
type Readout struct {
	Date     string    `json:"date"`
	TimeZone string    `json:"time_zone"`
	Since    time.Time `json:"since"`
	Until    time.Time `json:"until"`
	// RecordingSince: when this manager's build began recording notify_user calls, conversation sends and (with migration
	// 0504) card dispatch; nil when it never did. What lies before it is unknown, never zero.
	RecordingSince *time.Time    `json:"recording_since"`
	RecordingBuild string        `json:"recording_build,omitempty"`
	Interruptions  Interruptions `json:"interruptions"`
	Availability   Availability  `json:"availability"`
	// ProactiveSync is the current-day active-direction coverage gauge; omitted for historical/yesterday/weekly reads
	// because only the latest progress state is stored. Filled only when northStarQuery.SyncAt is non-zero.
	ProactiveSync *assistantwire.ProactiveSync `json:"proactive_sync,omitempty"`
}

// proactiveSyncWindow is the same 24-hour freshness rule the leader brief uses for a latest progress report.
const proactiveSyncWindow = 24 * time.Hour

// Interruptions counts what reached the owner, by category, and lists apart what did not count.
type Interruptions struct {
	// Total counts every category's known interruptions. Partial: part of the window is before recording began, so
	// the real number may be higher (unknown says by how many cards at least, notify_user is not knowable there).
	Total      int                           `json:"total"`
	Partial    bool                          `json:"partial"`
	Categories map[string]*InterruptCategory `json:"categories"`
	Excluded   InterruptExcluded             `json:"excluded"`
	Sources    []InterruptSource             `json:"sources"`
	// RepeatedSources counts source rows with Count >= 2 and RepeatedItems is sum(Count - 1) over them (repeatTally).
	RepeatedSources int `json:"repeated_sources"`
	RepeatedItems   int `json:"repeated_items"`
	// PendingAuthorization counts authorization cards dispatched in the window but unresolved at its end.
	PendingAuthorization assistantwire.PendingAuthBacklog `json:"pending_authorization"`
}

// InterruptCategory is one category: what reached the owner, by source and card kind, and the cards from before
// recording began (unknown: whether they reached the owner was never marked).
type InterruptCategory struct {
	Count    int            `json:"count"`
	BySource map[string]int `json:"by_source"`
	ByKind   map[string]int `json:"by_kind"`
	Unknown  int            `json:"unknown"`
}

// InterruptExcluded is what is never an interruption: cards a supervisor took first (routed; held: never told to the
// owner; escalated: passed up), cards a standing authorization answered, and local test probes.
type InterruptExcluded struct {
	SupervisorRouted    int `json:"supervisor_routed"`
	SupervisorHeld      int `json:"supervisor_held"`
	SupervisorEscalated int `json:"supervisor_escalated"`
	AutoAuthorized      int `json:"auto_authorized"`
	Probe               int `json:"probe"`
	// NotifyMissed counts the notify_user calls no device took when they were made, by why (notifyMissed): the hub
	// handed them to no phone, computer or browser, so they did not interrupt the owner.
	NotifyMissed map[string]int `json:"notify_missed"`
	// CallSkipped counts the urgent calls that did not ring, by why (urgentcall/urgent_call_tool.go's gates, or no phone
	// could take it): each went out as a P0 notification instead, counted under notify_user when a device took it.
	CallSkipped map[string]int `json:"call_skipped"`
}

// InterruptSource is one source's count in one category.
type InterruptSource struct {
	Category  string `json:"category"`
	Source    string `json:"source"`
	Kind      string `json:"kind"`
	MachineID string `json:"machine_id"`
	SessionID string `json:"session_id"`
	TodoID    string `json:"todo_id,omitempty"`
	Title     string `json:"title,omitempty"`
	Count     int    `json:"count"`
}

// Tally is a set of attempts. Rate is OK / Attempts (an unknown outcome is no success), nil without attempts.
type Tally struct {
	Attempts int      `json:"attempts"`
	OK       int      `json:"ok"`
	Failed   int      `json:"failed"`
	Unknown  int      `json:"unknown"`
	Rate     *float64 `json:"rate"`
}

func (t *Tally) add(outcome string) {
	t.Attempts++
	switch outcome {
	case OutcomeOK:
		t.OK++
	case OutcomeFailed:
		t.Failed++
	default:
		t.Unknown++
	}
	r := float64(t.OK) / float64(t.Attempts)
	t.Rate = &r
}

// Availability is the starts and resumes of the main and leader conversations.
type Availability struct {
	Tally
	Conversations []AvailabilityConversation `json:"conversations"`
	ByOp          map[string]*Tally          `json:"by_op"`
	ByRole        map[string]*Tally          `json:"by_role"`
	ByOrigin      map[string]*Tally          `json:"by_origin"`
	ByBuild       map[string]*Tally          `json:"by_build"`
	Failures      []FailureReason            `json:"failures"`
	// FailuresByRole is the command's internal weekly aggregation seam; the daily JSON keeps its existing shape.
	FailuresByRole map[string]map[string]int `json:"-"`
	Split          *AvailabilitySplit        `json:"split,omitempty"`
	// Gaps name what the window cannot see (docs/assistant/north-star.md "Coverage").
	Gaps []string `json:"gaps"`
}

// AvailabilityConversation is a conversation read: the main one or a leader's.
type AvailabilityConversation struct {
	SessionID string `json:"session_id"`
	Role      string `json:"role"`
}

// FailureReason is how many attempts failed for one reason.
type FailureReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// AvailabilitySplit is the attempts before and from a time (a deployment).
type AvailabilitySplit struct {
	At     time.Time `json:"at"`
	Before Tally     `json:"before"`
	After  Tally     `json:"after"`
}

// northStarQuery is what to read: [Since, Until], Split (zero: none), and the day's name in Loc.
type northStarQuery struct {
	Since, Until, Split time.Time
	Loc                 *time.Location
	// Extra are attempts a caller found elsewhere (the command's hub client_ops), from before recording began.
	Extra []nsAttempt
	// SyncAt non-zero also fills the current-state ProactiveSync gauge. Callers pass it only for a current-day read;
	// a past day, the yesterday comparison and weekly leave it zero so the latest state is never read as history.
	SyncAt time.Time
}

// nsAttempt is one start or resume.
type nsAttempt struct {
	At                          time.Time
	SessionID, Role, Op, Origin string
	Build, Outcome, Reason      string
}

// readNorthStar is the readout (northStarAt without a Component: the command's too).
func readNorthStar(ctx context.Context, st ReadoutStore, q northStarQuery) (Readout, error) {
	ns := Readout{Date: q.Since.In(q.Loc).Format(time.DateOnly), TimeZone: q.Loc.String(), Since: q.Since, Until: q.Until}
	var since northStarSince
	ok, err := st.Setting(ctx, northStarSinceKey, &since)
	if err != nil {
		return ns, err
	}
	if ok && !since.At.IsZero() {
		at := since.At
		ns.RecordingSince, ns.RecordingBuild = &at, since.Build
	}
	recorded := func(t time.Time) bool { return ns.RecordingSince != nil && !t.Before(*ns.RecordingSince) }
	roles, err := rolesNow(ctx, st)
	if err != nil {
		return ns, err
	}
	cards, err := st.NorthStarCards(ctx, q.Since, q.Until)
	if err != nil {
		return ns, err
	}
	events, err := st.WorkEventsBetween(ctx, q.Since, q.Until, []string{notifyEvent, sendEvent, "ask_routed", "ask_escalated", urgentcall.CallEvent, urgentcall.SkippedEvent})
	if err != nil {
		return ns, err
	}
	ns.Interruptions = interruptions(q, roles, cards, events, recorded)
	var runs []struct {
		Phase     assistantwire.ScheduleRunPhase `json:"phase"`
		At        time.Time                      `json:"at"`
		Status    string                         `json:"status"`
		SessionID string                         `json:"session_id"`
		Error     string                         `json:"error"`
	}
	if _, err := st.Setting(ctx, schedule.RunsKey, &runs); err != nil {
		return ns, err
	}
	var attempts []nsAttempt
	truncated := len(runs) >= schedule.MaxRuns && !recorded(q.Since)
	for _, r := range runs {
		if r.At.Before(q.Since) {
			truncated = false // the kept runs reach back past the window's start
		}
		role := roles.of(r.SessionID)
		if r.Phase.Unresolved() || role == "" || r.At.Before(q.Since) || r.At.After(q.Until) || recorded(r.At) || (r.Status != schedule.RunOK && r.Status != schedule.RunFailed) {
			continue
		}
		a := nsAttempt{At: r.At, SessionID: r.SessionID, Role: role, Op: "resume", Origin: originScheduledRun, Outcome: OutcomeOK}
		if r.Status == schedule.RunFailed {
			a.Outcome, a.Reason = OutcomeFailed, sendReason("", r.Error)
		}
		attempts = append(attempts, a)
	}
	for _, a := range q.Extra {
		if !recorded(a.At) {
			attempts = append(attempts, a)
		}
	}
	for _, e := range events {
		if e.Kind != sendEvent {
			continue
		}
		str := func(k string) string { v, _ := e.Detail[k].(string); return v }
		role := cmp.Or(str("role"), roles.of(e.SessionID))
		if role == "" {
			continue
		}
		attempts = append(attempts, nsAttempt{At: e.At, SessionID: e.SessionID, Role: role, Op: str("op"), Origin: str("origin"),
			Build: str("build"), Outcome: str("outcome"), Reason: str("reason")})
	}
	ns.Availability = northStarAvailability(q, roles, attempts, ns.RecordingSince)
	if truncated {
		ns.Availability.Gaps = append(ns.Availability.Gaps, "scheduled_runs_truncated") // only the newest maxRuns are kept
	}
	if !q.SyncAt.IsZero() {
		ps, err := readProactiveSync(ctx, st, roles, q.SyncAt)
		if err != nil {
			return ns, err
		}
		ns.ProactiveSync = ps
	}
	return ns, nil
}

// readProactiveSync loads the latest direction state and stuck reports and derives the as-of coverage gauge.
func readProactiveSync(ctx context.Context, st ReadoutStore, roles convRoles, asOf time.Time) (*assistantwire.ProactiveSync, error) {
	var dirs map[string]*direction
	found, err := st.Setting(ctx, settings.DirectionsKey, &dirs)
	if err != nil {
		return nil, err
	}
	if dirs == nil {
		dirs = map[string]*direction{}
	}
	var told leaderReportsTold
	if _, err := st.Setting(ctx, leaderReportsKey, &told); err != nil {
		return nil, err
	}
	return proactiveSyncAt(asOf, roles, dirs, found, told.Stuck), nil
}

// proactiveSyncAt is the pure caliber behind ProactiveSync. The denominator is the registered leaders, defensively
// excluding one marked ended; coverage is a latest Progress.At strictly inside (asOf-24h, asOf].
func proactiveSyncAt(asOf time.Time, roles convRoles, dirs map[string]*direction, directionsFound bool, stuck map[string]time.Time) *assistantwire.ProactiveSync {
	ps := &assistantwire.ProactiveSync{WindowHours: int(proactiveSyncWindow / time.Hour), AsOf: asOf, Rows: []assistantwire.DirectionSync{}}
	if !directionsFound {
		ps.Unknown = true
	}
	cutoff := asOf.Add(-proactiveSyncWindow)
	ids := make([]string, 0, len(roles.Leaders))
	for _, id := range roles.Leaders {
		if d := dirs[id]; d != nil && d.EndedAt != nil {
			continue // still registered but already marked ended: not an active direction
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	ps.Directions = len(ids)
	for _, id := range ids {
		row := assistantwire.DirectionSync{SessionID: wireids.SessionID(id)}
		if d := dirs[id]; d != nil && d.Progress != nil {
			at := d.Progress.At
			row.LastProgressAt = at
			if at.After(cutoff) && !at.After(asOf) { // strictly newer than exactly-24h, and no future clock skew
				row.Covered24h = true
				ps.Covered++
				if strings.TrimSpace(d.Progress.NeedsYou) != "" {
					row.NeedsYou = true
					ps.NeedsYou++
				}
			}
		}
		ps.Rows = append(ps.Rows, row)
	}
	if !ps.Unknown && ps.Directions > 0 {
		r := float64(ps.Covered) / float64(ps.Directions)
		ps.Rate = &r
	}
	for _, at := range stuck {
		if at.After(cutoff) && !at.After(asOf) {
			ps.StuckReported24h++
		}
	}
	return ps
}

// authPendingAt says an authorization card was still awaiting the owner at the window end. A resolution after the end
// means it was pending then; with no resolved_at only an explicit pending status counts (not an abnormal terminal one).
func authPendingAt(c db.NorthStarCard, until time.Time) bool {
	if c.ResolvedAt != nil {
		return c.ResolvedAt.After(until)
	}
	return c.Status == "pending"
}

// repeatTally derives the two repeat totals from the already aggregated sources.
func repeatTally(sources []InterruptSource) (sourceKinds, extraItems int) {
	for _, src := range sources {
		if src.Count >= 2 {
			sourceKinds++
			extraItems += src.Count - 1
		}
	}
	return sourceKinds, extraItems
}

// waitAge renders a wait duration the briefing shows compactly: minutes under an hour, hours under two days, else days.
func waitAge(d time.Duration) string {
	switch {
	case d < time.Hour:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	case d < 48*time.Hour:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	default:
		return strconv.FormatInt(int64(d/(24*time.Hour)), 10) + "d"
	}
}

func interruptions(q northStarQuery, roles convRoles, cards []db.NorthStarCard, events []db.WorkEvent, recorded func(time.Time) bool) Interruptions {
	in := Interruptions{Categories: map[string]*InterruptCategory{}, Sources: []InterruptSource{},
		Excluded: InterruptExcluded{NotifyMissed: map[string]int{}, CallSkipped: map[string]int{}}}
	for _, c := range nsCategories {
		in.Categories[c] = &InterruptCategory{BySource: map[string]int{}, ByKind: map[string]int{}}
	}
	inWindow := func(t *time.Time) bool { return t != nil && !t.Before(q.Since) && !t.After(q.Until) }
	source := func(session, todo string) string {
		switch {
		case roles.of(session) != "":
			return nsFromDot
		case todo != "":
			return FromTask
		}
		return nsFromSession
	}
	type key struct{ category, source, kind, machine, session, todo string }
	counts := map[key]*InterruptSource{}
	count := func(category, kind, machine, session, todo, title string) {
		src := source(session, todo)
		c := in.Categories[category]
		c.Count++
		c.BySource[src]++
		c.ByKind[kind]++
		in.Total++
		k := key{category, src, kind, machine, session, todo}
		if counts[k] == nil {
			counts[k] = &InterruptSource{Category: category, Source: src, Kind: kind, MachineID: machine, SessionID: session, TodoID: todo}
		}
		counts[k].Count++
		if title != "" {
			counts[k].Title = title
		}
	}
	told := map[string]bool{}
	for _, c := range cards {
		category := nsActionCard
		switch {
		case c.Kind == proto.IxQuestion && c.ToolName == "ask_user":
			category = nsAskUser
		case c.Kind == proto.IxPermission || c.Kind == proto.IxPlan:
			category = nsAuthorization
		}
		kind := c.Kind
		if category == nsAskUser {
			kind = "ask_user"
		}
		if c.UserNotifiedAt != nil {
			told[c.ID] = true
		}
		switch {
		case inWindow(c.AutoAuthorizedAt):
			in.Excluded.AutoAuthorized++
		case inWindow(c.UserNotifiedAt) && ProbeDir(c.Cwd):
			in.Excluded.Probe++
		case inWindow(c.UserNotifiedAt):
			count(category, kind, c.MachineID, c.SessionID, c.TodoID, c.SessionTitle)
			if category == nsAuthorization && authPendingAt(c, q.Until) {
				in.PendingAuthorization.Count++
				if wait := int64(q.Until.Sub(*c.UserNotifiedAt) / time.Second); wait > in.PendingAuthorization.OldestWaitSeconds {
					in.PendingAuthorization.OldestWaitSeconds = wait
				}
			}
		case c.UserNotifiedAt == nil && c.AutoAuthorizedAt == nil && !c.CreatedAt.Before(q.Since) && !recorded(c.CreatedAt) && !ProbeDir(c.Cwd):
			in.Categories[category].Unknown++ // raised before its dispatch was marked: whether it reached the owner is not known
			in.Partial = true
		}
	}
	for _, e := range events {
		switch e.Kind {
		case "ask_routed":
			in.Excluded.SupervisorRouted++
			if id, _ := e.Detail["id"].(string); id != "" && !told[id] {
				in.Excluded.SupervisorHeld++
			}
		case "ask_escalated":
			in.Excluded.SupervisorEscalated++
		case notifyEvent:
			if probe, _ := e.Detail["probe"].(bool); probe {
				in.Excluded.Probe++
				continue
			}
			if missed, _ := e.Detail["missed"].(string); missed != "" {
				in.Excluded.NotifyMissed[missed]++
				continue
			}
			todo, _ := e.Detail["todo"].(string)
			count(nsNotifyUser, nsNotifyUser, e.MachineID, e.SessionID, todo, "")
		case urgentcall.CallEvent:
			if test, _ := e.Detail["test"].(bool); test {
				in.Excluded.Probe++ // Settings › Urgent calls › Test call
				continue
			}
			why, _ := e.Detail["why"].(string)
			count(nsUrgentCall, why, e.MachineID, e.SessionID, "", "")
		case urgentcall.SkippedEvent:
			if test, _ := e.Detail["test"].(bool); test {
				continue
			}
			reason, _ := e.Detail["reason"].(string)
			in.Excluded.CallSkipped[reason]++
		}
	}
	if !recorded(q.Since) {
		in.Partial = true // notify_user calls before recording began were never kept
	}
	for _, c := range counts {
		in.Sources = append(in.Sources, *c)
	}
	slices.SortFunc(in.Sources, func(a, b InterruptSource) int {
		return cmp.Or(b.Count-a.Count, strings.Compare(a.Category, b.Category), strings.Compare(a.SessionID, b.SessionID),
			strings.Compare(a.Kind, b.Kind), strings.Compare(a.TodoID, b.TodoID))
	})
	in.RepeatedSources, in.RepeatedItems = repeatTally(in.Sources)
	return in
}

func northStarAvailability(q northStarQuery, roles convRoles, attempts []nsAttempt, recordingSince *time.Time) Availability {
	av := Availability{Conversations: []AvailabilityConversation{}, ByOp: map[string]*Tally{}, ByRole: map[string]*Tally{},
		ByOrigin: map[string]*Tally{}, ByBuild: map[string]*Tally{}, Failures: []FailureReason{}, FailuresByRole: map[string]map[string]int{}, Gaps: []string{}}
	if roles.Main != "" {
		av.Conversations = append(av.Conversations, AvailabilityConversation{SessionID: roles.Main, Role: RoleMain})
	}
	for _, l := range roles.Leaders {
		av.Conversations = append(av.Conversations, AvailabilityConversation{SessionID: l, Role: RoleDot})
	}
	if !q.Split.IsZero() {
		av.Split = &AvailabilitySplit{At: q.Split}
	}
	tally := func(m map[string]*Tally, k string) *Tally {
		if m[k] == nil {
			m[k] = &Tally{}
		}
		return m[k]
	}
	reasons := map[string]int{}
	slices.SortStableFunc(attempts, func(a, b nsAttempt) int { return a.At.Compare(b.At) })
	for _, a := range attempts {
		av.add(a.Outcome)
		tally(av.ByOp, cmp.Or(a.Op, "unknown")).add(a.Outcome)
		tally(av.ByRole, a.Role).add(a.Outcome)
		tally(av.ByOrigin, cmp.Or(a.Origin, "unknown")).add(a.Outcome)
		tally(av.ByBuild, cmp.Or(a.Build, "before_recording")).add(a.Outcome)
		if a.Outcome == OutcomeFailed {
			reason := cmp.Or(a.Reason, "internal")
			reasons[reason]++
			if av.FailuresByRole[a.Role] == nil {
				av.FailuresByRole[a.Role] = map[string]int{}
			}
			av.FailuresByRole[a.Role][reason]++
		}
		if av.Split != nil {
			if a.At.Before(av.Split.At) {
				av.Split.Before.add(a.Outcome)
			} else {
				av.Split.After.add(a.Outcome)
			}
		}
	}
	for r, n := range reasons {
		av.Failures = append(av.Failures, FailureReason{Reason: r, Count: n})
	}
	slices.SortFunc(av.Failures, func(a, b FailureReason) int { return cmp.Or(b.Count-a.Count, strings.Compare(a.Reason, b.Reason)) })
	if recordingSince == nil || recordingSince.After(q.Since) {
		// Before recording began only the scheduled runs (and, in the command, the hub's recorded app messages) say
		// how a send went: the manager's relays, supervision messages and new-chat starts were not kept.
		av.Gaps = append(av.Gaps, "manager_sends_before_recording")
		if len(q.Extra) == 0 {
			av.Gaps = append(av.Gaps, "app_sends_before_recording")
		}
	}
	return av
}

// ---- the route and the briefing ----

// northStarAt reads the day of now in loc up to now, split at split (zero: none). syncAt non-zero fills the
// current-state proactive-sync gauge; callers pass the reading moment only for a current-day read.
func (c *Component) northStarAt(ctx context.Context, since, until, split time.Time, loc *time.Location, syncAt time.Time) (Readout, error) {
	st, ok := c.host.Store().(ReadoutStore)
	if !ok {
		return Readout{}, errNoNorthStar
	}
	return readNorthStar(ctx, st, northStarQuery{Since: since, Until: until, Split: split, Loc: loc, SyncAt: syncAt})
}

var errNoNorthStar = errors.New("no database to read the north star from")

// Routes: GET /api/v1/assistant/north-star[?date=YYYY-MM-DD][&split=RFC3339][&tz=Area/City] (full access).
// date is a day in the owner's time zone (default today, up to now); split cuts availability before and from a time.
func (c *Component) Routes() {
	c.host.Handle("GET /api/v1/assistant/north-star", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		loc := c.host.Location(r.Context())
		if tz := r.URL.Query().Get("tz"); tz != "" {
			l, err := time.LoadLocation(tz)
			if err != nil {
				apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-north_star.bad_query"))
				return
			}
			loc = l
		}
		now := time.Now()
		dateParam := r.URL.Query().Get("date")
		since, until, split, err := northStarWindow(dateParam, r.URL.Query().Get("split"), now, loc)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-north_star.bad_query"))
			return
		}
		// The latest direction state reads honestly only for the current day; an explicit past date omits the gauge.
		var syncAt time.Time
		if dateParam == "" || dateParam == now.In(loc).Format(time.DateOnly) {
			syncAt = now
		}
		ns, err := c.northStarAt(r.Context(), since, until, split, loc, syncAt)
		if err != nil {
			c.host.Logf("north star: %v", err)
			apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
			return
		}
		apierr.WriteJSON(w, ns)
	})
}

// northStarWindow is the day date ("" today) in loc, up to now when it is today, and the split time ("" none).
func northStarWindow(date, split string, now time.Time, loc *time.Location) (time.Time, time.Time, time.Time, error) {
	since := feedwindow.DayStart(now.In(loc))
	if date != "" {
		d, err := time.ParseInLocation(time.DateOnly, date, loc)
		if err != nil {
			return time.Time{}, time.Time{}, time.Time{}, err
		}
		since = feedwindow.DayStart(d)
	}
	until := feedwindow.DayStart(since.Add(36 * time.Hour)).Add(-time.Nanosecond)
	if now.Before(until) {
		until = now
	}
	if until.Before(since) {
		return time.Time{}, time.Time{}, time.Time{}, errors.New("date in the future")
	}
	var at time.Time
	if split != "" {
		var err error
		if at, err = time.Parse(time.RFC3339, split); err != nil {
			return time.Time{}, time.Time{}, time.Time{}, err
		}
	}
	return since, until, at, nil
}

// Brief is what a briefing opens with: today until now, and yesterday until the same time (the comparable
// period).
type Brief struct {
	Unknown     bool    `json:"unknown,omitempty"`
	Today       Readout `json:"today"`
	Yesterday   Readout `json:"yesterday"`
	todayOK     bool
	YesterdayOK bool `json:"-"`
}

// BriefAt is the briefing's opening at now in loc: today until now, and yesterday until the same time.
func (c *Component) BriefAt(ctx context.Context, now time.Time, loc *time.Location) Brief {
	var b Brief
	since := feedwindow.DayStart(now.In(loc))
	var err error
	if b.Today, err = c.northStarAt(ctx, since, now, time.Time{}, loc, now); err != nil {
		c.host.Logf("brief north star: %v", err)
		b.Unknown = true
		return b
	}
	b.todayOK = true
	prev, prevUntil := yesterdayUntilNow(now, loc)
	if b.Yesterday, err = c.northStarAt(ctx, prev, prevUntil, time.Time{}, loc, time.Time{}); err != nil {
		c.host.Logf("brief north star (yesterday): %v", err)
	} else {
		b.YesterdayOK = true
	}
	return b
}

// yesterdayUntilNow is yesterday in loc from its start to the same wall-clock time as now, the period comparable with
// today until now. On a day whose clocks moved (daylight saving) that is not the same length as today so far. A time of
// day yesterday never had (skipped by the clocks) is the first instant after it; the window stays inside yesterday.
func yesterdayUntilNow(now time.Time, loc *time.Location) (time.Time, time.Time) {
	n := now.In(loc)
	prev := feedwindow.DayStart(feedwindow.DayStart(n).Add(-12 * time.Hour))
	y, m, d := prev.Date()
	until := time.Date(y, m, d, n.Hour(), n.Minute(), n.Second(), n.Nanosecond(), loc)
	if end := feedwindow.DayStart(prev.Add(36 * time.Hour)).Add(-time.Nanosecond); until.After(end) {
		until = end
	}
	if until.Before(prev) {
		until = prev
	}
	return prev, until
}

// comparable: ns was recorded the whole window, the same way every day since recording began. A window recording
// began in the middle of (partial), or one that has to lean on what was kept before it (the gaps *_before_recording),
// counts differently from a recorded one: its change against another day is not a number.
func (ns Readout) comparable() bool {
	if ns.RecordingSince == nil || ns.RecordingSince.After(ns.Since) || ns.Interruptions.Partial {
		return false
	}
	for _, g := range ns.Availability.Gaps {
		if strings.HasSuffix(g, "_before_recording") {
			return false
		}
	}
	return true
}

// Lines are the briefing's opening: the two values today, their change against yesterday until the same time, and
// where they come from.
func (b Brief) Lines(l i18n.Lang) []string {
	if b.Unknown {
		return []string{i18n.T(l, "assistant-north_star.unknown")}
	}
	t, y := b.Today, b.Yesterday
	interrupt := func(ns Readout) string {
		if ns.RecordingSince == nil || ns.RecordingSince.After(ns.Until) {
			return i18n.T(l, "assistant-north_star.not_recorded")
		}
		n := ns.Interruptions
		key := "assistant-north_star.count"
		if n.Categories[nsUrgentCall].Count > 0 { // the urgent calls only when one rang, so the line is as it was without them
			key = "assistant-north_star.count_calls"
		}
		v := i18n.T(l, key, i18n.Args{"n": n.Total, "ask": n.Categories[nsAskUser].Count,
			"cards": n.Categories[nsActionCard].Count, "notify": n.Categories[nsNotifyUser].Count, "auth": n.Categories[nsAuthorization].Count,
			"calls": n.Categories[nsUrgentCall].Count})
		if n.Partial {
			v += i18n.T(l, "assistant-north_star.partial")
		}
		return v
	}
	rate := func(ns Readout) string {
		a := ns.Availability
		if a.Rate == nil {
			return i18n.T(l, "assistant-north_star.no_attempts")
		}
		return i18n.T(l, "assistant-north_star.rate", i18n.Args{"rate": Percent(*a.Rate), "ok": a.OK, "n": a.Attempts})
	}
	both := b.YesterdayOK && t.comparable() && y.comparable()
	interruptChange := i18n.T(l, "assistant-north_star.change_unknown")
	if both {
		interruptChange = i18n.T(l, "assistant-north_star.change_count", i18n.Args{"was": y.Interruptions.Total,
			"delta": signed(t.Interruptions.Total - y.Interruptions.Total)})
	}
	rateChange := i18n.T(l, "assistant-north_star.change_unknown")
	if both && t.Availability.Rate != nil && y.Availability.Rate != nil {
		rateChange = i18n.T(l, "assistant-north_star.change_rate", i18n.Args{"was": Percent(*y.Availability.Rate),
			"delta": signedPoints(*t.Availability.Rate - *y.Availability.Rate)})
	}
	var failures []string
	for i, f := range t.Availability.Failures {
		if i == 3 {
			break
		}
		failures = append(failures, reasonText(l, f.Reason)+" "+strconv.Itoa(f.Count))
	}
	out := []string{
		i18n.T(l, "assistant-north_star.interruptions", i18n.Args{"value": interrupt(t), "change": interruptChange}),
	}
	// The noise lines explain the interruption number, so they stay directly under it and only appear when non-zero.
	if n := t.Interruptions.RepeatedItems; n > 0 {
		out = append(out, i18n.T(l, "assistant-north_star.noise_repeats", i18n.Args{"n": n}))
	}
	if p := t.Interruptions.PendingAuthorization; p.Count > 0 {
		out = append(out, i18n.T(l, "assistant-north_star.pending_authorization",
			i18n.Args{"n": p.Count, "age": waitAge(time.Duration(p.OldestWaitSeconds) * time.Second)}))
	}
	out = append(out, i18n.T(l, "assistant-north_star.availability", i18n.Args{"value": rate(t), "change": rateChange}))
	if line := syncLine(l, t.ProactiveSync); line != "" {
		out = append(out, line)
	}
	if len(failures) > 0 {
		out = append(out, i18n.T(l, "assistant-north_star.failures", i18n.Args{"list": strings.Join(failures, ", ")}))
	}
	return append(out, i18n.T(l, "assistant-north_star.source"))
}

// syncLine renders the proactive-sync line for an active direction (Directions > 0); no directions means the concept
// does not apply to this owner, so the line is omitted, and an unrecorded directions store reads as unknown.
func syncLine(l i18n.Lang, ps *assistantwire.ProactiveSync) string {
	if ps == nil || ps.Directions == 0 {
		return ""
	}
	value := i18n.T(l, "assistant-north_star.sync_unknown")
	if !ps.Unknown {
		value = i18n.T(l, "assistant-north_star.sync_value", i18n.Args{
			"covered": ps.Covered, "total": ps.Directions, "needs_you": ps.NeedsYou,
		})
	}
	return i18n.T(l, "assistant-north_star.sync", i18n.Args{"value": value})
}

// reasonText is a failure reason as the owner reads it; a node's own error code without a text stays as it is.
func reasonText(l i18n.Lang, reason string) string {
	if key := "assistant-north_star.reason_" + reason; i18n.Has(key) {
		return i18n.T(l, key)
	}
	return i18n.T(l, "assistant-north_star.reason_other", i18n.Args{"code": reason})
}

// Percent is a rate as the briefing and the self-check say it: 0.957 is "95.7%", 1 is "100%".
func Percent(r float64) string {
	return strings.TrimSuffix(strings.TrimSuffix(strconv.FormatFloat(r*100, 'f', 1, 64), "0"), ".") + "%"
}

func signed(n int) string {
	if n > 0 {
		return "+" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func signedPoints(d float64) string {
	v := strings.TrimSuffix(strings.TrimSuffix(strconv.FormatFloat(d*100, 'f', 1, 64), "0"), ".")
	if v == "-0" {
		v = "0"
	}
	if d > 0 && v != "0" {
		v = "+" + v
	}
	return v + " pp"
}

// Body is the north star as a `brief` item says it.
func (b Brief) Body(lines []string) modapi.BriefBodyNorthStar {
	out := modapi.BriefBodyNorthStar{Lines: lines}
	if out.Lines == nil {
		out.Lines = []string{}
	}
	if !b.todayOK {
		return out
	}
	recorded := func(ns Readout) bool { return ns.RecordingSince != nil && !ns.RecordingSince.After(ns.Until) }
	if recorded(b.Today) {
		n := b.Today.Interruptions.Total
		out.Interruptions, out.Partial = &n, b.Today.Interruptions.Partial
	}
	out.Availability, out.Attempts, out.OK = b.Today.Availability.Rate, b.Today.Availability.Attempts, b.Today.Availability.OK
	if b.YesterdayOK {
		if recorded(b.Yesterday) {
			n := b.Yesterday.Interruptions.Total
			out.InterruptionsYesterday = &n
		}
		out.AvailabilityYesterday = b.Yesterday.Availability.Rate
	}
	return out
}
