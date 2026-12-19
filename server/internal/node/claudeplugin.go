package node

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/claudeplugin"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// The Persona plugin for Claude Code (internal/claudeplugin, docs/operations/link.md "Claude Code plugin"): the
// resident node keeps it installed by itself (on macOS, Windows and Linux unless turned off on the computer), says how it
// stands in node.info's claude_plugin and, when that changes, in a "claude.plugin" notification. `personad
// claude-plugin` (and `persona-link plugin`, which runs it) checks and changes it by hand.

// claudePluginKeeper is the resident node's keeper (nil in a node that is not resident).
var claudePluginKeeper atomic.Pointer[claudeplugin.Keeper]

var claudePluginAuto = runtime.GOOS == "darwin" || runtime.GOOS == "windows" || runtime.GOOS == "linux"

// ClaudePluginManager is the plugin's manager for this computer: the user's Claude Code config directories, the CLI
// found the way the node finds it (or the desktop app's own), the plugin this build carries.
func ClaudePluginManager(logf func(string, ...any)) *claudeplugin.Manager {
	home := userHome()
	data := identity.DataDir(home)
	bundle, err := claudeplugin.Embedded()
	if err != nil && logf != nil {
		logf("claude plugin: the plugin this build carries is unreadable: %v", err)
	}
	m := &claudeplugin.Manager{
		DataDir:     data,
		Bundle:      bundle,
		Dirs:        claudePluginDirs(home, data, os.Getenv("CLAUDE_CONFIG_DIR")),
		Logf:        logf,
		DefaultAuto: claudePluginAuto,
		InUse:       claudeConfigDirInUse(home, scanClaudeProcesses, answersPluginAsk),
	}
	m.FindClaude = func(ctx context.Context) (claudeplugin.Claude, bool) {
		var extra []string
		launcherCache.Lock()
		for _, l := range launcherCache.list {
			if l.Agent == "" || l.Agent == "claude" {
				extra = append(extra, l.ConfigDir)
			}
		}
		launcherCache.Unlock()
		m.Dirs = claudePluginDirs(home, data, os.Getenv("CLAUDE_CONFIG_DIR"), extra...)
		return findClaudeCLI(ctx)
	}
	return m
}

// claudeConfigDirInUse is the plugin manager's InUse: a Claude Code process of this user runs with the directory as
// its config directory (CLAUDE_CONFIG_DIR, or ~/.claude when it sets none), and answers (answersPluginAsk) does not
// say that the resident node would answer the question its session is asked for it (claudeplugin_ask.go, #24553).
// Only a process seen counts, so a scan that could not read every process holds nothing back.
func claudeConfigDirInUse(home string, scan func() map[int]procEnv, answers func(pid int) bool) func(dir string) bool {
	return func(dir string) bool {
		for pid, pe := range scan() {
			used := filepath.Join(home, ".claude")
			if pe.ConfigDir != "" {
				used = proto.ExpandHome(pe.ConfigDir, home)
			}
			if sameDir(used, dir) && (answers == nil || !answers(pid)) {
				return true
			}
		}
		return false
	}
}

// isTempClaudeDir excludes disposable profiles, including symlinks into temporary roots.
func isTempClaudeDir(dir string) bool {
	for _, path := range []string{dir, realPath(dir)} {
		path = strings.ToLower(strings.ReplaceAll(filepath.Clean(path), "\\", "/"))
		for _, root := range []string{os.TempDir(), "/tmp", "/private/tmp", "/var/tmp", "/var/folders", "/private/var/folders"} {
			root = strings.ToLower(strings.ReplaceAll(filepath.Clean(realPath(root)), "\\", "/"))
			if path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/") {
				return true
			}
		}
		for _, part := range strings.FieldsFunc(path, func(r rune) bool {
			return r == '/' || r == '-' || r == '_' || r == '.'
		}) {
			if part == "tmp" || part == "temp" {
				return true
			}
		}
	}
	return false
}

// tempClaudeDir is isTempClaudeDir; tests whose config directory lives under t.TempDir() count it as a user's
// (claudeDirsNotTemporary).
var tempClaudeDir = isTempClaudeDir

// claudePluginDirs manages user profiles only, deduplicated by real path.
func claudePluginDirs(home, data, env string, extra ...string) []string {
	var dirs []string
	for _, dir := range append([]string{filepath.Join(home, ".claude"), env}, extra...) {
		if dir = strings.TrimSpace(dir); dir == "" {
			continue
		}
		dir = proto.ExpandHome(dir, home)
		rel, err := filepath.Rel(realPath(data), realPath(dir))
		if (err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)) || tempClaudeDir(dir) {
			continue
		}
		if !slices.ContainsFunc(dirs, func(other string) bool { return claudeplugin.SameDir(other, dir) }) {
			dirs = append(dirs, filepath.Clean(dir))
		}
	}
	return dirs
}

// findClaudeCLI is the newest Claude Code CLI on this computer: the one on PATH (or where the node finds it,
// agentExecutable), or the desktop app's own copy (claudeDesktopCLIs).
func findClaudeCLI(ctx context.Context) (claudeplugin.Claude, bool) {
	var cands []string
	if exe, err := claudeExecutable(); err == nil {
		cands = append(cands, exe)
	}
	if desktop := claudeDesktopCLIs(runtime.GOOS, userHome()); len(desktop) > 0 {
		cands = append(cands, desktop[0]) // the newest the app keeps; older ones are left for it to clean up
	}
	run := claudeplugin.ExecRunner(os.TempDir())
	var best claudeplugin.Claude
	for _, exe := range cands {
		v := claudeplugin.Version(ctx, run, exe, filepath.Join(userHome(), ".claude"))
		if v == "" {
			continue
		}
		if best.Exe == "" || claudeplugin.Newer(v, best.Version) {
			best = claudeplugin.Claude{Exe: exe, Version: v}
		}
	}
	return best, best.Exe != ""
}

// claudeDesktopCLIs are the Claude Code CLIs the desktop app keeps for its Code sessions, newest first:
// <app data>/claude-code/<version>/<build>/claude.exe on Windows (measured 2026-11-16, Claude-3p); on macOS either inside
// <app data>/claude-code/<version>/<build>/claude.app/Contents/MacOS/claude (measured 2026-11-19, Claude-3p 2.1.326) or
// directly under the build/version directory.
func claudeDesktopCLIs(goos, home string) []string {
	return claudeDesktopCLIsIn(goos, desktopDataDirs(goos, home))
}

func claudeDesktopCLIsIn(goos string, dirs []string) []string {
	name := "claude"
	if goos == "windows" {
		name = "claude.exe"
	}
	var out []string
	for _, dir := range dirs {
		patterns := []string{
			filepath.Join(dir, "claude-code", "*", "*", name),
			filepath.Join(dir, "claude-code", "*", name),
		}
		if goos == "darwin" {
			patterns = append([]string{
				filepath.Join(dir, "claude-code", "*", "*", "claude.app", "Contents", "MacOS", name),
				filepath.Join(dir, "claude-code", "*", "claude.app", "Contents", "MacOS", name),
			}, patterns...)
		}
		for _, pattern := range patterns {
			m, _ := filepath.Glob(pattern)
			out = append(out, m...)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return claudeplugin.Newer(desktopCLIVersion(out[i]), desktopCLIVersion(out[j])) })
	return out
}

// desktopCLIVersion is the version directory a desktop CLI sits in.
func desktopCLIVersion(path string) string {
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Base(filepath.Dir(dir)) == "claude-code" {
			return filepath.Base(dir)
		}
	}
	return ""
}

// StartClaudePlugin starts the resident node's keeper (runResident).
func StartClaudePlugin(ctx context.Context, logger *log.Logger) {
	k := claudeplugin.NewKeeper(ClaudePluginManager(logger.Printf))
	claudePluginKeeper.Store(k)
	go k.Run(ctx)
	k.Wake()
}

// claudePluginStatus is node.info's claude_plugin: the keeper's latest, else what the last check left (a node that
// is not resident reads the file the resident one or a command wrote). nil when nothing has been checked.
func (n *Node) claudePluginStatus() *proto.ClaudePlugin {
	if k := claudePluginKeeper.Load(); k != nil {
		return k.Status()
	}
	st, err := claudeplugin.ReadStatus(n.dir)
	if err != nil {
		return nil
	}
	return st
}

// watchClaudePlugin tells the hub each new status while this connection lasts.
func (n *Node) watchClaudePlugin(ctx context.Context) {
	k := claudePluginKeeper.Load()
	if k == nil {
		return
	}
	binding := pluginAskNode.Bind(n.answersPluginAskFor) // the keeper's InUse asks it which sessions it answers (claudeplugin_ask.go)
	defer binding.Release()
	stop := k.Subscribe(func(st proto.ClaudePlugin) { _ = n.peer.Notify("claude.plugin", st) })
	<-ctx.Done()
	stop()
}

// ClaudePluginCommand is `claude-plugin <op>` (nodecmd): the status after op, as JSON.
func ClaudePluginCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	logger := log.New(stderr, "", 0)
	return claudeplugin.Command(ctx, ClaudePluginManager(logger.Printf), args, stdout, stderr)
}
