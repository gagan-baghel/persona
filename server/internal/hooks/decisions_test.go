package hooks

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/hooks/hookwire"
)

const decidedSession = "33333333-3333-4333-8333-333333333333"

func decidedInput(cmd string) hookwire.Input {
	b, _ := json.Marshal(map[string]string{"command": cmd, "description": "remove the views"})
	return hookwire.Input{HookEventName: "PermissionRequest", SessionID: decidedSession, ToolName: "Bash", ToolInput: b,
		PermissionMode: "bypassPermissions"}
}

func TestDecisionsForget(t *testing.T) {
	var d Authorizer
	old, now := decidedInput("old"), time.Now()
	d.Decide(old, now.Add(-decidedKeep-time.Second))
	d.Decide(decidedInput("new"), now)
	answered := func(in hookwire.Input) bool {
		_, ok, stop := d.Watch(context.Background(), in)
		defer stop()
		return ok()
	}
	if answered(old) || !answered(decidedInput("new")) {
		t.Fatal("old answers are forgotten, new ones kept")
	}
	if answered(decidedInput("new")) {
		t.Fatal("an answer is used once")
	}
}

func TestSocketAndPluginShareWithdrawal(t *testing.T) {
	var a Authorizer
	in := decidedInput("echo same")
	in.ToolUseID = "first"
	socket, answered, stop := a.Watch(t.Context(), in)
	defer stop()
	plugin, duplicate, release := a.Watch(t.Context(), in)
	defer release()
	if !duplicate() || plugin.Err() == nil || answered() {
		t.Fatal("duplicate opened a second approval")
	}
	next := in
	next.ToolUseID = "second"
	_, other, end := a.Watch(t.Context(), next)
	defer end()
	a.Decide(in, time.Now())
	if !answered() || socket.Err() == nil || other() {
		t.Fatal("withdrawal crossed occurrences")
	}
}

func TestCanceledPluginHandsOffToSocketBeforeCleanup(t *testing.T) {
	var a Authorizer
	in := decidedInput("same")
	in.ToolUseID = "tool"
	plugin, closed := context.WithCancel(t.Context())
	_, old, release := a.Watch(plugin, in)
	defer release()
	closed()
	socket, answered, stop := a.Watch(t.Context(), in)
	defer stop()
	if answered() || socket.Err() != nil {
		t.Fatal("canceled plugin suppressed socket")
	}
	a.Decide(in, time.Now())
	if old() || !answered() || socket.Err() == nil {
		t.Fatal("withdrawal failed to reach the live socket")
	}
}
