package node

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/nwverse/persona/server/internal/agentexec/usagequota"
	"github.com/nwverse/persona/server/internal/proto"
)

func quotaProfileScope(agent, dir string) string {
	if !filepath.IsAbs(dir) {
		return ""
	}
	return usagequota.ProfileScopeKey(agent, realPath(dir))
}

func runtimeQuotaScope(runtime, launcher string) string {
	return proto.RuntimeQuotaScope(runtime, launcher)
}

// runtimeQuotaScope returns the node's quota scope for a runtime-backed launcher. For the built-in
// Antigravity launcher without an explicit API key override, it folds the active OAuth account stamp
// so switching accounts invalidates stale usage-limit health records on the hub.
func (n *Node) runtimeQuotaScope(runtime, launcher string) string {
	if runtime == agyRuntimeID && launcher == agyAgent && n != nil && n.home != "" &&
		os.Getenv("GEMINI_API_KEY") == "" && os.Getenv("GOOGLE_API_KEY") == "" {
		if stamp := agyEffectiveSignInStamp(filepath.Join(n.agyDataRoot(), "antigravity-oauth-token"), nil); stamp != "" && stamp != "none" {
			return proto.RuntimeAccountQuotaScope(runtime, launcher, stamp)
		}
	}
	return runtimeQuotaScope(runtime, launcher)
}

func (n *Node) withRuntimeQuotaScopes(list []proto.Launcher) []proto.Launcher {
	for i := range list {
		if list[i].Source == agyRuntimeID && list[i].Name == agyAgent {
			list[i].QuotaScope = n.runtimeQuotaScope(list[i].Source, list[i].Name)
		}
	}
	return list
}

// Fill only configuration known to select a profile. A dynamic shell wrapper
// stays on the older launcher-scoped path until it can identify its profile.
func launcherQuotaScopes(list []proto.Launcher) []proto.Launcher {
	list = slices.Clone(list)
	for i := range list {
		l := &list[i]
		if l.QuotaScope != "" {
			continue
		}
		if l.Agent == "" && l.BaseURL == "" {
			l.QuotaScope = quotaProfileScope("claude", l.ConfigDir)
		}
	}
	return list
}

func (n *Node) setTerminalQuotaScope(s *proto.Session) {
	if s.TurnErrorKind != proto.TurnErrorUsageLimit {
		return
	}
	var scope string
	switch s.Agent {
	case "", "claude":
		if path := n.claudeTranscript(s.SessionID, false); path != "" {
			projects := filepath.Dir(filepath.Dir(path))
			if filepath.Base(projects) == "projects" {
				scope = quotaProfileScope("claude", filepath.Dir(projects))
			}
		}
	case "codex":
		if src, ok := n.codexSource(s.SessionID); ok {
			scope = quotaProfileScope("codex", src.home)
		}
	}
	if scope != "" {
		s.SetQuotaScope(scope)
	}
}
