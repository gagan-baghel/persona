package kbhistory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

func TestHistoryAnchorMonthsClipToZoneAndYear(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*60*60)
	since := time.Date(2026, 1, 15, 0, 0, 0, 0, zone)
	until := time.Date(2026, 3, 10, 12, 0, 0, 0, zone)
	got := historyAnchorMonths(since, until, zone)
	want := []struct {
		since time.Time
		until time.Time
	}{
		{time.Date(2026, 3, 1, 0, 0, 0, 0, zone), until},
		{time.Date(2026, 2, 1, 0, 0, 0, 0, zone), time.Date(2026, 2, 28, 23, 59, 59, 0, zone)},
		{since, time.Date(2026, 1, 31, 23, 59, 59, 0, zone)},
	}
	if len(got) != len(want) {
		t.Fatalf("months = %+v, want %d", got, len(want))
	}
	for i := range want {
		if !got[i].Since.Equal(want[i].since) || !got[i].Until.Equal(want[i].until) {
			t.Fatalf("period %d = [%s, %s], want [%s, %s]", i, got[i].Since, got[i].Until, want[i].since, want[i].until)
		}
		if got[i].Cursor != "" || got[i].Done || got[i].Partial || got[i].Hits != 0 {
			t.Fatalf("new period %d has progress: %+v", i, got[i])
		}
	}

	crossYear := historyAnchorMonths(
		time.Date(2025, 12, 20, 0, 0, 0, 0, zone),
		time.Date(2026, 1, 5, 0, 0, 0, 0, zone), zone)
	if len(crossYear) != 2 || crossYear[0].Since.In(zone).Month() != time.January || crossYear[1].Since.In(zone).Month() != time.December {
		t.Fatalf("cross-year months not newest first: %+v", crossYear)
	}

	// A cutoff inside a month is preserved by historyYears as that year's lower bound.
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	cut := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	years := historyYears(now, cut, time.UTC)
	if len(years) != 1 || len(years[0].Periods) != 2 {
		t.Fatalf("history years = %+v", years)
	}
	last := years[0].Periods[len(years[0].Periods)-1]
	if !last.Since.Equal(cut) {
		t.Fatalf("oldest period starts %s, want cutoff %s", last.Since, cut)
	}

	cache := &historyAnchorsCache{}
	cache.reach(now, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.UTC)
	cache.Years[0].Periods = nil // an older bucket being widened
	cache.reach(now, time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC), time.UTC)
	if got := cache.Years[0].Periods; len(got) != 2 || !got[1].Since.Equal(time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("widened year did not get clipped monthly periods: %+v", got)
	}
}

func TestSplitHistoryAnchorWindowShape(t *testing.T) {
	zone := time.UTC
	year := historyAnchorPeriod{
		Since: time.Date(2026, 1, 1, 0, 0, 0, 0, zone),
		Until: time.Date(2026, 12, 31, 23, 59, 59, 0, zone),
	}
	months := splitHistoryAnchorWindow(year, zone)
	if len(months) != 12 {
		t.Fatalf("year split into %d periods, want 12", len(months))
	}
	if months[0].Since.Month() != time.December || months[11].Since.Month() != time.January {
		t.Fatalf("year months are not newest first: %+v", months)
	}

	month := historyAnchorPeriod{
		Since: time.Date(2026, 3, 1, 0, 0, 0, 0, zone),
		Until: time.Date(2026, 3, 31, 23, 59, 59, 0, zone),
	}
	halves := splitHistoryAnchorWindow(month, zone)
	if len(halves) != 2 {
		t.Fatalf("month split into %d periods, want 2", len(halves))
	}
	if !halves[0].Since.After(halves[1].Since) || !halves[0].Until.Equal(month.Until) || !halves[1].Since.Equal(month.Since) {
		t.Fatalf("bad halves: %+v", halves)
	}
	if !halves[0].Since.Equal(halves[1].Until.Add(time.Second)) {
		t.Fatalf("bisect boundary is not mid+1s: %+v", halves)
	}
	// March has 2,678,399 seconds in these inclusive bounds (an odd count). The midpoint used to land at .500 and
	// the +1s child started at .500, leaving a whole-second message in the gap. Both edges must be whole seconds
	// and the integer-second boundary must belong to exactly one child.
	if halves[1].Until.Nanosecond() != 0 || halves[0].Since.Nanosecond() != 0 {
		t.Fatalf("bisect edges are not whole seconds: old until=%s new since=%s", halves[1].Until, halves[0].Since)
	}
	boundary := time.Date(2026, 3, 16, 12, 0, 0, 0, zone)
	inNew := !boundary.Before(halves[0].Since) && !boundary.After(halves[0].Until)
	inOld := !boundary.Before(halves[1].Since) && !boundary.After(halves[1].Until)
	if inNew == inOld {
		t.Fatalf("boundary %s covered by new=%v old=%v, want exactly one (halves %+v)", boundary, inNew, inOld, halves)
	}

	day := historyAnchorPeriod{Since: month.Since, Until: month.Since.Add(24 * time.Hour)}
	if canSplitHistoryAnchorWindow(day) {
		t.Fatal("a 24-hour window must be the split floor")
	}
	dayPlus := historyAnchorPeriod{Since: month.Since, Until: month.Since.Add(24*time.Hour + time.Second)}
	if !canSplitHistoryAnchorWindow(dayPlus) {
		t.Fatal("a window wider than 24 hours must be splittable")
	}
}

func writeLegacyAnchorCache(t *testing.T, data string, c *historyAnchorsCache) {
	t.Helper()
	if err := writeJSONFile(historyAnchorsPath(data, testSource), c); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryAnchorsLegacyPeriodCompatibility(t *testing.T) {
	zone := time.UTC
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, zone)
	until := time.Date(2026, 12, 31, 23, 59, 59, 0, zone)

	t.Run("completed year stays completed", func(t *testing.T) {
		data := t.TempDir()
		writeLegacyAnchorCache(t, data, &historyAnchorsCache{Source: testSource, Years: []historyAnchorYear{{
			Year: 2026, Since: since, Until: until, Done: true, Hits: 9,
		}}})
		c, err := loadHistoryAnchors(data, testSource)
		if err != nil {
			t.Fatal(err)
		}
		y := &c.Years[0]
		c.prepareHistoryAnchorPeriods(y, zone)
		if !y.Done || y.Hits != 9 || len(y.Periods) != 0 || y.Cursor != "" {
			t.Fatalf("completed legacy year changed: %+v", y)
		}
	})

	t.Run("old writer finished the whole year", func(t *testing.T) {
		data := t.TempDir()
		writeLegacyAnchorCache(t, data, &historyAnchorsCache{Source: testSource, Years: []historyAnchorYear{{
			Year: 2026, Since: since, Until: until, Done: true, Cursor: "old-writer-cursor", Hits: 5, Partial: true,
			Periods: []historyAnchorPeriod{{Since: since, Until: until}, {Since: since, Until: until}},
		}}})
		c, err := loadHistoryAnchors(data, testSource)
		if err != nil {
			t.Fatal(err)
		}
		y := &c.Years[0]
		c.prepareHistoryAnchorPeriods(y, zone)
		if !y.Done || !y.Partial || y.Hits != 5 || y.Cursor != "" {
			t.Fatalf("old writer completion was lost: %+v", y)
		}
		for _, p := range y.Periods {
			if !p.Done {
				t.Fatalf("stale period reopened a completed year: %+v", p)
			}
		}
	})

	t.Run("unfinished without cursor expands to months", func(t *testing.T) {
		data := t.TempDir()
		writeLegacyAnchorCache(t, data, &historyAnchorsCache{Source: testSource, Years: []historyAnchorYear{{
			Year: 2026, Since: since, Until: until,
		}}})
		c, err := loadHistoryAnchors(data, testSource)
		if err != nil {
			t.Fatal(err)
		}
		y := &c.Years[0]
		c.prepareHistoryAnchorPeriods(y, zone)
		if len(y.Periods) != 12 || y.Cursor != "" || y.Done {
			t.Fatalf("cursorless year not expanded: %+v", y)
		}
		if y.Periods[0].Since.Month() != time.December || y.Periods[11].Since.Month() != time.January {
			t.Fatalf("months newest first: %+v", y.Periods)
		}
	})

	t.Run("unfinished with cursor is inherited whole", func(t *testing.T) {
		data := t.TempDir()
		writeLegacyAnchorCache(t, data, &historyAnchorsCache{Source: testSource, Years: []historyAnchorYear{{
			Year: 2026, Since: since, Until: until, Cursor: "legacy-cursor", Hits: 7, Partial: true,
		}}})
		c, err := loadHistoryAnchors(data, testSource)
		if err != nil {
			t.Fatal(err)
		}
		y := &c.Years[0]
		c.prepareHistoryAnchorPeriods(y, zone)
		if len(y.Periods) != 1 {
			t.Fatalf("legacy cursor must become one period, got %+v", y.Periods)
		}
		p := y.Periods[0]
		if p.Cursor != "legacy-cursor" || p.Hits != 7 || !p.Partial || !p.Since.Equal(since) || !p.Until.Equal(until) {
			t.Fatalf("inherited period lost progress: %+v", p)
		}
		if y.Cursor != "" || y.Hits != 7 || !y.Partial || y.Done {
			t.Fatalf("year aggregate not updated: %+v", y)
		}
	})
}

type anchorQueryRecorder struct {
	queries []history.HistoryAnchorsQuery
}

func newAnchorPeriodDriver(t *testing.T, answer func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error)) (*historyDriver, *anchorQueryRecorder) {
	t.Helper()
	rec := &anchorQueryRecorder{}
	src := &fakeHistory{
		info: history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true},
		anchorHook: func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
			rec.queries = append(rec.queries, q)
			a, err := answer(q)
			return a, err, true
		},
	}
	ht := newHistoryTest(t, src)
	ht.plan(true, nil) // the gate before every call needs an approved plan
	d := ht.d
	d.source = testSource
	d.zone = time.UTC
	pace := historyProfile(historyProfileStandard)
	pace.Interval = history.KBRange{0, 0}
	pace.Batch = history.KBRange{100000, 100000}
	pace.Rest = history.KBRange{0, 0}
	pace.LongRestEvery = history.KBRange{0, 0}
	d.remotePacer = newHistoryPacer(pace, d.rng, time.UTC, ht.clock.Now(), time.Time{})
	d.remotePacer.batchLeft = 1_000_000
	return d, rec
}

func gatherTestAnchors(ctx context.Context, d *historyDriver, cache *historyAnchorsCache) error {
	search := &historyAnchorSearch{cache: cache, zone: time.UTC}
	for !cache.Done {
		if err := d.stepAnchors(ctx, search); err != nil {
			return err
		}
	}
	return nil
}

func gatherOneTestYear(t *testing.T, d *historyDriver, y historyAnchorYear) (*historyAnchorsCache, error) {
	t.Helper()
	c := &historyAnchorsCache{Source: testSource, Years: []historyAnchorYear{y}}
	err := gatherTestAnchors(context.Background(), d, c)
	return c, err
}

func poisonedCursor() string {
	return strings.Repeat("c", maxAnchorCursorBytes+1)
}

func TestHistoryAnchorsPoisonedLegacyCursorSelfHealsBeforeRequest(t *testing.T) {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	d, rec := newAnchorPeriodDriver(t, func(history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
		return history.HistoryAnchors{}, nil
	})
	y := historyAnchorYear{Year: 2026, Since: since, Until: until, Cursor: poisonedCursor(), Hits: 3}
	c, err := gatherOneTestYear(t, d, y)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.queries) <= 12 {
		t.Fatalf("oversized year did not pre-split the months: %d requests", len(rec.queries))
	}
	checkAnchorCoverage(t, c.Years[0].Periods, since, until, anchorDenseSplitSpan)
	for i, q := range rec.queries {
		if q.Cursor != "" {
			t.Fatalf("request %d carried the poisoned or reused cursor of %d bytes", i, len(q.Cursor))
		}
		if q.Since.Before(since) || q.Until.After(until) || q.Until.Before(q.Since) {
			t.Fatalf("request %d outside the year: %+v", i, q)
		}
	}
	got := &c.Years[0]
	if !got.Done || got.Partial || got.Cursor != "" || len(got.Periods) != len(rec.queries) {
		t.Fatalf("year did not finish in months: %+v", got)
	}
	for _, p := range got.Periods {
		if !p.Done || p.Cursor != "" {
			t.Fatalf("period not cleanly done: %+v", p)
		}
	}
}

func TestHistoryAnchorsAdaptiveSplitAtOversizedCursorAndRejections(t *testing.T) {
	since := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 4, 9, 23, 59, 59, 0, time.UTC) // 40 days: bisect rather than month-first
	hitAt := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	hit := history.HistoryAnchor{Chat: "g", Position: "10", At: hitAt, Mine: true}

	tests := []struct {
		name    string
		answer  func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error)
		hits    int
		partial bool
	}{
		{
			name: "oversized next cursor",
			answer: func(history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
				return history.HistoryAnchors{Anchors: []history.HistoryAnchor{hit}, More: true, Next: poisonedCursor()}, nil
			},
			hits:    1,
			partial: true,
		},
		{
			name: "cursor too large rejection",
			answer: func(history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
				return history.HistoryAnchors{}, &testWireError{Code: "cursor_too_large"}
			},
			partial: true,
		},
		{
			name: "invalid input rejection",
			answer: func(history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
				return history.HistoryAnchors{}, &testWireError{Code: "invalid_input"}
			},
			partial: true,
		},
		{
			name: "bad request rejection",
			answer: func(history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
				return history.HistoryAnchors{}, &testWireError{Code: "bad_request"}
			},
			partial: true,
		},
		{
			name: "legacy missing code on continuation pages",
			answer: func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
				if q.Cursor == "" {
					// The first page succeeds, then its continuation is rejected without a stable code.
					return history.HistoryAnchors{More: true, Next: "page-2"}, nil
				}
				return history.HistoryAnchors{}, &testWireError{Code: "error"}
			},
			partial: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, rec := newAnchorPeriodDriver(t, tc.answer)
			y := historyAnchorYear{Year: 2026, Since: since, Until: until, Periods: []historyAnchorPeriod{{Since: since, Until: until}}}
			c, err := gatherOneTestYear(t, d, y)
			if err != nil {
				t.Fatal(err)
			}
			got := &c.Years[0]
			if !got.Done || got.Partial != tc.partial || got.Cursor != "" {
				t.Fatalf("year done=%v partial=%v, want partial=%v: %+v", got.Done, got.Partial, tc.partial, got)
			}
			if len(got.Periods) < 2 {
				t.Fatalf("window was not split: %+v", got)
			}
			totalHits := 0
			for _, p := range got.Periods {
				if !p.Done || p.Cursor != "" || p.Partial != tc.partial {
					t.Fatalf("period done=%v partial=%v cursor=%d, want partial=%v: %+v", p.Done, p.Partial, len(p.Cursor), tc.partial, p)
				}
				if tc.partial && canSplitHistoryAnchorWindow(p) {
					t.Fatalf("period wider than the 24h floor: %+v", p)
				}
				totalHits += p.Hits
			}
			if totalHits != got.Hits {
				t.Fatalf("period hits %d != year hits %d", totalHits, got.Hits)
			}
			if got.Hits != tc.hits || len(c.Anchors) != tc.hits {
				t.Fatalf("hits year=%d periods=%d anchors=%d, want %d", got.Hits, totalHits, len(c.Anchors), tc.hits)
			}
			if len(rec.queries) < len(got.Periods) {
				t.Fatalf("%d calls for %d leaves", len(rec.queries), len(got.Periods))
			}
			for _, q := range rec.queries {
				if len(q.Cursor) > maxAnchorCursorBytes {
					t.Fatalf("sent a %d-byte cursor", len(q.Cursor))
				}
				if q.Since.Before(since) || q.Until.After(until) || q.Until.Before(q.Since) {
					t.Fatalf("query outside parent: %+v", q)
				}
			}
			if uncovered := c.uncovered(); len(uncovered) != 1 || uncovered[0] != 2026 {
				t.Fatalf("uncovered = %v, want [2026]", uncovered)
			}
		})
	}
}

func TestHistoryAnchorAuthAndTransientErrorsNeverSplit(t *testing.T) {
	for _, code := range []string{"unauthorized", "forbidden", "permission_denied", "not_found", "gone",
		"rate_limited", "too_many_requests", "timeout", "connection_closed"} {
		_, got := Classify(&testWireError{Code: code})
		if historyAnchorRequestRefused[got] {
			t.Fatalf("%s classified as a splittable request rejection", code)
		}
		if got == "error" {
			t.Fatalf("%s unexpectedly lost its code", code)
		}
	}

	since := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(40 * 24 * time.Hour)
	t.Run("unauthorized stops after one request", func(t *testing.T) {
		d, rec := newAnchorPeriodDriver(t, func(history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
			return history.HistoryAnchors{}, &testWireError{Code: "unauthorized"}
		})
		y := historyAnchorYear{Year: 2026, Since: since, Until: until,
			Periods: []historyAnchorPeriod{{Since: since, Until: until, Cursor: "continue"}}}
		c, err := gatherOneTestYear(t, d, y)
		var h *Halt
		if !errors.As(err, &h) || !h.stop {
			t.Fatalf("err = %v, want a stopping Halt", err)
		}
		if len(rec.queries) != 1 || len(c.Years[0].Periods) != 1 {
			t.Fatalf("auth error split the window: calls=%d periods=%+v", len(rec.queries), c.Years[0].Periods)
		}
	})

	t.Run("forbidden keeps the old partial handling without splitting", func(t *testing.T) {
		d, rec := newAnchorPeriodDriver(t, func(history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
			return history.HistoryAnchors{}, &testWireError{Code: "forbidden"}
		})
		y := historyAnchorYear{Year: 2026, Since: since, Until: until,
			Periods: []historyAnchorPeriod{{Since: since, Until: until}}}
		c, err := gatherOneTestYear(t, d, y)
		if err != nil {
			t.Fatal(err)
		}
		if len(rec.queries) != 1 || len(c.Years[0].Periods) != 1 || !c.Years[0].Partial {
			t.Fatalf("forbidden changed handling: calls=%d year=%+v", len(rec.queries), c.Years[0])
		}
	})
}

func TestHistoryAnchorDedupeAndYearAggregate(t *testing.T) {
	data := t.TempDir()
	at := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	msg := history.SourceMessage{ID: "m-1", Position: "42", At: at, Mine: true}
	writeLegacyAnchorCache(t, data, &historyAnchorsCache{Source: testSource, Anchors: []history.HistoryAnchor{
		{Chat: "g", Position: "42", At: at, Mine: true, Message: &msg},
		{Chat: "g", Position: "42", At: at, Mention: true},
		{Chat: "g", Position: "42", At: at, Mine: true},
		{Chat: "other", Position: "7", At: at, Mine: true},
	}})
	c, err := loadHistoryAnchors(data, testSource)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Anchors) != 2 {
		t.Fatalf("anchors = %+v, want 2 unique keys", c.Anchors)
	}
	var merged *history.HistoryAnchor
	for i := range c.Anchors {
		if c.Anchors[i].Chat == "g" {
			merged = &c.Anchors[i]
		}
	}
	if merged == nil || !merged.Mine || !merged.Mention || merged.Message == nil {
		t.Fatalf("mine/mention information not merged: %+v", merged)
	}
	if added, upgraded := c.addAnchor(history.HistoryAnchor{Chat: "g", Position: "42", At: at, Mention: true}); added || upgraded {
		t.Fatal("duplicate anchor was appended")
	}
	if len(c.Anchors) != 2 {
		t.Fatalf("duplicate add changed anchors: %+v", c.Anchors)
	}

	c.Years = []historyAnchorYear{{Year: 2026, Since: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Until: time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC),
		Periods: []historyAnchorPeriod{{Since: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			Until: time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)}}}}
	y := &c.Years[0]
	c.recountYearHits(y, true)
	if y.Hits != 2 || y.Periods[0].Hits != 2 {
		t.Fatalf("recount hits year=%d period=%d, want 2", y.Hits, y.Periods[0].Hits)
	}
	y.Periods[0].Done = true
	aggregateHistoryAnchorYear(y)
	if len(c.uncovered()) != 0 {
		t.Fatalf("a covered year with hits is uncovered: %+v", y)
	}
	y.Periods[0].Partial = true
	aggregateHistoryAnchorYear(y)
	if uncovered := c.uncovered(); len(uncovered) != 1 || uncovered[0] != 2026 {
		t.Fatalf("partial year uncovered = %v", uncovered)
	}
	y.Periods[0].Partial = false
	y.Periods[0].Hits = 0
	aggregateHistoryAnchorYear(y)
	if uncovered := c.uncovered(); len(uncovered) != 1 || uncovered[0] != 2026 {
		t.Fatalf("empty year uncovered = %v", uncovered)
	}
}

func TestHistoryUnreadableChatWritesDuplicateSearchHitsOnce(t *testing.T) {
	msgs := historyConv("gone", 200, recentStart(200, time.Hour), time.Hour)
	m := msgs[120]
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true},
		convs: map[string][]history.SourceMessage{}, // unreadable
		anchors: map[int][]history.HistoryAnchor{
			m.At.Year(): {
				{Chat: "gone", Position: m.Position, At: m.At, Mine: true, Message: &m},
				{Chat: "gone", Position: m.Position, At: m.At, Mention: true, Message: &m},
				// A different position carrying the same source message id must not write it twice either.
				{Chat: "gone", Position: "121", At: m.At, Mine: true, Message: &m},
			},
		},
	}
	ht := newHistoryTest(t, src)
	ht.plan(true, nil)
	ht.run()
	p, _, _ := ht.e.LoadPlan(testSource)
	if p == nil || chatOf(p, "gone") == nil {
		t.Fatalf("unlisted chat not added: %+v", p)
	}
	ht.approve(p)
	ht.run()
	if got := ht.kept("gone"); len(got) != 1 || got[0] != 120 {
		t.Fatalf("kept %v, want one copy of 120", got)
	}
	if st := ht.state("gone"); st.State != history.HistoryUnreadable {
		t.Fatalf("state = %+v, want unreadable", st)
	}
}

func checkAnchorCoverage(t *testing.T, periods []historyAnchorPeriod, since, until time.Time, span time.Duration) {
	t.Helper()
	end := until
	for i, p := range periods {
		if !p.Until.Equal(end) || p.Since.After(end) || p.Until.Sub(p.Since) > span ||
			(i > 0 && p.Until.Nanosecond() != 0) || (i+1 < len(periods) && p.Since.Nanosecond() != 0) {
			t.Fatalf("period %d [%s, %s], expected end %s and span <= %s", i, p.Since, p.Until, end, span)
		}
		end = p.Since.Add(-time.Second)
	}
	if !end.Add(time.Second).Equal(since) {
		t.Fatalf("first covered second %s, want %s", end.Add(time.Second), since)
	}
}

func TestAnchorCursorPressureAndResume(t *testing.T) {
	zone := time.FixedZone("offset", 8*60*60)
	now := time.Date(2024, 4, 29, 2, 0, 0, 0, zone)
	cut := time.Date(2022, 1, 7, 1, 0, 0, 0, zone)
	for _, tc := range []struct {
		name          string
		size          int
		reject, dense bool
	}{
		{"below", 256*1024 - 1, false, false},
		{"threshold", 256 * 1024, false, true},
		{"rejected", 0, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := &historyAnchorsCache{Source: testSource, Years: historyYears(now, cut, zone)}
			y := &cache.Years[0]
			first := y.Periods[0]
			if tc.reject {
				y.Periods[0].Cursor = "resume"
			}
			next := strings.Repeat("x", tc.size)
			d, _ := newAnchorPeriodDriver(t, func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
				if tc.reject {
					return history.HistoryAnchors{}, &testWireError{Code: "cursor_expired"}
				}
				if q.Cursor != "" {
					return history.HistoryAnchors{}, nil
				}
				return history.HistoryAnchors{More: true, Next: next}, nil
			})
			s := &historyAnchorSearch{cache: cache, zone: zone}
			if err := d.stepAnchors(context.Background(), s); err != nil {
				t.Fatal(err)
			}
			if (len(y.Periods) > 4) != tc.dense {
				t.Fatalf("got %d windows, dense=%v", len(y.Periods), tc.dense)
			}
			if tc.reject {
				checkAnchorCoverage(t, y.Periods, y.Since, y.Until, anchorDenseSplitSpan)
			} else {
				p := y.Periods[0]
				if p.Cursor != next || p.CursorPeak != tc.size || p.Pages != 1 || p.Since != first.Since || p.Until != first.Until {
					t.Fatal("the open window or its cursor changed")
				}
				if tc.dense {
					checkAnchorCoverage(t, y.Periods[1:], y.Since, first.Since.Add(-time.Second), anchorDenseSplitSpan)
				}
				if err := d.stepAnchors(context.Background(), s); err != nil {
					t.Fatal(err)
				}
			}
			got, err := loadHistoryAnchors(d.data, testSource)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.reject {
				p := got.Years[0].Periods[0]
				if !p.Done || p.Pages != 2 || p.CursorPeak != tc.size || p.Cursor != "" {
					t.Fatal("peak or progress lost after completion and reload")
				}
			}
			prev := &got.Years[1]
			got.prepareHistoryAnchorPeriods(prev, zone)
			if tc.dense {
				checkAnchorCoverage(t, prev.Periods, prev.Since, prev.Until, 15*24*time.Hour)
			} else if len(prev.Periods) != 12 {
				t.Fatal("small cursor triggered a split")
			}
			got.prepareHistoryAnchorPeriods(&got.Years[2], zone)
			if len(got.Years[2].Periods) != 12 {
				t.Fatal("preventive splits propagated beyond the adjacent year")
			}
		})
	}
}

func TestDenseAnchorMonthsProtectProgress(t *testing.T) {
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	y := historyAnchorYear{Periods: historyAnchorMonths(start, start.AddDate(0, 5, 0).Add(-time.Second), time.UTC)}
	y.Periods[0].Done = true
	y.Periods[1].Cursor = "continue"
	y.Periods[2].Pages = 1
	y.Periods[3].Since = y.Periods[3].Until.Add(-anchorDenseSplitSpan)
	keep := append([]historyAnchorPeriod(nil), y.Periods[:4]...)
	if !splitDenseAnchorMonths(&y, anchorDenseSplitSpan) || splitDenseAnchorMonths(&y, anchorDenseSplitSpan) {
		t.Fatal("split should change the year exactly once")
	}
	for i, p := range keep {
		if y.Periods[i] != p {
			t.Fatalf("protected period %d changed", i)
		}
	}
	checkAnchorCoverage(t, y.Periods[4:], start, start.AddDate(0, 1, 0).Add(-time.Second), anchorDenseSplitSpan)
}

func TestAnchorDeltaOnlyChanges(t *testing.T) {
	data := t.TempDir()
	c := &historyAnchorsCache{Source: testSource}
	a := history.HistoryAnchor{Chat: "room", Position: "1"}
	now := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	save := func() {
		t.Helper()
		if err := saveHistoryAnchors(data, testSource, c, now); err != nil {
			t.Fatal(err)
		}
	}
	if add, up := c.addAnchor(a); !add || up {
		t.Fatal("new key")
	}
	save()
	for _, update := range []history.HistoryAnchor{
		{Mine: true}, {Mention: true}, {At: now}, {Source: "archive"}, {Message: &history.SourceMessage{At: now}},
	} {
		update.Chat, update.Position = a.Chat, a.Position
		if add, up := c.addAnchor(update); add || !up {
			t.Fatalf("missing upgrade: %+v", update)
		}
		if add, up := c.addAnchor(update); add || up {
			t.Fatal("unchanged hit counted")
		}
	}
	if len(c.pendingAnchors) != 1 || c.pendingAnchors[0] != c.Anchors[0] {
		t.Fatal("pending upgrades were not merged")
	}
	save()
	for range 250 {
		if add, up := c.addAnchor(c.Anchors[0]); add || up {
			t.Fatal("duplicate reported as changed")
		}
	}
	if len(c.pendingAnchors) != 0 {
		t.Fatal("repeated hits queued")
	}
	save()
	raw, err := os.ReadFile(historyAnchorsPath(data, testSource))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if strings.Contains(lines[len(lines)-1], `"anchors"`) {
		t.Fatal("unchanged anchors written to delta")
	}
	got, err := loadHistoryAnchors(data, testSource)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Anchors) != 1 || !got.Anchors[0].Mine || !got.Anchors[0].Mention || got.Anchors[0].Message == nil || got.Anchors[0].Source != "archive" || !got.Anchors[0].At.Equal(now) {
		t.Fatal("upgrade lost on replay")
	}
}

func TestAnchorPageDiagnostics(t *testing.T) {
	start := time.Date(2024, 4, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	a := history.HistoryAnchor{Chat: "private-room", Position: "1", Mine: true, At: start}
	b := history.HistoryAnchor{Chat: a.Chat, Position: "2", Message: &history.SourceMessage{At: end, Text: "private-body"}}
	up := a
	up.Mention = true
	const cursor = "opaque-cursor"
	d, _ := newAnchorPeriodDriver(t, func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
		return history.HistoryAnchors{Anchors: []history.HistoryAnchor{a, b, up, up}, More: true, Next: cursor}, nil
	})
	cache := &historyAnchorsCache{Source: testSource, Years: historyYears(end, start, time.UTC)}
	if err := d.stepAnchors(context.Background(), &historyAnchorSearch{cache: cache, zone: time.UTC}); err != nil {
		t.Fatal(err)
	}
	p := cache.Years[0].Periods[0]
	if p.Hits != 2 || p.Pages != 1 || p.CursorPeak != len(cursor) || !p.MinSeenAt.Equal(start) || !p.MaxSeenAt.Equal(end) {
		t.Fatalf("period %+v", p)
	}
	path := filepath.Join(Dir(d.data), "log-"+d.now().UTC().Format("2006-01-02")+".jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var line logLine
	if err := json.Unmarshal(raw, &line); err != nil {
		t.Fatal(err)
	}
	if line.Method != "history_anchors" || line.N != 4 || line.New != 2 || line.Upgraded != 1 || line.CursorBytes != len(cursor) {
		t.Fatalf("logged counts %+v", line)
	}
	for _, value := range []string{a.Chat, b.Message.Text, cursor} {
		if strings.Contains(string(raw), value) {
			t.Fatal("sensitive value in log")
		}
	}
	empty, err := json.Marshal(struct {
		P historyAnchorPeriod
		L logLine
	}{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"new", "upgraded", "cursor_bytes", "cursor_peak", "pages", "min_seen_at", "max_seen_at"} {
		if strings.Contains(string(empty), `"`+name+`"`) {
			t.Fatalf("zero %s serialized", name)
		}
	}
}

func TestLegacySplitSignalsDenseYear(t *testing.T) {
	zone := time.FixedZone("offset", 8*60*60)
	end := time.Date(2024, 3, 31, 23, 59, 59, 0, zone)
	c := historyAnchorsCache{Years: historyYears(end, end.AddDate(-1, 0, 0), zone)}
	y := &c.Years[0]
	y.Periods[0].Done = true
	if y.dense(zone) {
		t.Fatal("natural month boundary treated as a split")
	}
	children := splitHistoryAnchorWindow(y.Periods[0], zone)
	children[0].Done = true
	y.Periods = append(children, y.Periods[1:]...)
	c.prepareHistoryAnchorPeriods(y, zone)
	if !y.Periods[0].Done || y.Periods[0] != children[0] {
		t.Fatal("completed legacy window changed")
	}
	checkAnchorCoverage(t, y.Periods[1:], y.Since, children[0].Since.Add(-time.Second), anchorDenseSplitSpan)
}

func TestDescendingAnchorSplit(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(25 * 24 * time.Hour)
	mark := start.Add(10 * 24 * time.Hour)
	for _, tc := range []struct {
		name, first, second string
		at                  time.Time
		truncate, refused   bool
	}{
		{"descending", "desc", "desc", mark, true, false},
		{"continuation refused", "desc", "desc", mark, true, true},
		{"legacy", "", "", mark, false, false},
		{"missing first", "", "desc", mark, false, false},
		{"missing second", "desc", "", mark, false, false},
		{"ascending", "asc", "asc", mark, false, false},
		{"rewind", "desc", "desc", end, false, false},
		{"undated", "desc", "desc", time.Time{}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := mark.Add(time.Hour)
			d, rec := newAnchorPeriodDriver(t, func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
				if q.Since != start || q.Until != end {
					return history.HistoryAnchors{}, nil
				}
				if q.Cursor == "" {
					return history.HistoryAnchors{MonotonicOrder: tc.first, Anchors: []history.HistoryAnchor{{Chat: "g", Position: "2", At: first, Mine: true}}, More: true, Next: "next"}, nil
				}
				if tc.refused {
					return history.HistoryAnchors{}, &testWireError{Code: "cursor_too_large"}
				}
				return history.HistoryAnchors{MonotonicOrder: tc.second, Anchors: []history.HistoryAnchor{{Chat: "g", Position: "1", At: tc.at, Mine: true}}, More: true, Next: poisonedCursor()}, nil
			})
			cache := &historyAnchorsCache{Source: testSource, Since: start, Years: []historyAnchorYear{{Year: 2026, Since: start, Until: end, Periods: []historyAnchorPeriod{{Since: start, Until: end}}}}}
			search := &historyAnchorSearch{cache: cache, zone: time.UTC}
			if err := d.stepAnchors(context.Background(), search); err != nil {
				t.Fatal(err)
			}
			saved, err := loadHistoryAnchors(d.data, testSource)
			if err != nil {
				t.Fatal(err)
			}
			if err := gatherTestAnchors(context.Background(), d, saved); err != nil {
				t.Fatal(err)
			}
			want := end
			if tc.truncate {
				want = mark.Add(time.Second)
				if tc.refused {
					want = first.Add(time.Second)
				}
			}
			if len(rec.queries) < 3 || !rec.queries[2].Until.Equal(want) || rec.queries[2].Cursor != "" {
				t.Fatalf("want first child through %v, queries %+v", want, rec.queries)
			}
			for _, q := range rec.queries[2:] {
				if q.Until.After(want) {
					t.Fatalf("rescanned completed prefix %+v", q)
				}
			}
		})
	}
}

func TestAnchorCheckpointEquality(t *testing.T) {
	for _, p := range []historyAnchorPeriod{{CursorPeak: 1}, {Pages: 1}, {MinSeenAt: time.Unix(1, 0)}, {MaxSeenAt: time.Unix(1, 0)}, {Descending: true}} {
		if historyAnchorYearEqual(historyAnchorYear{Periods: []historyAnchorPeriod{p}}, historyAnchorYear{Periods: []historyAnchorPeriod{{}}}) {
			t.Fatalf("missed checkpoint change %+v", p)
		}
	}
	if historyAnchorYearEqual(historyAnchorYear{Split: true}, historyAnchorYear{}) {
		t.Fatal("missed split flag")
	}
}
