package prompts

import (
	"strings"
	"testing"
)

func TestRenderParentCloseoutWakeTerminalOutcomes(t *testing.T) {
	mixed := []ParentCloseoutChild{
		{ID: "todo_1", Title: "Ship backend", PRs: []string{"https://github.com/example/app/pull/1"}, Outcome: ParentCloseoutOutcomeDone, Summary: "Merged and verified"},
		{ID: "todo_2", Title: "Migrate legacy job", Outcome: ParentCloseoutOutcomeCancelled, Summary: "Superseded by new design"},
		{ID: "todo_3", Title: "Run smoke suite", Outcome: ParentCloseoutOutcomeStartFailed, Summary: "Target machine offline"},
	}

	cases := []struct {
		name      string
		lang      string
		mustHave  []string
		forbidden []string
	}{
		{
			name: "English",
			lang: "English",
			mustHave: []string{
				"reached a terminal state",
				"1 done, 1 cancelled, 1 failed to start",
				`[done] "Ship backend" (todo_1; PRs: https://github.com/example/app/pull/1; conclusion: Merged and verified)`,
				`[cancelled] "Migrate legacy job" (todo_2; reason: Superseded by new design)`,
				`[start_failed] "Run smoke suite" (todo_3; error: Target machine offline)`,
				"Do not report this parent as fully completed",
			},
			forbidden: []string{"are now done.", "Completed children:"},
		},
		{
			name: "Japanese",
			lang: "Japanese",
			mustHave: []string{
				"すべて終了状態になりました",
				"完了 1 件、キャンセル 1 件、起動失敗 1 件",
				`[完了] 「Ship backend」（todo_1；PR：https://github.com/example/app/pull/1；結論：Merged and verified）`,
				`[キャンセル] 「Migrate legacy job」（todo_2；理由：Superseded by new design）`,
				`[起動失敗] 「Run smoke suite」（todo_3；エラー：Target machine offline）`,
				"すべて完了したとは報告せず",
			},
			forbidden: []string{"すべて完了しました。", "完了した子 To-Do："},
		},
		{
			name: "Chinese",
			lang: "Chinese",
			mustHave: []string{
				"均已进入终态",
				"已完成 1 个、已取消 1 个、启动失败 1 个",
				`[已完成] 「Ship backend」（todo_1；PR：https://github.com/example/app/pull/1；结论：Merged and verified）`,
				`[已取消] 「Migrate legacy job」（todo_2；原因：Superseded by new design）`,
				`[启动失败] 「Run smoke suite」（todo_3；错误：Target machine offline）`,
				"切勿回报为全部成功完成",
			},
			forbidden: []string{"均已完成。", "已完成子待办："},
		},
		{
			name: "EmptyLanguageLegacyChinese",
			lang: "",
			mustHave: []string{
				"均已进入终态",
				"[已取消]",
				"[启动失败]",
				"切勿回报为全部成功完成",
			},
			forbidden: []string{"均已完成。"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderParentCloseoutWake(ParentCloseoutWake{
				Language: tc.lang,
				Children: mixed,
				Notes:    "Release rollout",
			})
			for _, want := range tc.mustHave {
				if !strings.Contains(got, want) {
					t.Errorf("container wake missing %q:\n%s", want, got)
				}
			}
			for _, bad := range tc.forbidden {
				if strings.Contains(got, bad) {
					t.Errorf("container wake must not contain %q:\n%s", bad, got)
				}
			}

			concern := RenderParentCloseoutWake(ParentCloseoutWake{
				Language: tc.lang,
				Concern:  true,
				Children: mixed,
			})
			if !strings.Contains(concern, "concern_report") || strings.Contains(concern, "todo_complete") {
				t.Errorf("concern wake lost concern_report boundary:\n%s", concern)
			}
			for _, bad := range tc.forbidden {
				if strings.Contains(concern, bad) {
					t.Errorf("concern wake must not contain %q:\n%s", bad, concern)
				}
			}

			personal := RenderParentCloseoutWake(ParentCloseoutWake{
				Language: tc.lang,
				Personal: true,
				Children: mixed[1:2],
			})
			if strings.Contains(personal, "todo_complete") {
				t.Errorf("personal mixed wake should not instruct todo_complete:\n%s", personal)
			}
		})
	}
}

func TestRenderPRMergedWakeWithMixedConcernChildren(t *testing.T) {
	children := []ParentCloseoutChild{
		{ID: "todo_1", Title: "Check metrics", Outcome: ParentCloseoutOutcomeDone, Summary: "Healthy"},
		{ID: "todo_2", Title: "Check canary", Outcome: ParentCloseoutOutcomeCancelled, Summary: "Skipped"},
	}
	for _, lang := range []string{"English", "Japanese", "Chinese"} {
		got := RenderPRMergedWake(PRMergedWake{
			Language: lang,
			PRURL:    "https://github.com/example/app/pull/99",
			Concern:  true,
			Children: children,
		})
		if !strings.Contains(got, "todo_1") || !strings.Contains(got, "todo_2") || !strings.Contains(got, "Skipped") {
			t.Fatalf("%s concern PR wake missing child outcomes:\n%s", lang, got)
		}
		if strings.Contains(got, "Completed children:") || strings.Contains(got, "已完成子待办：") || strings.Contains(got, "完了した子 To-Do：") {
			t.Fatalf("%s concern PR wake mislabeled mixed children as all completed:\n%s", lang, got)
		}
	}
}
