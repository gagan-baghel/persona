package assistantrecovery

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// usageLine is an assistant reply of a Claude Code transcript with the given usage.
func usageLine(t *testing.T, id string, input int, sidechain bool, text string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"type": "assistant", "isSidechain": sidechain, "uuid": id,
		"message": map[string]any{"id": "msg_" + id, "role": "assistant", "model": "claude-opus-5-5",
			"content": []map[string]any{{"type": "text", "text": text}},
			"usage": map[string]any{"input_tokens": input, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0, "output_tokens": 25,
				"iterations": []map[string]any{{"input_tokens": input}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// A transcript the way a gateway left it (#3300): zeros on the turn's replies, the turn's sum on the last one, then
// Claude Code's own refusals (synthetic, usage 0).
func gatewayTranscript(t *testing.T) string {
	user := `{"type":"user","message":{"role":"user","content":"整理一下这周的事"}}` + "\n"
	refusal := `{"type":"assistant","isApiErrorMessage":true,"message":{"model":"<synthetic>","role":"assistant","usage":{"input_tokens":0,"output_tokens":0},"content":[{"type":"text","text":"Prompt is too long · automatic compaction failed: no assistant message in summarization response"}]}}` + "\n"
	return user +
		usageLine(t, "a1", 0, false, "先查一下") +
		usageLine(t, "s1", 1_706_464, true, "a subagent's own") + // not the conversation's context: left alone
		usageLine(t, "a2", 1_706_464, false, `quoted: \"input_tokens\": 9999999`) +
		user + refusal
}

func TestRepairUsageZeroesTheImpossibleInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	orig := gatewayTranscript(t)
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := RepairUsage(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if r.lines != 1 || r.largest != 1_706_464 || r.end != int64(len(orig)) {
		t.Fatalf("repair = %+v", r)
	}
	if b, _ := os.ReadFile(r.backup); string(b) != orig {
		t.Fatalf("the backup is not the file as it was")
	}
	if st, _ := os.Stat(r.backup); st.Mode().Perm() != 0o600 {
		t.Errorf("backup mode %v", st.Mode().Perm())
	}
	got, _ := os.ReadFile(path)
	if len(got) != len(orig) {
		t.Fatalf("size changed: %d -> %d", len(orig), len(got))
	}
	ol, gl := strings.Split(orig, "\n"), strings.Split(string(got), "\n")
	for i := range ol {
		if i != 3 && ol[i] != gl[i] {
			t.Errorf("line %d changed:\n%s\n%s", i+1, ol[i], gl[i])
		}
	}
	var e struct {
		Message struct {
			Content []struct{ Text string } `json:"content"`
			Usage   struct {
				Input      int `json:"input_tokens"`
				Iterations []struct {
					Input int `json:"input_tokens"`
				} `json:"iterations"`
			} `json:"usage"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(gl[3]), &e); err != nil {
		t.Fatalf("repaired line is not JSON: %v\n%s", err, gl[3])
	}
	if e.Message.Usage.Input != 0 || e.Message.Usage.Iterations[0].Input != 0 {
		t.Errorf("usage left: %+v", e.Message.Usage)
	}
	if e.Message.Content[0].Text != `quoted: \"input_tokens\": 9999999` { // text that looks like usage stays as it was
		t.Errorf("text changed: %q", e.Message.Content[0].Text)
	}
	if r, err := RepairUsage(path, 0); err != nil || r.lines != 0 || r.backup != "" {
		t.Errorf("second repair = %+v, %v", r, err)
	}
}

// A check starts where the last one ended; a line being written is left for the next one.
func TestRepairUsageGoesOnFromTheLastCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	first := usageLine(t, "a1", 1_706_464, false, "x")
	_ = os.WriteFile(path, []byte(first), 0o600)
	r, _ := RepairUsage(path, 0)
	if r.lines != 1 {
		t.Fatalf("first = %+v", r)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	half := usageLine(t, "a3", 2_000_000, false, "z")
	_, _ = f.WriteString(usageLine(t, "a2", 3_000_000, false, "y") + half[:20])
	f.Close()
	r2, err := RepairUsage(path, r.end)
	if err != nil || r2.lines != 1 || r2.largest != 3_000_000 {
		t.Fatalf("second = %+v, %v", r2, err)
	}
	if st, _ := os.Stat(path); r2.end != st.Size()-20 {
		t.Errorf("end %d: the half line should be read again", r2.end)
	}
	if r3, _ := RepairUsage(path, 7); r3.lines != 0 || r3.end != r2.end { // not a line start: from the top, nothing left
		t.Errorf("third = %+v", r3)
	}
}

// What a conversation can really hold stays: under the 1M window, and no more than its transcript plus what a
// request brings along.
func TestPlausibleUsageIsKept(t *testing.T) {
	big := strings.Repeat("字", 300_000) // 900 KB of text
	data := usageLine(t, "a1", 950_000, false, big) + usageLine(t, "a2", 180_000, false, "short")
	if fx, _, _ := ImplausibleUsage(strings.NewReader(data), 0, int64(len(data))); len(fx) != 0 {
		t.Errorf("flagged %d plausible replies", len(fx))
	}
	small := usageLine(t, "a1", 600_000, false, "short") // 600k tokens from a 400-byte transcript
	if fx, _, _ := ImplausibleUsage(strings.NewReader(small), 0, int64(len(small))); len(fx) != 1 {
		t.Errorf("a context larger than its transcript was kept")
	}
}

// replyLine is an assistant reply whose usage has one count, input tokens, so a long text puts it where a test wants.
func replyLine(t *testing.T, id string, input int, text string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"type": "assistant", "uuid": id, "message": map[string]any{"role": "assistant",
		"content": []map[string]any{{"type": "text", "text": text}}, "usage": map[string]any{"input_tokens": input}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// A line longer than the read buffer is read in pieces: a usage split between two of them is found and fixed in
// place, a long line without one is passed over, and a long line still being written is left for the next check.
func TestRepairUsageReadsLinesLongerThanTheBuffer(t *testing.T) {
	head := usageLine(t, "a0", 0, false, "short")
	split := replyLine(t, "a1", 1_706_464, "")
	at := HintRe.FindIndex([]byte(split))[0]
	split = replyLine(t, "a1", 1_706_464, strings.Repeat("x", ReadSize-10-at)) // the first read ends inside the usage
	if i := HintRe.FindIndex([]byte(split)); i[0] != ReadSize-10 || i[1] <= ReadSize {
		t.Fatalf("usage at %v, want across %d", i, ReadSize)
	}
	plain := replyLine(t, "a2", 120, strings.Repeat("y", 3*ReadSize))
	tail := replyLine(t, "a3", 2_000_000, "z")
	partial := replyLine(t, "a4", 3_000_000, strings.Repeat("w", ReadSize))[:ReadSize+100]
	orig := head + split + plain + tail + partial
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := RepairUsage(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(len(orig) - len(partial)); r.lines != 2 || r.largest != 2_000_000 || r.end != want {
		t.Fatalf("repair = %+v, want 2 lines up to 2000000 and end %d", r, want)
	}
	got, _ := os.ReadFile(path)
	if len(got) != len(orig) {
		t.Fatalf("size changed: %d -> %d", len(orig), len(got))
	}
	lines := strings.SplitAfter(string(got), "\n")
	if lines[0] != head || lines[2] != plain || lines[4] != partial {
		t.Error("a line without an impossible usage changed")
	}
	for _, i := range []int{1, 3} {
		var e struct {
			Message struct {
				Usage struct {
					Input int `json:"input_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(lines[i]), &e); err != nil || e.Message.Usage.Input != 0 {
			t.Errorf("line %d: usage %d, %v", i+1, e.Message.Usage.Input, err)
		}
	}
}

// A copy that fails is removed: it is no backup, and on a full disk it holds the space.
func TestBackupCopyRemovesAFailedCopy(t *testing.T) {
	dir := t.TempDir()
	src, err := os.OpenFile(filepath.Join(dir, "s.jsonl"), os.O_CREATE|os.O_WRONLY, 0o600) // write-only: reads fail
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, err := src.WriteString(usageLine(t, "a1", 1_706_464, false, "x")); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "s.jsonl.usage-backup-1")
	if err := backupCopy(src, dst, 100); err == nil {
		t.Fatal("copied from a file that cannot be read")
	}
	if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the failed copy is left: %v", err)
	}
}

// longTranscript is a long conversation's transcript of about size bytes: tool results, and replies whose usage has six
// digits but is plausible, so each of them is decoded and none is fixed.
func longTranscript(tb testing.TB, size int) string {
	tb.Helper()
	result := `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"` +
		strings.Repeat("x", 4000) + `"}]}}` + "\n"
	reply := `{"type":"assistant","isSidechain":false,"message":{"id":"msg_1","role":"assistant","content":[{"type":"tool_use",` +
		`"id":"toolu_1","name":"Bash","input":{"command":"ls"}}],"usage":{"input_tokens":3,"cache_creation_input_tokens":120,` +
		`"cache_read_input_tokens":150000,"output_tokens":25}}}` + "\n"
	path := filepath.Join(tb.TempDir(), "s.jsonl")
	f, err := os.Create(path)
	if err != nil {
		tb.Fatal(err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for n := 0; n < size; n += len(result) + len(reply) {
		_, _ = w.WriteString(result)
		_, _ = w.WriteString(reply)
	}
	if err := w.Flush(); err != nil {
		tb.Fatal(err)
	}
	return path
}

// usageRaceEnabled is set by the race build's usage_race_test.go; under -race a regexp matcher can allocate per line.
var usageRaceEnabled bool

// bytesPerRun is testing.AllocsPerRun counting bytes: the average heap bytes one call of fn allocates.
func bytesPerRun(runs int, fn func()) float64 {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	fn() // warm up
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		fn()
	}
	runtime.ReadMemStats(&after)
	return float64(after.TotalAlloc-before.TotalAlloc) / float64(runs)
}

// A process's first check reads the whole transcript a buffer at a time: a long conversation's 32 MB costs about the
// buffer, where it held all of it before (as much heap as the file is large, on each conversation's restart).
func TestRepairUsageStreamsTheTranscript(t *testing.T) {
	if usageRaceEnabled {
		t.Skip("-race allocates a regexp matcher per line on its own")
	}
	// TotalAlloc includes every goroutine. Run this check alone so unrelated work
	// left by earlier tests cannot be charged to transcript repair.
	const child = "PERSONA_TEST_USAGE_ALLOCATION_RECEIPT"
	receipt := os.Getenv(child)
	if receipt == "" {
		receipt = filepath.Join(t.TempDir(), "allocation-passed")
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRepairUsageStreamsTheTranscript$", "-test.count=1", "-test.timeout=50s")
		cmd.Env = append(os.Environ(), child+"="+receipt)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated usage allocation check: %v\n%s", err, output)
		}
		if got, err := os.ReadFile(receipt); err != nil || string(got) != "passed" {
			t.Fatalf("allocation child did not complete the check: receipt %q, error %v", got, err)
		}
		return
	}
	path := longTranscript(t, 32<<20)
	per := bytesPerRun(1, func() {
		if r, err := RepairUsage(path, 0); err != nil || r.lines != 0 {
			t.Errorf("repair = %+v, %v", r, err)
		}
	})
	if per > 1<<20 {
		t.Errorf("checking a 32 MB transcript allocates %.0f bytes, want under %d", per, 1<<20)
	}
	if !t.Failed() {
		if err := os.WriteFile(receipt, []byte("passed"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// BenchmarkRepairUsage is a process's first check of a long conversation's transcript, 64 MB.
func BenchmarkRepairUsage(b *testing.B) {
	path := longTranscript(b, 64<<20)
	b.ReportAllocs()
	for b.Loop() {
		if r, err := RepairUsage(path, 0); err != nil || r.lines != 0 {
			b.Fatalf("repair = %+v, %v", r, err)
		}
	}
}

// #24951: PromptTooLong delegates to the shared ContextTooLongErrorText classifier, so the impossible-usage repair
// retry recognizes the gateway numeric overflow forms alongside the classic line, while command/line length and
// output-token errors stay excluded.
func TestPromptTooLong(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"Prompt is too long", true},
		{"prompt is too long · automatic compaction failed: no assistant message in summarization response", true},
		{"prompt length 1202961 exceeds max length 1040384", true},
		{"API Error: 400 input length 500000 exceeds max tokens 200000", true},
		{"context_length_exceeded", true},
		{"maximum context length is 200000 tokens", true},
		{"context window exceeded", true},
		{"", false},
		{"command too long", false},
		{"line too long", false},
		{"API Error: 400 max_tokens 1000000 exceeds the maximum output token limit of 64000", false},
		{"Output length 9000 exceeds max output length 8192", false},
		{"API Error: 500 internal server error", false},
		{"API Error: 429 Too Many Requests", false},
	} {
		if got := PromptTooLong(tc.text); got != tc.want {
			t.Errorf("PromptTooLong(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}
