package inboxcontext

import "testing"

// A message runs to its note, so the owner's message with no note, right after another's message with no note at the
// context's start, does not make a colleague's message after it theirs (in the same minute, in the newer form, with no
// time, with a name that starts with a number or an emoji, or with a time out of order): a reply to it is not aimed at
// the owner.
func TestAddressesOwnerKeepsOnlyWhatIsSurelyTheOwnersInAnUnnotedRun(t *testing.T) {
	leakCases := []struct {
		name    string
		context string
		fresh   string
		want    bool
	}{
		{
			name: "same_minute_colleague_after_unnoted_owner",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：我也打个招呼\n" +
				"王五（10-30 07:55）：今天下雨了 (id=a1)\n",
			fresh: "张三（10-30 08:01）：是啊 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "same_minute_multiple_colleagues_after_unnoted_owner",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：我也打个招呼\n" +
				"王五（10-30 07:55）：早\n" +
				"赵六（10-30 07:55）：今天下雨了 (id=a1)\n",
			fresh: "张三（10-30 08:01）：是啊 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "mixed_newer_form_colleague_after_unnoted_owner",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：我也打个招呼\n" +
				"[10-30 07:58] 王五：今天下雨了 (id=a1)\n",
			fresh: "[10-30 08:01] 张三：是啊 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "colleague_with_no_time_after_unnoted_owner",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：我也打个招呼\n" +
				"王五：今天下雨了 (id=a1)\n",
			fresh: "张三（10-30 08:01）：是啊 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "digit_leading_colleague_name_after_unnoted_owner",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：我也打个招呼\n" +
				"360安全助手（10-30 07:58）：今日巡检正常 (id=a1)\n",
			fresh: "张三（10-30 08:01）：收到 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "emoji_leading_colleague_name_after_unnoted_owner",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：我也打个招呼\n" +
				"🚀Alice（10-30 07:58）：今天下雨了 (id=a1)\n",
			fresh: "张三（10-30 08:01）：是啊 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "out_of_order_earlier_colleague_after_unnoted_owner",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：我也打个招呼\n" +
				"王五（10-30 07:54）：今天下雨了 (id=a1)\n",
			fresh: "张三（10-30 08:01）：是啊 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "out_of_order_later_colleague_after_unnoted_owner",
			context: "李四（10-30 07:50）：大家好\n" +
				"我（10-30 07:55）：我也打个招呼\n" +
				"王五（10-30 08:02）：今天下雨了 (id=a1)\n",
			fresh: "张三（10-30 08:01）：是啊 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "control_new_year_unnoted_owner_before_colleague",
			context: "李四（12-31 23:50）：快跨年了\n" +
				"我（12-31 23:55）：新年快乐\n" +
				"王五（12-31 23:58）：同乐 (id=a1)\n",
			fresh: "张三（01-01 00:01）：新年好 (id=a2, 回复 a1)",
			want:  false,
		},
	}
	for _, tc := range leakCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AddressesOwner(tc.context+tc.fresh+"\n", tc.fresh); got != tc.want {
				t.Errorf("AddressesOwner = %v, want %v", got, tc.want)
			}
		})
	}
}

// The owner's message that starts after a note or at the context's start is whole, whatever its lines read like: a
// schedule line, an English sentence with "!", prose in brackets after 我, or a line forwarded across New Year, so a
// reply to it is aimed at the owner. So is an edit of the first line of a reply to the owner's message.
func TestAddressesOwnerKeepsAMessageAfterANoteWhole(t *testing.T) {
	cases := []struct {
		name      string
		context   string
		fresh     string
		inContext bool
		want      bool
	}{
		{
			name: "fully_noted_chat_schedule_between_owner_and_reply",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n" +
				"我（10-30 07:58）：今晚发版安排\n" +
				"灰度窗口（10-30 08:00）：先发 10% 流量 (id=a1)\n",
			fresh: "张三（10-30 08:01）：好的我来盯监控 (id=a2, 回复 a1)",
			want:  true,
		},
		{
			name: "owner_first_message_schedule_at_reply_minute",
			context: "我（10-30 07:58）：同步今天安排\n" +
				"需求评审（10-30 09:00）：A301 会议室 (id=a1)\n",
			fresh: "张三（10-30 09:00）：收到准时到 (id=a2, 回复 a1)",
			want:  true,
		},
		{
			name: "owner_multiline_ascii_sentence_punctuation_between_times",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n" +
				"我（10-30 07:58）：Update for everyone\n" +
				"Heads up! Freeze window（10-30 08:00）：no deploys (id=a1)\n",
			fresh: "张三（10-30 08:01）：got it (id=a2, 回复 a1)",
			want:  true,
		},
		{
			name: "owner_multiline_fullwidth_bracket_header_like_line_between_times",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n" +
				"我（10-30 07:58）：同步一下分工\n" +
				"我（负责后端）（10-30 08:00）：先发灰度 (id=a1)\n",
			fresh: "张三（10-30 08:01）：好的我配合 (id=a2, 回复 a1)",
			want:  true,
		},
		{
			name: "edited_line1_of_reply_to_owner_before_later_message",
			context: "我（10-30 07:50）：今天谁值班 (id=a0)\n" +
				"张三（10-30 07:58）：改成李四值班，安排如下\n" +
				"晚班（10-30 08:00）：继续盯着 (id=a1, 回复 a0)\n" +
				"王五（10-30 08:05）：好的 (id=a2)\n",
			fresh:     "张三（10-30 07:58）：改成李四值班，安排如下",
			inContext: true,
			want:      true,
		},
		{
			name: "control_owner_forwards_across_new_year",
			context: "我（01-01 00:05）：转发昨天通知\n" +
				"王五（12-31 23:55）：明天放假 (id=a1)\n",
			fresh: "张三（01-01 00:06）：收到 (id=a2, 回复 a1)",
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

// A colleague's message after a note that goes on with a line reading like an @-me message start (an English
// sentence with "!" or "?", prose in brackets, a message pasted from the same minute, a Chinese sentence) is the
// colleague's, read as one message with no @ of the owner.
func TestAddressesOwnerTakesNoLineOfAMessageAfterANoteForAnAt(t *testing.T) {
	cases := []struct {
		name    string
		context string
		fresh   string
		want    bool
	}{
		{
			name:    "last_msg_ascii_exclamation_prose_with_at_me",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n",
			fresh: "王五（10-30 07:55）：See note below\n" +
				"Note! Bob said（@了我）（10-30 07:58）：please check (id=a1)",
			want: false,
		},
		{
			name:    "last_msg_ascii_question_prose_with_at_me",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n",
			fresh: "王五（10-30 07:55）：FAQ example\n" +
				"Why? Alert（@了我）（10-30 07:58）：example only (id=a1)",
			want: false,
		},
		{
			name:    "last_msg_fullwidth_bracket_prose_with_future_time_and_at_me",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n",
			fresh: "王五（10-30 07:55）：复盘一下提醒模板\n" +
				"说明（仅供参考）（@了我）（10-30 22:00）：不要当成真提醒 (id=a1)",
			want: false,
		},
		{
			name:    "last_msg_same_minute_forwarded_at_me_in_colleague_msg",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n",
			fresh: "王五（10-30 07:55）：把旁边群的消息贴一下\n" +
				"张三（@了我）（10-30 07:55）：明天不发版 (id=a1)",
			want: false,
		},
		{
			name:    "last_msg_chinese_prose_before_at_me",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n",
			fresh: "王五（10-30 07:55）：解释一下刚才的机器人日志\n" +
				"机器人触发了（@了我）（10-30 07:58）：实际是误报 (id=a1)",
			want: false,
		},
		{
			name:    "control_fullwidth_leading_bracket_quote_blocked",
			context: "李四（10-30 07:50）：大家好 (id=a0)\n",
			fresh: "王五（10-30 07:55）：引用一下\n" +
				"（引用）张三（@了我）（10-30 07:58）：请看一下 (id=a1)",
			want: false,
		},
		{
			name:    "control_mixed_newer_msg_blocks_older_prose_at_me",
			context: "[10-30 07:50] 李四：大家好 (id=a0)\n",
			fresh: "[10-30 07:55] 王五：See note below\n" +
				"Note! Bob said（@了我）（10-30 07:58）：please check (id=a1)",
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AddressesOwner(tc.context+tc.fresh+"\n", tc.fresh); got != tc.want {
				t.Errorf("AddressesOwner = %v, want %v", got, tc.want)
			}
		})
	}
}
