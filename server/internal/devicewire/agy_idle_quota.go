package devicewire

import "time"

// AgyIdleQuota is one execution account's automatic compaction history. While
// failed, LastStart is the outstanding probe's lease start. After success the
// two latest starts bound recovery traffic in a rolling hour.
type AgyIdleQuota struct {
	Failures      int       `json:"failures,omitempty"`
	FailedAt      time.Time `json:"failed_at,omitzero"`
	RetrySession  string    `json:"retry_session,omitempty"`
	LastStart     time.Time `json:"last_start,omitzero"`
	PreviousStart time.Time `json:"previous_start,omitzero"`
}

// AgyIdleQuotas is private to one machine. Its presence in state.load tells a
// new node it can reserve a probe durably before sending it.
type AgyIdleQuotas struct {
	Revision int64                   `json:"revision"`
	Scopes   map[string]AgyIdleQuota `json:"scopes,omitempty"`
}

const MethodSaveAgyIdleQuotas = "state.agy_idle_quotas"

type SaveAgyIdleQuotasReply struct {
	Saved bool          `json:"saved"`
	State AgyIdleQuotas `json:"state"`
}
