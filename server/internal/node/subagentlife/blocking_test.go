package subagentlife_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/node/subagentlife"
	"github.com/nwverse/persona/server/internal/proto"
)

// A refusal held back by background tasks names each one as the owner reads it: its description, else its command
// (an Antigravity shell has only the command), else "background task"; it lists ten and names three in its text.
func TestBlockingNamesAndListsTasks(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	tasks := []proto.BackgroundTask{
		{Description: "  watch   the build  ", StartedAt: at},
		{Command: "make check && sleep 600"},
		{},
	}
	msg, blocking := subagentlife.Blocking(i18n.En, "rpc-errors.runtime_background_tasks", tasks)
	want := "This message can't join the work in progress, and 3 background tasks are still running (watch the build, make check && sleep 600, background task)."
	if !strings.HasPrefix(msg, want) {
		t.Fatalf("message = %q, want it to start with %q", msg, want)
	}
	got := make([]string, 0, len(blocking))
	for _, b := range blocking {
		got = append(got, b.Description)
	}
	if !slices.Equal(got, []string{"watch the build", "make check && sleep 600", ""}) || !blocking[0].StartedAt.Equal(at) {
		t.Fatalf("blocking = %+v", blocking)
	}
	if names := subagentlife.Names(i18n.En, tasks[1:]); !slices.Equal(names, []string{"make check && sleep 600", "background task"}) {
		t.Fatalf("unnamed task = %q", names)
	}

	many := make([]proto.BackgroundTask, 12)
	for i := range many {
		many[i].Description = fmt.Sprintf("task %d %s", i, strings.Repeat("x", 100))
	}
	msg, blocking = subagentlife.Blocking(i18n.En, "rpc-errors.runtime_background_tasks", many)
	if len(blocking) != 10 || len([]rune(blocking[0].Description)) != subagentlife.BlockingDescRunes {
		t.Fatalf("blocking has %d tasks, the first %d runes", len(blocking), len([]rune(blocking[0].Description)))
	}
	if !strings.Contains(msg, "12 background tasks") || !strings.Contains(msg, "+9 more") || strings.Contains(msg, "task 3 ") {
		t.Fatalf("message = %q", msg)
	}
}

func TestHeldByBackground(t *testing.T) {
	for data, want := range map[string]bool{
		`{"delivered":"none","reason":"background_tasks","retryable":true}`: true,
		`{"delivered":"none","reason":"agy_prompt_busy","retryable":true}`:  false,
		`{"reason":"turn"}`: false,
		``:                  false,
		`not json`:          false,
	} {
		if got := subagentlife.HeldByBackground([]byte(data)); got != want {
			t.Errorf("HeldByBackground(%s) = %v, want %v", data, got, want)
		}
	}
}
