package assistantwire

// CardLedgerCount is one source's pushed (N) or push-graded-held (Held) count for
// one owner in a local day of the assistant card ledger. It is the persistence
// contract serialized as JSON inside the assistant settings store under
// "assistant.card_ledger"; the JSON tags are the stored representation and must
// not change without a compatibility plan.
type CardLedgerCount struct {
	Source   string `json:"source"`
	Category int    `json:"category"`
	Owner    string `json:"owner,omitempty"`
	N        int    `json:"n"`
	Held     int    `json:"held,omitempty"`
}
