package tray

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func BenchmarkSupersessionAnalysis(b *testing.B) {
	todos := benchmarkTrayTodos(4251)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	const conversations = 25 // the measured hub's live origins plus supervisors
	b.ReportAllocs()
	b.Run("repeat_for_every_conversation", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			for c := 0; c < conversations; c++ {
				_ = Analyze(todos, now)
			}
		}
	})
	b.Run("share_one_per_round", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = Analyze(todos, now)
		}
	})
	b.Run("reuse_between_rounds", func(b *testing.B) {
		analysis := Analyze(todos, now)
		next := now.Add(100 * time.Millisecond)
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if !analysis.ValidAt(next) {
				b.Fatal("analysis expired without a deadline")
			}
		}
	})
}

func benchmarkTrayTodos(n int) []assistantwire.TrayTodo {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	todos := make([]assistantwire.TrayTodo, n)
	for i := range todos {
		done := i%100 != 0
		t := assistantwire.TrayTodo{
			ID:        wireids.TodoID(fmt.Sprintf("todo_%05d", i)),
			Title:     fmt.Sprintf("Task %d: normalize a pull request https://example.com/pull/%d", i, i),
			Origin:    "main-chat",
			PlanID:    assistantwire.TrayPlanID(fmt.Sprintf("plan-%d", i%500)),
			UpdatedAt: now,
		}
		if done {
			t.DoneAt = now
		}
		if i%20 == 0 {
			t.StartError = "agent did not start"
		}
		if i%10 == 0 {
			t.PRURL = fmt.Sprintf("https://example.com/pull/%d", i)
		}
		if i%7 == 0 {
			t.Title += " " + strings.Repeat("detail ", 20)
		}
		todos[i] = t
	}
	return todos
}
