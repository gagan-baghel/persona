package node

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// `personad node doctor` looks at what a node on this machine needs for the sessions Persona starts to reach the
// phone: the sockets hooks and MCP dial, the files claude loads (compared with what this binary would generate)
// and the programs those files run. --fix repairs Persona's own generated files and, on a Mac and outside the
// node, the resident node's LaunchAgent's ProcessType (launchagent.go), disables legacy standalone Antigravity
// agents, and installs, updates or enables Persona's Claude plugin.
// The path-access check (preflight.go) reads what a claude start reads, in a child it kills when a read
// hangs. Background: a redeploy once deleted node.sock and every hook and MCP call fell back to the terminal without a
// word (docs/lessons/server.md).

// Check statuses.
const (
	DoctorOK   = "ok"
	DoctorWarn = "warn"
	DoctorFail = "fail"
)

// DoctorCheck is one line of the report; the names are stable for scripts.
type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	// State is current / stale / missing for a generated file or directory, "" for the other checks.
	State  string   `json:"state"`
	Detail string   `json:"detail"`
	Hint   string   `json:"hint"`
	Items  []string `json:"items"` // what differs, which commands, ...; never null
}

// DoctorReport is what `node doctor` prints (--json: as it is).
type DoctorReport struct {
	OK     bool          `json:"ok"` // no check failed
	Dir    string        `json:"dir"`
	Checks []DoctorCheck `json:"checks"`
	// Fixed names what --fix put right: generated files and claude-plugin; on a Mac launchd-process-type when it
	// wrote ProcessType into the LaunchAgent, launchd-reload when it loaded the agent again, and
	// agy-legacy-launchagent when it disabled obsolete standalone Antigravity agents.
	Fixed []string `json:"fixed"`
}

// DoctorOptions says where to look; DefaultDoctorOptions fills them in for this machine (tests give their own).
type DoctorOptions struct {
	// Lang words this run's human-readable fields. Empty keeps the legacy zh-Hans report; it never comes from the
	// resident node's environment.
	Lang i18n.Lang
	Dir  string // the node's directory (~/.persona)
	Bin  string // the program the generated files should run: this binary
	// Sockets: node.sock, runtime.sock and herdr's API socket.
	NodeSock, RuntimeSock, HerdrSock string
	// ClaudeConfigDir is where the user's own Claude Code settings are (read, never written).
	ClaudeConfigDir string
	// ClaudeVersion asks claude's version ("" when unknown); ClaudeProbe, when set, is asked instead and also says
	// whether the shell found no claude at all (claudeProbe), so a version that could not be read this time is not
	// reported as Claude Code missing.
	ClaudeVersion func(context.Context) string
	ClaudeProbe   func(context.Context) (version string, missing bool)
	// LaunchAgent is the resident node's launchd agent on a Mac (NodeLaunchAgentPath; pickNodeLaunchdLabel says which
	// when a Mac keeps its previously installed label); "" elsewhere, and the launchd-process-type check is
	// left out.
	LaunchAgent string
	// LegacyAgyLaunchAgentsDir contains obsolete standalone Antigravity agents; empty omits the check.
	LegacyAgyLaunchAgentsDir string
	// LaunchdTarget is that agent as launchctl names it (gui/<uid>/com.persona.node, or the older label).
	LaunchdTarget string
	// Launchctl runs launchctl and returns its output; nil: launchd is not asked (the check reads the plist only).
	Launchctl func(ctx context.Context, args ...string) (string, error)
	// InsideNode: the doctor runs in the resident node (node.doctor) or under it. --fix then leaves the LaunchAgent
	// alone: loading it again stops the node, and with it the doctor, half way.
	InsideNode bool
	// RestartWait caps the wait, after --fix loaded the agent again, for the new node to answer (0: nodeRestartWait).
	RestartWait time.Duration
	// Preflight is the path-access check (preflight.go); nil leaves it out. It receives this run's language so a
	// terminal --json run can keep the legacy bytes even when the terminal is not Chinese.
	Preflight func(context.Context, i18n.Lang) DoctorCheck
	// AgyHooksFile is agy's global hooks file (node/agyhooks.go); "" leaves the check out (agy is not here).
	AgyHooksFile string
	// Orca says what this machine has of Orca (orcaEngine); nil leaves the orca check out, and so does an Orca that
	// is not installed.
	Orca func(context.Context) proto.Engine
	// SessionRoutes reports sessions reachable through more than one Persona-side route on this computer
	// (session_routes.go, #12604); nil or returning ok=false leaves the session-routes check out.
	SessionRoutes func(context.Context, i18n.Lang) (DoctorCheck, bool)
	// CodexHooks checks async observation hooks in discovered homes and connected app-servers; nil omits it.
	CodexHooks func(context.Context, i18n.Lang) (DoctorCheck, bool)
	// CodexHooksFix repairs Persona's async-only observation hooks in discovered Codex homes; nil skips fixing.
	CodexHooksFix func(context.Context) (bool, error)
	// ClaudePlugin returns the check, whether to include it, and whether --fix repaired it; nil omits it.
	ClaudePlugin func(context.Context, i18n.Lang, bool) (DoctorCheck, bool, bool)
	// MCPContracts is the in-node doctor's snapshot of whether the hub announced persona_contracts_v1.
	// Standalone doctor leaves it nil, accepting either generated mcp.json and using dual registration for repairs.
	MCPContracts *bool
	// Fix repairs the Claude plugin and stale or missing generated files, and (outside the node) disables legacy
	// Antigravity agents and writes ProcessType=Interactive into the LaunchAgent and loads it again.
	Fix bool
}

// DefaultDoctorOptions is this machine's: the same places the node itself uses, without creating or moving any.
func DefaultDoctorOptions() (DoctorOptions, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return DoctorOptions{}, err
	}
	dir := identity.DataDir(home)
	// The node's own spelling of this program (selfprogram.go): the generated files name it, and another one would
	// read as stale here and --fix would write them back the other way. On split-binary installs where persona-node
	// serves the node while the user invokes `personad node doctor`, resolve the active node program so doctor checks
	// and fixes against persona-node rather than fighting it.
	_, bin, err := selfProgram(home, dir)
	if err != nil {
		return DoctorOptions{}, err
	}
	nodeSock := nodeclient.SocketPath()
	bin = nodeProgramForDir(context.Background(), nodeSock, home, dir, bin)
	opts := DoctorOptions{
		Dir: dir, Bin: bin,
		NodeSock: nodeSock, RuntimeSock: RuntimeSocketPath(), HerdrSock: herdr.SocketPath(),
		ClaudeConfigDir: claudeDirOf(home), ClaudeVersion: claudeVersion, ClaudeProbe: claudeProbe,
		Orca:          doctorOrca,
		SessionRoutes: sessionRoutesCheckFromNode(nodeSock),
		CodexHooks:    codexHooksCheckFromNode(nodeSock, home),
		CodexHooksFix: codexHooksFixFor(home, dir, bin),
		ClaudePlugin:  doctorClaudePlugin,
	}
	if an := (&Node{home: home, dir: dir, bin: bin}); an.agyInstalled() {
		opts.AgyHooksFile = an.agyHooksFile()
	}
	opts.withLaunchd(home)
	// Under the node's agent (a claude the node started runs the doctor) a reload would stop the doctor too: under
	// either label, today's or the one a Mac set up before the rename keeps.
	opts.InsideNode = isNodeLaunchdLabel(os.Getenv("XPC_SERVICE_NAME"))
	if runtime.GOOS != "windows" {
		opts.Preflight = preflightFromNode(opts.NodeSock, home, opts.ClaudeConfigDir)
	}
	return opts, nil
}

type nodeSockPing struct {
	OK      bool   `json:"ok"`
	Program string `json:"program"`
	Bin     string `json:"bin"`
}

func pingNodeSocket(ctx context.Context, nodeSock string) (nodeSockPing, bool) {
	if nodeSock == "" {
		return nodeSockPing{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, doctorDialTimeout)
	defer cancel()
	line, err := nodeclient.DialAt(ctx, nodeSock, sockRequest{Kind: "ping"})
	if err != nil {
		return nodeSockPing{}, false
	}
	var pong nodeSockPing
	if json.Unmarshal(line, &pong) != nil || !pong.OK {
		return nodeSockPing{}, false
	}
	return pong, true
}

func splitProgramsDisabled() bool {
	return strings.TrimSpace(identity.Getenv("PERSONA_SPLIT_PROGRAMS")) == "0"
}

func execName(program string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(program), ".exe") {
		return program + ".exe"
	}
	return program
}

func isExecutableFileInfo(st os.FileInfo) bool {
	return st != nil && st.Mode().IsRegular() && (runtime.GOOS == "windows" || st.Mode().Perm()&0o111 != 0)
}

func isRunnableRegularFile(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && isExecutableFileInfo(st)
}

func isDaemonProgram(bin string) bool {
	if bin == "" {
		return false
	}
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(bin)), ".exe")
	return name == nodeproto.ProgramPersonad || name == compat.DaemonBinary
}

func siblingNodeProgram(home, dir, selfBin, program string) string {
	name := execName(program)
	var candidates []string
	if dir != "" {
		candidates = append(candidates, filepath.Join(dir, "bin", name))
	}
	if selfBin != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(selfBin), name))
	}
	for _, candidate := range candidates {
		if isRunnableRegularFile(candidate) {
			return agentProgram(candidate, home, dir)
		}
	}
	return ""
}

// nodeProgramForDir resolves the executable path that owns the node's generated config on this machine.
// On split-binary installs where `persona-node` serves node.sock while the user runs `personad node doctor [--fix]`,
// it resolves to `persona-node` (via ping's reported bin path, or a sibling executable when ping reports
// program=="persona-node" or when offline with a sibling persona-node beside personad).
func nodeProgramForDir(ctx context.Context, nodeSock, home, dir, selfBin string) string {
	if pong, ok := pingNodeSocket(ctx, nodeSock); ok {
		if pong.Bin != "" && filepath.IsAbs(pong.Bin) && isRunnableRegularFile(pong.Bin) {
			return pong.Bin
		}
		switch pong.Program {
		case nodeproto.ProgramPersonaNode:
			if sibling := siblingNodeProgram(home, dir, selfBin, nodeproto.ProgramPersonaNode); sibling != "" {
				return sibling
			}
		case nodeproto.ProgramPersonad:
			return selfBin
		}
	}
	if !splitProgramsDisabled() && isDaemonProgram(selfBin) {
		if sibling := siblingNodeProgram(home, dir, selfBin, nodeproto.ProgramPersonaNode); sibling != "" {
			return sibling
		}
	}
	return selfBin
}

// withLaunchd configures the resident node and legacy Antigravity LaunchAgent checks on a Mac only.
func (o *DoctorOptions) withLaunchd(home string) {
	if runtime.GOOS != "darwin" {
		return
	}
	o.LegacyAgyLaunchAgentsDir = filepath.Join(home, "Library", "LaunchAgents")
	// launchctl is asked only when both labels have a plist; bounded, as everything else here.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	o.withLaunchAgent(ctx, home, launchdDomain(), os.Getenv("XPC_SERVICE_NAME"), runLaunchctl)
}

// withLaunchAgent points the check at the agent pickNodeLaunchdLabel picks in domain, asking launchctl.
func (o *DoctorOptions) withLaunchAgent(ctx context.Context, home, domain, self string,
	launchctl func(context.Context, ...string) (string, error)) {
	label := pickNodeLaunchdLabel(ctx, home, domain, self, launchctl)
	o.LaunchdTarget, o.Launchctl = domain+"/"+label, launchctl
	if isSMAppServiceNodeLabel(label) {
		o.LaunchAgent = label
		return
	}
	o.LaunchAgent = NodeLaunchAgentPath(home, label)
}

// RunDoctor runs the checks. With opts.Fix it first puts right what it may (the generated files and Claude plugin; outside the node, the
// LaunchAgent's ProcessType and legacy Antigravity agents), then checks again.
func RunDoctor(ctx context.Context, opts DoctorOptions) DoctorReport {
	if opts.Lang == "" {
		opts.Lang = i18n.Default
	} else {
		opts.Lang = i18n.Resolve(string(opts.Lang))
	}
	if pre := opts.Preflight; pre != nil { // read once: nothing a fix does changes what it reads
		var once sync.Once
		var c DoctorCheck
		opts.Preflight = func(ctx context.Context, lang i18n.Lang) DoctorCheck {
			once.Do(func() { c = pre(ctx, lang) })
			return c
		}
	}
	rep := doctorChecks(ctx, opts)
	if !opts.Fix {
		return rep
	}
	fixed := slices.Clone(rep.Fixed)
	var failed []DoctorCheck
	var stale []string
	if !opts.InsideNode && fixAgyHooks(opts) {
		fixed = append(fixed, agyHooksCheck)
	}
	for _, c := range rep.Checks {
		if c.Name == legacyAgyLaunchAgentCheck && !opts.InsideNode && fixLegacyAgyLaunchAgents(ctx, opts, c.Items) {
			fixed = append(fixed, legacyAgyLaunchAgentCheck)
		}
		if c.Name == codexHooksCheckName && c.Status != DoctorOK && opts.CodexHooksFix != nil {
			if repaired, err := opts.CodexHooksFix(ctx); err == nil && repaired {
				fixed = append(fixed, codexHooksCheckName)
			}
		}
		if c.State == "stale" || c.State == "missing" {
			stale = append(stale, c.Name)
		}
	}
	if len(stale) > 0 {
		if err := fixGenerated(opts); err != nil {
			failed = append(failed, DoctorCheck{Name: "fix", Status: DoctorFail,
				Detail: i18n.T(opts.Lang, "node-doctor.fix_regenerate_failed", i18n.Args{"error": err.Error()}),
				Hint:   i18n.T(opts.Lang, "node-doctor.fix_regenerate_hint", i18n.Args{"dir": opts.Dir}), Items: []string{}})
		} else {
			fixed = append(fixed, stale...)
		}
	}
	var notBack []string
	logPath := ""
	if opts.LaunchAgent != "" && !opts.InsideNode {
		a := inspectLaunchAgent(ctx, opts)
		wrote, reloaded, err := fixLaunchAgent(ctx, opts, a)
		if err != nil {
			failed = append(failed, DoctorCheck{Name: "fix", Status: DoctorFail, Detail: err.Error(),
				Hint: i18n.T(opts.Lang, "node-doctor.fix_reinstall_hint"), Items: []string{opts.LaunchAgent}})
		}
		if wrote {
			fixed = append(fixed, launchdCheck)
		}
		if reloaded {
			fixed = append(fixed, launchdReloaded)
			// bootstrap returns before the new node listens: checked at once, its sockets would look dead.
			notBack, logPath = waitForRestart(ctx, opts, rep), a.logPath
		}
	}
	if len(fixed) == 0 && len(failed) == 0 {
		return rep
	}
	rep = doctorChecks(ctx, opts)
	notBackYet(&rep, notBack, opts.RestartWait, logPath, opts.Lang)
	rep.Fixed = append(rep.Fixed, fixed...)
	if len(failed) > 0 {
		rep.Checks = append(rep.Checks, failed...)
		rep.OK = false
	}
	return rep
}

func doctorChecks(ctx context.Context, opts DoctorOptions) DoctorReport {
	rep := DoctorReport{Dir: opts.Dir, Fixed: []string{}}
	add := func(c DoctorCheck) {
		if c.Items == nil {
			c.Items = []string{}
		}
		rep.Checks = append(rep.Checks, c)
	}
	var pre chan DoctorCheck
	if opts.Preflight != nil { // reads in a child of its own, alongside the other checks
		pre = make(chan DoctorCheck, 1)
		go func() { pre <- opts.Preflight(ctx, opts.Lang) }()
	}
	add(checkNodeSocketIn(ctx, opts.NodeSock, opts.Lang))
	add(checkRuntimeSocketIn(ctx, opts.RuntimeSock, opts.Lang))
	for _, c := range checkGenerated(opts) {
		add(c)
	}
	add(checkCommandPathsIn(opts.Dir, opts.Lang))
	add(checkClaudeVersionIn(ctx, opts.claudeProbe(), opts.Lang))
	if opts.ClaudePlugin != nil {
		if c, ok, fixed := opts.ClaudePlugin(ctx, opts.Lang, opts.Fix); ok {
			add(c)
			if fixed {
				rep.Fixed = append(rep.Fixed, "claude-plugin")
			}
		}
	}
	add(checkHerdrIn(ctx, opts.HerdrSock, opts.Lang))
	if opts.Orca != nil {
		if c, ok := checkOrcaIn(ctx, opts.Orca, opts.Lang); ok {
			add(c)
		}
	}
	add(checkGlobalPermissionHooksIn(opts.ClaudeConfigDir, opts.Dir, opts.Lang))
	if opts.AgyHooksFile != "" {
		add(checkAgyHooks(opts))
	}
	if c, ok := checkLegacyAgyLaunchAgents(opts); ok {
		add(c)
	}
	add(checkAgentSandboxIn(opts.Dir, opts.Lang))
	if opts.CodexHooks != nil {
		if c, ok := opts.CodexHooks(ctx, opts.Lang); ok {
			add(c)
		}
	}
	if opts.LaunchAgent != "" {
		add(checkLaunchAgent(inspectLaunchAgent(ctx, opts), opts))
	}
	if opts.SessionRoutes != nil {
		if c, ok := opts.SessionRoutes(ctx, opts.Lang); ok {
			add(c)
		}
	}
	if pre != nil {
		add(<-pre)
	}
	rep.OK = !slices.ContainsFunc(rep.Checks, func(c DoctorCheck) bool { return c.Status == DoctorFail })
	return rep
}

// shorten cuts s to at most n runes, with … when it cut.
func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// DoctorCommand is `personad node doctor [--json] [--fix]`: it prints the report to out and says whether a check
// failed (the caller exits non-zero then).
func DoctorCommand(ctx context.Context, args []string, out io.Writer) (failed bool, err error) {
	return doctorCommand(ctx, args, out, DefaultDoctorOptions)
}

func doctorCommand(ctx context.Context, args []string, out io.Writer, defaults func() (DoctorOptions, error)) (failed bool, err error) {
	if len(args) > 0 && args[0] == preflightChildArg { // the preflight's reads, in a child of the doctor's (preflight.go)
		preflightChild(args[1:], out)
		return false, nil
	}
	lang := i18n.Terminal()
	flags := flag.NewFlagSet("node doctor", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, i18n.T(lang, "node-doctor.flag_json"))
	fix := flags.Bool("fix", false, i18n.T(lang, "node-doctor.flag_fix"))
	if err := flags.Parse(args); err != nil {
		return false, err
	}
	if flags.NArg() != 0 {
		return false, errors.New(i18n.T(lang, "node-doctor.positional_arguments"))
	}
	if *asJSON {
		// JSON is machine output: every human field keeps its legacy zh-Hans bytes, including a preflight answer
		// requested from the resident node. The terminal language is used only for flag help and argument errors.
		lang = i18n.Default
	}
	opts, err := defaults()
	if err != nil {
		return false, err
	}
	opts.Fix = *fix
	opts.Lang = lang
	rep := RunDoctor(ctx, opts)
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return !rep.OK, enc.Encode(rep)
	}
	PrintDoctorIn(out, rep, lang)
	return !rep.OK, nil
}

// PrintDoctor writes the legacy zh-Hans text report. New display paths choose their language explicitly.
func PrintDoctor(out io.Writer, rep DoctorReport) {
	PrintDoctorIn(out, rep, i18n.Default)
}

// PrintDoctorIn writes rep, one line per check: label | name: what was found; what to do about it.
func PrintDoctorIn(out io.Writer, rep DoctorReport, lang i18n.Lang) {
	fmt.Fprintln(out, i18n.T(lang, "node-doctor.title", i18n.Args{"dir": rep.Dir}))
	counts := map[string]int{}
	for _, c := range rep.Checks {
		counts[c.Status]++
		args := i18n.Args{"label": doctorLabel(lang, c.Status), "name": c.Name, "detail": c.Detail}
		key := "node-doctor.check_line"
		if c.Hint != "" && c.Status != DoctorOK {
			key = "node-doctor.check_line_hint"
			args["hint"] = c.Hint
		}
		fmt.Fprintln(out, i18n.T(lang, key, args))
	}
	var regenerated []string
	for _, f := range rep.Fixed {
		switch f {
		case launchdCheck:
			fmt.Fprintln(out, i18n.T(lang, "node-doctor.fixed_launchd"))
		case launchdReloaded:
			fmt.Fprintln(out, i18n.T(lang, "node-doctor.fixed_reloaded"))
		case "claude-plugin":
			fmt.Fprintln(out, i18n.T(lang, "node-doctor.fixed_claude_plugin"))
		case legacyAgyLaunchAgentCheck:
			fmt.Fprintln(out, i18n.T(lang, "node-doctor.fixed_agy_legacy_launchagent"))
		default:
			regenerated = append(regenerated, f)
		}
	}
	if len(regenerated) > 0 {
		fmt.Fprintln(out, i18n.T(lang, "node-doctor.fixed_regenerated", i18n.Args{
			"items": strings.Join(regenerated, i18n.T(lang, "node-doctor.list_separator")),
		}))
	}
	fmt.Fprintln(out, i18n.T(lang, "node-doctor.summary", i18n.Args{
		"total": len(rep.Checks), "ok": counts[DoctorOK], "warn": counts[DoctorWarn], "fail": counts[DoctorFail],
	}))
}

func doctorLabel(lang i18n.Lang, status string) string {
	key := map[string]string{
		DoctorOK: "node-doctor.label_ok", DoctorWarn: "node-doctor.label_warn", DoctorFail: "node-doctor.label_fail",
	}[status]
	if key == "" {
		return ""
	}
	return i18n.T(lang, key)
}
