// Package tuisubmit confirms that a message pasted into an interactive Claude
// Code pane was actually submitted.
//
// The bridge pastes a message once and presses Enter. A lost Enter leaves the
// paste placeholder in the input box while the conversation is shown as
// "thinking". The legacy check treated "the box no longer reports a draft" as
// success, but screen reads that do not contain the input-box rules report no
// draft either, so a redraw frame could be mistaken for an emptied box and the
// message silently lost.
//
// In strict mode the controller decides from two independent pieces of
// evidence: the input box's state and whether the transcript took the prompt.
// A still-held draft that is ours gets Enter only — the text is never pasted a
// second time, which would duplicate it once the first Enter lands. After the
// follow-up budget the controller stops and reports a failure so the caller
// marks the turn undelivered instead of leaving it spinning.
//
// In legacy mode it reproduces the pre-fix box-only semantics (an unreadable
// box reads as empty, three Enter attempts total) so the setting can roll the
// change back without keeping a second code path.
//
// The package exposes one entry point, Submit, and option constructors; its
// state types stay unexported so a new library package adds no domain ratchet
// records.
//
//persona:layer library
package tuisubmit

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Box states are int aliases: an alias adds no named primitive to the domain
// ratchet, unlike `type box int`.
type Box = int

const (
	// BoxUnknown means the screen could not be read or the input-box rules are
	// absent. Strict mode never treats it as empty.
	BoxUnknown Box = iota
	// BoxEmpty means the box is deterministically empty.
	BoxEmpty
	// BoxMine means the box still holds the message this controller pasted.
	BoxMine
	// BoxOther means the box holds a draft that is not ours.
	BoxOther
)

// Reason values are int aliases for the same ratchet reason.
type Reason = int

const (
	ReasonNone Reason = iota
	// ReasonStuck: the message stayed in the box through every Enter attempt.
	ReasonStuck
	// ReasonMismatch: the box emptied but the transcript never took the prompt.
	ReasonMismatch
	// ReasonUnreadable: the box could not be read through the whole window.
	ReasonUnreadable
	// ReasonPaste: the paste itself failed or never appeared.
	ReasonPaste
	// ReasonIO: an Enter or screen read returned an error.
	ReasonIO
)

// ReasonError maps a failure reason to a stable error; callers may wrap it.
func ReasonError(r Reason) error {
	switch r {
	case ReasonStuck:
		return errors.New("the message stayed in the input box after repeated Enter")
	case ReasonMismatch:
		return errors.New("the input box did not confirm the message in the transcript")
	case ReasonUnreadable:
		return errors.New("the input box could not be read while confirming submission")
	case ReasonPaste:
		return errors.New("the pasted message did not appear in the input box")
	case ReasonIO:
		return errors.New("confirming submission failed")
	default:
		return nil
	}
}

type config struct {
	strict bool
	// pasteWait bounds how long the paste may take to appear in the box.
	pasteWait time.Duration
	// settle is the wait after an Enter before the first observation.
	settle time.Duration
	// poll is the interval between observations inside a window.
	poll time.Duration
	// window bounds one confirmation observation window.
	window time.Duration
	// transcriptGrace is how long an already-empty box may wait for the
	// transcript row to land. Claude Code can persist the user row a few
	// seconds after the box clears (scheduled/direction turns), so a prefix
	// mismatch or a late write must not be reported as undelivered.
	transcriptGrace time.Duration
	// compactCommand marks a /compact-style local slash command. Claude Code
	// clears the box as soon as Enter is accepted but writes the command's
	// user row only after the compaction finishes (measured at ~34 s), far
	// beyond transcriptGrace. For these commands a deterministically empty box
	// is itself proof of delivery; ordinary prompts keep the transcript check.
	compactCommand bool
	// maxFollowups is the number of Enter-only follow-ups while our draft is
	// still held.
	maxFollowups int
}

func defaultConfig() config {
	return config{
		strict:          true,
		pasteWait:       5 * time.Second,
		settle:          3 * time.Second,
		poll:            250 * time.Millisecond,
		window:          3 * time.Second,
		transcriptGrace: 12 * time.Second,
		maxFollowups:    3,
	}
}

func legacyConfig() config {
	c := defaultConfig()
	c.strict = false
	c.settle = 150 * time.Millisecond
	c.poll = 150 * time.Millisecond
	c.window = 3 * time.Second
	c.transcriptGrace = 3 * time.Second
	c.maxFollowups = 2 // the legacy loop sends three Enters total
	return c
}

// isCompactCommandText reports whether the pasted prompt is Claude Code's
// /compact local command, bare or with compaction instructions. Only the first
// whitespace-separated word counts, so a prefix-sharing command such as
// /compact-other is excluded. It mirrors the node root's isCompactSend
// classification; the confirmer receives the raw pasted text, which for a
// slash command starts with the command at byte zero.
func isCompactCommandText(s string) bool {
	f := strings.Fields(s)
	return len(f) > 0 && f[0] == "/compact"
}

func (c config) withDefaults() config {
	d := defaultConfig()
	if c.pasteWait <= 0 {
		c.pasteWait = d.pasteWait
	}
	if c.settle <= 0 {
		c.settle = d.settle
	}
	if c.poll <= 0 {
		c.poll = d.poll
	}
	if c.window <= 0 {
		c.window = d.window
	}
	if c.transcriptGrace <= 0 {
		c.transcriptGrace = d.transcriptGrace
	}
	if c.maxFollowups < 0 {
		c.maxFollowups = d.maxFollowups
	}
	return c
}

// driver is the side-effecting surface the controller needs.
type driver interface {
	Paste(ctx context.Context) error
	Enter(ctx context.Context) error
	Observe(ctx context.Context) (obs, error)
	Sleep(ctx context.Context, d time.Duration) error
}

type obs struct {
	box             Box
	transcript      bool
	transcriptKnown bool
}

type result struct {
	delivered      bool
	reason         Reason
	pasteCalls     int
	enterCalls     int
	followupEnters int
}

type alert func(reason Reason, enterCalls int)

// run pastes once and drives Enter + confirmation until delivered or the
// retry budget is spent. It never pastes again.
func run(ctx context.Context, d driver, cfg config, alertFn alert) result {
	cfg = cfg.withDefaults()
	if !cfg.strict {
		return runLegacy(ctx, d, cfg, alertFn)
	}
	return runStrict(ctx, d, cfg, alertFn)
}

func (r *result) fail(reason Reason, alertFn alert) result {
	r.delivered = false
	r.reason = reason
	if alertFn != nil {
		alertFn(reason, r.enterCalls)
	}
	return *r
}

// runStrict is the new dual-evidence loop.
func runStrict(ctx context.Context, d driver, cfg config, alertFn alert) result {
	r := result{}
	if err := d.Paste(ctx); err != nil {
		r.pasteCalls = 1
		return r.fail(ReasonPaste, alertFn)
	}
	r.pasteCalls = 1
	if !waitPasted(ctx, d, cfg) {
		return r.fail(ReasonPaste, alertFn)
	}
	for followups := 0; ; followups++ {
		if err := d.Enter(ctx); err != nil {
			r.enterCalls++
			return r.fail(ReasonIO, alertFn)
		}
		r.enterCalls++
		if err := d.Sleep(ctx, cfg.settle); err != nil {
			return r.fail(ReasonIO, alertFn)
		}
		o, err := confirmWindow(ctx, d, cfg)
		if err != nil {
			return r.fail(ReasonIO, alertFn)
		}
		if o.transcript {
			r.delivered = true
			return r
		}
		switch o.box {
		case BoxEmpty:
			if !o.transcriptKnown || cfg.compactCommand {
				// Slash command / no transcript: empty box is enough. A
				// /compact command is handled locally by Claude Code: the box
				// clears on acceptance while its user row is persisted only
				// after compaction completes, so waiting for the row would
				// report a successful compaction as undelivered.
				r.delivered = true
				return r
			}
			// The box is already empty, so Enter did submit; the transcript row
			// may simply land late (scheduled/direction turns persist after the
			// box clears). Wait out a bounded persistence grace before calling
			// this a mismatch. Never send another Enter on an empty box.
			if waitTranscript(ctx, d, cfg, cfg.transcriptGrace) {
				r.delivered = true
				return r
			}
			return r.fail(ReasonMismatch, alertFn)
		case BoxMine:
			if followups >= cfg.maxFollowups {
				r.followupEnters = followups
				return r.fail(ReasonStuck, alertFn)
			}
			r.followupEnters++
			continue // Enter only; never Paste again
		case BoxOther:
			// The box now holds a different draft; our message is gone from it.
			// Give the transcript the same persistence grace before mismatch.
			if waitTranscript(ctx, d, cfg, cfg.transcriptGrace) {
				r.delivered = true
				return r
			}
			return r.fail(ReasonMismatch, alertFn)
		default: // BoxUnknown: never press Enter into an unknown state
			return r.fail(ReasonUnreadable, alertFn)
		}
	}
}

// waitTranscript polls Observe until the transcript proves the prompt, or the
// grace expires. Screen-read errors are retried, not fatal.
func waitTranscript(ctx context.Context, d driver, cfg config, grace time.Duration) bool {
	deadline := time.Now().Add(grace)
	for {
		o, err := d.Observe(ctx)
		if err == nil && o.transcript {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		if err := d.Sleep(ctx, cfg.poll); err != nil {
			return false
		}
	}
}

// runLegacy reproduces the old box-only loop: up to three Enter presses, and a
// read with no draft (including an unreadable box) counts as emptied.
func runLegacy(ctx context.Context, d driver, cfg config, alertFn alert) result {
	r := result{}
	if err := d.Paste(ctx); err != nil {
		r.pasteCalls = 1
		return r.fail(ReasonPaste, alertFn)
	}
	r.pasteCalls = 1
	if !waitPastedLegacy(ctx, d, cfg) {
		return r.fail(ReasonPaste, alertFn)
	}
	maxEnter := cfg.maxFollowups + 1
	for i := 0; i < maxEnter; i++ {
		if err := d.Enter(ctx); err != nil {
			r.enterCalls++
			return r.fail(ReasonIO, alertFn)
		}
		r.enterCalls++
		if boxCleared(ctx, d, cfg) {
			r.delivered = true
			return r
		}
	}
	return r.fail(ReasonStuck, alertFn)
}

// boxCleared polls until the box no longer looks like a draft. In legacy mode
// BoxUnknown counts as cleared, matching screenDraft==false on a missing box.
func boxCleared(ctx context.Context, d driver, cfg config) bool {
	deadline := time.Now().Add(cfg.window)
	for {
		o, err := d.Observe(ctx)
		if err == nil && o.box != BoxMine && o.box != BoxOther {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		if err := d.Sleep(ctx, cfg.poll); err != nil {
			return false
		}
	}
}

func waitPastedLegacy(ctx context.Context, d driver, cfg config) bool {
	deadline := time.Now().Add(cfg.pasteWait)
	for {
		o, err := d.Observe(ctx)
		if err == nil && o.box == BoxMine {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		if err := d.Sleep(ctx, cfg.poll); err != nil {
			return false
		}
	}
}

// waitPasted polls until the box holds our paste (or the transcript took it).
func waitPasted(ctx context.Context, d driver, cfg config) bool {
	deadline := time.Now().Add(cfg.pasteWait)
	for {
		o, err := d.Observe(ctx)
		if err == nil && (o.box == BoxMine || o.transcript) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		if err := d.Sleep(ctx, cfg.poll); err != nil {
			return false
		}
	}
}

// confirmWindow polls until a decisive observation or the window ends. A
// transient screen-read error is retried until the deadline rather than failing
// the whole submission: one failed capture must not be read as a lost message.
func confirmWindow(ctx context.Context, d driver, cfg config) (obs, error) {
	var last obs
	deadline := time.Now().Add(cfg.window)
	for {
		o, err := d.Observe(ctx)
		if err == nil {
			last = o
			if o.transcript {
				return o, nil
			}
			if o.box == BoxMine {
				return o, nil
			}
			if o.box == BoxEmpty && (!o.transcriptKnown || cfg.compactCommand) {
				return o, nil
			}
		}
		if time.Now().After(deadline) {
			return last, nil
		}
		if err := d.Sleep(ctx, cfg.poll); err != nil {
			return obs{}, err
		}
	}
}
