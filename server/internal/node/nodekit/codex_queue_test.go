package nodekit

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestCodexHomeTag(t *testing.T) {
	a := CodexHomeTag("/tmp/codex-a")
	b := CodexHomeTag("/tmp/codex-b")
	if len(a) != 12 || a == b || CodexHomeTag("/tmp/codex-a") != a {
		t.Fatalf("CodexHomeTag unexpected: a=%q b=%q", a, b)
	}
}

func TestParseCodexSourceObject(t *testing.T) {
	parent, guardian, sub := ParseCodexSourceObject(json.RawMessage(`{"subagent":{"other":"guardian"}}`))
	if parent != "" || !guardian || !sub {
		t.Fatalf("guardian = (%q, %v, %v), want (\"\", true, true)", parent, guardian, sub)
	}
	parent, guardian, sub = ParseCodexSourceObject(json.RawMessage(`{"subagent":{"thread_spawn":{"parent_thread_id":"p1"}}}`))
	if parent != "p1" || guardian || !sub {
		t.Fatalf("spawn = (%q, %v, %v), want (\"p1\", false, true)", parent, guardian, sub)
	}
	parent, guardian, sub = ParseCodexSourceObject(json.RawMessage(`{"subagent":null}`))
	if parent != "" || guardian || sub {
		t.Fatalf("null = (%q, %v, %v), want (\"\", false, false)", parent, guardian, sub)
	}
}

func TestPickLatestCodexQueueDB(t *testing.T) {
	home := filepath.Join("/tmp", "codex-home")
	got := PickLatestCodexQueueDB(home, []string{
		"queue_2.sqlite",
		"queue_10.sqlite",
		"queue_10.sqlite-wal",
		"queue_bad.sqlite",
		"state_99.sqlite",
	})
	want := filepath.Join(home, "queue_10.sqlite")
	if got != want {
		t.Fatalf("PickLatestCodexQueueDB = %q, want %q", got, want)
	}
	if empty := PickLatestCodexQueueDB(home, []string{"state_5.sqlite"}); empty != "" {
		t.Fatalf("PickLatestCodexQueueDB without queue db = %q, want empty", empty)
	}
}

func TestCodexNativeQueueCacheAndDecode(t *testing.T) {
	cache := NewCodexNativeQueueCache()
	calls := 0
	query := func(into any) error {
		calls++
		return json.Unmarshal([]byte(`[
			{"thread_id":"t1","payload_json":"{\"UserInput\":{\"content\":[{\"type\":\"text\",\"text\":\"hello\"},{\"type\":\"localImage\",\"path\":\"/tmp/a.png\"}]}}"},
			{"thread_id":"t1","payload_json":"not-json"},
			{"thread_id":"t2","payload_json":"{\"UserInput\":{\"content\":[{\"type\":\"text\",\"text\":\"second\"}]}}"}
		]`), into)
	}
	got, err := cache.Read("/h", "stamp-1", time.Minute, query)
	if err != nil {
		t.Fatal(err)
	}
	wantT1 := []string{"hello\n\n<attached_images>\n/tmp/a.png\n</attached_images>"}
	if !slices.Equal(got["t1"], wantT1) || !slices.Equal(got["t2"], []string{"second"}) {
		t.Fatalf("got = %#v", got)
	}
	got["t2"][0] = "mutated"
	got2, err := cache.Read("/h", "stamp-1", time.Minute, query)
	if err != nil || calls != 1 || got2["t2"][0] != "second" {
		t.Fatalf("cached read = %#v err=%v calls=%d", got2, err, calls)
	}
	cache.Delete("/h")
	if _, err := cache.Read("/h", "stamp-1", time.Minute, query); err != nil || calls != 2 {
		t.Fatalf("after delete err=%v calls=%d, want 2", err, calls)
	}
}
