package node

import (
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
)

// currentCwdForRow resolves the directory a live pane agent is working in NOW (#26986).
//
// Source precedence differs by engine:
//   - Claude writes the shell's directory into every transcript line after a Bash `cd`, including a cd inside a
//     persistent subshell whose foreground process cwd (a.ForegroundCwd) does not move, so the transcript's latest
//     cached cwd wins (it already applies the #2368 assistant/health rollback).
//   - Codex rollouts record only the startup cwd (transcript/codex.go session_meta; later shell cwd changes are not
//     written), while ForegroundCwd tracks the live foreground shell, so it wins here — matching codexSession's own
//     `ForegroundCwd then Cwd` preference (codex.go).
//
// The transcript read is a warm cache hit for a live row: sessionListIn already called n.meta for this id earlier in
// the same pass (sessions.go). "" means nothing new is known; fillCurrentGitPlace then no-ops against the start cwd.
func (n *Node) currentCwdForRow(s *proto.Session, a host.Agent, pass *codexListPass) string {
	if s == nil || s.Assistant {
		return ""
	}
	transcriptCwd := ""
	if p := n.transcriptPathIn(s.SessionID, pass); p != "" {
		if st, err := pass.stat(p); err == nil {
			transcriptCwd = n.meta(p, st).cwd
		}
	}
	return currentCwdChoice(a.Agent, a.ForegroundCwd, transcriptCwd)
}

// currentCwdChoice is the engine-specific precedence above, split out for tests.
func currentCwdChoice(agent, foregroundCwd, transcriptCwd string) string {
	if agent == "codex" {
		if foregroundCwd != "" {
			return foregroundCwd
		}
	}
	if transcriptCwd != "" {
		return transcriptCwd
	}
	return foregroundCwd
}
