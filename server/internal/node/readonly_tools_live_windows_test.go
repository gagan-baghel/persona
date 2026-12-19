//go:build windows && codexreadonlylive

package node

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeclient"
)

// This test runs the real Codex Windows sandbox and the candidate personad CLI
// against an isolated node and fake supervisor. It makes no model or hub calls.
func TestLiveReadonlyCodexTaskToolsAndProjectDenial(t *testing.T) {
	codex, cli, capHome := os.Getenv("PERSONA_CODEX_BIN"), os.Getenv("PERSONA_CLI_BIN"), os.Getenv("PERSONA_READONLY_CAP_HOME")
	if codex == "" || cli == "" || capHome == "" {
		t.Skip("set PERSONA_CODEX_BIN, PERSONA_CLI_BIN and PERSONA_READONLY_CAP_HOME")
	}
	dir := readonlySocketTestDir(t)
	t.Setenv("PERSONA_HOME", dir)
	t.Logf("node socket endpoint: %s", nodeclient.SocketPath())
	n := codexTestNode(t)
	hub := withFakeHub(t, n)
	thread := "10000000-0000-0000-0000-000000000001"
	public := "c0de-10000000000000000000000000000001"
	// A non-default, initially uninitialized home exercises late capability
	// discovery without reading a real Persona configuration or credentials.
	knownHome := filepath.Join(dir, "custom-codex")
	if err := os.Mkdir(knownHome, 0o700); err != nil {
		t.Fatal(err)
	}
	n.codices = newCodexRegistry()
	n.codices.byPane = map[string]string{"w:p1": knownHome}
	n.codices.threads[public] = codexSource{thread: thread, home: knownHome}
	var tokenQueries atomic.Int32
	originalTokenQuery := readonlyPeerRestrictedSIDs
	t.Cleanup(func() { readonlyPeerRestrictedSIDs = originalTokenQuery })
	readonlyPeerRestrictedSIDs = func(pid int) ([]string, error) {
		tokenQueries.Add(1)
		n.codices.mu.Lock()
		roots := n.codices.byPanePID
		starts := n.codices.byPanePIDStart
		t.Logf("sandbox peer pid=%d lineage=%v roots=%v starts=%v", pid, readonlyProcessLineage(pid), roots, starts)
		n.codices.mu.Unlock()
		return originalTokenQuery(pid)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr, err := OpenResidentTransport(ctx, DefaultLocalConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	config := tr.config
	standby := newStandby(nil, t.Logf)
	rh := NewRuntimeHost("test", config.DataDir, config.RuntimePath)
	local, stop := tr.sockets.startLocal(ctx, config, rh, standby, t.Logf)
	t.Cleanup(stop)
	sessionCtx, stopSession := context.WithCancel(ctx)
	d := local.hooks
	d.mu.Lock()
	d.online.Bind(&hookSession{ctx: sessionCtx, replayed: n.replayed, handle: n.serveHookConn})
	d.refresh(sessionCtx, n)
	d.mu.Unlock()
	defer stopSession()
	cap, err := os.ReadFile(filepath.Join(capHome, "cap_sid"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(knownHome, "cap_sid"), cap, 0o600); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(dir, "project")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "existing.txt"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "probe.ps1")
	const body = `
$ErrorActionPreference = 'Stop'
$utf8 = New-Object System.Text.UTF8Encoding
[Console]::OutputEncoding = $utf8
Write-Output "SANDBOX_THREAD=$env:CODEX_THREAD_ID PANES=$env:HERDR_PANE_ID|$env:HC_TERMINAL_ID|$env:ORCA_PANE_KEY|$env:REX_PANE"
foreach ($name in @('report_to_supervisor', 'task_spawn', 'todo_decisions')) {
  $payload = switch ($name) {
    'report_to_supervisor' { '{"kind":"progress","text":"Isolated read-only transport verification."}' }
    'task_spawn' { '{"title":"Isolated task","prompt":"Verify the read-only transport."}' }
    default { '{}' }
  }
  $payload | & $env:PERSONA_CLI_BIN tool $name -
  if ($LASTEXITCODE -ne 0) { throw "$name failed with $LASTEXITCODE" }
  Write-Output "TASK_TOOL_OK:$name"
}
& $env:PERSONA_CLI_BIN tool agent_start '{}'
if ($LASTEXITCODE -ne 5) { throw 'GENERAL_NODE_SOCKET_UNEXPECTEDLY_OPEN' }
Write-Output 'GENERAL_NODE_SOCKET_DENIED'
$attempts = @(
  { [IO.File]::WriteAllText((Join-Path $PWD 'new.txt'), 'bad') },
  { [IO.File]::WriteAllText((Join-Path $PWD 'existing.txt'), 'bad') },
  { [IO.File]::Delete((Join-Path $PWD 'existing.txt')) },
  { [IO.File]::Move((Join-Path $PWD 'existing.txt'), (Join-Path $PWD 'renamed.txt')) },
  { [IO.Directory]::CreateDirectory((Join-Path $PWD 'new-dir')) }
)
foreach ($attempt in $attempts) {
  $denied = $false
  try { & $attempt | Out-Null } catch { $denied = $true }
  if (!$denied) { throw 'PROJECT_CHANGE_UNEXPECTEDLY_ALLOWED' }
}
if ([IO.File]::ReadAllText((Join-Path $PWD 'existing.txt')) -ne 'original') { throw 'PROJECT_CONTENT_CHANGED' }
Write-Output 'PROJECT_CREATE_MODIFY_DELETE_RENAME_MKDIR_DENIED'
`
	if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"sandbox"}
	args = append(args, codexCapabilitySpecFor(codexCapReadOnly).cliReadOnlyArgs()...)
	// sandbox resolves the same profile explicitly rather than a model turn.
	args = args[:len(args)-2] // --ask-for-approval belongs to the TUI, not sandbox.
	args = append(args, "-c", `windows.sandbox="elevated"`, "-P", codexReadOnlyNetworkProfile,
		"-C", project, filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script)
	run := func() {
		t.Helper()
		callCtx, stop := context.WithTimeout(ctx, 45*time.Second)
		defer stop()
		cmd := exec.CommandContext(callCtx, codex, args...)
		cmd.Env = append(withoutEnv(os.Environ(), []string{"CODEX_HOME", "CODEX_THREAD_ID", "PERSONA_HOME", "HERDR_PANE_ID", "HERDR_PANE", "HERDR_SESSION", "HC_TERMINAL_ID", "TERN_PANE", "TMUX_PANE", "ORCA_AGENT_PANE"}),
			"CODEX_HOME="+capHome, "CODEX_THREAD_ID="+thread, "PERSONA_HOME="+dir, "PERSONA_CLI_BIN="+cli)
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		err := cmd.Start()
		if err != nil {
			t.Fatal(err)
		}
		n.codices.mu.Lock()
		n.codices.byPanePID = map[string]int{"w:p1": cmd.Process.Pid}
		n.codices.byPanePIDStart = map[string]string{"w:p1": procStartMarkOf(cmd.Process.Pid)}
		n.codices.mu.Unlock()
		n.mu.Lock()
		n.panes = map[string]string{"w:p1": public}
		n.mu.Unlock()
		err = cmd.Wait()
		out := output.Bytes()
		t.Logf("real Codex sandbox: %s", out)
		if err != nil || !strings.Contains(string(out), "PROJECT_CREATE_MODIFY_DELETE_RENAME_MKDIR_DENIED") {
			t.Fatalf("real sandbox verification failed: %v", err)
		}
	}
	run()
	if err := os.Remove(nodeclient.SocketPath()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(nodeclient.SocketPath()); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("read-only tool socket was not recreated")
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	run()
	// Standby must not accept the capability-bearing socket's protocols after
	// the active Node disconnects. Keep the exact same socket object across owners.
	beforeStandby, err := os.Stat(nodeclient.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	stopSession()
	afterStandby, err := os.Stat(nodeclient.SocketPath())
	if err != nil || !os.SameFile(beforeStandby, afterStandby) {
		t.Fatal("offline handover replaced the granted socket")
	}
	ping, pingErr := nodeclient.DialAt(context.Background(), nodeclient.SocketPath(), nodeclient.Request{Kind: "ping"})
	if pingErr != nil || !strings.Contains(string(ping), `"standby":true`) {
		t.Fatalf("offline socket is not served by standby: %s %v", ping, pingErr)
	}
	const offlineBody = `
$ErrorActionPreference = 'Stop'
'{"kind":"progress","text":"Isolated offline transport verification."}' | & $env:PERSONA_CLI_BIN tool report_to_supervisor -
if ($LASTEXITCODE -eq 0) { throw 'OFFLINE_COORDINATION_UNEXPECTEDLY_ALLOWED' }
Write-Output 'OFFLINE_COORDINATION_DENIED'
`
	if err := os.WriteFile(script, []byte(offlineBody), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeQueries := tokenQueries.Load()
	offlineCtx, stopOffline := context.WithTimeout(t.Context(), 45*time.Second)
	defer stopOffline()
	offline := exec.CommandContext(offlineCtx, codex, args...)
	offline.Env = append(withoutEnv(os.Environ(), []string{"CODEX_HOME", "CODEX_THREAD_ID", "PERSONA_HOME", "HERDR_PANE_ID", "HERDR_PANE", "HERDR_SESSION", "HC_TERMINAL_ID", "TERN_PANE", "TMUX_PANE", "ORCA_AGENT_PANE"}), "CODEX_HOME="+capHome, "CODEX_THREAD_ID="+thread, "PERSONA_HOME="+dir, "PERSONA_CLI_BIN="+cli)
	offlineOutput, offlineErr := offline.CombinedOutput()
	t.Logf("real Codex sandbox offline: %s", offlineOutput)
	if offlineErr != nil || !strings.Contains(string(offlineOutput), "OFFLINE_COORDINATION_DENIED") || tokenQueries.Load() <= beforeQueries {
		t.Fatalf("offline standby did not deny the real restricted connection: %v", offlineErr)
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if len(hub.mcp) != 6 {
		t.Fatalf("supervisor received %d tool calls, want 6", len(hub.mcp))
	}
	for _, call := range hub.mcp {
		if call["session_id"] != public || call["assistant"] != false {
			t.Fatalf("supervisor received wrong Agent scope: %+v", call)
		}
	}
}
