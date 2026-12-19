package kbhistory

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

func TestHistoryWindowsMergesMentionsBeforeOwnerAnchor(t *testing.T) {
	tests := []struct {
		name    string
		anchors []history.PositionAnchor
		span    int
		want    []historyWindow
	}{
		{
			name: "single mention inside owner pre-context",
			anchors: []history.PositionAnchor{
				{Pos: 580, Mine: false},
				{Pos: 600, Mine: true},
			},
			span: 50,
			want: []historyWindow{{lo: 550, hi: 650}},
		},
		{
			name: "multiple mentions inside owner pre-context",
			anchors: []history.PositionAnchor{
				{Pos: 200, Mine: false},
				{Pos: 560, Mine: false},
				{Pos: 580, Mine: false},
				{Pos: 600, Mine: true},
			},
			span: 50,
			want: []historyWindow{{lo: 200, hi: 200}, {lo: 550, hi: 650}},
		},
		{
			name: "mention directly adjacent to owner lower bound",
			anchors: []history.PositionAnchor{
				{Pos: 549, Mine: false},
				{Pos: 600, Mine: true},
			},
			span: 50,
			want: []historyWindow{{lo: 549, hi: 650}},
		},
		{
			name: "owner window clamped to zero covers earlier mention",
			anchors: []history.PositionAnchor{
				{Pos: 5, Mine: false},
				{Pos: 10, Mine: true},
			},
			span: 50,
			want: []historyWindow{{lo: 0, hi: 60}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// The legacy cases configure the mine span only; mention-only anchors keep a zero span (the anchor alone).
			got := historyWindows(tc.anchors, tc.span, 0)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("historyWindows(%+v, %d, 0) = %+v, want %+v", tc.anchors, tc.span, got, tc.want)
			}
		})
	}
}

func TestHistoryPositionalKeepsPreMentionContextBeforeOwnerReply(t *testing.T) {
	const n = 700
	start := recentStart(n, 10*time.Minute)
	msgs := historyConv("g", n, start, 10*time.Minute, 600)
	msgs[560].Mentioned = true
	msgs[580].Mentioned = true
	src := positionalSource("g", msgs, 600)
	for _, p := range []int{560, 580} {
		m := msgs[p]
		src.anchors[m.At.Year()] = append(src.anchors[m.At.Year()], history.HistoryAnchor{
			Chat:     "g",
			Position: m.Position,
			At:       m.At,
			Mention:  true,
		})
	}
	ht := newHistoryTest(t, src)
	ht.plan(true, nil)
	ht.run()

	want := span(550, 650)
	if got := ht.kept("g"); !slices.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
	text := ht.text("g")
	if strings.Count(text, "[……此处省略 550 条]") != 1 { // i18n-ignore: archive data
		t.Fatalf("expected single 550-message omission before window:\n%s", text)
	}
	if strings.Count(text, "省略") != 1 { // i18n-ignore: archive data
		t.Fatalf("unexpected extra omission lines:\n%s", text)
	}
}
