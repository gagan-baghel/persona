//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskAntigravityCompanionUnavailable(t *testing.T) {
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "zshrc"}}
	s := newTestService(t, f)
	known, err := s.schedule().CheckTaskLauncher(context.Background(), "server", "agy", &schedule.TaskExecution{MachineID: "server", Launcher: "agy", Agent: "agy"})
	if !known || err == nil {
		t.Fatalf("disconnected companion admitted: %v %v", known, err)
	}
	text := i18n.Localize(err, i18n.Lang("en"))
	if !strings.Contains(text, "Restore Antigravity") || strings.Contains(text, "change the launcher") {
		t.Fatalf("wrong recovery: %s", text)
	}
	if f.sent() != 0 {
		t.Fatal("unavailable companion dispatched")
	}
	f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", Assistant: true}}
	s.models().InvalidateLauncherListCache("server")
	known, err = s.schedule().CheckTaskLauncher(context.Background(), "server", "agy", &schedule.TaskExecution{MachineID: "server", Launcher: "agy", Agent: "agy"})
	if !known || err != nil {
		t.Fatalf("restored companion refused: %v %v", known, err)
	}
}

func TestTaskAntigravityReconnectResumesConversation(t *testing.T) {
	f := newFakeHub().withMachine()
	connected := []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", Assistant: true}}
	f.launcherList = connected
	s := newTestService(t, f)
	setTasks(s, schedule.Task{ID: "job", Prompt: "Check files", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true})
	setModel(t, s, "task.job", ModelBinding{Provider: "launcher.agy"})
	first, err := runNow(t, s, "job")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := taskByID(s, "job")
	binding, _ := s.models().ResolveModel(context.Background(), "task.job")
	sends := f.sent()
	f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "zshrc"}}
	s.models().InvalidateLauncherListCache("server")
	if _, err := runNow(t, s, "job"); err == nil {
		t.Fatal("disconnected run admitted")
	}
	after, _ := taskByID(s, "job")
	if after.RunSessionID != before.RunSessionID || after.RunLauncher != before.RunLauncher || !reflect.DeepEqual(after.RunExecution, before.RunExecution) || f.sent() != sends {
		t.Fatal("refusal changed execution or dispatched")
	}
	if got, _ := s.models().ResolveModel(context.Background(), "task.job"); got != binding {
		t.Fatal("refusal changed binding")
	}
	f.launcherList = connected
	s.models().InvalidateLauncherListCache("server")
	resumed, err := runNow(t, s, "job")
	if err != nil || resumed.SessionID != first.SessionID {
		t.Fatalf("did not resume: %+v %v", resumed, err)
	}
}
