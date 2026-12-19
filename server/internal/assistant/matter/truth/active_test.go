package truth

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentLiveDoesNotConfuseWorkingPollingWithAnUnattendedTask(t *testing.T) {
	now := time.Now()
	stale := now.Add(-2 * time.Hour)
	working := proto.Session{State: proto.StateWorking, Status: proto.StatusWorking, UpdatedAt: stale,
		ActivityAt: &stale, Starting: false}
	if !AgentLive(working, now, 30*time.Minute) {
		t.Fatal("a currently working session is a carrier even when its progress clock is old")
	}
	starting := proto.Session{State: proto.StateIdle, Status: proto.StatusIdle, Starting: true}
	if !AgentLive(starting, now, 30*time.Minute) {
		t.Fatal("a starting agent is a carrier")
	}
	justStopped := proto.Session{State: proto.StateIdle, Status: proto.StatusIdle, UpdatedAt: now.Add(-time.Minute)}
	if !AgentLive(justStopped, now, 30*time.Minute) {
		t.Fatal("a just-stopped session gets handoff settling grace")
	}
	oldStopped := proto.Session{State: proto.StateIdle, Status: proto.StatusIdle, UpdatedAt: now.Add(-time.Hour)}
	if AgentLive(oldStopped, now, 30*time.Minute) {
		t.Fatal("an old clean stop is not a carrier")
	}
}

func TestProgressLiveUsesTaskReportsSeparatelyFromNodeTimestamps(t *testing.T) {
	now := time.Now()
	if !ProgressLive(now.Add(-5*time.Minute), now, 30*time.Minute) {
		t.Fatal("recent progress report must count")
	}
	if ProgressLive(now.Add(-2*time.Hour), now, 30*time.Minute) {
		t.Fatal("old progress report must not count")
	}
	if ProgressLive(time.Time{}, now, 30*time.Minute) {
		t.Fatal("missing progress report must not count")
	}
}
