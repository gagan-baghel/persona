package sessioncache

import (
	"errors"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/sessionhistory/historywire"
)

// historyQuery is the parsed GET /api/v1/sessions?include_inactive=1 request: the validated time window/page
// cursor/limit and the single machine_id filter. The type stays unexported (HistoryQuery is its alias) so the new
// library package adds no exported-field record to the domain ratchet.
type historyQuery struct {
	Window  historywire.Query
	Machine string
}

// HistoryQuery is the exported alias the hub root names.
type HistoryQuery = historyQuery

// ParseHistoryQuery validates the repeated single-value keys and the positive limit, then parses the wire window.
// now is supplied by the caller (time.Now in production, deterministic in tests).
func ParseHistoryQuery(values map[string][]string, now time.Time) (HistoryQuery, error) {
	for _, k := range []string{"since", "until", "cursor", "limit", "machine_id"} {
		if len(values[k]) > 1 {
			return HistoryQuery{}, errors.New(k + " must have exactly one value")
		}
	}
	limit := 0
	if s := firstValue(values, "limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			return HistoryQuery{}, errors.New("limit must be a positive integer")
		}
		limit = n
	}
	q, err := historywire.Parse(firstValue(values, "since"), firstValue(values, "until"),
		firstValue(values, "cursor"), limit, now)
	if err != nil {
		return HistoryQuery{}, err
	}
	return HistoryQuery{Window: q, Machine: firstValue(values, "machine_id")}, nil
}

func firstValue(values map[string][]string, key string) string {
	if v := values[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}
