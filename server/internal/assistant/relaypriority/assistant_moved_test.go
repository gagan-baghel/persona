package relaypriority_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/autopull"
	"github.com/nwverse/persona/server/internal/assistant/relaypriority"
	"github.com/nwverse/persona/server/internal/proto"
)

// Autopull keeps its own copy of the stop causes a cold start for a message refuses. Whatever
// relaypriority.A2AStopped refuses, autopull must refuse too.
func TestAutopullWakeRefusesEveryStopA2ARefuses(t *testing.T) {
	causes := []proto.StopCause{
		proto.StopUnknown, proto.StopUser, proto.StopIdle, proto.StopTaskCompleted, proto.StopRestart, proto.StopExit,
		proto.StopResumeFailed, proto.StopCompactFailed, proto.StopUsageLimit, proto.StopTransientError, proto.StopTimeout,
	}
	refused := 0
	for _, cause := range causes {
		c := proto.Session{SessionID: "lead1", Assistant: true, Agent: "claude", Status: proto.StatusOffline, State: proto.StateOffline,
			Capabilities: &proto.SessionCapabilities{StopCause: cause}}
		if !relaypriority.A2AStopped(c) {
			continue
		}
		refused++
		if autopull.SessionWakeable(c) || !autopull.StopBarsWake(c) {
			t.Errorf("stop cause %q: relaypriority.A2AStopped refuses it, so autopull must not wake it", cause)
		}
	}
	if refused != 4 {
		t.Fatalf("relaypriority.A2AStopped refused %d stop causes, want the four this test was written against", refused)
	}
}
