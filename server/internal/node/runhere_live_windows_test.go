//go:build runherelive && windows

package node

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Run Agent Here against a real herdr on Windows (#9854): the hub's panes.agent request, through the node's own
// runAgentInPane (foreground read, shell-prompt check, adopted-pane start line, typed input, wait for Claude), into a
// pane the user opened and left at a prompt. Each case opens the user's shell the way New Terminal does
// (newShellSpace) with herdr's [terminal] default_shell set for it, types another shell into it first when the case
// nests one, the way a user would, and then asks the node to start Claude there. What the node typed is read off a
// pipe in front of herdr's; what Claude Code was given is read from Win32_Process and split with Windows' own rules.
// It uses this machine's Claude Code and Git for Windows in a herdr of its own, never the user's herdr or a running
// node, and sends Claude no message. From a PowerShell whose environment points at that herdr (HERDR_CONFIG_PATH; no
// PERSONA_HOME), with the herdr server running:
//
//	$env:PERSONA_RUNHERE_LIVE = '<an empty run directory>'
//	$env:PERSONA_LIVE_HERDR_SOCKET = '<that herdr's socket path, its HERDR_SOCKET_PATH>'
//	$env:PERSONA_LIVE_PERSONAD = '<personad.exe built from this checkout>'
//	$env:PERSONA_LIVE_HERDR = '<herdr.exe of that herdr>'
//	$env:PERSONA_LIVE_PWSH7 = '<pwsh.exe of PowerShell 7>'   # optional: the PowerShell 7 cases
//	$env:PERSONA_LIVE_CASES = 'ps51,gitbash-in-ps51,...'     # optional: a subset
//	go test -tags runherelive -run TestLiveWindowsRunAgentHere -v -timeout 40m ./internal/node/
//
// Log lines show the user's profile directory as %USERPROFILE% and the account name as <user>.
func TestLiveWindowsRunAgentHere(t *testing.T) {
	run := os.Getenv("PERSONA_RUNHERE_LIVE")
	// TestMain points HERDR_SOCKET_PATH nowhere for the unit tests; the test herdr's socket comes under its own name.
	realSock, cfg := os.Getenv("PERSONA_LIVE_HERDR_SOCKET"), os.Getenv("HERDR_CONFIG_PATH")
	bin, herdrBin := os.Getenv("PERSONA_LIVE_PERSONAD"), os.Getenv("PERSONA_LIVE_HERDR")
	if run == "" || realSock == "" || cfg == "" || bin == "" || herdrBin == "" {
		t.Skip("PERSONA_RUNHERE_LIVE, PERSONA_LIVE_PERSONAD, PERSONA_LIVE_HERDR, PERSONA_LIVE_HERDR_SOCKET and HERDR_CONFIG_PATH not set")
	}
	if os.Getenv("PERSONA_HOME") != "" || os.Getenv("CLAUDECODE") != "" || herdr.Session() != "" {
		t.Fatal("PERSONA_HOME, CLAUDECODE or HERDR_SESSION is set: run from the test herdr's environment, never a node's or an Agent's")
	}
	// What TestMain and the test files' init changed for the unit tests goes back to production for this run: herdr on
	// Windows names no pane shell (herdrstart_windows.go), claude's version is asked of the login shell (it decides
	// --plugin-dir), and herdr orders the node's reports by time.
	oldPaneShell, oldVersion, oldSeq := herdrPaneShell, claudeVersionOf, herdr.ReportSeq
	herdrPaneShell, claudeVersionOf = func() string { return "" }, claudeVersion
	herdr.ReportSeq = func() int64 { return time.Now().UnixNano() }
	t.Cleanup(func() { herdrPaneShell, claudeVersionOf, herdr.ReportSeq = oldPaneShell, oldVersion, oldSeq })
	cases := map[string]bool{}
	for _, c := range strings.Split(os.Getenv("PERSONA_LIVE_CASES"), ",") {
		if c = strings.TrimSpace(c); c != "" {
			cases[c] = true
		}
	}
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	bash := gitBash()
	if bash == "" {
		t.Fatal("no Git Bash on this machine")
	}
	pwsh := os.Getenv("PERSONA_LIVE_PWSH7")

	rec := newRunHereRecorder(t, realSock, filepath.Join(run, "herdr-recorder.sock"))
	t.Setenv("HERDR_SOCKET_PATH", rec.path)                // herdr's CLI fallback goes through the recorder too
	c := &herdr.Client{Bin: herdrBin, Socket: rec.path}    // the node's
	user := &herdr.Client{Bin: herdrBin, Socket: realSock} // the user's own typing, not recorded
	{
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		spaces, err := c.Workspaces(ctx)
		cancel()
		if err != nil {
			t.Fatalf("herdr through the recorder: %v", err)
		}
		if len(spaces) != 0 {
			t.Fatalf("the test herdr has %d workspaces open: run against an empty instance", len(spaces))
		}
	}
	oldCfg, _ := os.ReadFile(cfg)
	t.Cleanup(func() {
		_ = os.WriteFile(cfg, oldCfg, 0o600)
		runHereReloadConfig(t, herdrBin, realSock)
		runHereCloseWorkspaces(t, user)
	})
	setShell := func(t *testing.T, shell string) {
		t.Helper()
		body := "# written by TestLiveWindowsRunAgentHere\n"
		if shell != "" {
			body += "[terminal]\ndefault_shell = '" + filepath.ToSlash(shell) + "'\n"
		}
		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		runHereReloadConfig(t, herdrBin, realSock)
	}

	const (
		psPrompt   = `(?m)^PS [^\n]*> ?$`
		bashPrompt = `(?m)\$ ?$`
	)
	type runHereCase struct {
		name   string
		shell  string // herdr's default_shell for the pane: "" is herdr's own default, Windows PowerShell 5.1
		prompt string // the pane shell's prompt
		nested string // typed by the user first: another shell, or a program, in front of the pane's shell
		ready  string // the prompt of the nested shell; "" for a program
		want   string // "handoff" (Git Bash reads the start file), "bash" (main's Git Bash bytes) or "refused"
		under  string // the shell claude.exe must run under, below the Git Bash that started it ("" for bash itself)
	}
	all := []runHereCase{
		{name: "ps51", prompt: psPrompt, want: "handoff", under: "powershell.exe"},
		{name: "pwsh7", shell: pwsh, prompt: psPrompt, want: "handoff", under: "pwsh.exe"},
		{name: "gitbash-in-ps51", prompt: psPrompt, nested: "& " + powerShellQuote(bash), ready: bashPrompt, want: "bash"},
		{name: "gitbash-in-pwsh7", shell: pwsh, prompt: psPrompt, nested: "& " + powerShellQuote(bash), ready: bashPrompt, want: "bash"},
		{name: "ps51-in-gitbash", shell: bash, prompt: bashPrompt, nested: "powershell.exe -NoLogo", ready: psPrompt, want: "handoff", under: "powershell.exe"},
		{name: "pwsh7-in-gitbash", shell: bash, prompt: bashPrompt, nested: shellQuote(filepath.ToSlash(pwsh)) + " -NoLogo", ready: psPrompt, want: "handoff", under: "pwsh.exe"},
		{name: "gitbash", shell: bash, prompt: bashPrompt, want: "bash"},
		{name: "program-in-ps51", prompt: psPrompt, nested: "ping -n 60 127.0.0.1", want: "refused"},
		{name: "program-in-pwsh7", shell: pwsh, prompt: psPrompt, nested: "ping -n 60 127.0.0.1", want: "refused"},
	}
	for i, tc := range all {
		if len(cases) > 0 && !cases[tc.name] {
			continue
		}
		if strings.Contains(tc.name, "pwsh7") && pwsh == "" {
			t.Logf("%s: skipped, PERSONA_LIVE_PWSH7 is not set", tc.name)
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			setShell(t, tc.shell)
			t.Cleanup(func() { runHereCloseWorkspaces(t, user) })
			dir := filepath.Join(run, "case"+strconv.Itoa(i+1))
			n := newRunHereNode(t, filepath.Join(dir, ".persona"), bin, c)
			work := filepath.Join(dir, "work")
			if err := os.MkdirAll(work, 0o700); err != nil {
				t.Fatal(err)
			}
			// The request in English, as a client that says so sends it: the refusals below are read in the log.
			ctx, cancel := context.WithTimeout(i18n.With(context.Background(), i18n.En), 5*time.Minute)
			defer cancel()
			opened, err := n.newShellSpace(ctx, host.Herdr, work) // New Terminal
			if err != nil {
				t.Fatalf("open the user's shell: %v", err)
			}
			pane := opened.Pane
			ref := host.ParsePane(pane)
			runHereWaitScreen(t, user, ref.ID, tc.prompt, "")
			if tc.nested != "" {
				if err := user.PaneRun(ctx, ref.ID, tc.nested); err != nil {
					t.Fatal(err)
				}
				if tc.ready != "" {
					runHereWaitScreen(t, user, ref.ID, tc.ready, tc.nested)
				} else {
					time.Sleep(3 * time.Second) // sleep-ok: the program the user started, on a real pane
				}
			}
			chainNow := runHereChainBelow(t, ref.ID, user)
			t.Logf("pane %s: herdr foreground %q; local process tree under its shell: %s", pane, runHereForeground(t, user, ref.ID), chainNow)

			before := rec.count()
			began := time.Now()
			res, err := requestCtx(t, ctx, n, "panes.agent", map[string]any{"pane": pane, "launcher": "claude"})
			took := time.Since(began).Round(100 * time.Millisecond)
			typed := rec.sentSince(before, ref.ID)
			id, _ := res["session_id"].(string)
			if err != nil {
				t.Logf("panes.agent: error after %s: %s", took, runHereRedact(err.Error()))
			} else {
				t.Logf("panes.agent: session %s after %s", id, took)
			}
			for _, line := range typed {
				t.Logf("typed by the node (%d bytes): %s", len(line), runHereRedact(line))
			}
			if err == nil {
				defer runHereStopClaude(t, user, ref.ID, id)
			}

			switch tc.want {
			case "refused":
				if err == nil || rpcCode(err) != "pane_not_at_prompt" || !strings.Contains(err.Error(), "PING.EXE") {
					t.Errorf("want pane_not_at_prompt naming PING.EXE, got %v", err)
				}
				if len(typed) != 0 {
					t.Errorf("typed into a pane with a program in front: %q", runHereRedactAll(typed))
				}
				return
			case "handoff", "bash":
				if err != nil {
					t.Fatalf("Run Agent Here failed: %v\n%s", runHereRedact(err.Error()), runHereRedact(runHereTail(user, ref.ID)))
				}
			}
			if len(typed) != 1 {
				t.Fatalf("typed %d lines: %q", len(typed), runHereRedactAll(typed))
			}
			line := typed[0]
			handoff := strings.HasPrefix(line, "& "+powerShellQuote(bash)+" -ic '. $''") && strings.HasSuffix(line, ".sh'''; $null = "+powerShellQuote(id))
			switch {
			case tc.want == "handoff" && !handoff:
				t.Errorf("not the Git Bash handoff line")
			case tc.want == "bash" && (handoff || strings.HasPrefix(line, "& ") || !strings.Contains(line, id)):
				t.Errorf("not main's Git Bash bytes (the command as is)")
			}
			argv := runHereClaudeArgv(t, id)
			runHereCheckClaudeArgs(t, n, argv, id)
			ch := runHereClaudeChain(t, id)
			t.Logf("claude.exe chain: %s", ch)
			low := strings.ToLower(ch)
			if !strings.HasPrefix(low, "claude.exe ← bash.exe") {
				t.Errorf("claude.exe does not run under Git Bash: %s", ch)
			}
			if tc.under != "" && !strings.Contains(low, "bash.exe ← "+tc.under) {
				t.Errorf("claude.exe's Git Bash does not run under %s: %s", tc.under, ch)
			}
			left, _ := filepath.Glob(filepath.Join(n.dir, startScriptPrefix+"*.sh"))
			if len(left) != 0 {
				t.Errorf("start files left in the node's directory: %d", len(left))
			}
			if _, ok := n.agent(id); !ok {
				t.Errorf("the node does not list %s as running", id)
			}
		})
	}
}

// newRunHereNode is a node with its own directory dir, the real profile for Claude Code's transcripts and sessions,
// personad bin for hooks, and the test herdr through c.
func newRunHereNode(t *testing.T, dir, bin string, c *herdr.Client) *Node {
	t.Helper()
	n, _ := testNode(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	n.home, n.dir, n.bin = home, dir, bin
	n.hosts = herdrHosts(c)
	n.shellSettled, n.readyPoll = false, 0 // the production waits for the shell and for claude
	n.panes, n.panePIDs, n.modes, n.driving = map[string]string{}, map[string]panePID{}, map[string]sessionModes{}, map[string]bool{}
	n.files, n.metas, n.bgScans = map[string]*transcript.File{}, map[string]quickMeta{}, map[string]*bgScan{}
	ctx, cancel := context.WithCancel(context.Background())
	n.firstPromptParent = ctx
	t.Cleanup(n.engLists.Wait)
	t.Cleanup(func() {
		cancel()
		n.firstWait.Wait()
	})
	if err := writeGeneratedConfig(dir, bin, true); err != nil {
		t.Fatal(err)
	}
	return n
}

// runHereWaitScreen waits until the pane's screen, after the line holding after (when not ""), ends at prompt.
func runHereWaitScreen(t *testing.T, c *herdr.Client, pane, prompt, after string) {
	t.Helper()
	re := regexp.MustCompile(prompt)
	deadline := time.Now().Add(45 * time.Second)
	for {
		s := strings.TrimRight(runHereTail(c, pane), " \n\r")
		if after != "" {
			if i := strings.LastIndex(s, after); i >= 0 {
				s = s[i+len(after):]
			} else {
				s = ""
			}
		}
		if lines := strings.Split(s, "\n"); s != "" && re.MatchString(lines[len(lines)-1]) {
			time.Sleep(time.Second) // sleep-ok: a real shell's prompt, let its line editor take the terminal
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s prompt in the pane:\n%s", prompt, runHereRedact(runHereTail(c, pane)))
		}
		time.Sleep(300 * time.Millisecond) // sleep-ok: a real pane's screen, polled
	}
}

func runHereTail(c *herdr.Client, pane string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := c.PaneRead(ctx, pane, "recent-unwrapped", 40)
	if err != nil {
		return "(read: " + err.Error() + ")"
	}
	return s
}

// runHereForeground is what herdr reports in front of the pane, by the names the node reads (herdrProcessName).
func runHereForeground(t *testing.T, c *herdr.Client, pane string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	procs, err := c.PaneForeground(ctx, pane)
	if err != nil {
		t.Fatalf("pane foreground: %v", err)
	}
	var out []string
	for _, p := range procs {
		out = append(out, runHereRedact(herdrProcessName(p)))
	}
	return out
}

// runHereChainBelow is the local process tree below the pane's shell, by exe name, children in [].
func runHereChainBelow(t *testing.T, pane string, c *herdr.Client) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shellPID, _, err := c.PaneShellProcesses(ctx, pane)
	if err != nil {
		t.Fatalf("pane processes: %v", err)
	}
	procs := runHereProcesses(t)
	var tree func(pid int) string
	tree = func(pid int) string {
		s := ""
		for _, p := range procs {
			if p.ProcessID == pid {
				s = p.Name
			}
		}
		var kids []string
		for _, p := range procs {
			if p.ParentProcessID == pid && p.ProcessID != pid {
				kids = append(kids, tree(p.ProcessID))
			}
		}
		if len(kids) > 0 {
			s += " [" + strings.Join(kids, ", ") + "]"
		}
		return s
	}
	return tree(shellPID)
}

// runHereStopClaude ends the claude a case started: Ctrl+C twice in its pane, then the process if it stays.
func runHereStopClaude(t *testing.T, c *herdr.Client, pane, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = c.PaneSendKeys(ctx, pane, "ctrl+c")
	time.Sleep(500 * time.Millisecond) // sleep-ok: Claude Code asks for the second Ctrl+C
	_ = c.PaneSendKeys(ctx, pane, "ctrl+c")
	cancel()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var left []runHereProcess
		for _, p := range runHereProcesses(t) {
			if strings.EqualFold(p.Name, "claude.exe") && strings.Contains(p.CommandLine, id) {
				left = append(left, p)
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			for _, p := range left {
				t.Logf("claude.exe %d of %s still runs after Ctrl+C; ending it", p.ProcessID, id)
				_ = exec.Command("taskkill", "/PID", strconv.Itoa(p.ProcessID), "/T", "/F").Run()
			}
			return
		}
		time.Sleep(500 * time.Millisecond) // sleep-ok: the real Windows process table, polled
	}
}

// runHereClaudeArgv is the argv of the claude.exe whose command line holds id, as Windows splits it.
func runHereClaudeArgv(t *testing.T, id string) []string {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		for _, p := range runHereProcesses(t) {
			if strings.EqualFold(p.Name, "claude.exe") && strings.Contains(p.CommandLine, id) {
				argv, err := windows.DecomposeCommandLine(p.CommandLine)
				if err != nil {
					t.Fatalf("split %q: %v", runHereRedact(p.CommandLine), err)
				}
				return argv
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no claude.exe with %s in its command line", id)
		}
		time.Sleep(500 * time.Millisecond) // sleep-ok: the real Windows process table, polled
	}
}

// runHereCheckClaudeArgs checks claude's argv as Windows gave it to the process: --session-id, --mcp-config, every
// --plugin-dir and --settings, and --allowedTools exactly as the node meant them, and no piece of a split path.
func runHereCheckClaudeArgs(t *testing.T, n *Node, argv []string, id string) {
	t.Helper()
	t.Logf("claude.exe argv (%d): %q", len(argv), runHereRedactAll(argv))
	value := func(f string) []string {
		var out []string
		for i := 0; i+1 < len(argv); i++ {
			if argv[i] == f {
				out = append(out, argv[i+1])
			}
		}
		return out
	}
	if got := value("--session-id"); len(got) != 1 || got[0] != id {
		t.Errorf("--session-id %q, want %s", got, id)
	}
	if got := value("--mcp-config"); len(got) != 1 || got[0] != n.agentMCPConfig() {
		t.Errorf("--mcp-config %q, want %q", runHereRedactAll(got), runHereRedact(n.agentMCPConfig()))
	} else if _, err := os.Stat(got[0]); err != nil {
		t.Errorf("--mcp-config names no file: %v", err)
	}
	plugin := ""
	dirs := value("--plugin-dir")
	if len(dirs) == 0 {
		t.Errorf("no --plugin-dir")
	}
	for _, d := range dirs {
		if st, err := os.Stat(d); err != nil || !st.IsDir() || !strings.HasPrefix(d, n.dir+string(filepath.Separator)) {
			t.Errorf("--plugin-dir %q is not a directory of the node's", runHereRedact(d))
		}
		if strings.HasPrefix(d, n.pluginRoot()+string(filepath.Separator)) {
			plugin = d
		}
	}
	if got := value("--allowedTools"); len(got) != 1 || got[0] != n.agentAllowedToolsWith(plugin) {
		t.Errorf("--allowedTools %q, want %q", runHereRedactAll(got), runHereRedact(n.agentAllowedToolsWith(plugin)))
	}
	for _, s := range value("--settings") {
		if _, err := os.Stat(s); err != nil {
			t.Errorf("--settings %q names no file", runHereRedact(s))
		}
	}
	for _, a := range argv[1:] {
		if a == "C:" || strings.HasPrefix(a, `\\`) || strings.Contains(a, `'\\'`) {
			t.Errorf("a split path in claude's arguments: %q", runHereRedact(a))
		}
	}
}

// runHereClaudeChain is the claude.exe of id and its parents, innermost first, up to the herdr that runs the pane.
func runHereClaudeChain(t *testing.T, id string) string {
	t.Helper()
	procs := runHereProcesses(t)
	by := map[int]runHereProcess{}
	for _, p := range procs {
		by[p.ProcessID] = p
	}
	for _, p := range procs {
		if !strings.EqualFold(p.Name, "claude.exe") || !strings.Contains(p.CommandLine, id) {
			continue
		}
		names := []string{p.Name}
		for i, cur := 0, p; i < 10; i++ {
			parent, ok := by[cur.ParentProcessID]
			if !ok || parent.ProcessID == cur.ProcessID {
				break
			}
			names = append(names, parent.Name)
			if strings.EqualFold(parent.Name, "herdr.exe") {
				break
			}
			cur = parent
		}
		return strings.Join(names, " ← ")
	}
	t.Fatalf("no claude.exe of %s", id)
	return ""
}

type runHereProcess struct {
	ProcessID       int    `json:"ProcessId"`
	ParentProcessID int    `json:"ParentProcessId"`
	Name            string `json:"Name"`
	CommandLine     string `json:"CommandLine"`
}

// runHereProcesses lists every process with its command line, from Win32_Process (Get-CimInstance), not the node's
// own process readers.
func runHereProcesses(t *testing.T) []runHereProcess {
	t.Helper()
	script := `[Console]::OutputEncoding = [Text.Encoding]::UTF8; ConvertTo-Json -Compress -InputObject @(Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId,Name,CommandLine)`
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, r := range u {
		b[2*i], b[2*i+1] = byte(r), byte(r>>8)
	}
	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(b)).Output()
	if err != nil {
		t.Fatalf("Win32_Process: %v", err)
	}
	var ps []runHereProcess
	if err := json.Unmarshal(bytes.TrimPrefix(out, []byte("\xef\xbb\xbf")), &ps); err != nil {
		t.Fatalf("Win32_Process: %v", err)
	}
	return ps
}

func runHereReloadConfig(t *testing.T, herdrBin, sock string) {
	t.Helper()
	cmd := exec.Command(herdrBin, "server", "reload-config")
	cmd.Env = append(os.Environ(), "HERDR_SOCKET_PATH="+sock)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("herdr server reload-config: %v\n%s", err, out)
	}
}

// runHereCloseWorkspaces closes every workspace of the test herdr: the cases' own, as it starts empty.
func runHereCloseWorkspaces(t *testing.T, c *herdr.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	spaces, err := c.Workspaces(ctx)
	if err != nil {
		t.Logf("workspaces: %v", err)
		return
	}
	for _, w := range spaces {
		_ = c.WorkspaceClose(ctx, w.ID)
	}
}

// runHereRedact shows the user's profile directory as %USERPROFILE%, in every spelling a log line can hold it in,
// and the account name as <user>.
func runHereRedact(s string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return s
	}
	slash := filepath.ToSlash(home)
	msys := "/" + strings.ToLower(slash[:1]) + slash[2:]
	for _, h := range []string{home, slash, msys, strings.ReplaceAll(slash, "/", "//"), strings.ReplaceAll(home, `\`, `\\`)} {
		s = strings.ReplaceAll(s, h, "%USERPROFILE%")
	}
	if u := os.Getenv("USERNAME"); u != "" {
		s = strings.ReplaceAll(s, u, "<user>")
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		s = strings.ReplaceAll(s, h, "<host>")
	}
	return s
}

func runHereRedactAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = runHereRedact(s)
	}
	return out
}

// runHereRecorder is a pipe in front of the test herdr's that records what the node sends it: every pane.send_input
// with text is a line the node typed into a pane.
type runHereRecorder struct {
	path string
	mu   sync.Mutex
	all  []runHereCall
}

type runHereCall struct{ method, pane, text string }

func newRunHereRecorder(t *testing.T, realSock, path string) *runHereRecorder {
	t.Helper()
	l, err := herdr.Listen(path)
	if err != nil {
		t.Fatalf("listen %s: %v", path, err)
	}
	r := &runHereRecorder{path: path}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go r.relay(conn, realSock)
		}
	}()
	return r
}

func (r *runHereRecorder) relay(client net.Conn, realSock string) {
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	server, err := herdr.Dial(ctx, realSock)
	cancel()
	if err != nil {
		return
	}
	defer server.Close()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(client, server)
		close(done)
	}()
	_, _ = io.Copy(server, io.TeeReader(client, &runHereLines{note: r.note}))
	_ = server.Close()
	<-done
}

// runHereLines hands each complete line written to it to note.
type runHereLines struct {
	buf  []byte
	note func([]byte)
}

func (w *runHereLines) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.note(w.buf[:i])
		w.buf = w.buf[i+1:]
	}
}

func (r *runHereRecorder) note(line []byte) {
	var req struct {
		Method string `json:"method"`
		Params struct {
			PaneID string `json:"pane_id"`
			Text   string `json:"text"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &req) != nil {
		return
	}
	r.mu.Lock()
	r.all = append(r.all, runHereCall{req.Method, req.Params.PaneID, req.Params.Text})
	r.mu.Unlock()
}

func (r *runHereRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.all)
}

// sentSince is the text of every pane.send_input into pane since call i that typed something (not a bare key).
func (r *runHereRecorder) sentSince(i int, pane string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.all[i:] {
		if c.method == "pane.send_input" && c.pane == pane && c.text != "" {
			out = append(out, c.text)
		}
	}
	return out
}
