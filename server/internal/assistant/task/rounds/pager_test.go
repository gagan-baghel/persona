package rounds

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func roundIDs(rounds []assistantwire.TodoRound) []string {
	out := make([]string, len(rounds))
	for i, r := range rounds {
		out[i] = r.ID
	}
	return out
}

func TestPagePaginatesLatestBeforeCursor(t *testing.T) {
	rounds := []assistantwire.TodoRound{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}

	page, more, ok := Page(rounds, "", 2)
	if !ok || !more {
		t.Fatalf("latest page: ok=%v more=%v", ok, more)
	}
	if got := roundIDs(page); len(got) != 2 || got[0] != "c" || got[1] != "d" {
		t.Fatalf("latest page = %v, want [c d]", got)
	}

	page, more, ok = Page(rounds, "c", 1)
	if !ok || !more {
		t.Fatalf("before c: ok=%v more=%v", ok, more)
	}
	if got := roundIDs(page); len(got) != 1 || got[0] != "b" {
		t.Fatalf("before c page = %v, want [b]", got)
	}

	// The cursor on the first round answers an empty page with more=false and ok=true.
	page, more, ok = Page(rounds, "a", 5)
	if !ok || more || len(page) != 0 {
		t.Fatalf("before first: page=%v more=%v ok=%v", page, more, ok)
	}

	// An unknown cursor is a conflict, not an empty page.
	if _, _, ok = Page(rounds, "gone", 2); ok {
		t.Fatal("unknown cursor must report ok=false")
	}

	// A page is never nil, so the wire writes [].
	page, _, _ = Page(nil, "", 2)
	if page == nil || len(page) != 0 {
		t.Fatalf("empty page must be non-nil: %#v", page)
	}
}

func TestLimitDefaultsAndCaps(t *testing.T) {
	for raw, want := range map[string]int{
		"":                     DefaultPage,
		"0":                    DefaultPage,
		"-3":                   DefaultPage,
		"x":                    DefaultPage,
		"7":                    7,
		"100":                  MaxPage,
		"1000":                 MaxPage,
		"99999999999999999999": MaxPage,
	} {
		if got := Limit(raw); got != want {
			t.Errorf("Limit(%q) = %d, want %d", raw, got, want)
		}
	}
}
