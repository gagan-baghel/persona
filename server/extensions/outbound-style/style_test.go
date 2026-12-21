package outboundstyle

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestNormalizeMessage(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"trims", "  hello  ", "hello"},
		{"collapses spaces", "hello   world", "hello world"},
		{"collapses tabs", "a\t\tb", "a b"},
		{"keeps newlines", "line1\n\nline2", "line1\n\nline2"},
		{"empty", "   \t ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeMessage(tc.in); got != tc.want {
				t.Fatalf("normalizeMessage(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestPrepareMessagePassThroughWhenCanonical(t *testing.T) {
	h := &styleHandler{stats: newStats()}
	res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface: "message", Purpose: "inform", Text: "Hello world",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "" || len(res.Annotations) != 0 {
		t.Fatalf("canonical text must produce no candidate, got %+v", res)
	}
	snap := h.stats.snapshot()
	if snap.PrepareCalls != 1 || snap.Rewrites != 0 || snap.Invalid != 0 {
		t.Fatalf("stats = %+v", snap)
	}
}

func TestPrepareMessageNormalizesAndAnnotates(t *testing.T) {
	h := &styleHandler{stats: newStats()}
	res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface: "message", Purpose: "ask", Text: "  Could you   review this?  ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Could you review this?" {
		t.Fatalf("candidate text = %q", res.Text)
	}
	if len(res.Annotations) != 1 || res.Annotations[0].Code != "style.spacing" ||
		res.Annotations[0].Severity != "soft" {
		t.Fatalf("annotations = %+v", res.Annotations)
	}
	if len(res.GuardCodes) != 1 || res.GuardCodes[0] != "style.whitespace" {
		t.Fatalf("guard codes = %v", res.GuardCodes)
	}
	if got := h.stats.snapshot(); got.Rewrites != 1 {
		t.Fatalf("rewrites = %d, want 1", got.Rewrites)
	}
}

func TestPrepareRejectsEmptyTextAndUnknownPurpose(t *testing.T) {
	for _, tc := range []struct {
		name   string
		params wire.OutboundPrepareParams
	}{
		{"empty text", wire.OutboundPrepareParams{Surface: "message", Purpose: "inform", Text: "   "}},
		{"unknown purpose", wire.OutboundPrepareParams{Surface: "message", Purpose: "shout", Text: "hi"}},
		{"missing purpose", wire.OutboundPrepareParams{Surface: "message", Text: "hi"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &styleHandler{stats: newStats()}
			_, err := h.Prepare(context.Background(), tc.params)
			var coded *ext.Error
			if !errors.As(err, &coded) || coded.Code != "invalid_params" {
				t.Fatalf("want invalid_params ext.Error, got %v", err)
			}
			if got := h.stats.snapshot(); got.Invalid != 1 {
				t.Fatalf("invalid count = %d, want 1", got.Invalid)
			}
		})
	}
}

func TestPrepareIgnoresOtherSurfaces(t *testing.T) {
	h := &styleHandler{stats: newStats()}
	res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface: "document", Purpose: "inform", Text: "Draft",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "" {
		t.Fatalf("a document call must not be rewritten by the message extension: %+v", res)
	}
	if got := h.stats.snapshot(); got.PrepareCalls != 1 || got.Invalid != 0 {
		t.Fatalf("stats = %+v", got)
	}
}

func TestObserveCountsSentMessagesBounded(t *testing.T) {
	h := &styleHandler{stats: newStats()}
	ev := func(surface, kind, channel string) wire.OutboundObserveParams {
		return wire.OutboundObserveParams{Surface: surface, Kind: kind, Channel: channel, Timestamp: time.Now()}
	}
	if err := h.Observe(context.Background(), ev("message", "sent", "im")); err != nil {
		t.Fatal(err)
	}
	if err := h.Observe(context.Background(), ev("message", "sent", "im")); err != nil {
		t.Fatal(err)
	}
	// Non-matching events are ignored.
	if err := h.Observe(context.Background(), ev("document", "doc_write", "doc")); err != nil {
		t.Fatal(err)
	}
	if err := h.Observe(context.Background(), ev("message", "delivered", "im")); err != nil {
		t.Fatal(err)
	}
	got := h.stats.snapshot()
	if got.SentTotal != 2 || got.SentByChannel["im"] != 2 {
		t.Fatalf("sent ledger = %+v", got)
	}
}

func TestObserveLedgerBoundsDistinctChannels(t *testing.T) {
	h := &styleHandler{stats: newStats()}
	for i := 0; i < maxCountedChannels+20; i++ {
		if err := h.Observe(context.Background(), wire.OutboundObserveParams{
			Surface: "message", Kind: "sent", Channel: "channel-" + string(rune('a'+i%26)) + "-" + itoa(i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	got := h.stats.snapshot()
	if len(got.SentByChannel) > maxCountedChannels {
		t.Fatalf("ledger keys = %d, bound %d", len(got.SentByChannel), maxCountedChannels)
	}
	if got.SentTotal != maxCountedChannels+20 {
		t.Fatalf("total = %d, want every event counted", got.SentTotal)
	}
}

func TestStatsConcurrent(t *testing.T) {
	h := &styleHandler{stats: newStats()}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.stats.recordSent("im")
			h.stats.recordPrepare()
		}()
	}
	wg.Wait()
	got := h.stats.snapshot()
	if got.SentTotal != 32 || got.PrepareCalls != 32 {
		t.Fatalf("concurrent stats = %+v", got)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}
