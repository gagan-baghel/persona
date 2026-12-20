package artifactrules

import "time"

// ExpiryDays is the allowed suggested-expiry selection: 0 means long-term and the only finite choices are 1, 7 and
// 30 days. ParseExpiryDays maps a valid choice to its absolute expiry from now.
func ParseExpiryDays(days int, now time.Time) (*time.Time, bool) {
	switch days {
	case 0:
		return nil, true // long-term
	case 1, 7, 30:
		t := now.Add(time.Duration(days) * 24 * time.Hour)
		return &t, true
	default:
		return nil, false
	}
}
