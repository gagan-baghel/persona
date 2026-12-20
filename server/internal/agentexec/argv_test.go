package agentexec

import (
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestWithoutModelArgsLeavesOneFlag(t *testing.T) {
	got := WithoutModelArgs([]string{"--model=old", "--verbose", "--model", "old", "--permission-mode", "acceptEdits"})
	want := []string{"--verbose", "--permission-mode", "acceptEdits"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WithoutModelArgs = %#v, want %#v", got, want)
	}
}

func TestWithoutModelArgsStopsAtSeparator(t *testing.T) {
	got := WithoutModelArgs([]string{"--model", "a", "--", "--model", "b"})
	want := []string{"--", "--model", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WithoutModelArgs = %#v, want %#v", got, want)
	}
}

func TestCodexModelRunArgsShape(t *testing.T) {
	args := CodexModelRunArgs(proto.ModelRunParams{Model: "m-1"})
	if len(args) < 3 || args[0] != "exec" || args[len(args)-1] != "-" {
		t.Fatalf("unexpected codex args: %v", args)
	}
	var foundModel bool
	for i, a := range args {
		if a == "-m" && i+1 < len(args) && args[i+1] == "m-1" {
			foundModel = true
		}
	}
	if !foundModel {
		t.Fatalf("model not passed: %v", args)
	}
}

func TestAgyModelRunArgsAndInput(t *testing.T) {
	args := AgyModelRunArgs(proto.ModelRunParams{Model: "m-1", Effort: "high"}, "/tmp/s.json", "persona-model-run")
	if args[0] != "--agent" || args[1] != "persona-model-run" {
		t.Fatalf("agent not first: %v", args)
	}
	if !containsArg(args, "--model", "m-1") || !containsArg(args, "--effort", "high") {
		t.Fatalf("model/effort missing: %v", args)
	}
	in := AgyModelRunInput("hi")
	if len(in) == 0 || in[len(in)-1] != '\n' {
		t.Fatalf("input not a trailing-newline JSONL event: %q", in)
	}
}

func containsArg(args []string, flag, value string) bool {
	for i, a := range args {
		if a == flag && i+1 < len(args) && args[i+1] == value {
			return true
		}
	}
	return false
}
