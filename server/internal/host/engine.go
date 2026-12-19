package host

import (
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
)

const (
	// InertEscape replaces ESC bytes inside pasted prompts so they cannot terminate a bracketed paste early.
	InertEscape = "<ESC>"
	// DefaultSubmitGap is the base delay between pasting text into a terminal and pressing enter.
	DefaultSubmitGap = 150 * time.Millisecond
)

var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true, "ksh": true, "tcsh": true,
	"csh": true, "nu": true, "pwsh": true, "elvish": true, "xonsh": true,
}

// ShellProgram reports whether a program name or path identifies a shell.
func ShellProgram(name string) bool {
	return shellProgram(name, runtime.GOOS == "windows")
}

func shellProgram(name string, windows bool) bool {
	if windows {
		name = name[strings.LastIndexAny(name, `/\`)+1:]
		name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	} else {
		name = path.Base(name)
	}
	return shells[strings.TrimPrefix(name, "-")]
}

// StripSpinner drops a leading non-alphanumeric Unicode glyph and space that a busy TUI puts before its title.
func StripSpinner(title string) string {
	r := []rune(title)
	if len(r) >= 2 && r[1] == ' ' && !unicode.IsLetter(r[0]) && !unicode.IsDigit(r[0]) && r[0] > unicode.MaxASCII {
		return strings.TrimSpace(string(r[2:]))
	}
	return title
}

// IsClaudeCmd reports whether argv runs Claude Code directly or via node/bun.
func IsClaudeCmd(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	switch ProgName(argv[0]) {
	case "claude":
		return true
	case "node", "bun":
		return len(argv) > 1 && strings.Contains(argv[1], "claude")
	}
	return false
}

// ClaudeVersionName: name is a version number, three or more dot-separated runs of digits ("2.1.312").
func ClaudeVersionName(name string) bool {
	parts := strings.Split(name, ".")
	if len(parts) < 3 {
		return false
	}
	for _, part := range parts {
		if part == "" || strings.Trim(part, "0123456789") != "" {
			return false
		}
	}
	return true
}

// AgentProgram identifies a terminal Agent by executable alone. A wrapper's arguments
// and parent directories can name the very Agent it starts.
func AgentProgram(name string) string {
	name = strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe")
	switch name {
	case "agy":
		return "agy"
	case "trae-cli", "trae_cli":
		return "traex"
	}
	return AgentOfCmd([]string{name})
}

// AgentOfCmd identifies the agent running from its command line argv, or "" when unrecognized.
func AgentOfCmd(argv []string) string {
	if IsClaudeCmd(argv) {
		return "claude"
	}
	if len(argv) == 0 {
		return ""
	}
	switch ProgName(argv[0]) {
	case "codex":
		return "codex"
	case "traex", "traecli":
		return "traex"
	case "omp":
		return "omp"
	case "node", "bun":
		if len(argv) > 1 && (ProgName(argv[1]) == "codex" || strings.Contains(filepath.ToSlash(argv[1]), "/codex/")) {
			return "codex"
		}
	}
	return ""
}

// FillSpaceDirectories sets each space's Cwd when all of its panes with a working directory agree.
func FillSpaceDirectories(spaces []Space, panes []Agent) {
	dirs := map[string]string{}
	conflict := map[string]bool{}
	for _, p := range panes {
		if p.Cwd == "" {
			continue
		}
		if old := dirs[p.WorkspaceID]; old != "" && old != p.Cwd {
			conflict[p.WorkspaceID] = true
		}
		dirs[p.WorkspaceID] = p.Cwd
	}
	for i := range spaces {
		if spaces[i].Cwd == "" && !conflict[spaces[i].ID] {
			spaces[i].Cwd = dirs[spaces[i].ID]
		}
	}
}

// PasteGap returns how long an agent gets to absorb a pasted prompt before enter is sent.
func PasteGap(text string, base time.Duration) time.Duration {
	if base <= 0 {
		base = DefaultSubmitGap
	}
	return min(base+time.Duration(strings.Count(text, "\n"))*10*time.Millisecond, time.Second)
}
