package inturn

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestInlineBudget(t *testing.T) {
	text := func(n int) proto.ToolResult { return proto.TextResult(strings.Repeat("x", n), false) }
	tests := []struct {
		name string
		res  proto.ToolResult
		want int
		ok   bool
	}{
		{"empty result", proto.ToolResult{}, MaxInlineToolResultBytes, true},
		{"small text", text(10), MaxInlineToolResultBytes - 10, true},
		{"several text blocks", proto.ToolResult{Content: []proto.Content{{Type: "text", Text: "ab"}, {Type: "text", Text: "cde"}}},
			MaxInlineToolResultBytes - 5, true},
		{"image data counts on the wire", proto.ToolResult{Content: []proto.Content{{Type: "image", Data: strings.Repeat("a", 100), MimeType: "image/png"}}},
			MaxInlineToolResultBytes - 100, true},
		{"one byte of room", text(MaxInlineToolResultBytes - 1), 1, true},
		{"exactly full", text(MaxInlineToolResultBytes), 0, false},
		{"over budget", text(MaxInlineToolResultBytes + 100), 0, false},
		{"error result is not a vehicle", proto.TextResult("failed", true), 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := InlineBudget(tc.res)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("InlineBudget = (%d, %v), want (%d, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestTakeFittingTakesOnlyThePrefixThatFits(t *testing.T) {
	now := time.Now()
	var b Book[string]
	for _, v := range []string{"first", "second", "third"} {
		b.Hold("parent", v, now, v)
	}
	wantTwo := Merge([]string{"first", "second"})
	got := b.TakeFitting("parent", now, nil, func(v string) string { return v }, len(wantTwo))
	if len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Fatalf("taken = %q, want first two", got)
	}
	rest := b.Take("parent", now)
	if len(rest) != 1 || rest[0] != "third" {
		t.Fatalf("rest = %q, want third still held", rest)
	}
}

func TestTakeFittingLeavesAllLaterEntriesAfterOneThatDoesNotFit(t *testing.T) {
	now := time.Now()
	var b Book[string]
	for _, v := range []string{"a very long entry", "tiny", "later"} {
		b.Hold("parent", v, now, v)
	}
	// Enough for "a very long entry" alone but not for the two-entry merge header plus "tiny".
	firstOnly := Merge([]string{"a very long entry"})
	got := b.TakeFitting("parent", now, nil, func(v string) string { return v }, len(firstOnly))
	if len(got) != 1 || got[0] != "a very long entry" {
		t.Fatalf("taken = %q, want only the first", got)
	}
	rest := b.Take("parent", now)
	if len(rest) != 2 || rest[0] != "tiny" || rest[1] != "later" {
		t.Fatalf("rest = %q, want tiny and later kept in order", rest)
	}
}

func TestTakeFittingTooSmallForFirstTakesNothing(t *testing.T) {
	now := time.Now()
	var b Book[string]
	b.Hold("parent", "held", now, "held")
	if got := b.TakeFitting("parent", now, nil, func(v string) string { return v }, len("held")-1); len(got) != 0 {
		t.Fatalf("taken = %q, want none", got)
	}
	rest := b.Take("parent", now)
	if len(rest) != 1 || rest[0] != "held" {
		t.Fatalf("the entry was consumed: %q", rest)
	}
}

func TestTakeFittingKeepsFilteredEntriesAndDropsExpired(t *testing.T) {
	now := time.Now()
	var b Book[string]
	b.Hold("parent", "old", now.Add(-2*maxAge), "expired")
	b.Hold("parent", "conv", now, "keep me for the wake path")
	b.Hold("parent", "report", now, "take me")
	got := b.TakeFitting("parent", now, func(v string) bool { return v == "take me" },
		func(v string) string { return v }, MaxInlineToolResultBytes)
	if len(got) != 1 || got[0] != "take me" {
		t.Fatalf("taken = %q, want only the report", got)
	}
	rest := b.Take("parent", now)
	if len(rest) != 1 || rest[0] != "keep me for the wake path" {
		t.Fatalf("filtered entry was lost or expired entry kept: %q", rest)
	}
}

func TestPrefixMixedDelivery(t *testing.T) {
	held := []string{"card"}
	want := Merge([]string{"card", "relay"})
	short := NewPrefix(held, len(want)-1)
	if short.Add("relay") || !short.Blocked() || short.Add("x") || Merge(short.Texts()) != "card" {
		t.Fatalf("lost the card or let a short relay pass a blocked one: %v", short.Texts())
	}
	exact := NewPrefix(held, len(want))
	if !exact.Add("relay") || Merge(exact.Texts()) != want {
		t.Fatalf("exact fit rejected: %v", exact.Texts())
	}
}
