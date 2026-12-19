package fleetinventory

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/agentviewwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// ProjectBackgroundUnread uses only known engagement from the startup snapshot.
// A cold snapshot or an owner response vetoes even trusted launch evidence.
func ProjectBackgroundUnread(list []proto.Session, enabled bool, unattended func(string) bool) {
	for i := range list {
		row := &list[i]
		background := enabled && BackgroundUnread(row) && unattended(row.SessionID)
		row.ProjectBackgroundUnread(enabled, background)
	}
}

// BackgroundUnread is a list projection, never provenance. The manager calls it
// after folding and triage, before paging. Unknown or conflicting evidence wins
// over a positive classification. No transcript reads or history of other rows.
func BackgroundUnread(s *proto.Session) bool {
	if s.State != proto.StateUnread || s.Status != proto.StatusDone || s.SessionID == "" ||
		s.Assistant || s.Archived || s.IsDeleted() || s.Starting || s.AwaitingFirstMessage ||
		s.PendingInteractions != 0 || s.AwaitsReply || s.Asks != "" || s.AskingParentSessionID() != "" ||
		s.AttentionReason != "" || s.TurnError != "" || s.TurnErrorCode != "" || s.TurnErrorKind != "" ||
		s.StartError != "" || s.StartErrorCode != "" || s.FailureReason != "" || s.Undelivered != nil ||
		len(s.Queued) != 0 || s.BackgroundWorking || s.BackgroundWaiting || s.BypassPending {
		return false
	}
	if v := s.View(); v == nil || v.Phase != agentviewwire.AgentPhaseDone || v.Counted {
		return false
	}
	if w := s.Work; w != nil && (w.Phase != "" && w.Phase != proto.WorkDone || w.NeedsYou != 0 ||
		w.Failed != 0 || w.Running != 0 || w.On != "" || w.InteractionID != "" || len(w.Questions) != 0 || w.Deferred) {
		return false
	}
	if s.Work != nil && s.Work.Closeout != nil {
		c := s.Work.Closeout
		if c.Status != proto.CloseoutDone || c.Missing != "" || c.Waiting != "" || c.Unblock == proto.WaitUser {
			return false
		}
	}
	if c := s.Children(); c.NeedsYou != 0 || c.Working != 0 || c.SidesUnread != 0 {
		return false
	}
	// Human channels, manually named sessions and side chats retain their own
	// audience. A command or mention may have launched a worker on their behalf.
	title := strings.TrimSpace(s.Title)
	if s.Origin != "" && s.Origin != "subagent" || s.OpenedBy != "" || len(s.Channels) != 0 ||
		s.TitleManual || s.TitleSource == proto.TitleSourceManual || s.ParentAgentID() != "" ||
		s.ExternalTurn() || s.Hierarchy != nil && s.Hierarchy.RuntimeFollowup || strings.HasPrefix(title, "/") || strings.HasPrefix(title, "@") {
		return false
	}
	// Human intent can veto a strong launch but never promote a candidate.
	if !s.IsAgentIntroduced() && (s.Hierarchy == nil || !s.Hierarchy.ScheduledRun && !s.Hierarchy.RuntimeDispatch) && !s.WokeByTask {
		return false
	}
	if handoff(title) || handoff(s.LastText) || s.Work != nil && handoff(s.Work.Line) ||
		strings.HasSuffix(strings.TrimSpace(s.LastText), "?") || strings.HasSuffix(strings.TrimSpace(s.LastText), "？") { // i18n-ignore: sentence-ending punctuation check on session text
		return false
	}
	switch s.SubagentOrigin() {
	case proto.SubagentOriginA2A, proto.SubagentOriginDispatch, proto.SubagentOriginSpawned,
		proto.SubagentOriginNative, proto.SubagentOriginRuntime:
		return s.ParentSessionID != "" && s.ParentSessionID != s.SessionID
	case "":
		if s.IsSubagent || s.IsCodexSubagent() {
			return s.ParentSessionID != s.SessionID
		}
	default:
		return false
	}
	return backgroundLaunch(s)
}

// A small local linear classifier for parentless runs. Each vote is a binary
// feature. A verified launch is worth two votes, corroborating context one.
// The threshold requires a launch plus independent support. A repeated title,
// shared workspace or broad Agent-introduced flag alone earns no votes.
func backgroundLaunch(s *proto.Session) bool {
	if s.ParentSessionID != "" || strings.TrimSpace(s.LastText) == "" {
		return false
	}
	if !s.StartedByPersona {
		// An external worker can have no Persona start record. Require the
		// runtime's independent title, task and single-input checks. A scheduler
		// hint alone still needs confirmed ownership.
		return s.SourceKind == proto.SourceRuntime && s.Hierarchy != nil && s.Hierarchy.RuntimeDispatch &&
			!s.Hierarchy.ScheduledRun && !s.IsAgentIntroduced() && strings.TrimSpace(s.Title) != "" &&
			s.Origin == "" && s.CreationID() == "" && s.Todo == nil && s.CompletedTodo() == nil
	}
	score := 0
	if id := s.CreationID(); id != "" {
		todo := s.Todo
		if todo == nil {
			todo = s.CompletedTodo()
		}
		if todo == nil || todo.Cancelled || todo.ID != id {
			return false
		}
		score += 2
		if s.AgentIntroduced() {
			score++
		}
	}
	if s.SourceKind == proto.SourceRuntime && s.Hierarchy != nil && s.Hierarchy.ScheduledRun {
		score += 2
		if s.Todo == nil && s.CompletedTodo() == nil {
			score++
		}
	}
	if s.WokeByTask {
		score++
	}
	return score >= 3
}

// handoff checks the beginning of a title or result (including decorated headings).
// A mention elsewhere in a report is not itself a handoff. Long, unbounded inputs
// are never scanned for positive evidence.
func handoff(text string) bool {
	text = strings.TrimLeftFunc(text, separator)
	for _, prefix := range []string{"交接", "主动交接", "接手", "主动接手", "请接手", "引き継ぎ", "引継ぎ"} { // i18n-ignore: incoming handoff headings
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	if len(text) < 7 || !strings.EqualFold(text[:4], "hand") {
		return false
	}
	tail := strings.TrimLeftFunc(text[4:], separator)
	for _, suffix := range []string{"off", "over"} {
		if len(tail) >= len(suffix) && strings.EqualFold(tail[:len(suffix)], suffix) {
			rest := tail[len(suffix):]
			next, _ := utf8.DecodeRuneInString(rest)
			return rest == "" || separator(next)
		}
	}
	return false
}

func separator(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}
