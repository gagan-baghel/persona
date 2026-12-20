package materialalgo

import (
	"strings"
	"testing"
	"time"
)

func transcriptTime() time.Time {
	return time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
}

func TestRenderTranscript(t *testing.T) {
	start := transcriptTime()
	zone := time.UTC
	cases := []struct {
		name string
		in   TranscriptInput
		want string
	}{
		{
			name: "title segments bookmarks echo sorted by time",
			in: TranscriptInput{
				Title:     "周会",
				StartedAt: start,
				Zone:      zone,
				Segments: []TranscriptSegment{
					{Start: 65.5, Text: "later   line"},
					{Start: 0, Text: "hello   world"},
					{Start: 5, Text: "Persona said", Echo: true},
				},
				Bookmarks: []TranscriptBookmark{{At: 3, Label: "灰度时间"}},
			},
			want: "# 录音 · 周会 · 2026-11-05 12:00 · UTC\n\n" +
				"- 12:00:00 hello world\n" +
				"- 12:00:03 [书签] 灰度时间\n" +
				"- 12:00:05 [Persona 回声] Persona said\n" +
				"- 12:01:05 later line\n",
		},
		{
			name: "AI title used when title empty",
			in: TranscriptInput{
				AITitle:   "AI 标题",
				StartedAt: start,
				Zone:      zone,
				Segments:  []TranscriptSegment{{Start: 1, Text: "hi"}},
			},
			want: "# 录音 · AI 标题 · 2026-11-05 12:00 · UTC\n\n" +
				"- 12:00:01 hi\n",
		},
		{
			name: "title wins over AI title",
			in: TranscriptInput{
				Title:     "用户标题",
				AITitle:   "AI 标题",
				StartedAt: start,
				Zone:      zone,
			},
			want: "# 录音 · 用户标题 · 2026-11-05 12:00 · UTC\n\n",
		},
		{
			name: "no title omits the title separator",
			in: TranscriptInput{
				StartedAt: start,
				Zone:      zone,
			},
			want: "# 录音 · 2026-11-05 12:00 · UTC\n\n",
		},
		{
			name: "nil zone falls back to UTC",
			in: TranscriptInput{
				StartedAt: start,
				Segments:  []TranscriptSegment{{Start: 0, Text: "hi"}},
			},
			want: "# 录音 · 2026-11-05 12:00 · UTC\n\n" +
				"- 12:00:00 hi\n",
		},
		{
			name: "zone shifts clock times and header name",
			in: TranscriptInput{
				StartedAt: start,
				Zone:      mustZone(t, "Asia/Shanghai"),
				Segments:  []TranscriptSegment{{Start: 0, Text: "hi"}},
			},
			want: "# 录音 · 2026-11-05 20:00 · Asia/Shanghai\n\n" +
				"- 20:00:00 hi\n",
		},
		{
			name: "whitespace folded and trailing line spaces trimmed for empty text",
			in: TranscriptInput{
				StartedAt: start,
				Zone:      zone,
				Segments: []TranscriptSegment{
					{Start: 0, Text: "   "},
					{Start: 1, Text: "a\n\tb   c"},
				},
			},
			want: "# 录音 · 2026-11-05 12:00 · UTC\n\n" +
				"- 12:00:00\n" +
				"- 12:00:01 a b c\n",
		},
		{
			name: "bookmark label folded and clipped to 200 runes with ellipsis",
			in: TranscriptInput{
				StartedAt: start,
				Zone:      zone,
				Bookmarks: []TranscriptBookmark{{At: 2, Label: strings.Repeat("标", MaxOneLineRunes+10)}},
			},
			want: "# 录音 · 2026-11-05 12:00 · UTC\n\n" +
				"- 12:00:02 [书签] " + strings.Repeat("标", MaxOneLineRunes) + "…\n",
		},
		{
			name: "same timestamp keeps stable input order segments then bookmarks",
			in: TranscriptInput{
				StartedAt: start,
				Zone:      zone,
				Segments: []TranscriptSegment{
					{Start: 7, Text: "first"},
					{Start: 7, Text: "second"},
				},
				Bookmarks: []TranscriptBookmark{
					{At: 7, Label: "bm one"},
					{At: 7, Label: "bm two"},
				},
			},
			want: "# 录音 · 2026-11-05 12:00 · UTC\n\n" +
				"- 12:00:07 first\n" +
				"- 12:00:07 second\n" +
				"- 12:00:07 [书签] bm one\n" +
				"- 12:00:07 [书签] bm two\n",
		},
		{
			name: "sub-second start truncates the formatted clock",
			in: TranscriptInput{
				StartedAt: start,
				Zone:      zone,
				Segments:  []TranscriptSegment{{Start: 65.9, Text: "x"}},
			},
			want: "# 录音 · 2026-11-05 12:00 · UTC\n\n" +
				"- 12:01:05 x\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RenderTranscript(tc.in); got != tc.want {
				t.Fatalf("RenderTranscript() mismatch\n--- got ---\n%q\n--- want ---\n%q", got, tc.want)
			}
		})
	}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("zone %s unavailable: %v", name, err)
	}
	return l
}
