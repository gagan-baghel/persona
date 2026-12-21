package tuisubmit

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/screen"
)

// Option configures one Submit call. Options keep the per-call wiring out of
// the node root package without exporting a record type the domain ratchet
// counts for a new library package.
type Option func(*options)

type options struct {
	strict          bool
	read            screenReader
	refusal         refusalFn
	anchor          anchorFn
	own             func(boxText string) bool
	warnf           func(format string, args ...any)
	typeableTimeout time.Duration
	// cfg overrides the timing config in tests; production leaves it nil.
	cfg *config
}

// WithStrict selects dual-evidence confirmation (true) or the legacy box-only
// loop (false, the setting's lossless rollback). The default is strict.
func WithStrict(strict bool) Option {
	return func(o *options) { o.strict = strict }
}

// WithRead supplies the pane screen reader.
func WithRead(read screenReader) Option { return func(o *options) { o.read = read } }

// WithRefusal supplies screen.CheckClaude's code for the pre-paste wait.
func WithRefusal(refusal refusalFn) Option { return func(o *options) { o.refusal = refusal } }

// WithAnchor supplies the transcript path and byte offset to watch from.
func WithAnchor(anchor anchorFn) Option { return func(o *options) { o.anchor = anchor } }

// WithOwn matches the input box text against the prompt just pasted. The node
// supplies pendingPrompt so image and paste-placeholder matching stays there.
func WithOwn(own func(boxText string) bool) Option { return func(o *options) { o.own = own } }

// WithWarn logs a failed confirmation.
func WithWarn(warnf func(format string, args ...any)) Option {
	return func(o *options) { o.warnf = warnf }
}

// WithTypeableTimeout bounds the wait for a typeable box.
func WithTypeableTimeout(d time.Duration) Option {
	return func(o *options) { o.typeableTimeout = d }
}

// Submit waits for a typeable box, pastes once and confirms the submission.
func Submit(ctx context.Context, pane Pane, target, text string, opts ...Option) error {
	o := options{strict: true}
	for _, opt := range opts {
		opt(&o)
	}
	if o.refusal != nil {
		if err := waitTypeable(ctx, pane, target, o.refusal, o.typeableTimeout, 3*time.Second, 300*time.Millisecond); err != nil {
			return err
		}
	}
	cfg := defaultConfig()
	if !o.strict {
		cfg = legacyConfig()
	}
	if o.cfg != nil {
		cfg = *o.cfg
	}
	// /compact is a local Claude Code command whose transcript user row is
	// written only after compaction finishes; an empty box proves acceptance.
	cfg.compactCommand = isCompactCommandText(text)
	var path string
	var off int64
	if o.anchor != nil {
		path, off = o.anchor()
	}
	tr := newTranscript(path, off, text)
	// Bounds a head scan when the path is discovered after the prompt is
	// already persisted; the paste follows immediately, so this is the submit
	// instant the row's timestamp is compared against.
	tr.markPasted(time.Now())
	classify := func(ansi string) Box { return classifyBox(ansi, o.own) }
	d := newBridge(pane, target, text, o.read, classify, o.anchor, tr)
	res := run(ctx, d, cfg, func(reason Reason, enters int) {
		if o.warnf != nil {
			o.warnf("assistant-tui: submission not confirmed (%s) after %d Enter(s)", ReasonError(reason), enters)
		}
	})
	if res.delivered {
		return nil
	}
	return ReasonError(res.reason)
}

// classifyBox maps the live screen to the box state. It imports screen here so
// the root package only passes its ownership matcher.
func classifyBox(ansi string, own func(string) bool) Box {
	in := screen.ClaudeInput(ansi)
	switch {
	case !in.Box:
		return BoxUnknown
	case own != nil && own(in.Text):
		return BoxMine
	case in.Draft:
		return BoxOther
	default:
		return BoxEmpty
	}
}
