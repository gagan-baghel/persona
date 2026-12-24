package codexdaemon

import (
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

// ChecklistTurn reports whether the checklist event belongs to the active
// turn: a non-empty turn id that is not the ended turn, optionally matching a
// specific active turn.
func ChecklistTurn(turn, active, ended string) bool {
	return turn != "" && turn != ended && (active == "" || turn == active)
}

// SameChecklist reports whether two plan snapshots carry the same progress.
func SameChecklist(left, right *proto.PlanInfo) bool {
	return left != nil && right != nil && left.Done == right.Done && left.Total == right.Total &&
		left.Current == right.Current && slices.Equal(left.Items, right.Items)
}
