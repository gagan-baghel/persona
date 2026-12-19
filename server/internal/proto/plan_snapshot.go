package proto

import (
	"strings"
	"unicode/utf8"
)

// PlanSnapshotItemsMax bounds PlanSnapshot.Items (Item.PlanSnapshot, #29553): a plan call's result carries the whole
// plan, and a page can hold many of them. PlanSnapshot.Total still counts every item.
const PlanSnapshotItemsMax = 100

// PlanSnapshotTextMaxRunes bounds a PlanSnapshotItem's subject and active form. Unlike PlanCurrentMaxRunes it keeps
// line breaks: the chat's plan card shows an item's whole text.
const PlanSnapshotTextMaxRunes = 400

// ClipPlanSnapshotText trims s and clips it rune-safely to PlanSnapshotTextMaxRunes runes, ending with "…" when cut.
func ClipPlanSnapshotText(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= PlanSnapshotTextMaxRunes || utf8.RuneCountInString(s) <= PlanSnapshotTextMaxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:PlanSnapshotTextMaxRunes-1]) + "…"
}
