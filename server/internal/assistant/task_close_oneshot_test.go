//go:build !assistant_shard || assistant_task

package assistant

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

func TestTaskCloseWorkOneShotCronExpires(t *testing.T) {
	ft, todo, row := closeTestTodo(t)
	now := time.Now()
	next := now.Add(time.Hour)
	call, _ := json.Marshal(map[string]any{
		"type": "assistant", "uuid": "call-one", "timestamp": now,
		"message": map[string]any{"role": "assistant", "content": []any{map[string]any{
			"type": "tool_use", "id": "job-one", "name": "CronCreate", "input": map[string]any{
				"cron": "*/15 * * * *", "prompt": "Check the synthetic build", "recurring": false,
			},
		}}},
	})
	result, _ := json.Marshal(map[string]any{
		"type": "user", "uuid": "result-one", "timestamp": now.Add(time.Second),
		"toolUseResult": map[string]any{"id": "job-one", "nextFireAt": next.UnixMilli(), "recurring": false},
		"message": map[string]any{"role": "user", "content": []any{map[string]any{
			"type": "tool_result", "tool_use_id": "job-one", "content": "Synthetic schedule created",
		}}},
	})
	var meta transcript.Meta
	transcript.ParseLine(1, call, &meta)
	transcript.ParseLine(2, result, &meta)
	row.Loop = meta.Loop
	ft.d.setSessions("mac", []proto.Session{row})
	if got := ft.s.taskCloseWorkSnapshot(todo, now); got == nil || got.items != "loop (wakeup)" {
		t.Fatalf("future one-shot cron did not hold task closure: %+v", got)
	}
	row.Loop.NextAt = now.Add(-time.Minute)
	ft.d.setSessions("mac", []proto.Session{row})
	if got := ft.s.taskCloseWorkSnapshot(todo, now); got != nil {
		t.Fatalf("expired one-shot cron still held task closure: %+v", got)
	}
}
