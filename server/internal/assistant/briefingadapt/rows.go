package briefingadapt

import (
	"cmp"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

type factRows[Row any] struct {
	rows  []Row
	total int
}

func first[Row any](rows []Row, limit int) []Row {
	return rows[:min(len(rows), limit)]
}

func (selected *factRows[Row]) rank(row Row, limit int, compare func(Row, Row) int) {
	selected.total++
	index, _ := slices.BinarySearchFunc(selected.rows, row, compare)
	if index < limit {
		selected.rows = slices.Insert(first(selected.rows, limit-1), index, row)
	}
}

// Split once in board order. The feed needs every row and the same review
// set excludes tasks from both completed and in-progress sections.
func boardSections(rows []modapi.BriefBoardRow, unknown bool) (waiting, accept []modapi.BriefBoardRow, reviewing map[string]bool) {
	reviewing = make(map[string]bool)
	for _, row := range rows {
		if !row.Blocking {
			accept = append(accept, row)
			reviewing[row.ID] = true
		} else if !unknown {
			waiting = append(waiting, row)
		}
	}
	return waiting, accept, reviewing
}

// Exclusions beyond the visible prefix still reduce the reported total.
func listed[Row any](rows []Row, reported int, exclude func(Row) bool) (shown []Row, total int) {
	total = max(reported, len(rows))
	for _, row := range rows {
		if exclude != nil && exclude(row) {
			total--
		} else if len(shown) < RowsMax {
			shown = append(shown, row)
		}
	}
	return shown, total
}

// Oldest first, with undated checks last and a deterministic order for ties.
func byTimeAndID(a, b *time.Time, aID, bID string) int {
	switch {
	case a == nil && b != nil:
		return 1
	case a != nil && b == nil:
		return -1
	case a != nil:
		if order := a.Compare(*b); order != 0 {
			return order
		}
	}
	return cmp.Compare(aID, bID)
}

func progress(rows []modapi.BriefTodoProgress, skip map[string]bool) ([]modapi.BriefTaskProgress, int) {
	var active factRows[modapi.BriefTodoProgress]
	for _, row := range rows {
		if row.Active && !skip[row.ID] {
			active.rank(row, ProgressMax, func(left, right modapi.BriefTodoProgress) int {
				return byTimeAndID(&left.CreatedAt, &right.CreatedAt, left.ID, right.ID)
			})
		}
	}
	var shown []modapi.BriefTaskProgress
	for _, row := range active.rows {
		shown = append(shown, modapi.BriefTaskProgress{ID: row.ID, Title: row.Title, Stage: row.Stage, StageKind: row.StageKind})
	}
	return shown, active.total
}

func (r *Runner) Following(items []modapi.BriefInboxSignal, now time.Time, loc *time.Location) (waiting, due []modapi.BriefFollow) {
	return Following(items, now, loc)
}

func Following(items []modapi.BriefInboxSignal, now time.Time, loc *time.Location) (waiting, due []modapi.BriefFollow) {
	waitingRows, dueRows := following(items, now, loc)
	return waitingRows.rows, dueRows.rows
}

func following(items []modapi.BriefInboxSignal, now time.Time, loc *time.Location) (factRows[modapi.BriefFollow], factRows[modapi.BriefFollow]) {
	today := localDay(now, cmp.Or(loc, time.UTC))
	waitedBefore := now.Add(-24 * time.Hour)
	var waiting, due factRows[modapi.BriefInboxSignal]
	for _, item := range items {
		if !item.Open {
			continue
		}
		if item.Now == inboxNowWaiting && item.WaitingSince != nil && item.WaitingSince.Before(waitedBefore) {
			waiting.rank(item, FollowingMax, func(left, right modapi.BriefInboxSignal) int {
				return byTimeAndID(left.WaitingSince, right.WaitingSince, left.ID, right.ID)
			})
		}
		checkToday := item.Now == inboxNowWaiting && item.CheckAt != nil && today.contains(*item.CheckAt)
		if checkToday || item.Now == inboxNowCheckDue || item.Now == inboxNowFollowUpAsk {
			due.rank(item, FollowingMax, func(left, right modapi.BriefInboxSignal) int {
				return byTimeAndID(left.CheckAt, right.CheckAt, left.ID, right.ID)
			})
		}
	}
	return followRows(waiting), followRows(due)
}

func followRows(items factRows[modapi.BriefInboxSignal]) factRows[modapi.BriefFollow] {
	result := factRows[modapi.BriefFollow]{total: items.total}
	for _, item := range items.rows {
		result.rows = append(result.rows, modapi.BriefFollow{
			Title: clip(oneLine(item.Title), 60), Who: clip(oneLine(item.Who), 80), Next: clip(oneLine(item.Next), 80),
		})
	}
	return result
}
