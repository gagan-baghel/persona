package node

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/node/netdiag"
	"github.com/nwverse/persona/server/internal/proto"
)

// The dead-proxy detection core (proxy reachability, address parsing and the
// withoutDeadProxies pruning) lives in node/netdiag. The lowercase wrappers
// below keep the node root's launcher wiring and tests on the old entry points;
// the *Node-coupled settings.json reads stay here.

// proxyVars: the variables Claude Code (Node's fetch) takes a proxy from.
var proxyVars = netdiag.ProxyVars

func proxyAnswers(raw string) bool            { return netdiag.ProxyAnswers(raw) }
func dialAnswers(addr string, tries int) bool { return netdiag.DialAnswers(addr, tries) }
func gatewayAnswers(base string) bool         { return netdiag.GatewayAnswers(base) }
func proxyAddr(raw string) string             { return netdiag.ProxyAddr(raw) }
func proxyShown(raw string) string            { return netdiag.ProxyShown(raw) }

func withoutDeadProxies(env, own []string, base string, warn func(string)) []string {
	return netdiag.WithoutDeadProxies(env, own, base, warn)
}

// userSettingsEnv is the env of the user's settings.json, in the Claude config directory the launcher's claude uses
// (env's CLAUDE_CONFIG_DIR, else the legacy default): what Claude Code applies over the environment it starts with. nil when
// there is none.
func (n *Node) userSettingsEnv(env map[string]any, configDir ...string) map[string]any {
	dir := n.defaultClaudeDir()
	if len(configDir) > 0 {
		dir = configDir[0]
	}
	if d, ok := env["CLAUDE_CONFIG_DIR"].(string); ok && d != "" {
		dir = proto.ExpandHome(d, n.home)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return nil
	}
	var user struct {
		Env map[string]any `json:"env"`
	}
	if json.Unmarshal(b, &user) != nil {
		return nil
	}
	return user.Env
}

// userNoProxy is the bypass lists the user's settings env sets for l's claude, by spelling (userSettingsEnv): what
// Claude Code applies over the environment it starts with, so they come before the shell's or the node's (#6238).
func (n *Node) userNoProxy(l proto.ManagedLauncher, configDir ...string) map[string]string {
	env := map[string]any{}
	if len(configDir) == 0 {
		env["CLAUDE_CONFIG_DIR"] = providerEnv(l, "", "", false)["CLAUDE_CONFIG_DIR"]
	}
	user := n.userSettingsEnv(env, configDir...)
	out := map[string]string{}
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		if v, _ := user[k].(string); v != "" {
			out[k] = v
		}
	}
	return out
}

// deadSettingsProxies: the proxy variables the user's settings env (settings.json of the Claude config directory the
// launcher's claude uses, which Claude Code applies over the environment it starts with) names a proxy in that does
// not answer, for a launcher's settings env that sets none of them itself, when its gateway at base answers without:
// each to be set empty there (settings env cannot unset).
func (n *Node) deadSettingsProxies(env map[string]any, base string, configDir ...string) []string {
	user := n.userSettingsEnv(env, configDir...)
	var dead []string
	for _, k := range proxyVars {
		if _, ours := env[k]; ours {
			continue
		}
		if v, ok := user[k].(string); ok && v != "" && !proxyAnswers(v) {
			dead = append(dead, k)
		}
	}
	if len(dead) == 0 || !gatewayAnswers(base) {
		return nil
	}
	return dead
}
