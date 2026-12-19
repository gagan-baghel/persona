package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const workSearchName = assistantwire.MCPWorkSearchTool

var workSearchTool = map[string]any{
	"name":        workSearchName,
	"description": "Find Persona work tools by name or name fragment. Use the runtime's tool search to open a matching tool if it is deferred.",
	"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]string{"type": "string"}}, "required": []string{"query"}},
	"_meta":       map[string]bool{"anthropic/alwaysLoad": true},
}

// searchWorkTools keeps the old discovery entry point for resumed chats. Lookup
// uses the currently permitted list and leaves the advertised catalog alone.
// A nil result leaves the name to the ordinary tool handler.
func searchWorkTools(ctx context.Context, args json.RawMessage) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	snapshot, err := listTools(ctx)
	if err != nil {
		return toolResult(proto.TextResult(err.Error(), true))
	}
	if len(snapshot.WorkGuide) == 0 {
		return nil
	}
	var input struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(args, &input); err != nil || strings.TrimSpace(input.Query) == "" {
		return toolResult(proto.TextResult("Supply a tool name or name fragment.", true))
	}
	terms := strings.Fields(strings.ToLower(input.Query))
	matchesTerm := func(name string) bool {
		return slices.ContainsFunc(terms, func(term string) bool {
			return strings.Contains(name, term)
		})
	}
	alwaysLoaded := map[string]bool{}
	for _, tool := range snapshot.Tools {
		alwaysLoaded[tool["name"].(string)] = toolAlwaysLoaded(tool)
	}
	var guideLoaded, guideDeferred []string
	for name := range snapshot.WorkGuide {
		if !matchesTerm(strings.ToLower(name)) {
			continue
		}
		if alwaysLoaded[name] {
			guideLoaded = append(guideLoaded, name)
		} else {
			guideDeferred = append(guideDeferred, name)
		}
	}
	if len(guideLoaded) > 0 || len(guideDeferred) > 0 {
		return formatSearchResult(guideLoaded, guideDeferred)
	}
	var loaded, deferred []string
	for _, tool := range snapshot.Tools {
		name := tool["name"].(string)
		if name == workSearchName || !matchesTerm(strings.ToLower(name)) {
			continue
		}
		if toolAlwaysLoaded(tool) {
			loaded = append(loaded, name)
		} else {
			deferred = append(deferred, name)
		}
	}
	return formatSearchResult(loaded, deferred)
}

func formatSearchResult(loaded, deferred []string) map[string]any {
	slices.Sort(loaded)
	slices.Sort(deferred)
	if len(loaded) > 0 {
		message := "Already loaded in this conversation: " + strings.Join(loaded, ", ") + ". Call directly."
		if len(deferred) > 0 {
			message += " Deferred matches: " + strings.Join(deferred, ", ") + ". Use the runtime's tool search to open them, then call the original tool."
		}
		return toolResult(proto.TextResult(message, false))
	}
	if len(deferred) > 0 {
		return toolResult(proto.TextResult("Matches: "+strings.Join(deferred, ", ")+". Use the runtime's tool search for deferred tools, then call the original tool.", false))
	}
	return toolResult(proto.TextResult("No matching work tool in this conversation.", false))
}

func toolAlwaysLoaded(tool map[string]any) bool {
	switch meta := tool["_meta"].(type) {
	case map[string]any:
		alwaysLoad, _ := meta["anthropic/alwaysLoad"].(bool)
		return alwaysLoad
	case map[string]bool:
		return meta["anthropic/alwaysLoad"]
	default:
		return false
	}
}
