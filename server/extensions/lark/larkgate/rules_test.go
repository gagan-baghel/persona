package larkgate

import (
	"strings"
	"testing"
)

func TestCLIRead(t *testing.T) {
	g := Classifier{}
	for _, tc := range []struct {
		method, risk string
		want         bool
	}{
		{"CLI", "read", true},
		{"CLI", "missing", true},
		{"CLI", "write", false},
		{"CLI", "high-risk-write", false},
		{"CLI", "", false},
		{"GET", "", true},
		{"HEAD", "", true},
		{"POST", "", false},
		{"DELETE", "", false},
	} {
		if got := g.CLIRead(tc.method, tc.risk); got != tc.want {
			t.Errorf("CLIRead(%q, %q) = %v, want %v", tc.method, tc.risk, got, tc.want)
		}
	}
}

func TestClassifyAction(t *testing.T) {
	g := Classifier{}
	for _, tc := range []struct {
		method, path string
		what         string
		boundary     int
		matched      bool
	}{
		{"CLI", "/im/messages/delete", "撤回消息", BoundaryDeletion, true},
		{"CLI", "/drive/files/delete", "删除", BoundaryDeletion, true},
		{"CLI", "/docs/+remove-member", "删除", BoundaryDeletion, true},
		{"CLI", "/drive/files/comments/create", "发表评论", BoundaryOutbound, true},
		{"CLI", "/mail/user_mailboxes/messages/send", "发邮件", BoundaryOutbound, true},
		{"CLI", "/mail/+messages-send", "发邮件", BoundaryOutbound, true},
		{"CLI", "/im/messages/create", "发消息", BoundaryOutbound, true},
		{"CLI", "/im/+messages-send", "发消息", BoundaryOutbound, true},
		{"CLI", "/im/+messages-reply", "回复消息", BoundaryOutbound, true},
		{"CLI", "/im/reactions/create", "表情回复", BoundaryOutbound, true},
		{"CLI", "/im/messages/forward", "转发消息", BoundaryOutbound, true},
		{"CLI", "/im/messages/urgent", "加急", BoundaryOutbound, true},
		{"CLI", "/im/+chat-update", "改群 / 会话", BoundaryOrdinary, true},
		{"CLI", "/markdown/+write", "写文档", BoundaryOrdinary, true},
		{"CLI", "/task/+create", "改待办", BoundaryOrdinary, true},
		{"CLI", "/approval/+approve", "处理审批", BoundaryOrdinary, true},
		{"CLI", "/calendar/+create", "建 / 改日程", BoundaryOrdinary, true},
		{"CLI", "/docs/+create", "写文档", BoundaryOrdinary, true},
		{"CLI", "/wiki/+move", "写文档", BoundaryOrdinary, true},
		{"CLI", "/mail/folders/patch", "发 / 改邮件", BoundaryOrdinary, true},
		// HTTP routes, including OpenAPI IM, are left to core so they remain guarded without this module.
		{"DELETE", "/files/1", "", BoundaryOrdinary, false},
		{"POST", "/conversations/1/messages", "", BoundaryOrdinary, false},
		{"POST", "/open-apis/im/v1/messages", "", BoundaryOrdinary, false},
		{"POST", "/im/v1/messages", "", BoundaryOrdinary, false},
		{"POST", "/im/messages", "", BoundaryOrdinary, false},
		{"POST", "/open-apis/im/v1/batch_messages", "", BoundaryOrdinary, false},
		{"PATCH", "/open-apis/im/v1/threads", "", BoundaryOrdinary, false},
		{"POST", "/notes", "", BoundaryOrdinary, false},
	} {
		what, boundary, matched := g.ClassifyAction(tc.method, tc.path)
		if what != tc.what || boundary != tc.boundary || matched != tc.matched {
			t.Errorf("ClassifyAction(%q, %q) = (%q, %d, %v), want (%q, %d, %v)",
				tc.method, tc.path, what, boundary, matched, tc.what, tc.boundary, tc.matched)
		}
	}
}

func TestCLISummaryAndTitle(t *testing.T) {
	g := Classifier{}
	if got := g.DefaultTitle(); got != "飞书" {
		t.Fatalf("DefaultTitle() = %q, want 飞书", got)
	}
	send := g.CLISummary("CLI", "/im/+messages-send", "write", []string{"im", "+messages-send", "--chat-id", "oc_x", "--text", "下午三点开会"}, "发消息")
	if !strings.Contains(send, "以你的身份在飞书上发消息\nlark-cli im +messages-send --chat-id oc_x --text 下午三点开会") {
		t.Errorf("send summary = %q", send)
	}
	del := g.CLISummary("CLI", "/im/messages/delete", "high-risk-write", []string{"im", "messages", "delete", "--params", `{"message_id":"om_x"}`}, "撤回消息")
	if !strings.Contains(del, "撤回消息（lark-cli 标为高风险）") {
		t.Errorf("delete summary = %q", del)
	}
	unknown := g.CLISummary("CLI", "/wiki/+move", "", []string{"wiki", "+move", "--node", "x"}, "写文档")
	if !strings.Contains(unknown, "写文档（lark-cli 没给出风险等级）\nlark-cli wiki +move --node x") {
		t.Errorf("unknown summary = %q", unknown)
	}
	bot := g.CLISummary("CLI", "/im/+messages-reply", "write", []string{"im", "+messages-reply", "--as", "bot", "--message-id", "om_y", "--text", "收到"}, "回复消息")
	if !strings.Contains(bot, "以机器人身份在飞书上回复消息\nlark-cli im +messages-reply --as bot --message-id om_y --text 收到") {
		t.Errorf("bot summary = %q", bot)
	}
}

func TestCLIBotActorDashPrefixedValuesAndBoolFlags(t *testing.T) {
	g := Classifier{}
	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{"last value selects bot", []string{"--as", "user", "--as=bot"}, true},
		{"last value selects user", []string{"--as=bot", "--as", "user"}, false},
		{"missing final value", []string{"--as=bot", "--as"}, false},
		{"end of flags", []string{"--", "--as=bot"}, false},
		{"end marker consumed as text", []string{"--text", "--", "--as=bot"}, true},
		{"bot send bullet list", []string{"im", "+messages-send", "--as", "bot", "--chat-id", "oc_1", "--text", "- item 1\n- item 2"}, true},
		{"bot reply frontmatter markdown", []string{"im", "+messages-reply", "--as", "bot", "--message-id", "om_1", "--markdown", "---\nDone"}, true},
		{"bot send negative value before --as", []string{"im", "+messages-send", "--chat-id", "oc_1", "--text", "-5%", "--as", "bot"}, true},
		{"bot send with --quiet before --as", []string{"im", "+messages-send", "--quiet", "--as", "bot", "--chat-id", "oc_1", "--text", "hi"}, true},
		{"bot send with --raw before --as", []string{"im", "+messages-send", "--raw", "--as", "bot", "--chat-id", "oc_1", "--text", "hi"}, true},
		{"actor flag consumed as text value", []string{"im", "+messages-send", "--text", "--as", "bot"}, false},
		{"unknown flag before dash stays fail-closed", []string{"im", "+messages-reply", "--as", "bot", "--future-flag", "--as", "user"}, false},
		{"ambiguous json before dash stays fail-closed", []string{"im", "+messages-reply", "--as", "bot", "--json", "--as", "user"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := g.CLIBotActor(tc.args); got != tc.want {
				t.Errorf("CLIBotActor = %v, want %v", got, tc.want)
			}
		})
	}
	if got := g.ActorLabel([]string{"im", "+messages-send", "--as", "bot", "--chat-id", "oc_1", "--text", "- item 1"}); got != "以机器人身份" {
		t.Errorf("ActorLabel for dash-prefixed bot send = %q, want 以机器人身份", got)
	}
}
