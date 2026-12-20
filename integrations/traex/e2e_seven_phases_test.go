package traex_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/integrations/codex-sdk-go/appserver"
	runtimesdk "github.com/nwverse/persona/integrations/runtime-sdk-go"

	"github.com/nwverse/persona/integrations/traex/internal/apprun"
	"github.com/nwverse/persona/integrations/traex/internal/driver"
	"github.com/nwverse/persona/integrations/traex/internal/fakenode"
)

// e2eHarness bundles one isolated home, fake node and driver.
type e2eHarness struct {
	t      *testing.T
	root   string
	home   string
	audit  string
	node   *fakenode.Node
	driver *driver.Driver
	exe    string
}

func newHarness(t *testing.T, approver driver.Approver) *e2eHarness {
	t.Helper()
	return newHarnessWith(t, approver, nil)
}

// newHarnessWith builds a harness and applies an optional config mutation
// (used by regression tests that need shorter timeouts or extra knobs).
func newHarnessWith(t *testing.T, approver driver.Approver, mutate func(*driver.Config)) *e2eHarness {
	t.Helper()
	// Keep the unix socket path well under the 108-byte limit.
	root := filepath.Join("/tmp", fmt.Sprintf("txe2e-%d", time.Now().UnixNano()%1_000_000_000))
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	home := filepath.Join(root, "trae-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	audit := filepath.Join(root, "fake-audit.jsonl")
	exe := fakeAppBinary(t)

	node := fakenode.Start(t, fakenode.Options{Dir: root})

	h := &e2eHarness{t: t, root: root, home: home, audit: audit, node: node, exe: exe}

	cfg := driver.Config{
		SocketPath:   node.SocketPath,
		Home:         home,
		Bin:          exe,
		Version:      "e2e-test",
		CLIVersion:   "traex 0.215.0-fake",
		Approver:     approver,
		PollInterval: 40 * time.Millisecond,
		BaseRetry:    40 * time.Millisecond,
		MaxRetry:     200 * time.Millisecond,
		VersionProbe: func(context.Context) (string, error) { return "traex 0.215.0-fake", nil },
		NewAppServer: func(ctx context.Context, events appserver.EventHandler, approval appserver.ApprovalHandler) (*apprun.Server, error) {
			return apprun.Start(ctx, apprun.Config{
				Bin:          exe,
				Home:         home,
				StartTimeout: 10 * time.Second,
				Stderr:       io.Discard,
				Env: []string{
					fakeAppEnv + "=1",
					"TRAEX_FAKE_AUDIT=" + audit,
				},
				NewClient: func(tr appserver.Transport) *appserver.Client {
					return appserver.NewClient(tr,
						appserver.WithEventHandler(events),
						appserver.WithApprovalHandler(approval))
				},
			})
		},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	d, err := driver.New(cfg)
	if err != nil {
		t.Fatalf("driver.New: %v", err)
	}
	h.driver = d
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := d.Start(ctx); err != nil {
		t.Fatalf("driver.Start: %v", err)
	}
	readyCtx, readyCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer readyCancel()
	if _, err := d.WaitReady(readyCtx); err != nil {
		t.Fatalf("driver not ready: %v", err)
	}
	return h
}

func (h *e2eHarness) call(ctx context.Context, method string, params any, out any) error {
	h.t.Helper()
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return h.node.Call(cctx, method, params, out)
}

// auditMethods returns the ordered method names the fake app-server received.
func (h *e2eHarness) auditMethods() []string {
	raw, err := os.ReadFile(h.audit)
	if err != nil {
		return nil
	}
	var methods []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec struct {
			Dir    string `json:"dir"`
			Method string `json:"method"`
		}
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Dir == "in" && rec.Method != "" {
			methods = append(methods, rec.Method)
		}
	}
	return methods
}

func (h *e2eHarness) auditAnswers() []map[string]any {
	raw, err := os.ReadFile(h.audit)
	if err != nil {
		return nil
	}
	var answers []map[string]any
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["dir"] == "answer" {
			answers = append(answers, rec)
		}
	}
	return answers
}

func TestSevenPhaseClosedLoop(t *testing.T) {
	// Phase 6's approver is controlled per subtest via SetApprover; start with
	// an accepting default so phases 4/5 do not need approvals.
	h := newHarness(t, func(context.Context, string, *appserver.ApprovalRequest) (driver.ApprovalDecision, string, error) {
		return driver.DecisionAccept, "", nil
	})
	defer h.driver.Close()

	ctx := context.Background()

	// ---- Phase 1: hello + driver_spi negotiation + descriptor query ----
	t.Run("1_hello_and_descriptor", func(t *testing.T) {
		if h.node.HelloCount() < 1 {
			t.Fatalf("hello count = %d", h.node.HelloCount())
		}
		var hello runtimesdk.HelloRequest
		if err := json.Unmarshal(h.node.HelloParams(0), &hello); err != nil {
			t.Fatal(err)
		}
		if hello.Runtime != "traex" || hello.Agent != "traex" {
			t.Fatalf("runtime/agent = %q/%q", hello.Runtime, hello.Agent)
		}
		if !hello.Caps.DriverSPI {
			t.Fatal("hello caps.driver_spi must be true")
		}
		if hello.Driver == nil || hello.Driver.Family != runtimesdk.DriverFamilyTraex {
			t.Fatalf("hello driver descriptor = %+v", hello.Driver)
		}
		// The hello driver descriptor carries the closed-enum launch mechanism
		// "app-server", matching the spawned `traex app-server --stdio`
		// transport. Assert it both through the typed decode and the raw wire
		// JSON so a regression that collapses the enum to "" is caught.
		if hello.Driver.Protocol != runtimesdk.DriverProtocolAppServer {
			t.Fatalf("typed hello protocol = %q, want app-server", hello.Driver.Protocol)
		}
		var rawHello map[string]json.RawMessage
		if err := json.Unmarshal(h.node.HelloParams(0), &rawHello); err != nil {
			t.Fatal(err)
		}
		var rawDriver struct {
			Protocol string `json:"protocol"`
		}
		if err := json.Unmarshal(rawHello["driver"], &rawDriver); err != nil {
			t.Fatal(err)
		}
		if rawDriver.Protocol != "app-server" {
			t.Fatalf("raw hello protocol = %q, want app-server", rawDriver.Protocol)
		}

		var descRes runtimesdk.DriverDescriptorResult
		if err := h.call(ctx, "driver.descriptor", map[string]any{}, &descRes); err != nil {
			t.Fatalf("driver.descriptor: %v", err)
		}
		if descRes.Descriptor.DisplayName != "TRAE CLI" {
			t.Fatalf("display = %q", descRes.Descriptor.DisplayName)
		}
		if descRes.Descriptor.Family != runtimesdk.DriverFamilyTraex {
			t.Fatalf("family = %q", descRes.Descriptor.Family)
		}
	})

	// ---- Phase 2: runtime PublishDescriptor -> changed event + new query ----
	t.Run("2_descriptor_changed", func(t *testing.T) {
		if _, err := h.driver.PublishDescriptor(ctx, "traex 9.9.9-hot"); err != nil {
			t.Fatalf("PublishDescriptor: %v", err)
		}
		evCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		ev, err := h.node.WaitForEvent(evCtx, "driver.descriptor.changed")
		if err != nil {
			t.Fatalf("wait changed event: %v", err)
		}
		var changed runtimesdk.DriverDescriptorChangedEvent
		if err := json.Unmarshal(ev.Params, &changed); err != nil {
			t.Fatal(err)
		}
		if changed.Descriptor.Package == nil || changed.Descriptor.Package.Version != "traex 9.9.9-hot" {
			t.Fatalf("changed descriptor package = %+v", changed.Descriptor.Package)
		}
		var descRes runtimesdk.DriverDescriptorResult
		if err := h.call(ctx, "driver.descriptor", map[string]any{}, &descRes); err != nil {
			t.Fatal(err)
		}
		if descRes.Descriptor.Package == nil || descRes.Descriptor.Package.Version != "traex 9.9.9-hot" {
			t.Fatalf("queried descriptor version = %+v", descRes.Descriptor.Package)
		}
	})

	// ---- Phase 3: existing rollout + history discovery, read, half-line tail ----
	seedID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	writeRolloutSeed(t, h.home, seedID, true)

	t.Run("3_discovery_history_and_incremental", func(t *testing.T) {
		// The seed is written file by file (rollout, index, then owner lock)
		// while the 40ms watcher can emit an intermediate snapshot that already
		// contains the session but still reports an unconverged title/status.
		// EventsNamed replays the whole history, so wait for the stable
		// projection instead of failing on the first transient row.
		var lastStatus, lastTitle, lastCWD string
		sawSession, sawWorking := false, false
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			for _, ev := range h.node.EventsNamed("runtime.sessions") {
				var snap runtimesdk.SessionsEvent
				if json.Unmarshal(ev.Params, &snap) != nil {
					continue
				}
				for _, row := range snap.Sessions {
					if row.SessionID != seedID {
						continue
					}
					sawSession = true
					lastStatus, lastTitle, lastCWD = row.Status, row.Title, row.CWD
					if row.Status == "working" {
						sawWorking = true
					}
				}
			}
			if sawWorking {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !sawSession {
			t.Fatal("seeded session never appeared in runtime.sessions")
		}
		if lastTitle != "Seed conversation" {
			t.Fatalf("title = %q", lastTitle)
		}
		if lastCWD != "/work/seed" {
			t.Fatalf("cwd = %q", lastCWD)
		}
		if !sawWorking {
			t.Fatalf("alive owner should eventually mark working, last status %q", lastStatus)
		}

		// session.list explicit method.
		var listResp struct {
			Sessions []runtimesdk.SessionRow `json:"sessions"`
		}
		if err := h.call(ctx, "session.list", map[string]any{}, &listResp); err != nil {
			t.Fatalf("session.list: %v", err)
		}
		if len(listResp.Sessions) == 0 {
			t.Fatal("session.list returned no rows")
		}

		// session.read returns the transcript items.
		var readResp struct {
			Items []runtimesdk.SessionItem `json:"items"`
		}
		if err := h.call(ctx, "session.read", map[string]any{"session_id": seedID}, &readResp); err != nil {
			t.Fatalf("session.read: %v", err)
		}
		if len(readResp.Items) < 2 {
			t.Fatalf("read items = %d, want >=2", len(readResp.Items))
		}

		// sessions.history window includes the seed.
		var histResp struct {
			Rows []json.RawMessage `json:"rows"`
		}
		since := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339Nano)
		until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
		if err := h.call(ctx, "sessions.history", map[string]any{"since": since, "until": until, "limit": 50}, &histResp); err != nil {
			t.Fatalf("sessions.history: %v", err)
		}
		if len(histResp.Rows) == 0 {
			t.Fatal("history window returned no rows")
		}

		// The singular session.history alias named by the slice shares the
		// same read-only history handler.
		var aliasResp struct {
			Rows []json.RawMessage `json:"rows"`
		}
		if err := h.call(ctx, "session.history", map[string]any{"since": since, "until": until, "limit": 50}, &aliasResp); err != nil {
			t.Fatalf("session.history alias: %v", err)
		}
		if len(aliasResp.Rows) == 0 {
			t.Fatal("session.history alias returned no rows")
		}

		// Half-written line must not be pushed; completing it must tail-push.
		half := `{"timestamp":"2026-12-18T10:00:00Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"incremental `
		appendRaw(t, h.home, seedID, half, false)
		time.Sleep(250 * time.Millisecond)
		// No item containing the half fragment yet.
		for _, ev := range h.node.EventsNamed("session.items") {
			var batch runtimesdk.SessionItemsEvent
			if json.Unmarshal(ev.Params, &batch) == nil {
				for _, it := range batch.Items {
					if strings.Contains(it.Text, "incremental") {
						t.Fatal("half-written line was pushed before newline")
					}
				}
			}
		}
		appendRaw(t, h.home, seedID, `done"}]}}`, true)

		waitFor(t, 5*time.Second, func() bool {
			for _, ev := range h.node.EventsNamed("session.items") {
				var batch runtimesdk.SessionItemsEvent
				if json.Unmarshal(ev.Params, &batch) != nil {
					continue
				}
				for _, it := range batch.Items {
					if strings.Contains(it.Text, "incremental done") {
						return true
					}
				}
			}
			return false
		}, "completed incremental rollout line pushed")
	})

	// ---- Phase 4: new Start + first message -> thread/start + turn/start + deltas ----
	newSID := "new-session-0001"
	t.Run("4_start_and_stream", func(t *testing.T) {
		var startRes struct {
			Session runtimesdk.SessionRow `json:"session"`
		}
		err := h.call(ctx, "session.start", map[string]any{
			"session_id": newSID,
			"cwd":        "/work/new",
			"prompt":     "hello phase four",
			"model":      "gpt-5",
		}, &startRes)
		if err != nil {
			t.Fatalf("session.start: %v", err)
		}
		if startRes.Session.SessionID != newSID {
			t.Fatalf("start sid = %q", startRes.Session.SessionID)
		}

		waitFor(t, 5*time.Second, func() bool {
			ms := h.auditMethods()
			return contains(ms, "thread/start") && contains(ms, "turn/start")
		}, "fake app received thread/start and turn/start")

		// Streaming delta events reach the node.
		waitFor(t, 5*time.Second, func() bool {
			for _, ev := range h.node.EventsNamed("session.delta") {
				var d runtimesdk.SessionDeltaEvent
				if json.Unmarshal(ev.Params, &d) == nil && d.SessionID == newSID && strings.Contains(d.Text, "fake answer") {
					return true
				}
			}
			return false
		}, "streaming delta for new session")

		// Turn completion boundary (empty delta) was pushed.
		waitFor(t, 5*time.Second, func() bool {
			for _, ev := range h.node.EventsNamed("session.delta") {
				var d runtimesdk.SessionDeltaEvent
				if json.Unmarshal(ev.Params, &d) == nil && d.SessionID == newSID && d.Text == "" {
					return true
				}
			}
			return false
		}, "empty delta stream-end boundary")
	})

	// ---- Phase 5: continuous Send + Interrupt -> turn/interrupt ----
	interruptSID := "interrupt-session-0002"
	t.Run("5_send_and_interrupt", func(t *testing.T) {
		var startRes struct {
			Session runtimesdk.SessionRow `json:"session"`
		}
		if err := h.call(ctx, "session.start", map[string]any{
			"session_id": interruptSID,
			"cwd":        "/work/int",
			"prompt":     "long-run task please",
		}, &startRes); err != nil {
			t.Fatalf("start long-run: %v", err)
		}
		waitFor(t, 5*time.Second, func() bool {
			for _, ev := range h.node.EventsNamed("session.delta") {
				var d runtimesdk.SessionDeltaEvent
				if json.Unmarshal(ev.Params, &d) == nil && d.SessionID == interruptSID && d.Text == "working…" {
					return true
				}
			}
			return false
		}, "long turn started streaming")

		// A follow-up Send is accepted on the active session.
		var sendRes runtimesdk.SendResult
		if err := h.call(ctx, "session.send", map[string]any{
			"session_id":    interruptSID,
			"text":          "second message",
			"client_msg_id": "msg-2",
		}, &sendRes); err != nil {
			t.Fatalf("session.send: %v", err)
		}
		if !sendRes.OK {
			t.Fatalf("send result = %+v", sendRes)
		}

		var interruptRes struct {
			OK      bool `json:"ok"`
			Settled bool `json:"settled"`
		}
		if err := h.call(ctx, "session.interrupt", map[string]any{
			"session_id": interruptSID,
		}, &interruptRes); err != nil {
			t.Fatalf("session.interrupt: %v", err)
		}
		if !interruptRes.OK || !interruptRes.Settled {
			t.Fatalf("interrupt result = %+v, want ok and settled after turn/completed", interruptRes)
		}
		waitFor(t, 5*time.Second, func() bool {
			return contains(h.auditMethods(), "turn/interrupt")
		}, "turn/interrupt reached fake app-server")
	})

	// ---- Phase 6: approval Accept/Decline round trips + fail-closed ----
	t.Run("6_approvals_explicit_and_fail_closed", func(t *testing.T) {
		acceptSID := "approval-accept-0003"
		var acceptCh = make(chan driver.ApprovalDecision, 1)
		h.driver.SetApprover(func(_ context.Context, _ string, _ *appserver.ApprovalRequest) (driver.ApprovalDecision, string, error) {
			select {
			case d := <-acceptCh:
				return d, "", nil
			default:
				return driver.DecisionAccept, "", nil
			}
		})
		acceptCh <- driver.DecisionAccept

		if err := h.call(ctx, "session.start", map[string]any{
			"session_id": acceptSID, "cwd": "/work/ap", "prompt": "approval-please",
		}, nil); err != nil {
			t.Fatalf("approval start: %v", err)
		}
		waitFor(t, 5*time.Second, func() bool {
			for _, a := range h.auditAnswers() {
				if res, ok := a["result"].(map[string]any); ok {
					if dec, _ := res["decision"].(string); dec == "accept" {
						return true
					}
				}
			}
			return false
		}, "explicit accept decision returned to fake")

		declineSID := "approval-decline-0004"
		h.driver.SetApprover(func(context.Context, string, *appserver.ApprovalRequest) (driver.ApprovalDecision, string, error) {
			return driver.DecisionDecline, "not allowed by test", nil
		})
		if err := h.call(ctx, "session.start", map[string]any{
			"session_id": declineSID, "cwd": "/work/ap", "prompt": "approval-please",
		}, nil); err != nil {
			t.Fatalf("decline start: %v", err)
		}
		waitFor(t, 5*time.Second, func() bool {
			var declines int
			for _, a := range h.auditAnswers() {
				if res, ok := a["result"].(map[string]any); ok {
					if dec, _ := res["decision"].(string); dec == "decline" {
						declines++
					}
				}
			}
			return declines >= 1
		}, "explicit decline decision returned to fake")

		// No approver configured: fail closed with a JSON-RPC error answer.
		failSID := "approval-failclosed-0005"
		h.driver.SetApprover(nil)
		if err := h.call(ctx, "session.start", map[string]any{
			"session_id": failSID, "cwd": "/work/ap", "prompt": "approval-please",
		}, nil); err != nil {
			t.Fatalf("failclosed start: %v", err)
		}
		waitFor(t, 5*time.Second, func() bool {
			for _, a := range h.auditAnswers() {
				if e, ok := a["error"].(map[string]any); ok && e != nil {
					return true
				}
			}
			return false
		}, "missing approver produced an error (fail closed, never auto-allow)")
	})

	// ---- Phase 7: node disconnect -> reconnect + rehello + recovery; Close leaks ----
	t.Run("7_reconnect_and_clean_shutdown", func(t *testing.T) {
		before := h.node.HelloCount()
		snapshotsBefore := len(h.node.EventsNamed("runtime.sessions"))
		h.node.DropActive()
		waitFor(t, 5*time.Second, func() bool { return h.node.HelloCount() > before }, "reconnect hello")
		if err := h.node.WaitForConnection(context.Background()); err != nil {
			t.Fatalf("reconnect: %v", err)
		}
		// Reconnected hello must carry the descriptor again.
		waitFor(t, 3*time.Second, func() bool { return h.node.HelloCount() >= before+1 }, "second hello")

		// Session recovery: a NEW runtime.sessions snapshot after reconnect
		// must contain the seeded session (not merely a pre-drop event).
		waitFor(t, 5*time.Second, func() bool {
			events := h.node.EventsNamed("runtime.sessions")
			for _, ev := range events[snapshotsBefore:] {
				var snap runtimesdk.SessionsEvent
				if json.Unmarshal(ev.Params, &snap) != nil {
					continue
				}
				for _, row := range snap.Sessions {
					if row.SessionID == seedID {
						return true
					}
				}
			}
			return false
		}, "session snapshot recovered after reconnect")

		// The app-server subprocess was started during phase 4. Capture its PID
		// and assert Close reaps it and all driver goroutines stop.
		pid := h.driver.AppPID()
		if pid == 0 {
			t.Fatal("app-server was never started")
		}
		if err := h.driver.Close(); err != nil {
			t.Fatalf("driver.Close: %v", err)
		}
		if err := h.driver.Wait(5 * time.Second); err != nil {
			t.Fatalf("driver goroutines leaked: %v", err)
		}
		waitFor(t, 5*time.Second, func() bool {
			return processGone(pid)
		}, "fake app-server subprocess exited after Close")
	})
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
