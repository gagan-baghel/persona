package relayfold

import (
	"strings"
	"testing"
	"time"
)

func TestQuoteExcerptFoldsWhitespaceAndKeepsOriginalBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		words string // already folded by the caller (textfmt.OneLine)
		want  string
	}{
		{
			name:  "plain contiguous words",
			text:  "paint the bridge and mark the west trail",
			words: "mark the west trail",
			want:  "mark the west trail",
		},
		{
			name:  "tabs and line breaks between selected words survive",
			text:  "new trail-label, 四季花園\n\twith a bridge",
			words: "四季花園 with a bridge",
			want:  "四季花園\n\twith a bridge",
		},
		{
			name:  "ideographic spaces fold like other whitespace",
			text:  "四季花園　 with",
			words: "四季花園 with",
			want:  "四季花園　 with",
		},
		{
			name:  "selector is a prefix of the folded text",
			text:  "  green   label  ",
			words: "green label",
			want:  "green   label",
		},
		{
			name:  "match starts inside the first field",
			text:  "xabcdef y",
			words: "bcd",
			want:  "bcd",
		},
		{
			name:  "match ends inside a later field",
			text:  "abcdef ghijkl",
			words: "def gh",
			want:  "def gh",
		},
		{
			name:  "CJK selector",
			text:  "old route, 四季花園",
			words: "四季花園",
			want:  "四季花園",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := QuoteExcerpt(tc.text, tc.words); got != tc.want {
				t.Fatalf("QuoteExcerpt(%q, %q) = %q, want %q", tc.text, tc.words, got, tc.want)
			}
		})
	}
}

func TestQuoteExcerptNoMatch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		words string
	}{
		{"missing words", "paint the bridge", "mark the trail"},
		{"selector longer than text", "short", "this selector is much longer than the text"},
		{"empty selector", "paint the bridge", ""},
		{"folded text empty", "   \n\t ", "paint"},
		{"case sensitive", "Paint the Bridge", "paint the bridge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := QuoteExcerpt(tc.text, tc.words); got != "" {
				t.Fatalf("QuoteExcerpt(%q, %q) = %q, want empty", tc.text, tc.words, got)
			}
		})
	}
}

// Two passages with the same folded prefix must return distinct original spans when the
// whitespace differs, and a clipped span keeps the selector's exact byte extent.
func TestQuoteExcerptDistinctPassages(t *testing.T) {
	text := "prefix one\nmiddle two\tend"
	first := QuoteExcerpt(text, "prefix one")
	second := QuoteExcerpt(text, "middle two end")
	if first != "prefix one" || second != "middle two\tend" {
		t.Fatalf("spans = %q, %q", first, second)
	}
	if !strings.HasPrefix(text, first) {
		t.Fatal("the excerpt must be the original bytes, not a re-render")
	}
}

func TestQuoteNote(t *testing.T) {
	if got := QuoteNote("m-owner", false); !strings.Contains(got, "The user's message m-owner went with it verbatim.") ||
		!strings.Contains(got, "records their words.") || strings.Contains(got, "Part of") {
		t.Fatalf("whole-message note = %q", got)
	}
	part := QuoteNote("m-owner", true)
	if !strings.Contains(part, " Part of the user's message m-owner went with it verbatim.") ||
		!strings.Contains(part, "records those words.") {
		t.Fatalf("part note = %q", part)
	}
}

func TestQuotePlaceName(t *testing.T) {
	const main = "conv-main"
	for _, tc := range []struct {
		id, title string
		name      string
		main      bool
	}{
		{"", "some title", "", false},
		{main, "main title must be ignored", "", true},
		{"conv-owner", "1205 | 研究 | 导出", "1205 | 研究 | 导出", false},
		{"conv-named-empty", "", "", false},
	} {
		if name, isMain := QuotePlaceName(tc.id, main, tc.title); name != tc.name || isMain != tc.main {
			t.Errorf("QuotePlaceName(%q, %q, %q) = %q, %v; want %q, %v", tc.id, main, tc.title, name, isMain, tc.name, tc.main)
		}
	}
}

func TestQuoteTime(t *testing.T) {
	utc := time.Date(2026, 12, 5, 11, 40, 0, 0, time.UTC)
	if got := QuoteTime(utc, nil); !got.Equal(utc) || got.Location() != time.UTC {
		t.Fatalf("nil zone = %v, want UTC", got)
	}
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	got := QuoteTime(utc, shanghai)
	if want := utc.In(shanghai); !got.Equal(want) || got.Format("15:04") != "19:40" {
		t.Fatalf("QuoteTime = %v, want %v (19:40 Shanghai)", got, want)
	}
}
