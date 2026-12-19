package traex_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/integrations/codex-sdk-go/appserver"
	runtimesdk "github.com/nwverse/persona/integrations/runtime-sdk-go"

	"github.com/nwverse/persona/integrations/traex/internal/apprun"
	"github.com/nwverse/persona/integrations/traex/internal/driver"
)

// tinyPNG is a valid 1x1 PNG used by the image forwarding regression.
const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

type arkAuditRecord struct {
	Dir    string          `json:"dir"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (h *e2eHarness) arkAudit() []arkAuditRecord {
	raw, err := os.ReadFile(h.audit)
	if err != nil {
		return nil
	}
	var recs []arkAuditRecord
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec arkAuditRecord
		if json.Unmarshal([]byte(line), &rec) == nil {
			recs = append(recs, rec)
		}
	}
	return recs
}

func (h *e2eHarness) arkInParams(method string) []map[string]any {
	var out []map[string]any
	for _, rec := range h.arkAudit() {
		if rec.Dir != "in" || rec.Method != method {
			continue
		}
		var p map[string]any
		if len(rec.Params) > 0 && json.Unmarshal(rec.Params, &p) == nil {
			out = append(out, p)
		}
	}
	return out
}

func paramsContainingText(params []map[string]any, want string) map[string]any {
	for _, p := range params {
		raw, _ := json.Marshal(p["input"])
		if strings.Contains(string(raw), want) {
			return p
		}
	}
	return nil
}

func writeArkRollout(t *testing.T, home, id string, mod time.Time) {
	t.Helper()
	day := filepath.Join(home, "sessions", "2026", "12", "18")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"timestamp":"2026-12-18T09:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/work/ark"}}` + "\n"
	user := `{"timestamp":"2026-12-18T09:00:05Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"ark question ` + id + `"}]}}` + "\n"
	asst := `{"timestamp":"2026-12-18T09:00:06Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ark answer ` + id + `"}]}}` + "\n"
	path := filepath.Join(day, "rollout-2026-12-18T09-00-00-"+id+".jsonl")
	if err := os.WriteFile(path, []byte(meta+user+asst), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

// rebuildDriver starts a second driver over the same home/node, used by the
// restart-persistence regression.
func (h *e2eHarness) rebuildDriver(t *testing.T, mutate func(*driver.Config)) (*driver.Driver, context.CancelFunc) {
	t.Helper()
	cfg := driver.Config{
		SocketPath:   h.node.SocketPath,
		Home:         h.home,
		Bin:          h.exe,
		Version:      "e2e-test",
		CLIVersion:   "traex 0.215.0-fake",
		PollInterval: 40 * time.Millisecond,
		BaseRetry:    40 * time.Millisecond,
		MaxRetry:     200 * time.Millisecond,
		VersionProbe: func(context.Context) (string, error) { return "traex 0.215.0-fake", nil },
		NewAppServer: func(ctx context.Context, events appserver.EventHandler, approval appserver.ApprovalHandler) (*apprun.Server, error) {
			return apprun.Start(ctx, apprun.Config{
				Bin:          h.exe,
				Home:         h.home,
				StartTimeout: 10 * time.Second,
				Stderr:       io.Discard,
				Env: []string{
					fakeAppEnv + "=1",
					"TRAEX_FAKE_AUDIT=" + h.audit,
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
		t.Fatalf("rebuild driver.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := d.Start(ctx); err != nil {
		t.Fatalf("rebuild driver.Start: %v", err)
	}
	readyCtx, readyCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer readyCancel()
	if _, err := d.WaitReady(readyCtx); err != nil {
		t.Fatalf("rebuild driver not ready: %v", err)
	}
	return d, cancel
}

// TestW73bPlanPolicyModesImages covers P1-1, P2-4, P2-8 and the mapping part
// of P2-11 through the real runtime.sock + fake app-server.
func TestW73bPlanPolicyModesImages(t *testing.T) {
	h := newHarness(t, func(context.Context, string, *appserver.ApprovalRequest) (driver.ApprovalDecision, string, error) {
		return driver.DecisionAccept, "", nil
	})
	defer h.driver.Close()
	ctx := context.Background()

	// P1-1: plan mode must send readOnly sandbox on thread/start AND turn/start.
	if err := h.call(ctx, "session.start", map[string]any{
		"session_id":      "ark-plan-1",
		"cwd":             "/work/ark-plan",
		"prompt":          "plan readonly check",
		"permission_mode": "plan",
	}, nil); err != nil {
		t.Fatalf("plan start: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return len(h.arkInParams("thread/start")) > 0 && len(h.arkInParams("turn/start")) > 0
	}, "plan thread/start and turn/start audited")

	threadStarts := h.arkInParams("thread/start")
	var planThread map[string]any
	for _, p := range threadStarts {
		if p["cwd"] == "/work/ark-plan" {
			planThread = p
		}
	}
	if planThread == nil {
		t.Fatalf("no thread/start for plan cwd; audit=%s", mustAuditJSON(h))
	}
	if planThread["approvalPolicy"] != "never" {
		t.Fatalf("plan thread approvalPolicy = %v, want never", planThread["approvalPolicy"])
	}
	sb, ok := planThread["sandboxPolicy"].(map[string]any)
	if !ok || sb["type"] != "readOnly" {
		t.Fatalf("plan thread sandboxPolicy = %#v, want readOnly", planThread["sandboxPolicy"])
	}
	if net, _ := sb["networkAccess"].(bool); !net {
		t.Fatal("plan readOnly sandbox should allow networkAccess")
	}

	turnStarts := h.arkInParams("turn/start")
	planTurn := paramsContainingText(turnStarts, "plan readonly check")
	if planTurn == nil {
		t.Fatal("plan turn/start not audited with its input text")
	}
	if planTurn["approvalPolicy"] != "never" {
		t.Fatalf("plan turn approvalPolicy = %v, want never", planTurn["approvalPolicy"])
	}
	tsb, ok := planTurn["sandboxPolicy"].(map[string]any)
	if !ok || tsb["type"] != "readOnly" {
		t.Fatalf("plan turn sandboxPolicy = %#v, want readOnly", planTurn["sandboxPolicy"])
	}

	// P1-1 resume path: a resumed plan turn must still carry readOnly on
	// turn/start even though thread/start is not re-sent.
	resumePlanID := "aaaaaaaa-7777-4777-8777-aaaaaaaaaaaa"
	writeArkRollout(t, h.home, resumePlanID, time.Now().Add(-time.Hour))
	if err := h.call(ctx, "session.start", map[string]any{
		"session_id":      "ark-plan-resume",
		"resume":          resumePlanID,
		"prompt":          "resume plan readonly check",
		"permission_mode": "plan",
	}, nil); err != nil {
		t.Fatalf("plan resume start: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return paramsContainingText(h.arkInParams("turn/start"), "resume plan readonly check") != nil
	}, "resumed plan turn/start audited")
	resumeTurn := paramsContainingText(h.arkInParams("turn/start"), "resume plan readonly check")
	if resumeTurn["approvalPolicy"] != "never" {
		t.Fatalf("resume plan turn approval = %v want never", resumeTurn["approvalPolicy"])
	}
	rtsb, ok := resumeTurn["sandboxPolicy"].(map[string]any)
	if !ok || rtsb["type"] != "readOnly" {
		t.Fatalf("resume plan turn sandbox = %#v want readOnly", resumeTurn["sandboxPolicy"])
	}

	// P2-4: modes updates model/effort and forwards thread/settings/update;
	// switching to auto applies workspaceWrite/on-request to the next turn.
	var modesRes map[string]any
	if err := h.call(ctx, "session.modes", map[string]any{
		"session_id":      "ark-plan-1",
		"permission_mode": "auto",
		"model":           "gpt-5",
		"effort":          "high",
	}, &modesRes); err != nil {
		t.Fatalf("session.modes: %v", err)
	}
	if modesRes["permission_mode"] != "auto" {
		t.Fatalf("modes result = %v", modesRes)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, p := range h.arkInParams("thread/settings/update") {
			if p["model"] == "gpt-5" && p["effort"] == "high" {
				return true
			}
		}
		return false
	}, "thread/settings/update with model+effort")

	if err := h.call(ctx, "session.send", map[string]any{
		"session_id":    "ark-plan-1",
		"text":          "auto mode turn",
		"client_msg_id": "ark-msg-auto-1",
	}, nil); err != nil {
		t.Fatalf("send after modes: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return paramsContainingText(h.arkInParams("turn/start"), "auto mode turn") != nil
	}, "auto-mode turn/start audited")
	autoTurn := paramsContainingText(h.arkInParams("turn/start"), "auto mode turn")
	if autoTurn["approvalPolicy"] != "on-request" {
		t.Fatalf("auto turn approval = %v want on-request", autoTurn["approvalPolicy"])
	}
	asb, _ := autoTurn["sandboxPolicy"].(map[string]any)
	if asb["type"] != "workspaceWrite" {
		t.Fatalf("auto turn sandbox = %v want workspaceWrite", autoTurn["sandboxPolicy"])
	}

	// P2-8: image-only start materializes a private localImage input.
	if err := h.call(ctx, "session.start", map[string]any{
		"session_id": "ark-img-1",
		"cwd":        "/work/ark-img",
		"images": []map[string]any{{
			"mime": "image/png", "data": tinyPNG, "name": "shot.png",
		}},
	}, nil); err != nil {
		t.Fatalf("image start: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return paramsContainingImage(h.arkInParams("turn/start")) != nil
	}, "image turn/start with localImage")
	imgTurn := paramsContainingImage(h.arkInParams("turn/start"))
	input, _ := imgTurn["input"].([]any)
	var imagePath string
	for _, in := range input {
		block, _ := in.(map[string]any)
		if block["type"] == "localImage" {
			imagePath, _ = block["path"].(string)
		}
	}
	if imagePath == "" {
		t.Fatalf("no localImage path in input %#v", input)
	}
	info, err := os.Stat(imagePath)
	if err != nil {
		t.Fatalf("materialized image missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("image perm = %o want 0600", info.Mode().Perm())
	}

	// Image + text send carries both blocks.
	if err := h.call(ctx, "session.send", map[string]any{
		"session_id":    "ark-img-1",
		"text":          "describe this",
		"client_msg_id": "ark-msg-img-1",
		"images": []map[string]any{{
			"mime": "image/png", "data": tinyPNG,
		}},
	}, nil); err != nil {
		t.Fatalf("image send: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		p := paramsContainingText(h.arkInParams("turn/start"), "describe this")
		return p != nil && paramsHasLocalImage(p)
	}, "image+text turn carries both blocks")

	// P2-11: the node alias is the row id; the app-server thread id is mapped.
	var listResp struct {
		Sessions []runtimesdk.SessionRow `json:"sessions"`
	}
	if err := h.call(ctx, "session.list", map[string]any{}, &listResp); err != nil {
		t.Fatalf("session.list: %v", err)
	}
	var foundPlan bool
	for _, row := range listResp.Sessions {
		if row.SessionID == "ark-plan-1" {
			foundPlan = true
			if !row.StartedByPersona {
				t.Fatal("persona-started row must be started_by_persona=true")
			}
		}
		if strings.HasPrefix(row.SessionID, "thread-") {
			t.Fatalf("raw app-server thread id leaked as row id: %s", row.SessionID)
		}
	}
	if !foundPlan {
		t.Fatal("ark-plan-1 missing from session.list under its node id")
	}
}

func paramsContainingImage(params []map[string]any) map[string]any {
	for _, p := range params {
		if paramsHasLocalImage(p) {
			return p
		}
	}
	return nil
}

func paramsHasLocalImage(p map[string]any) bool {
	input, ok := p["input"].([]any)
	if !ok {
		return false
	}
	for _, in := range input {
		if block, ok := in.(map[string]any); ok && block["type"] == "localImage" {
			return true
		}
	}
	return false
}

func mustAuditJSON(h *e2eHarness) string {
	b, _ := json.Marshal(h.arkAudit())
	return string(b)
}

// TestW73bWatchPagingHistory covers P1-2, P2-5 and P2-6 over the wire.
func TestW73bWatchPagingHistory(t *testing.T) {
	h := newHarness(t, nil)
	defer h.driver.Close()
	ctx := context.Background()

	seedID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	writeRolloutSeed(t, h.home, seedID, false)

	// Additional fixed-time sessions for history ordering/cursor.
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	idA := "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"
	idB := "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb"
	idC := "cccccccc-3333-4333-8333-cccccccccccc"
	writeArkRollout(t, h.home, idA, base)
	writeArkRollout(t, h.home, idB, base.Add(time.Hour))
	writeArkRollout(t, h.home, idC, base.Add(2*time.Hour))

	// Let the watcher discover the seed before watch backfill.
	waitFor(t, 5*time.Second, func() bool {
		var resp itemsPageResp
		return h.call(ctx, "session.items", map[string]any{"session_id": seedID}, &resp) == nil && resp.ToSeq == 2
	}, "seed readable with to_seq=2")

	// P1-2: default backward window truthful flags.
	var page itemsPageResp
	if err := h.call(ctx, "session.items", map[string]any{"session_id": seedID}, &page); err != nil {
		t.Fatalf("items: %v", err)
	}
	if len(page.Items) != 2 || page.ToSeq != 2 || page.HasMore || page.MoreAfter {
		t.Fatalf("default page = %+v", page)
	}
	if page.History == "" {
		t.Fatal("history token required")
	}

	// after_seq catch-up.
	if err := h.call(ctx, "session.items", map[string]any{"session_id": seedID, "after_seq": 1}, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Seq != 2 || page.ToSeq != 2 || page.MoreAfter || page.HasMore || page.FromSeq != 1 {
		t.Fatalf("after page = %+v", page)
	}

	// before_seq reports the actual window end.
	if err := h.call(ctx, "session.items", map[string]any{"session_id": seedID, "before_seq": 2, "limit": 1}, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Seq != 1 || page.ToSeq != 1 || !page.MoreAfter {
		t.Fatalf("before page = %+v", page)
	}

	// Range uses the canonical "more" field and exact window.
	if err := h.call(ctx, "session.items", map[string]any{
		"session_id": seedID, "from_seq": 1, "through_seq": 2,
	}, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.More || page.ToSeq != 2 {
		t.Fatalf("range page = %+v", page)
	}

	// P2-5: watch with since_seq backfills as a session.items notification.
	if err := h.call(ctx, "session.watch", map[string]any{
		"session_id": seedID, "since_seq": 1,
	}, nil); err != nil {
		t.Fatalf("session.watch: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, ev := range h.node.EventsNamed("session.items") {
			var batch runtimesdk.SessionItemsEvent
			if json.Unmarshal(ev.Params, &batch) != nil || batch.SessionID != seedID {
				continue
			}
			for _, it := range batch.Items {
				if it.Seq == 2 && strings.Contains(it.Text, "seed answer") {
					return true
				}
			}
		}
		return false
	}, "watch since_seq backfill")

	// Idempotent re-watch and unwatch never return unsupported.
	if err := h.call(ctx, "session.watch", map[string]any{
		"session_id": seedID, "since_seq": 0,
	}, nil); err != nil {
		t.Fatalf("rewatch: %v", err)
	}
	if err := h.call(ctx, "session.unwatch", map[string]any{"session_id": seedID}, nil); err != nil {
		t.Fatalf("unwatch: %v", err)
	}
	if err := h.call(ctx, "session.unwatch", map[string]any{"session_id": seedID}, nil); err != nil {
		t.Fatalf("unwatch idempotent: %v", err)
	}

	// P2-6: history keyset pagination walks newest-first and terminates.
	since := base.Add(-time.Hour).Format(time.RFC3339Nano)
	until := base.Add(3 * time.Hour).Format(time.RFC3339Nano)
	var cursor string
	var collected []string
	for i := 0; i < 10; i++ {
		params := map[string]any{"since": since, "until": until, "limit": 1}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var hist historyWireResp
		if err := h.call(ctx, "sessions.history", params, &hist); err != nil {
			t.Fatalf("history page %d: %v", i, err)
		}
		if !hist.Complete {
			t.Fatal("history complete must be true")
		}
		for _, r := range hist.Rows {
			collected = append(collected, r.SessionID)
		}
		cursor = hist.NextCursor
		if cursor == "" {
			break
		}
	}
	positions := map[string]int{}
	for idx, id := range collected {
		if _, ok := positions[id]; !ok {
			positions[id] = idx
		}
	}
	if positions[idC] >= positions[idB] || positions[idB] >= positions[idA] {
		t.Fatalf("history order wrong: collected=%v positions=%v want %s before %s before %s", collected, positions, idC, idB, idA)
	}
}

type itemsPageResp struct {
	Items     []runtimesdk.SessionItem `json:"items"`
	ToSeq     int64                    `json:"to_seq"`
	FromSeq   int64                    `json:"from_seq"`
	HasMore   bool                     `json:"has_more"`
	MoreAfter bool                     `json:"more_after"`
	More      bool                     `json:"more"`
	History   string                   `json:"history"`
}

type historyWireResp struct {
	Rows       []runtimesdk.SessionRow `json:"rows"`
	NextCursor string                  `json:"next_cursor"`
	Complete   bool                    `json:"complete"`
}

// TestW73bStartedByPersonaRestart covers P2-7 (and durable P2-11 mapping).
func TestW73bStartedByPersonaRestart(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()

	restartID := "dddddddd-4444-4444-8444-dddddddddddd"
	writeArkRollout(t, h.home, restartID, time.Now().Add(-time.Hour))

	const nodeSID = "ark-restart-1"
	if err := h.call(ctx, "session.start", map[string]any{
		"session_id": nodeSID,
		"resume":     restartID,
		"prompt":     "resume persistence check",
	}, nil); err != nil {
		t.Fatalf("resume start: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return len(h.arkInParams("turn/start")) > 0
	}, "resume turn started")

	var listResp struct {
		Sessions []runtimesdk.SessionRow `json:"sessions"`
	}
	findRow := func() *runtimesdk.SessionRow {
		if err := h.call(ctx, "session.list", map[string]any{}, &listResp); err != nil {
			t.Fatalf("list: %v", err)
		}
		for i := range listResp.Sessions {
			if listResp.Sessions[i].SessionID == nodeSID {
				return &listResp.Sessions[i]
			}
		}
		return nil
	}
	row := findRow()
	if row == nil || !row.StartedByPersona {
		t.Fatalf("before restart row=%+v want owned node id", row)
	}

	// Restart the driver against the same home and node.
	if err := h.driver.Close(); err != nil {
		t.Fatal(err)
	}
	d2, cancel := h.rebuildDriver(t, nil)
	defer cancel()
	defer d2.Close()
	h.driver = d2

	waitFor(t, 5*time.Second, func() bool { return findRow() != nil }, "row reappears after restart")
	row = findRow()
	if row == nil {
		t.Fatal("owned session missing after restart")
	}
	if !row.StartedByPersona {
		t.Fatal("started_by_persona must survive a driver restart via persisted identity")
	}
	if row.SessionID != nodeSID {
		t.Fatalf("session id after restart = %q want %q", row.SessionID, nodeSID)
	}

	// A native rollout never bound by Persona stays unowned.
	nativeID := "eeeeeeee-5555-4555-8555-eeeeeeeeeeee"
	writeArkRollout(t, h.home, nativeID, time.Now().Add(-2*time.Hour))
	waitFor(t, 5*time.Second, func() bool {
		if err := h.call(ctx, "session.list", map[string]any{}, &listResp); err != nil {
			return false
		}
		for _, r := range listResp.Sessions {
			if r.SessionID == nativeID {
				return true
			}
		}
		return false
	}, "native rollout discovered")
	if err := h.call(ctx, "session.list", map[string]any{}, &listResp); err != nil {
		t.Fatal(err)
	}
	for _, r := range listResp.Sessions {
		if r.SessionID == nativeID && r.StartedByPersona {
			t.Fatal("native TRAE session must not be marked started_by_persona")
		}
	}
}

// TestW73bCrashRecovery covers P2-9: a dead app-server handle is detected and
// replaced on the next request.
func TestW73bCrashRecovery(t *testing.T) {
	h := newHarness(t, nil)
	defer h.driver.Close()
	ctx := context.Background()

	if err := h.call(ctx, "session.start", map[string]any{
		"session_id": "ark-crash-1",
		"cwd":        "/work/crash",
		"prompt":     "crash-now please",
	}, nil); err != nil {
		t.Fatalf("crash start should acknowledge before exit: %v", err)
	}
	oldPID := h.driver.AppPID()
	waitFor(t, 5*time.Second, h.driver.AppProcessExited, "fake app-server crashed")
	if oldPID == 0 {
		t.Fatal("app PID was never captured")
	}

	before := len(h.arkInParams("thread/start"))
	if err := h.call(ctx, "session.start", map[string]any{
		"session_id": "ark-recovered-1",
		"cwd":        "/work/recovered",
		"prompt":     "recovered after crash",
	}, nil); err != nil {
		t.Fatalf("start after crash must restart the app-server: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return len(h.arkInParams("thread/start")) > before
	}, "new app-server received thread/start after recovery")

	newPID := h.driver.AppPID()
	if newPID == 0 || newPID == oldPID {
		t.Fatalf("restarted app PID = %d (old %d), want a new live process", newPID, oldPID)
	}
	if h.driver.AppProcessExited() {
		t.Fatal("restarted app-server must be alive")
	}
}

// TestW73bInterruptSettled covers P2-10: settled only after turn/completed,
// and settled:false on a turn that never settles within the bound.
func TestW73bInterruptSettled(t *testing.T) {
	h := newHarnessWith(t, nil, func(cfg *driver.Config) {
		cfg.InterruptSettleTimeout = 800 * time.Millisecond
	})
	defer h.driver.Close()
	ctx := context.Background()

	// Settled:true path.
	if err := h.call(ctx, "session.start", map[string]any{
		"session_id": "ark-int-ok",
		"cwd":        "/work/int-ok",
		"prompt":     "long-run task please",
	}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, ev := range h.node.EventsNamed("session.delta") {
			var d runtimesdk.SessionDeltaEvent
			if json.Unmarshal(ev.Params, &d) == nil && d.SessionID == "ark-int-ok" && d.Text == "working…" {
				return true
			}
		}
		return false
	}, "long turn streaming")

	var settled map[string]any
	if err := h.call(ctx, "session.interrupt", map[string]any{"session_id": "ark-int-ok"}, &settled); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	if settled["settled"] != true {
		t.Fatalf("interrupt result = %v, want settled=true after turn/completed", settled)
	}

	// Settled:false path: fake ignores interrupt and never completes.
	if err := h.call(ctx, "session.start", map[string]any{
		"session_id": "ark-int-hang",
		"cwd":        "/work/int-hang",
		"prompt":     "no-settle task",
	}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, ev := range h.node.EventsNamed("session.delta") {
			var d runtimesdk.SessionDeltaEvent
			if json.Unmarshal(ev.Params, &d) == nil && d.SessionID == "ark-int-hang" && d.Text == "still running" {
				return true
			}
		}
		return false
	}, "hung turn streaming")

	start := time.Now()
	var hung map[string]any
	if err := h.call(ctx, "session.interrupt", map[string]any{"session_id": "ark-int-hang"}, &hung); err != nil {
		t.Fatalf("interrupt hung: %v", err)
	}
	if hung["settled"] != false {
		t.Fatalf("hung interrupt result = %v, want settled=false", hung)
	}
	if elapsed := time.Since(start); elapsed < 500*time.Millisecond {
		t.Fatalf("settled:false returned after %v; expected the bounded wait", elapsed)
	}
}

// TestW73bSequenceConvergence is the P1-3 regression: one rollout seeded
// before a live turn, then the same stable identities appended from disk.
// Live and disk must share one monotonic sequence space and never duplicate.
func TestW73bSequenceConvergence(t *testing.T) {
	h := newHarness(t, nil)
	defer h.driver.Close()
	ctx := context.Background()

	threadID := "ffffffff-6666-4666-8666-ffffffffffff"
	sid := "ark-seq-1"
	day := filepath.Join(h.home, "sessions", "2026", "12", "19")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(day, "rollout-2026-12-19T10-00-00-"+threadID+".jsonl")
	seed := `{"timestamp":"2026-12-19T10:00:00Z","type":"session_meta","payload":{"id":"` + threadID + `","cwd":"/work/seq"}}` + "\n" +
		`{"timestamp":"2026-12-19T10:00:01Z","type":"response_item","payload":{"type":"message","id":"disk-seed-1","role":"assistant","content":[{"type":"output_text","text":"disk seed line"}]}}` + "\n"
	if err := os.WriteFile(rollout, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := h.call(ctx, "session.start", map[string]any{
		"session_id": sid, "resume": threadID, "prompt": "converge please",
	}, nil); err != nil {
		t.Fatalf("resume start: %v", err)
	}

	// Capture the live item identity and its assigned sequence.
	var liveID string
	var liveSeq int64
	waitFor(t, 5*time.Second, func() bool {
		for _, ev := range h.node.EventsNamed("session.items") {
			var batch runtimesdk.SessionItemsEvent
			if json.Unmarshal(ev.Params, &batch) != nil || batch.SessionID != sid {
				continue
			}
			for _, it := range batch.Items {
				if strings.HasPrefix(it.ID, "item-") {
					liveID, liveSeq = it.ID, it.Seq
					return true
				}
			}
		}
		return false
	}, "live item pushed")
	turnID := strings.TrimPrefix(liveID, "item-")

	// Append the very same identities the live bridge claimed, plus one new
	// disk-only item. The watcher tails from the seeded byte cursor.
	appended := strings.Join([]string{
		`{"timestamp":"2026-12-19T10:01:00Z","type":"response_item","payload":{"type":"message","id":"` + liveID + `","role":"assistant","content":[{"type":"output_text","text":"live item also on disk"}]}}`,
		`{"timestamp":"2026-12-19T10:01:01Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"` + turnID + `","last_agent_message":"done"}}`,
		`{"timestamp":"2026-12-19T10:01:02Z","type":"response_item","payload":{"type":"message","id":"disk-tail-2","role":"assistant","content":[{"type":"output_text","text":"disk tail new line"}]}}`,
	}, "\n") + "\n"
	f, err := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(appended); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	var tailSeq int64
	waitFor(t, 5*time.Second, func() bool {
		for _, ev := range h.node.EventsNamed("session.items") {
			var batch runtimesdk.SessionItemsEvent
			if json.Unmarshal(ev.Params, &batch) != nil || batch.SessionID != sid {
				continue
			}
			for _, it := range batch.Items {
				if it.ID == "disk-tail-2" {
					tailSeq = it.Seq
					return true
				}
			}
		}
		return false
	}, "disk-tail new item pushed once")

	// Count push occurrences of each identity across the whole event log.
	countID := func(want string) int {
		n := 0
		for _, ev := range h.node.EventsNamed("session.items") {
			var batch runtimesdk.SessionItemsEvent
			if json.Unmarshal(ev.Params, &batch) != nil || batch.SessionID != sid {
				continue
			}
			for _, it := range batch.Items {
				if it.ID == want {
					n++
				}
			}
		}
		return n
	}
	if got := countID(liveID); got != 1 {
		t.Fatalf("live item %s pushed %d times, want exactly 1 (disk tail must dedupe)", liveID, got)
	}
	if got := countID("disk-tail-2"); got != 1 {
		t.Fatalf("disk-tail item pushed %d times, want exactly 1", got)
	}
	if tailSeq != liveSeq+2 {
		t.Fatalf("tail seq=%d, live seq=%d; expected live+2 (marker claims the intermediate seq)", tailSeq, liveSeq)
	}

	// The durable read path must number the same identities identically.
	var page itemsPageResp
	if err := h.call(ctx, "session.items", map[string]any{"session_id": sid}, &page); err != nil {
		t.Fatal(err)
	}
	byID := map[string]runtimesdk.SessionItem{}
	for _, it := range page.Items {
		byID[it.ID] = it
	}
	if byID[liveID].Seq != liveSeq {
		t.Fatalf("disk page seq for live id = %d, live push seq = %d (sequence authority diverged)", byID[liveID].Seq, liveSeq)
	}
	markerID := "turn:" + turnID
	if byID[markerID].Seq != liveSeq+1 {
		t.Fatalf("marker disk seq = %d want %d", byID[markerID].Seq, liveSeq+1)
	}
	if byID["disk-tail-2"].Seq != tailSeq {
		t.Fatalf("disk-tail disk seq = %d vs pushed seq %d", byID["disk-tail-2"].Seq, tailSeq)
	}
	if page.ToSeq != tailSeq {
		t.Fatalf("page to_seq = %d want %d", page.ToSeq, tailSeq)
	}
}

// ---------------------------------------------------------------------------
// Shared rollout builders for the Round-2 wire regressions.
// ---------------------------------------------------------------------------

func writeRound2Rollout(t *testing.T, home, id string, lines []string) string {
	t.Helper()
	day := filepath.Join(home, "sessions", "2026", "12", "19")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(day, "rollout-2026-12-19T11-00-00-"+id+".jsonl")
	var body strings.Builder
	for _, l := range lines {
		body.WriteString(l)
		body.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(body.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func r2Meta(id string) string {
	return `{"timestamp":"2026-12-19T11:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/work/r2"}}`
}

func r2Msg(id, role, text string) string {
	contentType := "input_text"
	if role == "assistant" {
		contentType = "output_text"
	}
	return `{"timestamp":"2026-12-19T11:00:01Z","type":"response_item","payload":{"type":"message","id":"` + id +
		`","role":"` + role + `","content":[{"type":"` + contentType + `","text":` + strconv.Quote(text) + `}]}}`
}

func r2AgentMessage(turnID, text string) string {
	return `{"timestamp":"2026-12-19T11:00:02Z","type":"event_msg","payload":{"type":"agent_message","turn_id":"` +
		turnID + `","message":` + strconv.Quote(text) + `}}`
}

func r2TaskComplete(turnID string) string {
	return `{"timestamp":"2026-12-19T11:00:03Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"` +
		turnID + `","last_agent_message":"gate answer"}}`
}

func pageItems2(t *testing.T, h *e2eHarness, sid string, params map[string]any) itemsPageResp {
	t.Helper()
	var page itemsPageResp
	if err := h.call(context.Background(), "session.items", params, &page); err != nil {
		t.Fatalf("session.items %v: %v", params, err)
	}
	return page
}

// pushedSeqByID scans the whole session.items event history for one session
// and returns the first seq each item id was pushed with.
func pushedSeqByID(h *e2eHarness, sid string) map[string]int64 {
	out := map[string]int64{}
	for _, ev := range h.node.EventsNamed("session.items") {
		var batch runtimesdk.SessionItemsEvent
		if json.Unmarshal(ev.Params, &batch) != nil || batch.SessionID != sid {
			continue
		}
		for _, it := range batch.Items {
			if _, seen := out[it.ID]; !seen {
				out[it.ID] = it.Seq
			}
		}
	}
	return out
}

// TestRound2P13DiskFirstSequenceOrdering is the deterministic P1-3 regression.
// A long poll interval keeps the periodic watcher out of the race; the fake
// app-server blocks inside the turn until the test has appended the user
// prompt to the rollout. The assistant live event must therefore reconcile the
// disk prefix first, so pushed and ReadPage sequences agree and stay ordered.
func TestRound2P13DiskFirstSequenceOrdering(t *testing.T) {
	h := newHarnessWith(t, nil, func(cfg *driver.Config) {
		cfg.PollInterval = 30 * time.Second
	})
	defer h.driver.Close()

	ctx := context.Background()
	threadID := "a1b2c3d4-0002-4002-8002-000000000002"
	sid := "ark-r2-p13"
	rollout := writeRound2Rollout(t, h.home, threadID, []string{r2Meta(threadID)})

	gatePrompt := "ark-gate-before-item round2 disk-first"
	if err := h.call(ctx, "session.start", map[string]any{
		"session_id": sid, "resume": threadID, "prompt": gatePrompt,
	}, nil); err != nil {
		t.Fatalf("gated start: %v", err)
	}

	waiting := filepath.Join(h.home, "ark-gate.waiting")
	ready := filepath.Join(h.home, "ark-gate.ready")
	defer os.Remove(ready)
	waitFor(t, 10*time.Second, func() bool {
		_, err := os.Stat(waiting)
		return err == nil
	}, "fake turn reached the ark gate")

	// The user prompt is durable on disk but has never been seen by the
	// periodic poller (30s interval) and no live user item exists yet.
	userLine := r2Msg("gate-user-1", "user", "the prompt the app wrote to disk")
	f, err := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(userLine + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ready, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Wait for the live assistant item to be pushed.
	var assistantID string
	waitFor(t, 10*time.Second, func() bool {
		for id := range pushedSeqByID(h, sid) {
			if strings.HasPrefix(id, "item-") {
				assistantID = id
				return true
			}
		}
		return false
	}, "gated assistant item pushed")
	turnID := strings.TrimPrefix(assistantID, "item-")

	pushed := pushedSeqByID(h, sid)
	userSeq, userPushed := pushed["gate-user-1"]
	assistantSeq := pushed[assistantID]
	if !userPushed {
		t.Fatalf("disk user predecessor was not pushed before the live item; pushed=%v", pushed)
	}
	if userSeq <= 0 || assistantSeq <= 0 {
		t.Fatalf("pushed seqs user=%d assistant=%d", userSeq, assistantSeq)
	}
	if userSeq >= assistantSeq {
		t.Fatalf("ordering inverted: user seq %d must be < assistant seq %d", userSeq, assistantSeq)
	}

	// Now make the durable transcript complete with the same assistant
	// identity and the turn marker, then read it back through session.items.
	assistantLine := r2Msg(assistantID, "assistant", "fake answer for: "+gatePrompt)
	tail := assistantLine + "\n" + r2TaskComplete(turnID) + "\n"
	f, err = os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(tail); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	page := pageItems2(t, h, sid, map[string]any{"session_id": sid})
	byID := map[string]runtimesdk.SessionItem{}
	var ordered []int64
	for _, it := range page.Items {
		byID[it.ID] = it
		ordered = append(ordered, it.Seq)
	}
	pageUser, okU := byID["gate-user-1"]
	pageAssistant, okA := byID[assistantID]
	if !okU || !okA {
		t.Fatalf("readback missing identities user=%v assistant=%v ids=%v", okU, okA, byID)
	}
	if pageUser.Seq != userSeq {
		t.Fatalf("user seq diverged: pushed %d vs ReadPage %d", userSeq, pageUser.Seq)
	}
	if pageAssistant.Seq != assistantSeq {
		t.Fatalf("assistant seq diverged: pushed %d vs ReadPage %d", assistantSeq, pageAssistant.Seq)
	}
	if pageUser.Seq >= pageAssistant.Seq {
		t.Fatalf("ReadPage ordering inverted: user %d assistant %d", pageUser.Seq, pageAssistant.Seq)
	}
	// The page must be strictly ascending.
	for i := 1; i < len(ordered); i++ {
		if ordered[i] <= ordered[i-1] {
			t.Fatalf("ReadPage seqs not strictly ascending at %d: %v", i, ordered)
		}
	}
}

// TestRound2P14ReadOnlyAliasAcrossTurns covers P1-4 over the real wire: a
// legacy readonly/read-only alias must normalize to plan and keep every later
// mode-less turn on the readOnly sandbox.
func TestRound2P14ReadOnlyAliasAcrossTurns(t *testing.T) {
	h := newHarness(t, nil)
	defer h.driver.Close()
	ctx := context.Background()
	sid := "ark-r2-p14"

	if err := h.call(ctx, "session.start", map[string]any{
		"session_id":      sid,
		"cwd":             "/work/r2-mode",
		"prompt":          "readonly alias first turn",
		"permission_mode": "readonly",
	}, nil); err != nil {
		t.Fatalf("readonly start: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return paramsContainingText(h.arkInParams("turn/start"), "readonly alias first turn") != nil
	}, "first alias turn audited")
	first := paramsContainingText(h.arkInParams("turn/start"), "readonly alias first turn")
	assertReadOnlyTurn(t, first, "readonly alias first turn")

	// A mode-less follow-up must inherit the persisted canonical plan mode.
	if err := h.call(ctx, "session.send", map[string]any{
		"session_id":    sid,
		"text":          "mode-less second turn",
		"client_msg_id": "r2-msg-p14-2",
	}, nil); err != nil {
		t.Fatalf("mode-less send: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return paramsContainingText(h.arkInParams("turn/start"), "mode-less second turn") != nil
	}, "mode-less turn audited")
	second := paramsContainingText(h.arkInParams("turn/start"), "mode-less second turn")
	assertReadOnlyTurn(t, second, "mode-less second turn")

	// session.modes accepting the kebab alias must persist plan too.
	var modesRes map[string]any
	if err := h.call(ctx, "session.modes", map[string]any{
		"session_id":      sid,
		"permission_mode": "read-only",
	}, &modesRes); err != nil {
		t.Fatalf("session.modes read-only: %v", err)
	}
	if modesRes["permission_mode"] != "plan" {
		t.Fatalf("modes result permission_mode=%v want plan", modesRes["permission_mode"])
	}
	if err := h.call(ctx, "session.send", map[string]any{
		"session_id":    sid,
		"text":          "after modes alias third turn",
		"client_msg_id": "r2-msg-p14-3",
	}, nil); err != nil {
		t.Fatalf("third send: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return paramsContainingText(h.arkInParams("turn/start"), "after modes alias third turn") != nil
	}, "post-modes turn audited")
	third := paramsContainingText(h.arkInParams("turn/start"), "after modes alias third turn")
	assertReadOnlyTurn(t, third, "after modes alias third turn")
}

func assertReadOnlyTurn(t *testing.T, p map[string]any, label string) {
	t.Helper()
	if p == nil {
		t.Fatalf("%s: turn/start params missing", label)
	}
	if p["approvalPolicy"] != "never" {
		t.Fatalf("%s: approvalPolicy=%v want never", label, p["approvalPolicy"])
	}
	sb, ok := p["sandboxPolicy"].(map[string]any)
	if !ok || sb["type"] != "readOnly" {
		t.Fatalf("%s: sandboxPolicy=%#v want readOnly", label, p["sandboxPolicy"])
	}
}

// TestRound2PagingWireContract covers P1-1 (out-of-range/inverted anchors) and
// P1-2 (explicit after_seq:0 is the oldest page) through session.items.
func TestRound2PagingWireContract(t *testing.T) {
	h := newHarness(t, nil)
	defer h.driver.Close()

	const id = "c3d4e5f6-0003-4003-8003-000000000003"
	lines := []string{r2Meta(id)}
	for i := 1; i <= 600; i++ {
		role := "user"
		if i%2 == 0 {
			role = "assistant"
		}
		lines = append(lines, r2Msg("p"+strconv.Itoa(i), role, "paging item "+strconv.Itoa(i)))
	}
	writeRound2Rollout(t, h.home, id, lines)

	// P1-2: explicit after_seq:0 returns the oldest 500 and echoes from_seq 0.
	first := pageItems2(t, h, id, map[string]any{
		"session_id": id, "after_seq": 0, "limit": 500,
	})
	if len(first.Items) != 500 {
		t.Fatalf("after=0 page len=%d want 500", len(first.Items))
	}
	if first.Items[0].Seq != 1 || first.Items[499].Seq != 500 {
		t.Fatalf("after=0 window=%d..%d want 1..500", first.Items[0].Seq, first.Items[499].Seq)
	}
	if !first.MoreAfter {
		t.Fatal("after=0 with 600 items must report more_after=true")
	}
	if first.ToSeq != 500 || first.FromSeq != 0 {
		t.Fatalf("after=0 cursors to=%d from=%d want 500/0", first.ToSeq, first.FromSeq)
	}

	// P1-1 canonical pastTip shape (from=tip+3, through=tip+6) anchors empty
	// page at the dense tip 600 with from_seq==to_seq==600 and more=false.
	past := pageItems2(t, h, id, map[string]any{
		"session_id": id, "from_seq": 608, "through_seq": 610,
	})
	if len(past.Items) != 0 {
		t.Fatalf("past-tip range returned %d items want 0", len(past.Items))
	}
	if past.More {
		t.Fatal("past-tip range must have more=false")
	}
	if past.FromSeq != 600 || past.ToSeq != 600 {
		t.Fatalf("past-tip anchor=(%d,%d) want (600,600)", past.FromSeq, past.ToSeq)
	}

	// An inverted span anchors at its through bound and never panics.
	inverted := pageItems2(t, h, id, map[string]any{
		"session_id": id, "from_seq": 500, "through_seq": 10,
	})
	if len(inverted.Items) != 0 || inverted.More {
		t.Fatalf("inverted span items=%d more=%v want empty/false", len(inverted.Items), inverted.More)
	}
	if inverted.FromSeq != 10 || inverted.ToSeq != 10 {
		t.Fatalf("inverted anchor=(%d,%d) want (10,10)", inverted.FromSeq, inverted.ToSeq)
	}

	// A normal range still slices the inclusive window with truthful cursors.
	mid := pageItems2(t, h, id, map[string]any{
		"session_id": id, "from_seq": 10, "through_seq": 20,
	})
	if len(mid.Items) != 11 {
		t.Fatalf("range 10..20 len=%d want 11", len(mid.Items))
	}
	if mid.ToSeq != 20 {
		t.Fatalf("range to_seq=%d want 20", mid.ToSeq)
	}
}

// TestRound2AutoPromptTurnsWire covers P2-5 through the turns heuristic: an
// automatic extension event must not start a turn window.
func TestRound2AutoPromptTurnsWire(t *testing.T) {
	h := newHarness(t, nil)
	defer h.driver.Close()

	const id = "d4e5f6a7-0004-4004-8004-000000000004"
	autoMarker := "This is an event reported by an extension, not a message from the user."
	lines := []string{
		r2Meta(id),
		r2Msg("t1u", "user", "real question one"),
		r2Msg("t1a", "assistant", "answer one"),
		r2Msg("t2u", "user", "real question two"),
		r2Msg("t2a", "assistant", "answer two"),
		r2Msg("auto1", "user", autoMarker),
		r2Msg("auto1a", "assistant", "extension auto reply"),
	}
	writeRound2Rollout(t, h.home, id, lines)

	page := pageItems2(t, h, id, map[string]any{
		"session_id": id, "turns": 1,
	})
	if len(page.Items) == 0 {
		t.Fatal("turns=1 returned no items")
	}
	firstText := page.Items[0].Text
	if firstText != "real question two" {
		t.Fatalf("turns=1 window starts at %q; automatic marker must not be a turn boundary", firstText)
	}
	foundReal := false
	for _, it := range page.Items {
		if it.ID == "t2u" {
			foundReal = true
		}
	}
	if !foundReal {
		t.Fatal("turns=1 window must include the last real user turn")
	}
}

// TestRound2LegacyAgentRepliesWire covers P2-7: two id-less agent_message
// records with identical text at different positions get distinct, stable
// identities and sequences through the durable read path.
func TestRound2LegacyAgentRepliesWire(t *testing.T) {
	h := newHarness(t, nil)
	defer h.driver.Close()

	const id = "e5f6a7b8-0005-4005-8005-000000000005"
	lines := []string{
		r2Meta(id),
		r2AgentMessage("turn-one", "done"),
		r2AgentMessage("turn-two", "done"),
	}
	writeRound2Rollout(t, h.home, id, lines)

	page := pageItems2(t, h, id, map[string]any{"session_id": id})
	var replies []runtimesdk.SessionItem
	for _, it := range page.Items {
		if it.Role == "assistant" && it.Text == "done" {
			replies = append(replies, it)
		}
	}
	if len(replies) != 2 {
		t.Fatalf("identical legacy replies = %d want 2 (collapsed by fingerprint)", len(replies))
	}
	if replies[0].ID == "" || replies[1].ID == "" || replies[0].ID == replies[1].ID {
		t.Fatalf("legacy reply identities must be non-empty and distinct: %q %q",
			replies[0].ID, replies[1].ID)
	}
	if replies[0].Seq != 1 || replies[1].Seq != 2 {
		t.Fatalf("legacy reply seqs = %d,%d want 1,2", replies[0].Seq, replies[1].Seq)
	}

	// A second read is stable (same position identities, same token generation
	// for an unchanged file).
	again := pageItems2(t, h, id, map[string]any{"session_id": id})
	for i, it := range again.Items {
		if it.ID != page.Items[i].ID || it.Seq != page.Items[i].Seq {
			t.Fatalf("re-read changed identity at %d: %+v vs %+v", i, it, page.Items[i])
		}
	}
}

// TestRound2HistoryTokenRewriteWire covers P2-6 over session.items: pure appends
// keep the history token, a same-path rewrite changes it.
func TestRound2HistoryTokenRewriteWire(t *testing.T) {
	h := newHarness(t, nil)
	defer h.driver.Close()

	const id = "f6a7b8c9-0006-4006-8006-000000000006"
	path := writeRound2Rollout(t, h.home, id, []string{
		r2Meta(id),
		r2Msg("h1", "user", "history question"),
	})

	first := pageItems2(t, h, id, map[string]any{"session_id": id})
	if first.History == "" {
		t.Fatal("history token missing")
	}

	// Pure append: token stable.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(r2Msg("h2", "assistant", "history answer") + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	appended := pageItems2(t, h, id, map[string]any{"session_id": id})
	if appended.History != first.History {
		t.Fatalf("append changed history token %q -> %q", first.History, appended.History)
	}

	// Same-path rewrite with changed content: token must change even though
	// the record count is unchanged.
	rewritten := []string{
		r2Meta(id),
		r2Msg("h1", "user", "history question REWRITTEN WITH DIFFERENT CONTENT"),
	}
	writeRound2Rollout(t, h.home, id, rewritten)
	rewrittenPage := pageItems2(t, h, id, map[string]any{"session_id": id})
	if rewrittenPage.History == appended.History {
		t.Fatalf("rewrite kept history token %q", appended.History)
	}
}
