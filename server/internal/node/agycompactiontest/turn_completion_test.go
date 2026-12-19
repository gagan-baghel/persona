//go:build !windows

package agycompactiontest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	if cond() {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-timer.C:
			t.Fatalf("timed out waiting for %s", desc)
		case <-t.Context().Done():
			t.Fatalf("context cancelled waiting for %s: %v", desc, t.Context().Err())
		case <-ticker.C:
			if cond() {
				return
			}
		}
	}
}

func TestAgyCompactionTurnCompletionPersistsReceiptAndStartsFreshTurns(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for Antigravity runtime integration tests")
	}
	runtimeMod, err := filepath.Abs("../../../../integrations/antigravity/lib/runtime.js")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(runtimeMod); err != nil {
		t.Skipf("Antigravity runtime bundle unavailable at %s: %v", runtimeMod, err)
	}

	// Keep the Unix socket directory short for sockaddr_un limits.
	dir, err := os.MkdirTemp("/tmp", "agy-cmp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	t.Setenv("PERSONA_HOME", dir)
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(dir, "herdr.sock"))
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", filepath.Join(dir, "agy"))

	const (
		rawID = "44444444-5555-4666-8777-888888888888"
		sid   = "agy-" + rawID
	)

	agyDir := filepath.Join(dir, "agy")
	cwd := filepath.Join(dir, "work")
	brainDir := filepath.Join(agyDir, "brain", rawID)
	logsDir := filepath.Join(brainDir, ".system_generated", "logs")
	cacheDir := filepath.Join(agyDir, "cache")
	for _, p := range []string{logsDir, cacheDir, cwd} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// Timestamp 20 minutes in the past so pre-input idle compaction triggers deterministically.
	oldTime := time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Second)
	initialAT := oldTime.Format(time.RFC3339)
	transcriptPath := filepath.Join(logsDir, "transcript_full.jsonl")
	completionPath := filepath.Join(brainDir, ".persona-turn-completion")
	steeredPath := filepath.Join(brainDir, ".persona-steered-inputs")
	workersPath := filepath.Join(dir, "workers.log")
	cancelPath := filepath.Join(dir, "cancel.log")
	initialSteps := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":"` + initialAT + `","content":"<USER_REQUEST>\nhi\n</USER_REQUEST>"}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","created_at":"` + initialAT + `","content":"Before compaction.","input_tokens":4000,"cache_read_tokens":246000,"output_tokens":100}`,
	}, "\n") + "\n"
	if err := os.WriteFile(transcriptPath, []byte(initialSteps), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(transcriptPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	metaJSON, err := json.Marshal(map[string]any{
		"conversations": map[string]any{
			rawID: map[string]any{
				"title":         "Compaction Completion Test",
				"workspace":     cwd,
				"last_modified": initialAT,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "conversation_metadata.json"), metaJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	runtimeURL := (&url.URL{Scheme: "file", Path: runtimeMod}).String()
	cwdURL := (&url.URL{Scheme: "file", Path: cwd}).String()
	fixtureScript := filepath.Join(dir, "fixture.mjs")
	scriptBody := `import { appendFileSync, existsSync } from 'node:fs'
import { join } from 'node:path'
import { createInterface } from 'node:readline'
import { DatabaseSync } from 'node:sqlite'

const mode = process.argv[2]
const agyDir = process.env.FIXTURE_AGY_DIR
const rawId = process.env.FIXTURE_RAW_ID
const transcriptPath = process.env.FIXTURE_TRANSCRIPT
const dbPath = join(agyDir, 'conversation_summaries.db')

if (mode === 'seed-db') {
  const db = new DatabaseSync(dbPath)
  db.exec('PRAGMA busy_timeout = 5000')
  db.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle NUMERIC, killed NUMERIC, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
  db.prepare('INSERT INTO conversation_summaries VALUES (?, ?, 0, 0, ?, ?, ?, ?)').run(
    rawId, 'CASCADE_RUN_STATUS_IDLE', 2, 'Compaction Completion Test', JSON.stringify([process.env.FIXTURE_CWD_URL]), process.env.FIXTURE_AT,
  )
  db.close()
  process.exit(0)
}

if (mode === 'runtime') {
  const { createAgyRuntime } = await import(process.env.FIXTURE_RUNTIME_URL)
  const runtime = createAgyRuntime({
    home: process.env.FIXTURE_HOME,
    agyDir,
    agyBin: process.env.FIXTURE_FAKE_BIN,
    socketPath: process.argv[3],
    exportPollMs: 20,
    quietSettleMs: 600_000,
    promptInactivityMs: 0,
    transient401RetryDelayMs: 20,
    retryMs: 50,
  })
  runtime.start()
  const shutdown = async () => {
    try { await runtime.stop() } catch {}
    process.exit(0)
  }
  process.on('SIGINT', shutdown)
  process.on('SIGTERM', shutdown)
} else if (process.argv.includes('models')) {
  console.log('fixture-model\tFixture Model')
} else if (process.argv.includes('acp')) {
  const send = (msg) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...msg }) + '\n')
  const step = (s) => appendFileSync(transcriptPath, JSON.stringify({ created_at: new Date().toISOString(), ...s }) + '\n')
  const onceFlag = (suffix, fn) => {
    const timer = setInterval(() => {
      if (!existsSync(transcriptPath + suffix)) return
      clearInterval(timer)
      fn()
    }, 15)
  }
  let promptIdx = 0
  let nextStep = 2
  let booted = false
  createInterface({ input: process.stdin }).on('line', (line) => {
    if (!line.trim()) return
    const msg = JSON.parse(line)
    if (msg.method === 'initialize') {
      return send({ id: msg.id, result: { protocolVersion: 1 } })
    }
    if (msg.method === 'session/cancel') {
      appendFileSync(process.env.FIXTURE_CANCEL_LOG, 'cancel\n')
      return
    }
    if (msg.method === 'session/load' || msg.method === 'session/resume') {
      if (!booted) {
        booted = true
        appendFileSync(process.env.FIXTURE_WORKERS_LOG, String(process.pid) + '\n')
      }
      return send({ id: msg.id, result: { currentModeId: 'bypassPermissions' } })
    }
    if (msg.method === 'session/prompt') {
      const idx = promptIdx++
      const text = (msg.params?.prompt || []).filter((b) => b.type === 'text').map((b) => b.text || '').join('\n').trim()
      if (text.startsWith('/compact')) {
        // Real agy often omits /compact USER_INPUT and holds Request #0 open after CHECKPOINT + tool work.
        onceFlag('.checkpoint', () => {
          step({ step_index: nextStep++, type: 'CHECKPOINT', source: 'SYSTEM', status: 'DONE', content: '# Resuming from compaction', input_tokens: 3000, cache_read_tokens: 2000, output_tokens: 500 })
          onceFlag('.work', () => {
            step({ step_index: nextStep++, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content: '', tool_calls: [{ name: 'run_command', args: { CommandLine: 'pwd' } }] })
            step({ step_index: nextStep++, type: 'GENERIC', source: 'MODEL', status: 'DONE', content: '/tmp/work' })
          })
          onceFlag('.release', () => send({ id: msg.id, result: { stopReason: 'end_turn' } }))
        })
        return
      }
      step({ step_index: nextStep++, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', content: '<USER_REQUEST>\n' + text + '\n</USER_REQUEST>' })
      const reply = 'Reply ' + idx + ': ' + text
      step({ step_index: nextStep++, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content: reply })
      if (idx === 1) {
        send({
          method: 'session/update',
          params: { sessionId: msg.params.sessionId, update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: reply } } },
        })
      }
      return send({ id: msg.id, result: { stopReason: 'end_turn' } })
    }
    send({ id: msg.id, result: {} })
  })
}
`
	if err := os.WriteFile(fixtureScript, []byte(scriptBody), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeBin := filepath.Join(dir, "fake-agy")
	fakeBinBody := "#!/bin/sh\nexec \"" + nodeBin + "\" \"" + fixtureScript + "\" \"$@\"\n"
	if err := os.WriteFile(fakeBin, []byte(fakeBinBody), 0o700); err != nil {
		t.Fatal(err)
	}

	baseEnv := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
		"FIXTURE_HOME=" + dir,
		"FIXTURE_AGY_DIR=" + agyDir,
		"FIXTURE_RAW_ID=" + rawID,
		"FIXTURE_TRANSCRIPT=" + transcriptPath,
		"FIXTURE_CWD_URL=" + cwdURL,
		"FIXTURE_AT=" + initialAT,
		"FIXTURE_RUNTIME_URL=" + runtimeURL,
		"FIXTURE_FAKE_BIN=" + fakeBin,
		"FIXTURE_WORKERS_LOG=" + workersPath,
		"FIXTURE_CANCEL_LOG=" + cancelPath,
	}

	seed := exec.CommandContext(t.Context(), nodeBin, fixtureScript, "seed-db")
	seed.Env = baseEnv
	if out, err := seed.CombinedOutput(); err != nil {
		t.Fatalf("seed conversation_summaries.db: %v\n%s", err, out)
	}

	host, err := node.New("test")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	device, manager := net.Pipe()
	peer := rpc.New("fixture-manager", manager)
	peer.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "state.load" {
			return map[string]any{"sessions": map[string]any{}}, nil
		}
		return struct{}{}, nil
	}
	cfg := node.DefaultLocalConfig()
	nodeDone := make(chan error, 1)
	go func() { nodeDone <- node.ServeStandalone(ctx, host, cfg, device, device) }()
	go func() { _ = peer.Serve(ctx, manager) }()
	t.Cleanup(func() {
		cancel()
		_ = manager.Close()
		_ = device.Close()
		shutdownTimer := time.NewTimer(5 * time.Second)
		defer shutdownTimer.Stop()
		select {
		case <-nodeDone:
		case <-shutdownTimer.C:
			t.Error("fixture Node did not stop")
		}
	})

	call := func(method string, params, out any) error {
		callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		return peer.Call(callCtx, method, params, out)
	}
	mustCall := func(method string, params, out any) {
		t.Helper()
		if err := call(method, params, out); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}

	waitUntil(t, 5*time.Second, "node RPC ready", func() bool { return call("node.info", struct{}{}, nil) == nil })
	mustCall("node.configure", map[string]any{
		"machine_id":          "server",
		"herdr_autostart":     false,
		"herdr_autoinstall":   false,
		"codex":               map[string]any{"discovery": false, "homes": []string{dir}},
		"agy_idle_compaction": assistantwire.AgyIdleCompaction{Enabled: true, IdleMinutes: 10, ContextTokens: 200_000, AssistantIdleMinutes: 10, AssistantContextTokens: 200_000},
	}, nil)
	mustCall("engine.use", map[string]any{"hosts": []string{}}, nil)

	var runtimeLog bytes.Buffer
	rtCmd := exec.Command(nodeBin, fixtureScript, "runtime", cfg.RuntimePath)
	rtCmd.Env = baseEnv
	rtCmd.Stdout = &runtimeLog
	rtCmd.Stderr = &runtimeLog
	if err := rtCmd.Start(); err != nil {
		t.Fatal(err)
	}
	rtDone := make(chan error, 1)
	go func() { rtDone <- rtCmd.Wait() }()
	t.Cleanup(func() {
		_ = rtCmd.Process.Signal(syscall.SIGINT)
		shutdownTimer := time.NewTimer(5 * time.Second)
		defer shutdownTimer.Stop()
		select {
		case <-rtDone:
		case <-shutdownTimer.C:
			_ = rtCmd.Process.Kill()
			<-rtDone
		}
		if t.Failed() {
			t.Logf("antigravity runtime log:\n%s", runtimeLog.String())
		}
	})

	rowOf := func() (proto.Session, bool) {
		var rows struct{ Sessions []proto.Session }
		if err := call("sessions.list", struct{}{}, &rows); err != nil {
			return proto.Session{}, false
		}
		for _, row := range rows.Sessions {
			if row.SessionID == sid {
				return row, true
			}
		}
		return proto.Session{}, false
	}
	readReceipt := func() string {
		b, err := os.ReadFile(completionPath)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	flag := func(suffix string) {
		t.Helper()
		if err := os.WriteFile(transcriptPath+suffix, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	waitUntil(t, 10*time.Second, "runtime registers 250k session", func() bool {
		row, ok := rowOf()
		return ok && row.Status == proto.StatusDone && row.ContextTokens == 250_000
	})

	// Trigger a non-standalone /compact through the real Node RPC path. The trailing instructions
	// keep the maintenance prompt held (upstream #32955 only cancels a bare standalone compaction),
	// so this exercises turn completion while the earlier request stays open.
	mustCall("session.send", map[string]any{
		"session_id":   sid,
		"text":         "/compact keep decisions",
		"origin_known": true,
	}, nil)

	// Wait until compaction enters running state and clears .persona-turn-completion on disk (1-byte newline).
	waitUntil(t, 10*time.Second, "compaction enters running state and clears .persona-turn-completion", func() bool {
		row, ok := rowOf()
		st, err := os.Stat(completionPath)
		return ok && row.Compaction != nil && row.Compaction.State == "running" &&
			err == nil && st.Size() <= 1 && readReceipt() == ""
	})

	flag(".checkpoint")
	waitUntil(t, 10*time.Second, "compaction settles at checkpoint", func() bool {
		row, ok := rowOf()
		return ok && row.Compaction == nil
	})
	flag(".work")

	// Send first user follow-up while /compact Request #0 stays open with zero running background tasks.
	mustCall("session.send", map[string]any{
		"session_id":    sid,
		"text":          "First follow-up",
		"client_msg_id": "go-msg-1",
		"origin_known":  true,
	}, nil)

	var lastRow proto.Session
	var lastReceiptLen int
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("lastRow=%+v lastReceiptLen=%d", lastRow, lastReceiptLen)
		}
	})
	waitUntil(t, 10*time.Second, "first follow-up settles to StatusDone with persisted receipt and post-checkpoint context_tokens", func() bool {
		row, ok := rowOf()
		receipt := readReceipt()
		lastRow, lastReceiptLen = row, len(receipt)
		return ok && row.Status == proto.StatusDone && row.LastText == "Reply 1: First follow-up" &&
			row.ContextTokens == 0 && len(receipt) > 64
	})
	firstReceipt := readReceipt()

	// Next normal message must open a fresh continuation turn without re-triggering compaction or queuing.
	var secondRes struct {
		Queued bool `json:"queued"`
	}
	mustCall("session.send", map[string]any{
		"session_id":    sid,
		"text":          "Second message",
		"client_msg_id": "go-msg-2",
		"origin_known":  true,
	}, &secondRes)
	if secondRes.Queued {
		t.Fatal("post-settlement follow-up unexpectedly returned queued=true")
	}

	waitUntil(t, 10*time.Second, "second message settles with a distinct persisted completion receipt", func() bool {
		row, ok := rowOf()
		receipt := readReceipt()
		return ok && row.Status == proto.StatusDone && row.LastText == "Reply 2: Second message" &&
			len(receipt) > 64 && receipt != firstReceipt
	})

	if rawSteered, err := os.ReadFile(steeredPath); err == nil {
		var entries []struct {
			Ordinal     int    `json:"ordinal"`
			ClientMsgID string `json:"clientMsgId"`
		}
		if err := json.Unmarshal(rawSteered, &entries); err != nil {
			t.Fatalf("decode %s: %v", steeredPath, err)
		}
		for _, entry := range entries {
			if entry.ClientMsgID == "go-msg-2" {
				t.Fatalf("post-settlement message go-msg-2 was recorded in .persona-steered-inputs: %s", rawSteered)
			}
		}
	}

	var page struct {
		Items []proto.Item `json:"items"`
	}
	mustCall("session.items", map[string]any{"session_id": sid, "limit": 50}, &page)
	var sawMsg2 bool
	var turnEnds int
	for _, it := range page.Items {
		if it.ClientMsgID == "go-msg-2" {
			sawMsg2 = true
			if it.Queued {
				t.Fatalf("post-settlement user item go-msg-2 must not be marked queued=true: %+v", it)
			}
		}
		if it.Kind == "turn_duration" && it.TurnDuration != nil && it.TurnDuration.Source == "agy_turn_end" {
			turnEnds++
		}
	}
	if !sawMsg2 {
		t.Fatalf("session.items missing go-msg-2: %+v", page.Items)
	}
	if turnEnds < 2 {
		t.Fatalf("expected at least 2 agy_turn_end boundaries, got %d", turnEnds)
	}

	flag(".release")
	waitUntil(t, 5*time.Second, "session stays healthy after held /compact releases", func() bool {
		row, ok := rowOf()
		return ok && row.Status == proto.StatusDone && row.TurnError == ""
	})
	if workers, err := os.ReadFile(workersPath); err != nil || strings.Count(strings.TrimSpace(string(workers)), "\n") != 0 {
		t.Fatalf("expected exactly 1 session ACP worker without recycling, got %q (err=%v)", workers, err)
	}
	if cancelLog, err := os.ReadFile(cancelPath); err == nil && len(bytes.TrimSpace(cancelLog)) > 0 {
		t.Fatalf("unexpected session/cancel during compaction turn completion: %q", cancelLog)
	}
}
