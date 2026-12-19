package kbwire

const (
	BodyComplete         = "complete"
	BodyPendingSync      = "pending_sync"
	BodyTruncated        = "truncated"
	BodyDeniedPermission = "denied_permission"
	BodyRestrictedL4     = "restricted_l4"
	BodyUnsupportedType  = "unsupported_type"
	BodyNoMinutes        = "no_minutes"
	BodyNotFound         = "not_found"
	BodyTooLarge         = "too_large"
)

// ValidBodyState accepts only explicit states. An empty field means unspecified.
func ValidBodyState(s string) bool {
	switch s {
	case BodyComplete, BodyPendingSync, BodyTruncated, BodyDeniedPermission, BodyRestrictedL4, BodyUnsupportedType, BodyNoMinutes, BodyNotFound, BodyTooLarge:
		return true
	}
	return false
}

func ValidBodyFilter(states []string) bool {
	for _, s := range states {
		if s != "" && !ValidBodyState(s) {
			return false
		}
	}
	return true
}
