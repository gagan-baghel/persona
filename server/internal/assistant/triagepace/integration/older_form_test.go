package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/connector"
)

// sayAsIs adds a message written as rawLine, as the connector gives it, with sender and preview unless mine (the owner's).
func sayAsIs(c *convo, at time.Time, sender, preview, rawLine string, mine bool) {
	c.pos++
	if c.first == "" {
		c.first, c.started = strconv.Itoa(c.pos), at
	}
	c.lines = append(c.lines, rawLine)
	if !mine {
		c.preview, c.sender, c.at, c.last = preview, sender, at, c.pos
	}
}

// callInboxAPI calls the assistant's API with an optional JSON body: its status and JSON answer.
func callInboxAPI(t *testing.T, svc *assistant.Service, method, path, body string) (int, map[string]any) {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
	}
	return rec.Code, out
}

// A policy holds an item in "Needs you" only where it sets the item's tier: a lark-cli main-chat handoff under a chat
// policy with tier action and twin first waits the cooldown; a sender policy outranks a repository one, and a policy
// whose tier is cleared, or one grading FYI, sorts nothing at once, and FYI group chatter under it is kept by rule.
func TestAPolicySortsAtOnceOnlyWhereItSetsTheTier(t *testing.T) {
	t.Run("bot_handoff_under_chat_action_and_twin_first", func(t *testing.T) {
		e := newEnv(t, nil,
			assistant.InboxPolicy{ID: "p-bh", Source: "larkcli", Tag: connector.TagChat, Value: "oc_bh", Name: "BH", Tier: "action", Twin: assistant.TwinFirst},
		)
		e.model.set(func(m *model) { m.tier = func(string) string { return "action" } })
		bh := e.thread("larkcli", "oc_bh:handoff:1", "bot_handoff", "fyi")
		bh.tags = []connector.Tag{{Key: connector.TagChat, Value: "oc_bh", Name: "BH"}}
		bh.say(e.clock.Now(), "Alice", "initial handoff", msgOpt{})
		e.round()
		if row := e.item(bh); row.Tier != "action" || row.TriagedAt != row.Last {
			t.Fatalf("first sort: tier=%q triaged_at=%q last=%q", row.Tier, row.TriagedAt, row.Last)
		}

		// Inside cooldown: tierPolicy exempts larkcli+bot_handoff so Policy() must be false -> waits cooldown.
		e.clock.Advance(time.Minute)
		bh.say(e.clock.Now(), "Alice", "follow-up detail", msgOpt{})
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("bot_handoff inside cooldown under action+twin:first policy: got %d call(s), want 0", after-before)
		}

		// After cooldown: model sorts it (and if model returns fyi, applyPolicyTier must keep fyi, not raise to action).
		e.model.set(func(m *model) { m.tier = func(string) string { return "fyi" } })
		e.clock.Advance(10 * time.Minute)
		e.round()
		if row := e.item(bh); row.Tier != "fyi" || row.TriagedAt != row.Last {
			t.Errorf("bot_handoff after cooldown when model grades fyi: tier=%q triaged_at=%q last=%q, want fyi", row.Tier, row.TriagedAt, row.Last)
		}
	})

	t.Run("repo_policy_precedence_and_patch_transitions", func(t *testing.T) {
		e := newEnv(t, nil,
			assistant.InboxPolicy{ID: "p-repo", Source: "gh", Tag: connector.TagRepo, Value: "org/app", Name: "org/app", Tier: "action"},
			assistant.InboxPolicy{ID: "p-bot", Source: "gh", Tag: connector.TagSender, Value: "dependabot", Name: "dependabot", Tier: "fyi"},
		)
		pr := e.thread("gh", "org/app#42", "comment", "fyi")
		pr.tags = []connector.Tag{
			{Key: connector.TagRepo, Value: "org/app", Name: "org/app"},
			{Key: connector.TagSender, Value: "alice", Name: "alice"},
		}
		pr.say(e.clock.Now(), "alice", "opened PR", msgOpt{})
		e.round()
		if row := e.item(pr); row.Tier != "action" || row.TriagedAt != row.Last {
			t.Fatalf("first sort under repo=action: tier=%q triaged_at=%q last=%q", row.Tier, row.TriagedAt, row.Last)
		}

		// Inside cooldown, alice matches repo=action -> sorts at once.
		e.clock.Advance(time.Minute)
		pr.say(e.clock.Now(), "alice", "pushed fix", msgOpt{})
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before+1 {
			t.Errorf("repo=action held inside cooldown: got %d call(s), want 1", after-before)
		}

		// Inside cooldown, dependabot matches sender=fyi (sender > repo) -> must WAIT, not sort at once.
		e.clock.Advance(time.Minute)
		pr.tags = []connector.Tag{
			{Key: connector.TagRepo, Value: "org/app", Name: "org/app"},
			{Key: connector.TagSender, Value: "dependabot", Name: "dependabot"},
		}
		pr.say(e.clock.Now(), "dependabot", "bump deps", msgOpt{})
		before, _ = e.model.counts()
		e.round()
		after, _ = e.model.counts()
		if after != before {
			t.Errorf("sender=fyi overriding repo=action inside cooldown: got %d call(s), want 0", after-before)
		}

		// After cooldown, model sorts dependabot and sender=fyi downgrades tier to fyi.
		e.clock.Advance(10 * time.Minute)
		e.round()
		if row := e.item(pr); row.Tier != "fyi" || row.TriagedAt != row.Last {
			t.Fatalf("after cooldown under sender=fyi: tier=%q triaged_at=%q last=%q", row.Tier, row.TriagedAt, row.Last)
		}

		// Alice speaks again: repo=action puts it back in action at once.
		e.clock.Advance(time.Minute)
		pr.tags = []connector.Tag{
			{Key: connector.TagRepo, Value: "org/app", Name: "org/app"},
			{Key: connector.TagSender, Value: "alice", Name: "alice"},
		}
		pr.say(e.clock.Now(), "alice", "ready again", msgOpt{})
		e.round()
		if row := e.item(pr); row.Tier != "action" || row.TriagedAt != row.Last {
			t.Fatalf("alice back to action: tier=%q triaged_at=%q last=%q", row.Tier, row.TriagedAt, row.Last)
		}

		// PATCH p-repo to clear tier="" while setting twin="first": item stays action, but tierPolicy is nil -> must WAIT.
		code, out := callInboxAPI(t, e.svc, http.MethodPatch, "/api/v1/inbox/policies/p-repo",
			`{"tier":"","twin":"first"}`)
		if code != http.StatusOK {
			t.Fatalf("PATCH p-repo: status=%d body=%v", code, out)
		}
		e.clock.Advance(time.Minute)
		pr.say(e.clock.Now(), "alice", "follow-up after tier cleared", msgOpt{})
		before, _ = e.model.counts()
		e.round()
		after, _ = e.model.counts()
		if after != before {
			t.Errorf("after PATCH clearing tier to empty (twin=first): got %d call(s), want 0 (must wait cooldown)", after-before)
		}
	})

	t.Run("fyi_policy_matching_fyi_group_item_still_keeps_by_rule", func(t *testing.T) {
		e := newEnv(t, nil,
			assistant.InboxPolicy{ID: "p-chat-fyi", Source: "lark", Tag: connector.TagChat, Value: "fyi_room", Name: "FYI", Tier: "fyi"},
		)
		g := e.larkChat("fyi_room", "group", true)
		g.lark.SenderID = "ou_bob"
		g.say(e.clock.Now(), "Bob", "morning update", msgOpt{})
		e.round()
		if row := e.item(g); row.Tier != "fyi" || row.TriagedAt != row.Last {
			t.Fatalf("first sort: tier=%q triaged_at=%q last=%q", row.Tier, row.TriagedAt, row.Last)
		}

		// Ordinary chatter under chat=fyi when item is already fyi: p.Tier == it.Tier -> kept by rule (0 model calls).
		e.clock.Advance(time.Minute)
		g.say(e.clock.Now(), "Bob", "more status chatter", msgOpt{})
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("group chatter matching chat=fyi policy: got %d call(s), want 0 (kept by rule)", after-before)
		}
		if row := e.item(g); row.Tier != "fyi" || row.TriagedAt != row.Last {
			t.Errorf("group chatter matching chat=fyi: tier=%q triaged_at=%q last=%q (want kept by rule)", row.Tier, row.TriagedAt, row.Last)
		}
	})
}

// The plugin's older form through the Inbox's pacing: a reply to a colleague whose name has brackets, after the
// owner's message with no note, and a bracket-tagged or bulleted line in someone else's message are group chatter kept
// by rule inside the cooldown; a reply to the owner's message that forwards an earlier line is sorted at once.
func TestTheOlderFormInAGroupsPacing(t *testing.T) {
	t.Run("unnoted_owner_before_name_with_parens_must_not_call_model", func(t *testing.T) {
		e := newEnv(t, nil)
		g := e.larkChat("name_leak", "group", true)
		sayAsIs(g, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好", false)
		sayAsIs(g, e.clock.Now(), "", "", "我（10-30 07:55）：我也打个招呼", true)
		sayAsIs(g, e.clock.Now(), "张三 (Alex)", "今天下雨了", "张三 (Alex)（10-30 07:58）：今天下雨了 (id=a1)", false)
		e.round()
		if n, _ := e.model.counts(); n != 1 {
			t.Fatalf("first sort: got %d call(s), want 1", n)
		}

		// Inside cooldown, Wang Wu replies to Zhang San (Alex)'s message a1 (NOT the owner's).
		// Must be kept by rule with 0 model calls.
		e.clock.Advance(time.Minute)
		sayAsIs(g, e.clock.Now(), "王五", "是啊", "王五（10-30 08:01）：是啊 (id=a2, 回复 a1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("reply to '张三 (Alex)' a1 inside cooldown: got %d call(s), want 0 (unnoted owner line leaked onto colleague whose name has parens)", after-before)
		}
	})

	t.Run("bracket_forward_and_bullet_quote_must_not_call_model", func(t *testing.T) {
		e := newEnv(t, nil)
		g1 := e.larkChat("bracket_fwd", "group", true)
		g2 := e.larkChat("bullet_quote", "group", true)
		sayAsIs(g1, e.clock.Now(), "李四", "看一下这条转发日志",
			"李四（10-30 07:50）：看一下这条转发日志\n[转发] 我（10-30 07:45）：今天不发布了 (id=a1)", false)
		sayAsIs(g2, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好 (id=b0)", false)
		e.round()
		if n, _ := e.model.counts(); n != 2 {
			t.Fatalf("first sort: got %d call(s), want 2", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(g1, e.clock.Now(), "张三", "收到", "张三（10-30 08:01）：收到 (id=a2, 回复 a1)", false)
		sayAsIs(g2, e.clock.Now(), "李四", "昨天几条通知如下",
			"李四（10-30 07:55）：昨天几条通知如下\n• 张三（@了我）（10-30 07:45）：请看一下 (id=b1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("bracket-forward reply and bullet-quoted @-me inside cooldown: got %d call(s), want 0 (kept by rule)", after-before)
		}
	})

	t.Run("owner_forwards_earlier_older_line_reply_must_sort_at_once", func(t *testing.T) {
		e := newEnv(t, nil)
		g := e.larkChat("owner_fwd", "group", true)
		sayAsIs(g, e.clock.Now(), "李四", "大家好", "李四（10-30 08:50）：大家好 (id=a0)", false)
		sayAsIs(g, e.clock.Now(), "", "",
			"我（10-30 09:01）：转发一下王五的结论：\n王五（10-30 08:55）：今天不发布了 (id=a1)", true)
		e.round()
		if n, _ := e.model.counts(); n != 1 {
			t.Fatalf("first sort: got %d call(s), want 1", n)
		}

		// Inside cooldown, Zhang San replies to the owner's forwarded message a1 -> MUST sort at once (1 model call).
		e.clock.Advance(time.Minute)
		sayAsIs(g, e.clock.Now(), "张三", "收到，那我推迟到明天",
			"张三（10-30 09:02）：收到，那我推迟到明天 (id=a2, 回复 a1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before+1 {
			t.Errorf("reply to owner's forwarded older-form message a1 inside cooldown: got %d call(s), want 1 (sorted at once; got kept by rule instead)", after-before)
		}
	})
}
