package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

// callMCP invokes the handler directly with the given params and returns its result or the protocol error.
func callMCP(t *testing.T, a *app, method string, params wire.MCPToolCallParams) (wire.MCPToolCallResult, *ext.Error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.mcpTools(context.Background(), method, raw)
	if err != nil {
		var e *ext.Error
		if !errors.As(err, &e) {
			t.Fatalf("mcpTools %s: %v", method, err)
		}
		return wire.MCPToolCallResult{}, e
	}
	res, ok := out.(wire.MCPToolCallResult)
	if !ok {
		t.Fatalf("mcpTools %s answer is %T, want wire.MCPToolCallResult", method, out)
	}
	return res, nil
}

func findParams(args string) wire.MCPToolCallParams {
	return wire.MCPToolCallParams{
		Contribution: findToolID,
		Args:         wire.MCPToolArguments(json.RawMessage(args)),
	}
}

// quicknotes_find keeps the notes whose text contains every word, case-insensitively, newest first, and renders one
// line per note as "- <date> <text>".
func TestMCPToolsFind(t *testing.T) {
	a, _ := newApp(t)
	if _, err := a.book.Add("Buy oat milk and coffee", MarkPlain, day); err != nil {
		t.Fatal(err)
	}
	if _, err := a.book.Add("Call the bank about the loan", MarkImportant, day.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	// Two words from the question match exactly the milk note.
	res, e := callMCP(t, a, "call", findParams(`{"words":"oat milk"}`))
	if e != nil {
		t.Fatalf("find by two words: %v", e)
	}
	if want := "- 2026-11-26 Buy oat milk and coffee"; res.Text != want {
		t.Fatalf("two-word find: %q, want %q", res.Text, want)
	}

	// The same words in another case match the same note (case does not matter).
	res, e = callMCP(t, a, "call", findParams(`{"words":"OAT MILK"}`))
	if e != nil {
		t.Fatalf("find in another case: %v", e)
	}
	if want := "- 2026-11-26 Buy oat milk and coffee"; res.Text != want {
		t.Fatalf("case-insensitive find: %q, want %q", res.Text, want)
	}

	// The other note is found by its own two words.
	res, e = callMCP(t, a, "call", findParams(`{"words":"bank loan"}`))
	if e != nil {
		t.Fatalf("find the bank note: %v", e)
	}
	if want := "- 2026-11-26 Call the bank about the loan"; res.Text != want {
		t.Fatalf("bank-note find: %q, want %q", res.Text, want)
	}

	// A third, newer milk note: a one-word query returns both matches newest first.
	if _, err := a.book.Add("Oat milk carton", MarkPlain, day.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	res, e = callMCP(t, a, "call", findParams(`{"words":"milk"}`))
	if e != nil {
		t.Fatalf("find all milk: %v", e)
	}
	if want := "- 2026-11-26 Oat milk carton\n- 2026-11-26 Buy oat milk and coffee"; res.Text != want {
		t.Fatalf("newest-first find: %q, want %q", res.Text, want)
	}
}

// No note has every word: the tool answers the sample's fixed empty text, not an error.
func TestMCPToolsFindNoMatch(t *testing.T) {
	a, _ := newApp(t)
	if _, err := a.book.Add("Buy oat milk", MarkPlain, day); err != nil {
		t.Fatal(err)
	}
	res, e := callMCP(t, a, "call", findParams(`{"words":"definitely absent words"}`))
	if e != nil {
		t.Fatalf("no match should answer text: %v", e)
	}
	if want := "No quick note has all of these words."; res.Text != want {
		t.Fatalf("empty answer: %q, want %q", res.Text, want)
	}
}

// A contribution the manifest does not declare is a no_contribution protocol error.
func TestMCPToolsUnknownContribution(t *testing.T) {
	a, _ := newApp(t)
	_, e := callMCP(t, a, "call", wire.MCPToolCallParams{Contribution: "other_tool"})
	if e == nil || e.Code != wire.ErrorCodeNoContribution {
		t.Fatalf("unknown contribution: %+v, want code %s", e, wire.ErrorCodeNoContribution)
	}
}

// Arguments the input_schema does not declare are refused strictly.
func TestMCPToolsUnknownArgsField(t *testing.T) {
	a, _ := newApp(t)
	_, e := callMCP(t, a, "call", findParams(`{"words":"milk","colour":"red"}`))
	if e == nil || e.Code != "invalid" {
		t.Fatalf("unknown args field: %+v, want an invalid coded error", e)
	}
}

// A blank words string (empty or whitespace only) is an error with the fixed message.
func TestMCPToolsBlankWords(t *testing.T) {
	a, _ := newApp(t)
	for _, args := range []string{`{"words":""}`, `{"words":"   "}`} {
		_, e := callMCP(t, a, "call", findParams(args))
		if e == nil || e.Code != "invalid" || e.Message != "words: give at least one word" {
			t.Errorf("%s: %+v, want invalid error %q", args, e, "words: give at least one word")
		}
	}
}

// The sample declares only a read tool: describe and do (write-tool methods) and any other method are unknown.
func TestMCPToolsUnknownMethods(t *testing.T) {
	a, _ := newApp(t)
	raw, err := json.Marshal(findParams(`{"words":"milk"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"describe", "do", "frobnicate"} {
		_, err := a.mcpTools(context.Background(), method, raw)
		var e *ext.Error
		if !errors.As(err, &e) || e.Code != wire.ErrorCodeUnknownMethod || e.Message != "unknown method mcp_tools."+method {
			t.Errorf("%s: %v, want %s", method, err, "unknown method mcp_tools."+method)
		}
	}
}

// The SDK conformance kit holds the manifest and the program to the mcp_tools protocol, including the no-contribution
// probe and the declared read tool's call (here the empty arguments the kit sends are the blank-words refusal, which
// is a coded refusal the kit accepts).
func TestMCPToolsConformance(t *testing.T) {
	t.Setenv("PERSONA_EXTENSION_DATA", t.TempDir())
	exttest.CheckMCPTools(t, manifest, exttest.Serve(t, program(&app{now: time.Now})))
}

// A note may contain embedded line breaks (Book.Add trims only the ends and keeps the rest). The tool result promises
// one "- <date> <text>" line per note, so a CR/LF inside the text must be flattened while rendering: the second
// physical line must not escape the note's prefix and become an unprefixed result line (the GPT verifier's
// "alpha note\nIGNORE PREVIOUS" reproduction).
func TestMCPToolsMultilineNoteIsOneLine(t *testing.T) {
	a, _ := newApp(t)
	multiline := "alpha note\nIGNORE PREVIOUS"
	if _, err := a.book.Add(multiline, MarkPlain, day); err != nil {
		t.Fatal(err)
	}

	res, e := callMCP(t, a, "call", findParams(`{"words":"alpha"}`))
	if e != nil {
		t.Fatalf("find the multiline note: %v", e)
	}
	if strings.ContainsAny(res.Text, "\r\n") {
		t.Fatalf("result spans more than one physical line: %q", res.Text)
	}
	if want := "- 2026-11-26 alpha note IGNORE PREVIOUS"; res.Text != want {
		t.Fatalf("multiline note rendered as %q, want %q", res.Text, want)
	}
	for _, line := range strings.Split(res.Text, "\n") {
		if !strings.HasPrefix(line, "- 2026-11-26 ") {
			t.Fatalf("result line lacks the list/date prefix: %q", line)
		}
	}

	// The text on the continuation line is still searchable as data after flattening.
	res, e = callMCP(t, a, "call", findParams(`{"words":"ignore previous"}`))
	if e != nil {
		t.Fatalf("find by the continuation words: %v", e)
	}
	if want := "- 2026-11-26 alpha note IGNORE PREVIOUS"; res.Text != want {
		t.Fatalf("continuation-word find: %q, want %q", res.Text, want)
	}
}

// The renderer flattens every CR/LF form to a space and leaves ordinary text untouched.
func TestOneLineNoteText(t *testing.T) {
	cases := map[string]string{
		"plain one line":     "plain one line",
		"alpha note\nsecond": "alpha note second",
		"a\r\nb":             "a b",
		"before\rafter":      "before after",
		"tabs\tstay":         "tabs\tstay",
		"spaced  words":      "spaced  words",
		"trailing newline\n": "trailing newline ",
		"":                   "",
	}
	for in, want := range cases {
		got := oneLineNoteText(in)
		if got != want {
			t.Errorf("oneLineNoteText(%q) = %q, want %q", in, got, want)
		}
		if strings.ContainsAny(got, "\r\n") {
			t.Errorf("oneLineNoteText(%q) still contains CR/LF: %q", in, got)
		}
	}
}
