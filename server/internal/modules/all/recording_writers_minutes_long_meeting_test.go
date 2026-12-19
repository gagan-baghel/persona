//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	ai "github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

const minutesArtifactTotalRunes = 6000

// legacyThinkingModelAdapter wraps a kb.Model while exposing only JSONMax (hiding JSONMaxNoThinking),
// reproducing pre-fix callers that sent requests with thinking enabled by default.
type legacyThinkingModelAdapter struct {
	m kb.Model
}

func (a legacyThinkingModelAdapter) JSONMax(ctx context.Context, system, user string, maxTokens int, out any) error {
	return a.m.JSONMax(ctx, system, user, maxTokens, out)
}

var lineNumRe = regexp.MustCompile(`\[(\d+)\]\s+\d{2}:\d{2}:\d{2}`)

// TestLongMeetingWithSharedMaterialFailsBeforeFixAndSucceedsAfter reproduces a 45-minute meeting
// (~370 transcript segments plus a ~28 KB shared document) against a simulated reasoning-enabled model
// whose default thinking exhausts max_tokens. With the pre-fix path (thinking left enabled) it fails
// after MinutesTries and records MinutesFailTruncated + notifies MinutesFailed once; after regenerating
// with the fixed path (DisableThinking + bounded shared materials) it produces minutes with a
// materials-truncated note.
func TestLongMeetingWithSharedMaterialFailsBeforeFixAndSucceedsAfter(t *testing.T) {
	var (
		mu              sync.Mutex
		observedPrompts []string
		disabledCalls   int
		thinkingCalls   int
	)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/messages", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
			Thinking  *struct {
				Type string `json:"type"`
			} `json:"thinking"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		userPrompt := ""
		if len(body.Messages) > 0 {
			userPrompt = body.Messages[0].Content
		}
		mu.Lock()
		observedPrompts = append(observedPrompts, userPrompt)
		thinkingDisabled := body.Thinking != nil && body.Thinking.Type == "disabled"
		if thinkingDisabled {
			disabledCalls++
		} else {
			thinkingCalls++
		}
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if !thinkingDisabled {
			// Simulate extended thinking consuming the output budget and truncating the JSON reply.
			fmt.Fprintf(w, `{"model":"m-reason","content":[{"type":"thinking","thinking":%q},{"type":"text","text":"{\"title\":\"Weekly Sync\",\"points\":[{\"text\":\"truncated"}],"stop_reason":"max_tokens","usage":{"input_tokens":8300,"output_tokens":%d}}`,
				strings.Repeat("reasoning step ", 400), body.MaxTokens+1)
			return
		}

		// Thinking disabled: return concise grounded JSON citing the first visible line in the prompt.
		lineN := 1
		if m := lineNumRe.FindStringSubmatch(userPrompt); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				lineN = n
			}
		}
		reply := fmt.Sprintf(`{
			"title": "Synthetic Architecture Review",
			"attendees": ["Ada", "Bo"],
			"points": [{"text": "Reviewed release rollout milestones from shared spec.", "line": %d, "artifact": 1, "who": "Ada"}],
			"decisions": [{"text": "Keep bounded chunking for long meetings.", "line": %d}],
			"actions": [{"who": "Bo", "what": "Publish updated rollout checklist.", "by": "Friday", "line": %d}],
			"open": [{"text": "Confirm backup window.", "line": %d}]
		}`, lineN, lineN, lineN, lineN)
		fmt.Fprintf(w, `{"model":"m-reason","content":[{"type":"text","text":%q}],"stop_reason":"end_turn","usage":{"input_tokens":4200,"output_tokens":180}}`, reply)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	realClient := kb.NewModel(ai.Config{API: "messages", BaseURL: srv.URL, APIKey: "example-key", Model: "m-reason"})
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	kbEng := &kb.Engine{Store: store, Model: legacyThinkingModelAdapter{m: realClient}, Owner: "Owner"}
	e := newTestEngine(kbEng)

	var failedEvents []recordingwire.Recording
	e.OnMinutesFailed(func(_ context.Context, r recordingwire.Recording) {
		failedEvents = append(failedEvents, r)
	})

	start := time.Date(2026, 12, 8, 2, 30, 0, 0, time.UTC)
	ended := start.Add(45 * time.Minute)
	segs := make([]kbwire.RecordingSegment, 370)
	for i := range segs {
		at := float64(i) * 7.3
		segs[i] = kbwire.RecordingSegment{
			Start: at,
			End:   at + 6.5,
			Text:  fmt.Sprintf("Segment %03d: Ada and Bo discuss rollout phase %d, latency targets, and verification checks for the release.", i+1, (i%5)+1),
		}
	}
	u := recordingwire.RecordingUpload{
		Revision:  1,
		StartedAt: start,
		EndedAt:   &ended,
		Duration:  2700,
		Language:  "en",
		Device:    recordingwire.DeviceLark,
		Title:     "Synthetic Architecture Review",
		Segments:  segs,
		Complete:  true,
		Kind:      recordingwire.RecordingMeeting,
	}
	putRecording(t, e, recID, u, ended.Add(time.Minute))

	// Add a ~28 KB shared document plus a second large document to verify both per-artifact and aggregate caps.
	largeDoc := strings.Repeat("Milestone requirement details and rollout checklist entry. ", 500) // ~29 KB
	if _, _, err := e.ArtifactUpsert(recID, recordingwire.ArtifactUpsert{
		ID:      "art-doc-1",
		Kind:    recordingwire.ArtifactDoc,
		Source:  recordingwire.ArtifactSourceMagicShare,
		At:      120,
		Sharer:  "Ada",
		Title:   "Q4 Rollout Design Doc",
		URL:     "https://docs.example.com/q4-rollout",
		Content: largeDoc,
	}); err != nil {
		t.Fatalf("ArtifactUpsert 1: %v", err)
	}
	for i := 2; i <= 4; i++ {
		if _, _, err := e.ArtifactUpsert(recID, recordingwire.ArtifactUpsert{
			ID:      recordingwire.ArtifactID(fmt.Sprintf("art-doc-%d", i)),
			Kind:    recordingwire.ArtifactDoc,
			Source:  recordingwire.ArtifactSourceChat,
			At:      float64(i * 300),
			Sharer:  "Bo",
			Title:   fmt.Sprintf("Appendix %d", i),
			URL:     fmt.Sprintf("https://docs.example.com/appendix-%d", i),
			Content: strings.Repeat(fmt.Sprintf("Appendix %d background section text. ", i), 120),
		}); err != nil {
			t.Fatalf("ArtifactUpsert %d: %v", i, err)
		}
	}

	// Phase 1 (before fix): thinking stays enabled -> every try truncates at max_tokens until MinutesFailed.
	for attempt := 1; attempt <= recordingwire.MinutesTries; attempt++ {
		if wrote := e.WriteMinutes(context.Background(), 1); wrote != 0 {
			t.Fatalf("pre-fix attempt %d: wrote = %d, want 0", attempt, wrote)
		}
	}
	rec := recordingNow(t, e, recID)
	if rec.MinutesState != recordingwire.MinutesFailed {
		t.Fatalf("pre-fix MinutesState = %q, want failed", rec.MinutesState)
	}
	if rec.MinutesFails != recordingwire.MinutesTries {
		t.Fatalf("pre-fix MinutesFails = %d, want %d", rec.MinutesFails, recordingwire.MinutesTries)
	}
	if rec.MinutesFailReason != recordingwire.MinutesFailTruncated {
		t.Fatalf("pre-fix MinutesFailReason = %q, want %q", rec.MinutesFailReason, recordingwire.MinutesFailTruncated)
	}
	if len(failedEvents) != 1 {
		t.Fatalf("MinutesFailed callbacks = %d, want 1", len(failedEvents))
	}
	if failedEvents[0].MinutesFailReason != recordingwire.MinutesFailTruncated {
		t.Fatalf("callback reason = %q, want %q", failedEvents[0].MinutesFailReason, recordingwire.MinutesFailTruncated)
	}
	if thinkingCalls == 0 {
		t.Fatal("expected pre-fix phase to make thinking-enabled calls")
	}

	// Phase 2 (after fix): AskMinutes clears failure state/reason, realClient disables thinking -> minutes succeed.
	if err := e.AskMinutes(recID); err != nil {
		t.Fatalf("AskMinutes: %v", err)
	}
	rec = recordingNow(t, e, recID)
	if rec.MinutesState != recordingwire.MinutesPending || rec.MinutesFails != 0 || rec.MinutesFailReason != "" {
		t.Fatalf("after AskMinutes: state=%q fails=%d reason=%q", rec.MinutesState, rec.MinutesFails, rec.MinutesFailReason)
	}

	mu.Lock()
	promptStart := len(observedPrompts)
	mu.Unlock()

	kbEng.Model = realClient
	if wrote := e.WriteMinutes(context.Background(), 1); wrote != 1 {
		t.Fatalf("post-fix WriteMinutes = %d, want 1", wrote)
	}
	rec = recordingNow(t, e, recID)
	if rec.MinutesState != recordingwire.MinutesReady || rec.MinutesFailReason != "" {
		t.Fatalf("post-fix recording state=%q reason=%q, want ready / empty", rec.MinutesState, rec.MinutesFailReason)
	}
	if disabledCalls == 0 {
		t.Fatal("expected post-fix phase to disable thinking on the wire")
	}

	got, err := e.Store.ReadMinutes(recID)
	if err != nil {
		t.Fatalf("ReadMinutes: %v", err)
	}
	if !got.MaterialsTruncated {
		t.Fatal("expected MaterialsTruncated=true for ~28 KB shared material")
	}
	if !strings.Contains(got.Markdown, "Shared materials were trimmed") && !strings.Contains(got.Markdown, "分享材料内容较长") {
		t.Fatalf("minutes markdown missing shared-materials truncation notice:\n%s", got.Markdown)
	}
	if len(got.Points) == 0 || len(got.Decisions) == 0 || len(got.Actions) == 0 {
		t.Fatalf("expected non-empty minutes sections, got points=%d decisions=%d actions=%d", len(got.Points), len(got.Decisions), len(got.Actions))
	}

	// Verify aggregate shared-material prompt text stays bounded across all 4 documents while preserving all metadata.
	mu.Lock()
	postPrompts := append([]string(nil), observedPrompts[promptStart:]...)
	mu.Unlock()
	joined := strings.Join(postPrompts, "\n")
	for _, wantMeta := range []string{"Q4 Rollout Design Doc", "Appendix 2", "Appendix 3", "Appendix 4"} {
		if !strings.Contains(joined, wantMeta) {
			t.Errorf("post-fix prompts dropped artifact metadata %q", wantMeta)
		}
	}
	// Total raw artifact content was >40 KB; prompt size across all part calls must stay far below unclipped size.
	artRuneTotal := 0
	for _, line := range strings.Split(joined, "\n") {
		if strings.HasPrefix(line, "[M") {
			artRuneTotal += len([]rune(line))
		}
	}
	// 4 artifact metadata headers + at most minutesArtifactTotalRunes (6000) body runes.
	if artRuneTotal > minutesArtifactTotalRunes+1000 {
		t.Fatalf("shared material lines in prompts totaled %d runes, exceeds aggregate cap (%d + header margin)", artRuneTotal, minutesArtifactTotalRunes)
	}
}

// TestMinutesAdaptiveChunkHalfSplit verifies that when a model still hits ErrTruncated on a chunk
// (or on a single-call transcript, or during merge), writeMinutes halves the failing unit and succeeds.
func TestMinutesAdaptiveChunkHalfSplit(t *testing.T) {
	t.Run("single call truncates then splits into halves and merges", func(t *testing.T) {
		var calls int
		m := &funcModel{f: func(_ int, system, user string) (string, error) {
			calls++
			if strings.Contains(user, "Part 1 of 1") || strings.Count(user, "\n[") > 12 {
				return "", fmt.Errorf("reply cut: %w", ai.ErrTruncated)
			}
			lineN := 1
			if match := lineNumRe.FindStringSubmatch(user); len(match) == 2 {
				if n, err := strconv.Atoi(match[1]); err == nil && n > 0 {
					lineN = n
				}
			}
			return fmt.Sprintf(`{"title":"Split Sync","points":[{"text":"Discussed topic at line %d","line":%d}]}`, lineN, lineN), nil
		}}
		e := goldenEngine(t, m)
		start := time.Date(2026, 12, 8, 9, 0, 0, 0, goldenZone)
		texts := make([]string, 20)
		for i := range texts {
			texts[i] = fmt.Sprintf("Line %d discussing release plan details.", i+1)
		}
		putRecording(t, e, recID, meetingUpload(1, start, texts...), start.Add(5*time.Minute))
		if wrote := e.WriteMinutes(context.Background(), 1); wrote != 1 {
			t.Fatalf("WriteMinutes = %d, want 1", wrote)
		}
		if calls < 4 {
			t.Fatalf("expected initial truncated call + 2 halves + merge (>=4 calls), got %d", calls)
		}
		got, err := e.Store.ReadMinutes(recID)
		if err != nil {
			t.Fatalf("ReadMinutes: %v", err)
		}
		if len(got.Points) == 0 {
			t.Fatal("expected points after adaptive split")
		}
	})

	t.Run("merge truncation retries with halved items per part", func(t *testing.T) {
		var firstSystem string
		mergeCalls := 0
		m := &funcModel{f: func(_ int, system, user string) (string, error) {
			if firstSystem == "" {
				firstSystem = system
			}
			if system != firstSystem {
				mergeCalls++
				if mergeCalls == 1 {
					return "", fmt.Errorf("merge cut: %w", ai.ErrTruncated)
				}
				return `{"title":"Merged Sync","points":[{"text":"Merged point","line":1}]}`, nil
			}
			lineN := 1
			if match := lineNumRe.FindStringSubmatch(user); len(match) == 2 {
				if n, err := strconv.Atoi(match[1]); err == nil && n > 0 {
					lineN = n
				}
			}
			var pts []string
			for j := 0; j < 10; j++ {
				pts = append(pts, fmt.Sprintf(`{"text":"Point %d from line %d","line":%d}`, j+1, lineN, lineN))
			}
			return fmt.Sprintf(`{"title":"Chunk Sync","points":[%s]}`, strings.Join(pts, ",")), nil
		}}
		e := goldenEngine(t, m)
		writers.SetMinutesLimitsForTest(e.Writers, 200, 150)
		start := time.Date(2026, 12, 8, 9, 0, 0, 0, goldenZone)
		texts := make([]string, 10)
		for i := range texts {
			texts[i] = fmt.Sprintf("Detailed architecture discussion line %d with enough text to split chunks.", i+1)
		}
		putRecording(t, e, recID, meetingUpload(1, start, texts...), start.Add(5*time.Minute))
		if wrote := e.WriteMinutes(context.Background(), 1); wrote != 1 {
			t.Fatalf("WriteMinutes = %d, want 1", wrote)
		}
		if mergeCalls != 2 {
			t.Fatalf("mergeCalls = %d, want 2 (initial truncation + halved retry)", mergeCalls)
		}
	})
}

func TestMinutesFailReasonsAndCallbackOnce(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		reason recordingwire.MinutesFailReason
	}{
		{name: "truncated", err: fmt.Errorf("cut: %w", ai.ErrTruncated), reason: recordingwire.MinutesFailTruncated},
		{name: "refused", err: ai.ErrRefused, reason: recordingwire.MinutesFailRefused},
		{name: "unusable", err: ai.ErrNoObject, reason: recordingwire.MinutesFailUnusable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &funcModel{f: func(int, string, string) (string, error) { return "", tc.err }}
			e := goldenEngine(t, m)
			var callbacks []recordingwire.Recording
			e.OnMinutesFailed(func(_ context.Context, r recordingwire.Recording) { callbacks = append(callbacks, r) })
			start := time.Date(2026, 12, 8, 9, 0, 0, 0, goldenZone)
			putRecording(t, e, recID, meetingUpload(1, start, "Single line meeting."), start.Add(time.Minute))

			for i := 1; i < recordingwire.MinutesTries; i++ {
				e.WriteMinutes(context.Background(), 1)
				r := recordingNow(t, e, recID)
				if r.MinutesState != recordingwire.MinutesPending || r.MinutesFailReason != "" {
					t.Fatalf("attempt %d: state=%q reason=%q, want pending/empty", i, r.MinutesState, r.MinutesFailReason)
				}
				if len(callbacks) != 0 {
					t.Fatalf("attempt %d: premature callback", i)
				}
			}
			e.WriteMinutes(context.Background(), 1)
			r := recordingNow(t, e, recID)
			if r.MinutesState != recordingwire.MinutesFailed || r.MinutesFailReason != tc.reason {
				t.Fatalf("terminal state=%q reason=%q, want failed/%q", r.MinutesState, r.MinutesFailReason, tc.reason)
			}
			if len(callbacks) != 1 || callbacks[0].MinutesFailReason != tc.reason {
				t.Fatalf("callbacks = %+v, want 1 with reason %q", callbacks, tc.reason)
			}
			// Extra round does not re-notify while still failed.
			e.WriteMinutes(context.Background(), 1)
			if len(callbacks) != 1 {
				t.Fatalf("callbacks after extra round = %d, want 1", len(callbacks))
			}
		})
	}

	t.Run("timeout exhausts tries and records MinutesFailTimeout", func(t *testing.T) {
		m := &funcModel{f: func(int, string, string) (string, error) { return "", context.DeadlineExceeded }}
		e := goldenEngine(t, m)
		var callbacks []recordingwire.Recording
		e.OnMinutesFailed(func(_ context.Context, r recordingwire.Recording) { callbacks = append(callbacks, r) })
		now := time.Date(2026, 12, 8, 9, 0, 0, 0, goldenZone)
		e.SetClock(func() time.Time { return now })
		putRecording(t, e, recID, meetingUpload(1, now.Add(-time.Minute), "Line one."), now)

		for i := 1; i <= recordingwire.MinutesTimeoutTries; i++ {
			e.WriteMinutes(context.Background(), 1)
			r := recordingNow(t, e, recID)
			if i < recordingwire.MinutesTimeoutTries {
				if r.MinutesState != recordingwire.MinutesPending || r.MinutesFailReason != "" {
					t.Fatalf("timeout %d: state=%q reason=%q", i, r.MinutesState, r.MinutesFailReason)
				}
				now = r.MinutesRetryAt.Add(time.Second)
			}
		}
		r := recordingNow(t, e, recID)
		if r.MinutesState != recordingwire.MinutesFailed || r.MinutesFailReason != recordingwire.MinutesFailTimeout {
			t.Fatalf("after timeouts: state=%q reason=%q, want failed/timeout", r.MinutesState, r.MinutesFailReason)
		}
		if len(callbacks) != 1 || callbacks[0].MinutesFailReason != recordingwire.MinutesFailTimeout {
			t.Fatalf("callbacks = %+v, want 1 timeout", callbacks)
		}
	})
}
