package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

// findToolID is the id the manifest declares under contributes.mcp_tools: the read tool the assistant calls
// (docs/extensions/extensions.md "Assistant tools (`mcp_tools`, #13401)"). The name follows the prefix rule: the
// extension id "quicknotes" plus "_".
const findToolID = "quicknotes_find"

// findMaxNotes is the most notes the tool returns; the manifest's description promises at most 20, newest first.
const findMaxNotes = 20

// findArgs is the strict shape of quicknotes_find's arguments, exactly the manifest's input_schema.
type findArgs struct {
	Words string `json:"words"`
}

// mcpTools answers the extension protocol's mcp_tools namespace for the manifest's one read tool. Only "call" is
// served: this sample declares no write tool, so "describe" and "do" are unknown methods, as are any other names.
// The hub forwards the call's parameters unread; the contribution names the declared tool and the arguments are
// decoded here against the schema the manifest declares.
func (a *app) mcpTools(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if method != "call" {
		return nil, ext.UnknownMethod(ext.MCPToolsNamespace + "." + method)
	}
	var p wire.MCPToolCallParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ext.Error{Code: "invalid", Message: "invalid mcp_tools.call parameters: " + err.Error()}
	}
	if string(p.Contribution) != findToolID {
		return nil, ext.NoContribution(string(p.Contribution))
	}

	// Strict, like the route's body: an argument field the schema does not declare refuses the call rather than
	// being ignored. Newer hubs may add call context to the outer params; those fields are wire.MCPToolCallParams'
	// own and are ignored by the ordinary decode above.
	var args findArgs
	dec := json.NewDecoder(bytes.NewReader(p.Args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return nil, &ext.Error{Code: "invalid", Message: "quicknotes_find arguments: " + err.Error()}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, &ext.Error{Code: "invalid", Message: "quicknotes_find arguments: one JSON object"}
	}
	words := strings.Fields(strings.ToLower(args.Words))
	if len(words) == 0 {
		return nil, &ext.Error{Code: "invalid", Message: "words: give at least one word"}
	}

	notes, err := a.book.List() // newest first
	if err != nil {
		return nil, err
	}
	lines := make([]string, 0, findMaxNotes)
	for _, n := range notes {
		if len(lines) == findMaxNotes {
			break
		}
		haystack := strings.ToLower(n.Text)
		matches := true
		for _, word := range words {
			if !strings.Contains(haystack, word) {
				matches = false
				break
			}
		}
		if matches {
			lines = append(lines, "- "+n.Created.Format("2006-01-02")+" "+oneLineNoteText(n.Text))
		}
	}
	if len(lines) == 0 {
		return wire.MCPToolCallResult{Text: "No quick note has all of these words."}, nil
	}
	return wire.MCPToolCallResult{Text: strings.Join(lines, "\n")}, nil
}

// oneLineNoteText renders one stored note as a single physical result line. Book.Add keeps embedded CR/LF (a note can
// be multiline in the file and on the page), but the find result's contract is one "- <date> <text>" line per note:
// a raw line break would push the continuation onto an unprefixed line. Every CR/LF form becomes one space; all other
// characters, including tabs and repeated spaces, are preserved.
func oneLineNoteText(text string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(text)
}
