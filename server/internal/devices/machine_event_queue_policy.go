package devices

// eventQueueOverflowVictim returns the index to evict. len(queued) means
// the arriving event itself should be discarded before it receives a sequence.
func eventQueueOverflowVictim(queued []queuedMachineEvent, incoming string) int {
	for i, item := range queued {
		if isDroppableTelemetryEvent(item.event) {
			return i
		}
	}
	if isDroppableTelemetryEvent(incoming) {
		return len(queued)
	}
	// Prefer keeping queued state writes. Fall back to the oldest event when
	// the queue is entirely state writes so admission never waits for space.
	for i, item := range queued {
		if item.event != "state.put" {
			return i
		}
	}
	return 0
}
