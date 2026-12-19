package assistantwire

import "time"

// WatchStallSettings is the persisted watch-stall configuration. It is a contract shape shared by
// the assistant root profile (which embeds it so the JSON keys stay flat) and the watchstall core.
// Nil pointers mean "unset"; the component accessors apply built-in defaults. A non-nil explicit
// zero is a real value (zero disables a detector by default).
type WatchStallSettings struct {
	WatchStallGuard           *bool `json:"watch_stall_guard,omitempty"`
	WatchMaxWaitMinutes       *int  `json:"watch_max_wait_minutes,omitempty"`
	WatchStallAfterMinutes    *int  `json:"watch_stall_after_minutes,omitempty"`
	WatchStallEscalateMinutes *int  `json:"watch_stall_escalate_minutes,omitempty"`
}

// WatchStallView is the effective, non-pointer projection sent to clients that render the settings card.
type WatchStallView struct {
	WatchStallGuard          bool `json:"watch_stall_guard"`
	WatchMaxWaitMinutes      int  `json:"watch_max_wait_minutes"`
	WatchStallAfterMinutes   int  `json:"watch_stall_after_minutes"`
	WatchStallEscalateMinute int  `json:"watch_stall_escalate_minutes"`
}

// WatchStallCase is the evaluated stall the root turns into a stuckCase and ledger incident. It is a
// contract record so the application component shares the shape without declaring an exported
// field record itself.
type WatchStallCase struct {
	Cause    string        `json:"cause"`
	Since    time.Time     `json:"since"`
	Elapsed  time.Duration `json:"elapsed"`
	Expected time.Duration `json:"expected"`
	Key      string        `json:"key"`
	Detail   string        `json:"detail"`
}
