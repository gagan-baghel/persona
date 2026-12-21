package tuisubmit

import (
	"encoding/json"
	"testing"
	"time"
)

func userRowAt(text string, at time.Time) string {
	b, _ := json.Marshal(map[string]any{
		"type":      "user",
		"timestamp": at.UTC().Format(time.RFC3339Nano),
		"message":   map[string]any{"role": "user", "content": text},
	})
	return string(b)
}

// TestTranscriptLateDiscoveryCatchesAlreadyWrittenPrompt reproduces the round-3
// false negatives after e2928d1 (live sessions fae88a0a/111dc40e/2065b3ae/
// 1f79a1af and the isolated 9fb98637 plain run). For a brand-new conversation
// Claude Code creates the jsonl only on the first Enter and flushes the whole
// startup batch at once: the target user row is already near the top of a
// large file by the time the confirmer lazily discovers the path. Anchoring
// the watch offset to the current end skipped that row forever, so a message
// that had landed and completed its turn was reported "not confirmed after 1
// Enter" after the full grace.
func TestTranscriptLateDiscoveryCatchesAlreadyWrittenPrompt(t *testing.T) {
	now := time.Now()
	want := "[TUI32966LATE] 延迟发现时消息已经写进 transcript 的回归提示词"
	row := userRowAt(want, now.Add(-500*time.Millisecond))
	p := writeTranscript(t, row)

	// Submit built the watcher before the file existed (path unknown).
	tr := newTranscript("", 0, want)
	tr.since = now.Add(-2 * time.Second)
	tr.setPath(p) // discovery happens after the row is already on disk

	if !tr.seen() {
		t.Fatal("late path discovery must scan back and find the prompt already written")
	}
}

// A same-wording row from an earlier turn must not count once a time window is
// anchored to this submission: scanning from the head is safe only with the
// submission timestamp bound.
func TestTranscriptLateDiscoveryIgnoresOlderSamePrompt(t *testing.T) {
	now := time.Now()
	want := "[TUI32966OLD] 与本次相同但属于上一轮的旧提示词前缀内容"
	old := userRowAt(want, now.Add(-time.Hour))
	p := writeTranscript(t, old)

	tr := newTranscript("", 0, want)
	tr.since = now.Add(-2 * time.Second)
	tr.setPath(p)
	if tr.seen() {
		t.Fatal("an older same-prefix row outside the submission window must not confirm")
	}
}

// A row written just before the recorded Submit instant is accepted within the
// clock skew tolerance.
func TestTranscriptTimestampSkewAccepted(t *testing.T) {
	now := time.Now()
	want := "[TUI32966SKEW] 时间戳略早于本地提交时刻但在容差内的提示词"
	row := userRowAt(want, now.Add(-3*time.Second))
	p := writeTranscript(t, row)

	tr := newTranscript(p, 0, want)
	tr.since = now.Add(-2 * time.Second)
	if !tr.seen() {
		t.Fatal("row inside the skew window must confirm")
	}
}

// Without a submission time bound (unit fixtures / direct construction), the
// historical content-only behaviour is unchanged.
func TestTranscriptNoSinceKeepsContentMatch(t *testing.T) {
	want := "[TUI32966NOSINCE] 没有时间窗时仍按内容匹配"
	p := writeTranscript(t, userRowAt(want, time.Now().Add(-time.Hour)))
	tr := newTranscript(p, 0, want)
	if !tr.seen() {
		t.Fatal("zero since must keep content-only matching")
	}
}
