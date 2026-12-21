package kbhistory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

func anchorJournalTestCache() *historyAnchorsCache {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	at := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	msg := history.SourceMessage{ID: "m-1", Position: "42", At: at, Mine: true}
	return &historyAnchorsCache{
		Source: testSource,
		Since:  since,
		Years: []historyAnchorYear{{
			Year: 2026, Since: since, Until: until,
			Periods: []historyAnchorPeriod{{Since: since, Until: until}},
		}},
		Anchors: []history.HistoryAnchor{{Chat: "g", Position: "42", At: at, Mine: true, Message: &msg}},
	}
}

func saveAnchorJournalTestCache(t *testing.T, data string, c *historyAnchorsCache, second int) {
	t.Helper()
	now := time.Date(2026, 12, 10, 12, 0, second, 0, time.UTC)
	if err := saveHistoryAnchors(data, testSource, c, now); err != nil {
		t.Fatalf("save anchors: %v", err)
	}
}

func anchorStateJSON(t *testing.T, c *historyAnchorsCache) []byte {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func assertAnchorStateEqual(t *testing.T, got, want *historyAnchorsCache) {
	t.Helper()
	g, w := anchorStateJSON(t, got), anchorStateJSON(t, want)
	if !bytes.Equal(g, w) {
		t.Fatalf("anchor state differs:\n got %s\nwant %s", g, w)
	}
}

func TestHistoryAnchorsAppendReloadMatchesFullWrite(t *testing.T) {
	data := t.TempDir()
	c := anchorJournalTestCache()
	saveAnchorJournalTestCache(t, data, c, 0)
	if c.fullWrites != 1 {
		t.Fatalf("first save made %d full writes, want one snapshot", c.fullWrites)
	}

	at := time.Date(2026, 5, 11, 12, 0, 0, 0, time.UTC)
	for i := 1; i <= 6; i++ {
		p := &c.Years[0].Periods[0]
		p.Cursor = fmt.Sprintf("page-%d", i)
		p.Hits++
		aggregateHistoryAnchorYear(&c.Years[0])
		c.addAnchor(history.HistoryAnchor{
			Chat: "g", Position: strconv.Itoa(100 + i), At: at.Add(time.Duration(i) * time.Minute), Mine: true,
		})
		saveAnchorJournalTestCache(t, data, c, i)
	}
	if c.fullWrites != 1 {
		t.Fatalf("page saves made %d full writes after the snapshot, want none", c.fullWrites)
	}
	if c.appendBytes == 0 || c.writeBytes <= c.appendBytes {
		t.Fatalf("write accounting: total=%d append=%d", c.writeBytes, c.appendBytes)
	}

	got, err := loadHistoryAnchors(data, testSource)
	if err != nil {
		t.Fatal(err)
	}

	// Write the same expected state through the old whole-file encoder and read it through the compatibility entry.
	fullData := t.TempDir()
	legacy := *c
	legacy.Format = 0
	if err := writeJSONFile(historyAnchorsPath(fullData, testSource), &legacy); err != nil {
		t.Fatal(err)
	}
	want, err := loadHistoryAnchors(fullData, testSource)
	if err != nil {
		t.Fatal(err)
	}
	assertAnchorStateEqual(t, got, want)
	if got.Years[0].Periods[0].Cursor != "page-6" || len(got.Anchors) != 7 {
		t.Fatalf("reload lost progress: cursor=%q anchors=%d", got.Years[0].Periods[0].Cursor, len(got.Anchors))
	}
}

func TestHistoryAnchorsCompactionPreservesState(t *testing.T) {
	data := t.TempDir()
	c := anchorJournalTestCache()
	saveAnchorJournalTestCache(t, data, c, 0)
	for i := 1; i <= 5; i++ {
		p := &c.Years[0].Periods[0]
		p.Cursor = fmt.Sprintf("before-compact-%d", i)
		p.Hits++
		aggregateHistoryAnchorYear(&c.Years[0])
		c.addAnchor(history.HistoryAnchor{
			Chat: "g", Position: strconv.Itoa(200 + i),
			At: time.Date(2026, 5, 11, 12, i, 0, 0, time.UTC), Mine: true,
		})
		saveAnchorJournalTestCache(t, data, c, i)
	}

	before, err := loadHistoryAnchors(data, testSource)
	if err != nil {
		t.Fatal(err)
	}
	before.needsCompact = true
	saveAnchorJournalTestCache(t, data, before, 9)
	if before.fullWrites != 1 || before.deltaBytes != 0 {
		t.Fatalf("compaction full writes=%d delta bytes=%d", before.fullWrites, before.deltaBytes)
	}

	after, err := loadHistoryAnchors(data, testSource)
	if err != nil {
		t.Fatal(err)
	}
	// UpdatedAt is the compaction save's new timestamp, so compare the durable progress fields.
	before.UpdatedAt = after.UpdatedAt
	assertAnchorStateEqual(t, after, before)
	if after.Years[0].Periods[0].Cursor != "before-compact-5" || len(after.Anchors) != 6 {
		t.Fatalf("compaction changed state: cursor=%q anchors=%d", after.Years[0].Periods[0].Cursor, len(after.Anchors))
	}
	if after.deltaBytes != 0 {
		t.Fatalf("delta area after compaction = %d bytes, want 0", after.deltaBytes)
	}
}

func TestHistoryAnchorsAutoCompactionAtThreshold(t *testing.T) {
	data := t.TempDir()
	c := anchorJournalTestCache()
	c.compactAfter = 1 // any non-empty delta reaches the threshold; no manual needsCompact flag is set
	saveAnchorJournalTestCache(t, data, c, 0)
	if c.fullWrites != 1 {
		t.Fatalf("initial snapshot writes = %d, want 1", c.fullWrites)
	}

	for i := 1; i <= 2; i++ {
		c.Years[0].Periods[0].Cursor = fmt.Sprintf("auto-%d", i)
		saveAnchorJournalTestCache(t, data, c, i)
	}
	if c.fullWrites != 2 || c.deltaBytes != 0 {
		t.Fatalf("threshold did not trigger one compaction: full=%d delta=%d", c.fullWrites, c.deltaBytes)
	}
	got, err := loadHistoryAnchors(data, testSource)
	if err != nil {
		t.Fatal(err)
	}
	if p := got.Years[0].Periods[0]; p.Cursor != "auto-2" {
		t.Fatalf("cursor after automatic compaction = %q, want auto-2", p.Cursor)
	}
	if len(got.Anchors) != 1 {
		t.Fatalf("anchors after automatic compaction = %d, want 1", len(got.Anchors))
	}
}

func TestHistoryAnchorsTruncatedTailRecovers(t *testing.T) {
	t.Run("partial JSON line is removed", func(t *testing.T) {
		data := t.TempDir()
		c := anchorJournalTestCache()
		saveAnchorJournalTestCache(t, data, c, 0)
		c.Years[0].Periods[0].Cursor = "complete-cursor"
		saveAnchorJournalTestCache(t, data, c, 1)
		path := historyAnchorsPath(data, testSource)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(`{"v":1,"done":tru`)); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}

		tornInfo, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if tornInfo.Size() <= info.Size() {
			t.Fatalf("torn append did not grow the file: before=%d after=%d", info.Size(), tornInfo.Size())
		}

		beforeLoad, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := loadHistoryAnchors(data, testSource)
		if err != nil {
			t.Fatalf("a torn tail must be ignored: %v", err)
		}
		if p := got.Years[0].Periods[0]; p.Cursor != "complete-cursor" {
			t.Fatalf("cursor after torn tail = %q, want complete-cursor", p.Cursor)
		}
		if !got.needsCompact {
			t.Fatal("a torn tail must ask the next writer to compact")
		}
		afterLoad, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(afterLoad, beforeLoad) {
			t.Fatal("load changed the file bytes while reading a torn tail")
		}

		got.Years[0].Periods[0].Cursor = "after-recovery"
		saveAnchorJournalTestCache(t, data, got, 2)
		if got.fullWrites != 1 || got.deltaBytes != 0 {
			t.Fatalf("first locked save after torn tail did not compact: full=%d delta=%d", got.fullWrites, got.deltaBytes)
		}
		reloaded, err := loadHistoryAnchors(data, testSource)
		if err != nil {
			t.Fatal(err)
		}
		if p := reloaded.Years[0].Periods[0]; p.Cursor != "after-recovery" {
			t.Fatalf("append after recovery produced cursor %q", p.Cursor)
		}
	})

	t.Run("complete final record without newline is accepted", func(t *testing.T) {
		data := t.TempDir()
		c := anchorJournalTestCache()
		saveAnchorJournalTestCache(t, data, c, 0)
		c.Years[0].Periods[0].Cursor = "no-newline"
		saveAnchorJournalTestCache(t, data, c, 1)
		path := historyAnchorsPath(data, testSource)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, info.Size()-1); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, info.Size()-1); err != nil {
			t.Fatal(err)
		}
		beforeLoad, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := loadHistoryAnchors(data, testSource)
		if err != nil {
			t.Fatal(err)
		}
		if p := got.Years[0].Periods[0]; p.Cursor != "no-newline" {
			t.Fatalf("cursor = %q, want no-newline", p.Cursor)
		}
		if !got.needsCompact {
			t.Fatal("a missing final newline must ask the next writer to compact")
		}
		afterLoad, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(afterLoad, beforeLoad) {
			t.Fatal("load changed the file bytes while reading an unterminated final record")
		}
		got.Years[0].Periods[0].Cursor = "next-batch"
		saveAnchorJournalTestCache(t, data, got, 2)
		if got.fullWrites != 1 || got.deltaBytes != 0 {
			t.Fatalf("first locked save after an unterminated record did not compact: full=%d delta=%d", got.fullWrites, got.deltaBytes)
		}
		reloaded, err := loadHistoryAnchors(data, testSource)
		if err != nil {
			t.Fatal(err)
		}
		if p := reloaded.Years[0].Periods[0]; p.Cursor != "next-batch" {
			t.Fatalf("cursor = %q, want next-batch", p.Cursor)
		}
	})
}

func TestHistoryAnchorsMultiBatchCursorsSurviveRestart(t *testing.T) {
	data := t.TempDir()
	c := anchorJournalTestCache()
	oldYear := c.Years[0]
	oldYear.Year = 2025
	oldYear.Since = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	oldYear.Until = time.Date(2025, 12, 31, 23, 59, 59, 0, time.UTC)
	oldYear.Periods = []historyAnchorPeriod{{Since: oldYear.Since, Until: oldYear.Until}}
	c.Years = append(c.Years, oldYear)
	saveAnchorJournalTestCache(t, data, c, 0)

	const batches = 10
	for i := 1; i <= batches; i++ {
		// Reload before every batch, as a restart between pages would.
		c, err := loadHistoryAnchors(data, testSource)
		if err != nil {
			t.Fatal(err)
		}
		for yi := range c.Years {
			y := &c.Years[yi]
			y.Periods[0].Cursor = fmt.Sprintf("year-%d-batch-%d", y.Year, i)
			y.Periods[0].Hits = i
			aggregateHistoryAnchorYear(y)
		}
		c.addAnchor(history.HistoryAnchor{
			Chat: "g", Position: strconv.Itoa(500 + i), At: time.Date(2026, 5, 12, 12, i, 0, 0, time.UTC), Mine: true,
		})
		saveAnchorJournalTestCache(t, data, c, i)
	}

	got, err := loadHistoryAnchors(data, testSource)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Years) != 2 {
		t.Fatalf("years = %d, want 2", len(got.Years))
	}
	for _, y := range got.Years {
		want := fmt.Sprintf("year-%d-batch-%d", y.Year, batches)
		if len(y.Periods) != 1 || y.Periods[0].Cursor != want || y.Periods[0].Hits != batches || y.Hits != batches {
			t.Fatalf("year %d progress = %+v, want cursor %q hits %d", y.Year, y, want, batches)
		}
	}
	if len(got.Anchors) != 1+batches {
		t.Fatalf("anchors = %d, want %d unique records", len(got.Anchors), 1+batches)
	}
}

func TestHistoryAnchorsFiftyPageWritesStayProportionalToNewData(t *testing.T) {
	const pages = 50
	var appendBySize []int64
	for _, initialAnchors := range []int{200, 4000} {
		t.Run(fmt.Sprintf("existing-%d", initialAnchors), func(t *testing.T) {
			at := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
			since := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
			until := time.Date(2026, 3, 31, 23, 59, 59, 0, time.UTC)
			var newBytes int64
			calls := 0
			d, rec := newAnchorPeriodDriver(t, func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error) {
				i := calls
				calls++
				a := history.HistoryAnchor{
					Chat: "g", Position: strconv.Itoa(10000 + i), At: at.Add(time.Duration(i) * time.Minute), Mine: true,
				}
				raw, err := json.Marshal(a)
				if err != nil {
					t.Fatal(err)
				}
				newBytes += int64(len(raw))
				ans := history.HistoryAnchors{Anchors: []history.HistoryAnchor{a}}
				if i < pages-1 {
					ans.More = true
					ans.Next = fmt.Sprintf("next-page-%d", i+1)
					newBytes += int64(len(ans.Next))
				}
				return ans, nil
			})

			data := d.data
			c := &historyAnchorsCache{
				Source: testSource,
				Since:  since,
				Years: []historyAnchorYear{{
					Year: 2026, Since: since, Until: until,
					Periods: []historyAnchorPeriod{{Since: since, Until: until}},
				}},
			}
			for i := 0; i < initialAnchors; i++ {
				pos := strconv.Itoa(i)
				msg := history.SourceMessage{
					ID: "old-" + pos, Position: pos, At: at, Mine: true, Text: strings.Repeat("x", 256),
				}
				c.Anchors = append(c.Anchors, history.HistoryAnchor{
					Chat: "old", Position: pos, At: at, Mine: true, Message: &msg,
				})
			}
			writeLegacyAnchorCache(t, data, c)
			info, err := os.Stat(historyAnchorsPath(data, testSource))
			if err != nil {
				t.Fatal(err)
			}
			baseSize := info.Size()

			loaded, err := loadHistoryAnchors(data, testSource)
			if err != nil {
				t.Fatal(err)
			}
			if err := gatherTestAnchors(context.Background(), d, loaded); err != nil {
				t.Fatal(err)
			}
			if len(rec.queries) != pages {
				t.Fatalf("search calls = %d, want %d", len(rec.queries), pages)
			}
			if loaded.fullWrites != 1 {
				t.Fatalf("full snapshot writes = %d, want exactly the one migration write", loaded.fullWrites)
			}
			finalInfo, err := os.Stat(historyAnchorsPath(data, testSource))
			if err != nil {
				t.Fatal(err)
			}
			if want := loaded.fullBytes + loaded.appendBytes; finalInfo.Size() != want {
				t.Fatalf("final file size = %d, snapshot %d + appends %d = %d",
					finalInfo.Size(), loaded.fullBytes, loaded.appendBytes, want)
			}
			if loaded.maxAppendBytes > 64<<10 {
				t.Fatalf("largest page delta = %d bytes, want <= 64KiB independent of the %d-byte store", loaded.maxAppendBytes, baseSize)
			}

			// Each page contributes its anchor and cursor bytes plus a bounded allowance for its period/year
			// metadata. Total writes may be one old-size snapshot plus a constant factor of that new progress data;
			// it must not be N full rewrites of the existing anchor store.
			newProgressBudget := newBytes + pages*1024
			if got, limit := loaded.writeBytes, baseSize+4*newProgressBudget; got > limit {
				t.Fatalf("wrote %d bytes for %d pages, limit %d (snapshot %d, new progress %d, appends %d)",
					got, pages, limit, baseSize, newProgressBudget, loaded.appendBytes)
			}
			t.Logf("pages=%d base=%d total_written=%d appended=%d max_delta=%d new_progress=%d",
				pages, baseSize, loaded.writeBytes, loaded.appendBytes, loaded.maxAppendBytes, newProgressBudget)
			appendBySize = append(appendBySize, loaded.appendBytes)
		})
	}
	if len(appendBySize) != 2 {
		t.Fatalf("scaling cases = %d, want 2", len(appendBySize))
	}
	small, large := appendBySize[0], appendBySize[1]
	if large > small+small/5+4096 {
		t.Fatalf("page deltas grew with the existing store: small=%d large=%d", small, large)
	}
}

func TestHistoryAnchorJournalKeepsLegacySourcePath(t *testing.T) {
	data := t.TempDir()
	const source = "..a/b..."
	path := filepath.Join(Dir(data), "anchors-a_b.json")
	c := anchorJournalTestCache()
	c.Source = source
	if err := writeJSONFile(path, c); err != nil {
		t.Fatal(err)
	}
	restored, err := loadHistoryAnchors(data, source)
	if err != nil || restored == nil {
		t.Fatalf("read legacy anchors: %v", err)
	}
	c.Format = 1 // The reader upgrades a legacy snapshot in memory.
	assertAnchorStateEqual(t, restored, c)
	for i, cursor := range []string{"resume", "next/+=="} {
		restored.Years[0].Periods[0].Cursor = cursor
		aggregateHistoryAnchorYear(&restored.Years[0])
		if err := saveHistoryAnchors(data, source, restored, c.Since.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(raw, []byte("next/+==")) || restored.appendBytes == 0 {
		t.Fatalf("expected a journal delta at the original path: %v", err)
	}
	got, err := loadHistoryAnchors(data, source)
	if err != nil {
		t.Fatal(err)
	}
	assertAnchorStateEqual(t, got, restored)
}
