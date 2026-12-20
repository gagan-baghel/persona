// Package rounds pages one task's conversation rounds for GET /api/v1/tasks/{id}/rounds (#34745, Refs #34278).
//
// The pager is the same one GET /api/v1/todos/{id}/timeline has always used: rounds are oldest first, and a page
// takes the latest limit before the round named by `before`. It stays a pure, strongly typed function so both the
// legacy todo route and the canonical task rounds route share one cursor and page contract.
//
//persona:layer library
package rounds

import (
	"slices"
	"strconv"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// DefaultPage is how many rounds one rounds read answers when it is not told.
const DefaultPage = 20

// MaxPage is the largest page a rounds read may answer.
const MaxPage = 100

// Page answers the latest limit rounds before the round whose id is before ("" up to the latest), in the same
// oldest-first order, and whether earlier rounds are left. ok is false when no round has that id, so the caller
// answers 409 round_not_found and the client rereads the latest page. The page is never nil, so an empty one writes [].
func Page(rounds []assistantwire.TodoRound, before string, limit int) (page []assistantwire.TodoRound, more, ok bool) {
	end := len(rounds)
	if before != "" {
		if end = slices.IndexFunc(rounds, func(r assistantwire.TodoRound) bool { return r.ID == before }); end < 0 {
			return nil, false, false
		}
	}
	start := max(0, end-limit)
	return append([]assistantwire.TodoRound{}, rounds[start:end]...), start > 0, true
}

// Limit normalizes the caller's limit: an absent, unparsable or non-positive value takes the default, and the result
// is capped at MaxPage.
func Limit(raw string) int {
	limit, _ := strconv.Atoi(raw)
	if limit <= 0 {
		return DefaultPage
	}
	return min(limit, MaxPage)
}
