package screen

import (
	"slices"
	"testing"
)

func TestClaudeBackgroundTasksFromTheScreen(t *testing.T) {
	plain := "  ◐ Bash: sleep 40\n  ⏵⏵ bypass permissions on · 1 shell · ← 2 agents\n"
	if got := ClaudeBackgroundTasks(plain); !slices.Equal(got, []string{"Bash: sleep 40"}) {
		t.Fatalf("tasks %q", got)
	}
	subagents := "  ◐ Agent: review module A\n  ◐ Agent: review module B\n  ⏵⏵ bypass permissions on · 2 local agents\n"
	if got := ClaudeBackgroundTasks(subagents); !slices.Equal(got, []string{"Agent: review module A", "Agent: review module B"}) {
		t.Fatalf("local agents %q", got)
	}
	if !ClaudeHasRunningTask("❯ \n  ⏵⏵ bypass permissions on · 1 local agent") {
		t.Fatal("expected local agent in mode line to count as a running task")
	}
	if !ClaudeHasRunningTask("❯ \n  ⏵⏵ bypass permissions on · 2 background agents") {
		t.Fatal("expected background agents in mode line to count as running tasks")
	}
	if got := ClaudeBackgroundTasks("  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"); len(got) != 0 {
		t.Fatalf("tasks on an idle screen %q", got)
	}
}

func TestClaudeBackgroundTasksIgnoreCountsAboveThePrompt(t *testing.T) {
	const screen = "· Previous activity · 1 shell\n❯ \n"
	for _, tt := range []struct {
		footer string
		want   int
	}{
		{"  ⏵⏵ bypass permissions on · 1 shell", 1},
		{"  ⏵⏵ bypass permissions on", 0},
	} {
		if got := ClaudeBackgroundTasks(screen + tt.footer); len(got) != tt.want {
			t.Errorf("footer %q: got %d tasks, want %d", tt.footer, len(got), tt.want)
		}
		if tt.want == 1 && !ClaudeHasRunningTask(screen+tt.footer) {
			t.Errorf("footer %q: want running task", tt.footer)
		}
		if tt.want == 0 && ClaudeHasRunningTask(screen+tt.footer) {
			t.Errorf("footer %q: want no running task", tt.footer)
		}
	}
}

func TestClaudeSpinnerPattern(t *testing.T) {
	if !ClaudeSpinnerRunning.MatchString("· Zesting…\n") || ClaudeSpinnerRunning.MatchString("✻ Brewed for 4s · done 2:14 AM\n") {
		t.Fatal("spinner")
	}
}

func TestClaudeTaskInventoryRefreshesUnchangedSnapshot(t *testing.T) {
	for _, tt := range []struct {
		name   string
		screen string
		count  int
	}{
		{"finished", "bypass permissions on", 0},
		{"running", "bypass permissions on · 1 shell", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var inv ClaudeTaskInventory
			if tasks, emit := inv.Update(tt.screen); !emit || len(tasks) != tt.count {
				t.Fatalf("first read: emit=%v tasks=%d", emit, len(tasks))
			}
			if _, emit := inv.Update(tt.screen); emit {
				t.Fatal("unchanged screen must not emit again")
			}
			inv.Reset()
			tasks, emit := inv.Update(tt.screen)
			if !emit || tasks == nil && tt.count != 0 {
				t.Fatalf("after reset: emit=%v tasks=%v", emit, tasks)
			}
			if len(tasks) != tt.count {
				t.Fatalf("after reset tasks=%d, want %d", len(tasks), tt.count)
			}
		})
	}
}
