package assistant

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// Suggested hand-offs (inbox_suggest kind "handoff", #13562): propose handing an item to an existing eligible
// conversation on this manager (main, an active leader, or the linked task's conversation). Nothing is sent until
// confirmed; confirmation delivers via Hand to AI so the target can write back with inbox_suggest item.
const (
	handoffRoleMain   = "main"
	handoffRoleLeader = "leader"
	handoffRoleTask   = "task"
)

type inboxHandoffTarget struct {
	MachineID, SessionID, Role, Title string
	Main                              bool
}

type handoffCandidate struct {
	machine, session, role, title string
	main                          bool
}

func buildHandoffTarget(machineID string, cand handoffCandidate, sess proto.Session, titles map[string]shownTitle) inboxHandoffTarget {
	return inboxHandoffTarget{MachineID: machineID, SessionID: cand.session, Role: cand.role,
		Title: taskapp.HandoffTargetTitle(cand.role == handoffRoleTask, cand.title, ownTitle(sess), titles[cand.session].title), Main: cand.main}
}

// handoffCandidates returns unfiltered eligible conversation candidates in priority order: main, leaders, linked task.
func (s *Service) handoffCandidates(ctx context.Context, cfg Settings, todoID string) []handoffCandidate {
	var out []handoffCandidate
	add := func(c handoffCandidate) {
		c.machine, c.session = strings.TrimSpace(c.machine), strings.TrimSpace(c.session)
		if c.machine != "" && c.session != "" && c.session != cfg.BackgroundSupervisor {
			out = append(out, c)
		}
	}
	if cfg.Main != "" {
		add(handoffCandidate{machine: cfg.mainRouteMachine(), session: cfg.Main, role: handoffRoleMain, main: true})
	}
	leaderIDs, leaderNames := s.currentLeaders(ctx, cfg)
	for _, id := range leaderIDs {
		if id == "" || id == cfg.Main || id == cfg.BackgroundSupervisor {
			continue
		}
		d := s.directionOf(id)
		if d != nil && d.Outside != nil {
			continue
		}
		machine := cfg.MachineID
		if d != nil && d.MachineID != "" {
			machine = d.MachineID
		}
		add(handoffCandidate{machine: machine, session: id, role: handoffRoleLeader, title: leaderNames[id]})
	}
	if todoID != "" {
		if t, ok := s.todoNow(todoID); ok && t.DoneAt == nil && !t.Cancelled() {
			sup, isAgentLeader := "", false
			if t.Supervision != nil && t.Supervision.Supervisor != "" {
				sup = t.Supervision.Supervisor
				_, _, isAgentLeader = parseLeaderRef(sup)
			}
			for _, sid := range taskapp.HandoffTaskSessions(sup, isAgentLeader, t.Origin) {
				machine, isMain := cfg.MachineID, sid == cfg.Main
				if isMain {
					machine = cfg.mainRouteMachine()
				} else if d := s.directionOf(sid); d != nil && d.MachineID != "" {
					machine = d.MachineID
				}
				add(handoffCandidate{machine: machine, session: sid, role: handoffRoleTask, title: t.Title, main: isMain})
			}
		}
	}
	return out
}

func (s *Service) deviceByMachine(devices []Device, id string) (Device, bool) {
	if id = strings.TrimSpace(id); id == "" {
		return Device{}, false
	}
	if i := slices.IndexFunc(devices, func(m Device) bool { return m.ID == id || s.sameMachine(m.ID, id) }); i >= 0 {
		return devices[i], true
	}
	if i := slices.IndexFunc(devices, func(m Device) bool { return strings.EqualFold(m.Name, id) || strings.EqualFold(m.SSHHost, id) }); i >= 0 {
		return devices[i], true
	}
	return Device{}, false
}

// inboxHandoffTargets returns active, non-archived, non-deleted eligible conversations on this manager (without s.inbox.mu).
func (s *Service) inboxHandoffTargets(ctx context.Context, todoID, selfSid string) []inboxHandoffTarget {
	candidates := s.handoffCandidates(ctx, s.settings(ctx), todoID)
	archived, archOK := s.archivedSet()
	if len(candidates) == 0 || !archOK {
		return nil
	}
	devices := s.devices(ctx)
	titles, _ := s.conversationTitles()
	byMachine, failedMachine, seen := map[string][]proto.Session{}, map[string]bool{}, map[[2]string]bool{}
	var out []inboxHandoffTarget
	for _, cand := range candidates {
		if _, isArch := archived[cand.session]; cand.session == selfSid || isArch {
			continue
		}
		m, ok := s.deviceByMachine(devices, cand.machine)
		key := [2]string{m.ID, cand.session}
		if !ok || seen[key] || s.conversationAvailable(ctx, m.ID, cand.session) != nil {
			continue
		}
		list, listed := byMachine[m.ID]
		if !listed && !failedMachine[m.ID] {
			var err error
			if list, err = s.sessions(ctx, m.ID); err != nil {
				failedMachine[m.ID] = true
				continue
			}
			byMachine[m.ID] = list
		}
		if failedMachine[m.ID] {
			continue
		}
		i := slices.IndexFunc(list, func(c proto.Session) bool { return c.SessionID == cand.session })
		if i < 0 || !s.sessionEligibleForHandoff(ctx, m.ID, list[i]) {
			continue
		}
		seen[key] = true
		out = append(out, buildHandoffTarget(m.ID, cand, list[i], titles))
	}
	return out
}

func (s *Service) sessionEligibleForHandoff(ctx context.Context, machine string, c proto.Session) bool {
	return c.Assistant && !c.Archived && !c.IsDeleted() && c.Origin != OriginInbox && spaceOf(c) == "" &&
		!s.isGuest(ctx, machine, c.SessionID) && !s.isBackground(ctx, c.SessionID)
}

func (s *Service) inboxPromptHandoffTargets(ctx context.Context, todoID string) []prompts.InboxHandoffTarget {
	targets := s.inboxHandoffTargets(ctx, todoID, "")
	if len(targets) == 0 {
		return nil
	}
	out := make([]prompts.InboxHandoffTarget, len(targets))
	for i, t := range targets {
		out[i] = prompts.InboxHandoffTarget{Machine: t.MachineID, Session: t.SessionID, Role: t.Role, Title: t.Title}
	}
	return out
}

func handoffTargetErr(format string, args ...any) (inboxHandoffTarget, error) {
	return inboxHandoffTarget{}, errSuggestion{fmt.Sprintf(format, args...) + " or fall back to reply/agent"}
}

// validateHandoffTarget checks that (rawMachine, rawSession) names an eligible active conversation on this manager (without s.inbox.mu).
func (s *Service) validateHandoffTarget(ctx context.Context, todoID, selfSid, rawMachine, rawSession string) (inboxHandoffTarget, error) {
	rawMachine, rawSession = strings.TrimSpace(rawMachine), strings.TrimSpace(rawSession)
	if rawMachine == "" || rawSession == "" {
		return handoffTargetErr("handoff requires both machine and session: choose an eligible conversation listed in the prompt,")
	}
	devices := s.devices(ctx)
	m, ok := s.deviceByMachine(devices, rawMachine)
	if !ok {
		return handoffTargetErr("machine %q is not on this manager: choose an eligible conversation on this manager", rawMachine)
	}
	if err := s.conversationAvailable(ctx, m.ID, rawSession); err != nil {
		return handoffTargetErr("conversation %s on %s is deleted or unavailable: choose another eligible conversation", rawSession, m.ID)
	}
	archived, archOK := s.archivedSet()
	if !archOK {
		return handoffTargetErr("archived conversation state could not be read: try again")
	}
	if _, isArch := archived[rawSession]; isArch {
		return handoffTargetErr("conversation %s on %s is archived: choose an active eligible conversation", rawSession, m.ID)
	}
	sess, found := s.session(ctx, m.ID, rawSession)
	if reason := taskapp.CheckHandoffSessionReason(m.ID, rawSession, selfSid, found, sess.IsDeleted(), sess.Archived, s.sessionEligibleForHandoff(ctx, m.ID, sess)); reason != "" {
		return handoffTargetErr("%s", reason)
	}
	titles, _ := s.conversationTitles()
	for _, cand := range s.handoffCandidates(ctx, s.settings(ctx), todoID) {
		if cand.session != rawSession {
			continue
		}
		if cm, ok := s.deviceByMachine(devices, cand.machine); ok && s.sameMachine(cm.ID, m.ID) {
			return buildHandoffTarget(m.ID, cand, sess, titles), nil
		}
	}
	return handoffTargetErr("conversation %s on %s is not an eligible handoff target for this item (must be the main conversation, an active leader conversation, or the linked task's conversation): choose an eligible target", rawSession, m.ID)
}

func handoffTargetGone(err error) bool {
	code, coded := relayErrCode(err)
	return taskapp.HandoffTargetGone(err, code, coded)
}

func handoffRecoverableNotTaken(err error) bool {
	code, coded := relayErrCode(err)
	return taskapp.HandoffRecoverableNotTaken(err, logicalNotTaken(err), errors.Is(err, ErrNoDevice), handoffTargetGone(err), code, coded, nodeDelivered(err))
}

// confirmHandoff delivers a confirmed kind "handoff" suggestion via session.send_once, preserving the card on
// definite recoverable non-delivery and recording ChainConfirmed + handoff only on success or ambiguous failure.
func (s *Service) confirmHandoff(ctx context.Context, it *InboxItem, g *InboxSuggestion, text string, edited bool, clientID string) (InboxItem, error) {
	b := &s.inbox
	op := strings.ToLower(strings.TrimSpace(clientID))
	if !validClientID(op) {
		op = namedClientID(fmt.Sprintf("suggestion handoff\n%s\n%d", it.ID, g.Version))
	}
	v, _ := b.handingOff.LoadOrStore(it.ID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	b.mu.Lock()
	if cur := b.items[it.ID]; cur != it {
		b.mu.Unlock()
		return InboxItem{}, errNoInboxItem
	}
	if handoffOp(it, op) != nil {
		out := it.listed()
		b.mu.Unlock()
		return out, nil
	}
	title, todoID, selfSid := clip(oneLine(it.Title), 80), "", ""
	if it.Agent != nil {
		todoID, selfSid = it.Agent.TodoID, it.Agent.SessionID
	}
	linkEligible := !it.VisibilityExcluded && !it.externallyRouted() && inboxTaskLinkEligible(it)
	src, itemTitle, rawURL, prov := inboxItemLinkMeta(it)
	b.mu.Unlock()
	failHandoff := func(recordConfirmed bool) InboxItem {
		now := time.Now()
		b.mu.Lock()
		if recordConfirmed {
			b.chainAdd(it, confirmedEntry(b.userLang(), text, edited, now))
		}
		b.failHandling(it, i18n.T(b.userLang(), "assistant-inbox_chain.failed_handoff"), now)
		out := it.listed()
		b.mu.Unlock()
		s.saveInbox(ctx, []*InboxItem{it})
		return out
	}
	target, err := s.validateHandoffTarget(ctx, todoID, selfSid, g.MachineID, g.SessionID)
	if err != nil {
		return failHandoff(false), err
	}
	rendered := prompts.RenderInboxHandoff(prompts.InboxHandoff{Language: answerLanguage(s.hello(ctx).Locale), ID: it.ID, Title: title, Text: text})
	to := SessionRef{MachineID: target.MachineID, SessionID: target.SessionID}
	if err := s.sendHandoffTo(ctx, to, rendered, op); err != nil {
		if handoffRecoverableNotTaken(err) {
			b.mu.Lock()
			if b.items[it.ID] == it && it.open() && it.Suggestion == nil && it.SuggestSeq == g.Version &&
				it.ReplyInstruction == nil && (it.Handling == nil || it.Handling.State != HandlingLooking) {
				it.Suggestion = g
				b.listMemo.forget(it.ID)
			}
			out := it.listed()
			b.mu.Unlock()
			return out, err
		}
		return failHandoff(!handoffTargetGone(err)), err
	}
	now := time.Now().UTC()
	var linkedTodoID, linkedTitle string
	if target.Role == handoffRoleTask && linkEligible {
		if allowed, vErr := s.inboxVisibilityModelAllowed(ctx, it); vErr != nil || !allowed {
			linkEligible = false
		}
	}
	if target.Role == handoffRoleTask && linkEligible {
		linkedTodoID, linkedTitle = s.resolveAndPersistHandoffTask(ctx, it.ID, todoID, false, to, nil, src, itemTitle, rawURL, prov, now)
	}
	b.mu.Lock()
	b.chainAdd(it, confirmedEntry(b.userLang(), text, edited, now))
	b.noteHandoffTarget(it, target, op, now)
	if linkedTodoID != "" && b.items[it.ID] == it && !it.VisibilityExcluded && !it.externallyRouted() && inboxTaskLinkEligible(it) {
		b.applyHandoffTaskFollowLocked(it, linkedTodoID, linkedTitle, now, false)
	}
	out := it.listed()
	b.mu.Unlock()
	if failed := s.saveInbox(ctx, []*InboxItem{it}); failed[it.ID] {
		s.logf("inbox: %s was handed to %s but could not be saved; the live state stays until the next save", it.ID, short(to.SessionID))
	}
	return out, nil
}
