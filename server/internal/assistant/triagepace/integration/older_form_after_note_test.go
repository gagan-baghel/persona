package integration_test

import (
	"testing"
	"time"
)

// Through the Inbox, a group's chatter inside the cooldown keeps its grade by rule with no model call: a reply to a
// colleague's message after the owner's message with no note (in the same minute, in the newer form, with a name that
// starts with a number, or with a time out of order), and a colleague's message whose second line reads like an @-me
// message start (an English sentence with "!", prose in brackets with a later time).
func TestAGroupsChatterAfterTheOwnersUnnotedMessageKeepsItsGrade(t *testing.T) {
	t.Run("same_minute_colleague_after_unnoted_owner_must_keep_by_rule", func(t *testing.T) {
		e := newEnv(t, nil)
		g := e.larkChat("same_min", "group", true)
		sayAsIs(g, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好", false)
		sayAsIs(g, e.clock.Now(), "", "", "我（10-30 07:55）：我也打个招呼", true)
		sayAsIs(g, e.clock.Now(), "王五", "今天下雨了", "王五（10-30 07:55）：今天下雨了 (id=a1)", false)
		e.round()
		if n, _ := e.model.counts(); n != 1 {
			t.Fatalf("first sort: got %d call(s), want 1", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(g, e.clock.Now(), "张三", "是啊", "张三（10-30 08:01）：是啊 (id=a2, 回复 a1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("reply to same-minute colleague a1 after unnoted owner line: got %d call(s), want 0 (kept by rule)", after-before)
		}
	})

	t.Run("mixed_newer_form_colleague_after_unnoted_owner_must_keep_by_rule", func(t *testing.T) {
		e := newEnv(t, nil)
		g := e.larkChat("mixed_form", "group", true)
		sayAsIs(g, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好", false)
		sayAsIs(g, e.clock.Now(), "", "", "我（10-30 07:55）：我也打个招呼", true)
		sayAsIs(g, e.clock.Now(), "王五", "今天下雨了", "[10-30 07:58] 王五：今天下雨了 (id=a1)", false)
		e.round()
		if n, _ := e.model.counts(); n != 1 {
			t.Fatalf("first sort: got %d call(s), want 1", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(g, e.clock.Now(), "张三", "是啊", "[10-30 08:01] 张三：是啊 (id=a2, 回复 a1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("reply to newer-form colleague a1 after unnoted older-form owner line: got %d call(s), want 0 (kept by rule)", after-before)
		}
	})

	t.Run("digit_name_and_out_of_order_colleague_after_unnoted_owner_must_keep_by_rule", func(t *testing.T) {
		e := newEnv(t, nil)
		g1 := e.larkChat("digit_name", "group", true)
		g2 := e.larkChat("ooo_time", "group", true)
		sayAsIs(g1, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好", false)
		sayAsIs(g1, e.clock.Now(), "", "", "我（10-30 07:55）：我也打个招呼", true)
		sayAsIs(g1, e.clock.Now(), "360安全助手", "今日巡检正常", "360安全助手（10-30 07:58）：今日巡检正常 (id=a1)", false)

		sayAsIs(g2, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好", false)
		sayAsIs(g2, e.clock.Now(), "", "", "我（10-30 07:55）：我也打个招呼", true)
		sayAsIs(g2, e.clock.Now(), "王五", "今天下雨了", "王五（10-30 07:54）：今天下雨了 (id=b1)", false)
		e.round()
		if n, _ := e.model.counts(); n != 2 {
			t.Fatalf("first sort: got %d call(s), want 2", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(g1, e.clock.Now(), "张三", "收到", "张三（10-30 08:01）：收到 (id=a2, 回复 a1)", false)
		sayAsIs(g2, e.clock.Now(), "张三", "是啊", "张三（10-30 08:01）：是啊 (id=b2, 回复 b1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("replies to digit-name / out-of-order colleague after unnoted owner line: got %d call(s), want 0 (kept by rule)", after-before)
		}
	})

	t.Run("last_message_ascii_punct_and_future_at_me_prose_must_keep_by_rule", func(t *testing.T) {
		e := newEnv(t, nil)
		g1 := e.larkChat("ascii_punct", "group", true)
		g2 := e.larkChat("future_prose", "group", true)
		sayAsIs(g1, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好 (id=a0)", false)
		sayAsIs(g2, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好 (id=b0)", false)
		e.round()
		if n, _ := e.model.counts(); n != 2 {
			t.Fatalf("first sort: got %d call(s), want 2", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(g1, e.clock.Now(), "王五", "See note below",
			"王五（10-30 07:55）：See note below\nNote! Bob said（@了我）（10-30 07:58）：please check (id=a1)", false)
		sayAsIs(g2, e.clock.Now(), "王五", "复盘一下提醒模板",
			"王五（10-30 07:55）：复盘一下提醒模板\n说明（仅供参考）（@了我）（10-30 22:00）：不要当成真提醒 (id=b1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before {
			t.Errorf("colleague multi-line chatter with ASCII sentence punct / future prose before (@了我): got %d call(s), want 0 (kept by rule)", after-before)
		}
	})
}

// Through the Inbox, a reply to the owner's multi-line message in a chat where every message has a note is sorted at
// once, whatever its lines read like (a schedule line, an English sentence with "!"), and so are a direct message and
// a message naming the owner in the older form.
func TestAReplyToTheOwnersMultiLineMessageIsSortedAtOnce(t *testing.T) {
	t.Run("schedule_line_in_fully_noted_chat_must_sort_at_once", func(t *testing.T) {
		e := newEnv(t, nil)
		g := e.larkChat("residual_limit", "group", true)
		sayAsIs(g, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好 (id=a0)", false)
		sayAsIs(g, e.clock.Now(), "", "",
			"我（10-30 07:58）：今晚发版安排\n灰度窗口（10-30 08:00）：先发 10% 流量 (id=a1)", true)
		e.round()
		if n, _ := e.model.counts(); n != 1 {
			t.Fatalf("first sort: got %d call(s), want 1", n)
		}

		// Inside the cooldown, a reply to the owner's message a1, whose second line reads like a message start.
		e.clock.Advance(time.Minute)
		sayAsIs(g, e.clock.Now(), "张三", "好的我来盯监控",
			"张三（10-30 08:01）：好的我来盯监控 (id=a2, 回复 a1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before+1 {
			t.Errorf("reply to owner's multi-line schedule message a1 in fully-noted chat: got %d call(s), want 1 (sorted at once)", after-before)
		}
	})

	t.Run("owner_multiline_ascii_punct_line_between_times_must_sort_at_once", func(t *testing.T) {
		e := newEnv(t, nil)
		g := e.larkChat("owner_ascii_punct", "group", true)
		sayAsIs(g, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好 (id=a0)", false)
		sayAsIs(g, e.clock.Now(), "", "",
			"我（10-30 07:58）：Update for everyone\nHeads up! Freeze window（10-30 08:00）：no deploys (id=a1)", true)
		e.round()
		if n, _ := e.model.counts(); n != 1 {
			t.Fatalf("first sort: got %d call(s), want 1", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(g, e.clock.Now(), "张三", "got it",
			"张三（10-30 08:01）：got it (id=a2, 回复 a1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before+1 {
			t.Errorf("reply to owner's multi-line message with ASCII '!' line: got %d call(s), want 1 (sorted at once)", after-before)
		}
	})

	t.Run("dm_and_owner_name_under_older_form_still_sort_at_once", func(t *testing.T) {
		e := newEnv(t, nil)
		dm := e.larkChat("older_dm", "dm", false)
		g := e.larkChat("older_named", "group", true)
		sayAsIs(dm, e.clock.Now(), "李四", "早上好", "李四（10-30 07:50）：早上好 (id=d0)", false)
		sayAsIs(g, e.clock.Now(), "李四", "大家好", "李四（10-30 07:50）：大家好 (id=n0)", false)
		e.round()
		if n, _ := e.model.counts(); n != 2 {
			t.Fatalf("first sort: got %d call(s), want 2", n)
		}

		e.clock.Advance(time.Minute)
		sayAsIs(dm, e.clock.Now(), "李四", "发版时间改了吗", "李四（10-30 07:55）：发版时间改了吗 (id=d1)", false)
		sayAsIs(g, e.clock.Now(), "王五", "让 Alex Example 看一眼", "王五（10-30 07:55）：让 Alex Example 看一眼 (id=n1)", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before+2 {
			t.Errorf("DM and owner-name mention in older form inside cooldown: got %d call(s), want 2", after-before)
		}
	})
}
