package linkroles

import "testing"

func TestLegacyReportPRRequiresOneDistinctDelivery(t *testing.T) {
	const delivery = "https://github.com/example/project/pull/12"
	for _, tc := range []struct{ text, want string }{
		{delivery + "\n" + delivery + "#discussion_r123", delivery},
		{delivery + "\nhttps://github.com/example/project/pull/13", ""},
	} {
		if got, seen, reference := LegacyReportPR(tc.text); got != tc.want || !seen || reference {
			t.Errorf("LegacyReportPR(%q) = %q, %t, %t, want %q, true, false", tc.text, got, seen, reference, tc.want)
		}
	}
}

func TestReferenceReportLinks(t *testing.T) {
	own := "https://github.com/o/r/pull/1"
	foreign := "https://github.com/o/r/pull/10"
	other := "https://github.com/o/r/pull/11"
	raws := []string{own, foreign, other}
	for _, tc := range []struct {
		name string
		text string
		want []string
	}{
		{
			name: "related work line",
			text: "Done with the fix.\nRelated work: " + foreign + " tracks the upstream dependency.\nDelivery PR: " + own + "\n",
			want: []string{foreign},
		},
		{
			name: "background bullet",
			text: "- Background: " + foreign + "\nMerged our own change in " + own,
			want: []string{foreign},
		},
		{
			name: "not this delivery clause",
			text: foreign + " is related work, not this task's delivery. Our PR is " + own + ".",
			want: []string{foreign},
		},
		{
			name: "Chinese upstream heading and ownership disclaimer",
			text: "- 上游编译修复 PR " + foreign + "\n此 PR " + other + " 已由他人完成，非本任务交付。交付是 " + own, // i18n-ignore: report fixture
			want: []string{foreign, other},
		},
		{
			name: "Chinese reference and related headings",
			text: "参考历史 PR：" + foreign + "\n相关工作：" + other + "\n本任务的 PR：" + own, // i18n-ignore: report fixture
			want: []string{foreign, other},
		},
		{
			name: "Japanese reference heading and ownership disclaimer",
			text: "- 参考資料：" + foreign + "\nこの PR " + other + " は別の担当者が対応済み。本タスクの成果は " + own, // i18n-ignore: report fixture
			want: []string{foreign, other},
		},
		{
			name: "Japanese review does not change ownership",
			text: "本タスクの PR " + own + " は別の担当者がレビューした。", // i18n-ignore: report fixture
		},
		{
			name: "citation footer",
			text: "Shipped in " + own + ".\n<oai-mem-citation>\n<citation_entries>\nnotes:1|note=[see " + other + "]\n</citation_entries>\n</oai-mem-citation>",
			want: []string{other},
		},
		{
			name: "plain wording adds no legacy reference markers",
			text: "Status: done\nPR: " + own + " and a follow-up " + foreign + " ready for review.",
			want: nil,
		},
		{
			// A bare "background" inside a delivery sentence must not demote the task's own PR (P1 review finding).
			name: "background worker delivery stays delivery",
			text: "Fixed the background sync worker in " + own + " and shipped it.",
			want: nil,
		},
		{
			name: "sentence initial background sync worker delivery stays delivery",
			text: "Background sync worker fixed in " + own,
			want: nil,
		},
		{
			// Explicit framing still marks the link reference, including the colon form and the "as background" form.
			name: "explicit background framing is reference",
			text: own + " is included as background only; our delivery is " + foreign + ".",
			want: []string{own},
		},
		{
			// Mid-sentence colon framing, not a line-start marker: only the link inside that sentence is reference.
			name: "background colon clause is reference",
			text: "See background: " + foreign + " for the upstream bug. Delivery landed in " + own + ".",
			want: []string{foreign},
		},
		{
			name: "empty text",
			text: "",
			want: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ReferenceReportLinks(tc.text, raws)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for _, u := range tc.want {
				if !got[u] {
					t.Fatalf("expected %s marked reference, got %v", u, got)
				}
			}
		})
	}
}
