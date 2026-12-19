package proto_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestExecutionSpecInheritsEmptyDimensions(t *testing.T) {
	top := proto.ExecutionSpec{Model: " m1 "}.Trimmed()
	got := top.Inherit(proto.ExecutionSpec{Runtime: "codex", Channel: "gw", Model: "m0", Effort: "high"})
	if want := (proto.ExecutionSpec{Runtime: "codex", Channel: "gw", Model: "m1", Effort: "high"}); got != want {
		t.Fatalf("inherit = %+v, want %+v", got, want)
	}
	if !(proto.ExecutionSpec{}).IsZero() || top.IsZero() {
		t.Fatal("IsZero")
	}
	if r, ok := proto.NativeChannelRuntime(proto.NativeChannel("agy")); !ok || r != "agy" {
		t.Fatalf("native channel round trip: %q %v", r, ok)
	}
	if l, ok := proto.ShellChannelLauncher(proto.ShellChannel("glm")); !ok || l != "glm" {
		t.Fatalf("shell channel round trip: %q %v", l, ok)
	}
	if _, ok := proto.NativeChannelRuntime("gw"); ok {
		t.Fatal("a managed channel read as native")
	}
}
