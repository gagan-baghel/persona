package source

import (
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// The request the progress card's sort button hands the main chat is the button's, in every language and for any
// count: the queue of the owner's words never takes it, so it never comes back as a line to sort. The owner's own
// words about sorting are still theirs.
func TestTheSortButtonsRequestIsNotTheOwners(t *testing.T) {
	for _, l := range i18n.Langs {
		for _, n := range []int{1, 13} {
			words := i18n.T(l, "assistant-owner_words.sort_request", i18n.Args{"count": n})
			if !NotOwnerWords(words) {
				t.Errorf("%s, %d: the sort button's request %q is taken as the owner's words", l, n, words)
			}
		}
	}
	for _, words := range []string{"帮我整理一下桌面上的文件", "Sort the photos from last weekend", "Sort the 13 items by date"} {
		if NotOwnerWords(words) {
			t.Errorf("%q is the owner's own words, not the button's", words)
		}
	}
}
