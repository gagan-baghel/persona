package prompts

import (
	"strings"
	"testing"
	"time"
)

func TestSnapshotCollaborationRoleContract(t *testing.T) {
	for _, lang := range []struct {
		language           string
		readonly, delegate string
	}{
		{"", "只读", "始终委派"},
		{"English", "read-only", "always delegate"},
		{"日本語", "読み取り専用", "常に委任"},
	} {
		t.Run(lang.language, func(t *testing.T) {
			snapshot := Snapshot{
				Now: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), Zone: "UTC", Language: lang.language,
				Roles: []SnapshotRole{{Handle: "guard", Readonly: true, DelegationMode: "always", Launcher: "local"}},
			}
			got := RenderSnapshot(snapshot)
			want := "  - @guard · local · " + lang.readonly + " · " + lang.delegate + "\n"
			if !strings.Contains(got, want) {
				t.Fatalf("snapshot missing %q:\n%s", want, got)
			}
		})
	}
}

func TestSnapshotCollaborationRoles(t *testing.T) {
	for _, lang := range []struct {
		language       string
		heading        string
		missingProfile string
	}{
		{"", "协作角色（按任务和角色描述选择 `tier`）", "模型方案已不存在"},
		{"English", "Collaboration roles (choose `tier` by task and role description)", "Missing model profile"},
		{"日本語", "協力ロール（タスクに合う説明から `tier` を選ぶ）", "モデルプロファイルが見つかりません"},
	} {
		t.Run(lang.language, func(t *testing.T) {
			snapshot := Snapshot{
				Now: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), Zone: "UTC",
				Language: lang.language, DefaultCodingAgent: "Legacy coding default",
				Roles: []SnapshotRole{{
					Handle: "review", Name: "Deep review", Launcher: "local", Model: "review-model",
					Effort: "high", Speed: "fast", Description: "Review changes with a clear checklist.",
				}},
			}
			for _, tc := range []struct {
				profile *SnapshotProfile
				suffix  string
			}{
				{nil, ""},
				{&SnapshotProfile{ID: "focus", Name: "Focus"}, " · Focus (focus)"},
				{&SnapshotProfile{ID: "focus", Gone: true}, " · " + lang.missingProfile + " (focus)"},
			} {
				snapshot.ModelProfile = tc.profile
				got := RenderSnapshot(snapshot)
				want := "- " + lang.heading + tc.suffix + "\n  - @review (Deep review) · local · review-model · high · fast — Review changes with a clear checklist.\n"
				if !strings.Contains(got, want) {
					t.Errorf("snapshot missing role section %q:\n%s", want, got)
				}
				if strings.Contains(got, snapshot.DefaultCodingAgent) {
					t.Error("snapshot rendered a Coding default alongside the role catalog")
				}
			}
		})
	}
}
