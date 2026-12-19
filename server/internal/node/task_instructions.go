package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/pelletier/go-toml/v2"
)

// taskInstructionFile keeps stable framework rules outside shell command lines and user messages.
// It is node state, retained with the session for a later terminal restore.
func (n *Node) taskInstructionFile(text string) (string, error) {
	dir := filepath.Join(n.dir, "task-instructions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(text))
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".txt")
	if kept, err := os.ReadFile(path); err == nil && string(kept) == text {
		return path, nil
	}
	f, err := os.CreateTemp(dir, ".instructions-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(text); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// Only positively identified terminal launchers get CLI flags. Other runtimes and wrappers
// keep the same rules in their first message; unknown support must never silently drop them.
func (n *Node) taskClaudeChannel(ctx context.Context, launcher string) bool {
	const marker = "persona-task-instruction-file"
	probe, err := n.launcherProbe(ctx, launcher, "--append-system-prompt-file", marker)
	if err != nil {
		return nativeClaudeFile(launcher, probe.File)
	}
	if probe.Agent != "claude" {
		return false
	}
	forwarded := false
	for i, a := range probe.Args {
		if a == "--append-system-prompt-file" && i+1 < len(probe.Args) && probe.Args[i+1] == marker {
			forwarded = true
		} else if strings.HasPrefix(a, "--append-system-prompt") || strings.HasPrefix(a, "--system-prompt") {
			return false
		}
	}
	return forwarded
}

// taskCodexChannel reserves the dedicated channel for plain Codex starts whose configuration
// can be inspected without replacing an existing instruction policy.
func (n *Node) taskCodexChannel(ctx context.Context, launcher, cwd string, argv, pane []string) bool {
	if launcher != "codex" || len(argv) != 1 || argv[0] != "codex" {
		return false
	}
	// The generic launcher probe stubs codex and can hide a same-name function.
	exe, home, configDir := n.codexStartCLI(ctx, argv, pane, nil, cwd)
	if exe == "" || !filepath.IsAbs(home) || filepath.Clean(home) != filepath.Clean(n.codexHome()) || configDir != "" {
		return false
	}
	if !codexConfigAllowsTaskInstructions(filepath.Join(home, "config.toml")) {
		return false
	}
	// Codex walks the ancestors of its physical working directory.
	resolved, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return false
	}
	return codexProjectAllowsTaskInstructions(cwd) && (resolved == cwd || codexProjectAllowsTaskInstructions(resolved))
}

func codexProjectAllowsTaskInstructions(dir string) bool {
	for ; ; dir = filepath.Dir(dir) {
		if !codexConfigAllowsTaskInstructions(filepath.Join(dir, ".codex", "config.toml")) {
			return false
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return true
}

// codexConfigAllowsTaskInstructions allows a missing file or a readable TOML file without instruction overrides.
func codexConfigAllowsTaskInstructions(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return os.IsNotExist(err)
	}
	if !info.Mode().IsRegular() {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var config map[string]any
	if err := toml.Unmarshal(raw, &config); err != nil || codexConfigHasInstructions(config) {
		return false
	}
	profiles, _ := config["profiles"].(map[string]any)
	for _, value := range profiles {
		if profile, ok := value.(map[string]any); ok && codexConfigHasInstructions(profile) {
			return false
		}
	}
	return true
}

func codexConfigHasInstructions(config map[string]any) bool {
	for _, key := range [...]string{"developer_instructions", "instructions", "model_instructions_file", "experimental_instructions_file"} {
		if _, exists := config[key]; exists {
			return true
		}
	}
	return false
}

func codexTaskArgs(argv []string, instructions string) []string {
	if instructions == "" {
		return argv
	}
	return insertBeforeDashDash(argv, []string{"-c", codexTaskConfig(instructions)})
}

func taskFallback(prompt, rules string) string {
	if strings.TrimSpace(rules) == "" {
		return prompt
	}
	// Keep an image block at the end so terminal senders still recognize attachments.
	if i := strings.LastIndex(prompt, "\n\n<attached_images>"); i >= 0 && strings.HasSuffix(strings.TrimSpace(prompt), "</attached_images>") {
		return strings.TrimSpace(prompt[:i]) + "\n\n" + rules + prompt[i:]
	}
	return strings.TrimSpace(prompt) + "\n\n" + rules
}

func codexKeptTaskInstructions(st sessionState) string {
	if st.TaskInstructionChannel == "codex" {
		return st.TaskInstructions
	}
	return ""
}

// codexTaskFlags is a Codex resume's -c for its kept task instructions, quoting with q (resumeArgv's: dquote for the
// eval line, shellQuote for a PowerShell pane's Git Bash handoff).
func codexTaskFlags(text string, q func(string) string) string {
	if text == "" {
		return ""
	}
	return " -c " + q(codexTaskConfig(text))
}

// Herdr refuses an apostrophe even inside quoted argv; TOML's Unicode escape preserves it.
func codexTaskConfig(text string) string {
	value, _ := json.Marshal(text)
	return "developer_instructions=" + strings.ReplaceAll(string(value), "'", `\u0027`)
}

// A resumed fallback already has its rules in history. A formerly dedicated policy
// must enter the explicit continuation once; a bare Resume cannot start a policy-only turn.
func taskResumeFallback(ctx context.Context, prompt, rules string, resume bool, previousChannel string) (string, error) {
	if !resume {
		return taskFallback(prompt, rules), nil
	}
	if previousChannel == "" {
		return prompt, nil
	}
	if strings.TrimSpace(prompt) == "" {
		return "", refusal("task_instructions_resume", i18n.T(i18n.From(ctx), "rpc-errors.task_instructions_resume"), nil)
	}
	return taskFallback(prompt, rules), nil
}
