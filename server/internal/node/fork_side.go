package node

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// Side chats (#19005; docs/protocol/protocol.md "Side chats"): a question asked beside an Agent session, the way the
// Claude app's side chat works. The side knows the session's conversation, works in its folder with its agent,
// launcher, model and permission mode, and never writes to it: the session's own transcript and a turn it is running
// are left alone. The side is a session of its own, linked to the session it was opened from (sessionState.SideOf),
// which the list names as its parent_agent_id, so the managers fold it under that session as a side (folded_as "side")
// and the clients' Side sessions panels show it.
//
// Two ways, the first that works:
//   - a native fork (fork.go): a copy of the whole conversation under a new id (Claude Code's transcript, or a runtime
//     with caps.fork: Antigravity, Paseo, pi, the runtime SDK), when the session can fork and is not mid-turn;
//   - otherwise a new session of the same agent in the same folder whose first message carries a read-only record of
//     the session's conversation, built by the engine-switch handoff's code (engine_handoff_build.go, no model call).
// Either way the question goes in behind a side-chat note (prompts.SideChat), which every client draws as one
// collapsed context row.

// sideTextCap bounds the question, in runes.
const sideTextCap = 32000

// sideItemsLimit is how many of the session's latest items a record built from the node's own read covers, for a
// session the handoff readers do not know (a runtime's other than Antigravity).
const sideItemsLimit = 400

// sideResult is what session.fork with side answers: the side's id, and when the question could not be delivered
// after the side was made (a fork whose first message failed), why; the side is listed and folded either way.
type sideResult struct {
	SessionID string `json:"session_id"`
	SendError string `json:"send_error,omitempty"`
}

// side opens a side chat of session parentID with the question text and returns it. lang is the owner's interface
// language (the note's title only); clientMsgID is the question's, for the send's echo.
func (n *Node) side(ctx context.Context, parentID, text, lang, clientMsgID string) (sideResult, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return sideResult{}, refusal("side_text_required", "Write the question for the side chat", nil)
	}
	if utf8.RuneCountInString(text) > sideTextCap {
		return sideResult{}, refusal("side_text_too_long", "The question is too long for a side chat", nil)
	}
	if err := n.awaitStateLoaded(ctx); err != nil {
		return sideResult{}, err
	}
	parent, ok := n.sideParent(ctx, parentID)
	if !ok {
		return sideResult{}, refusal("side_unsupported", "This session is not on this computer's list", nil)
	}
	if isGuest, _, _, _, _ := n.guestSessionInfo(parent.SessionID, parent.Cwd); isGuest {
		return sideResult{}, refusal("side_unsupported", "A guest conversation cannot have a side chat", nil)
	}
	if reason := sideRefusal(parent, n.isAssistantSession(parent.SessionID)); reason != "" {
		return sideResult{}, refusal("side_unsupported", reason, nil)
	}
	note := prompts.SideChat{Language: lang, Parent: strings.TrimSpace(parent.Title), Message: text}
	if n.forkable(parent) && !sideRunning(parent) {
		id, err := n.fork(ctx, parent.SessionID, "")
		switch {
		case err == nil:
			n.markSide(id, parent.SessionID)
			note.Forked = true
			res := sideResult{SessionID: id}
			if err := n.sideSend(ctx, id, prompts.RenderSideChat(note), clientMsgID); err != nil {
				res.SendError = err.Error()
			}
			return res, nil
		case !slices.Contains([]string{"fork_unsupported", "fork_turn_running"}, rpcCode(err)):
			return sideResult{}, err
		}
		// mid-turn after all, or not forkable on a closer look: the record below
	}
	note.Record = n.sideRecord(ctx, parent)
	id, err := n.sideStart(ctx, parent, prompts.RenderSideChat(note), clientMsgID)
	if err != nil {
		return sideResult{}, err
	}
	n.markSide(id, parent.SessionID)
	return sideResult{SessionID: id}, nil
}

// sideRefusal is why session s cannot have a side chat, "" when it can. assistant: it is an assistant conversation.
// The Assistant's chats are out of scope (#19005): its ordinary chats already are its side chats, and Branch to new
// chat forks one.
func sideRefusal(s proto.Session, assistant bool) string {
	switch {
	case s.Assistant || assistant:
		return "Side chats are for Agent sessions; branch an assistant chat to a new chat instead"
	case s.IsSubagent || strings.Contains(s.SessionID, subagentSep):
		return "A subagent cannot have a side chat"
	case s.Archived:
		return "This session is archived"
	case s.Starting:
		return "This session is still starting"
	}
	return ""
}

// sideRunning: session s is in a turn (or waiting on the user within one), so a fork could end on a tool call
// without its result.
func sideRunning(s proto.Session) bool {
	return s.Status == proto.StatusWorking || s.Status == proto.StatusBlocked
}

// sideParent is the listed row of session id (by its id, or by one its row names in aliases).
func (n *Node) sideParent(ctx context.Context, id string) (proto.Session, bool) {
	list := n.sessionList(ctx, false)
	for i := range list {
		if list[i].SessionID == id {
			return list[i], true
		}
	}
	for i := range list {
		if slices.Contains(list[i].Aliases(), id) {
			return list[i], true
		}
	}
	return proto.Session{}, false
}

// markSide records that session id is a side chat of parent, with a record when the session has none yet (a
// runtime's fork the node keeps no state for).
func (n *Node) markSide(id, parent string) {
	if id == "" || id == parent {
		return
	}
	cwd := ""
	if _, ok := n.state.get(id); !ok {
		cwd = n.sessionCwd(id)
	}
	ro := n.isDispatchReadonly(parent)
	n.state.updateOrCreate(id, sessionState{Cwd: cwd, DispatchReadonly: ro, StartedAt: time.Now().UTC()}, func(st *sessionState) bool {
		if st.SideOf == parent && (!ro || st.DispatchReadonly) {
			return false
		}
		st.SideOf, st.DispatchReadonly = parent, st.DispatchReadonly || ro
		return true
	})
	n.notifySessions()
}

// sideSend delivers the side's first message to a fresh fork as any message is: its first message starts it.
func (n *Node) sideSend(ctx context.Context, id, text, clientMsgID string) error {
	raw, err := json.Marshal(map[string]any{"session_id": id, "text": text, "client_msg_id": clientMsgID})
	if err != nil {
		return err
	}
	_, err = n.handleMethod(ctx, "session.send", raw)
	return err
}

func firstValidMode(launcher string, candidates ...string) string {
	for _, mode := range candidates {
		if mode != "" && validModesFor(launcher, mode, "") == nil {
			return mode
		}
	}
	return ""
}

func firstValidEffort(launcher string, candidates ...string) string {
	for _, effort := range candidates {
		if effort != "" && validModesFor(launcher, "", effort) == nil {
			return effort
		}
	}
	return ""
}

func (n *Node) sideStartParams(parent proto.Session, prompt, clientMsgID string) map[string]any {
	var st sessionState
	if n.state != nil {
		st, _ = n.state.get(parent.SessionID)
	}
	cwd := firstNonEmpty(parent.Cwd, st.Cwd)
	launcher := firstNonEmpty(parent.Launcher, st.Launcher)
	model := firstNonEmpty(parent.Model, st.Model)
	params := map[string]any{"cwd": cwd, "prompt": prompt, "name_hint": parent.Title}
	if launcher != "" {
		params["launcher"] = launcher
	}
	if parent.Agent != "" {
		params["agent_type"] = parent.Agent
	}
	if model != "" {
		params["model"] = model
	}
	modeLauncher := firstNonEmpty(parent.Agent, launcher, "claude")
	if mode := firstValidMode(modeLauncher, parent.PermissionMode); mode != "" {
		params["permission_mode"] = mode
	}
	modelEffort := st.ModelEffort
	if parent.Model != "" && st.Model != "" && !agySameModel(parent.Model, st.Model) {
		modelEffort = ""
	}
	n.mu.Lock()
	m := n.modes[parent.SessionID]
	n.mu.Unlock()
	notedEffort := ""
	if m.Effort != "" && (m.agyEffortModel == "" || model == "" || agySameModel(model, m.agyEffortModel)) {
		notedEffort = m.Effort
	}
	if !proto.IsOrchestratorModelID(model) {
		if effort := firstValidEffort(modeLauncher, parent.Effort, notedEffort, st.AppEffort, modelEffort); effort != "" {
			params["effort"] = effort
		}
	}
	if parent.Host != "" && n.checkStartHost(parent.Host) == nil {
		params["host"] = parent.Host
	}
	if st.DispatchReadonly {
		params["enforce_readonly"] = true
	}
	if clientMsgID != "" {
		params["client_msg_id"] = clientMsgID
	}
	return params
}

// sideStart starts the side as a new session of parent's agent in parent's folder, with its launcher, model and
// permission mode (never a wider one: the parent's own), the first message being prompt.
func (n *Node) sideStart(ctx context.Context, parent proto.Session, prompt, clientMsgID string) (string, error) {
	params := n.sideStartParams(parent, prompt, clientMsgID)
	raw, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	out, err := n.handleMethod(ctx, "session.start", raw)
	if err != nil {
		return "", err
	}
	if m, ok := out.(map[string]any); ok {
		if s, ok := m["session"].(*proto.Session); ok && s != nil && s.SessionID != "" {
			return s.SessionID, nil
		}
	}
	return "", errors.New("the side chat's session did not start")
}

// sideRecord is the read-only record of parent's conversation for a side that is no fork: the handoff readers' for a
// Claude Code, Codex or Antigravity session, else built from the latest items the node serves for it (a runtime's);
// "" when nothing can be read (the note then says so).
func (n *Node) sideRecord(ctx context.Context, parent proto.Session) string {
	agent := parent.Agent
	if agent == "" {
		agent = "claude"
	}
	if agent == "claude" || agent == "codex" || agent == agyAgent {
		note, err := n.handoffNoteFor([]handoffSpan{{SessionID: parent.SessionID, Agent: agent}}, handoffNote{From: agent, To: agent, Side: true})
		if err == nil && len(note.Items) > 0 {
			return buildHandoff(note)
		}
	}
	raw, err := json.Marshal(map[string]any{"session_id": parent.SessionID, "limit": sideItemsLimit})
	if err != nil {
		return ""
	}
	out, err := n.handleMethod(ctx, "session.items", raw)
	if err != nil {
		return ""
	}
	items := sideItems(out)
	if len(items) == 0 {
		return ""
	}
	return buildHandoff(handoffNote{Items: items, From: agent, To: agent, Side: true})
}

// sideItems are the items of a session.items answer, whatever shape it came in (the node's own map, a runtime's raw
// reply).
func sideItems(out any) []proto.Item {
	b, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	var page struct {
		Items []proto.Item `json:"items"`
	}
	if json.Unmarshal(b, &page) != nil {
		return nil
	}
	return page.Items
}

// sideLinks are the side chats the node opened, by their session id: the session each was opened from.
func (s *stateFile) sideLinks() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out map[string]string
	for id, v := range s.Sessions {
		if v.SideOf == "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[id] = v.SideOf
	}
	return out
}

// linkPersonaSides draws each side chat the node opened under the session it was opened from (parent_agent_id), as
// linkSideSessions does the desktop app's: links names a side's id to its parent's. A side or a parent may be listed
// under another id its row names in aliases (an Antigravity conversation a pane took over). The parent must be listed
// too; a link leading back to the side stays a root.
func linkPersonaSides(list []proto.Session, links map[string]string) {
	if len(links) == 0 {
		return
	}
	rowOf := make(map[string]string, len(list))
	for i := range list {
		rowOf[list[i].SessionID] = list[i].SessionID
	}
	for i := range list {
		for _, a := range list[i].Aliases() {
			if _, taken := rowOf[a]; !taken {
				rowOf[a] = list[i].SessionID
			}
		}
	}
	parents := map[string]string{} // by listed row id
	for side, parent := range links {
		s, p := rowOf[side], rowOf[parent]
		if s != "" && p != "" && s != p {
			parents[s] = p
		}
	}
	for i := range list {
		s := &list[i]
		if p := parents[s.SessionID]; p != "" && s.ParentAgentID() == "" && !loopsBack(s.SessionID, parents) {
			s.SetParentAgentID(p)
		}
	}
}
