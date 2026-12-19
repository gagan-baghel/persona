//go:build !windows && (!assistant_shard || assistant_conversation)

package assistant

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAntigravityHeldPromptDeliversRelayAndSupervision(t *testing.T) {
	// Run the real Node in a process with its own environment and sockets.
	const fixture = "AGY_QUEUE_FIXTURE_DIR"
	if dir := os.Getenv(fixture); dir != "" {
		testAntigravityHeldPromptDelivery(t, dir)
		return
	}
	js, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the Antigravity runtime")
	}
	js, err = filepath.Abs(js)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "agy-relay-") // Keep the Unix socket path short.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.v")
	child.Env = []string{fixture + "=" + dir, "AGY_QUEUE_FIXTURE_NODE=" + js, "PATH=/usr/bin:/bin"}
	output, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("Antigravity delivery fixture: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}

func testAntigravityHeldPromptDelivery(t *testing.T, dir string) {
	const (
		id       = "agy-11111111-2222-4333-8444-555555555555"
		sender   = "agy-11111111-2222-4333-8444-666666666666"
		ordinary = "Ordinary relay behind the held prompt"
		evidence = "Fixture completion evidence"
		reply    = "The foreground checks finished."
	)
	t.Setenv("PERSONA_HOME", dir)
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(dir, "herdr.sock"))
	fixture, err := filepath.Abs("testdata/agy-held-prompt.mjs")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGY_QUEUE_FIXTURE_SCRIPT", fixture)
	write := func(path, value string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(value), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("fixture-agy", "#!/bin/sh\nexec \"$AGY_QUEUE_FIXTURE_NODE\" \"$AGY_QUEUE_FIXTURE_SCRIPT\" \"$@\"\n", 0o700)
	if err := os.Mkdir(filepath.Join(dir, "sender"), 0o700); err != nil {
		t.Fatal(err)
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
	var received sync.Map // relay text -> time the Node read the whole request from the pipe
	peer.LineWritten = func(line []byte) {
		var call struct {
			Method string
			Params struct {
				Text string
			}
		}
		if json.Unmarshal(line, &call) == nil && call.Method == DeviceAssistantSend {
			for _, message := range []string{ordinary, evidence} {
				if strings.Contains(call.Params.Text, message) {
					received.LoadOrStore(message, time.Now())
				}
			}
		}
	}
	cfg := node.DefaultLocalConfig()
	nodeDone := make(chan error, 1)
	go func() { nodeDone <- node.ServeStandalone(ctx, host, cfg, device, device) }()
	go func() { _ = peer.Serve(ctx, manager) }()
	t.Cleanup(func() {
		cancel()
		_ = manager.Close()
		_ = device.Close()
		select {
		case <-nodeDone:
		case <-time.After(3 * time.Second):
			t.Error("fixture Node did not stop")
		}
	})
	call := func(method string, params, out any) error {
		callCtx, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		return peer.Call(callCtx, method, params, out)
	}
	mustCall := func(method string, params, out any) {
		t.Helper()
		if err := call(method, params, out); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	waitFor(t, "node RPC", func() bool { return call("node.info", struct{}{}, nil) == nil })
	mustCall("node.configure", map[string]any{
		"machine_id": "server", "herdr_autostart": false, "herdr_autoinstall": false,
		"codex": map[string]any{"discovery": false, "homes": []string{dir}},
	}, nil)
	mustCall("engine.use", map[string]any{"hosts": []string{}}, nil)
	mustCall(DeviceSessionsList, struct{}{}, nil)

	trace := filepath.Join(dir, "runtime.log")
	log, err := os.Create(trace)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	runtime := exec.Command(os.Getenv("AGY_QUEUE_FIXTURE_NODE"), fixture, "runtime", cfg.RuntimePath)
	runtime.Stdout, runtime.Stderr = log, log
	if err := runtime.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = runtime.Process.Signal(os.Interrupt)
		_ = runtime.Wait()
		if t.Failed() {
			bytes, _ := os.ReadFile(trace)
			t.Logf("runtime fixture:\n%s", bytes)
		}
	})
	waitFor(t, "Antigravity runtime registers with the Node", func() bool {
		var rows struct{ Launchers []proto.Launcher }
		_ = call("launchers.list", struct{}{}, &rows)
		for _, launcher := range rows.Launchers {
			if launcher.Name == "fixture-agy" && launcher.Assistant {
				return true
			}
		}
		return false
	})
	sessions := func() []proto.Session {
		var rows struct{ Sessions []proto.Session }
		mustCall(DeviceSessionsList, struct{}{}, &rows)
		for i := range rows.Sessions {
			rows.Sessions[i].MachineID = "server"
		}
		return rows.Sessions
	}
	main := func(rows []proto.Session) proto.Session {
		for _, row := range rows {
			if row.SessionID == id {
				return row
			}
		}
		return proto.Session{}
	}

	times := superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	s, f := newQuietServiceTimed(t, newCASTestStore(), times)
	t.Cleanup(func() { stopRelayTimer(s, id) })
	setSettings(t, s, func(settings *Settings) { settings.Main = id })
	start := func(want, message, cwd string) {
		t.Helper()
		params := map[string]any{"launcher": "fixture-agy", "text": message, "model": "fixture-model", "cwd": cwd, "is_main": want == id}
		if err := s.putSupervisionInstructions(ctx, "server", want, params); err != nil {
			t.Fatal(err)
		}
		var out struct {
			SessionID string `json:"session_id"`
		}
		mustCall(DeviceAssistantSend, params, &out)
		if out.SessionID != want {
			t.Fatalf("started %q, want %q", out.SessionID, want)
		}
	}
	start(sender, "Verify the checks in the other conversation", filepath.Join(dir, "sender"))
	start(id, "Start background checks", "")
	waitFor(t, "Node projects the held prompt as Working", func() bool {
		rows := sessions()
		f.setSessions("server", rows...)
		return main(rows).Status == proto.StatusWorking
	})
	for _, method := range []string{DeviceAssistantSend, DeviceSessionItems} {
		f.answerNodeLoopback(method, func(_ string, params json.RawMessage) (any, error) {
			var out json.RawMessage
			err := call(method, params, &out)
			return out, err
		})
	}

	relay := relayMsg{From: sender, Tool: "conversation_send", FromTitle: "Checks", Text: ordinary, At: time.Now()}
	s.queueRelay(id, relay)
	task, err := s.createTodo(ctx, "Fixture task", "Complete the checks", id, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.superviseTodo(ctx, task.ID, id, []string{"Complete"}, 0); err != nil {
		t.Fatal(err)
	}
	report := superviseSignal{Todo: task.ID, Kind: sigReport, Report: upReportDone, Key: "done", Detail: evidence, At: time.Now()}
	s.updateSupervisePending(func(pending map[string]superviseSignal) { pending[report.id()] = report })
	if !s.deliverDigest(ctx, s.settings(ctx), id, []superviseSignal{report}, "", time.Now(), time.Time{}) {
		t.Fatal("supervision digest was not accepted into the queue")
	}
	if got := s.queuedFor(id); got != 2 {
		t.Fatalf("queued messages while Working = %d, want 2", got)
	}

	native := filepath.Join(dir, "export", "brain", strings.TrimPrefix(id, "agy-"), ".system_generated")
	read := func(path string) string {
		bytes, _ := os.ReadFile(path)
		return string(bytes)
	}
	healthy := filepath.Join(native, "tasks", "task-2.log")
	waitFor(t, "the healthy background task starts", func() bool { return read(healthy) != "" })
	write("release", "", 0o600)
	var released time.Time
	waitFor(t, "Node projects the exported reply with the first ACP request still open", func() bool {
		if row := main(sessions()); row.Status != proto.StatusDone || row.LastText != reply {
			return false
		}
		released = time.Now()
		return true
	})
	waitFor(t, "Assistant retires both confirmed deliveries", func() bool {
		rows := sessions()
		f.setSessions("server", rows...)
		s.drainRelays("server", rows)
		return s.queuedFor(id) == 0
	})
	before := len(read(healthy))
	var transcript struct{ Items []proto.Item }
	mustCall(DeviceSessionItems, map[string]any{"session_id": id}, &transcript)
	userInputs := 0
	for _, item := range transcript.Items {
		if item.Role == "user" && item.Kind == proto.KindText {
			userInputs++
		}
	}
	if userInputs != 3 {
		t.Fatalf("durable user inputs = %d, want 3", userInputs)
	}
	reached := make(map[string]bool)
	for _, line := range strings.Split(read(filepath.Join(native, "logs", "transcript_full.jsonl")), "\n") {
		if line == "" {
			continue
		}
		var step struct {
			Content string
			Type    string
			At      time.Time `json:"created_at"`
		}
		if err := json.Unmarshal([]byte(line), &step); err != nil {
			t.Fatal(err)
		}
		if step.Content == reply {
			reached[reply] = true
			t.Logf("final export to observed foreground release: %s", released.Sub(step.At))
		}
		for _, delivery := range []struct {
			text   string
			queued time.Time
		}{{ordinary, relay.At}, {evidence, report.At}} {
			if step.Type == "USER_INPUT" && strings.Contains(step.Content, delivery.text) {
				at, ok := received.LoadAndDelete(delivery.text)
				if !ok {
					t.Fatalf("missing Node receipt for %q", delivery.text)
				}
				reached[delivery.text] = true
				nodeAt := at.(time.Time)
				t.Logf("%s: queue to Node receipt %s, Node receipt to native input %s",
					delivery.text, nodeAt.Sub(delivery.queued), step.At.Sub(nodeAt))
			}
		}
	}
	for _, message := range []string{reply, ordinary, evidence} {
		if !reached[message] {
			t.Fatalf("missing native receipt for %q", message)
		}
	}
	if workers := read(filepath.Join(dir, "workers-"+id)); strings.Count(workers, "\n") != 1 || read(filepath.Join(dir, "cancel")) != "" {
		t.Fatal("delivery recycled or cancelled the original ACP worker")
	}
	waitFor(t, "healthy background work advances after both deliveries", func() bool { return len(read(healthy)) > before })
	if stat, err := os.Stat(filepath.Join(native, "tasks", "task-4140.log")); err != nil || stat.Size() != 0 {
		t.Fatalf("silent shell log = %v (%v), want a zero-byte log", stat, err)
	}
}
