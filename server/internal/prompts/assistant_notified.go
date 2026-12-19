package prompts

import "time"

// SnapshotNotified is one notification the user was sent: when, at which push level ("P0" interrupts, "P1" does not),
// its title (clipped, never the body) and whether quiet mode held it back from the phone. It backs the "recently
// notified" snapshot line added by #20904 (#21835); the central-name freeze for prompts/assistant.go asks new
// top-level declarations to live in their own assistant_<topic>.go file.
type SnapshotNotified struct {
	At    time.Time
	Level string
	Title string
	Held  bool
}
