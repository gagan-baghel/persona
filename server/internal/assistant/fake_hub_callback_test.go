package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

// postFakeJudge sends one Messages-API-shaped request whose system prompt routes to the fake model's done-judge
// branch (the branch that invokes f.judgeBy). It returns the HTTP status code.
func postFakeJudge(t *testing.T, f *fakeHub, system, user string) int {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"system": system,
		"messages": []map[string]string{
			{"role": "user", "content": user},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Post(f.hello.Models.AI.BaseURL+"/v1/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST fake judge model: %v", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// The done-judge branch must invoke a test-supplied judgeBy callback only AFTER releasing f.mu. Test callbacks
// routinely call back into the fake hub (e.g. the #24995 mid-flight style flip calls Service.updateSettings,
// which reaches fakeHub.Hello and locks f.mu again); invoking the callback under the handler's lock is a
// non-reentrant self-deadlock. This fixture-level gate asserts both that the callback observes the mutex
// unlocked and that it can re-enter Hello. The end-to-end regression is
// TestMemoryDreamStyleLockNoChangeFailureAndMidFlightAbort's mid-flight subtest.
func TestFakeModelJudgeByRunsOutsideHubMutex(t *testing.T) {
	f := newFakeHub()
	f.fakeModel(t)

	jsonOnly := strings.TrimSpace(prompts.RenderJSONOnly(""))
	system := "You are the done judge for a memory-dreaming run.\n" + jsonOnly

	var stateMu sync.Mutex
	callbackSawLockHeld := false
	reentrantHelloOK := false

	f.judgeBy = func(string) string {
		// TryLock reports whether the handler still owns f.mu on this goroutine.
		if f.mu.TryLock() {
			f.mu.Unlock()
		} else {
			stateMu.Lock()
			callbackSawLockHeld = true
			stateMu.Unlock()
		}
		// Re-enter the fake hub the way the #24995 callback does through Service.updateSettings -> Hello.
		// Run it on another goroutine with a bounded wait so the old locked-callback code fails this test
		// quickly instead of hanging the whole package.
		done := make(chan error, 1)
		go func() {
			_, err := f.Hello(context.Background())
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				stateMu.Lock()
				reentrantHelloOK = true
				stateMu.Unlock()
			}
		case <-time.After(2 * time.Second):
		}
		return `{"no_change":false,"communication_style":""}`
	}

	if code := postFakeJudge(t, f, system, "judge this dream-style decision"); code != http.StatusOK {
		t.Fatalf("judge request status = %d, want 200", code)
	}
	stateMu.Lock()
	sawHeld, reentrant := callbackSawLockHeld, reentrantHelloOK
	stateMu.Unlock()
	if sawHeld {
		t.Fatal("judgeBy callback ran while the fake model handler still held f.mu; callbacks must run after unlock (#24995)")
	}
	if !reentrant {
		t.Fatal("judgeBy callback could not re-enter fakeHub.Hello within 2s; the fake hub mutex self-deadlocks (#24995)")
	}
	f.mu.Lock()
	judged := f.judged
	asked := len(f.judgeAsked)
	lastUser := ""
	if asked > 0 {
		lastUser = f.judgeAsked[asked-1]
	}
	f.mu.Unlock()
	if judged != 1 || asked != 1 {
		t.Fatalf("judge accounting: judged=%d judgeAsked=%d, want 1/1", judged, asked)
	}
	if lastUser != "judge this dream-style decision" {
		t.Fatalf("judge input = %q, want the first user message", lastUser)
	}
}

// Moving judgeBy outside the lock must preserve the judgeFails consumption semantics: a pending forced failure
// is decremented under the lock and still turns that one response into the fake's HTTP 400, after which the
// next call answers with the callback's reply (200).
func TestFakeModelJudgeByPreservesJudgeFailsOverride(t *testing.T) {
	f := newFakeHub()
	f.fakeModel(t)

	jsonOnly := strings.TrimSpace(prompts.RenderJSONOnly(""))
	system := "You are the done judge.\n" + jsonOnly

	calls := 0
	f.judgeFails = 1
	f.judgeBy = func(string) string {
		calls++
		return `{"no_change":false,"communication_style":"keep"}`
	}

	if code := postFakeJudge(t, f, system, "first call"); code != http.StatusBadRequest {
		t.Fatalf("forced judgeFails call status = %d, want 400", code)
	}
	if calls != 1 {
		t.Fatalf("judgeBy calls after forced-failure request = %d, want 1 (callback still runs, its verdict is overridden)", calls)
	}
	if code := postFakeJudge(t, f, system, "second call"); code != http.StatusOK {
		t.Fatalf("next call status = %d, want 200 after judgeFails was consumed", code)
	}
	if calls != 2 {
		t.Fatalf("judgeBy calls after second request = %d, want 2", calls)
	}
	f.mu.Lock()
	remaining := f.judgeFails
	f.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("judgeFails remaining = %d, want 0 (the forced failure is consumed exactly once)", remaining)
	}
}
