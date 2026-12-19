package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/archiveread"
	"github.com/nwverse/persona/server/internal/assistant/custody"
	"github.com/nwverse/persona/server/internal/assistant/idleclose"
	"github.com/nwverse/persona/server/internal/assistant/relaypriority"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Unified stop / close / force_close for dispatched agents. Custody ancestors, the space lead, and main execute all
// three without a phone card; callers outside the target's custody chain confirm force_close, and close unless
// custodyReleaseClose lets them through, on the phone with a notice that they did not dispatch the Agent.
// a2a_cancel, agent_interrupt, and agent_archive translate into custodyRelease at their entry points.

type custodyReleaseRequest struct {
	CallerMachine, CallerSession, Tool string
	Target                             Device
	Session                            proto.Session
	Mode                               custody.Release
	Args                               json.RawMessage
	SystemAuto                         bool
}

type custodyReleaseResult struct {
	DeclinedText                           string
	Active, BlockedRejected, Over, Settled bool
	CloseResult                            agentArchiveCloseResult
}

func (s *Service) custodyRelease(ctx context.Context, req custodyReleaseRequest) (custodyReleaseResult, error) {
	am, c := req.Target, req.Session
	authorized := req.SystemAuto || s.custodyAuthorize(ctx, req.CallerMachine, req.CallerSession, am.ID, c.SessionID, runSpace(c), custody.ReleaseAction(req.Mode)).Allows()
	switch req.Mode {
	case custody.ReleaseStop():
		return s.custodyReleaseStop(ctx, req, authorized)
	case custody.ReleaseClose():
		return s.custodyReleaseClose(ctx, req, authorized)
	case custody.ReleaseForceClose():
		return s.custodyReleaseForceClose(ctx, req, authorized)
	default:
		return custodyReleaseResult{}, fmt.Errorf("unknown release mode")
	}
}

// custodyReleaseStop stops the target's active turn while keeping the session open.
func (s *Service) custodyReleaseStop(ctx context.Context, req custodyReleaseRequest, authorized bool) (custodyReleaseResult, error) {
	am, c := req.Target, req.Session
	if !authorized {
		summary := i18n.T(s.lang(ctx), "assistant-tasks.interrupt_summary", i18n.Args{"agent": agentLabel(c), "machine": am.Name})
		ok, outcome, err := s.confirmOutbound(ctx, req.CallerMachine, req.CallerSession, firstNonEmpty(req.Tool, "agent_interrupt"), "", summary, req.Args)
		if err != nil {
			return custodyReleaseResult{}, err
		}
		if !ok {
			return custodyReleaseResult{DeclinedText: outboundNotDone(outcome, "The user declined on the phone: the agent goes on as it was.", "the agent goes on as it was")}, nil
		}
		if c, err = agentNow(ctx, s.sessions, am, c); err != nil {
			return custodyReleaseResult{}, err
		}
	}
	working, blocked := c.Status == proto.StatusWorking, c.Status == proto.StatusBlocked || c.PendingInteractions > 0
	over := (c.Status == proto.StatusIdle || c.Status == proto.StatusDone) && backgroundRunning(c)
	if !working && !blocked && c.Status != proto.StatusUnknown {
		return custodyReleaseResult{Over: over}, nil
	}
	res := custodyReleaseResult{Active: true}
	if blocked {
		no := false
		for _, ix := range s.pendingInteractions() {
			if !s.sameMachine(ix.MachineID, am.ID) || ix.SessionID != c.SessionID {
				continue
			}
			var resolution proto.Resolution
			switch ix.Kind {
			case proto.IxPermission:
				resolution = proto.Resolution{Allow: &no}
			case proto.IxPlan:
				resolution = proto.Resolution{Approve: &no}
			case proto.IxScreen:
				resolution = proto.Resolution{Dismiss: true}
			default:
				continue
			}
			if err := s.resolve(ix.ID, resolution); err == nil {
				res.BlockedRejected = true
			} else if !errors.Is(err, errNotPending) {
				s.logf("custody stop %s: reject pending card %s: %v", short(c.SessionID), ix.ID, err)
			}
		}
	}
	var callRes struct {
		Settled    bool `json:"settled"`
		NotRunning bool `json:"not_running"` // node saw no turn running and pressed nothing (#10827)
	}
	err := s.call(ctx, am.ID, "session.interrupt", map[string]any{"session_id": c.SessionID}, &callRes)
	var re *rpc.Error
	res.Over = errors.As(err, &re) && re.Code == proto.CodeTurnOverBackground
	if err != nil && !res.Over {
		if !res.BlockedRejected {
			return custodyReleaseResult{}, fmt.Errorf("stop: %w", err)
		}
		res.Settled = true
	} else if !res.Over {
		if callRes.NotRunning && !res.BlockedRejected {
			res.Active = false
		} else {
			res.Settled = callRes.Settled || res.BlockedRejected || s.interruptLanded(ctx, am.ID, c.SessionID)
		}
	}
	s.logf("custody release stop %s on %s (from %s, tool=%s)", short(c.SessionID), am.ID, short(req.CallerSession), req.Tool)
	if !res.Over && req.CallerSession != "" {
		s.dismissAgentSendReplyTarget(req.CallerSession, SessionRef{MachineID: am.ID, SessionID: c.SessionID}, time.Now())
	}
	return res, nil
}

// custodyReleaseClose archives and closes an idle agent on its computer. Callers on the target's custody chain (or
// system auto-close) proceed without a card; so does a trustedInternalCaller outside it, for an agent in no Space
// on a confirmed computer, after an undoable history record. Any other caller confirms on the phone ("not yours").
func (s *Service) custodyReleaseClose(ctx context.Context, req custodyReleaseRequest, authorized bool) (custodyReleaseResult, error) {
	am, c := req.Target, req.Session
	who := fmt.Sprintf("%s on %s (session %s)", agentLabel(c), am.Name, c.SessionID)
	if archiveread.CloseBusy(c) {
		return custodyReleaseResult{}, archiveToolError(who, archiveBusyRefusal(c, true))
	}
	fleetAuto := false
	if !authorized {
		if s.trustedInternalCaller(ctx, req.CallerMachine, req.CallerSession) &&
			s.confirmedFleetMachine(ctx, am.ID) && runSpace(c) == "" {
			fleetAuto = true
		} else {
			declined, err := s.confirmNonChainClose(ctx, req, "assistant-tools.archive_close_not_yours_card")
			if err != nil || declined != "" {
				return custodyReleaseResult{DeclinedText: declined}, err
			}
		}
	}
	src := &proto.ArchiveSource{
		Kind:      proto.ArchiveSourceAssistant,
		Action:    proto.ArchiveActionArchiveClose,
		Tool:      firstNonEmpty(req.Tool, "agent_archive"),
		SessionID: proto.ArchiveSessionID(req.CallerSession),
	}
	if req.SystemAuto {
		src = &proto.ArchiveSource{
			Kind:   proto.ArchiveSourceAutoClosed,
			Action: proto.ArchiveActionAutoClosed,
			Tool:   firstNonEmpty(req.Tool, "auto_close"),
		}
	}
	cctx := withArchiveSource(ctx, src)
	var (
		closeRes agentArchiveCloseResult
		err      error
	)
	if fleetAuto {
		toolName := firstNonEmpty(req.Tool, "agent_archive")
		summary := i18n.T(s.lang(ctx), "assistant-tools.archive_close_not_yours_card", i18n.Args{"agent": agentLabel(c), "machine": am.Name})
		err = s.auditFleetAutonomy(ctx, req.CallerMachine, req.CallerSession, toolName, "agent_archive.close", "agent_archive.close", summary,
			reversibleSettingJSON(map[string]any{"machine": am.ID, "session_id": c.SessionID, "archived": c.Archived, "status": c.Status}),
			reversibleSettingJSON(map[string]any{"machine": am.ID, "session_id": c.SessionID, "archived": true, "closed": true}),
			"agent_unarchive", reversibleSettingJSON(map[string]any{"machine": am.ID, "session_id": c.SessionID}),
			proto.DecisionDirection, func(saveCtx context.Context) error {
				var closeErr error
				closeRes, closeErr = s.archiveAndCloseAgentSession(withArchiveSource(saveCtx, src), am.ID, c.SessionID)
				return closeErr
			})
	} else {
		closeRes, err = s.archiveAndCloseAgentSession(cctx, am.ID, c.SessionID)
	}
	if err != nil {
		return custodyReleaseResult{}, archiveToolError(who, err)
	}
	if req.CallerSession != "" {
		s.dismissAgentSendReplyTarget(req.CallerSession, SessionRef{MachineID: am.ID, SessionID: c.SessionID}, time.Now())
	}
	s.logf("custody release close %s on %s (from %s, tool=%s): %s", short(c.SessionID), am.ID, short(req.CallerSession), req.Tool, closeRes.Outcome)
	return custodyReleaseResult{CloseResult: closeRes}, nil
}

// custodyReleaseForceClose force-closes a confirmation-blocked agent and rejects its pending confirmations. Callers on
// the target's custody chain proceed without a card; callers outside the chain confirm on the phone with a notice that
// this is not an Agent they dispatched.
func (s *Service) custodyReleaseForceClose(ctx context.Context, req custodyReleaseRequest, authorized bool) (custodyReleaseResult, error) {
	am, c := req.Target, req.Session
	// Precheck busy / ordinary-question refusals before asking any confirmation card.
	if _, err := s.forceArchivePrecheck(ctx, am.ID, c.SessionID); err != nil {
		return custodyReleaseResult{}, err
	}
	if !authorized {
		declined, err := s.confirmNonChainClose(ctx, req, "assistant-tools.archive_force_close_not_yours_card")
		if err != nil || declined != "" {
			return custodyReleaseResult{DeclinedText: declined}, err
		}
	}
	fctx := withArchiveSource(ctx, &proto.ArchiveSource{
		Kind:      proto.ArchiveSourceAssistant,
		Action:    proto.ArchiveActionForceArchive,
		Tool:      firstNonEmpty(req.Tool, "agent_archive"),
		SessionID: proto.ArchiveSessionID(req.CallerSession),
	})
	if err := s.forceArchiveConfirmation(fctx, am.ID, c.SessionID); err != nil {
		return custodyReleaseResult{}, err
	}
	if req.CallerSession != "" {
		s.dismissAgentSendReplyTarget(req.CallerSession, SessionRef{MachineID: am.ID, SessionID: c.SessionID}, time.Now())
	}
	s.logf("custody release force_close %s on %s (from %s, tool=%s)", short(c.SessionID), am.ID, short(req.CallerSession), req.Tool)
	return custodyReleaseResult{}, nil
}

func (s *Service) confirmNonChainClose(ctx context.Context, req custodyReleaseRequest, summaryKey string) (string, error) {
	am, c := req.Target, req.Session
	l := s.lang(ctx)
	now := time.Now().UTC()
	ix := proto.Interaction{
		ID:            "ix_" + randomHex(6),
		MachineID:     req.CallerMachine,
		SessionID:     req.CallerSession,
		Kind:          proto.IxPermission,
		ToolName:      firstNonEmpty(req.Tool, "agent_archive"),
		Summary:       i18n.T(l, summaryKey, i18n.Args{"agent": agentLabel(c), "machine": am.Name}),
		ToolInput:     req.Args,
		SessionTitle:  "Persona",
		DecisionClass: proto.DecisionIrreversible,
		CreatedAt:     now,
		ExpiresAt:     now.Add(15 * time.Minute),
	}
	if conv, ok := s.session(ctx, req.CallerMachine, req.CallerSession); ok {
		ix.Cwd = conv.Cwd
	}
	r, err := s.ask(ctx, ix)
	if errors.Is(err, errUserSpoke) {
		return "The user wrote in the conversation instead of confirming: nothing changed (not archived, not closed).", nil
	}
	if err != nil {
		return "", err
	}
	if r.Allow == nil || !*r.Allow {
		return outboundNotDone(r.Outcome(), "The user declined on the phone: nothing changed (not archived, not closed).",
			"nothing changed (not archived, not closed)"), nil
	}
	return "", nil
}

// closeDoneA2ASubagents automatically closes terminal A2A-launched subagents that have no to-do once they have stayed
// idle for taskCloseIdle (reusing the same idle duration as completed to-do agents).
func (s *Service) closeDoneA2ASubagents(ctx context.Context, refused taskCloseRefused, seen doneSeen) {
	st, err := s.a2aStore()
	if err != nil || st == nil {
		return
	}
	type candidate struct {
		machine, session, taskID string
	}
	var cands []candidate
	s.fleet.subagentsMu.RLock()
	for key, link := range s.fleet.subagents {
		if link.A2ATaskID != "" {
			cands = append(cands, candidate{machine: key[0], session: key[1], taskID: link.A2ATaskID})
		}
	}
	s.fleet.subagentsMu.RUnlock()
	if len(cands) == 0 {
		clear(seen)
		return
	}
	now := time.Now()
	reachable := map[string]Device{}
	for _, d := range s.devices(ctx) {
		if d.Reachable {
			reachable[d.ID] = d
		}
	}
	lists := map[string]map[string]proto.Session{}
	active := make(map[[2]string]bool, len(cands))
	for _, cand := range cands {
		key := [2]string{cand.machine, cand.session}
		// Subagents attached to a to-do are handled by closeDoneTaskAgents.
		if _, hasTodo := s.taskOf(ctx, cand.machine, cand.session); hasTodo {
			continue
		}
		if open, _, _ := s.openTaskOf(key); open {
			continue
		}
		t, err := decodeA2A(st.A2AGet(ctx, cand.taskID))
		if err != nil || t == nil || !relaypriority.A2ATerminal(t.State) {
			continue
		}
		doneAt := t.Created
		if n := len(t.Events); n > 0 && !t.Events[n-1].At.IsZero() {
			doneAt = t.Events[n-1].At
		}
		if doneAt.IsZero() {
			continue
		}
		active[key] = true
		dev, ok := reachable[cand.machine]
		if !ok {
			continue
		}
		c, ok := s.doneTaskAgentRow(ctx, lists, doneTaskAgent{todo: cand.taskID, machine: cand.machine, session: cand.session, doneAt: doneAt})
		if !ok {
			continue
		}
		w := seen.see(key, doneAt, c, now, false)
		if w.resumed || w.running.IsZero() {
			continue
		}
		since := doneAt
		if w.running.After(since) {
			since = w.running
		}
		if !idleclose.RetirableAfter(c, since, now, taskCloseIdle) {
			continue
		}
		if s.sessionActivityReason(ctx, cand.machine, cand.session, now) != "" {
			continue
		}
		if r, ok := refused[key]; ok && r.updated.Equal(c.UpdatedAt) && now.Sub(r.at) < taskCloseRetry {
			continue
		}
		relRes, err := s.custodyRelease(ctx, custodyReleaseRequest{
			Target:     dev,
			Session:    c,
			Mode:       custody.ReleaseClose(),
			Tool:       "auto_close",
			SystemAuto: true,
		})
		if err != nil {
			s.noteTaskCloseError(refused, "a2a "+cand.taskID, cand.machine, c, now, err)
			continue
		}
		if !relRes.CloseResult.Closed && relRes.CloseResult.Outcome != archiveCloseNotRunning {
			refused[key] = taskCloseRefusal{updated: c.UpdatedAt, at: now, why: relRes.CloseResult.Outcome}
			continue
		}
		delete(refused, key)
		w.stopped, w.running, w.lastStop = true, time.Time{}, now
		seen[key] = w
	}
	for k := range seen {
		if !active[k] {
			delete(seen, k)
		}
	}
}
