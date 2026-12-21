package assistant

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/memorydream"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

func memoryDreamFiveTextBlocks(t *testing.T) ([]string, []proto.Item) {
	t.Helper()
	want := make([]string, 5)
	content := make([]any, len(want))
	for i := range want {
		want[i] = strings.Repeat(string(rune('a'+i)), 2800)
		content[i] = map[string]any{"type": "text", "text": want[i]}
	}
	line, err := json.Marshal(map[string]any{
		"type": "user",
		"uuid": "five-text-blocks",
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	items := transcript.ParseLine(7, line, &transcript.Meta{})
	if len(items) != len(want) {
		t.Fatalf("parser produced %d items, want %d", len(items), len(want))
	}
	for _, item := range items {
		if item.Seq != 7 {
			t.Fatalf("parser produced sequence %d, want 7", item.Seq)
		}
	}
	return want, items
}

func TestMemoryDreamServiceProcessesWholeSameSequenceGroup(t *testing.T) {
	ctx := context.Background()
	want, items := memoryDreamFiveTextBlocks(t)
	f := newFakeHub().withMachine()
	f.devices = []Device{{ID: "server", Online: true, Home: "/home/example"}}
	f.sessions["server"] = []proto.Session{{SessionID: "main", Assistant: true, Status: proto.StatusDone}}
	f.items = items
	f.hello.Assistant.MemoryDreaming = true
	f.judge = `{"body":""}`
	st := &memStore{}
	s := withSettings(t, f, New(Options{Hub: &hubOver{Hub: f, deviceCall: (&dreamTestHub{Hub: f}).deviceCall}, Store: func() Store { return st }, Logf: testLogf(t)}))
	setSettings(t, s, func(v *Settings) {
		v.Main, v.MainMachineID, v.MachineID = "main", "server", "server"
	})

	s.memoryDreams().DreamPreferencesNow(ctx)
	if f.judged != 1 || len(f.judgeAsked) != 1 {
		t.Fatalf("model calls = %d, inputs = %d; want 1", f.judged, len(f.judgeAsked))
	}
	var input struct {
		Messages []string `json:"user_messages"`
	}
	if err := json.Unmarshal([]byte(f.judgeAsked[0]), &input); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(input.Messages, want) {
		t.Fatalf("model received %d messages, want all five sequence-7 messages", len(input.Messages))
	}
	var progress memorydream.Progress
	if _, err := st.Setting(ctx, memorydream.ProgressKey, &progress); err != nil {
		t.Fatal(err)
	}
	if progress.Seq != 7 {
		t.Fatalf("checkpoint = %d, want 7", progress.Seq)
	}

	progress.CheckedAt = time.Now().Add(-25 * time.Hour)
	if err := st.PutSetting(ctx, memorydream.ProgressKey, progress); err != nil {
		t.Fatal(err)
	}
	s.memoryDreams().DreamPreferencesNow(ctx)
	if f.judged != 1 {
		t.Fatalf("aging the checkpoint replayed the sequence: model calls = %d, want 1", f.judged)
	}
}
