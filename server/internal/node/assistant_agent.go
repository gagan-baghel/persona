package node

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/node/nodekit"
	"github.com/nwverse/persona/server/internal/proto"
)

// assistantAgent is the agent a launcher runs, as far as the assistant goes: claude (headless -p, stream-json) or
// Codex or TRAE CLI (app-server). Anything else is refused with a reason the app shows (2026-11-01: a codex launcher used to fail
// every message on "unexpected argument '--input-format'"; Codex has its own backend since).
func (n *Node) assistantAgent(ctx context.Context, launcher string) (string, error) {
	if proto.IsExternalLauncher(launcher) {
		if n.external != nil {
			if target, ok := n.external.lookup(launcher); ok && target.Engine == "claude-code" {
				return "claude", nil
			}
		}
		return "", externalRefusal(ctx, "adapter_target_not_found")
	}
	switch launcher {
	case "claude", traexAgent:
		return launcher, nil
	}
	if n.assistantRuntime(launcher) != nil {
		return assistantOnRuntime, nil
	}
	if l, managed := n.managedLauncher(launcher); managed {
		return l.AgentType(), nil
	}
	// A known Codex launcher keeps its protocol even when the shell probe fails.
	if _, ok := n.codexArgv(launcher); ok {
		return "codex", nil
	}
	d, err := n.launcherProbeCached(ctx, launcher)
	if err != nil { // the caller's or the probe's: one that ran out of time sent nothing, a coded, retryable refusal
		return "", nodekit.PreparationFailed(fmt.Errorf("launcher %q probe did not answer; refusing to start a session: %w", launcher, err))
	}
	if d.Error != "" {
		return "", fmt.Errorf("launcher %q probe did not answer; refusing to start a session: %s", launcher, d.Error)
	}
	switch d.Agent {
	case "claude":
		return "claude", nil
	case "codex", traexAgent:
		return d.Agent, nil
	}
	return "", fmt.Errorf("启动器 %s 跑的是 %s，Persona 助手只能用启动 Claude Code、Codex、TRAE CLI 或能当助手的 runtime 的启动器（比如 DSH 插件的）：在 设置 › 助手 换一个", launcher, d.Agent)
}

// assistantResumeLauncher is what an existing conversation id resumes on when launcher was asked for. A conversation keeps the
// kind of agent it was started on: Claude Code can't resume a Codex thread, nor Codex a Claude transcript, nor either
// a runtime's conversation. The main conversation follows "Model Settings › Main Chat" on every message (#1518), so a setting
// moved to another kind made every message to it fail (`claude --resume <thread>`: "No conversation found", 2026-11-05).
// A launcher of another kind gives way to the conversation's own launcher, or the plain agent when that one is of
// another kind too (it was overwritten by such a failed start); "" for a runtime's conversation is its own (launcherOr).
// switched reports the change; a conversation of unknown kind (no transcript yet) takes launcher as asked.
func (n *Node) assistantResumeLauncher(ctx context.Context, id, launcher string, st sessionState) (own string, switched bool, err error) {
	if id == "" || launcher == "" {
		return launcher, false, nil
	}
	if proto.IsExternalLauncher(launcher) {
		return launcher, false, nil // explicit adapter picks must be refused, not silently replaced
	}
	if n.runtimeAssistant(id) {
		if n.assistantRuntime(launcher) == nil {
			return "", true, nil
		}
		return launcher, false, nil
	}
	kind := n.conversationAgent(id)
	if kind == "" {
		return launcher, false, nil
	}
	askedKind, err := n.assistantAgent(ctx, launcher)
	if err != nil {
		return "", false, err
	}
	if askedKind == kind {
		return launcher, false, nil
	}
	if st.Launcher != "" {
		storedKind, err := n.assistantAgent(ctx, st.Launcher)
		if err != nil {
			return "", false, err
		}
		if storedKind == kind {
			return st.Launcher, true, nil
		}
	}
	return kind, true, nil
}

// conversationAgent preserves the engine that owns a conversation across a cold resume.
func (n *Node) conversationAgent(id string) string {
	n.mu.Lock()
	p := n.processes.Session(id)
	n.mu.Unlock()
	if p != nil {
		return p.agent
	}
	path := n.transcriptPath(id)
	rollout := strings.HasPrefix(filepath.Base(path), "rollout-")
	if path != "" && (pathWithin(path, n.traexHome()) ||
		rollout && strings.HasPrefix(strings.ToLower(readCodexOrigin(path).originator), "traex")) {
		return traexAgent
	}
	if n.state != nil {
		st, _ := n.state.get(id)
		if st.Launcher == traexAgent {
			return traexAgent
		}
		if path == "" && st.Launcher != "" {
			if kind := n.launcherKind(context.Background(), st.Launcher); kind == "codex" || kind == traexAgent {
				return kind
			}
		}
	}
	switch {
	case path == "":
		if _, known := n.codexSource(id); known || strings.HasPrefix(id, "c0de-") {
			return "codex"
		}
		return ""
	case rollout:
		return "codex"
	default:
		return "claude"
	}
}

// launcherKind is the agent launcher runs for the assistant (assistantAgent), "" when it can't run it.
func (n *Node) launcherKind(ctx context.Context, launcher string) string {
	kind, err := n.assistantAgent(ctx, launcher)
	if err != nil {
		return ""
	}
	return kind
}

// launcherOr is launcher, or the conversation's own when none is given.
func launcherOr(launcher, own string) string {
	if launcher != "" {
		return launcher
	}
	return own
}

// agentOf is assistantAgent from the probe cache, for places that only need to know (no error).
func (n *Node) agentOf(launcher string) string {
	if a, err := n.assistantAgent(context.Background(), launcher); err == nil {
		return a
	}
	return "claude"
}
