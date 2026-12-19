package knowledge

import (
	"slices"
	"testing"
	"time"
)

// The recent text is split into rows as the apps split it: a row's further lines stay with it, a heading that names no
// day keeps the day before, and "…" (a cut text), a line of its own and a row without a day, a time or a sender are no
// row of an item's.
func TestKBRecentRows(t *testing.T) {
	zone := time.UTC
	rows := kbRecentRows("…\n  cut off\n- 09:00 Nobody: before any day\n## 2026-11-20\n- 10:15 Alice: hello\n  more\n\n- 10:16 Bob: hi\nloose line\n## not a day\n- 11:00 Cara: still the day before\n- 11:01 no sender\n## 2026-11-21 \n- 08:00 Dan: x: y\n", zone)
	type row struct{ day, raw, sender, text string }
	var got []row
	for _, r := range rows {
		got = append(got, row{r.day, r.raw, r.sender, r.text})
		if want := r.day + " " + r.raw[2:7]; r.at.Format("2006-01-02 15:04") != want {
			t.Errorf("%q at %v", r.raw, r.at)
		}
	}
	want := []row{
		{"2026-11-20", "- 10:15 Alice: hello\n  more", "Alice", "hello\n  more"},
		{"2026-11-20", "- 10:16 Bob: hi", "Bob", "hi"},
		{"2026-11-20", "- 11:00 Cara: still the day before", "Cara", "still the day before"},
		{"2026-11-21", "- 08:00 Dan: x: y", "Dan", "x: y"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("rows %q\nwant %q", got, want)
	}
}
