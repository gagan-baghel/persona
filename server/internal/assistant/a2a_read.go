package assistant

// a2a_read (#13831): a session in A2A scope reads another session's recent conversation, for example one the user
// quoted with @ (node/session_mention.go tells the Agent its address). It reaches the sessions a2a_send reaches, never
// the assistant's own conversations, and reads them as agent_read does.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/custody"
	"github.com/nwverse/persona/server/internal/assistant/relaypriority"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	a2aReadTurns    = 2  // turns a read without turns returns
	a2aReadMaxTurns = 10 // the most one read returns
)

// errA2ANoSession: the read names no session it may read (a2aReadable).
var errA2ANoSession = errors.New("A2A session not found: use the exact machine_id and session_id from a2a_sessions or a quoted session")

// errA2AReadAssistant: a visible assistant conversation listed by a2a_sessions is intentionally unreadable via a2a_read
// to protect private owner conversations.
var errA2AReadAssistant = errors.New("cannot read an assistant conversation with a2a_read: assistant conversations are private to the owner (use conversation_read from an assistant conversation, or a2a_send to message it)")

// a2aRead is the recent conversation of session to for caller from, formatted with readTranscriptText
// (include_tools defaults to false, max_bytes defaults to 9000, mode supports full/summary/final_only).
// Custody descendants and agents covered by the caller's space lead are always readable,
// while assistant conversations remain private (use conversation_read). Unowned targets
// keep the existing A2A peer scope check.
func (s *Service) a2aRead(ctx context.Context, cfg assistantwire.A2AConfig, from, to a2aRef, turns int, opts transcriptReadOptions) (string, error) {
	if _, err := textfmt.NormalizeTranscriptMode(opts.Mode); err != nil {
		return "", err
	}
	if !relaypriority.ValidA2AID(to.Machine) || !relaypriority.ValidA2AID(to.Session) || to == from {
		return "", errA2AInvalid
	}
	if !s.a2aMachineAllowed(ctx, cfg, to.Machine) {
		return "", errA2AUnavailable
	}
	targetRow, hasTargetRow := s.a2aSessionRow(ctx, to)
	targetSpace := ""
	if hasTargetRow {
		targetSpace = runSpace(targetRow)
	}
	custodyAuthorized := false
	if !hasTargetRow || !targetRow.Assistant {
		if s.custodyIsDescendant(ctx, from.Machine, from.Session, to.Machine, to.Session) {
			custodyAuthorized = true
		} else if s.custodyAuthorize(ctx, from.Machine, from.Session, to.Machine, to.Session, targetSpace, custody.ActionRead()).Allows() {
			// A space lead covers every agent in its space; main covers non-isolated agents through the standard A2A check below.
			callerIsMain := s.isAssistantConversation(ctx, from.Machine, from.Session) && s.isMain(ctx, from.Session)
			if !callerIsMain {
				custodyAuthorized = true
			}
		}
	}
	if !custodyAuthorized {
		if s.a2aTargetHiddenByPrivacy(ctx, from, to) {
			return "", errA2ANoSession
		}
		if !s.a2aAllowed(ctx, cfg, to) {
			return "", errA2AUnavailable
		}
	}
	sess, err := s.a2aReadable(ctx, to, custodyAuthorized)
	if err != nil {
		return "", err
	}
	if turns <= 0 {
		turns = a2aReadTurns
	}
	var res struct {
		Items []proto.Item `json:"items"`
	}
	if err := s.call(ctx, to.Machine, DeviceSessionItems, map[string]any{"session_id": to.Session, "turns": min(turns, a2aReadMaxTurns)}, &res); err != nil {
		return "", err
	}
	machine := to.Machine
	if d, ok := s.device(ctx, to.Machine); ok && d.Name != "" {
		machine = d.Name
	}
	title := agentLabel(sess)
	if strings.Trim(title, "./") == "" { // no title and no folder to name it by
		title = to.Session
	}
	state := firstNonEmpty(sess.Status, proto.StatusUnknown)
	if sess.Cwd != "" {
		state += ", " + sess.Cwd
	}
	// Tool-result text, as agent_read's head: which session, who answers there, where, in what state.
	head := fmt.Sprintf("%s · %s on %s (%s)", title, firstNonEmpty(sess.AgentLabel, sess.Agent, "claude"), machine, state)
	return readTranscriptText(ctx, head, "", res.Items, opts), nil
}

// a2aReadable is session ref as its computer lists it, when an A2A read may return it: never one of the assistant's
// conversations (use conversation_read), and never a deleted, hidden, or archived session. When custodyAuthorized is
// true (caller is a custody ancestor or the space's lead), subagents and space-hosted agents are readable; otherwise
// non-descendant reads stay within relaypriority.A2ADiscoverable peer scope.
func (s *Service) a2aReadable(ctx context.Context, ref a2aRef, custodyAuthorized bool) (proto.Session, error) {
	for _, sess := range s.a2aSessionsOn(ctx, ref.Machine) {
		if sess.SessionID == ref.Session {
			if sess.Archived || sess.IsDeleted() || sess.HiddenByDirectory() {
				return proto.Session{}, errA2ANoSession
			}
			if sess.Assistant {
				if !relaypriority.A2ADiscoverable(sess) {
					return proto.Session{}, errA2ANoSession
				}
				return proto.Session{}, errA2AReadAssistant
			}
			if !custodyAuthorized && !relaypriority.A2ADiscoverable(sess) {
				return proto.Session{}, errA2ANoSession
			}
			return sess, nil
		}
	}
	return proto.Session{}, errA2ANoSession
}
