package commandgate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestToolSurfaceFileOverrideReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manager.json")
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(path+".pending", []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".pending", path); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"assistant":{"sota_tool_surface":true}}`)
	host := &fakeGateHost{file: path}
	notifications := 0
	comp := New(host, func() { notifications++ })
	ctx := context.Background()
	if !comp.Features().ToolSurfaceOn() {
		t.Fatal("compact override was not enabled")
	}
	write(`{"assistant":{"sota_tool_surface":"invalid"}}`)
	if comp.Sync(ctx, false) || !comp.Features().ToolSurfaceOn() {
		t.Fatal("an invalid config replaced the working override")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if comp.Sync(ctx, false) || !comp.Features().ToolSurfaceOn() {
		t.Fatal("a temporarily missing file removed the working override")
	}
	write(`{"assistant":{"sota_tool_surface":false}}`)
	if !comp.Sync(ctx, false) || notifications != 1 || host.invalidated != 0 {
		t.Fatalf("rollback notifications = %d, command-gate invalidations = %d", notifications, host.invalidated)
	}
	if got := comp.Features().ToolSurfaceMode(); got != assistantwire.ToolSurfaceLegacy {
		t.Fatalf("explicit rollback mode = %q", got)
	}
	write(`{"assistant":{}}`)
	if !comp.Sync(ctx, false) || comp.Features().ToolSurfaceMode() != "" || notifications != 2 {
		t.Fatal("omitting the file override did not return control to saved settings")
	}
}

func TestMainFeaturesHotReloadAndFailClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manager.json")
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(path+".pending", []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".pending", path); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"assistant":{"sota_tool_surface":true,"write_boundary":{"mode":"enforce","os_sandbox":true,"writable_roots":["~/notes"]}}}`)
	host := &fakeGateHost{file: path}
	notifications := 0
	comp := New(host, func() { notifications++ })
	ctx := context.Background()
	got := comp.Features()
	if got.Boundary().Mode != proto.AssistantWriteEnforce || !got.Boundary().OSSandbox {
		t.Fatalf("enabled config: %+v", got)
	}
	got.Boundary().WritableRoots[0] = "/other"
	if again := comp.Features().Boundary().WritableRoots[0]; again != "~/notes" {
		t.Fatal("a caller changed the cached config", again)
	}
	write(`{"assistant":{"sota_tool_surface":false,"write_boundary":{"mode":"unknown"}}}`)
	if comp.Sync(ctx, false) || comp.Features().Boundary().IsZero() || !comp.Features().ToolSurfaceOn() {
		t.Fatal("invalid config replaced the working features")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if comp.Sync(ctx, false) || comp.Features().Boundary().IsZero() {
		t.Fatal("a temporarily missing file disabled the active boundary")
	}
	write(`{"assistant":{"sota_tool_surface":true,"write_boundary":{"mode":"off"}}}`)
	if !comp.Sync(ctx, false) || host.invalidated != 1 || notifications != 0 || !comp.Features().ToolSurfaceOn() {
		t.Fatalf("boundary rollback invalidations = %d, compact notifications = %d", host.invalidated, notifications)
	}
	got = comp.Features()
	wire, err := json.Marshal(proto.AssistantLark{WriteBoundary: got.Boundary()})
	if err != nil || string(wire) != "{}" {
		t.Fatalf("off policy changed legacy wire bytes: %s, %v", wire, err)
	}
}
