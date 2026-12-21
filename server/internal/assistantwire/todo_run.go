package assistantwire

// TodoRun identifies the to-do round and execution attempt a caller observed before starting work.
type TodoRun struct {
	ReopenEpoch int64 `json:"reopen_epoch"`
	RunEpoch    int64 `json:"run_epoch"`
}
