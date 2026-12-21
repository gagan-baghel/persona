package assistantrecovery

import "time"

// How long messages asking for the model a recovery moved away from stay on its fallback. A compaction ends it sooner
// (the refused turns are summarized away), and so does any other model picked.
const HoldDuration = 30 * time.Minute

// RefusalSticky is how long a conversation refused again soon after its last fallback answered skips the same-model
// retry and goes on to the next model at once.
const RefusalSticky = 2 * time.Hour

// UnavailableDuration is how long a model a recovery found unavailable on a launcher is not picked again, by any
// conversation. A gateway that drops a model keeps it dropped for longer than one chain; one that adds it back is
// tried again after this.
const UnavailableDuration = 6 * time.Hour

// AnsweredRecently is how recently a model that answered this conversation is trusted as a passing gateway failure
// when it now reports "does not exist" rather than being the user's choice.
const AnsweredRecently = time.Hour

// Choice is the identity of a model execution that the hold/fallback policy compares: the model id, the effort level
// and whether effort is meaningful, plus the fingerprint that names the exact model/effort choice. It is the
// node-free projection of the root package's richer execution value. Fields are private so callers build through
// NewChoice and read through the same-named methods (server lesson: exported record shape).
type Choice struct {
	model       string
	effort      string
	useEffort   bool
	fingerprint string
}

// NewChoice builds the identity projection of a model execution.
func NewChoice(model, effort string, useEffort bool, fingerprint string) Choice {
	return Choice{model: model, effort: effort, useEffort: useEffort, fingerprint: fingerprint}
}

// Model is the model identifier.
func (c Choice) Model() string { return c.model }

// Effort is the effort level.
func (c Choice) Effort() string { return c.effort }

// UseEffort reports whether the effort level is meaningful.
func (c Choice) UseEffort() bool { return c.useEffort }

// Fingerprint names the exact model/effort choice.
func (c Choice) Fingerprint() string { return c.fingerprint }

// SameChoice reports whether two requests name the same model choice, whatever the message around them.
func SameChoice(a, b Choice) bool {
	return a.model == b.model && a.effort == b.effort && a.useEffort == b.useEffort && a.fingerprint == b.fingerprint
}

// Hold is the pure timing/identity state of one conversation's last model switch that answered. It is the node-free
// projection of the root package's assistantFallback record.
type Hold struct {
	launcher string
	from     Choice
	at       time.Time
	until    time.Time
}

// NewHold builds a hold projection.
func NewHold(launcher string, from Choice, at, until time.Time) Hold {
	return Hold{launcher: launcher, from: from, at: at, until: until}
}

// Launcher is the launcher the switch ran on.
func (h Hold) Launcher() string { return h.launcher }

// From is the model choice the switch moved away from.
func (h Hold) From() Choice { return h.from }

// At is when the fallback answered.
func (h Hold) At() time.Time { return h.at }

// Until is when the hold ends; the zero time means it is over.
func (h Hold) Until() time.Time { return h.until }

// Decision is the classification of an asked choice against a stored Hold at an injected clock. The node shell maps it
// onto its richer execution value and owns the map mutation.
type Decision struct {
	aged          bool
	same          bool
	useFallback   bool
	naturalExpiry bool
	newChoice     bool
	deleteHold    bool
}

// Aged is true when the hold's last answer is at least RefusalSticky old.
func (d Decision) Aged() bool { return d.aged }

// Same is true when the hold's launcher matches and the asked choice is the model the switch moved away from.
func (d Decision) Same() bool { return d.same }

// UseFallback is true while the hold is live and the request is the exact moved-away choice: run on Hold.To.
func (d Decision) UseFallback() bool { return d.useFallback }

// NaturalExpiry is the boolean the root method reports as the "expired for this exact request" signal.
func (d Decision) NaturalExpiry() bool { return d.naturalExpiry }

// NewChoice says the returned execution is a different model choice.
func (d Decision) NewChoice() bool { return d.newChoice }

// DeleteHold asks the shell to drop the record (the aged-and-same case).
func (d Decision) DeleteHold() bool { return d.deleteHold }

// ClassifyHold reproduces the fallback-hold timing decision at now. It is the pure core of the node's
// heldFallbackWithExpiry: boundary comparisons use the injected now so tests never sleep.
func ClassifyHold(h Hold, launcher string, asked Choice, now time.Time) Decision {
	aged := now.Sub(h.at) >= RefusalSticky
	same := h.launcher == launcher && SameChoice(asked, h.from)
	d := Decision{aged: aged, same: same}
	switch {
	case aged && same:
		// Age does not turn this exact old request into a cold restart: the shell drops the hold and reports natural
		// expiry for this exact request.
		d.deleteHold = true
		d.naturalExpiry = true
	case aged:
		// Aged past the sticky window for a different request: it is a new choice, not a hold.
		d.newChoice = true
	case !now.Before(h.until) || !same:
		expired := !now.Before(h.until) && same
		d.naturalExpiry = expired
		d.newChoice = !same
	default:
		// The hold is live and this is the exact moved-away request: select the fallback.
		d.useFallback = true
	}
	return d
}
