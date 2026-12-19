package node

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/agentexec/agy"
	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modelhttp"
	"github.com/nwverse/persona/server/internal/node/agygeminidir"
	"github.com/nwverse/persona/server/internal/node/modelrunreg"
	"github.com/nwverse/persona/server/internal/node/secgate/cmdrules"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// model.run (docs/assistant/model-config.md "Running API purposes on a launcher", #5823, #12027): an API purpose's
// request answered by a launcher's CLI on this computer, with the user's own login here. Supports Claude Code
// (`claude -p`), Codex (`codex exec`), and Antigravity (`agy`). Every run executes headless, once, inside a fresh temp
// directory (`persona-check-*`) that is deleted afterwards, with strict zero-tool, zero-MCP, zero-hook, and
// no-session-persistence isolation. If an installed CLI lacks required isolation flags, the run fails closed instead of
// falling back to an unisolated invocation. The prompt and the answer are never logged.

// modelRunTimeout bounds a run when the manager names no time, and modelRunMax the most it may name, should its
// rpc.cancel never come.
const (
	modelRunTimeout = 2 * time.Minute
	modelRunMax     = 10 * time.Minute

	// agyModelRunAgentName is the workspace-scoped custom agent written inside the temporary directory for each agy
	// model.run invocation. Its frontmatter clears all tools, MCP servers, skills, plugins, and shell execution.
	agyModelRunAgentName = "persona-model-run"
)

// modelRunSlots: at most this many runs at a time on this computer; the others wait within their own time.
// ponytail: a fixed two, a setting if someone's computer takes more.
var modelRunSlots = make(chan struct{}, 2)

// An API purpose's request answered by a launcher here; the handler zeroes the params it is handed.
func init() { nodeRPC(proto.MethodModelRun, (*Node).modelRun) }

// modelRun answers model.run. params are zeroed once read.
func (n *Node) modelRun(ctx context.Context, params json.RawMessage) (any, error) {
	var p proto.ModelRunParams
	err := json.Unmarshal(params, &p)
	clear(params)
	if err != nil {
		return nil, errors.New("model.run: bad params") // the decoder's error is not repeated: it may quote them
	}
	if p.Launcher != "claude" && !validNodeLauncherName(p.Launcher) {
		return nil, fmt.Errorf("model.run: invalid launcher %q", p.Launcher)
	}
	if err := n.runnableLauncher(ctx, p.Launcher, p.Configured); err != nil {
		return nil, err // a word that is no launcher here would run as a command
	}
	if err := (modelExecution{Model: p.Model}).checkModel(); err != nil {
		return nil, err
	}
	timeout := modelRunTimeout
	if p.TimeoutMS > 0 {
		timeout = min(time.Duration(p.TimeoutMS)*time.Millisecond, modelRunMax)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	timedOut := &rpc.Error{Code: proto.CodeModelRunTimeout, Message: fmt.Sprintf("model.run: no answer in %s", timeout.Round(time.Second))}
	select {
	case modelRunSlots <- struct{}{}:
		defer func() { <-modelRunSlots }()
	case <-ctx.Done():
		return nil, timedOut
	}
	// Resolve the read-only agent decision through the unified Rules engine at
	// the model-invocation purpose; the resulting family drives the strict
	// closed-set parse and the registered headless invoker.
	plan, err := n.resolveLauncherPlan(ctx, p.Launcher, agentexec.ModelInvocation)
	if err != nil {
		return nil, fmt.Errorf("model.run: %s: %w", p.Launcher, err)
	}
	agent := string(plan.Adapter.Family)
	if err := p.Orchestrator.Validate(); err != nil {
		return nil, err
	}
	if !p.Orchestrator.Empty() {
		if agent != agyAgent {
			return nil, fmt.Errorf("model.run: orchestrator settings require an Antigravity launcher")
		}
		if p.Model != "" && !proto.IsOrchestratorModelID(p.Model) {
			return nil, fmt.Errorf("model.run: orchestrator settings require an Orchestrator model")
		}
	}
	_, managed := n.managedLauncher(p.Launcher)
	rt := n.runtimeOf(p.Launcher)
	builtinAgyBacked := false
	// Permit runtime-backed execution only for the verified built-in Antigravity companion (which wraps the local `agy`
	// CLI directly) and an external one verified to be the node's own local agy sign-in (localAgyAccount, #28936):
	// either way the run is the node's own agy. Refuse all other non-managed runtimes (external agy runtimes on
	// another account, Paseo, DSH, etc.) so model.run never silently executes on a different local account or
	// unsupported runtime backend.
	if rt != nil && !managed {
		if agent != agyAgent || !n.isBuiltinAgyRuntime(rt) && !rt.localAgyRuntime() {
			return nil, fmt.Errorf("model.run: %s runs on runtime %s, which can't answer these requests: choose a Claude Code, Codex, or Antigravity launcher", p.Launcher, rt.label())
		}
		builtinAgyBacked = true
	}
	// An explicitly unknown family fails with a typed miss instead of a
	// silent default driver; known families without a headless invoker on
	// this build (omp, cursor, pi, traex) fail at the registry lookup below.
	family, err := agentexec.ParseFamily(agent)
	if err != nil {
		return nil, fmt.Errorf("model.run: %s runs %s, which can't answer these requests: choose a Claude Code, Codex, or Antigravity launcher: %w", p.Launcher, agent, err)
	}
	key := modelrunreg.KeyForFamily(family)
	invoker, err := agentexec.LookupModelInvoker(n.modelRunRegistry(), key)
	if err != nil {
		return nil, fmt.Errorf("model.run: %s runs %s, which can't answer these requests: choose a Claude Code, Codex, or Antigravity launcher: %w", p.Launcher, agent, err)
	}
	if err := validModesFor(agent, "", p.Effort); err != nil {
		return nil, err
	}
	return modelrunreg.Call(ctx, invoker, key, n, p, timedOut, builtinAgyBacked)
}

// SetDriverRegistry injects the process-level agentexec registry; direct
// construction and tests use the built-in default.
func (n *Node) SetDriverRegistry(registry *agentexec.Registry) { n.driverRegistry = registry }

func (n *Node) modelRunRegistry() *agentexec.Registry {
	if n.driverRegistry != nil {
		return n.driverRegistry
	}
	return modelrunreg.Default()
}

func (n *Node) isBuiltinAgyRuntime(h *runtimeConn) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	builtin := h.ready && h.daemon == "" && h.builtinAgy && h.hello.Runtime == agyRuntimeID
	inst := h.hello.Instance
	h.mu.Unlock()
	if !builtin {
		return false
	}
	if n.runtimeHost != nil {
		if cur := n.runtimeHost.builtinAgyInstance(); cur != "" && cur != inst {
			return false
		}
	}
	return true
}

// localAgyRuntime: h is a ready external agy companion verified to be the node's own local agy sign-in when it said
// hello (RuntimeHost.localAgyAccount).
func (h *runtimeConn) localAgyRuntime() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ready && h.localAgy
}

func (n *Node) builtinAgyExecutable() string {
	if n.runtimeHost != nil {
		if bin := n.runtimeHost.builtinAgyExecutable(); bin != "" {
			return bin
		}
	}
	return findAgyExecutable()
}

func mkModelRunTempDir() (string, error) {
	return os.MkdirTemp("", launcherCheckDir) // a check's name: the session list drops what a run leaves (launchercheck.go)
}

func writeTempFile(dir, name, text string) (string, error) {
	path := filepath.Join(dir, name)
	return path, os.WriteFile(path, []byte(text), 0o600)
}

// RunClaudeModel executes a single isolated turn via `claude -p`.
func (n *Node) RunClaudeModel(ctx context.Context, p proto.ModelRunParams, dir string, timedOut error) (proto.ModelRunAnswer, error) {
	defer n.removeCheckProject(dir)
	var b strings.Builder
	// -p: headless non-interactive print mode (reads prompt from stdin, exits after completion).
	b.WriteString(" -p")
	// --output-format json: emits a structured JSON envelope with result text, modelUsage, and token usage.
	b.WriteString(" --output-format json")
	// --max-turns 1: hard cap at a single model turn so no multi-step agent loop can occur.
	b.WriteString(" --max-turns 1")
	// --no-session-persistence: prevents writing session transcripts to disk or polluting user session history.
	b.WriteString(" --no-session-persistence")
	// --tools '': disables every built-in Claude Code tool (Bash, Read, Write, Edit, WebFetch, etc.).
	b.WriteString(" --tools ''")
	// --strict-mcp-config: ignores user/project MCP server configs so zero MCP tools are loaded.
	b.WriteString(" --strict-mcp-config")
	if p.System != "" {
		// --system-prompt-file: loads the system prompt from a 0600 temp file instead of exposing it on argv.
		path, err := writeTempFile(dir, "system.md", p.System)
		if err != nil {
			return proto.ModelRunAnswer{}, err
		}
		b.WriteString(" --system-prompt-file " + scriptPath(path))
	}
	if p.Model != "" {
		b.WriteString(" --model " + localShellQuote(p.Model))
	}
	if p.Effort != "" {
		b.WriteString(" --effort " + p.Effort)
	}
	// disableAllHooks: prevents user/project/Persona lifecycle hooks from executing during a background API run.
	// verbose:false keeps the output one result object whatever the user's verbose setting is (#24079).
	ours, err := writeTempFile(dir, "settings.json", `{"disableAllHooks":true,"verbose":false}`)
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}
	settings, err := n.sourceClaudeSettings(ctx, p.Launcher, dir, n.claudeSettings(ctx, p.Launcher, ours, dir), "", modelhttp.Source{Role: "background"})
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}
	b.WriteString(scriptSettingsFlag(settings))
	in, err := writeTempFile(dir, "prompt.md", p.Prompt)
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}
	cmd := loginShell(ctx, "cd "+scriptPath(dir)+" && "+n.launcherForScript(p.Launcher)+b.String()+" < "+scriptPath(in))
	if runtime.GOOS == "windows" {
		input, openErr := os.Open(in)
		if openErr != nil {
			return proto.ModelRunAnswer{}, openErr
		}
		defer input.Close()
		cmd = loginShell(ctx, n.launcherForScript(p.Launcher)+b.String())
		cmd.Dir, cmd.Stdin = dir, input
	}
	killGroupOnCancel(cmd)
	raw, runErr := cmd.CombinedOutput() // claude -p repeats no prompt: what it prints is its result or its error
	text := strings.TrimSpace(string(raw))
	if ctx.Err() != nil {
		return proto.ModelRunAnswer{}, timedOut
	}
	if r, ok := claudeResult(text); ok && !r.isError {
		return proto.ModelRunAnswer{Text: r.result, Model: r.model, Usage: r.usage}, nil
	} else if ok {
		text = r.result
	}
	if low := strings.ToLower(text); strings.Contains(low, "not logged in") || strings.Contains(low, "run /login") {
		return proto.ModelRunAnswer{}, &rpc.Error{Code: proto.CodeModelRunLoggedOut, Message: "model.run: " + p.Launcher + " is not logged in here"}
	}
	if isIsolationFlagError(text) {
		return proto.ModelRunAnswer{}, fmt.Errorf("model.run: %s CLI does not support required isolation flags; update %s: %s", p.Launcher, p.Launcher, checkOutput(text))
	}
	msg := checkOutput(text)
	if msg == "" && runErr != nil {
		msg = clipText(redactCheck(runErr.Error()), 400)
	}
	return proto.ModelRunAnswer{}, errors.New("model.run: " + msg)
}

// tomlString formats s as a TOML basic string (JSON string escaping is a strict subset of TOML basic strings).
func tomlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// modelRunCodexCommand uses native execution when possible and preserves shell launchers otherwise.
func (n *Node) modelRunCodexCommand(ctx context.Context, launcher string, args []string, dir string, input *os.File) (*exec.Cmd, error) {
	if provider, ok := n.managedLauncher(launcher); ok && provider.AgentType() == "codex" {
		provider, err := n.readyManagedLauncher(ctx, launcher)
		if err != nil {
			return nil, err
		}
		bin, err := agentExecutable("codex")
		if err != nil {
			return nil, err
		}
		managed := managedEnv(provider)
		env := append(withoutEnv(os.Environ(), envNames(managed)), managed...)
		argv := launchArgv("codex", args, provider.Args, "", provider.Model, managed, "")
		return n.resolvedCodexCommand(ctx, bin, argv, withOpGuardEnv(env, n.dir), dir, input)
	}
	if cmd, handled, err := n.nativeModelRunCodexCommand(ctx, launcher, args, dir, input); handled {
		return cmd, err
	}
	var bin string
	var launch Probe
	var err error
	if words, ok := n.codexArgv(launcher); ok && len(words) == 1 && filepath.IsAbs(words[0]) {
		bin = words[0]
		launch, err = shellEnvProbe(ctx)
	} else {
		launch, err = n.codexRunProbe(ctx, launcher)
		if runtime.GOOS == "windows" && strings.EqualFold(filepath.Ext(launch.File), ".ps1") {
			cmd := loginShell(ctx, localInvocation(launch.File, localShellQuote)+localShellArgs(args))
			cmd.Dir, cmd.Stdin = dir, input
			cmd.Env = append(cmd.Environ(), modelSourceEnvironment(modelhttp.Source{Role: "background"}, n.bin)...)
			return cmd, nil
		}
		if err == nil && (launch.Agent != "codex" || launch.envUnknown) {
			return nil, errors.New("model.run: cannot isolate Codex launcher")
		}
	}
	if err != nil {
		return nil, err
	}
	env := launch.Shell
	if env == nil {
		env = envListToMap(os.Environ())
	}
	for _, key := range launch.Unset {
		delete(env, key)
	}
	maps.Copy(env, launch.Env)
	if bin == "" {
		if runtime.GOOS == "windows" {
			bin = agentExecutableOnDisk("codex")
		} else {
			bin = cmdrules.ResolveBareExec("codex", env["PATH"], dir)
		}
	}
	argv := append([]string{bin}, launch.Args...)
	return n.resolvedCodexCommand(ctx, bin, append(argv, args...), envList(env), dir, input)
}

func (n *Node) codexRunProbe(ctx context.Context, launcher string) (Probe, error) {
	if launcher != "codex" || runtime.GOOS == "windows" {
		return n.launcherProbe(ctx, launcher)
	}
	script := `function __persona_run { codex "$@"; }
if [[ -n "${ZSH_VERSION-}" ]] && (( $+functions[codex] )); then
  functions[__persona_run]=$functions[codex]
fi
` + probeScript("__persona_run")
	cmd := loginShell(ctx, script)
	killGroupOnCancel(cmd)
	out, err := cmd.Output()
	if err != nil {
		return Probe{}, err
	}
	launch, ok := parseProbe(string(out))
	if !ok {
		return Probe{}, errProbeUnseen
	}
	return launch, nil
}

func (n *Node) resolvedCodexCommand(ctx context.Context, bin string, argv, env []string, dir string, input *os.File) (*exec.Cmd, error) {
	if !filepath.IsAbs(bin) {
		return nil, errors.New("model.run: Codex executable not found")
	}
	source := modelSourceEnvironment(modelhttp.Source{Role: "background"}, n.bin)
	env = append(withoutEnv(env, envNames(source)), source...)
	bin, env, err := codexStartProgram(bin, true, env)
	if err != nil {
		return nil, err
	}
	if err := guardCodexWritableSymlinks(ctx, argv, env, dir, n.home); err != nil {
		return nil, err
	}
	argv, env = codexModelSource(argv, env, dir, n.home)
	cmd := exec.CommandContext(ctx, bin, argv[1:]...)
	cmd.Dir, cmd.Stdin, cmd.Env = dir, input, env
	return cmd, nil
}

// RunCodexModel executes a single isolated turn via `codex exec`.
func (n *Node) RunCodexModel(ctx context.Context, p proto.ModelRunParams, dir string, timedOut error) (proto.ModelRunAnswer, error) {
	home, err := n.codexRunHome(dir)
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}
	defer os.RemoveAll(home)
	in, err := writeTempFile(dir, "prompt.md", p.Prompt)
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}
	input, err := os.Open(in)
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}
	defer input.Close()
	cmd, err := n.modelRunCodexCommand(ctx, p.Launcher, agentexec.CodexModelRunArgs(p), dir, input)
	if err == nil {
		err = prepareCodexExec(ctx, cmd, home, p)
	}
	if ctx.Err() != nil {
		return proto.ModelRunAnswer{}, timedOut
	}
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	killGroupOnCancel(cmd)
	raw, runErr := cmd.Output()
	if ctx.Err() != nil {
		return proto.ModelRunAnswer{}, timedOut
	}
	res := parseCodexExecOutput(string(raw))
	if res.completed && !res.failed && runErr == nil {
		return proto.ModelRunAnswer{Text: res.text, Model: p.Model, Usage: res.usage}, nil
	}
	// Stdout carries model content as well as events. Only stderr can supply a plain-text diagnostic.
	errText := res.errMsg
	if errText == "" && res.errCode == "" {
		errText = codexStderrText(stderr.String())
	}
	if isCodexLoggedOut(errText) {
		return proto.ModelRunAnswer{}, &rpc.Error{Code: proto.CodeModelRunLoggedOut, Message: "model.run: " + p.Launcher + " is not logged in here"}
	}
	// Fail closed if the installed codex CLI rejects any required isolation flag or feature toggle.
	if isIsolationFlagError(errText) {
		return proto.ModelRunAnswer{}, fmt.Errorf("model.run: %s CLI does not support required isolation flags; update codex: %s", p.Launcher, checkOutput(errText))
	}
	msg := checkOutput(errText)
	code := codexLimitCode(res.errCode, cmp.Or(res.errMsg, msg))
	if msg == "" && runErr != nil {
		msg = clipText(redactCheck(runErr.Error()), 400)
	}
	if msg == "" {
		msg = "incomplete codex output"
	}
	if code != "" {
		return proto.ModelRunAnswer{}, &rpc.Error{Code: code, Message: "model.run: " + msg}
	}
	return proto.ModelRunAnswer{}, errors.New("model.run: " + msg)
}

type codexExecOut struct {
	text      string
	usage     aiwire.Usage
	completed bool
	failed    bool
	errCode   string
	errMsg    string
}

// parseCodexExecOutput reads `codex exec --json` JSONL events, ignoring interactive shell noise and non-fatal
// item-level warnings (e.g. malformed user agent files or WebSocket-to-HTTPS fallback notices).
func parseCodexExecOutput(out string) codexExecOut {
	var res codexExecOut
	var lastTopErr, lastTopCode string
	for line := range strings.SplitSeq(textfmt.StripTerminalEscapes(out), "\n") {
		i := strings.IndexByte(line, '{')
		if i < 0 {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
			Item    *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Usage *struct {
				InputTokens           int `json:"input_tokens"`
				CachedInputTokens     int `json:"cached_input_tokens"`
				CacheWriteInputTokens int `json:"cache_write_input_tokens"`
				OutputTokens          int `json:"output_tokens"`
			} `json:"usage"`
			Error *struct {
				Code           string          `json:"code"`
				Type           string          `json:"type"`
				Message        string          `json:"message"`
				CodexErrorInfo json.RawMessage `json:"codex_error_info"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(line[i:]), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "item.completed":
			if ev.Item != nil && ev.Item.Type == "agent_message" {
				res.text = ev.Item.Text
			}
		case "turn.completed":
			res.completed = true
			if ev.Usage != nil {
				// Codex reports total input_tokens inclusive of cached_input_tokens, matching OpenAI Responses usage.
				res.usage = aiwire.Usage{
					InputTokens:              max(ev.Usage.InputTokens-ev.Usage.CachedInputTokens, 0),
					OutputTokens:             ev.Usage.OutputTokens,
					CacheReadInputTokens:     ev.Usage.CachedInputTokens,
					CacheCreationInputTokens: ev.Usage.CacheWriteInputTokens,
				}
			}
		case "turn.failed":
			res.failed = true
			if ev.Error != nil {
				if msg := strings.TrimSpace(ev.Error.Message); msg != "" {
					res.errMsg = msg
				}
				if code := codexErrorInfoCode(ev.Error.Code, ev.Error.Type, ev.Error.CodexErrorInfo); code != "" {
					res.errCode = code
				}
			}
			if res.errMsg == "" && strings.TrimSpace(ev.Message) != "" {
				res.errMsg = strings.TrimSpace(ev.Message)
			}
		case "error":
			if msg := strings.TrimSpace(ev.Message); msg != "" {
				lastTopErr = msg
			}
			if code := strings.TrimSpace(ev.Code); code != "" {
				lastTopCode = code
			}
		}
	}
	if res.errMsg == "" && (!res.completed || res.failed) {
		res.errMsg = lastTopErr
	}
	if res.errCode == "" && (!res.completed || res.failed) {
		res.errCode = lastTopCode
	}
	return res
}

// codexStderrText is what codex printed to stderr besides JSON lines. A launcher shell's startup notices (the
// job-control warnings of a shell with no controlling terminal, isShellStartupNoise) come on every run, failed or
// not; they go, so the summary names the real failure, and when nothing else is left the exit status does.
func codexStderrText(out string) string {
	var lines []string
	for line := range strings.SplitSeq(textfmt.StripTerminalEscapes(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !json.Valid([]byte(line)) && !isShellStartupNoise(line) {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func codexErrorInfoCode(code, typ string, raw json.RawMessage) string {
	if s := strings.TrimSpace(cmp.Or(code, typ)); s != "" {
		return s
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return strings.TrimSpace(str)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		for k := range obj {
			if strings.TrimSpace(k) != "" {
				return strings.TrimSpace(k)
			}
		}
	}
	return ""
}

// codexLimitCode classifies structured Codex failure codes/messages without scanning streamed item.* content.
func codexLimitCode(errCode, errMsg string) string {
	codeLow := strings.ToLower(strings.TrimSpace(errCode))
	if codeLow != "" {
		if codexQuotaString(codeLow, false) {
			return proto.CodeModelRunQuota
		}
		if codexRateLimitString(codeLow, false) {
			return proto.CodeModelRunRateLimit
		}
	}
	msg := strings.TrimSpace(errMsg)
	if msg == "" {
		return ""
	}
	if assistantwire.UsageLimitText(msg) {
		return proto.CodeModelRunQuota
	}
	low := strings.ToLower(msg)
	client4xx := codeLow == "" && assistantClientError.MatchString(low) && !assistantRateLimit.MatchString(low)
	if codexQuotaString(low, client4xx) {
		return proto.CodeModelRunQuota
	}
	if !client4xx && codexRateLimitString(low, true) {
		return proto.CodeModelRunRateLimit
	}
	return ""
}

func codexQuotaString(low string, client4xx bool) bool {
	for _, needle := range []string{
		"usage_limit",
		"usage limit",
		"insufficient_quota",
		"account_quota_exhausted",
		"quota_exhausted",
		"exceeded your current quota",
		"credit_balance_exhausted",
		"spend_limit_exceeded",
		"budget_exhausted",
		"billing_hard_limit",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	if client4xx {
		return false
	}
	return strings.Contains(low, "quota") && !strings.Contains(low, "disk quota")
}

func codexRateLimitString(low string, checkStatus429 bool) bool {
	if checkStatus429 && assistantRateLimit.MatchString(low) {
		return true
	}
	return strings.Contains(low, "rate_limit") ||
		strings.Contains(low, "rate limit") ||
		strings.Contains(low, "too many requests") ||
		strings.Contains(low, "slow_down")
}

func isCodexLoggedOut(text string) bool {
	low := strings.ToLower(text)
	for _, needle := range []string{
		"401 unauthorized",
		"missing bearer or basic authentication",
		"not logged in",
		"codex login",
		"authentication required",
		"invalid_api_key",
		"incorrect api key",
		"refresh_token_reused",
		"token expired",
		"please sign in",
		"please log in",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

// isIsolationFlagError detects CLI argument/feature rejection from an older binary that lacks required isolation flags.
// model.run always fails closed on these errors rather than retrying without isolation.
func isIsolationFlagError(text string) bool {
	low := strings.ToLower(text)
	for _, needle := range []string{
		"unexpected argument",
		"unknown option",
		"unknown flag",
		"flag provided but not defined",
		"unrecognized option",
		"unknown feature flag",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

// agyModelRunAgentMarkdown builds the workspace-scoped custom agent definition for `agy --agent persona-model-run`.
func agyModelRunAgentMarkdown(system string) string {
	body := strings.TrimSpace(system)
	if body == "" {
		body = "Respond directly to the user's request."
	}
	// Frontmatter security boundaries:
	// - tools: []: clears the custom agent's tool allowlist. The CLI can still declare its own task management helper.
	// - mainAgent: true, subagent: false: allows selection via --agent while disallowing subagent invocation.
	// - commandExecutionPolicy: off: disables terminal command execution at the agent policy layer.
	// - mcpServers: [], skills: [], plugins: []: prevents loading any MCP tools, skills, or plugins for this agent.
	return "---\n" +
		"name: " + agyModelRunAgentName + "\n" +
		"description: Zero-tool single-turn text completion agent for Persona model.run\n" +
		"tools: []\n" +
		"mainAgent: true\n" +
		"subagent: false\n" +
		"commandExecutionPolicy: off\n" +
		"mcpServers: []\n" +
		"inheritMcp: false\n" +
		"inheritCustomizations: false\n" +
		"skills: []\n" +
		"plugins: []\n" +
		"---\n" +
		body + "\n"
}

// agyModelRunSettings builds the strict, zero-permission settings payload passed via `agy --settings` (cold) or written
// as the warm worker's own isolated settings.json. provider is the model provider the run's launcher implies
// (agyLauncherProvider): "gemini" sets modelProvider, "" leaves agy on its own Google sign-in. The provider is never
// read from the user's settings.json, so one launcher's channel cannot leak into another's run; only customModelsConfig
// is kept from it. Permissions, hooks, statusLine, title, and trustedWorkspaces are never inherited.
func (n *Node) agyModelRunSettings(provider string, orch *proto.OrchestratorConfig, catalog []proto.AgentModel) ([]byte, error) {
	return n.agyModelRunSettingsFrom(n.agyDataRoot(), provider, orch, catalog)
}

func (n *Node) agyModelRunSettingsFrom(dataRoot, provider string, orch *proto.OrchestratorConfig, catalog []proto.AgentModel) ([]byte, error) {
	cfg := map[string]any{
		// agentMode "": forces default non-auto mode so auto/accept-edits cannot auto-approve any action.
		"agentMode": "",
		// toolPermission "strict": defense-in-depth requiring explicit approval for every tool action, overriding any allow rules.
		"toolPermission": "strict",
		// allowNonWorkspaceAccess false: forbids reading or writing paths outside the empty temporary directory.
		"allowNonWorkspaceAccess": false,
		// disableSlashCommands true: paired with --disable-slash-commands so prompts starting with `/` are sent verbatim.
		"disableSlashCommands": true,
		// Disable terminal bells, tips, feedback surveys, and shell-executed statusLine/title scripts.
		"notifications":      false,
		"showTips":           false,
		"showFeedbackSurvey": false,
		"statusLine":         map[string]any{"enabled": false},
		"title":              map[string]any{"enabled": false},
		// permissions.deny: hard-blocks all permissioned tool namespaces (Deny > Ask > Allow in Antigravity).
		"permissions": map[string]any{
			"allow": []string{},
			"ask":   []string{},
			"deny": []string{
				"command(*)",
				"read_file(*)",
				"write_file(*)",
				"read_url(*)",
				"execute_url(*)",
				"mcp(*)",
				"unsandboxed(*)",
			},
		},
	}
	if provider != "" {
		cfg["modelProvider"] = provider
	}
	if om := agyOrchestratorSettingsMap(orch, catalog); len(om) > 0 {
		cfg["orchestrator"] = om
	}
	if dataRoot != "" {
		cfgPath := filepath.Join(dataRoot, "settings.json")
		if real, err := filepath.EvalSymlinks(cfgPath); err == nil {
			cfgPath = real
		}
		if existing, err := readSettingsFile(cfgPath); err == nil {
			if cm, ok := existing["customModelsConfig"]; ok && cm != nil {
				cfg["customModelsConfig"] = cm
			}
		}
	}
	return json.Marshal(cfg)
}

func lookupEnvOverride(env []string, key string) (val string, ok bool) {
	for _, kv := range env {
		k, v, hasEq := strings.Cut(kv, "=")
		if !hasEq {
			continue
		}
		if k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key)) {
			val, ok = v, true
		}
	}
	return val, ok
}

// agyDataRootForEnv resolves the effective Antigravity data directory and home directory for a managed launcher's
// environment overrides, matching `personad launch` and agy's own precedence: ANTIGRAVITY_CLI_CONFIG_DIR (from env,
// or from the process environment unless env explicitly clears it), then HOME (or USERPROFILE on Windows), falling
// back to n.agyDataRoot() and n.home.
func (n *Node) agyDataRootForEnv(env []string) (dataRoot, sourceHome string) {
	sourceHome = n.home
	if v, ok := lookupEnvOverride(env, "HOME"); ok && strings.TrimSpace(v) != "" {
		sourceHome = filepath.Clean(strings.TrimSpace(v))
	} else if runtime.GOOS == "windows" {
		if v, ok := lookupEnvOverride(env, "USERPROFILE"); ok && strings.TrimSpace(v) != "" {
			sourceHome = filepath.Clean(strings.TrimSpace(v))
		}
	}
	if sourceHome != "" && !filepath.IsAbs(sourceHome) {
		if abs, err := filepath.Abs(sourceHome); err == nil {
			sourceHome = abs
		}
	}

	if v, ok := lookupEnvOverride(env, "ANTIGRAVITY_CLI_CONFIG_DIR"); ok {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			dataRoot = filepath.Clean(trimmed)
		} else if sourceHome != "" {
			dataRoot = filepath.Join(sourceHome, ".gemini", "antigravity-cli")
		}
	} else if dir := strings.TrimSpace(os.Getenv("ANTIGRAVITY_CLI_CONFIG_DIR")); dir != "" {
		dataRoot = filepath.Clean(dir)
	} else if sourceHome != "" {
		dataRoot = filepath.Join(sourceHome, ".gemini", "antigravity-cli")
	} else {
		dataRoot = n.agyDataRoot()
	}

	if dataRoot != "" && !filepath.IsAbs(dataRoot) {
		if abs, err := filepath.Abs(dataRoot); err == nil {
			dataRoot = abs
		}
	}
	return dataRoot, sourceHome
}

// RunAgyModel answers an Antigravity model.run request, reusing the Node's on-demand warm `agy acp` worker when all
// zero-side-effect guardrails hold and transparently falling back to modelRunAgyCold otherwise.
func (n *Node) RunAgyModel(ctx context.Context, p proto.ModelRunParams, builtinAgyBacked bool, timedOut error) (proto.ModelRunAnswer, error) {
	if id, profile := strings.CutPrefix(p.Launcher, agyProfilePrefix); profile {
		var done func()
		ctx, done = n.trackAgyProfileCall(ctx, id)
		defer done()
	}
	if !strings.HasPrefix(p.Launcher, agyProfilePrefix) && n.launcherRemoteAgent(p.Launcher) {
		// Its agy runs on remote agents, in a terminal pane only; a one-shot request has no pane, and `agy -p` and
		// `agy acp` refuse --remote-agent (proto.Launcher.RemoteAgent).
		return proto.ModelRunAnswer{}, refusal("agy_remote_agent_pane_only",
			fmt.Sprintf("launcher %s runs Antigravity on remote agents in a terminal pane only; pick another launcher for model requests", p.Launcher), nil)
	}
	if ans, handled, err := n.modelRunAgyWarm(ctx, p, builtinAgyBacked, timedOut); handled {
		return ans, err
	}
	return n.modelRunAgyCold(ctx, p, builtinAgyBacked, timedOut)
}

func (n *Node) writeAgyModelRunFiles(dir, system, provider string, orch *proto.OrchestratorConfig, catalog []proto.AgentModel) (string, error) {
	return n.writeAgyModelRunFilesFrom(dir, n.agyDataRoot(), system, provider, orch, catalog)
}

func (n *Node) writeAgyModelRunFilesFrom(dir, dataRoot, system, provider string, orch *proto.OrchestratorConfig, catalog []proto.AgentModel) (string, error) {
	// Write the workspace-scoped zero-tool custom agent definition (system prompt lives in its Markdown body).
	agentDir := filepath.Join(dir, ".agents", "agents", agyModelRunAgentName)
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		return "", err
	}
	if _, err := writeTempFile(agentDir, "agent.md", agyModelRunAgentMarkdown(system)); err != nil {
		return "", err
	}
	settingsJSON, err := n.agyModelRunSettingsFrom(dataRoot, provider, orch, catalog)
	if err != nil {
		return "", err
	}
	return writeTempFile(dir, "settings.json", string(settingsJSON))
}

// modelRunAgyCold executes a single isolated turn via `agy --input-format stream-json --output-format stream-json`.
func (n *Node) modelRunAgyCold(ctx context.Context, p proto.ModelRunParams, builtinAgyBacked bool, timedOut error) (proto.ModelRunAnswer, error) {
	dir, err := mkModelRunTempDir()
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}
	defer os.RemoveAll(dir)

	realDataRoot, sourceHome := n.agyDataRoot(), n.home
	provider := ""
	profileID, profile := strings.CutPrefix(p.Launcher, agyProfilePrefix)
	if profile {
		env, err := enabledAgyProfileEnv(n.home, profileID)
		if err != nil {
			return proto.ModelRunAnswer{}, err
		}
		realDataRoot, sourceHome = env["ANTIGRAVITY_CLI_CONFIG_DIR"], ""
	} else if _, managedEnv, selected, managed := n.agyManagedChannel(ctx, p.Launcher); managed {
		provider = selected
		realDataRoot, sourceHome = n.agyDataRootForEnv(managedEnv)
	}
	var agyCatalog []proto.AgentModel
	if !p.Orchestrator.Empty() {
		if c, err := n.launcherModels(ctx, p.Launcher, agyAgent, false); err == nil {
			agyCatalog = c.Models
		} else if c, ok := n.agyRuntimeModels(); ok {
			agyCatalog = c.Models
		}
	}
	settingsPath, err := n.writeAgyModelRunFilesFrom(dir, realDataRoot, p.System, provider, p.Orchestrator, agyCatalog)
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}
	// Pass the user prompt via NDJSON on stdin (`--input-format stream-json`) so prompt text never appears on argv or
	// in process listings (`ps`), avoids ARG_MAX limits on large payloads, and guarantees a single turn (1 line + EOF).
	if profile {
		return n.modelRunAgyProfileCold(ctx, p, profileID, dir, realDataRoot, settingsPath, timedOut)
	}
	inPath, err := writeTempFile(dir, "input.ndjson", string(agentexec.AgyModelRunInput(p.Prompt)))
	if err != nil {
		return proto.ModelRunAnswer{}, err
	}

	launcherCmd := n.launcherForScript(p.Launcher)
	target := agygeminidir.Shell(launcherCmd)
	if builtinAgyBacked {
		bin := n.builtinAgyExecutable()
		if bin == "" {
			return proto.ModelRunAnswer{}, fmt.Errorf("model.run: %s CLI executable not found", p.Launcher)
		}
		target = agygeminidir.Binary(bin)
		launcherCmd = scriptPath(bin)
		if runtime.GOOS == "windows" {
			launcherCmd = "& " + launcherCmd
		}
	}

	runCold := func(iso agygeminidir.Isolation, includeEffort bool) (proto.ModelRunAnswer, bool, error) {
		params := p
		if !includeEffort {
			params.Effort = ""
		}
		args := append(iso.TopArgs(), agentexec.AgyModelRunArgs(params, settingsPath, agyModelRunAgentName)...)
		for i, arg := range args {
			if arg == settingsPath || arg == iso.GeminiDir() {
				args[i] = scriptPath(arg)
			} else {
				args[i] = localShellQuote(arg)
			}
		}
		// The login shell sources ~/.zshrc with the user's HOME; agy gets its own folder by flag (or a replaced HOME on
		// its invocation only), so it reads no global hooks/MCP/skills from ~/.gemini/config and persists nothing into
		// the real ~/.gemini/antigravity-cli. The updater stays off (matching modelRunAgyWarm), so cold runs never spawn
		// `agy --bg-updater` and `agy --version` child processes.
		script := "cd " + scriptPath(dir) + " && export AGY_CLI_DISABLE_AUTO_UPDATE=true"
		if a := agy.FileSignInAssignment(iso.DataDir()); a != "" {
			script += " " + a
		}
		script += " && "
		if !iso.ByFlag() {
			script += "HOME=" + scriptPath(iso.Home()) + " "
		}
		script += launcherCmd + " " + strings.Join(args, " ") + " < " + scriptPath(inPath)
		runCtx, cancelRun := context.WithCancelCause(ctx)
		defer cancelRun(nil)

		cmd := loginShell(runCtx, script)
		if runtime.GOOS == "windows" {
			input, openErr := os.Open(inPath)
			if openErr != nil {
				return proto.ModelRunAnswer{}, false, openErr
			}
			defer input.Close()
			cmd = loginShell(runCtx, powerShellAgyFileSignIn(iso.DataDir(), localEnvironment("AGY_CLI_DISABLE_AUTO_UPDATE", "true", launcherCmd+" "+strings.Join(args, " "))))
			cmd.Dir, cmd.Stdin = dir, input
			env := append(withoutEnv(cmd.Environ(), []string{"AGY_CLI_DISABLE_AUTO_UPDATE"}), "AGY_CLI_DISABLE_AUTO_UPDATE=true")
			if !iso.ByFlag() {
				env = append(withoutEnv(env, []string{"HOME", "USERPROFILE"}), "HOME="+iso.Home(), "USERPROFILE="+iso.Home())
			}
			cmd.Env = agy.WithFileSignIn(env, iso.DataDir())
		}
		killGroupOnCancel(cmd)
		return runAgyModelCommandInDetailed(runCtx, cancelRun, cmd, p, iso.Home(), timedOut)
	}

	return runAgyColdIsolated(ctx, p, dir, realDataRoot, sourceHome, target, runCold)
}

// runAgyColdIsolated prepares the run's agy folder (by flag when the agy takes it), runs, repeats once without the
// optional effort agy refused, and once under a replaced HOME when the agy refused the folder flag.
func runAgyColdIsolated(ctx context.Context, p proto.ModelRunParams, dir, realDataRoot, sourceHome string, target agygeminidir.Target,
	run func(iso agygeminidir.Isolation, includeEffort bool) (proto.ModelRunAnswer, bool, error)) (proto.ModelRunAnswer, error) {
	byFlag := agygeminidir.Takes(ctx, target, runAgyGeminiDirProbe)
	for {
		iso, err := agygeminidir.Prepare(dir, realDataRoot, sourceHome, agy.SignInFiles, byFlag)
		if err != nil {
			return proto.ModelRunAnswer{}, err
		}
		ans, effortUnsupported, err := run(iso, true)
		if err != nil && effortUnsupported && p.EffortOptional && p.Effort != "" && !proto.IsOrchestratorModelID(p.Model) && ctx.Err() == nil {
			ans, _, err = run(iso, false)
		}
		if byFlag && errors.Is(err, agygeminidir.ErrRefused) && ctx.Err() == nil {
			agygeminidir.Forget(target)
			byFlag = false
			continue
		}
		return ans, err
	}
}

// runAgyGeminiDirProbe asks the target's agy for its `acp --help` (agygeminidir.Takes), a shell launcher through the
// login shell as a run starts it.
func runAgyGeminiDirProbe(ctx context.Context, t agygeminidir.Target) (string, bool) {
	pctx, cancel := agygeminidir.ProbeContext(ctx)
	defer cancel()
	cmd := loginShell(pctx, "export AGY_CLI_DISABLE_AUTO_UPDATE=true && "+t.Command()+" acp --help </dev/null")
	if t.Bin() != "" {
		cmd = exec.CommandContext(pctx, t.Bin(), "acp", "--help")
		cmd.Env, cmd.Dir = append(withoutEnv(os.Environ(), []string{"AGY_CLI_DISABLE_AUTO_UPDATE"}), "AGY_CLI_DISABLE_AUTO_UPDATE=true"), os.TempDir()
	} else if runtime.GOOS == "windows" {
		cmd = loginShell(pctx, localEnvironment("AGY_CLI_DISABLE_AUTO_UPDATE", "true", t.Command()+" acp --help"))
	}
	killGroupOnCancel(cmd)
	return agygeminidir.Run(pctx, cmd)
}

func (n *Node) modelRunAgyProfileCold(ctx context.Context, p proto.ModelRunParams, id, dir, realDataRoot, settingsPath string, timedOut error) (proto.ModelRunAnswer, error) {
	bin := n.builtinAgyExecutable()
	if bin == "" {
		return proto.ModelRunAnswer{}, errors.New("model.run: Antigravity CLI executable not found")
	}
	run := func(iso agygeminidir.Isolation, includeEffort bool) (proto.ModelRunAnswer, bool, error) {
		params := p
		if !includeEffort {
			params.Effort = ""
		}
		runCtx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		cmd := exec.CommandContext(runCtx, bin, append(iso.TopArgs(), agentexec.AgyModelRunArgs(params, settingsPath, agyModelRunAgentName)...)...)
		cmd.Dir = dir
		cmd.Stdin = bytes.NewReader(agentexec.AgyModelRunInput(p.Prompt))
		cmd.Env = agyProfileIsolatedEnv(cmd.Environ(), iso, id)
		killGroupOnCancel(cmd)
		return runAgyModelCommandInDetailed(runCtx, cancel, cmd, p, iso.Home(), timedOut)
	}
	return runAgyColdIsolated(ctx, p, dir, realDataRoot, "", agygeminidir.Binary(bin), run)
}

var errAgyInteractiveAuth = errors.New("agy requested interactive authentication")

func runAgyModelCommand(ctx context.Context, cancel context.CancelCauseFunc, cmd *exec.Cmd, p proto.ModelRunParams, timedOut error) (proto.ModelRunAnswer, error) {
	return runAgyModelCommandIn(ctx, cancel, cmd, p, "", timedOut)
}

func runAgyModelCommandIn(ctx context.Context, cancel context.CancelCauseFunc, cmd *exec.Cmd, p proto.ModelRunParams, isoHome string, timedOut error) (proto.ModelRunAnswer, error) {
	ans, _, err := runAgyModelCommandInDetailed(ctx, cancel, cmd, p, isoHome, timedOut)
	return ans, err
}

func runAgyModelCommandInDetailed(ctx context.Context, cancel context.CancelCauseFunc, cmd *exec.Cmd, p proto.ModelRunParams, isoHome string, timedOut error) (proto.ModelRunAnswer, bool, error) {
	raw, runErr := runWithEarlyAuthDetect(ctx, cancel, cmd, isAgyInteractiveAuthPrompt)
	// Preserve the first cancellation cause even if the parent deadline expires during process cleanup.
	cause := context.Cause(ctx)
	if cause != nil && cause != errAgyInteractiveAuth {
		return proto.ModelRunAnswer{}, false, timedOut
	}
	text := strings.TrimSpace(string(raw))
	res := parseAgyStreamOutput(text)
	if res.hasResult && res.status == "SUCCESS" {
		ans := proto.ModelRunAnswer{
			Text:      strings.TrimSuffix(res.response, "\n"),
			Model:     cmp.Or(res.model, p.Model),
			Usage:     res.usage,
			Truncated: res.stopReason == "max_tokens",
			Refused:   res.stopReason == "refusal",
		}
		if !ans.Refused && strings.TrimSpace(ans.Text) == "" {
			if !ans.Truncated || ans.Usage == (aiwire.Usage{}) {
				return proto.ModelRunAnswer{}, false, errors.New("model.run: agy returned empty response")
			}
		}
		return ans, false, nil
	}
	if cause == errAgyInteractiveAuth {
		return proto.ModelRunAnswer{}, false, &rpc.Error{Code: proto.CodeModelRunLoggedOut, Message: "model.run: " + p.Launcher + " is not logged in here"}
	}
	errText := cmp.Or(res.errMsg, text)
	if isAgyLoggedOut(errText) || isAgyLoggedOut(text) {
		return proto.ModelRunAnswer{}, false, &rpc.Error{Code: proto.CodeModelRunLoggedOut, Message: "model.run: " + p.Launcher + " is not logged in here"}
	}
	// An agy older than the cached probe answer: the caller repeats the run under a replaced HOME.
	if agygeminidir.Refused(errText, text) {
		return proto.ModelRunAnswer{}, false, fmt.Errorf("model.run: %w: %s", agygeminidir.ErrRefused, checkOutput(errText))
	}
	// Fail closed if the installed agy CLI rejects any required isolation flag or the zero-tool custom agent.
	if isIsolationFlagError(errText) || isIsolationFlagError(text) || isAgyMissingAgentError(errText) {
		return proto.ModelRunAnswer{}, false, fmt.Errorf("model.run: %s CLI does not support required isolation flags; update agy: %s", p.Launcher, checkOutput(errText))
	}
	if isoHome != "" && !res.hasResult && runErr != nil && isAgyBinaryNotFound(runErr, text, isoHome) {
		return proto.ModelRunAnswer{}, false, agyIsolatedHomeNotFoundError(p.Launcher, runErr, text)
	}
	effortUnsupported := isAgyColdEffortUnsupported(errText) || isAgyColdEffortUnsupported(text)
	msg := checkOutput(errText)
	if msg == "" && runErr != nil {
		msg = clipText(redactCheck(runErr.Error()), 400)
	}
	return proto.ModelRunAnswer{}, effortUnsupported, errors.New("model.run: " + msg)
}

// isAgyColdEffortUnsupported reports whether agy CLI rejected --effort for the active model (e.g. non-thinking model
// or model without that effort tier), while explicitly excluding model/effort conflicts and unknown-flag errors.
func isAgyColdEffortUnsupported(text string) bool {
	low := strings.ToLower(text)
	if !strings.Contains(low, "effort") {
		return false
	}
	if strings.Contains(low, "conflicts with") || isIsolationFlagError(low) {
		return false
	}
	return strings.Contains(low, "not supported") ||
		strings.Contains(low, "unsupported") ||
		strings.Contains(low, "does not support") ||
		strings.Contains(low, "invalid effort")
}

// runWithEarlyAuthDetect captures combined stdout+stderr and cancels the process immediately if matchLine detects an
// interactive login prompt (e.g. agy waiting 60 seconds for an OAuth browser callback when signed out).
func runWithEarlyAuthDetect(ctx context.Context, cancel context.CancelCauseFunc, cmd *exec.Cmd, matchLine func(string) bool) ([]byte, error) {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// A descendant can retain the write end after the launcher dies. WaitDelay cannot interrupt Scan before Wait.
	stopReading := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stopReading()
	var buf bytes.Buffer
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		buf.WriteString(line)
		buf.WriteByte('\n')
		if ctx.Err() == nil && matchLine(line) {
			cancel(errAgyInteractiveAuth)
		}
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		// A child forking during the first group signal can survive it on macOS (#5942).
		osproc.SweepGroup(cmd.Process.Pid, time.Second)
	}
	return buf.Bytes(), waitErr
}

type agyStreamOut struct {
	model      string
	status     string
	stopReason string
	response   string
	errMsg     string
	usage      aiwire.Usage
	hasResult  bool
}

// parseAgyStreamOutput parses `agy --output-format stream-json` NDJSON events (as well as single-envelope `--output-format json`).
func parseAgyStreamOutput(out string) agyStreamOut {
	var res agyStreamOut
	for line := range strings.SplitSeq(textfmt.StripTerminalEscapes(out), "\n") {
		line = strings.TrimSpace(line)
		i := strings.IndexByte(line, '{')
		if i < 0 {
			continue
		}
		raw := []byte(line[i:])
		var env struct {
			Event string `json:"event"`
			Init  *struct {
				Model string `json:"model"`
			} `json:"init"`
			Result *struct {
				Status        string `json:"status"`
				StopReason    string `json:"stop_reason"`
				StopReasonAlt string `json:"stopReason"`
				Response      string `json:"response"`
				Error         string `json:"error"`
				Usage         *struct {
					InputTokens     int `json:"input_tokens"`
					OutputTokens    int `json:"output_tokens"`
					CacheReadTokens int `json:"cache_read_tokens"`
				} `json:"usage"`
			} `json:"result"`
			// Flat single-envelope JSON format fallback (e.g. error envelopes printed directly on startup failure).
			Status        string `json:"status"`
			StopReason    string `json:"stop_reason"`
			StopReasonAlt string `json:"stopReason"`
			Response      string `json:"response"`
			Error         string `json:"error"`
			Usage         *struct {
				InputTokens     int `json:"input_tokens"`
				OutputTokens    int `json:"output_tokens"`
				CacheReadTokens int `json:"cache_read_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		if env.Event == "init" && env.Init != nil && env.Init.Model != "" {
			res.model = env.Init.Model
		}
		if env.Event == "result" && env.Result != nil {
			res.hasResult = true
			res.status = env.Result.Status
			res.stopReason = cmp.Or(env.Result.StopReason, env.Result.StopReasonAlt)
			res.response = env.Result.Response
			res.errMsg = strings.TrimSpace(env.Result.Error)
			if env.Result.Usage != nil {
				// agy reports input_tokens exclusive of cache_read_tokens (total_tokens = input_tokens + output_tokens).
				res.usage = aiwire.Usage{
					InputTokens:          env.Result.Usage.InputTokens,
					OutputTokens:         env.Result.Usage.OutputTokens,
					CacheReadInputTokens: env.Result.Usage.CacheReadTokens,
				}
			}
			continue
		}
		if env.Event == "" && env.Status != "" {
			res.hasResult = true
			res.status = env.Status
			res.stopReason = cmp.Or(env.StopReason, env.StopReasonAlt)
			res.response = env.Response
			res.errMsg = strings.TrimSpace(env.Error)
			if env.Usage != nil {
				res.usage = aiwire.Usage{
					InputTokens:          env.Usage.InputTokens,
					OutputTokens:         env.Usage.OutputTokens,
					CacheReadInputTokens: env.Usage.CacheReadTokens,
				}
			}
		}
	}
	return res
}

// isAgyStructuredOutputLine reports whether line is a structured JSON object (e.g. NDJSON init, step_update, or result
// payload from `agy --output-format stream-json`), which must not be matched by interactive OAuth prompt detection.
func isAgyStructuredOutputLine(line string) bool {
	trimmed := strings.TrimSpace(textfmt.StripTerminalEscapes(line))
	if !strings.HasPrefix(trimmed, "{") {
		return false
	}
	var obj map[string]json.RawMessage
	return json.Unmarshal([]byte(trimmed), &obj) == nil
}

func isAgyInteractiveAuthPrompt(line string) bool {
	if isAgyStructuredOutputLine(line) {
		return false
	}
	low := strings.ToLower(textfmt.StripTerminalEscapes(line))
	return strings.Contains(low, "authentication required") || strings.Contains(low, "waiting for authentication")
}

func isAgyLoggedOut(text string) bool {
	low := strings.ToLower(text)
	for _, needle := range []string{
		"authentication required",
		"authentication failed",
		"authentication timed out",
		"waiting for authentication",
		"not logged in",
		"not signed in",
		"signed out",
		"logged out",
		"please sign in",
		"please log in",
		"invalid_grant",
		"re-authenticate",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func isAgyMissingAgentError(text string) bool {
	low := strings.ToLower(text)
	return strings.Contains(low, "unknown agent") || strings.Contains(low, "agent not found")
}

func exitCodeOf(err error) (int, bool) {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), true
	}
	return 0, false
}

// isAgyBinaryNotFound reports whether an agy model.run invocation failed because the launcher or its wrapped binary
// could not be found (commonly a shell wrapper referencing $HOME while model.run overrides HOME to isoHome).
func isAgyBinaryNotFound(runErr error, output, isoHome string) bool {
	if code, ok := exitCodeOf(runErr); ok && code == 127 {
		return true
	}
	if errors.Is(runErr, exec.ErrNotFound) || errors.Is(runErr, os.ErrNotExist) {
		return true
	}
	clean := textfmt.StripTerminalEscapes(output)
	low := strings.ToLower(clean)
	if low == "" {
		return false
	}
	if !strings.Contains(low, "not found") && !strings.Contains(low, "no such file or directory") {
		return false
	}
	if isoHome != "" && strings.Contains(clean, isoHome) {
		return true
	}
	return strings.Contains(low, "command not found") || strings.Contains(low, "exec:")
}

// agyIsolatedHomeNotFoundError formats an actionable error when an agy launcher or wrapper cannot locate its binary
// under model.run's isolated HOME. The combined message stays under the 400-rune LauncherErrorSummary clip limit.
func agyIsolatedHomeNotFoundError(launcher string, runErr error, output string) error {
	detail := checkOutput(output)
	if detail == "" && runErr != nil {
		detail = clipText(redactCheck(runErr.Error()), 140)
	} else if detail != "" {
		detail = clipText(detail, 140)
	}
	hint := fmt.Sprintf(
		"model.run: %s executable not found under isolated HOME (model.run overrides HOME to a temporary directory; if %s is a shell wrapper, use an absolute path or a path relative to $0 instead of $HOME)",
		launcher, launcher,
	)
	if detail != "" {
		return fmt.Errorf("%s: %s", hint, detail)
	}
	return errors.New(hint)
}
