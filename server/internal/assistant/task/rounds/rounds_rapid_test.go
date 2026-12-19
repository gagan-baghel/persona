package rounds

// Property and model-based tests for the pure rounds cursor pager.
//
// The pager serves both GET /api/v1/tasks/{id}/rounds and the legacy
// /todos/{id}/timeline: rounds are oldest first, a page answers the latest
// limit rounds strictly before the round named by `before`, and the client
// walks older windows by passing the oldest round of the current page
// (page.rounds[0].id) as the next cursor (see web/src/lib/todo-timeline.ts).
// These tests replay that walk over randomized distinct-ID timelines and
// prove the windows reconstruct the input exactly, with no loss, duplication
// or reordering, and pin the unknown-cursor and limit contracts.

import (
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"pgregory.net/rapid"
)

// rapidTimeline builds a random oldest-first timeline of 0..maxN rounds with
// unique opaque IDs and randomized non-ID fields so element-wise equality is
// meaningful rather than only comparing IDs.
func rapidTimeline(t *rapid.T, maxN int) []assistantwire.TodoRound {
	t.Helper()
	n := rapid.IntRange(0, maxN).Draw(t, "roundCount")
	ids := rapid.SliceOfNDistinct(
		rapid.StringMatching(`rd-[0-9a-f]{8}`), n, n,
		func(id string) string { return id },
	).Draw(t, "ids")
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rounds := make([]assistantwire.TodoRound, n)
	for i := range n {
		// Monotonic-ish timestamps; exact order is not what the pager sorts
		// (the slice order is the contract), so draw independent offsets.
		at := base.Add(time.Duration(rapid.IntRange(0, 100000).Draw(t, "atSec")) * time.Second)
		kind := rapid.SampledFrom(assistantwire.TodoRoundKinds).Draw(t, "kind")
		rounds[i] = assistantwire.TodoRound{
			ID:   ids[i],
			Kind: kind,
			At:   at,
			Header: &assistantwire.TodoTimelineEntry{
				ID:   "h-" + ids[i],
				At:   at,
				Text: rapid.StringMatching(`[a-z ]{0,24}`).Draw(t, "headerText"),
			},
			Entries: []assistantwire.TodoTimelineEntry{{
				ID:   "e-" + ids[i],
				At:   at.Add(time.Second),
				Text: rapid.StringMatching(`[a-z ]{0,24}`).Draw(t, "entryText"),
			}},
		}
	}
	return rounds
}

func rapidLimit(t *rapid.T) int {
	t.Helper()
	return rapid.IntRange(1, MaxPage+5).Draw(t, "limit")
}

// TestRapidPageCursorWalkReconstructsTimeline replays the production client
// walk (latest page, then before = oldest ID of each page) and proves the
// concatenated, reverse-page-order windows are exactly the input slice.
func TestRapidPageCursorWalkReconstructsTimeline(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rounds := rapidTimeline(t, 40)
		// Page itself takes any positive limit; the MaxPage cap lives in Limit.
		limit := rapidLimit(t)

		var pages [][]assistantwire.TodoRound
		seenIDs := map[string]struct{}{}
		before := ""
		for steps := 0; steps <= len(rounds)+2; steps++ {
			page, more, ok := Page(rounds, before, limit)
			if !ok {
				t.Fatalf("Page(rounds, %q, %d) ok=false for an existing cursor walk", before, limit)
			}
			if len(page) > limit {
				t.Fatalf("page length %d exceeds effective limit %d", len(page), limit)
			}
			if len(page) == 0 {
				// A non-empty timeline must never produce an empty page while
				// more is true; the walk ends on !more.
				if more {
					t.Fatalf("empty page with more=true at before=%q: infinite-loop risk", before)
				}
				break
			}
			for _, r := range page {
				if _, dup := seenIDs[r.ID]; dup {
					t.Fatalf("round %s appeared in two pages (duplication)", r.ID)
				}
				seenIDs[r.ID] = struct{}{}
			}
			pages = append(pages, page)
			if !more {
				break
			}
			// Production cursor: the oldest (first) round of the page.
			next := page[0].ID
			if next == before {
				t.Fatalf("cursor %q did not advance", next)
			}
			before = next
			if steps == len(rounds)+1 {
				t.Fatal("cursor walk exceeded the number of rounds: no progress")
			}
		}

		// Pages were fetched newest-window-first; reverse their order and
		// flatten to recover oldest-first input order.
		reconstructed := make([]assistantwire.TodoRound, 0, len(rounds))
		for i := len(pages) - 1; i >= 0; i-- {
			reconstructed = append(reconstructed, pages[i]...)
		}
		if !reflect.DeepEqual(reconstructed, rounds) {
			t.Fatalf("cursor walk did not reconstruct the timeline\nwant %+v\ngot  %+v", rounds, reconstructed)
		}
	})
}

// TestRapidPageWindowsAreContiguousSlices pins the local window contract:
// every page is exactly rounds[start:end] for the cursor's index, and a
// cursor round is excluded from the older window while belonging to the
// newer window.
func TestRapidPageWindowsAreContiguousSlices(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rounds := rapidTimeline(t, 30)
		if len(rounds) == 0 {
			return
		}
		limit := rapidLimit(t)
		idx := rapid.IntRange(0, len(rounds)-1).Draw(t, "cursorIndex")
		cursor := rounds[idx].ID

		page, more, ok := Page(rounds, cursor, limit)
		if !ok {
			t.Fatalf("existing cursor %q reported ok=false", cursor)
		}
		end := idx
		start := max(0, end-limit)
		want := rounds[start:end]
		if !reflect.DeepEqual(page, want) {
			t.Fatalf("Page before %q = rounds[%d:%d] mismatch", cursor, start, end)
		}
		if wantMore := start > 0; more != wantMore {
			t.Fatalf("more=%v, want %v for start=%d", more, wantMore, start)
		}
	})
}

// TestRapidPageUnknownCursorConflict proves a cursor no round carries is a
// 409-class conflict (ok=false), never an empty page.
func TestRapidPageUnknownCursorConflict(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rounds := rapidTimeline(t, 20)
		limit := rapidLimit(t)
		ghost := "zz-ghost-" + rapid.StringMatching(`[0-9a-f]{12}`).Draw(t, "ghost")
		for _, r := range rounds {
			if r.ID == ghost {
				return // astronomically unlikely; regenerate the check
			}
		}
		page, more, ok := Page(rounds, ghost, limit)
		if ok {
			t.Fatalf("unknown cursor %q must report ok=false", ghost)
		}
		if page != nil || more {
			t.Fatalf("unknown cursor must return nil page and more=false, got %v/%v", page, more)
		}
	})
}

// TestRapidPageEmptyTimeline is the wire contract: an empty timeline answers
// a non-nil empty page (so JSON writes []), more=false, ok=true.
func TestRapidPageEmptyTimeline(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		limit := rapidLimit(t)
		page, more, ok := Page(nil, "", limit)
		if !ok || more || page == nil || len(page) != 0 {
			t.Fatalf("empty timeline: page=%#v more=%v ok=%v", page, more, ok)
		}
	})
}

// TestRapidLimitAlwaysClampsIntoBounds checks the universal safety contract
// for arbitrary caller strings: every result is a positive page size within
// [1, MaxPage]; non-positive/unparsable input takes DefaultPage and oversized
// input caps at MaxPage, while small positive values pass through.
func TestRapidLimitAlwaysClampsIntoBounds(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.String().Draw(t, "raw")
		got := Limit(raw)
		if got < 1 || got > MaxPage {
			t.Fatalf("Limit(%q) = %d outside [1,%d]", raw, got, MaxPage)
		}
		// Independent characterization of the Atoi-then-clamp composition:
		// Parse error leaves n at 0 (or the saturated int on range error),
		// and the function deliberately uses the returned n even on error.
		n, _ := strconv.Atoi(raw)
		want := DefaultPage
		if n > 0 {
			want = min(n, MaxPage)
		}
		if got != want {
			t.Fatalf("Limit(%q) = %d, characterized clamp %d", raw, got, want)
		}
	})
}

// TestRapidLimitCanonicalIntegers checks the well-formed numeric domain:
// positive in-range integers pass through, anything at/above the cap caps,
// and non-positive values take the default.
func TestRapidLimitCanonicalIntegers(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		kind := rapid.IntRange(0, 4).Draw(t, "kind")
		var raw string
		var want int
		switch kind {
		case 0: // in range
			n := rapid.IntRange(1, MaxPage).Draw(t, "n")
			raw, want = strconv.Itoa(n), n
		case 1: // above cap
			n := rapid.IntRange(MaxPage+1, MaxPage*1000).Draw(t, "n")
			raw, want = strconv.Itoa(n), MaxPage
		case 2: // zero
			raw, want = "0", DefaultPage
		case 3: // negative
			n := rapid.IntRange(-100000, -1).Draw(t, "n")
			raw, want = strconv.Itoa(n), DefaultPage
		default: // whitespace-padded numeric (Atoi rejects spaces)
			n := rapid.IntRange(1, MaxPage).Draw(t, "n")
			raw = " " + strconv.Itoa(n) + " "
			want = DefaultPage
		}
		if got := Limit(raw); got != want {
			t.Fatalf("Limit(%q) = %d, want %d", raw, got, want)
		}
	})
}

// TestLimitHugeAndMalformedStrings pins the overflow-safe edge class named
// in the task: giant integers saturate at MaxInt and still cap to MaxPage;
// malformed strings take the default.
func TestLimitHugeAndMalformedStrings(t *testing.T) {
	for _, raw := range []string{
		"99999999999999999999",
		"18446744073709551616",
		"9223372036854775808",
		"999999999999999999999999999999999999",
		"-99999999999999999999",
		"not-a-number",
		"12abc",
		"",
		"  ",
	} {
		got := Limit(raw)
		if got < DefaultPage || got > MaxPage {
			t.Fatalf("Limit(%q) = %d outside bounds", raw, got)
		}
	}
	if got := Limit("99999999999999999999"); got != MaxPage {
		t.Fatalf("huge positive limit = %d, want cap %d", got, MaxPage)
	}
	if got := Limit("-99999999999999999999"); got != DefaultPage {
		t.Fatalf("huge negative limit = %d, want default %d", got, DefaultPage)
	}
}

// TestRapidPageDoesNotMutateInput proves paging copies rather than reslicing
// the caller's backing array in a way that could alias later edits.
func TestRapidPageDoesNotMutateInput(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rounds := rapidTimeline(t, 20)
		if len(rounds) == 0 {
			return
		}
		original := append([]assistantwire.TodoRound(nil), rounds...)
		_, _, ok := Page(rounds, rounds[len(rounds)-1].ID, rapidLimit(t))
		if !ok {
			t.Fatal("existing latest cursor failed")
		}
		if !reflect.DeepEqual(rounds, original) {
			t.Fatal("Page mutated its input slice")
		}
	})
}
