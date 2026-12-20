package integration_test

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

// editLastAsIs edits c's last message in place to rawLine, its newest activity at at.
func editLastAsIs(c *convo, at time.Time, preview, rawLine string) {
	c.pos++
	c.lines[len(c.lines)-1] = rawLine
	c.preview, c.at, c.last = preview, at, c.pos
}

// collectAsIs delivers one Lark group update whose context is contextText as it is (no chat line before it) through
// the Inbox.
func collectAsIs(t *testing.T, e *env, feed string, pos int, sender, preview, contextText string, started time.Time) {
	t.Helper()
	rawLark, err := json.Marshal(w.InboxLark{
		AccountID:     1,
		FeedID:        feed,
		IsGroup:       true,
		StartPosition: "101",
	})
	if err != nil {
		t.Fatal(err)
	}
	thing := connector.InboxThing{
		Thread:  "chat:" + feed,
		Kind:    "group",
		Title:   "Chat " + feed,
		Sender:  sender,
		Preview: preview,
		Context: contextText,
		At:      e.clock.Now(),
		Last:    strconv.Itoa(pos),
		Extra: &connector.ThingExtra{
			Source:      "lark",
			Account:     "feishu",
			AccountName: "Lark",
			LegacyID:    "lark:" + feed + ":101",
			Count:       1,
			StartedAt:   started,
			Lark:        rawLark,
		},
	}
	if err := e.svc.InboxCollected(t.Context(), w.InboxRound{
		Round:   "poll",
		Sources: []w.InboxSource{{ID: "lark", Name: "Lark", Things: []connector.InboxThing{thing}}},
	}); err != nil {
		t.Fatal(err)
	}
	assistant.WaitInbox(e.svc)
}

// Through the Inbox, a group's chatter inside the cooldown keeps its grade by rule with no model call: a quoted or
// tagged @-me line inside the owner's message, a reply to an owner's template with a later time in a colleague's
// first message, an edit adding a log line with a date in front, and a reply to a colleague's first message, with no
// time, that forwards an earlier line of the owner's.
func TestAGroupsChatterThatQuotesTheOlderFormKeepsItsGrade(t *testing.T) {
	t.Run("owner_quoted_gt_and_bracket_at_me_must_keep_by_rule", func(t *testing.T) {
		e := newEnv(t, nil)
		g1 := e.larkChat("split_gt", "group", true)
		g2 := e.larkChat("split_bracket", "group", true)
		sayAsIs(g1, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好", false)
		sayAsIs(g2, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好", false)
		e.round()
		if n, _ := e.model.counts(); n != 2 {
			t.Fatalf("first sort: got %d call(s), want 2", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(g1, e.clock.Now(), "", "",
			"我（10-30 07:58）：复盘一下昨天的引用\n> 张三（@了我）（10-30 07:45）：请看一下 (id=a1)", true)
		sayAsIs(g1, e.clock.Now(), "王五", "午饭吃什么", "王五（10-30 07:59）：午饭吃什么 (id=a2)", false)

		sayAsIs(g2, e.clock.Now(), "", "",
			"我（10-30 07:58）：说明文档规则\n[引用] 张三（@了我）：昨天说好了 (id=b1)", true)
		sayAsIs(g2, e.clock.Now(), "王五", "午饭吃什么", "王五（10-30 07:59）：午饭吃什么 (id=b2)", false)

		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("quoted/bracketed (@了我) inside split owner message + unrelated chatter: got %d call(s), want 0 (kept by rule)", after-before)
		}
	})

	t.Run("first_noted_colleague_future_owner_template_and_iso_date_at_me_must_keep_by_rule", func(t *testing.T) {
		e := newEnv(t, nil)
		g1 := e.larkChat("lead_tpl", "group", true)
		g2 := e.larkChat("lead_iso", "group", true)
		// convo.context() already prepends the single chat header line "Chat chat:...:\n".
		sayAsIs(g1, e.clock.Now(), "王五", "今晚值班交接模板发大家参考",
			"王五（10-30 07:55）：今晚值班交接模板发大家参考\n我（10-30 22:00）：已完成今日巡检，无异常 (id=a1)", false)
		sayAsIs(g2, e.clock.Now(), "王五", "贴一下历史日志",
			"王五（10-30 07:55）：贴一下历史日志 (id=b1)", false)
		e.round()
		if n, _ := e.model.counts(); n != 2 {
			t.Fatalf("first sort: got %d call(s), want 2", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(g1, e.clock.Now(), "张三", "模板不错收到",
			"张三（10-30 08:01）：模板不错收到 (id=a2, 回复 a1)", false)
		editLastAsIs(g2, e.clock.Now(), "贴一下历史日志（已补充）",
			"王五（10-30 07:55）：贴一下历史日志\n2026-10-30 张三（@了我）（10-30 07:58）：旧告警 (id=b1)")

		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("first noted message future-owner template reply + ISO-date log edit: got %d call(s), want 0 (kept by rule)", after-before)
		}
	})

	t.Run("first_colleague_msg_no_time_forwarding_earlier_owner_must_keep_by_rule", func(t *testing.T) {
		e := newEnv(t, nil)
		started := e.clock.Now()
		ctx1 := "王五：转发一下昨天结论\n我（10-29 07:45）：今天不发布了 (id=a1)\n"
		collectAsIs(t, e, "notime_colleague", 101, "王五", "转发一下昨天结论", ctx1, started)
		if n, _ := e.model.counts(); n != 1 {
			t.Fatalf("first sort: got %d call(s), want 1", n)
		}

		e.clock.Advance(time.Minute)
		ctx2 := ctx1 + "张三（10-30 08:01）：收到 (id=a2, 回复 a1)\n"
		before, _ := e.model.counts()
		collectAsIs(t, e, "notime_colleague", 102, "张三", "收到", ctx2, started)
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("reply to colleague's no-time opening message forwarding earlier owner line: got %d call(s), want 0 (kept by rule)", after-before)
		}
	})
}

// Through the Inbox, a reply to the owner's message is sorted at once inside the cooldown: to the context's first
// message with no time, and to the owner's message with a time in front and an older-form time after the name. A
// direct message and a line naming the owner are too, while a reply to the owner's message that is part of a message
// with no note before it keeps the group's grade by rule.
func TestAReplyToTheOwnersMessageInAnyFormIsSortedAtOnce(t *testing.T) {
	t.Run("owner_first_msg_no_time_reply_must_sort_at_once", func(t *testing.T) {
		e := newEnv(t, nil)
		started := e.clock.Now()
		ctx1 := "我：转发一下王五的结论\n王五（10-30 08:55）：今天不发布了 (id=a1)\n李四（10-30 08:59）：午饭吃什么 (id=a2)\n"
		collectAsIs(t, e, "owner_notime", 101, "李四", "午饭吃什么", ctx1, started)
		if n, _ := e.model.counts(); n != 1 {
			t.Fatalf("first sort: got %d call(s), want 1", n)
		}

		e.clock.Advance(time.Minute)
		ctx2 := ctx1 + "张三（10-30 09:03）：收到，推迟到明天 (id=a3, 回复 a1)\n"
		before, _ := e.model.counts()
		collectAsIs(t, e, "owner_notime", 102, "张三", "收到，推迟到明天", ctx2, started)
		after, _ := e.model.counts()
		if after != before+1 {
			t.Errorf("reply to owner's opening no-time multi-line message a1: got %d call(s), want 1 (sorted at once)", after-before)
		}
	})

	t.Run("newer_form_owner_with_embedded_older_time_reply_must_sort_at_once", func(t *testing.T) {
		e := newEnv(t, nil)
		g1 := e.larkChat("ownline_colon", "group", true)
		g2 := e.larkChat("ownline_atall", "group", true)
		sayAsIs(g1, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好 (id=a0)", false)
		sayAsIs(g1, e.clock.Now(), "", "", "[12-14 09:00] 我:今晚发版安排（10-30 08:00）：先发 10% (id=om_1)", true)
		sayAsIs(g2, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好 (id=b0)", false)
		sayAsIs(g2, e.clock.Now(), "", "", "[12-14 09:00] 我（@所有人）（10-30 08:00）：今晚灰度 (id=om_10)", true)
		e.round()
		if n, _ := e.model.counts(); n != 2 {
			t.Fatalf("first sort: got %d call(s), want 2", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(g1, e.clock.Now(), "Carol", "好的我来盯监控",
			"[12-14 09:05] Carol：好的我来盯监控 (id=om_2, 回复 om_1)", false)
		sayAsIs(g2, e.clock.Now(), "Carol", "收到",
			"[12-14 09:05] Carol：收到 (id=om_11, 回复 om_10)", false)

		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before+2 {
			t.Errorf("replies to newer-form owner messages after note (bare ':' and (@所有人)): got %d call(s), want 2 (sorted at once)", after-before)
		}
	})

	t.Run("after_note_dm_and_name_controls", func(t *testing.T) {
		e := newEnv(t, nil)
		dm := e.larkChat("dm", "dm", false)
		named := e.larkChat("named", "group", true)
		afterNote := e.larkChat("after_note", "group", true)

		sayAsIs(dm, e.clock.Now(), "李四", "早上好", "李四（10-30 07:45）：早上好 (id=d0)", false)
		sayAsIs(named, e.clock.Now(), "李四", "大家好", "李四（10-30 07:45）：大家好 (id=n0)", false)
		sayAsIs(afterNote, e.clock.Now(), "李四", "早", "李四（10-30 07:45）：早 (id=x0)", false)
		sayAsIs(afterNote, e.clock.Now(), "王五", "大家好", "王五（10-30 07:50）：大家好", false)
		sayAsIs(afterNote, e.clock.Now(), "", "", "我（10-30 07:58）：在吗 (id=x1)", true)
		e.round()
		if n, _ := e.model.counts(); n != 3 {
			t.Fatalf("first sort: got %d call(s), want 3", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(dm, e.clock.Now(), "李四", "看下群", "李四（10-30 08:01）：看下群 (id=d1)", false)
		sayAsIs(named, e.clock.Now(), "王五", "Alex Example 确认下", "王五（10-30 08:01）：Alex Example 确认下 (id=n1)", false)
		sayAsIs(afterNote, e.clock.Now(), "张三", "回你", "张三（10-30 08:01）：回你 (id=x2, 回复 x1)", false)

		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		// Expect 2 calls (DM + name mention); afterNote keeps by rule (0 calls).
		if after != before+2 {
			t.Errorf("DM + owner-name + after-note: got %d call(s), want 2 (DM and name sorted at once, after-note kept by rule)", after-before)
		}
	})
}
