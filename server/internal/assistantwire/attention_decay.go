package assistantwire

import "time"

// AttentionDecaySourceKey identifies a fixed producer category, never an individual reminder or owner.
type AttentionDecaySourceKey string

const (
	AttentionDecaySourceAssistant AttentionDecaySourceKey = "assistant"
	AttentionDecaySourceSchedule  AttentionDecaySourceKey = "schedule"
)

// Valid reports whether k belongs to the fixed set of producer categories.
func (k AttentionDecaySourceKey) Valid() bool {
	return k == AttentionDecaySourceAssistant || k == AttentionDecaySourceSchedule
}

// AttentionDecayOutcome is one observed notification lifecycle fact.
type AttentionDecayOutcome string

const (
	AttentionDecayPresented AttentionDecayOutcome = "presented"
	AttentionDecayActed     AttentionDecayOutcome = "acted"
	AttentionDecayDismissed AttentionDecayOutcome = "dismissed"
	AttentionDecayTimeout   AttentionDecayOutcome = "timeout"
)

// Valid reports whether o is a known outcome. Unknown values are not counted as any real outcome.
func (o AttentionDecayOutcome) Valid() bool {
	switch o {
	case AttentionDecayPresented, AttentionDecayActed, AttentionDecayDismissed, AttentionDecayTimeout:
		return true
	default:
		return false
	}
}

// AttentionDecayEvent is the complete record supplied to the outcome store.
type AttentionDecayEvent struct {
	SourceKey AttentionDecaySourceKey `json:"source_key"`
	Kind      NotificationKind        `json:"kind"`
	Outcome   AttentionDecayOutcome   `json:"outcome"`
	At        time.Time               `json:"at"`
}

// AttentionDecayStats contains the counts for a source and kind within the query window.
type AttentionDecayStats struct {
	SourceKey AttentionDecaySourceKey `json:"source_key"`
	Kind      NotificationKind        `json:"kind"`
	Presented int                     `json:"presented"`
	Acted     int                     `json:"acted"`
	Dismissed int                     `json:"dismissed"`
	Timeout   int                     `json:"timeout"`
	// IgnoreRate is (dismissed + timeout) / (acted + dismissed + timeout), or null
	// when there are no terminal facts in the window. It is not a delivery decision.
	IgnoreRate *float64 `json:"ignore_rate"`
}
