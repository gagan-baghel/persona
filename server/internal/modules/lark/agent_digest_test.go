package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// digestTestService is the module on a bot that can post, with a clock the test moves.
func digestTestService(t *testing.T, now *time.Time) (*Service, *fakeHub) {
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
			PublicURL: "https://hub.example", Features: FeishuFeatures{Main: true, Cards: true, Pushes: true, AgentDone: true}}, nil
	})
	n := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		n++
		return map[string]any{"message_id": "om_done_" + strconv.Itoa(n)}, nil
	})
	f.answerApp(AppFeishu, FeishuUpdateCard, func(json.RawMessage) (any, error) { return map[string]any{}, nil })
	s := newTestService(t, f)
	s.chans.now = func() time.Time { return *now }
	return s, f
}

func digestView(head, text string, session string) func(context.Context) (assistantwire.LarkAgentDone, bool) {
	return func(context.Context) (assistantwire.LarkAgentDone, bool) {
		return assistantwire.LarkAgentDone{Head: head, Text: text, Place: "Mac", Secondary: "dev", ThreadTitle: "Claude"}, true
	}
}

func TestAgentDoneDigestCoalescesNormalCompletions(t *testing.T) {
	now := time.Unix(10_000, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer
	to := assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}

	layer.AgentDone(to, digestView("修登录", "改好了", "s1")) // first: its own card
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 1 {
		t.Fatalf("first completion posted %d cards, want 1", len(posts))
	}
	if card, _ := posts[0]["card"].(string); !strings.Contains(card, `"title":{"tag":"plain_text","content":"修登录"}`) {
		t.Fatalf("first card is not the single-agent card:\n%s", card)
	}
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 0 {
		t.Fatalf("first completion updated %d cards, want none", got)
	}

	now = now.Add(time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("修导出", "也改好了", "s2"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("second completion posted %d cards, want still 1", got)
	}
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 1 {
		t.Fatalf("second completion updated %d cards, want 1", len(updates))
	}
	card, _ := updates[0]["card"].(string)
	assertDigestCardTitle(t, card, 2)
	for _, s := range []string{"修登录", "修导出", "https://hub.example/persona/s2"} {
		if !strings.Contains(card, s) {
			t.Fatalf("digest card missing %q:\n%s", s, card)
		}
	}
	if updates[0]["message_id"] != "om_done_1" {
		t.Fatalf("digest edited %v, want the first card", updates[0]["message_id"])
	}

	// A failed turn is not routine: it goes out at once as its own card.
	now = now.Add(time.Minute)
	layer.AgentDone(to, func(context.Context) (assistantwire.LarkAgentDone, bool) {
		return assistantwire.LarkAgentDone{Head: "⚠️修登录", Text: "失败了", Place: "Mac", Secondary: "dev", ThreadTitle: "Claude", Failed: true}, true
	})
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
		t.Fatalf("failure posted %d cards total, want 2", got)
	}

	// Another routine completion still joins the open digest, and after the window a new one starts a new card.
	now = now.Add(time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s3"}, digestView("修测试", "好了", "s3"))
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 2 {
		t.Fatalf("third normal completion updated %d cards, want 2", got)
	}
	now = now.Add(agentDigestWindow)
	layer.AgentDone(to, digestView("修部署", "好了", "s1"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 3 {
		t.Fatalf("completion after the window posted %d cards total, want 3", got)
	}
}

func assertDigestCardTitle(t *testing.T, cardJSON string, wantCount int) {
	t.Helper()
	var parsed struct {
		Header struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
		} `json:"header"`
	}
	if err := json.Unmarshal([]byte(cardJSON), &parsed); err != nil {
		t.Fatalf("unmarshal digest card JSON: %v\n%s", err, cardJSON)
	}
	want := i18n.T("", "assistant-feishu_cards.agent_digest_title") + " · " + strconv.Itoa(wantCount)
	if parsed.Header.Title.Content != want {
		t.Fatalf("digest card title = %q, want %q\n%s", parsed.Header.Title.Content, want, cardJSON)
	}
}

func assertDigestThreadTarget(t *testing.T, s *Service, messageID string, wantKind string) {
	t.Helper()
	b := s.chat().fbot()
	b.mu.Lock()
	th := b.st.Threads[messageID]
	b.mu.Unlock()
	if th == nil || th.Target.Kind != wantKind {
		t.Fatalf("thread for %s = %+v, want kind %q", messageID, th, wantKind)
	}
}

func TestAgentDoneDigestRenotifiesAfterInterval(t *testing.T) {
	now := time.Unix(20_000, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer

	// First completion opens the window with a single-agent card (om_done_1).
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("fix login", "done 1", "s1"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("first completion posted %d cards, want 1", got)
	}
	assertDigestThreadTarget(t, s, "om_done_1", targetAgent)

	// Within agentDigestRenotify, the second completion silently edits om_done_1.
	now = now.Add(5 * time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("fix export", "done 2", "s2"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("second completion within renotify interval posted %d cards, want 1", got)
	}
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 1 || updates[0]["message_id"] != "om_done_1" {
		t.Fatalf("second completion updates = %v, want 1 update to om_done_1", updates)
	}
	if card, _ := updates[0]["card"].(string); card != "" {
		assertDigestCardTitle(t, card, 2)
	}

	// Past agentDigestRenotify (+11m from om_done_1), post a fresh summary card (om_done_2) instead of editing.
	now = now.Add(6 * time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s3"}, digestView("fix tests", "done 3", "s3"))
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("renotify completion posted %d cards total, want 2", len(posts))
	}
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 1 {
		t.Fatalf("renotify completion unexpectedly updated card (count=%d, want 1)", got)
	}
	card2, _ := posts[1]["card"].(string)
	assertDigestCardTitle(t, card2, 3)
	for _, want := range []string{"fix login", "fix export", "fix tests"} {
		if !strings.Contains(card2, want) {
			t.Fatalf("renotify digest card missing %q:\n%s", want, card2)
		}
	}
	assertDigestThreadTarget(t, s, "om_done_2", targetMain)

	// Next completion within agentDigestRenotify of om_done_2 edits om_done_2, not om_done_1.
	now = now.Add(time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s4"}, digestView("fix docs", "done 4", "s4"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
		t.Fatalf("completion after renotify posted %d cards total, want still 2", got)
	}
	updates = f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 2 {
		t.Fatalf("completion after renotify updated %d cards total, want 2", len(updates))
	}
	if updates[1]["message_id"] != "om_done_2" {
		t.Fatalf("update after renotify targeted %v, want om_done_2", updates[1]["message_id"])
	}
	cardUpdate2, _ := updates[1]["card"].(string)
	assertDigestCardTitle(t, cardUpdate2, 4)
	if !strings.Contains(cardUpdate2, "fix docs") {
		t.Fatalf("updated om_done_2 card missing new entry:\n%s", cardUpdate2)
	}

	// Another agentDigestRenotify later (still inside the 30m window), renotify posts om_done_3.
	now = now.Add(agentDigestRenotify)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s5"}, digestView("fix lint", "done 5", "s5"))
	posts = f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 3 {
		t.Fatalf("second renotify cycle posted %d cards total, want 3", len(posts))
	}
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 2 {
		t.Fatalf("second renotify cycle unexpectedly updated card (count=%d, want 2)", got)
	}
	card3, _ := posts[2]["card"].(string)
	assertDigestCardTitle(t, card3, 5)

	// Once the 30m window expires from the initial open time, start a new single-agent card.
	now = time.Unix(20_000, 0).Add(agentDigestWindow)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s6"}, digestView("fresh deploy", "done 6", "s6"))
	posts = f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 4 {
		t.Fatalf("post-window completion posted %d cards total, want 4", len(posts))
	}
	if card, _ := posts[3]["card"].(string); !strings.Contains(card, `"title":{"tag":"plain_text","content":"fresh deploy"}`) {
		t.Fatalf("post-window card is not a single-agent card:\n%s", card)
	}
}

func TestAgentDoneDigestRepostsWhenCardGone(t *testing.T) {
	t.Run("repost succeeds and subsequent updates follow new card", func(t *testing.T) {
		now := time.Unix(30_000, 0)
		s, f := digestTestService(t, &now)
		f.answerApp(AppFeishu, FeishuUpdateCard, func(raw json.RawMessage) (any, error) {
			var p map[string]any
			_ = json.Unmarshal(raw, &p)
			if p["message_id"] == "om_done_1" {
				return nil, fmt.Errorf("feishu update card: 230011 The message has been withdrawn")
			}
			return map[string]any{}, nil
		})
		layer := s.layer

		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("task one", "ok 1", "s1"))
		now = now.Add(2 * time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("task two", "ok 2", "s2"))

		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 2 {
			t.Fatalf("gone card reposted %d cards total, want 2", len(posts))
		}
		card2, _ := posts[1]["card"].(string)
		assertDigestCardTitle(t, card2, 2)
		for _, want := range []string{"task one", "task two"} {
			if !strings.Contains(card2, want) {
				t.Fatalf("reposted digest card missing %q:\n%s", want, card2)
			}
		}
		assertDigestThreadTarget(t, s, "om_done_2", targetMain)

		// Next completion edits the replacement card om_done_2 rather than the gone om_done_1.
		now = now.Add(time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s3"}, digestView("task three", "ok 3", "s3"))
		if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
			t.Fatalf("third completion posted %d cards total, want still 2", got)
		}
		updates := f.appParams(AppFeishu, FeishuUpdateCard)
		if len(updates) != 2 || updates[1]["message_id"] != "om_done_2" {
			t.Fatalf("updates = %v, want second update to target om_done_2", updates)
		}
		cardUpdate2, _ := updates[1]["card"].(string)
		assertDigestCardTitle(t, cardUpdate2, 3)
	})

	t.Run("repost failure after gone clears messageID so next completion posts directly", func(t *testing.T) {
		now := time.Unix(35_000, 0)
		s, f := digestTestService(t, &now)
		postCalls := 0
		f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
			postCalls++
			if postCalls == 2 {
				return nil, errors.New("temporary post failure")
			}
			return map[string]any{"message_id": "om_done_" + strconv.Itoa(postCalls)}, nil
		})
		f.answerApp(AppFeishu, FeishuUpdateCard, func(raw json.RawMessage) (any, error) {
			var p map[string]any
			_ = json.Unmarshal(raw, &p)
			if p["message_id"] == "om_done_1" {
				return nil, fmt.Errorf("feishu update card: 230110 deleted")
			}
			return map[string]any{}, nil
		})
		layer := s.layer

		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("task one", "ok 1", "s1"))
		now = now.Add(2 * time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("task two", "ok 2", "s2"))
		if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 1 {
			t.Fatalf("update calls = %d, want 1", got)
		}

		// Because om_done_1 was forgotten on MessageGone, the next completion skips update and posts directly.
		now = now.Add(time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s3"}, digestView("task three", "ok 3", "s3"))
		if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 1 {
			t.Fatalf("completion after gone+repost-failure still tried update (count=%d, want 1)", got)
		}
		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 3 {
			t.Fatalf("post calls = %d, want 3", len(posts))
		}
		card3, _ := posts[2]["card"].(string)
		assertDigestCardTitle(t, card3, 3)
	})
}

func TestAgentDoneDigestFallsBackToPostOnUpdateError(t *testing.T) {
	now := time.Unix(40_000, 0)
	s, f := digestTestService(t, &now)
	f.answerApp(AppFeishu, FeishuUpdateCard, func(raw json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if p["message_id"] == "om_done_1" {
			return nil, errors.New("feishu update card: 500 internal error")
		}
		return map[string]any{}, nil
	})
	layer := s.layer

	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("build api", "ok 1", "s1"))

	// Update on om_done_1 fails with a non-MessageGone error: fall back to posting om_done_2.
	now = now.Add(2 * time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("build web", "ok 2", "s2"))
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("fallback posted %d cards total, want 2", len(posts))
	}
	card2, _ := posts[1]["card"].(string)
	assertDigestCardTitle(t, card2, 2)
	for _, want := range []string{"build api", "build web"} {
		if !strings.Contains(card2, want) {
			t.Fatalf("fallback digest card missing %q:\n%s", want, card2)
		}
	}
	assertDigestThreadTarget(t, s, "om_done_2", targetMain)

	// Subsequent completion edits om_done_2, and the renotify timer counts from om_done_2 (+2m), not om_done_1 (0m).
	now = now.Add(9 * time.Minute) // +11m from om_done_1, +9m from om_done_2 (< 10m)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s3"}, digestView("build cli", "ok 3", "s3"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
		t.Fatalf("completion 9m after fallback card posted %d cards total, want still 2", got)
	}
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 2 || updates[1]["message_id"] != "om_done_2" {
		t.Fatalf("updates = %v, want second update to target om_done_2", updates)
	}
	cardUpdate2, _ := updates[1]["card"].(string)
	assertDigestCardTitle(t, cardUpdate2, 3)

	// Once agentDigestRenotify elapses from the fallback post time (+12m total, +10m from om_done_2), renotify posts om_done_3.
	now = now.Add(time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s4"}, digestView("build ios", "ok 4", "s4"))
	posts = f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 3 {
		t.Fatalf("completion 10m after fallback card posted %d cards total, want 3", len(posts))
	}
	card3, _ := posts[2]["card"].(string)
	assertDigestCardTitle(t, card3, 4)
}

func TestAgentDoneDigestRateLimitedUpdateSkipsFallbackPost(t *testing.T) {
	now := time.Unix(42_000, 0)
	s, f := digestTestService(t, &now)
	updateCalls := 0
	f.answerApp(AppFeishu, FeishuUpdateCard, func(json.RawMessage) (any, error) {
		updateCalls++
		if updateCalls == 1 {
			return nil, fmt.Errorf("feishu update card: 230020 The message is updated too often")
		}
		return map[string]any{}, nil
	})
	layer := s.layer

	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("task one", "ok 1", "s1"))
	now = now.Add(time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("task two", "ok 2", "s2"))

	// Rate-limited update must not trigger a fallback post.
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("rate-limited update posted %d cards total, want 1", got)
	}
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 1 {
		t.Fatalf("update calls = %d, want 1", got)
	}

	// Tracked messageID is retained, so the next completion updates om_done_1 with all 3 entries.
	now = now.Add(time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s3"}, digestView("task three", "ok 3", "s3"))
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("third completion posted %d cards total, want still 1", got)
	}
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 2 || updates[1]["message_id"] != "om_done_1" {
		t.Fatalf("updates = %v, want second update to target om_done_1", updates)
	}
	card, _ := updates[1]["card"].(string)
	assertDigestCardTitle(t, card, 3)
	for _, want := range []string{"task one", "task two", "task three"} {
		if !strings.Contains(card, want) {
			t.Fatalf("updated digest card missing %q:\n%s", want, card)
		}
	}
}

func TestAgentDoneDigestFirstPostFailurePreservesEntry(t *testing.T) {
	now := time.Unix(44_000, 0)
	s, f := digestTestService(t, &now)
	postCalls := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		postCalls++
		if postCalls == 1 {
			return nil, errors.New("temporary post failure")
		}
		return map[string]any{"message_id": "om_done_" + strconv.Itoa(postCalls)}, nil
	})
	layer := s.layer

	// First completion fails to post: messageID remains empty, but entry s1 stays in the window.
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("first job", "first result", "s1"))
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 0 {
		t.Fatalf("first completion updated %d cards, want 0", got)
	}

	// Second completion posts a summary card directly containing both first job and second job.
	now = now.Add(time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("second job", "second result", "s2"))
	if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 0 {
		t.Fatalf("second completion after failed first post tried %d updates, want 0", got)
	}
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("post calls = %d, want 2", len(posts))
	}
	card2, _ := posts[1]["card"].(string)
	assertDigestCardTitle(t, card2, 2)
	for _, want := range []string{"first job", "first result", "second job", "second result"} {
		if !strings.Contains(card2, want) {
			t.Fatalf("summary card after failed first post missing %q:\n%s", want, card2)
		}
	}
	assertDigestThreadTarget(t, s, "om_done_2", targetMain)

	// Third completion updates the recorded summary card om_done_2.
	now = now.Add(time.Minute)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s3"}, digestView("third job", "third result", "s3"))
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 1 || updates[0]["message_id"] != "om_done_2" {
		t.Fatalf("updates = %v, want 1 update to om_done_2", updates)
	}
	cardUpdate, _ := updates[0]["card"].(string)
	assertDigestCardTitle(t, cardUpdate, 3)
}

func TestAgentDoneDigestKeepsLatestEntries(t *testing.T) {
	now := time.Unix(46_000, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer

	// Ten completions within agentDigestRenotify: 1 initial post + 9 edits.
	for i := range 10 {
		if i > 0 {
			now = now.Add(30 * time.Second)
		}
		id := "s" + strconv.Itoa(i)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: id}, digestView("job "+id, "done "+id, id))
	}

	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("ten completions within renotify interval posted %d cards, want 1", got)
	}
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 9 {
		t.Fatalf("ten completions updated %d cards, want 9", len(updates))
	}
	lastCard, _ := updates[len(updates)-1]["card"].(string)
	assertDigestCardTitle(t, lastCard, 10)
	wantMore := i18n.T("", "assistant-feishu_cards.agent_digest_more", i18n.Args{"more": 2})
	if !strings.Contains(lastCard, wantMore) {
		t.Fatalf("digest card missing more note %q:\n%s", wantMore, lastCard)
	}
	for i := 2; i < 10; i++ {
		want := "job s" + strconv.Itoa(i)
		if !strings.Contains(lastCard, want) {
			t.Fatalf("digest card missing recent entry %q:\n%s", want, lastCard)
		}
	}
	for i := range 2 {
		dropped := "job s" + strconv.Itoa(i)
		if strings.Contains(lastCard, dropped) {
			t.Fatalf("digest card still contains dropped oldest entry %q:\n%s", dropped, lastCard)
		}
	}

	// Renotify post also carries the latest 8 entries in both card JSON and plain-text fallback.
	now = now.Add(agentDigestRenotify)
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s10"}, digestView("job s10", "done s10", "s10"))
	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("renotify after 10 completions posted %d cards, want 2", len(posts))
	}
	reCard, _ := posts[1]["card"].(string)
	reFallback, _ := posts[1]["fallback"].(string)
	assertDigestCardTitle(t, reCard, 11)
	wantMore3 := i18n.T("", "assistant-feishu_cards.agent_digest_more", i18n.Args{"more": 3})
	for _, text := range []string{reCard, reFallback} {
		if !strings.Contains(text, "job s10") || !strings.Contains(text, "job s3") {
			t.Fatalf("renotify payload missing latest entries:\n%s", text)
		}
		if strings.Contains(text, "job s0") || strings.Contains(text, "job s2") {
			t.Fatalf("renotify payload still contains dropped old entry:\n%s", text)
		}
		if !strings.Contains(text, wantMore3) {
			t.Fatalf("renotify payload missing more note %q:\n%s", wantMore3, text)
		}
	}
}

func TestAgentDoneDigestTrailingFlush(t *testing.T) {
	t.Run("flushes edited digest after burst stops", func(t *testing.T) {
		now := time.Unix(48_000, 0)
		s, f := digestTestService(t, &now)
		layer := s.layer

		// Single completion is already notified by its own card; firing its timer must not repost.
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("fix login", "done 1", "s1"))
		s.fireLater()
		if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
			t.Fatalf("firing timer after single completion posted %d cards, want 1", got)
		}

		// Second completion silently edits om_done_1; firing trailing timer posts 1 closing summary card.
		now = now.Add(time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("fix export", "done 2", "s2"))
		if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 1 {
			t.Fatalf("second completion updated %d cards, want 1", got)
		}
		now = now.Add(agentDigestRenotify)
		s.fireLater()

		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 2 {
			t.Fatalf("trailing flush posted %d cards total, want 2", len(posts))
		}
		card2, _ := posts[1]["card"].(string)
		assertDigestCardTitle(t, card2, 2)
		for _, want := range []string{"fix login", "fix export"} {
			if !strings.Contains(card2, want) {
				t.Fatalf("flushed digest card missing %q:\n%s", want, card2)
			}
		}
		assertDigestThreadTarget(t, s, "om_done_2", targetMain)

		// Flush itself must not arm another timer while idle.
		s.fireLater()
		if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
			t.Fatalf("second fireLater after flush posted %d cards total, want still 2", got)
		}
	})

	t.Run("debounces repeated edits so only latest generation flushes", func(t *testing.T) {
		now := time.Unix(48_500, 0)
		s, f := digestTestService(t, &now)
		layer := s.layer

		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("fix login", "done 1", "s1"))
		now = now.Add(time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("fix export", "done 2", "s2"))
		now = now.Add(time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s3"}, digestView("fix tests", "done 3", "s3"))

		// Old and new callbacks are all queued in PostLater; firing twice must post only once.
		now = now.Add(agentDigestRenotify)
		s.fireLater()
		s.fireLater()

		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 2 {
			t.Fatalf("debounced trailing flush posted %d cards total, want 2", len(posts))
		}
		card2, _ := posts[1]["card"].(string)
		assertDigestCardTitle(t, card2, 3)
		for _, want := range []string{"fix login", "fix export", "fix tests"} {
			if !strings.Contains(card2, want) {
				t.Fatalf("debounced flush card missing %q:\n%s", want, card2)
			}
		}
		assertDigestThreadTarget(t, s, "om_done_2", targetMain)
	})

	t.Run("stale timer after arrival-driven renotify is a no-op", func(t *testing.T) {
		now := time.Unix(49_000, 0)
		s, f := digestTestService(t, &now)
		layer := s.layer

		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("fix login", "done 1", "s1"))
		now = now.Add(5 * time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("fix export", "done 2", "s2"))

		// Arrival-driven renotify swaps the tracked card to om_done_2.
		now = now.Add(6 * time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s3"}, digestView("fix tests", "done 3", "s3"))
		if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
			t.Fatalf("arrival-driven renotify posted %d cards total, want 2", got)
		}

		// Firing all previously armed timers (including om_done_1's) must be a no-op.
		s.fireLater()
		if got := len(f.appParams(AppFeishu, FeishuPost)); got != 2 {
			t.Fatalf("stale timers after renotify posted %d cards total, want still 2", got)
		}
	})
}

func TestAgentDoneDigestConcurrentSafe(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(50_000, 0)
	s, f := digestTestService(t, &now)
	s.chans.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	layer := s.layer

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			mu.Lock()
			if i == 4 {
				now = now.Add(agentDigestRenotify + time.Minute)
			}
			mu.Unlock()
			id := "s" + strconv.Itoa(i)
			layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: id}, digestView("job "+id, "done", id))
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 4 {
			s.fireLater()
			time.Sleep(time.Millisecond) // sleep-ok: let the timer-firing goroutine interleave with concurrent AgentDone calls under -race
		}
	}()
	wg.Wait()
	s.fireLater()

	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) == 0 {
		t.Fatalf("concurrent completions posted 0 cards, want at least 1")
	}
	if len(posts) > 8 {
		t.Fatalf("concurrent completions posted %d cards, want at most 8", len(posts))
	}
	if total := layer.done.windowTotal(agentDigestKey); total != 8 {
		t.Fatalf("concurrent completions total = %d, want 8", total)
	}
}

func TestAgentDoneDigestSerializesRenotifyBoundary(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(60_000, 0)
	s, f := digestTestService(t, &now)
	s.chans.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	var postCount int
	var postMu sync.Mutex
	f.answerAppBlocking(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		time.Sleep(2 * time.Millisecond) // sleep-ok: simulate Feishu post latency to exercise postMu serialization ordering
		postMu.Lock()
		postCount++
		n := postCount
		postMu.Unlock()
		return map[string]any{"message_id": "om_done_" + strconv.Itoa(n)}, nil
	})
	layer := s.layer

	// Open the window with the first card (om_done_1), then jump past agentDigestRenotify.
	layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s0"}, digestView("job s0", "done", "s0"))
	mu.Lock()
	now = now.Add(agentDigestRenotify + time.Minute)
	mu.Unlock()

	// 8 concurrent completions arrive right at the renotify boundary: postMu must serialize them
	// into exactly 1 renotify post (om_done_2) and 7 ordered edits to om_done_2.
	var wg sync.WaitGroup
	for i := 1; i <= 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := "s" + strconv.Itoa(i)
			layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: id}, digestView("job "+id, "done", id))
		}(i)
	}
	wg.Wait()

	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 2 {
		t.Fatalf("concurrent renotify boundary posted %d cards total, want 2", len(posts))
	}
	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 7 {
		t.Fatalf("concurrent renotify boundary updated %d cards, want 7", len(updates))
	}
	for i, u := range updates {
		if u["message_id"] != "om_done_2" {
			t.Fatalf("update[%d] targeted %v, want om_done_2", i, u["message_id"])
		}
		card, _ := u["card"].(string)
		// Strict serialization guarantees monotonic counts: 3, 4, ..., 9.
		assertDigestCardTitle(t, card, i+3)
	}
	assertDigestThreadTarget(t, s, "om_done_2", targetMain)
}
