package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A start that ended in the new tab's shell before the launcher ran (#2570) says nothing of the launcher.
func TestStartTabRefusalsLeaveLauncherHealth(t *testing.T) {
	for _, code := range []string{proto.CodeShellWaiting, proto.CodeStartLineRejected, proto.CodeAgentStartStalled} {
		if !StartStalled(&rpc.Error{Code: code}) {
			t.Errorf("%s counted against the launcher", code)
		}
	}
	if StartStalled(&rpc.Error{Code: proto.CodeLauncherMissing}) {
		t.Error("launcher_missing left out")
	}
}
