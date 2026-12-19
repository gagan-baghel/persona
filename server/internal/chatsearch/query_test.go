package chatsearch_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/chatsearch"
)

func TestDistinctWordsAndMatch(t *testing.T) {
	words := chatsearch.DistinctWords(" a b b c d e f g h i ")
	if !slices.Equal(words, []string{"a", "b", "c", "d", "e", "f", "g", "h"}) {
		t.Fatalf("distinct words %q", words)
	}
	if !chatsearch.Holds("hgfe dcba", words) || chatsearch.Holds("abcdefg", words) || chatsearch.Holds("abc", nil) {
		t.Fatal("a nonempty query must match every word, in any order")
	}
}

func TestWindowUsesOriginalRunes(t *testing.T) {
	left, right := strings.Repeat("😀", 41), strings.Repeat("a", 81)
	body := []rune(left + "x\r\n y" + right)
	want := "…" + strings.Repeat("😀", 40) + "x y" + strings.Repeat("a", 80) + "…"
	if got := chatsearch.Window(body, 41, 46); got != want {
		t.Fatalf("matched window %q, want %q", got, want)
	}
	want = left + "x y" + strings.Repeat("a", 74) + "…"
	if got := chatsearch.Window(body, 0, 0); got != want {
		t.Fatalf("unmapped window %q, want %q", got, want)
	}
}
