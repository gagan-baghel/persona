package schedule

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskOtherIncompatibleLauncherKeepsRefusal(t *testing.T) {
	f := newFakeHubST().withMachine()
	f.launcherList = []proto.Launcher{{Name: "other", Agent: "dsh", Source: "zshrc"}}
	s := newTestServiceST(t, f)
	known, err := s.CheckTaskLauncher(context.Background(), "server", "other")
	if !known || err == nil {
		t.Fatalf("unsupported launcher admitted: %v %v", known, err)
	}
	if got, want := err.Error(), s.host.Models().MainChatRefusal(context.Background(), "server", "other", "").Error(); got != want {
		t.Fatalf("refusal changed: %s != %s", got, want)
	}
}

func TestTaskUnboundAntigravityKeepsRefusal(t *testing.T) {
	f := newFakeHubST().withMachine()
	f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "zshrc"}}
	s := newTestServiceST(t, f)
	known, err := s.CheckTaskLauncher(context.Background(), "server", "agy")
	if !known || err == nil {
		t.Fatalf("unsupported launcher admitted: %v %v", known, err)
	}
	if got, want := err.Error(), s.host.Models().MainChatRefusal(context.Background(), "server", "agy", "").Error(); got != want {
		t.Fatalf("unbound refusal changed: %s != %s", got, want)
	}
}
