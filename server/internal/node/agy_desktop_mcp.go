package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

const (
	// agyDesktopMCPServerName is the scoped MCP server key written to ~/.gemini/config/mcp_config.json.
	// Distinct from "persona" so it never collides with a user's own entry or agy acp's per-session server.
	agyDesktopMCPServerName = "persona-desktop"
	// agyDesktopMCPOffFile, in the node's directory, opts out of automatic Antigravity Desktop MCP registration.
	agyDesktopMCPOffFile = "agy-desktop-mcp.off"
)

func (n *Node) agyDesktopMCPConfigFile() string {
	if n == nil || n.home == "" {
		return ""
	}
	return filepath.Join(n.home, ".gemini", "config", "mcp_config.json")
}

// agyDesktopPresent reports whether an Antigravity Desktop data directory exists for this node's home
// (or ANTIGRAVITY_APP_DATA_DIR).
func (n *Node) agyDesktopPresent() bool {
	if n == nil {
		return false
	}
	for _, root := range agyDesktopDataRootsFor(n.home) {
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func (n *Node) agyDesktopMCPOptedOut() bool {
	if n == nil || n.dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(n.dir, agyDesktopMCPOffFile))
	return err == nil
}

func agyDesktopMCPWanted(bin, dir, home string) (json.RawMessage, error) {
	bin = stableAgyHookBinIn(bin, dir, home)
	if bin == "" {
		return nil, errors.New("persona binary path is empty")
	}
	var env jsonObject
	env.set("PERSONA_MCP_SCOPE", nodeclient.MCPScopeDesktop)
	if dir != "" && dir != identity.DataDir(home) {
		env.set("PERSONA_HOME", dir)
	}
	var entry jsonObject
	entry.set("command", bin)
	entry.set("args", []string{"mcp"})
	entry.set("env", env)
	return marshalPlain(entry)
}

func resolveAgyDesktopMCPTarget(path string) (string, error) {
	if path == "" {
		return "", errors.New("mcp_config.json path is empty")
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", fmt.Errorf("symlink target unreadable, left alone: %w", err)
		}
		return real, nil
	}
	return path, nil
}

// installAgyDesktopMCP idempotently reconciles the "persona-desktop" entry in mcp_config.json.
// Missing or empty/whitespace-only files are initialized; all other top-level keys and mcpServers entries are
// preserved verbatim; malformed files and non-object mcpServers values are left untouched; writes are atomic and
// preserve symlinks.
func installAgyDesktopMCP(path string, want json.RawMessage) (bool, error) {
	target, err := resolveAgyDesktopMCPTarget(path)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return false, err
	}
	return editSettings(target, true, func(top *jsonObject) (bool, error) {
		var servers jsonObject
		if raw, ok := top.get("mcpServers"); ok && len(bytes.TrimSpace(raw)) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			if err := json.Unmarshal(raw, &servers); err != nil {
				return false, fmt.Errorf("mcpServers is not a JSON object, left alone: %w", err)
			}
		}
		if cur, ok := servers.get(agyDesktopMCPServerName); ok && sameGroups([]json.RawMessage{cur}, []json.RawMessage{want}) {
			return false, nil
		}
		servers.set(agyDesktopMCPServerName, want)
		top.set("mcpServers", servers)
		return true, nil
	})
}

// uninstallAgyDesktopMCP removes only "persona-desktop" from mcpServers without touching other entries.
func uninstallAgyDesktopMCP(path string) (bool, error) {
	target, err := resolveAgyDesktopMCPTarget(path)
	if err != nil {
		return false, err
	}
	return editSettings(target, false, func(top *jsonObject) (bool, error) {
		raw, ok := top.get("mcpServers")
		if !ok || len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return false, nil
		}
		var servers jsonObject
		if err := json.Unmarshal(raw, &servers); err != nil {
			return false, fmt.Errorf("mcpServers is not a JSON object, left alone: %w", err)
		}
		if _, exists := servers.get(agyDesktopMCPServerName); !exists {
			return false, nil
		}
		servers.remove(agyDesktopMCPServerName)
		top.set("mcpServers", servers)
		return true, nil
	})
}

func agyDesktopMCPState(path string, want json.RawMessage) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return "missing", nil
	}
	var top jsonObject
	if err := json.Unmarshal(b, &top); err != nil {
		return "", fmt.Errorf("not a JSON object: %w", err)
	}
	raw, ok := top.get("mcpServers")
	if !ok || len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "missing", nil
	}
	var servers jsonObject
	if err := json.Unmarshal(raw, &servers); err != nil {
		return "", fmt.Errorf("mcpServers is not a JSON object: %w", err)
	}
	cur, ok := servers.get(agyDesktopMCPServerName)
	if !ok {
		return "missing", nil
	}
	if sameGroups([]json.RawMessage{cur}, []json.RawMessage{want}) {
		return "installed", nil
	}
	return "stale", nil
}

// ensureAgyDesktopMCP reconciles the "persona-desktop" MCP entry on machines where Antigravity Desktop is present.
func (n *Node) ensureAgyDesktopMCP() {
	if !n.agyDesktopPresent() {
		return
	}
	n.ensureAgyDesktopMCPForRuntime()
}

// ensureAgyDesktopMCPForRuntime reconciles the "persona-desktop" MCP entry once an antigravity-desktop runtime
// connects or Desktop is present, respecting opt-out and scoped/unconfigured node guards.
func (n *Node) ensureAgyDesktopMCPForRuntime() {
	if n == nil || n.sessionScope != nil || n.home == "" || n.dir == "" || n.bin == "" || n.agyDesktopMCPOptedOut() {
		return
	}
	want, err := agyDesktopMCPWanted(n.bin, n.dir, n.home)
	if err != nil {
		return
	}
	path := n.agyDesktopMCPConfigFile()
	switch changed, err := installAgyDesktopMCP(path, want); {
	case err != nil:
		n.logf("agy desktop mcp (%s): %v", path, err)
	case changed:
		n.logf("agy desktop mcp installed in %s", path)
	}
}

// AgyDesktopMCPCommand is `personad node agy-desktop-mcp [status|install|uninstall]`: manages Persona's scoped
// "persona-desktop" entry in ~/.gemini/config/mcp_config.json. uninstall removes it and writes agy-desktop-mcp.off
// so the node does not put it back; install removes the opt-out and reconciles the entry.
func AgyDesktopMCPCommand(args []string, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := identity.DataDir(home)
	_, bin, err := selfProgram(home, dir)
	if err != nil {
		return err
	}
	bin = nodeProgramForDir(context.Background(), nodeclient.SocketPath(), home, dir, bin)
	return runAgyDesktopMCPCommand(home, dir, bin, args, out)
}

func runAgyDesktopMCPCommand(home, dir, bin string, args []string, out io.Writer) error {
	n := &Node{home: home, dir: dir, bin: bin}
	path := n.agyDesktopMCPConfigFile()
	say := func(format string, a ...any) { fmt.Fprintf(out, format+"\n", a...) }
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	if len(args) > 1 {
		return errors.New("usage: personad node agy-desktop-mcp [status|install|uninstall]")
	}
	switch sub {
	case "status":
		want, err := agyDesktopMCPWanted(bin, dir, home)
		if err != nil {
			return err
		}
		st, err := agyDesktopMCPState(path, want)
		if err != nil {
			return err
		}
		if st == "missing" && n.agyDesktopMCPOptedOut() {
			st = "opted-out"
		}
		say("agy-desktop-mcp: %s (%s)", st, path)
	case "install":
		_ = os.Remove(filepath.Join(dir, agyDesktopMCPOffFile))
		want, err := agyDesktopMCPWanted(bin, dir, home)
		if err != nil {
			return err
		}
		if _, err := installAgyDesktopMCP(path, want); err != nil {
			return err
		}
		say("agy-desktop-mcp: installed in %s", path)
	case "uninstall":
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, agyDesktopMCPOffFile), nil, 0o600); err != nil {
			return err
		}
		changed, err := uninstallAgyDesktopMCP(path)
		if err != nil {
			return err
		}
		say("agy-desktop-mcp: %s (%s)", map[bool]string{true: "removed", false: "not installed"}[changed], path)
	default:
		return errors.New("usage: personad node agy-desktop-mcp [status|install|uninstall]")
	}
	return nil
}
