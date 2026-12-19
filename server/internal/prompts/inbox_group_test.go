package prompts

import (
	"strings"
	"testing"
)

func TestInboxGroupPrefersMatchingOpenChatEvents(t *testing.T) {
	for _, tc := range []struct {
		name, language        string
		alert, followup, open string
	}{
		{"zh-Hans", "", "同一监控告警群连续重复报同一告警", "连续追问、补充同一问题", "已有的对应未处理事件"},
		{"en", "English", "repeated notifications of the same alert in a monitoring chat", "consecutive questions and updates on one issue", "matching open event"},
		{"ja", "日本語", "同じ監視グループで同じアラートが続く", "単一の障害を扱うオンコール・調査グループで追加の質問や情報", "該当する未処理案件"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, line := range strings.Split(RenderInboxGroup(InboxGroup{Language: tc.language}), "\n") {
				if strings.Contains(line, tc.alert) && strings.Contains(line, tc.followup) && strings.Contains(line, tc.open) {
					return
				}
			}
			t.Fatal("expected one rule assigning duplicate alerts and same-issue follow-ups to a matching open event")
		})
	}
}

func TestInboxGroupKeepsDifferentSendersOnTheSameMatter(t *testing.T) {
	for _, tc := range []struct {
		name, language                                 string
		group, members, matter, mentions, open, sender string
	}{
		{"zh-Hans", "", "普通群聊", "不同成员", "同一问题、数据异常或请求", "提问、补充或分别 @ 用户", "该群对应的未处理事件", "不要按发件人拆分"},
		{"en", "English", "regular group chat", "different members", "same issue, data anomaly, or request", "ask, follow up, or separately mention the user", "group's matching open event", "Do not split it by sender"},
		{"ja", "日本語", "通常のグループチャット", "複数のメンバー", "同じ問題、データの異常、または依頼", "別々にユーザーをメンション", "そのグループの該当する未処理案件", "送信者ごとに分けない"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, line := range strings.Split(RenderInboxGroup(InboxGroup{Language: tc.language}), "\n") {
				if strings.Contains(line, tc.group) && strings.Contains(line, tc.members) && strings.Contains(line, tc.matter) &&
					strings.Contains(line, tc.mentions) && strings.Contains(line, tc.open) && strings.Contains(line, tc.sender) {
					return
				}
			}
			t.Fatal("expected one rule assigning different group members' same-matter messages to the matching open event")
		})
	}
}
