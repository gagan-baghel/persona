package schedule

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestCurrentTaskStateRun(t *testing.T) {
	user := func(text string) proto.Item { return proto.Item{Role: "user", Kind: proto.KindText, Text: text} }
	run := func(key string) proto.Item { return user(hubRunPrompt(key, "")) }
	queued := user("another message")
	queued.Queued = true
	queuedRun := run("aaa")
	queuedRun.Queued = true
	peer := user("from another conversation")
	peer.From = "other"
	peerRun := user(hubRunPrompt("old", ""))
	peerRun.From = "other"
	app := user(hubRunPrompt("old", ""))
	app.ClientMsgID = "c1"
	woke := proto.Item{Role: "system", Kind: proto.KindNotice, Text: "background task finished", Wake: true}
	reply := proto.Item{Role: "assistant", Kind: proto.KindText, Text: "ok"}
	typed := []proto.Item{run("old"), reply, run("aaa"), reply, user(typedRunKey("old"))}
	both := user(runLineOf(hubRunPrompt("old", "")) + "\n" + runLineOf(hubRunPrompt("aaa", "")))
	legacy := user("⏰ Patrol（定时任务，每 30 分钟）" + TaskStatePrompt(Task{Repeat: RepeatInterval, StateRunKey: "aaa"}))
	for name, tc := range map[string]struct {
		items []proto.Item
		key   string
		want  bool
	}{
		"only turn":         {[]proto.Item{run("aaa")}, "aaa", true},
		"paged back a turn": {[]proto.Item{run("old"), run("aaa")}, "aaa", true},
		"previous key":      {[]proto.Item{run("old"), reply, run("aaa")}, "old", false},
		"queued is no turn": {[]proto.Item{run("old"), run("aaa"), queued}, "aaa", true},
		// #8913: what comes after the run's prompt goes on with the run.
		"later plain prompt":   {[]proto.Item{run("aaa"), reply, user("📋 督办：check the PR")}, "aaa", true},
		"woken by its notice":  {[]proto.Item{run("aaa"), reply, woke, reply}, "aaa", true},
		"another chat's words": {[]proto.Item{run("aaa"), reply, peer, reply}, "aaa", true},
		"queued run prompt":    {[]proto.Item{run("old"), reply, user("busy"), queuedRun}, "aaa", true},
		"next run's prompt":    {[]proto.Item{run("old"), reply, user("📋 督办"), reply, run("aaa")}, "old", false},
		"in no prompt here":    {[]proto.Item{run("aaa"), reply, user("x")}, "bbb", false},
		"no items":             {nil, "aaa", false},
		"prefix of the key":    {[]proto.Item{run("aaab")}, "aaa", false},
		// #9043: only a prompt the hub sent for a run hands out a key, whatever else carries its words.
		"the owner typed an earlier key":     {typed, "old", false},
		"the run's own key after that":       {typed, "aaa", true},
		"the owner pasted a run's line":      {[]proto.Item{run("aaa"), reply, user(runLineOf(hubRunPrompt("old", "")))}, "old", false},
		"both runs' lines in one message":    {[]proto.Item{run("old"), reply, run("aaa"), reply, both}, "old", false},
		"an app's message, whatever it says": {[]proto.Item{run("aaa"), reply, app}, "old", false},
		"the owner quoted a run's prompt": {[]proto.Item{run("aaa"), reply, user(prompts.ProtectUserMessage(hubRunPrompt("old", "")))},
			"old", false},
		"another chat sent a run's prompt": {[]proto.Item{run("aaa"), reply, peerRun}, "old", false},
		"an earlier key in the saved state": {[]proto.Item{run("old"), reply, user(hubRunPrompt("aaa", runLineOf(hubRunPrompt("old", ""))))},
			"old", false},
		"a run's line alone":                 {[]proto.Item{user(runLineOf(hubRunPrompt("aaa", "")))}, "aaa", false},
		"an older run's template, no source": {[]proto.Item{legacy}, "aaa", true},
	} {
		if got := currentTaskStateRun(tc.items, tc.key); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestRunBackgroundKeyIsolation(t *testing.T) {
	user := func(text string) proto.Item { return proto.Item{Role: "user", Kind: proto.KindText, Text: text} }
	prompt := func(key string) proto.Item { return user(hubRunPrompt(key, "")) }
	agent := proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "a", Text: "Async agent launched successfully.\nagentId: a1 (internal ID)"}
	shell := proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "b", Text: "Command running in background with ID: b1."}
	for name, tc := range map[string]struct {
		items []proto.Item
		want  int
	}{
		"another run's work":        {[]proto.Item{prompt("old"), agent}, 0},
		"no prompt":                 {[]proto.Item{agent}, 0},
		"after a later message":     {[]proto.Item{prompt("k"), agent, user("📋 督办"), shell}, 2},
		"after the run's key typed": {[]proto.Item{prompt("k"), agent, user(typedRunKey("k")), shell}, 2},
		"after another key typed":   {[]proto.Item{prompt("k"), agent, user(typedRunKey("old"))}, 1},
	} {
		if got := runBackground(tc.items, "k"); got != tc.want {
			t.Errorf("%s: got %d, want %d", name, got, tc.want)
		}
	}
}

func TestTaskStateNoteEdit(t *testing.T) {
	now := time.Now().UTC()
	task := Task{Repeat: RepeatDaily}
	if err := editTaskState(&task, Task{FreshEachRun: true}, map[string]json.RawMessage{
		"fresh_each_run": json.RawMessage("true"),
		"state_text":     json.RawMessage(`"last issue #12"`),
	}, now); err != nil {
		t.Fatal(err)
	}
	if !task.FreshEachRun || task.StateNote.Text != "last issue #12" || task.StateNote.Revision != 1 || !task.StateNote.UpdatedAt.Equal(now) {
		t.Fatalf("unexpected task state: %+v", task.StateNote)
	}
	if err := editTaskState(&task, Task{}, nil, now); err != nil || !task.FreshEachRun || task.StateNote.Revision != 1 {
		t.Fatal("an older client cleared a continuity setting")
	}
	oversize, _ := json.Marshal(strings.Repeat("界", 1366))
	if err := editTaskState(&task, Task{}, map[string]json.RawMessage{"state_text": oversize}, now); err == nil || !strings.Contains(err.Error(), "4096") {
		t.Fatalf("oversize note: %v", err)
	}
	if task.StateNote.Revision != 1 {
		t.Fatal("an oversize note changed the saved revision")
	}
}
