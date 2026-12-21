package inboxcontext

import "testing"

// A context's first message with no older-form time in its first line ("我：…", "王五：…", "张三（@了我）：…") is a
// message, not the chat's line, and runs to its note: a reply to the owner's is aimed at the owner, a colleague's
// forward of an earlier line, the owner's or an @-me one, is not, and an edit of the second line of an @-me message is.
func TestAddressesOwnerKeepsAContextsFirstMessageWhole(t *testing.T) {
	cases := []struct {
		name      string
		context   string
		fresh     string
		inContext bool
		want      bool
	}{
		{
			name: "owner_first_msg_no_time_forwards_older_line",
			context: "我：转发一下王五的结论\n" +
				"王五（10-30 08:55）：今天不发布了 (id=a1)\n",
			fresh: "张三（10-30 09:03）：收到，推迟到明天 (id=a2, 回复 a1)",
			want:  true,
		},
		{
			name: "owner_first_msg_no_time_with_schedule_line",
			context: "我：今晚发版安排\n" +
				"灰度窗口（10-30 08:00）：先发 10% 流量 (id=a1)\n",
			fresh: "张三（10-30 08:01）：好的我来盯监控 (id=a2, 回复 a1)",
			want:  true,
		},
		{
			name:    "colleague_first_msg_no_time_quotes_earlier_at_me",
			context: "王五：复盘一下昨天告警\n",
			fresh:   "张三（@了我）（10-29 07:45）：请看一下 (id=a1)",
			want:    false,
		},
		{
			name: "colleague_first_msg_no_time_forwards_earlier_owner_line",
			context: "王五：转发一下昨天结论\n" +
				"我（10-29 07:45）：今天不发布了 (id=a1)\n",
			fresh: "张三（10-30 08:01）：收到 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "edited_line2_of_first_at_me_msg_with_no_time",
			context: "张三（@了我）：请确认发布计划\n" +
				"灰度时间（10-30 21:00）：改成发 50% (id=a1)\n",
			fresh:     "灰度时间（10-30 21:00）：改成发 50% (id=a1)",
			inContext: true,
			want:      true,
		},
		{
			name: "control_owner_first_msg_with_older_time_stays_whole",
			context: "我（10-30 07:58）：同步安排\n" +
				"灰度窗口（10-30 08:00）：先发 10% 流量 (id=a1)\n",
			fresh: "张三（10-30 08:01）：收到 (id=a2, 回复 a1)",
			want:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			full := tc.context
			if !tc.inContext {
				full += tc.fresh + "\n"
			}
			if got := AddressesOwner(full, tc.fresh); got != tc.want {
				t.Errorf("AddressesOwner = %v, want %v", got, tc.want)
			}
		})
	}
}

// A message runs to its note, in a chat with a note on every message too: a quoted, tagged or listed @-me line in the
// owner's message, an owner's or @-me template with a later time, a log line with a date in front, or prose in
// lenticular brackets, in someone else's first message, is no message of its own; the owner's message right after a
// message with no note is part of that message, after a note too (one inside a quote included). In a context with no
// note at all each older-form line is a message.
func TestAddressesOwnerReadsAMessageToItsNote(t *testing.T) {
	header := "飞书群「Team」里的一件事：\n"
	cases := []struct {
		name      string
		context   string
		fresh     string
		inContext bool
		want      bool
	}{
		{
			name: "owner_under_chat_header_quotes_gt_at_me",
			context: header +
				"我（10-30 07:58）：复盘一下昨天的引用\n" +
				"> 张三（@了我）（10-30 07:45）：请看一下 (id=a1)\n",
			fresh:     "> 张三（@了我）（10-30 07:45）：请看一下 (id=a1)",
			inContext: true,
			want:      false,
		},
		{
			name: "owner_after_unnoted_quotes_bracket_at_me_no_time",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:58）：说明文档规则\n" +
				"[引用] 张三（@了我）：昨天说好了 (id=a1)\n",
			fresh:     "[引用] 张三（@了我）：昨天说好了 (id=a1)",
			inContext: true,
			want:      false,
		},
		{
			name: "owner_after_unnoted_bullet_at_me_no_time",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:58）：说明文档规则\n" +
				"• 说明（@了我）字段：只看前缀 (id=a1)\n",
			fresh:     "• 说明（@了我）字段：只看前缀 (id=a1)",
			inContext: true,
			want:      false,
		},
		{
			name: "first_noted_colleague_msg_future_owner_template_reply",
			context: header +
				"王五（10-30 07:55）：今晚值班交接模板发大家参考\n" +
				"我（10-30 22:00）：已完成今日巡检，无异常 (id=a1)\n",
			fresh: "张三（10-30 08:01）：模板不错收到 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "first_noted_colleague_msg_edited_future_at_me_template",
			context: header +
				"王五（10-30 07:55）：今天同步一下提醒模板\n" +
				"晚间值班提醒（@了我）（10-30 22:00）：这是模板不要回复 (id=a1)\n",
			fresh:     "晚间值班提醒（@了我）（10-30 22:00）：这是模板不要回复 (id=a1)",
			inContext: true,
			want:      false,
		},
		{
			name: "first_noted_colleague_msg_iso_date_log_at_me",
			context: "王五（10-30 07:55）：贴一下历史日志\n" +
				"2026-10-30 张三（@了我）（10-30 07:58）：旧告警 (id=a1)\n",
			fresh:     "2026-10-30 张三（@了我）（10-30 07:58）：旧告警 (id=a1)",
			inContext: true,
			want:      false,
		},
		{
			name: "first_noted_colleague_msg_lenticular_bracket_at_me",
			context: "王五（10-30 07:55）：发一下规则\n" +
				"说明【仅供参考】（@了我）（10-30 22:00）：不要当真 (id=a1)\n",
			fresh:     "说明【仅供参考】（@了我）（10-30 22:00）：不要当真 (id=a1)",
			inContext: true,
			want:      false,
		},
		{
			name: "boundary_unnoted_after_first_note",
			context: "李四（10-30 07:45）：早 (id=a0)\n" +
				"王五（10-30 07:50）：大家好\n" +
				"我（10-30 07:58）：在吗 (id=a1)\n",
			fresh: "张三（10-30 08:01）：回你 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "boundary_note_inside_quote",
			context: "李四（10-30 07:45）：看旧记录\n" +
				"> 王五（10-30 07:40）：旧消息 (id=q0)\n" +
				"赵六（10-30 07:50）：收到\n" +
				"我（10-30 07:58）：在吗 (id=a1)\n",
			fresh: "张三（10-30 08:01）：回你 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "control_context_with_no_notes_at_all",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：在吗\n",
			fresh: "张三（@了我）（10-30 07:58）：请看下",
			want:  true,
		},
		{
			name: "control_earlier_line_in_colleague_first_older_msg",
			context: "王五（10-30 07:55）：转发昨天记录\n" +
				"张三（@了我）（10-30 07:45）：请看下 (id=a1)\n",
			fresh:     "张三（@了我）（10-30 07:45）：请看下 (id=a1)",
			inContext: true,
			want:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			full := tc.context
			if !tc.inContext {
				full += tc.fresh + "\n"
			}
			if got := AddressesOwner(full, tc.fresh); got != tc.want {
				t.Errorf("AddressesOwner = %v, want %v", got, tc.want)
			}
		})
	}
}

// The owner's message with a time in front (the newer form or lark-cli's) is theirs whatever follows the name (a bare
// colon, @ notes, an older-form time), so a reply to it is aimed at the owner; a numbered list line is no message of
// its own, and a colleague's name ending in a bracket is not the owner's.
func TestAddressesOwnerTakesTheOwnersMessageWithATimeInFront(t *testing.T) {
	cases := []struct {
		name      string
		context   string
		fresh     string
		inContext bool
		want      bool
	}{
		{
			name: "newer_form_owner_bare_colon_with_embedded_older_time_after_note",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n" +
				"[12-14 09:00] 我:今晚发版安排（10-30 08:00）：先发 10% (id=om_1)\n",
			fresh: "[12-14 09:05] Carol：好的我来盯监控 (id=om_2, 回复 om_1)",
			want:  true,
		},
		{
			name: "newer_form_owner_with_at_all_and_older_time_after_note",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n" +
				"[12-14 09:00] 我（@所有人）（10-30 08:00）：今晚灰度 (id=om_1)\n",
			fresh: "[12-14 09:05] Carol：收到 (id=om_2, 回复 om_1)",
			want:  true,
		},
		{
			name:    "newer_form_owner_with_older_time_paren",
			context: "[12-14 09:00] 我（10-30 08:00）：先发 10% (id=om_1)\n",
			fresh:   "[12-14 09:05] Carol：收到 (id=om_2, 回复 om_1)",
			want:    true,
		},
		{
			name:    "larkcli_rfc3339_owner_with_paren_and_older_time",
			context: "[2026-12-16T09:00:00Z] 我(oncall)（12-16 09:00）：开始灰度 (id=om_1)\n",
			fresh:   "[2026-12-16T09:05:00Z] Carol: 收到 (id=om_2, 回复 om_1)",
			want:    true,
		},
		{
			name: "control_digit_ordered_list_rejected",
			context: "王五（10-30 07:55）：步骤如下\n" +
				"1. 张三（@了我）（10-30 07:58）：核对配置 (id=a1)\n",
			fresh:     "1. 张三（@了我）（10-30 07:58）：核对配置 (id=a1)",
			inContext: true,
			want:      false,
		},
		{
			name: "control_colleague_ending_in_fullwidth_paren_after_unnoted_owner",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：我也打个招呼\n" +
				"张三（研发）（10-30 07:58）：今天下雨了 (id=a1)\n",
			fresh: "王五（10-30 08:01）：是啊 (id=a2, 回复 a1)",
			want:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			full := tc.context
			if !tc.inContext {
				full += tc.fresh + "\n"
			}
			if got := AddressesOwner(full, tc.fresh); got != tc.want {
				t.Errorf("AddressesOwner = %v, want %v", got, tc.want)
			}
		})
	}
}
