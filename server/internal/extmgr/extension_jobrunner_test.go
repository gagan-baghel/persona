package extmgr

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	contract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/extmgr/jobrunner"
)

// TestHelperJobRunnerProcess is invoked as a subprocess by
// TestManagerJobRunnerWakesIdleHubOnCallProcess to exercise a real idle
// host.Proc on_call extension without touching TestMain.
func TestHelperJobRunnerProcess(t *testing.T) {
	if os.Getenv("PERSONA_JOBRUNNER_HELPER") != "1" {
		return
	}
	logPath := os.Getenv("PERSONA_JOBRUNNER_LOG")
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{
		ID:      os.Getenv("PERSONA_JOBRUNNER_ID"),
		Version: "1.0.0",
		Namespaces: map[string]pserve.Handler{
			"storage": func(_ context.Context, method string, params json.RawMessage) (any, error) {
				if method != "queue.dispatch" {
					return nil, pserve.UnknownMethod(method)
				}
				if logPath != "" {
					f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
					if err == nil {
						_, _ = f.Write(append(append([]byte{}, params...), '\n'))
						_ = f.Close()
					}
				}
				return map[string]string{"action": "ack"}, nil
			},
		},
	})
	os.Exit(0)
}

func TestManagerJobRunnerDefaultOffAndHubOnCallGate(t *testing.T) {
	h, base := extensionTestHub(t)
	if h.jobRunner == nil || h.jobRunner.Enabled() {
		t.Fatalf("Manager.New jobRunner must start non-nil and disabled by default")
	}

	at := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	manifest := `{"manifest_version":1,"id":"hub-worker","name":"Hub worker","version":"1.0.0","engines":{"extension_protocol":1},"activation_events":["on_call"],"runtime":{"mode":"process","rpc":"stdio","command":"worker"},"permissions":{"storage":{"keys":["queue/jobs"],"queues":true}},"contributes":{"ui":[{"id":"status","title":"Status","placement":"extension_page"}]}}`
	row := extension.Record{
		ID:          "hub-worker",
		Source:      extension.SourceInstalled,
		Version:     "1.0.0",
		Manifest:    json.RawMessage(manifest),
		Enabled:     true,
		InstalledAt: at,
		UpdatedAt:   at,
		Granted: extension.Permissions{
			Storage: &extension.StoragePermission{Keys: []string{"queue/jobs"}, Queues: true},
		},
	}
	pkgDir := filepath.Join(h.extensions.root, "installed", "hub-worker", "1.0.0")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "worker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := base.PutExtension(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	if err := h.extensions.reg.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if p := h.extensions.reg.SnapshotExact("hub-worker"); p == nil || p.Problem != "" || p.Manifest == nil {
		t.Fatalf("loaded hub-worker snapshot = %+v", p)
	}

	target := hubJobDispatchTarget{h: h}
	// No runtime proc attached yet (e.g. machine-only extension) -> not hub on_call.
	if target.IsHubOnCall("hub-worker", "queue/jobs") {
		t.Fatal("extension without hub proc must not pass IsHubOnCall")
	}

	// Non-on_call proc (startup only) -> rejected in V1.
	startupProc := host.Start(t.Context(), host.Spec{ID: "hub-worker", Name: "hub-worker", RPC: true, Startup: false, OnCall: false})
	t.Cleanup(startupProc.Stop)
	h.extensions.mu.Lock()
	h.extensions.byID["hub-worker"] = &hubExtension{id: "hub-worker", proc: startupProc}
	h.extensions.mu.Unlock()
	if target.IsHubOnCall("hub-worker", "queue/jobs") {
		t.Fatal("non-on_call proc must not pass IsHubOnCall")
	}

	// Attached remote proc -> rejected in V1.
	attachedProc := host.Start(t.Context(), host.Spec{ID: "hub-worker", Name: "hub-worker", RPC: true, OnCall: true, Attached: true})
	t.Cleanup(attachedProc.Stop)
	h.extensions.mu.Lock()
	h.extensions.byID["hub-worker"] = &hubExtension{id: "hub-worker", proc: attachedProc}
	h.extensions.mu.Unlock()
	if target.IsHubOnCall("hub-worker", "queue/jobs") {
		t.Fatal("attached remote proc must not pass IsHubOnCall")
	}

	// Hub on_call proc -> eligible for granted queue, denied for ungranted queue, denied for mesh member.
	onCallProc := host.Start(t.Context(), host.Spec{ID: "hub-worker", Name: "hub-worker", RPC: true, OnCall: true})
	t.Cleanup(onCallProc.Stop)
	h.extensions.mu.Lock()
	h.extensions.byID["hub-worker"] = &hubExtension{id: "hub-worker", proc: onCallProc}
	h.extensions.mu.Unlock()
	if !target.IsHubOnCall("hub-worker", "queue/jobs") {
		t.Fatal("eligible hub on_call proc rejected")
	}
	if target.IsHubOnCall("hub-worker", "queue/other") {
		t.Fatal("ungranted queue key accepted")
	}
	h.isMemberNow.Store(true)
	if target.IsHubOnCall("hub-worker", "queue/jobs") {
		t.Fatal("mesh member accepted hub job dispatch")
	}
	h.isMemberNow.Store(false)
}

func TestManagerJobRunnerWakesIdleHubOnCallProcess(t *testing.T) {
	h, base := extensionTestHub(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := t.TempDir() + "/dispatched.jsonl"

	t0 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	now := t0
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	manifest := `{"manifest_version":1,"id":"hub-oncall","name":"Hub on_call","version":"1.0.0","engines":{"extension_protocol":1},"activation_events":["on_call"],"runtime":{"mode":"process","rpc":"stdio","command":"helper"},"permissions":{"storage":{"keys":["queue/work","queue/pull"],"queues":true}},"contributes":{"ui":[{"id":"status","title":"Status","placement":"extension_page"}]}}`
	row := extension.Record{
		ID:          "hub-oncall",
		Source:      extension.SourceInstalled,
		Version:     "1.0.0",
		Manifest:    json.RawMessage(manifest),
		Enabled:     true,
		InstalledAt: t0,
		UpdatedAt:   t0,
		Granted: extension.Permissions{
			Storage: &extension.StoragePermission{Keys: []string{"queue/work", "queue/pull"}, Queues: true},
		},
	}
	pkgDir := filepath.Join(h.extensions.root, "installed", "hub-oncall", "1.0.0")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "helper"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := base.PutExtension(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	if err := h.extensions.reg.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if p := h.extensions.reg.SnapshotExact("hub-oncall"); p == nil || p.Problem != "" || p.Manifest == nil {
		t.Fatalf("loaded hub-oncall snapshot = %+v", p)
	}

	proc := host.Start(t.Context(), host.Spec{
		ID:      "hub-oncall",
		Name:    "hub-oncall",
		Command: self,
		Args:    []string{"-test.run=^TestHelperJobRunnerProcess$"},
		Env: []string{
			"PERSONA_JOBRUNNER_HELPER=1",
			"PERSONA_JOBRUNNER_ID=hub-oncall",
			"PERSONA_JOBRUNNER_LOG=" + logPath,
		},
		RPC:    true,
		OnCall: true,
		Idle:   time.Minute,
		Init: func(context.Context) (extension.InitializeParams, error) {
			return extension.InitializeParams{
				Extension: extension.ExtensionInfo{ID: "hub-oncall", Version: "1.0.0"},
			}, nil
		},
	})
	t.Cleanup(proc.Stop)

	h.extensions.mu.Lock()
	h.extensions.byID["hub-oncall"] = &hubExtension{id: "hub-oncall", proc: proc}
	h.extensions.mu.Unlock()

	if state, _ := proc.Status(); state != host.StateStopped {
		t.Fatalf("idle on_call proc initial state = %q, want stopped", state)
	}

	store := jobrunner.NewStateStore()
	h.jobRunner = h.newJobRunnerWith(store, jobrunner.WithClock(clock), jobrunner.WithOwner("mgr-real"))
	h.jobRunnerSetEnabled(true)
	if _, err := h.jobRunnerEnableExtension("hub-oncall"); err != nil {
		t.Fatalf("jobRunnerEnableExtension() error = %v", err)
	}
	decl, err := jobrunner.NewQueueDeclaration(contract.ModuleExtensionID("hub-oncall"), "queue/work", true, 30, 1, jobrunner.TargetHubOnCall)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.jobRunnerDeclareQueue(decl); err != nil {
		t.Fatal(err)
	}

	dueAt := t0.Add(10 * time.Second)
	workID, err := store.Enqueue(t.Context(), "hub-oncall", "queue/work", "wake-1", []byte("wakeup-body"), dueAt.UnixMilli(), t0)
	if err != nil {
		t.Fatal(err)
	}
	pullID, err := store.Enqueue(t.Context(), "hub-oncall", "queue/pull", "pull-1", []byte("pull-body"), t0.UnixMilli(), t0)
	if err != nil {
		t.Fatal(err)
	}

	// Before dueAt: undeclared queue/pull is untouched, idle on_call proc remains stopped.
	if n, err := h.jobRunner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("pre-due RunOnce() = (%d, %v), want (0, nil)", n, err)
	}
	if state, _ := proc.Status(); state != host.StateStopped {
		t.Fatalf("proc started early: state=%q, want stopped", state)
	}

	// At dueAt: jobRunner wakes the idle on_call host.Proc and delivers queue/work only.
	advance(10 * time.Second)
	if n, err := h.jobRunner.RunOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("due RunOnce() = (%d, %v), want (1, nil)", n, err)
	}
	if !proc.Ready() {
		t.Fatal("idle on_call proc must be ready after due dispatch woke it")
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read helper dispatch log: %v", err)
	}
	var got storageQueueDispatchParams
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal logged dispatch params: %v (%s)", err, raw)
	}
	decoded, err := base64.StdEncoding.DecodeString(got.Job.Data)
	if err != nil || got.Queue != "queue/work" || got.Job.ID != workID || string(decoded) != "wakeup-body" {
		t.Fatalf("helper received %+v (data=%q, err=%v), want queue/work id=%q wakeup-body", got, decoded, err, workID)
	}

	if view, ok := store.InspectJob("hub-oncall", "queue/work", workID, clock()); !ok || view.State != "completed" {
		t.Fatalf("work job after real dispatch = (%+v, %v), want completed", view, ok)
	}
	if view, ok := store.InspectJob("hub-oncall", "queue/pull", pullID, clock()); !ok || view.State != "pending" {
		t.Fatalf("undeclared pull job was mutated: (%+v, %v), want pending", view, ok)
	}

	// Disable immediately fences any further due dispatch.
	h.jobRunnerDisableExtension("hub-oncall")
	fencedID, err := store.Enqueue(t.Context(), "hub-oncall", "queue/work", "wake-2", []byte("blocked"), clock().UnixMilli(), clock())
	if err != nil {
		t.Fatal(err)
	}
	if n, err := h.jobRunner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("post-disable RunOnce() = (%d, %v), want (0, nil)", n, err)
	}
	if view, ok := store.InspectJob("hub-oncall", "queue/work", fencedID, clock()); !ok || view.State != "pending" {
		t.Fatalf("fenced job = (%+v, %v), want pending", view, ok)
	}
}
