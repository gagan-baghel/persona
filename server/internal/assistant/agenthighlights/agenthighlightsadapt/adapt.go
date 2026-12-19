package agenthighlightsadapt

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/agentviewwire"
	"github.com/nwverse/persona/server/internal/assistant/agenthighlights"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/domainkit/slot"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

const summaryLastTextMaxRunes = 200

// Record holds one session and all side-table signals needed to score and project it into Agents Highlights.
type Record struct {
	Session           proto.Session
	SeenAt            time.Time
	LastOpenedAt      time.Time
	LastUserMsgAt     time.Time
	OpenEMA           float64
	Muted             bool
	PinSession        bool
	PinSpace          bool
	Folded            bool
	HiddenByDirectory bool
	IsBotmux          bool // also recognized from the row itself (isBotmux)
	ShowBotmux        bool
	TodoOpen          bool
	TodoUrgent        bool
	TodoTitle         string
	DirectionMember   bool
	DirectionTitle    string
	// Supervised: the session's open to-do is a task the assistant handed out and follows up (Persona supervises it
	// on the owner's behalf). A quiet task's session (Session.Quiet) counts as supervised too.
	Supervised bool
	// External marks a session started by an extension or a scoped token.
	External bool
}

// Project ranks records into deterministic tiered Agents Highlights at instant now.
func Project(records []Record, now instant.Now) assistantwire.AgentsHighlights {
	cands := make([]agenthighlights.Candidate, 0, len(records))
	for i := range records {
		if c, ok := toCandidate(records[i], i); ok {
			cands = append(cands, c)
		}
	}
	proj := agenthighlights.Rank(agenthighlights.NewCandidates(cands), now)

	out := assistantwire.AgentsHighlights{
		Mode:        assistantwire.HighlightsModeRules,
		GeneratedAt: time.Unix(0, now.Stamp().Wire()).UTC(),
		Groups:      []assistantwire.HighlightsGroup{},
	}
	w := projectionWriter{records: records, out: &out}
	proj.Accept(&w)
	return out
}

func toCandidate(rec Record, idx int) (agenthighlights.Candidate, bool) {
	var zero agenthighlights.Candidate
	sess := &rec.Session
	ref, refFail := outcome.Unpack(agentref.ParseRef(sess.MachineID, sess.SessionID))
	if refFail != nil {
		return zero, false
	}
	tie, tieFail := outcome.Unpack(agenthighlights.ParseTieKey(sess.SessionID, sess.MachineID))
	if tieFail != nil {
		return zero, false
	}

	role := agenthighlights.RoleAgent()
	if sess.Assistant {
		role = agenthighlights.RoleAssistant()
	}
	archive := agenthighlights.ArchiveActive()
	if sess.Archived || sess.IsDeleted() {
		archive = agenthighlights.ArchiveArchived()
	}
	lineage := agenthighlights.LineageRoot()
	if rec.Folded || sess.FoldedUnder() != "" || sess.IsSubagent || sess.IsCodexSubagent() {
		lineage = agenthighlights.LineageFolded()
	}
	visibility := agenthighlights.VisibilityShown()
	if rec.HiddenByDirectory || sess.HiddenByDirectory() || ((rec.IsBotmux || isBotmux(sess)) && !rec.ShowBotmux) {
		visibility = agenthighlights.VisibilityHidden()
	}

	muting := agenthighlights.MutingHeard()
	if rec.Muted {
		muting = agenthighlights.MutingMuted()
	}

	activity, needsYou, rawRank := classifyState(sess, rec.Muted)
	var rank agenthighlights.ViewRank
	if parsedRank, rankFail := outcome.Unpack(agenthighlights.ParseViewRank(rawRank)); rankFail == nil {
		rank = parsedRank
	}

	pin := agenthighlights.PinNone()
	switch {
	case rec.PinSession:
		pin = agenthighlights.PinSession()
	case rec.PinSpace:
		pin = agenthighlights.PinSpace()
	}

	quiet := agenthighlights.QuietNo()
	if sess.Quiet {
		quiet = agenthighlights.QuietYes()
	}
	woke := agenthighlights.WokeNo()
	if sess.WokeByTask {
		woke = agenthighlights.WokeYes()
	}

	rawEMA := rec.OpenEMA
	if math.IsNaN(rawEMA) || math.IsInf(rawEMA, 0) || rawEMA < 0 {
		rawEMA = 0
	}
	var ema agenthighlights.OpenEMA
	if parsedEMA, emaFail := outcome.Unpack(agenthighlights.ParseOpenEMA(rawEMA)); emaFail == nil {
		ema = parsedEMA
	}

	todo := agenthighlights.TodoNone()
	switch {
	case rec.TodoUrgent:
		todo = agenthighlights.TodoUrgent()
	case rec.TodoOpen:
		todo = agenthighlights.TodoOpen()
	}
	direction := agenthighlights.DirectionNone()
	if rec.DirectionMember {
		direction = agenthighlights.DirectionMember()
	}
	delegation := agenthighlights.DelegationOwn()
	if rec.Supervised || sess.Quiet {
		delegation = agenthighlights.DelegationSupervised()
	} else if rec.External {
		delegation = agenthighlights.DelegationExternal()
	}

	seenAt := newerTime(sess.SeenAt, rec.SeenAt)
	cand, candFail := outcome.Unpack(
		agenthighlights.NewCandidateBuilder(ref, slot.NewSlot(idx), tie).
			Identity(role, archive, lineage, visibility).
			State(activity, needsYou, rank, muting).
			Signals(pin, quiet, woke, ema).
			Context(todo, direction, delegation).
			Times(
				optionalInstant(sess.UpdatedAt),
				optionalInstant(rec.LastOpenedAt),
				optionalInstant(rec.LastUserMsgAt),
				optionalInstant(seenAt),
			).
			Build(),
	)
	if candFail != nil {
		return zero, false
	}
	return cand, true
}

// classifyState is the session's activity, whether it waits on the owner (a counted row or an unmuted awaits reply),
// and its view rank. The error phase (an error, a usage limit, a restart that cut it off) is ActivityError and does not
// wait on the owner by itself: Rank lets a fresh one into Needs you (agenthighlights freshStop).
func classifyState(sess *proto.Session, muted bool) (agenthighlights.Activity, agenthighlights.NeedsYou, int) {
	view := sess.View()
	if view != nil {
		needsYou := agenthighlights.NeedsYouNo()
		if view.Counted || (!muted && sess.AwaitsReply) {
			needsYou = agenthighlights.NeedsYouYes()
		}
		rank := max(0, view.Rank)
		switch view.Phase {
		case agentviewwire.AgentPhaseNeedsYou:
			return agenthighlights.ActivityNeedsYou(), needsYou, rank
		case agentviewwire.AgentPhaseError:
			return agenthighlights.ActivityError(), needsYou, rank
		case agentviewwire.AgentPhaseWorking:
			if sess.BackgroundWaiting || (view.Reason != nil && view.Reason.Kind == agentviewwire.AgentReasonBackground && view.Reason.Waiting) {
				return agenthighlights.ActivityBackgroundWaiting(), needsYou, rank
			}
			return agenthighlights.ActivityWorking(), needsYou, rank
		case agentviewwire.AgentPhaseDone:
			if view.Reason != nil {
				switch view.Reason.Kind {
				case agentviewwire.AgentReasonJustFinished:
					return agenthighlights.ActivityJustFinished(), needsYou, rank
				case agentviewwire.AgentReasonUnseen:
					return agenthighlights.ActivityUnread(), needsYou, rank
				}
				if view.Reason.Unseen {
					return agenthighlights.ActivityUnread(), needsYou, rank
				}
			}
			if sess.State == proto.StateUnread {
				return agenthighlights.ActivityUnread(), needsYou, rank
			}
			return agenthighlights.ActivityIdle(), needsYou, rank
		case agentviewwire.AgentPhaseIdle:
			if sess.Status == proto.StatusOffline || sess.State == proto.StateOffline || (view.Reason != nil && view.Reason.Kind == agentviewwire.AgentReasonNotRunning) {
				return agenthighlights.ActivityOffline(), needsYou, rank
			}
			return agenthighlights.ActivityIdle(), needsYou, rank
		}
	}

	// Fallback when Session.View() has not been attached.
	needsYou := agenthighlights.NeedsYouNo()
	rank := 9
	if !muted && (sess.State == proto.StateNeedsYou || sess.PendingInteractions > 0 || sess.AwaitsReply) {
		needsYou = agenthighlights.NeedsYouYes()
	}
	switch {
	case muted:
	case sess.PendingInteractions > 0 || sess.State == proto.StateNeedsYou:
		rank = 0
	case sess.TurnError != "":
		rank = 1
	case sess.AwaitsReply:
		rank = 2
	}
	switch {
	case sess.State == proto.StateNeedsYou || sess.PendingInteractions > 0:
		return agenthighlights.ActivityNeedsYou(), needsYou, rank
	case sess.TurnError != "":
		return agenthighlights.ActivityError(), needsYou, rank
	case sess.State == proto.StateWorking:
		if sess.BackgroundWaiting {
			return agenthighlights.ActivityBackgroundWaiting(), needsYou, rank
		}
		return agenthighlights.ActivityWorking(), needsYou, rank
	case sess.State == proto.StateUnread:
		return agenthighlights.ActivityUnread(), needsYou, rank
	case sess.State == proto.StateOffline || sess.Status == proto.StatusOffline:
		return agenthighlights.ActivityOffline(), needsYou, rank
	default:
		return agenthighlights.ActivityIdle(), needsYou, rank
	}
}

// isBotmux: a BotMux session, by its host, pane or id.
func isBotmux(sess *proto.Session) bool {
	return sess.Host == "botmux" || strings.HasPrefix(sess.PaneID, "botmux:") || strings.HasPrefix(sess.SessionID, "pane:botmux:")
}

func optionalInstant(t time.Time) instant.Instant {
	if t.IsZero() {
		var zero instant.Instant
		return zero
	}
	return instant.At(t)
}

func newerTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

type projectionWriter struct {
	records []Record
	out     *assistantwire.AgentsHighlights
}

func (w *projectionWriter) VisitGroup(tier agenthighlights.Tier, defaultFolded agenthighlights.Fold) {
	var tv tierWire
	tier.Accept(&tv)
	var fv foldWire
	defaultFolded.Accept(&fv)
	w.out.Groups = append(w.out.Groups, assistantwire.HighlightsGroup{
		ID:            assistantwire.HighlightsGroupID(tv.kind),
		Kind:          tv.kind,
		DefaultFolded: fv.folded,
		Items:         []assistantwire.HighlightsItem{},
	})
}

func (w *projectionWriter) VisitItem(at slot.Slot, score agenthighlights.Score, reason agenthighlights.Reason, pin agenthighlights.Pin) {
	if len(w.out.Groups) == 0 {
		return
	}
	idx := int(at.Wire())
	if idx < 0 || idx >= len(w.records) {
		return
	}
	rec := &w.records[idx]
	var rv reasonWire
	reason.Accept(&rv)
	var pv pinWire
	pin.Accept(&pv)

	var reasonArg string
	switch rv.code {
	case assistantwire.HighlightsReasonTodo:
		reasonArg = strings.TrimSpace(rec.TodoTitle)
	case assistantwire.HighlightsReasonDirection:
		reasonArg = strings.TrimSpace(rec.DirectionTitle)
	}

	var lastOpened time.Time
	if !rec.LastOpenedAt.IsZero() {
		lastOpened = rec.LastOpenedAt.UTC()
	}

	grp := &w.out.Groups[len(w.out.Groups)-1]
	grp.Items = append(grp.Items, assistantwire.HighlightsItem{
		MachineID:    wireids.MachineID(rec.Session.MachineID),
		SessionID:    wireids.SessionID(rec.Session.SessionID),
		Score:        score.Wire(),
		ReasonCode:   rv.code,
		ReasonArg:    reasonArg,
		Pinned:       pv.sessionPinned,
		LastOpenedAt: lastOpened,
		Summary:      sessionSummary(&rec.Session),
	})
}

func sessionSummary(s *proto.Session) *proto.Session {
	out := &proto.Session{
		Manager:                s.Manager,
		MachineID:              s.MachineID,
		SessionID:              s.SessionID,
		SourceKind:             s.SourceKind,
		SourceInstanceID:       s.SourceInstanceID,
		ReadOnlyReason:         s.ReadOnlyReason,
		Capabilities:           s.Capabilities,
		Attached:               s.Attached,
		CanFork:                s.CanFork,
		StartedByPersona:       s.StartedByPersona,
		TitleManual:            s.TitleManual,
		Title:                  s.Title,
		Cwd:                    s.Cwd,
		WorkspaceCwd:           s.WorkspaceCwd,
		RepoRoot:               s.RepoRoot,
		Worktree:               s.Worktree,
		Branch:                 s.Branch,
		Status:                 s.Status,
		PaneID:                 s.PaneID,
		TabID:                  s.TabID,
		WorkspaceID:            s.WorkspaceID,
		AgentName:              s.AgentName,
		Agent:                  s.Agent,
		AgentLabel:             s.AgentLabel,
		AgentSurface:           s.AgentSurface,
		Launcher:               s.Launcher,
		Model:                  s.Model,
		Space:                  s.Space,
		SpaceKind:              s.SpaceKind,
		SpaceID:                s.SpaceID,
		SpaceName:              s.SpaceName,
		SpaceIndex:             s.SpaceIndex,
		SpaceRole:              s.SpaceRole,
		SlotIndex:              s.SlotIndex,
		ParentSpaceID:          s.ParentSpaceID,
		SlotID:                 s.SlotID,
		SlotName:               s.SlotName,
		State:                  s.State,
		BackgroundWorking:      s.BackgroundWorking,
		BackgroundWaiting:      s.BackgroundWaiting,
		BackgroundStalledSince: s.BackgroundStalledSince,
		ForegroundStalledSince: s.ForegroundStalledSince,
		WokeByTask:             s.WokeByTask,
		Starting:               s.Starting,
		Quiet:                  s.Quiet,
		AwaitingFirstMessage:   s.AwaitingFirstMessage,
		SeenAt:                 s.SeenAt,
		StateSince:             s.StateSince,
		UpdatedAt:              s.UpdatedAt,
		LastText:               clipRunes(s.LastText, summaryLastTextMaxRunes),
		Asks:                   s.Asks,
		AsksRead:               s.AsksRead,
		AwaitsReply:            s.AwaitsReply,
		TurnError:              s.TurnError,
		TurnErrorKind:          s.TurnErrorKind,
		TurnErrorResetsAt:      s.TurnErrorResetsAt,
		TurnErrorResumes:       s.TurnErrorResumes,
		TurnErrorCode:          s.TurnErrorCode,
		Work:                   s.Work,
		Activity:               s.Activity,
		ActivityAt:             s.ActivityAt,
		Rev:                    s.Rev,
		PendingInteractions:    s.PendingInteractions,
		StartError:             s.StartError,
		StartErrorCode:         s.StartErrorCode,
		StartErrorArgs:         s.StartErrorArgs,
		Todo:                   s.Todo,
		AttentionReason:        s.AttentionReason,
		FailureReason:          s.FailureReason,
		ExternalURL:            s.ExternalURL,
		Host:                   s.Host,
		ToolLoop:               s.ToolLoop,
		Goal:                   s.Goal,
		Plan:                   s.Plan,
		Loop:                   s.Loop,
		Ports:                  s.Ports,
	}
	if v := s.View(); v != nil {
		out.SetView(v)
	}
	if ch := s.Children(); ch.Total > 0 {
		out.SetFold("", "", "", &ch)
	}
	return out
}

func clipRunes(text string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(text) <= limit {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	n := 0
	for _, r := range text {
		if n >= limit {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

type tierWire struct {
	kind assistantwire.HighlightsGroupKind
}

func (t *tierWire) VisitNeedsYou()    { t.kind = assistantwire.HighlightsGroupNeedsYou }
func (t *tierWire) VisitFocused()     { t.kind = assistantwire.HighlightsGroupFocused }
func (t *tierWire) VisitRecentQuiet() { t.kind = assistantwire.HighlightsGroupRecentQuiet }

type foldWire struct{ folded bool }

func (f *foldWire) VisitOpen()   { f.folded = false }
func (f *foldWire) VisitClosed() { f.folded = true }

type reasonWire struct {
	code assistantwire.HighlightsReasonCode
}

func (r *reasonWire) VisitNeedsYou()     { r.code = assistantwire.HighlightsReasonNeedsYou }
func (r *reasonWire) VisitPinned()       { r.code = assistantwire.HighlightsReasonPinned }
func (r *reasonWire) VisitUnread()       { r.code = assistantwire.HighlightsReasonUnread }
func (r *reasonWire) VisitJustFinished() { r.code = assistantwire.HighlightsReasonJustFinished }
func (r *reasonWire) VisitNewProgress()  { r.code = assistantwire.HighlightsReasonNewProgress }
func (r *reasonWire) VisitRecentMsg()    { r.code = assistantwire.HighlightsReasonRecentMsg }
func (r *reasonWire) VisitRecentOpen()   { r.code = assistantwire.HighlightsReasonRecentOpen }
func (r *reasonWire) VisitWorking()      { r.code = assistantwire.HighlightsReasonWorking }
func (r *reasonWire) VisitDirection()    { r.code = assistantwire.HighlightsReasonDirection }
func (r *reasonWire) VisitTodo()         { r.code = assistantwire.HighlightsReasonTodo }

type pinWire struct{ sessionPinned bool }

func (p *pinWire) VisitPinNone()    { p.sessionPinned = false }
func (p *pinWire) VisitPinSpace()   { p.sessionPinned = false }
func (p *pinWire) VisitPinSession() { p.sessionPinned = true }
