package supervision

import "time"

// Digest urgency and briefing triage share the sorting model contract.
const (
	supervisionWake  = "wake"
	supervisionDefer = "defer"
)

// supervisionTriageTimeout bounds one model call.
const supervisionTriageTimeout = 8 * time.Second

// supervisionTriageItem is one notice as the small model reads it.
type supervisionTriageItem struct {
	Number  int    `json:"number"`
	Signal  string `json:"signal"`
	Title   string `json:"title"`
	Detail  string `json:"detail,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
	Orphan  string `json:"orphan,omitempty"`
}

// supervisionTriageVerdict is the small model's verdict on one item.
type supervisionTriageVerdict struct {
	Number   int    `json:"number"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}
