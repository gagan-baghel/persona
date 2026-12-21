// Package zsttest holds synthetic Codex rollout fixtures and a usage.backfill
// wire stand-in shared by usagezst unit tests and internal/node integration tests.
//
//persona:layer testkit
package zsttest

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/nwverse/persona/server/internal/proto"
)

// Encode compresses raw with zstd for synthetic .jsonl.zst fixtures.
func Encode(t testing.TB, raw string) []byte {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	return enc.EncodeAll([]byte(raw), nil)
}

// TokenCountLine formats one synthetic Codex token_count event_msg JSONL line.
func TokenCountLine(at time.Time, total, in, cached, out int64) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d},`+
		`"last_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d}}}}`+"\n",
		at.UTC().Format(time.RFC3339Nano), total, in, cached, out)
}

// SyntheticCodexRollout builds a synthetic Codex JSONL rollout with session_meta,
// turn_context, and steps monotonic token_count events (plus a duplicate of step 0).
func SyntheticCodexRollout(id, cwd string, start time.Time, model string, steps int, spacing time.Duration) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, `{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"cwd":%q,"originator":"codex-tui","source":"cli"}}`+"\n",
		start.UTC().Format(time.RFC3339Nano), id, cwd)
	fmt.Fprintf(&sb, `{"timestamp":%q,"type":"turn_context","payload":{"model":%q,"cwd":%q}}`+"\n",
		start.UTC().Format(time.RFC3339Nano), model, cwd)
	var total int64
	for i := range steps {
		at := start.Add(time.Duration(i) * spacing)
		in := int64(1000 + i*100)
		cached := int64(800 + i*50)
		out := int64(50 + i*10)
		total += in + out
		line := TokenCountLine(at, total, in, cached, out)
		sb.WriteString(line)
		if i == 0 {
			sb.WriteString(line)
		}
	}
	return sb.String()
}

// WriteRollout writes body as plaintext or zstd to path, creating parent dirs and setting mtime when non-zero.
func WriteRollout(t testing.TB, path, body string, compressed bool, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := []byte(body)
	if compressed {
		data = Encode(t, body)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
}

// WriteEquivalenceSet populates a fake home with archived, forked, multi-segment, and recent
// synthetic Codex rollouts in either .jsonl or .jsonl.zst format.
func WriteEquivalenceSet(t testing.TB, home string, day1, day2, recent, now time.Time, compressed bool) string {
	t.Helper()
	const (
		idOld     = "019b1000-0000-7000-8000-000000000001"
		idFork    = "019b1000-0000-7000-8000-000000000002"
		idRecent  = "019b1000-0000-7000-8000-000000000003"
		idSegment = "019b1000-0000-7000-8000-000000000004"
	)
	workDir := filepath.Join(home, "work-project")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ext := ".jsonl"
	if compressed {
		ext = ".jsonl.zst"
	}
	oldBody := SyntheticCodexRollout(idOld, workDir, day1.Add(15*time.Minute), "gpt-6-codex", 3, 20*time.Minute)
	forkExtra := TokenCountLine(day1.Add(90*time.Minute), 99999, 500, 200, 75)
	resplitBody := SyntheticCodexRollout(idOld, workDir, day2.Add(10*time.Minute), "gpt-6-mini", 2, 15*time.Minute)
	recentBody := SyntheticCodexRollout(idRecent, workDir, recent, "gpt-6-codex", 2, 5*time.Minute)
	WriteRollout(t, filepath.Join(home, ".codex", "archived_sessions", "rollout-2026-01-01T00-00-00-"+idOld+ext), oldBody, compressed, now.Add(-time.Hour))
	WriteRollout(t, filepath.Join(home, ".codex", "archived_sessions", "rollout-2026-01-01T01-00-00-"+idFork+ext), oldBody+forkExtra, compressed, now.Add(-time.Hour))
	WriteRollout(t, filepath.Join(home, ".codex", "sessions", day2.Format("2006/01/02"), "rollout-2026-01-02T00-00-00-"+idOld+"_"+idSegment+ext), resplitBody, compressed, day2.Add(time.Hour))
	WriteRollout(t, filepath.Join(home, ".codex", "sessions", recent.Format("2006/01/02"), "rollout-2026-01-03T00-00-00-"+idRecent+ext), recentBody, compressed, now.Add(-time.Minute))
	return workDir
}

// WriteSinglePassSet populates a fake home with single-week, multi-week (with cwd past headPad),
// and week-2 forked .jsonl.zst rollouts for verifying single-pass cross-week scanning and headCwd reuse.
func WriteSinglePassSet(t testing.TB, home string, w1, w2, w3, now time.Time, headPad int) (singlePath, multiPath, forkPath string) {
	t.Helper()
	const (
		idSingle = "019b3000-0000-7000-8000-000000000001"
		idMulti  = "019b3000-0000-7000-8000-000000000002"
		idForkW2 = "019b3000-0000-7000-8000-000000000003"
	)
	archived := filepath.Join(home, ".codex", "archived_sessions")
	workA, workB := filepath.Join(home, "work-a"), filepath.Join(home, "work-b")
	for _, d := range []string{archived, workA, workB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	singlePath = filepath.Join(archived, "rollout-2026-01-01T00-00-00-"+idSingle+".jsonl.zst")
	multiPath = filepath.Join(archived, "rollout-2026-01-01T01-00-00-"+idMulti+".jsonl.zst")
	forkPath = filepath.Join(archived, "rollout-2026-01-08T01-00-00-"+idForkW2+".jsonl.zst")
	w2Ev := TokenCountLine(w2.Add(2*time.Hour), 50000, 300, 100, 40)
	w3Ev := TokenCountLine(w3.Add(2*time.Hour), 60000, 400, 100, 60)
	multiBody := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"instructions":%q,"cwd":%q}}`+"\n", w1.Add(2*time.Hour).Format(time.RFC3339Nano), idMulti, strings.Repeat("p", headPad), workB) +
		fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"model":"gpt-6-codex"}}`+"\n", w1.Add(2*time.Hour).Format(time.RFC3339Nano)) +
		TokenCountLine(w1.Add(2*time.Hour), 1050, 1000, 800, 50) + w2Ev + w3Ev
	forkBody := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"cwd":%q}}`+"\n", w2.Add(time.Hour).Format(time.RFC3339Nano), idForkW2, workB) +
		fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"model":"gpt-6-codex"}}`+"\n", w2.Add(time.Hour).Format(time.RFC3339Nano)) +
		w2Ev + TokenCountLine(w2.Add(3*time.Hour), 70000, 200, 0, 25)
	mod := now.Add(-time.Hour)
	WriteRollout(t, singlePath, SyntheticCodexRollout(idSingle, workA, w1.Add(time.Hour), "gpt-6-codex", 2, 10*time.Minute), true, mod)
	WriteRollout(t, multiPath, multiBody, true, mod)
	WriteRollout(t, forkPath, forkBody, true, mod)
	return singlePath, multiPath, forkPath
}

// BombRollout creates a highly compressible synthetic rollout exceeding minBytes uncompressed.
func BombRollout(id, cwd string, start time.Time, minBytes int) string {
	var sb strings.Builder
	sb.WriteString(SyntheticCodexRollout(id, cwd, start, "gpt-6-codex", 1, time.Minute))
	filler := `{"timestamp":"` + start.Add(time.Minute).Format(time.RFC3339Nano) + `","type":"response_item","payload":{"text":"` + strings.Repeat("a", 4000) + `"}}` + "\n"
	for sb.Len() < minBytes {
		sb.WriteString(filler)
	}
	return sb.String()
}

// SortBuckets orders UsageBuckets deterministically by (Minute, Model, Dir).
func SortBuckets(buckets []proto.UsageBucket) {
	slices.SortFunc(buckets, func(a, b proto.UsageBucket) int {
		if a.Minute != b.Minute {
			return int(a.Minute - b.Minute)
		}
		if a.Model != b.Model {
			return strings.Compare(a.Model, b.Model)
		}
		return strings.Compare(a.Dir, b.Dir)
	})
}

// MinTime returns the earlier of a and b.
func MinTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// BackfillWireManager answers usage.backfill.status and usage.backfill RPC calls over a pipe.
type BackfillWireManager struct {
	Answers       io.Writer
	Since, Before int64
	Statuses      chan json.RawMessage
	Puts          chan json.RawMessage
}

// NewBackfillWireManager constructs a buffered stand-in for usage.backfill RPCs.
func NewBackfillWireManager(answers io.Writer, since, before int64) BackfillWireManager {
	return BackfillWireManager{
		Answers:  answers,
		Since:    since,
		Before:   before,
		Statuses: make(chan json.RawMessage, 2),
		Puts:     make(chan json.RawMessage, 8),
	}
}

func (w BackfillWireManager) Write(p []byte) (int, error) {
	var call struct {
		ID     string          `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(p, &call) != nil || call.Method == "" {
		return len(p), nil
	}
	reply := `{"id":"` + call.ID + `","error":{"message":"unknown method"}}`
	switch call.Method {
	case "usage.backfill.status":
		w.Statuses <- call.Params
		b, _ := json.Marshal(map[string]any{"done": true, "agents": map[string]any{
			"claude": map[string]any{"done": true},
			"codex":  map[string]any{"done": false, "since": w.Since, "before": w.Before},
		}})
		reply = `{"id":"` + call.ID + `","result":` + string(b) + `}`
	case "usage.backfill":
		w.Puts <- call.Params
		reply = `{"id":"` + call.ID + `","result":{"stored":1}}`
	}
	go func() { _, _ = w.Answers.Write([]byte(reply + "\n")) }()
	return len(p), nil
}

// DrainPuts collects all queued usage.backfill requests received so far.
func (w BackfillWireManager) DrainPuts() []json.RawMessage {
	var out []json.RawMessage
	for len(w.Puts) > 0 {
		out = append(out, <-w.Puts)
	}
	return out
}

// AssertZstPut verifies that usage.backfill.status advertised zst:true and the first usage.backfill put delivered
// zst:true, done:true, and a single bucket with wantReqs requests.
func AssertZstPut(t testing.TB, stRaw json.RawMessage, puts []json.RawMessage, wantReqs int) {
	t.Helper()
	var stReq struct {
		Zst bool `json:"zst"`
	}
	if err := json.Unmarshal(stRaw, &stReq); err != nil || !stReq.Zst || len(puts) == 0 {
		t.Fatalf("status=%s (%v) puts=%d", stRaw, err, len(puts))
	}
	var putReq struct {
		Zst     bool                `json:"zst"`
		Buckets []proto.UsageBucket `json:"buckets"`
		Done    bool                `json:"done"`
	}
	if err := json.Unmarshal(puts[0], &putReq); err != nil || !putReq.Zst || !putReq.Done || len(putReq.Buckets) != 1 || putReq.Buckets[0].Requests != wantReqs {
		t.Fatalf("put req = %s (%v)", puts[0], err)
	}
}

// OpenCounter counts file opens per path for verifying single-pass and skip behavior.
type OpenCounter struct {
	mu     sync.Mutex
	counts map[string]int64
}

// Wrap returns an open hook that increments c for every opened path before calling orig.
func (c *OpenCounter) Wrap(orig func(string) (*os.File, error)) func(string) (*os.File, error) {
	return func(name string) (*os.File, error) {
		c.mu.Lock()
		if c.counts == nil {
			c.counts = map[string]int64{}
		}
		c.counts[name]++
		c.mu.Unlock()
		return orig(name)
	}
}

// Count returns how many times name was opened since creation or the last Reset.
func (c *OpenCounter) Count(name string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[name]
}

// Reset clears all recorded open counts.
func (c *OpenCounter) Reset() {
	c.mu.Lock()
	clear(c.counts)
	c.mu.Unlock()
}

// LocalUsageHome configures an isolated temporary home and clears agent environment overrides
// for PrepareLocalUsage tests.
func LocalUsageHome(t testing.TB) string {
	t.Helper()
	home := t.TempDir()
	for name, value := range map[string]string{
		"HOME": home, "USERPROFILE": home, "PERSONA_HOME": filepath.Join(home, ".persona"),
		"PERSONA_NODE_SESSION_DIR": "", "CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude"),
		"T3CODE_HOME": "", "XDG_DATA_HOME": "", "PI_CODING_AGENT_DIR": "", "ANTIGRAVITY_CLI_CONFIG_DIR": "", "PERSONA_OPENCODE_DB": "",
	} {
		t.Setenv(name, value)
	}
	return home
}

// LocalUsageDir creates root/dirs... with 0700 permissions and returns the resulting path.
func LocalUsageDir(t testing.TB, root string, dirs ...string) string {
	t.Helper()
	dir := filepath.Join(append([]string{root}, dirs...)...)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// WriteLocalUsageFile creates parent directories and writes trimmed data plus a trailing newline.
func WriteLocalUsageFile(t testing.TB, path, data string) {
	t.Helper()
	LocalUsageDir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(strings.TrimSpace(data)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
