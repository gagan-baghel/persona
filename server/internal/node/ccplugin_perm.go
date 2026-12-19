package node

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/hooks"
	"github.com/nwverse/persona/server/internal/hooks/hookwire"
	"github.com/nwverse/persona/server/internal/node/resident"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Permission, plan, question, and elicitation bridging for Persona's Claude Code plugin
// (integrations/claude-code-plugin, ccplugin.go).
//
// Outside Claude sessions (Claude Desktop, external terminals without a tmux pane, background sessions)
// do not run Persona's managed persona-hooks. When the session loads Persona's plugin with the
// "permissions" capability and passes ccPluginServesPermissions, the plugin bridges classic.PermissionRequest
// over POST /claude-plugin/v1/permission using renewable long polls (each <= 25 s under Claude Code's 30 s
// fetch limit) keyed by (session_id, pid, req_id). Each distinct request spawns one background goroutine
// reusing hooks.go's card builders, hookdecided.go dedup, and n.ask(ctx, ix), naturally supporting concurrent
// "Also waiting" prompts. Computer-side completions (classic.PostToolUse, classic.PermissionDenied,
// turn.complete, or a slower local hook winning the race) call POST /claude-plugin/v1/permission-done to
// cancel n.ask and withdraw the phone card immediately (recording answered_by: "terminal" for verified
// PostToolUse approvals).

const (
	// ccPluginPermBodyMost allows large ExitPlanMode plans or Write/Edit tool_input payloads on /permission.
	ccPluginPermBodyMost    = 4 << 20
	ccPluginPermRequestMost = ccPluginPermBodyMost + (64 << 10)
	// ccPluginPersonaHookTTL bounds how long a remembered persona-hooks process stays in memory.
	ccPluginPersonaHookTTL = 24 * time.Hour
)

var (
	// ccPluginPermTTL bounds how long a single plugin permission card may stay open.
	// The pending/completed ledger retention and idle abandonment windows live
	// with the process-long resident ledger (resident.PermDoneTTL/PermIdleTTL).
	ccPluginPermTTL = nodeclient.HookTimeout
)

// ccPluginPermID scopes a plugin permission request to one live Claude process and session so two concurrent
// processes generating the same req_id in the same millisecond never collide. The authoritative key lives in the
// process-long resident ledger (resident.PermID); this alias keeps node-root call sites and tests readable.
type ccPluginPermID = resident.PermID

type ccPluginPersonaHook struct {
	pid int
	at  time.Time
}

// ccPluginPerm is one pending or settled plugin permission request. Its state
// machine and wait signal live in the process-long resident ledger so every
// Node generation of a Resident process shares the same entry and interaction
// identity (#33387 W6-3b). Standalone/test Nodes bind a private ledger.
type ccPluginPerm = resident.Perm

// notePersonaHook records that session id runs Persona's managed non-report-only hooks (persona-hooks or
// claude-settings.json), immediately revoking plugin permission authorization and cancelling any active
// plugin permission card for that session to guarantee zero double cards.
func (r *ccPluginRegistry) notePersonaHook(sessionID string, pid int) {
	if sessionID == "" {
		return
	}
	now := time.Now()
	r.mu.Lock()
	if r.personaHooks == nil {
		r.personaHooks = map[string]ccPluginPersonaHook{}
	}
	for sid, rec := range r.personaHooks {
		if now.Sub(rec.at) > ccPluginPersonaHookTTL {
			delete(r.personaHooks, sid)
		}
	}
	prev := r.personaHooks[sessionID]
	if pid <= 0 {
		pid = prev.pid
	}
	r.personaHooks[sessionID] = ccPluginPersonaHook{pid: pid, at: now}
	if s := r.sessions[sessionID]; s != nil && s.permAuthorized && (pid <= 0 || s.pid == pid) {
		s.permAuthorized = false
		if s.poll != nil {
			select {
			case s.poll <- ccPluginDelivery{Messages: []ccPluginMessage{}}:
			default:
			}
			s.poll, s.done = nil, nil
		}
	}
	r.mu.Unlock()
	for _, p := range r.permLedger().CancelSession(sessionID, pid) {
		p.CancelAsPassthrough()
	}
}

func (r *ccPluginRegistry) hasPersonaHook(sessionID string, pid int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.personaHooks[sessionID]
	if !ok || time.Since(rec.at) > ccPluginPersonaHookTTL {
		return false
	}
	return rec.pid == 0 || pid == 0 || rec.pid == pid
}

// hasActivePermission reports whether session id currently has an unanswered plugin permission card.
func (r *ccPluginRegistry) hasActivePermission(sessionID string) bool {
	return r.permLedger().HasActive(sessionID)
}

// coversAsk reports whether an active plugin AskUserQuestion permission request already covers (sessionID, toolUseID).
// This allows outsideAskCard to suppress duplicate clq_ cards only when the plugin genuinely owns that question,
// preserving fallback clq_ cards for questions opened before the plugin's initial /poll authorization.
func (r *ccPluginRegistry) coversAsk(sessionID, toolUseID string) bool {
	return r.permLedger().CoversAsk(sessionID, toolUseID)
}

// ccPluginServesPermissions reports whether claude c should bridge interactive permissions through the
// Persona plugin: it must be served by the plugin, not an assistant session, and not managed by persona-hooks.
func (n *Node) ccPluginServesPermissions(c claudeProc) bool {
	if !ccPluginServes(n, c) {
		return false
	}
	if n.isAssistantSession(c.SessionID) || n.hasPersonaHooks(c) {
		return false
	}
	return true
}

func (n *Node) hasPersonaHooks(c claudeProc) bool {
	if n.ccPlugins.hasPersonaHook(c.SessionID, c.pid) {
		return true
	}
	return n.claudeArgvHasPersonaHooks(c.pid)
}

func (n *Node) claudeArgvHasPersonaHooks(pid int) bool {
	if pid <= 0 {
		return false
	}
	args, err := processArgv(pid)
	if err != nil || len(args) == 0 {
		return false
	}
	baseDir := n.dir
	if baseDir == "" && n.home != "" {
		baseDir = filepath.Join(n.home, ".persona")
	}
	if baseDir == "" {
		return false
	}
	claudeHooksDir := filepath.Join(baseDir, "claude-hooks")
	assistantHooksDir := filepath.Join(baseDir, "assistant-hooks")
	claudeSettingsPath := filepath.Join(baseDir, "claude-settings.json")
	assistantSettingsPath := filepath.Join(baseDir, "assistant-settings.json")
	matchPath := func(got, want string) bool {
		if got == "" || want == "" {
			return false
		}
		if sameDir(got, want) {
			return true
		}
		return sameDir(filepath.Dir(filepath.Clean(got)), filepath.Dir(filepath.Clean(want))) &&
			filepath.Base(filepath.Clean(got)) == filepath.Base(filepath.Clean(want))
	}
	matchHooksDir := func(p string) bool {
		return matchPath(p, claudeHooksDir) || matchPath(p, assistantHooksDir)
	}
	matchSettings := func(p string) bool {
		return matchPath(p, claudeSettingsPath) || matchPath(p, assistantSettingsPath) ||
			(sameDir(filepath.Dir(p), filepath.Join(baseDir, "launcher-settings")) && strings.HasPrefix(filepath.Base(p), "readonly-"))
	}
	for i, a := range args {
		switch {
		case a == "--":
			return false
		case a == "--plugin-dir" && i+1 < len(args):
			if matchHooksDir(args[i+1]) {
				return true
			}
		case strings.HasPrefix(a, "--plugin-dir="):
			if matchHooksDir(strings.TrimPrefix(a, "--plugin-dir=")) {
				return true
			}
		case a == "--settings" && i+1 < len(args):
			if matchSettings(args[i+1]) {
				return true
			}
		case strings.HasPrefix(a, "--settings="):
			if matchSettings(strings.TrimPrefix(a, "--settings=")) {
				return true
			}
		}
	}
	return false
}

type ccPluginPermRequest struct {
	hookInput
	ReqID  string `json:"req_id"`
	WaitMS int64  `json:"wait_ms"`
}

// validCCPluginReqID matches bridge.ts's ID format: 1..128 ASCII letters, digits, '_' or '-'.
func validCCPluginReqID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// ccPluginPermission handles /permission and /elicitation: idempotently starts one card ask per
// (session_id, pid, req_id) and holds the HTTP request up to wait_ms (<= 25 s), returning decide, passthrough, or renew.
func (n *Node) ccPluginPermission(ctx context.Context, pid int, claude claudeProc, body []byte, event string) (int, any) {
	var req ccPluginPermRequest
	if json.Unmarshal(body, &req) != nil || !validID(string(req.SessionID)) || !validCCPluginReqID(req.ReqID) ||
		(event == "PermissionRequest" && req.ToolName == "") {
		return http.StatusBadRequest, map[string]any{"error": "invalid"}
	}
	sid := string(req.SessionID)
	if !n.ccPluginServesPermissions(claude) || n.peer == nil || n.ccPlugins.classicPassedOver(sid, pid) {
		return http.StatusOK, map[string]any{"action": "passthrough"}
	}
	if sess := n.claudeProcHerdrSession(claude); n.herdrSessionBlocked(sess) && !n.isAssistantSession(sid) && !n.keptSessions()[sid] {
		n.noteHerdrSessionID(sid, sess)
		return http.StatusOK, map[string]any{"action": "passthrough"}
	}
	cwd := cmp.Or(req.Cwd, claude.Cwd)
	if n.sessionBlocked(sid, cwd) {
		return http.StatusOK, map[string]any{"action": "passthrough"}
	}
	wait := time.Duration(req.WaitMS) * time.Millisecond
	if wait <= 0 || wait > ccPluginPollMost {
		wait = ccPluginPollMost
	}

	in := req.hookInput
	in.HookEventName, in.Cwd = event, cwd
	if len(in.ToolInput) == 0 {
		in.ToolInput = hookwire.Payload("{}")
	}
	var permKey string
	if event == "PermissionRequest" {
		permKey = hooks.PermissionKey(in)
	}

	entry, startAsk, alreadyDone := n.ccPlugins.acquirePerm(req, pid, permKey)
	if alreadyDone {
		return http.StatusOK, map[string]any{"action": "passthrough"}
	}
	if startAsk {
		n.rememberTranscript(in)
		go n.runCCPluginPermission(entry, claude, in)
	}

	entry.EnterWait()
	defer entry.LeaveWait()

	ready := entry.Ready()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ready:
		action, decision, _ := entry.Outcome()
		if action == "retry" {
			// The owning Connection generation vanished without an answer. The
			// shared ledger keeps the same entry/interaction id; the plugin's
			// transient-error retry re-enters Acquire and the current Node arms
			// the replacement ask. Fail closed: never answer allow here.
			return http.StatusServiceUnavailable, map[string]any{"error": "node_restarting"}
		}
		if action == "decide" && decision != nil {
			return http.StatusOK, map[string]any{"action": "decide", "decision": decision}
		}
		return http.StatusOK, map[string]any{"action": "passthrough"}
	case <-t.C:
		return http.StatusOK, map[string]any{"action": "renew"}
	case <-ctx.Done():
		return http.StatusOK, map[string]any{"action": "renew"}
	}
}

// acquirePerm joins the process-long permission ledger, creating the entry on
// first observation or re-arming it after a connection-generation retry.
func (r *ccPluginRegistry) acquirePerm(req ccPluginPermRequest, pid int, permKey string) (entry *ccPluginPerm, startAsk, alreadyDone bool) {
	proj := resident.NewPermRequest(string(req.SessionID), pid, req.ReqID, string(req.ToolUseID),
		req.ToolName, string(req.AgentID), permKey)
	return r.permLedger().Acquire(proj, time.Now())
}

// permEntryForTest is the white-box lookup the node-root permission tests use
// after the ledger moved to the resident package. It returns nil when absent.
func (r *ccPluginRegistry) permEntryForTest(sessionID string, pid int, reqID string) *ccPluginPerm {
	return r.permLedger().Lookup(resident.NewPermID(sessionID, pid, reqID))
}

// setPermIdleTTLForTest shortens the ledger's idle abandonment window for a
// test and restores it through the returned function.
func setPermIdleTTLForTest(d time.Duration) func() {
	old := resident.PermIdleTTL
	resident.PermIdleTTL = d
	return func() { resident.PermIdleTTL = old }
}

// seedActivePermForTest installs one open permission entry in the registry's
// ledger so status/recovery tests can model a pending plugin card without an
// HTTP round trip.
func (r *ccPluginRegistry) seedActivePermForTest(sessionID string) {
	ledger := r.permLedger()
	entry := resident.NewPermForTest(resident.NewPermRequest(sessionID, 0, "seed", "", "Bash", "", ""), time.Now())
	ledger.SeedForTest(entry)
}

// ccPluginPermAttempt scopes the hooks.InteractionID fallback attempt salt to (pid, reqID) so two concurrent
// Claude processes sharing a session never generate the same Hub card ID when tool_use_id is absent,
// while renewals from the same process remain deterministic.
func ccPluginPermAttempt(pid int, reqID string) string {
	return fmt.Sprintf("p%d:%s", pid, reqID)
}

func (n *Node) runCCPluginPermission(entry *ccPluginPerm, claude claudeProc, in hookInput) {
	sid := entry.SessionID()
	defer n.hookFlights.enter(sid)()

	baseCtx := context.WithValue(context.Background(), terminalDecidedKey{}, entry.Decided())
	askCtx, cancel := context.WithTimeout(baseCtx, ccPluginPermTTL)
	defer cancel()
	if !entry.AttachCancel(cancel) {
		return // already cancelled before goroutine started
	}
	watchCtx, stopWatch := n.watchAgent(askCtx, sockRequest{
		AgentPID:   claude.pid,
		AgentStart: claudeFileStart(claude.ProcStart),
	})
	defer stopWatch()

	ix := proto.Interaction{
		ID:              hooks.InteractionID(in, ccPluginPermAttempt(entry.PID(), entry.ReqID())),
		SessionID:       sid,
		Agent:           "claude",
		Cwd:             in.Cwd,
		CreatedAt:       entry.CreatedAt().UTC(),
		ExpiresAt:       time.Now().Add(ccPluginPermTTL).UTC(),
		ToolName:        in.ToolName,
		ToolUseID:       string(in.ToolUseID),
		ToolInput:       json.RawMessage(in.ToolInput),
		Resumable:       true,
		AgentID:         string(in.AgentID),
		AgentType:       string(in.AgentType),
		MCPServerName:   in.MCPServerName,
		MCPConfigSource: in.MCPConfigSource,
		ContextText:     approvalContextText(in.LastAssistantMessage),
	}
	if in.MCPServer != nil {
		ix.MCPServerName, ix.MCPConfigSource = in.MCPServer.Name, in.MCPServer.Source
	}
	if p := n.transcriptPath(sid); p != "" {
		if st, err := os.Stat(p); err == nil {
			m := n.meta(p, st)
			ix.SessionTitle = m.title
			if ix.Cwd == "" {
				ix.Cwd = m.cwd
			}
		}
	}
	if ix.SessionTitle == "" && claude.NameSource != "derived" {
		ix.SessionTitle = claude.Name
	}
	if ix.SessionTitle == "" && ix.Cwd != "" {
		ix.SessionTitle = filepath.Base(ix.Cwd)
	}

	decision, retry := n.askCCPluginPermission(watchCtx, claude, in, ix)
	if retry {
		// The Connection generation vanished. Keep the entry open under the
		// same interaction id and let the next renewal poll re-arm it on the
		// current Node; never settle an allow/deny here.
		entry.FinishRetry()
		return
	}
	if decision != nil {
		entry.Finish("decide", decision)
		return
	}
	entry.Finish("passthrough", nil)
}

func (n *Node) askCCPluginPermission(ctx context.Context, claude claudeProc, in hookInput, ix proto.Interaction) (decision map[string]any, retry bool) {
	sid := string(in.SessionID)
	if in.HookEventName == "Elicitation" {
		if !elicitationInteraction(in, &ix) {
			return nil, false
		}
		res, ok, err := n.ask(ctx, ix)
		if err != nil || !ok {
			return nil, errors.Is(err, errNodeGone)
		}
		output, _ := elicitationOutput(ix, res).(map[string]any)
		return output, false
	}
	switch in.ToolName {
	case "ExitPlanMode":
		var p struct {
			Plan string `json:"plan"`
		}
		_ = json.Unmarshal(in.ToolInput, &p)
		ix.Kind, ix.Plan, ix.PlanThen = proto.IxPlan, p.Plan, n.planThen(sid)
		ctx, answered, stop := n.decided.Watch(ctx, in)
		defer stop()
		if n.decided.Grace(ctx, answered) {
			return nil, false
		}
		res, ok, err := n.ask(ctx, ix)
		if errors.Is(err, errNodeGone) {
			return nil, true
		}
		if answered() || err != nil || !ok || res.Approve == nil {
			return nil, false
		}
		if !*res.Approve {
			msg := res.ReceiptMessage
			if msg == "" {
				// Older manager: keep the legacy composition; current managers send the unified actor-attributed receipt.
				msg = "用户在手机上打回了这个计划。"
				if strings.TrimSpace(res.Feedback) != "" {
					msg += "修改意见：" + res.Feedback
				}
			}
			return map[string]any{"behavior": "deny", "message": msg}, false
		}
		mode := cmp.Or(proto.PlanAfterMode(ix.PlanThen), res.Mode, proto.ModeBypass)
		if desktopEntrypoint(claude.Entrypoint) {
			mode = desktopStartMode(mode) // Desktop drops bypassPermissions, including a saved plan_then choice.
		}
		if n.peer != nil && res.ModeActor != nil {
			_ = n.peer.Notify(proto.EventModeSet, proto.ModeSetEvent{SessionID: sid, From: in.PermissionMode, To: mode, Actor: res.ModeActor})
		}
		var input map[string]any
		_ = json.Unmarshal(in.ToolInput, &input)
		if input == nil {
			input = map[string]any{}
		}
		return map[string]any{
			"behavior":           "allow",
			"updatedInput":       input,
			"updatedPermissions": []any{map[string]any{"type": "setMode", "mode": mode, "destination": "session"}},
		}, false

	case askTool:
		if !questionInteraction(in, &ix) {
			return nil, false
		}
		if proto.HasDuplicateQuestionText(ix.Questions) {
			return map[string]any{"behavior": "deny", "message": duplicateQuestionReason}, false
		}
		ctx, answered, stop := n.decided.Watch(ctx, in)
		defer stop()
		if n.decided.Grace(ctx, answered) {
			return nil, false
		}
		// If a fallback clq_ card is already published for this session, withdraw it synchronously before
		// publishing the replacement ix_ card so each pending question has only one home on the hub.
		if n.cx.hasOutsideAsk(sid) {
			n.syncCodexCards(ctx)
		}
		res, ok, err := n.ask(ctx, ix)
		if errors.Is(err, errNodeGone) {
			return nil, true
		}
		if answered() {
			return nil, false
		}
		if res.Dismiss {
			// Remember the owner's hand-back so subsequent scans do not resurrect a fallback clq_ card
			// while the computer still displays the same question.
			n.dismissOutsideAskFor(sid, string(in.ToolUseID))
			return nil, false
		}
		if err == nil && ok && res.Cancel {
			n.holdOutsideAskFor(sid, string(in.ToolUseID))
			return map[string]any{"behavior": "deny", "message": prompts.RenderQuestionCancelled()}, false
		}
		if err != nil || !ok || len(res.Answers) == 0 {
			return nil, false
		}
		n.holdOutsideAskFor(sid, string(in.ToolUseID))
		var input map[string]any
		_ = json.Unmarshal(in.ToolInput, &input)
		if input == nil {
			input = map[string]any{}
		}
		input["answers"] = res.Answers
		return map[string]any{"behavior": "allow", "updatedInput": input}, false

	default:
		ix.Kind, ix.Summary = proto.IxPermission, toolSummary(in.ToolName, json.RawMessage(in.ToolInput))
		ctx, answered, stop := n.decided.Watch(ctx, in)
		defer stop()
		if n.decided.Grace(ctx, answered) {
			return nil, false
		}
		res, ok, err := n.ask(ctx, ix)
		if errors.Is(err, errNodeGone) {
			return nil, true
		}
		if answered() || err != nil || !ok || res.Allow == nil {
			return nil, false
		}
		if !*res.Allow {
			msg := res.ReceiptMessage
			if msg == "" {
				msg = res.Message
				if msg == "" {
					msg = "用户在手机上拒绝了这次调用。"
				}
			}
			return map[string]any{"behavior": "deny", "message": msg}, false
		}
		var input map[string]any
		_ = json.Unmarshal(in.ToolInput, &input)
		if input == nil {
			input = map[string]any{}
		}
		d := map[string]any{"behavior": "allow", "updatedInput": input}
		if res.Always {
			d["updatedPermissions"] = []any{map[string]any{
				"type":        "addRules",
				"rules":       []any{map[string]any{"toolName": in.ToolName}},
				"behavior":    "allow",
				"destination": "session",
			}}
		}
		return d, false
	}
}

type ccPluginPermDoneRequest struct {
	SessionID string          `json:"session_id"`
	ReqID     string          `json:"req_id"`
	ReqIDs    []string        `json:"req_ids"`
	ToolUseID string          `json:"tool_use_id"`
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
	TurnID    string          `json:"turn_id"`
	AgentID   string          `json:"agent_id"`
	Reason    string          `json:"reason"`
}

// ccPluginPermissionDone handles POST /claude-plugin/v1/permission-done: cancels matching pending
// plugin permission asks by (session_id, pid, req_id), tool_use_id, turn, or unambiguous tool input key
// so the phone card withdraws immediately and any waiting renewal poll exits with passthrough.
// Verified computer-side approvals (reason "post_tool_use") withdraw with interaction.dismiss so history
// preserves answered_by: "terminal".
func (n *Node) ccPluginPermissionDone(pid int, claude claudeProc, body []byte) (int, any) {
	var req ccPluginPermDoneRequest
	if json.Unmarshal(body, &req) != nil || !validID(req.SessionID) {
		return http.StatusBadRequest, map[string]any{"error": "invalid"}
	}
	terminal := req.Reason == "post_tool_use"
	cancelled := n.ccPlugins.completePerm(req, pid)
	for _, p := range cancelled {
		p.CancelWithReason(terminal)
	}
	return http.StatusOK, map[string]any{"ok": true}
}

func (r *ccPluginRegistry) completePerm(req ccPluginPermDoneRequest, pid int) []*ccPluginPerm {
	key := ""
	if req.ToolName != "" && req.ReqID == "" && len(req.ReqIDs) == 0 {
		key = hooks.PermissionKey(hookInput{
			SessionID: wireids.SessionID(req.SessionID),
			AgentID:   hookwire.AgentID(req.AgentID),
			ToolName:  req.ToolName,
			ToolInput: hookwire.Payload(req.ToolInput),
		})
	}
	proj := resident.NewPermCompleteRequest(req.SessionID, pid, req.ReqID, req.ReqIDs,
		string(req.ToolUseID), req.AgentID, req.ToolName, key, req.Reason == "turn_complete")
	return r.permLedger().Complete(proj, time.Now())
}

func (n *Node) outsideAskIDFor(sessionID, toolUseID string) string {
	if toolUseID == "" {
		if c, ok := n.outsideClaude(sessionID); ok {
			if call := n.pendingOutsideAsk(c); call != nil {
				toolUseID = call.ToolUseID
			}
		}
	}
	if toolUseID == "" {
		return ""
	}
	return outsideAskPrefix + shortHash(sessionID+"\x00"+toolUseID)
}

func (n *Node) dismissOutsideAskFor(sessionID, toolUseID string) {
	if id := n.outsideAskIDFor(sessionID, toolUseID); id != "" {
		n.cx.dismiss(sessionID, id)
	}
}

func (n *Node) holdOutsideAskFor(sessionID, toolUseID string) {
	if id := n.outsideAskIDFor(sessionID, toolUseID); id != "" {
		n.cx.hold(sessionID, id)
	}
}
