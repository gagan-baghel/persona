package searchtext_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/chatsearch/searchtext"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

// Replay persisted items through indexing and highlighting. Whole-text NFKC can compose
// adjacent runes even when the per-rune map cannot highlight the resulting character.
func TestSearchHistory(t *testing.T) {
	hidden := "<persona-context>quoted</persona-context>\n<persona-file name=\"private\" />" +
		"[Image #1] <pasted_content>😀 Ｋｅｙ 東京</pasted_content>\n<attached_images>private</attached_images>\n" +
		"<persona-action view=\"v\" action=\"a\">{\"hidden\":true}</persona-action>"
	for _, c := range []struct {
		name, role, text              string
		index, folded, query, snippet string
		ranges                        [][2]int
	}{
		{"attachments", "user", hidden,
			"😀 Ｋｅｙ 東京", "😀 key 東京", "key 東京", "😀 Ｋｅｙ 東京", [][2]int{{3, 6}, {7, 9}}},
		{"legacy attachments", "user", compat.LegacyContextTags(hidden),
			"😀 Ｋｅｙ 東京", "😀 key 東京", "key 東京", "😀 Ｋｅｙ 東京", [][2]int{{3, 6}, {7, 9}}},
		{"card fallback", "assistant", "## Done\r\n```persona-view\n{\"fallback\":\"**🚀 Café**\",\"title\":\"hidden\"}\n```",
			"Done\r\n🚀 Café", "done\r\n🚀 café", "🚀 CAFE\u0301", "Done 🚀 Café", [][2]int{{5, 7}, {8, 12}}},
		{"partial card", "assistant", "```persona-view\n{\"fallback\":\"oﬃce\",\"sections\":",
			"oﬃce\n", "office\n", "ff ice", "oﬃce", [][2]int{{1, 4}}},
		{"composed only when indexed", "user", "Cafe\u0301 ｶﾞ",
			"Cafe\u0301 ｶﾞ", "café ガ", "CAFÉ ガ", "Cafe\u0301 ｶﾞ", nil},
		{"joined emoji and overlaps", "user", "👩🏽‍💻 banana\n  ﬃ",
			"👩🏽‍💻 banana\n  ﬃ", "👩🏽‍💻 banana\n  ffi", "💻 ban ana ffi", "👩🏽‍💻 banana ﬃ", [][2]int{{5, 7}, {8, 12}, {15, 16}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			item := proto.Item{Kind: proto.KindText, Role: c.role, Text: c.text}
			body, ok := searchtext.IndexText(item)
			if !ok || body != c.index || searchtext.Fold(body) != c.folded {
				t.Fatalf("indexed %q (%v), folded %q", body, ok, searchtext.Fold(body))
			}
			words := searchtext.Words(c.query)
			if !searchtext.Matches(body, words) {
				t.Fatalf("missing match for %q", words)
			}
			snippet, ranges := searchtext.Snippet(body, words)
			if snippet != c.snippet || !reflect.DeepEqual(ranges, c.ranges) {
				t.Fatalf("got %q %v, want %q %v", snippet, ranges, c.snippet, c.ranges)
			}
		})
	}
}

func TestSearchHiddenHistory(t *testing.T) {
	for _, raw := range []string{
		`{"role":"user","kind":"text","text":"retry","injected":{"kind":"notice"}}`,
		`{"role":"user","kind":"text","text":"retry","source":{"kind":"auto-continue"}}`,
		`{"role":"user","kind":"text","text":"<persona-view-errors>hidden</persona-view-errors>"}`,
	} {
		var it proto.Item
		if err := json.Unmarshal([]byte(raw), &it); err != nil {
			t.Fatal(err)
		}
		if got, ok := searchtext.IndexText(it); ok || got != "" {
			t.Errorf("indexed %q (%v) from %s", got, ok, raw)
		}
	}
}

func TestSearchQueryLimitPrecedesNormalization(t *testing.T) {
	q := strings.Repeat("😀", 199) + "ﬃx"
	want := strings.Repeat("😀", 199) + "ffi"
	if got := searchtext.Words("  " + q); !reflect.DeepEqual(got, []string{want}) {
		t.Fatalf("words %q", got)
	}
}
