package agentnaming

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestAgentNameInstructionExamples(t *testing.T) {
	cases := []struct{ title, first, name string }{
		{"◑ Claude Code", "修复导出图片丢失。", "修复导出图片"},
		{"在示例 App 的列表页增加分类筛选…", "在示例 App 的列表页增加分类筛选，空筛选时显示所有项目。", "增加列表分类筛选"},
		{"你是收件箱评审助手，执行一次只读审查…", "你是收件箱评审助手，执行一次只读审查，检查消息去重。", "审查收件箱消息去重"},
		{"参考已有的示例账户，检查代理设置…", "参考已有的示例账户，检查代理设置是否一致。", "检查账户代理设置"},
		{"这个如果合并到发布分支后，需要哪些检查…", "这个如果合并到发布分支后，需要哪些检查才能发布？", "核对发布前检查"},
		{"增加每周备份", "增加每周备份", "支持每周备份"},
		{"检查导出表格的列宽及图片保留规则，确保更长的内容不会被截断且每一张图片都可以正常显示", "检查导出表格的列宽及图片保留规则。", "修复表格导出布局"},
	}
	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			s, f, calls := namingFixtureAN1(t, func(w http.ResponseWriter, r *http.Request) { namingReplyAN1(w, tc.name) })
			f.sessions["server"][0].Title = tc.title
			f.sessions["server"][0].Agent = "claude"
			f.items[0].Text = tc.first
			c := f.sessions["server"][0]
			if !s.TryName(context.Background(), "server", c, time.Now()) || s.DisplayName("server", c) != tc.name {
				t.Fatal("instruction title did not become its task name")
			}
			if s.TryName(context.Background(), "server", c, time.Now()) || calls.Load() != 1 {
				t.Fatal("instruction correction repeated a paid call")
			}
			t.Logf("%q -> %q", tc.title, tc.name)
		})
	}
}
