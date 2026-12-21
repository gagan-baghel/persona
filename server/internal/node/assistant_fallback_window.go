package node

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/codex/codexstart"
	"github.com/nwverse/persona/server/internal/node/assistantrecovery"
	"github.com/nwverse/persona/server/internal/proto"
)

// ---- a fallback that can hold the conversation (#10277) ----
//
// The bounded recovery (#3204) once moved a Codex conversation from a 1M-context model to the next entry of the
// launcher's list, a 131k one, while the conversation's fixed part (instructions, tool declarations, the message) was
// 166–194k tokens: Codex compacted before every step and the turn never ended. The list Codex's model/list gives
// carries no window; `codex debug models` renders the same catalog with each model's. Claude Code's lists declare
// none, so their order stays the list's.
//
// The window math, fit predicates and catalog parsing are the node-free assistantrecovery core; this file keeps the
// transcript/catalog IO, the TTL cache and the Node method that assembles the fit.

// assistantFit is the node shell's fit value, carrying the same three inputs as assistantrecovery.Fit: need, the
// conversation's last request with room to answer (0 when the transcript has not said); prefer, the asked model's
// window (0 when not known); and windows, the launcher catalog's declared windows by model id.
type assistantFit struct {
	need, prefer int
	windows      map[string]int
}

// assistantFallbackFit is the fit for conversation id on launcher: its last request from its transcript, the asked-for
// model's window (configured, else the launcher default it stands for, else the model that failed; else the window
// the transcript recorded), and the launcher's declared windows.
func (n *Node) assistantFallbackFit(ctx context.Context, id, launcher string, list proto.LauncherModels, configured, current string) assistantFit {
	fit := assistantFit{windows: assistantRecoveryWindows(ctx, n, launcher, list)}
	tokens, recorded := assistantRecoveryContext(n, id)
	fit.need = assistantrecovery.WindowNeed(tokens)
	fit.prefer = assistantrecovery.PreferWindow(fit.windows, recorded,
		configured, resolvedAssistantDefault(list, configured), current)
	return fit
}

// assistantRecoveryContext is conversation id's last request in input tokens (the transcript's ContextTokens: a Codex
// rollout's token_count, Claude Code's last reply) and the window its transcript recorded (Codex's), 0 when not known;
// a variable for tests.
var assistantRecoveryContext = func(n *Node, id string) (tokens, window int) {
	m := n.metaOf(id)
	return m.contextTokens, m.contextWindow
}

// assistantRecoveryWindows is the windows launcher's agent declares for its models: a Codex launcher's catalog, none
// for any other; a variable for tests.
var assistantRecoveryWindows = func(ctx context.Context, n *Node, launcher string, list proto.LauncherModels) map[string]int {
	if list.Agent != "codex" {
		return nil
	}
	return n.codexModelWindows(ctx, launcher)
}

// codexWindowsTTL is how long a launcher's windows are kept: a chain asks for them once per model it tries, and a
// catalog changes when its file or its Codex does. A failed read is kept as long, so a Codex without the subcommand
// is not asked on every step.
const codexWindowsTTL = 10 * time.Minute

var codexWindows = struct {
	sync.Mutex
	at  map[string]time.Time
	got map[string]map[string]int
}{at: map[string]time.Time{}, got: map[string]map[string]int{}}

// codexModelWindows is launcher's models' windows, read from its codex's `debug models` and kept for codexWindowsTTL.
func (n *Node) codexModelWindows(ctx context.Context, launcher string) map[string]int {
	key := n.home + "\x00" + launcher
	codexWindows.Lock()
	if at, ok := codexWindows.at[key]; ok && time.Since(at) < codexWindowsTTL {
		w := codexWindows.got[key]
		codexWindows.Unlock()
		return w
	}
	codexWindows.Unlock()
	var windows map[string]int
	out, err := codexDebugModels(ctx, n, launcher)
	if err == nil {
		windows, err = assistantrecovery.CodexWindows(out)
	}
	if err != nil {
		n.logger.Printf("assistant recovery: %s's model windows: %v", launcher, err)
	}
	codexWindows.Lock()
	if len(codexWindows.at) > 64 {
		codexWindows.at, codexWindows.got = map[string]time.Time{}, map[string]map[string]int{}
	}
	codexWindows.at[key], codexWindows.got[key] = time.Now(), windows
	codexWindows.Unlock()
	return windows
}

// codexDebugModelsScript runs launcher's codex as `codex debug models`, the way agentModelsCommand runs it as an
// app-server: a managed launcher's `personad launch` runs codex itself, so the subcommand follows its words.
func (n *Node) codexDebugModelsScript(launcher string) string {
	script := n.launcherForScript(launcher)
	if _, managed := n.managedLauncher(launcher); managed {
		script += " debug models"
	}
	return codexstart.CodexShell(script, "debug models")
}

// codexDebugModels is the output of launcher's `codex debug models`, run in an empty directory; a variable for tests.
var codexDebugModels = func(ctx context.Context, n *Node, launcher string) ([]byte, error) {
	shell, err := interactiveShell()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "persona-models-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, launcherModelsTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, shellFlag(shell), n.codexDebugModelsScript(launcher), "persona")
	if runtime.GOOS == "windows" {
		cmd = shellCLICommand(ctx, shell, n.launcherForScript(launcher)+" debug models", nil)
	}
	cmd.Dir = dir
	killGroupOnCancel(cmd)
	return cmd.Output()
}
