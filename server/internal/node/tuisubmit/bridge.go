package tuisubmit

import (
	"context"
	"time"
)

// Pane is the tmux subset the loop drives; *tmux.Client satisfies it.
type Pane interface {
	SendText(ctx context.Context, pane, text string) error
	Keys(ctx context.Context, pane string, keys ...string) error
}

type screenReader func(ctx context.Context) (plain, ansi string, err error)
type classify func(ansi string) Box
type anchorFn func() (path string, offset int64)

// bridge is the production driver over a private tmux pane. It is unexported:
// the domain ratchet gives a new library package zero exported records.
type bridge struct {
	pane     Pane
	target   string
	text     string
	read     screenReader
	classify classify
	anchor   anchorFn
	tr       *transcript
}

func newBridge(pane Pane, target, text string, read screenReader, classify classify, anchor anchorFn, tr *transcript) *bridge {
	return &bridge{pane: pane, target: target, text: text, read: read, classify: classify, anchor: anchor, tr: tr}
}

func (b *bridge) Paste(ctx context.Context) error { return b.pane.SendText(ctx, b.target, b.text) }

func (b *bridge) Enter(ctx context.Context) error { return b.pane.Keys(ctx, b.target, "enter") }

func (b *bridge) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (b *bridge) Observe(ctx context.Context) (obs, error) {
	_, ansi, err := b.read(ctx)
	if err != nil {
		return obs{}, err
	}
	if b.tr != nil && !b.tr.known() && b.anchor != nil {
		if p, _ := b.anchor(); p != "" {
			b.tr.setPath(p)
		}
	}
	o := obs{}
	if b.tr != nil {
		// Picture-only prompts are stored as image blocks, not matching text:
		// mark the transcript unverifiable so an empty box confirms them.
		o.transcriptKnown = b.tr.known() && b.tr.Verifiable()
		o.transcript = o.transcriptKnown && b.tr.seen()
	}
	if b.classify != nil {
		o.box = b.classify(ansi)
	}
	return o, nil
}
