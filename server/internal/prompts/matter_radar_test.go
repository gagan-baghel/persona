package prompts

import (
	"strings"
	"testing"
)

func TestMatterRadarGoldens(t *testing.T) {
	for lang, want := range map[string]string{
		"English": "Open matters 1, unassigned 0, overdue handoffs 0, background jobs 2 (alerts 0)",
		"":        "活跃事项 1，无载体 0，交接超时 0，后台作业 2（告警 0）",
		"日本語":     "進行中 1 件、引き継ぎ漏れ 0 件、引き継ぎ遅延 0 件、バックグラウンド作業 2 件（警告 0 件）",
	} {
		r := MatterRadar{Language: lang, Matters: 1, Jobs: 2}
		if got := RenderMatterRadar(r, false); got != want {
			t.Fatalf("%q: %q", lang, got)
		}
		if got := RenderMatterRadar(r, true); got != "" {
			t.Fatal(got)
		}
		r.Alerts = 1
		for range 20 {
			r.Items = append(r.Items, MatterAlert{Kind: "job", Title: strings.Repeat("a", 70)})
		}
		if got := RenderMatterRadar(r, true); len(got) > 1200 || !strings.Contains(got, "- job") {
			t.Fatal(got)
		}
	}
}

func TestMatterWakeGoldens(t *testing.T) {
	for _, tc := range []struct{ lang, notice, main string }{
		{"English", "This task has no active next step. Check progress and arrange a continuation.", "2 open tasks still have no next step after 30 minutes. Check with their supervisors."},
		{"", "任务无人接续，请核实进度并安排下一步。", "2 项工作已连续 30 分钟无人接续，请联系主管核实。"},
		{"日本語", "作業が止まっています。進捗を確認し、次の手順を手配してください。", "30分間引き継がれていない作業が2件あります。担当者と次の手順を確認してください。"},
	} {
		if got := RenderMatterWake(tc.lang, 1, false); got != tc.notice {
			t.Fatal(got)
		}
		if got := RenderMatterWake(tc.lang, 2, true); got != tc.main {
			t.Fatal(got)
		}
	}
}
