package agy

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// Local copies of the pure Antigravity step/status normalization helpers that
// also live in node/nodekit. The execution-domain guard forbids agentexec from
// importing internal/node, so the small pure rules are owned here; the node
// nodekit package keeps its own copies for the rest of the root.

var bgDoneErrorPrefixRe = lazyre.New(`(?i)^(?:error:|failed to\b)`)

func bgAgyToolName(raw string) string {
	return strings.TrimPrefix(strings.TrimSpace(raw), "default_api:")
}

func bgAgyStepStatus(raw string) string {
	return strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(raw)), "CORTEX_STEP_STATUS_")
}

func bgAgyStepIsDone(raw string) bool { return bgAgyStepStatus(raw) == "DONE" }

func bgAgyTerminalStatus(raw string) (proto.BackgroundTaskStatus, bool) {
	switch bgAgyStepStatus(raw) {
	case "DONE", "COMPLETED", "FINISHED":
		return proto.BackgroundTaskStatusCompleted, true
	case "ERROR", "FAILED":
		return proto.BackgroundTaskStatusFailed, true
	case "CANCELED", "CANCELLED", "KILLED", "STOPPED":
		return proto.BackgroundTaskStatusKilled, true
	default:
		return "", false
	}
}

func bgAgyStepTerminalStatus(status, errText string) (proto.BackgroundTaskStatus, bool) {
	st, ok := bgAgyTerminalStatus(status)
	if ok && st == proto.BackgroundTaskStatusCompleted && strings.TrimSpace(errText) != "" {
		return proto.BackgroundTaskStatusFailed, true
	}
	return st, ok
}

func bgAgyLiveStatus(raw string) bool {
	switch bgAgyStepStatus(raw) {
	case "RUNNING", "PENDING", "IN_PROGRESS", "QUEUED":
		return true
	default:
		return false
	}
}

func bgAgyPlannerFailed(status, errText string) bool {
	if strings.TrimSpace(errText) != "" {
		return true
	}
	st, ok := bgAgyTerminalStatus(status)
	return ok && st != proto.BackgroundTaskStatusCompleted
}

func bgAgyDoneErrorOutput(out string) bool {
	return bgDoneErrorPrefixRe.MatchString(strings.TrimSpace(out))
}

// processKindClassifies a shell command for finite-shell detection. It is the
// pure classifier shared by the background engine; the node root's psRow
// machinery keeps its own processKind wrapper over the same name tables.
func processKindClassify(args string) int {
	name := procBaseName(args)
	f := strings.Fields(args)
	switch {
	case bgWaitNames[name]:
		return procWait
	case name == "tail":
		if slices.ContainsFunc(f[1:], func(a string) bool {
			return a == "-f" || a == "-F" || a == "--follow" || strings.HasPrefix(a, "--follow=")
		}) {
			return procWait
		}
		return procPart
	case name == "gh":
		if slices.Contains(f, "--watch") || len(f) > 2 && f[1] == "run" && f[2] == "watch" {
			return procWait
		}
		return procOther
	case bgShellNames[name] || bgPartNames[name]:
		return procPart
	case bgWorkerNames[name]:
		return procWorker
	}
	return procOther
}

func procBaseName(args string) string {
	first, _, _ := strings.Cut(args, " ")
	return strings.TrimPrefix(filepath.Base(first), "-")
}

var (
	bgShellNames  = bgNameSet("sh", "bash", "zsh", "dash", "ksh", "fish")
	bgWaitNames   = bgNameSet("sleep", "gsleep", "watch", "inotifywait", "fswatch", "wait4path")
	bgPartNames   = bgNameSet("timeout", "gtimeout", "nohup", "env", "nice", "stdbuf", "caffeinate", "xargs", "tee", "grep", "egrep", "fgrep", "rg", "awk", "gawk", "mawk", "sed", "gsed", "cat", "head", "cut", "tr", "wc", "sort", "uniq", "jq", "date", "true", "test", "pgrep", "ps")
	bgWorkerNames = bgNameSet("go", "cargo", "rustc", "make", "gmake", "cmake", "ninja", "bazel", "gcc", "g++", "cc", "c++", "clang", "clang++", "ld", "swift", "swiftc", "swift-frontend", "swift-build", "xcodebuild", "gradle", "gradlew", "mvn", "javac", "kotlinc", "tsc", "esbuild", "webpack", "rollup", "jest", "vitest", "pytest", "npm", "npx", "pnpm", "yarn", "bun", "pip", "pip3", "uv", "poetry", "curl", "wget", "aria2c", "rsync", "scp", "sftp", "git", "git-remote-https", "docker", "podman", "ffmpeg", "tar", "zip", "unzip", "xz", "gzip", "zstd", "brew", "apt", "apt-get", "turbo")
)

func bgNameSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// BackgroundStopped reports an offline/interrupted status, when background
// tasks are no longer shown as running.
func BackgroundStopped(status string) bool {
	return status == proto.StatusOffline || status == proto.StatusInterrupted
}

// RecentEnded keeps ended tasks inside the recent window the node projects.
// The node root passes its own keep window via RecentEndedWithin.
func RecentEnded(tasks []proto.BackgroundTask) []proto.BackgroundTask {
	return RecentEndedWithin(tasks, 24*time.Hour)
}

// RecentEndedWithin keeps ended tasks whose EndedAt is within keep.
func RecentEndedWithin(tasks []proto.BackgroundTask, keep time.Duration) []proto.BackgroundTask {
	var out []proto.BackgroundTask
	for _, t := range tasks {
		if t.EndedAt != nil && time.Since(*t.EndedAt) < keep {
			out = append(out, t)
		}
	}
	return out
}
