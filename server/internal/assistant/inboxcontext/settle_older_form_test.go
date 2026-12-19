package inboxcontext

import (
	"strings"
	"testing"
)

// A sender's display name in the plugin's older form may have half-width brackets ("张三 (Alex)"), dots
// ("wang.san"), a bare colon ("SRE:OnCall"), a comma ("Smith, John"), full-width brackets inside it ("研发部（北京）张三")
// or more than 60 characters: a colleague's message with such a name, right after the owner's message with no note,
// is not taken for the owner's.
func TestAddressesOwnerTakesAnyDisplayNameInTheOlderForm(t *testing.T) {
	longName := strings.Repeat("张", 61)

	t.Run("unnoted_owner_must_not_leak_onto_colleague_with_real_world_name", func(t *testing.T) {
		senders := []struct {
			name   string
			sender string
		}{
			{"halfwidth_parens_english_alias", "张三 (Alex)"},
			{"dotted_corporate_username", "wang.san"},
			{"bare_colon_bot_name", "SRE:OnCall"},
			{"comma_last_first_name", "Smith, John"},
			{"mid_name_fullwidth_parens", "研发部（北京）张三"},
			{"over_60_rune_name", longName},
		}
		for _, tc := range senders {
			t.Run(tc.name, func(t *testing.T) {
				ctx := "李四（10-30 07:50）：大家好\n" +
					"我（10-30 07:55）：我也打个招呼\n" +
					tc.sender + "（10-30 07:58）：今天下雨了 (id=a1)\n"
				fresh := "王五（10-30 08:01）：是啊 (id=a2, 回复 a1)"
				if got := AddressesOwner(ctx+fresh+"\n", fresh); got {
					t.Errorf("reply to %q's message a1 after unnoted owner line: AddressesOwner = true, want false", tc.sender)
				}
			})
		}
	})
}

// A line inside someone else's older-form message that starts with a bracket tag, a quote or list mark (CJK and
// Unicode ones too) or a full-width space, or has prose in brackets after 我, does not start the owner's message or
// carry an @ of them; only a time in front ("[MM-DD hh:mm] ") is taken off a line before its sender is read.
func TestAddressesOwnerTakesNoQuoteListOrTagForAMessageStart(t *testing.T) {
	cases := []struct {
		name    string
		context string
		fresh   string
		want    bool
	}{
		{
			name: "older_form_bracket_forward_prefix",
			context: "李四（10-30 07:50）：看一下这条转发日志\n" +
				"[转发] 我（10-30 07:45）：今天不发布了 (id=a1)\n",
			fresh: "张三（10-30 08:01）：收到 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "older_form_non_rfc3339_log_timestamp",
			context: "李四（10-30 07:50）：贴一下导出日志\n" +
				"[2026-10-30 07:45] 我（10-30 07:45）：今天不发布了 (id=a1)\n",
			fresh: "张三（10-30 08:01）：收到 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name:    "older_form_square_bracket_quote_at_owner",
			context: "李四（10-30 07:50）：复盘一下昨晚的通知\n",
			fresh:   "[引用] 张三（@了我）（10-30 07:45）：请看一下 (id=a1)",
			want:    false,
		},
		{
			name:    "older_form_cjk_lenticular_bracket_quote_at_owner",
			context: "李四（10-30 07:50）：复盘一下昨晚的通知\n",
			fresh:   "【引用】张三（@了我）（10-30 07:45）：请看一下 (id=a1)",
			want:    false,
		},
		{
			name:    "older_form_markdown_plus_list_at_owner",
			context: "李四（10-30 07:50）：昨天几条通知如下\n",
			fresh:   "+ 张三（@了我）（10-30 07:45）：请看一下 (id=a1)",
			want:    false,
		},
		{
			name:    "older_form_unicode_bullet_list_at_owner",
			context: "李四（10-30 07:50）：昨天几条通知如下\n",
			fresh:   "• 张三（@了我）（10-30 07:45）：请看一下 (id=a1)",
			want:    false,
		},
		{
			name:    "older_form_fullwidth_bar_quote_at_owner",
			context: "李四（10-30 07:50）：引用一下当时的话\n",
			fresh:   "｜张三（@了我）（10-30 07:45）：请看一下 (id=a1)",
			want:    false,
		},
		{
			name:    "older_form_fullwidth_gt_quote_at_owner",
			context: "李四（10-30 07:50）：引用一下当时的话\n",
			fresh:   "＞张三（@了我）（10-30 07:45）：请看一下 (id=a1)",
			want:    false,
		},
		{
			name:    "older_form_ideographic_space_indent_at_owner",
			context: "李四（10-30 07:50）：引用一下当时的话\n",
			fresh:   "　张三（@了我）（10-30 07:45）：请看一下 (id=a1)",
			want:    false,
		},
		{
			name: "older_form_parenthetical_prose_after_wo",
			context: "李四（10-30 07:50）：复盘一下昨天的告警\n" +
				"我（们组的值班同学）（10-30 07:58）：已处理 (id=a1)\n",
			fresh: "张三（10-30 08:01）：辛苦 (id=a2, 回复 a1)",
			want:  false,
		},
		{
			name: "control_newer_form_protects_bracket_forward_and_bullets",
			context: "[12-14 09:00] Bob：看一下这条转发日志\n" +
				"[转发] 我（10-30 07:45）：今天不发布了 (id=om_1)\n",
			fresh: "[12-14 09:05] Carol：收到 (id=om_2, 回复 om_1)",
			want:  false,
		},
		{
			name:    "control_newer_form_protects_bullet_at_owner",
			context: "[12-14 09:00] Bob：昨天几条通知如下\n",
			fresh:   "• 张三（@了我）（10-30 07:45）：请看一下 (id=om_1)",
			want:    false,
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

// A line of an older-form message that reads like a message's start stays in it, a message running to its note: an
// earlier message the owner forwards, a schedule line, or an edited line of an @-me message, so a reply to the owner's
// message, or the edit, is aimed at the owner.
func TestAddressesOwnerKeepsAnOlderFormMessageWhole(t *testing.T) {
	cases := []struct {
		name      string
		context   string
		fresh     string
		inContext bool // true when fresh is already part of context (e.g. an in-place message edit)
		want      bool
	}{
		{
			name: "owner_forwards_earlier_older_line",
			context: "我（10-30 09:01）：转发一下王五的结论：\n" +
				"王五（10-30 08:55）：今天不发布了 (id=a1)\n",
			fresh: "张三（10-30 09:03）：收到，推迟到明天 (id=a2, 回复 a1)",
			want:  true,
		},
		{
			name: "owner_forwards_earlier_line_in_fully_noted_older_chat",
			context: "李四（10-30 08:50）：大家好 (id=a0)\n" +
				"我（10-30 09:01）：转发一下王五的结论：\n" +
				"王五（10-30 08:55）：今天不发布了\n" +
				"大家怎么看？ (id=a1)\n",
			fresh: "张三（10-30 09:03）：同意推迟 (id=a2, 回复 a1)",
			want:  true,
		},
		{
			name: "owner_multiline_schedule_line",
			context: "我（10-30 07:58）：同步一下今晚发布安排\n" +
				"生产灰度窗口（10-30 22:00）：先发 10% 流量 (id=a1)\n",
			fresh: "张三（10-30 08:01）：22:00 我来盯着监控 (id=a2, 回复 a1)",
			want:  true,
		},
		{
			name: "edited_second_line_of_older_at_me_message",
			context: "张三（@了我）（10-30 07:58）：请确认发布计划\n" +
				"灰度时间（10-30 21:00）：改成发 50% (id=a1)\n",
			fresh:     "灰度时间（10-30 21:00）：改成发 50% (id=a1)",
			inContext: true,
			want:      true,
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
