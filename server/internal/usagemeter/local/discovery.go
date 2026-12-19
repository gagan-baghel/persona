package local

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/localpath"
	"github.com/nwverse/persona/server/internal/node/mcpcatalog"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
)

// Only the live node has a launcher registry, running sessions and learned roots.
// A manager reads the default on-disk sources with its own bounded directory probes.
func (g *localUsageGuard) localSources(dir string) []UsageSource {
	home := g.home
	var probes localpath.Probes
	readable := func(dir string, deadline time.Time) (string, bool) {
		return probes.Readable(dir, deadline, localpath.ProbeDirectory)
	}
	projects := func() []string {
		roots := claudeRoots(home, dir, readable)
		return ProjectTranscripts(ProjectDirs(roots, probes.ListBudget(), readable), nil, nil, nil)
	}
	homes := func() []string { return []string{filepath.Join(home, ".codex")} }
	agy := func() []string { return AgyRoots(AgyDataRoot(home), T3Home(home), nil, probes.ListBudget(), readable) }
	return Sources(home, false, projects, homes, filepath.Join(home, ".trae", "cli"), g.recentRollouts, agy)
}

// ClaudeDirs supplies the on-disk candidates in their discovery order. The live
// node appends its session, process and hub candidates after these.
func ClaudeDirs(home, dir, def string, add func(string, string)) {
	add(def, "default")
	profiles, _ := filepath.Glob(filepath.Join(dir, "profiles", "*"))
	for _, profile := range profiles {
		add(profile, "profile")
	}
	add(filepath.Join(home, ".claude"), "home")
}

func claudeRoots(home, dir string, readable func(string, time.Time) (string, bool)) []string {
	var candidates []string
	profiles := map[string]bool{}
	ClaudeDirs(home, dir, nodeclient.ClaudeDir(home), func(path, source string) {
		path = ExpandClaudeDir(home, path)
		if _, seen := profiles[path]; !seen {
			candidates = append(candidates, path)
		}
		profiles[path] = profiles[path] || source == "profile"
	})
	own := sync.OnceValue(func() []string { return localpath.DataDirs(home, localpath.RealHome(home), filepath.EvalSymlinks, dir) })
	holds := func(path string) bool { return localpath.InDataDirs(path, own()) }
	remaining := localpath.ListWait
	seen := map[string]bool{}
	var roots []string
	for _, path := range candidates {
		started := time.Now()
		real, ok := readable(path, started.Add(remaining))
		remaining -= time.Since(started)
		if !ok || seen[real] {
			continue
		}
		// An explicitly configured profile belongs to this data directory even if linked.
		if !profiles[path] && (localpath.OtherProfile(path, holds) || localpath.OtherProfile(real, holds)) {
			continue
		}
		seen[real] = true
		if mcpcatalog.DirHasParent(path) {
			path = real
		}
		roots = append(roots, path)
	}
	return roots
}

func AgyDataRoot(home string) string {
	if dir := os.Getenv("ANTIGRAVITY_CLI_CONFIG_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

func T3Home(home string) string {
	if v := strings.TrimSpace(os.Getenv("T3CODE_HOME")); v != "" {
		return proto.ExpandHome(v, home)
	}
	if home != "" {
		return filepath.Join(home, ".t3")
	}
	return ""
}
