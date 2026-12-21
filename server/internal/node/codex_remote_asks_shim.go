package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/codex/codexask"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The Codex ASK protocol types, amendment validation, typed decision/card
// builders and JSON helpers live in agentexec/codex/codexask (#33387, Wave 4).
// The aliases and wrappers below keep the node call sites and white-box tests
// unchanged; the deep (*codexRemote).request orchestration stays in this file.

// codexRequest (the union of request params the node reads) remains declared in
// assistant_codex_approve.go, which is a shared center file and stays untouched.
type codexRemoteRequest = codexask.RemoteRequest
type codexNetworkAmendment = codexask.NetworkAmendment
type codexApprovalAmendments = codexask.ApprovalAmendments

func codexPolicyHost(host string) bool { return codexask.PolicyHost(host) }

func compactJSON(raw json.RawMessage) string { return codexask.CompactJSON(raw) }

func codexElicitationObject(raw json.RawMessage) bool { return codexask.ElicitationObject(raw) }

// Shared-server observers answer only when the manager returns an explicit decision.
func (c *codexRemote) request(m codexMessage) {
	var r codexRemoteRequest
	if json.Unmarshal(m.Params, &r) != nil {
		return
	}
	r.ThreadID, r.ItemID = firstNonEmpty(r.ThreadID, r.ConversationID), firstNonEmpty(r.ItemID, r.CallID)
	if m.Method != "item/commandExecution/requestApproval" {
		r.AvailableDecisions = nil
	}
	key := codexRequestKey(m.ID)
	if key == "" {
		return
	}
	c.mu.Lock()
	t, ok := c.threads[r.ThreadID]
	if !codexask.CanStartClaim(c.ready, ok, t.joined, c.finished[key], c.asks[key] != nil) {
		c.mu.Unlock()
		return
	}
	paths := append([]string(nil), t.files[r.ItemID]...)
	c.mu.Unlock()
	c.n.mu.Lock()
	machineID := c.n.machineID
	c.n.mu.Unlock()
	now := time.Now().UTC()
	ix := proto.Interaction{ID: remoteInteractionID(machineID, c.spec.ID, c.generation, r.ThreadID, m.ID), SessionID: t.publicID, Cwd: firstNonEmpty(r.Cwd, t.cwd), SessionTitle: t.title, CreatedAt: now, ExpiresAt: now.Add(nodeclient.HookTimeout).UTC(), ToolUseID: r.ItemID,
		Agent: "codex", Reason: strings.TrimSpace(r.Reason)}
	if c.n.sessionBlocked(ix.SessionID, ix.Cwd) {
		return // a blocked Agent folder (agentdirs.go): no card; an observer never answers, Codex's own client decides
	}
	plan, ok := codexask.PlanRemoteAsk(codexask.NewRemoteAskInput(
		m.Method,
		r,
		ix,
		paths,
		c.spec.Home,
		codexask.NewRemoteAskPorts(shellQuote, unwrapShell, i18n.From(c.ctx)),
	))
	if !ok {
		return
	}
	ix = plan.Interaction()
	response := plan.Respond()
	commandOrFileApproval := plan.CommandOrFileApproval()
	ctx, cancel := context.WithCancel(c.ctx)
	ask := &remoteAsk{cancel: cancel, thread: r.ThreadID, interaction: ix.ID}
	c.mu.Lock()
	if !codexask.CanRegisterClaim(c.ready, c.finished[key], c.asks[key] != nil) {
		c.mu.Unlock()
		cancel()
		return
	}
	c.asks[key] = ask
	c.mu.Unlock()
	if ix.ToolName == "Bash" {
		c.noteChildApproval(codexApprovalRequest{thread: r.ThreadID, id: key}, ix.Summary)
	}
	go func() {
		defer func() {
			c.mu.Lock()
			if c.asks[key] == ask {
				delete(c.asks, key)
			}
			c.mu.Unlock()
			cancel()
		}()
		parentSession := ""
		if commandOrFileApproval {
			parentSession = c.approvalParentSession(t)
		}
		res, ok := c.askRemote(ctx, ix, parentSession)
		if !ok {
			return
		}
		c.mu.Lock()
		waitReady := c.threads[r.ThreadID].ready
		c.mu.Unlock()
		if waitReady != nil {
			select {
			case <-waitReady:
			case <-ctx.Done():
				return
			}
		}
		owner, _, err := c.n.codexOwner(t.publicID)
		result, valid := response(res)
		if err != nil || owner != c || !valid {
			return
		}
		c.mu.Lock()
		cur := c.threads[r.ThreadID]
		if !codexask.CanDeliver(c.asks[key] == ask, c.finished[key], c.ready, cur.joined, cur.provisional, ctx.Err() != nil) {
			c.mu.Unlock()
			return
		}
		c.finished[key] = true
		delete(c.asks, key)
		c.mu.Unlock()
		c.wire.reply(m.ID, result)
		// Legacy denials carry their own feedback.
		if codexask.RefusedFollowUp(m.Method, ix, res) {
			sctx, stop := context.WithTimeout(c.ctx, 20*time.Second)
			defer stop()
			c.sendDecision(sctx, t.publicID, prompts.RenderRefused(strings.TrimSpace(res.Message)))
		}
	}()
}

// approvalParentSession resolves the parent in this app-server's Codex home. The app-server's parent-managed
// status alone names no thread. The registered rollout can supply ancestry when the server omits the parent ID.
func (c *codexRemote) approvalParentSession(t remoteThread) string {
	src, ok := c.n.codexSource(t.publicID)
	if !ok || src.home != c.spec.Home || src.thread != t.id {
		return ""
	}
	parent := t.parent
	if !rolloutUUID(parent) {
		if !codexAssistantRolloutIn(src.home, src.path) || rolloutThreadID(src.home, src.path) != src.thread {
			return ""
		}
		origin := readCodexOrigin(src.path)
		if origin.guardian {
			return ""
		}
		parent = origin.parent
	}
	if !rolloutUUID(parent) || parent == t.id {
		return ""
	}
	return c.n.registerCanonicalCodex(src.home, parent, "")
}

// The Codex observer forwards permission and elicitation cancellations as runtime decisions.
func (c *codexRemote) askRemote(ctx context.Context, ix proto.Interaction, parentSession string) (proto.Resolution, bool) {
	n := c.n
	if n.peer == nil || ctx.Err() != nil {
		return proto.Resolution{}, false
	}
	defer n.enterActiveAsk(ctx, ix)()
	ctx, cancel := context.WithDeadline(ctx, ix.ExpiresAt)
	defer cancel()
	args := struct {
		Interaction          proto.Interaction `json:"interaction"`
		Origin               string            `json:"origin"`
		CodexParentSessionID string            `json:"codex_parent_session_id,omitempty"`
	}{ix, n.assistantOrigin(ix.SessionID), parentSession}
	var reply struct {
		proto.Resolution
		SupervisorDecision bool `json:"supervisor_decision"`
	}
	err := n.peer.Call(ctx, "interaction.create", args, &reply)
	if err != nil {
		method := "interaction.cancel"
		if ix.Kind == proto.IxPlan && errors.Is(ctx.Err(), context.Canceled) {
			method = "interaction.dismiss"
		}
		_ = n.peer.Notify(method, map[string]any{"id": ix.ID, "created_at": ix.CreatedAt})
	}
	res := reply.Resolution
	fromSupervisor := reply.SupervisorDecision && parentSession != "" && ix.Kind == proto.IxPermission &&
		res.AnsweredBy == proto.AnsweredByAssistant && res.Allow != nil && !res.Always && !res.Cancel
	return res, codexask.ValidRemoteResolution(err, ctx.Err(), res, fromSupervisor, ix)
}

// confirmPlan waits off the app-server read loop.
func (c *codexRemote) confirmPlan(ctx context.Context, t remoteThread, plan *remotePlan) {
	defer func() {
		plan.cancel()
		c.mu.Lock()
		if current := c.threads[t.id]; current.plan == plan {
			current.plan = nil
			c.threads[t.id] = current
		}
		c.mu.Unlock()
	}()
	if ctx.Err() != nil || c.n.sessionBlocked(t.publicID, t.cwd) {
		return
	}
	now := time.Now().UTC()
	afterMode := firstNonEmpty(proto.PlanAfterMode(c.n.planThen(t.publicID)), "default")
	ix := proto.Interaction{ID: codexInteractionID(t.publicID, "plan", plan.item, "", ""), SessionID: t.publicID,
		Cwd: t.cwd, SessionTitle: t.title, Kind: proto.IxPlan, Agent: "codex", ToolName: "ExitPlanMode", ToolUseID: plan.item,
		Plan: plan.text, PlanThen: afterMode, CreatedAt: now, ExpiresAt: now.Add(nodeclient.HookTimeout)}
	res, ok := c.askRemote(ctx, ix, "")
	if !ok || res.Cancel || res.Approve == nil {
		return
	}
	ctx, done := context.WithTimeout(ctx, 20*time.Second)
	defer done()
	err := c.continuePlan(ctx, t, plan, res, afterMode)
	if err == nil || errors.Is(err, errCodexPlanSuperseded) || errors.Is(err, context.Canceled) {
		return
	}
	c.n.logf("codex %s: continue plan: %v", t.publicID, err)
	c.mu.Lock()
	current, loaded := c.threads[t.id]
	if loaded && current.ended == plan.turn && current.turn == "" && !current.startingPersonaTurn &&
		(current.plan == plan || current.plan == nil) {
		current.failure = err.Error()
		current.failureKind = ""
		current.revision++
		c.threads[t.id] = current
	}
	c.mu.Unlock()
	c.n.notifyCodex()
}

func (c *codexRemote) continuePlan(ctx context.Context, t remoteThread, plan *remotePlan, res proto.Resolution, afterMode string) error {
	var next struct{ Prompt string }
	decision := codexPlanDecision{owner: c, plan: plan}
	if *res.Approve {
		decision.afterMode = afterMode
		if _, err := c.verifyPlan(ctx, t, plan); err != nil {
			return fmt.Errorf("verify approved plan: %w", err)
		}
		params := map[string]string{"threadId": t.id, "markdown": plan.text}
		// Fresh-thread prep can reject a plan that is already in this thread's history.
		if err := c.wire.call(ctx, "thread/prepareApprovedPlan", params, &next); err != nil || strings.TrimSpace(next.Prompt) == "" {
			next.Prompt = "Implement the plan."
		}
	} else if feedback := strings.TrimSpace(res.Feedback); feedback != "" {
		next.Prompt = prompts.RenderRefused(feedback)
	}
	if next.Prompt != "" {
		unlock, err := c.n.inputTurn(ctx, t.publicID)
		if err != nil {
			return err
		}
		defer unlock()
		return c.n.sendCodex(context.WithValue(ctx, codexPlanDecisionKey{}, decision), t.publicID, next.Prompt, nil)
	}
	return nil
}

var errCodexPlanSuperseded = errors.New("Codex plan is no longer pending")

// The caller holds c.mu.
func (c *codexRemote) planCurrent(t remoteThread, plan *remotePlan) bool {
	return c.ready && t.joined && !t.provisional && t.plan == plan && t.ended == plan.turn &&
		t.turn == "" && !t.startingPersonaTurn && (t.status == proto.StatusDone || t.status == proto.StatusIdle)
}

func (c *codexRemote) verifyPlan(ctx context.Context, t remoteThread, plan *remotePlan) (remoteThreadData, error) {
	owner, _, err := c.n.codexOwner(t.publicID)
	if err != nil || owner != c {
		return remoteThreadData{}, errCodexPlanSuperseded
	}
	c.mu.Lock()
	current := c.planCurrent(c.threads[t.id], plan)
	c.mu.Unlock()
	if !current || ctx.Err() != nil {
		return remoteThreadData{}, errCodexPlanSuperseded
	}
	var reply struct{ Thread remoteThreadData }
	params := map[string]any{"threadId": t.id, "includeTurns": true}
	err = c.wire.call(ctx, "thread/read", params, &reply)
	if codexMethodMissing(err) {
		// Paginated history may require reading turns through its own endpoint.
		params["includeTurns"] = false
		err = c.wire.call(ctx, "thread/read", params, &reply)
	}
	if err != nil {
		return remoteThreadData{}, err
	}
	d := reply.Thread
	if d.ID != t.id || d.Status.Type != "idle" {
		return remoteThreadData{}, errCodexPlanSuperseded
	}
	var latestID, latestStatus string
	if len(d.Turns) != 0 {
		latest := d.Turns[len(d.Turns)-1]
		latestID, latestStatus = latest.ID, latest.Status
	} else if d.HistoryMode == "paginated" {
		var page struct{ Data []codexRewindTurn }
		params := map[string]any{"threadId": t.id, "sortDirection": "desc", "itemsView": "notLoaded", "limit": 1}
		if err := c.wire.call(ctx, "thread/turns/list", params, &page); err != nil {
			return remoteThreadData{}, err
		}
		if len(page.Data) != 0 {
			latestID, latestStatus = page.Data[0].ID, page.Data[0].Status
		}
	}
	c.mu.Lock()
	current = c.planCurrent(c.threads[t.id], plan)
	c.mu.Unlock()
	if !current || ctx.Err() != nil || latestID != plan.turn || latestStatus != "completed" {
		return remoteThreadData{}, errCodexPlanSuperseded
	}
	return d, nil
}

func (c *codexRemote) sendDecision(ctx context.Context, id, text string) {
	if ctx.Err() == nil {
		if err := c.n.sendCodex(ctx, id, text, nil); err != nil {
			c.n.logf("codex %s: send decision follow-up: %v", id, err)
		}
	}
}
