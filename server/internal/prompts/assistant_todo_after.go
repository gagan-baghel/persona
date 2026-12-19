package prompts

// A to-do's after prerequisites as the live snapshot and the todo_ready wake show them (#24898). They live here, not
// in assistant.go, whose top-level names are frozen (archguard TestCentralListsTakeNoNewName).

// SnapshotAfter describes a to-do's prerequisite wait when no Agent is attached.
type SnapshotAfter struct {
	Ready                  bool
	Cancelled, StartFailed int
}

// NeedsAttention reports a terminal outcome that leaves the dependency blocked.
func (p SupervisePrerequisite) NeedsAttention() bool {
	return p.Reason == ParentCloseoutOutcomeCancelled || p.Reason == ParentCloseoutOutcomeStartFailed
}
