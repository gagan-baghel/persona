package assistant

import (
	"context"
	"io"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/northstar"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
)

// The north star's side of the root package (internal/assistant/northstar): the component on first use and its Host;
// the hub's report of an app's send, which the north star records beside what the rest of the root does with it; a
// send the manager refused before the hub had it; the facts a task's run opens with; and the command's hub.json and
// weekly readout (north_star_weekly.go), which stays here because it counts the to-do, task and supervise records in
// their own types.

// northStar is the Service's north star (internal/assistant/northstar). A Service gets it at its first use, a Service
// a test builds as a literal too.
func (s *Service) northStar() *northstar.Component {
	if c := s.northstarComponent.Load(); c != nil {
		return c
	}
	s.northstarComponent.CompareAndSwap(nil, northstar.New(northstarHost{s, s, s}))
	return s.northstarComponent.Load()
}

// northstarHost is the north star's Host: the Service it forwards to, held in a field (platform_host.go says why).
type northstarHost struct {
	platform.Base
	platform.Routes
	s *Service
}

var _ northstar.Host = northstarHost{}

func (h northstarHost) Build() string { return h.s.build }

func (northstarHost) HistoryTimeout() time.Duration { return historyTimeout }

func (h northstarHost) SessionTodo(ctx context.Context, machine string, session string) (string, bool) {
	t, ok := h.s.todoOfSession(ctx, machine, session)
	return t.ID, ok
}

func (h northstarHost) StartEventWrite(write func()) { h.s.startEventWrite(write) }

func (h northstarHost) WorkEvent(machine string, session string, kind string, detail map[string]any) {
	h.s.workEvent(machine, session, kind, detail)
}

func (h northstarHost) WorkEventNow(ctx context.Context, machine string, session string, kind string, detail map[string]any) {
	h.s.workEventNow(ctx, machine, session, kind, detail)
}

// The names the to-do, task and supervise files (#19908) still read from before the move, which this change leaves
// as they are: each forwards to the component's own.

// NorthStar is the readout (northstar.Readout): the workspace pure-core test and the hub's notify-delivery test decode
// one.
type NorthStar = northstar.Readout

// northStarStore is what the readout reads (northstar.ReadoutStore): self_check.go and self_check_throughput.go.
type northStarStore = northstar.ReadoutStore

// percent is northstar.Percent: self_check.go.
func percent(r float64) string { return northstar.Percent(r) }

// probeDir is northstar.ProbeDir: self_check.go and self_check_throughput.go.
func probeDir(cwd string) bool { return northstar.ProbeDir(cwd) }

// errCode is northstar.ErrCode: supervise_placeholder_resume.go and tasks_start.go.
func errCode(err error) string { return northstar.ErrCode(err) }

// recordNotify keeps a notify_user call (northstar.Component.RecordNotify): supervise_review.go.
func (s *Service) recordNotify(ctx context.Context, machine, session, missed string) {
	s.northStar().RecordNotify(ctx, machine, session, missed)
}

// ConversationSent: how an app's message to one of the assistant's conversations went, as the hub sent it.
func (s *Service) ConversationSent(ctx context.Context, r ConversationSent) {
	outcome := northstar.OutcomeFailed
	switch r.Outcome {
	case assistantwire.ConversationDelivered:
		outcome = northstar.OutcomeOK
	case assistantwire.ConversationUnknown:
		outcome = northstar.OutcomeUnknown
	}
	if outcome == northstar.OutcomeFailed {
		s.availability().AvailOwnerFailed(r.MachineID, r.SessionID) // nothing was sent: no reply to wait for (availability/availability.go)
	}
	// A direction's notes block counts as given only once the node took the send (direction_notes.go).
	s.notesOwnerOutcome(ctx, r.SessionID, r.ClientMsgID, outcome != northstar.OutcomeFailed)
	// Quiet messages kept for this conversation leave only once the node accepted the send (relay_later.go).
	s.relayLaterOwnerOutcome(ctx, r.SessionID, r.ClientMsgID, outcome == northstar.OutcomeOK)
	// An exact decision choice typed in a supervisor conversation settles only once delivered (#13041).
	s.supervisorSettleOutcome(ctx, r)
	s.northStar().RecordSend(ctx, r, outcome)
}

// appSendRefused: the manager refused an app's message to one of its conversations before the hub sent it
// (SendParams), so the hub never tells ConversationSent; it is a failed resume all the same.
func (s *Service) appSendRefused(machine, session string, err error) {
	s.availability().AvailOwnerFailed(machine, session) // availability/availability.go
	s.northStar().RecordSendAsync(machine, session, "resume", northstar.OriginApp, false, northstar.OutcomeFailed, northstar.ErrCode(err), err.Error())
}

// northStarRunFacts is the north star's lines as a daily report's run is given them; "" without a database.
func (s *Service) northStarRunFacts(ctx context.Context, now time.Time) string {
	if _, ok := s.store().(northstar.ReadoutStore); !ok {
		return ""
	}
	return prompts.RenderNorthStarFacts(s.northStar().BriefAt(ctx, now, s.location(ctx)).Lines(s.botLang(ctx)))
}

// NorthStarCommand is `personad assistant north-star` (northstar/north_star_cli.go) on this machine's hub.json, with the weekly
// readout the root keeps (north_star_weekly.go).
func NorthStarCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return northstar.Command(ctx, args, stdout, stderr, northStarCommandRoot{})
}

// northStarCommandRoot answers the command from the root: hub.json's database and the weekly readout.
type northStarCommandRoot struct{}

func (northStarCommandRoot) HubDatabaseURL() (string, error) {
	cfg, err := readHubConfig()
	return cfg.DatabaseURL, err
}

func (northStarCommandRoot) Weekly(ctx context.Context, manager, hub *db.DB, date, tz string, now time.Time) (any, error) {
	return northStarWeeklyCommand(ctx, manager, hub, date, tz, now)
}
