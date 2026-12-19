package parkwatch

import (
	"testing"
	"time"
)

func TestContinuationEndsPark(t *testing.T) {
	parkAt := time.Date(2026, 12, 17, 8, 18, 51, 0, time.UTC)

	t.Run("no links never ends", func(t *testing.T) {
		if ContinuationEndsPark(parkAt, nil) {
			t.Fatal("no agent link must not end the park")
		}
	})

	t.Run("link bound before the park does not end it", func(t *testing.T) {
		links := []time.Time{parkAt.Add(-26 * time.Hour), parkAt.Add(-time.Minute)}
		if ContinuationEndsPark(parkAt, links) {
			t.Fatal("a long-lived link predating the park must not end it (covered_by source)")
		}
	})

	t.Run("link bound at the park instant does not end it", func(t *testing.T) {
		if ContinuationEndsPark(parkAt, []time.Time{parkAt}) {
			t.Fatal("a link stamped exactly at the park is the park's own worker, not a replacement")
		}
	})

	t.Run("link bound after the park ends it", func(t *testing.T) {
		links := []time.Time{parkAt.Add(-26 * time.Hour), parkAt.Add(15 * time.Hour)}
		if !ContinuationEndsPark(parkAt, links) {
			t.Fatal("a replacement Agent linked after the park must end it")
		}
	})

	t.Run("zero park time never matches", func(t *testing.T) {
		if ContinuationEndsPark(time.Time{}, []time.Time{time.Now()}) {
			t.Fatal("no current park means nothing to end")
		}
	})
}
