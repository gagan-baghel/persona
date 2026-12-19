package mcpserver

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolschema"
)

type schemaView struct {
	hash    string
	compact bool
	sota    bool
}

// Each request reads an immutable snapshot taken at receipt. Only a successful
// reply publishes its staged entries, under Serve's wire lock. A background
// directory refresh or a cancelled search cannot change what the client saw.
type schemaViews map[string]schemaView
type stagedSchemasKey struct{}

func (v schemaViews) publish(next schemaViews) schemaViews {
	if len(next) == 0 {
		return v
	}
	out := maps.Clone(v)
	maps.Copy(out, next)
	return out
}

func (v schemaViews) list(snapshot toolSnapshot) {
	for _, tool := range snapshot.Tools {
		name, _ := tool["name"].(string)
		raw, _ := json.Marshal(tool["inputSchema"])
		v[compat.MCPToolIdentity(name)] = schemaView{hash: toolschema.Fingerprint(raw), sota: snapshot.SOTA != nil}
	}
}

// Use the final bounded response, since the encoder can drop trailing hits.
func stageSearch(ctx context.Context, result map[string]any, sota bool) {
	staged, _ := ctx.Value(stagedSchemasKey{}).(schemaViews)
	content, _ := result["content"].([]map[string]any)
	if staged == nil || len(content) == 0 {
		return
	}
	text, _ := content[0]["text"].(string)
	var reply struct {
		Compact bool
		Tools   []struct {
			Name        string
			InputSchema json.RawMessage
		}
	}
	if json.Unmarshal([]byte(text), &reply) != nil {
		return
	}
	for _, tool := range reply.Tools {
		staged[compat.MCPToolIdentity(tool.Name)] = schemaView{toolschema.Fingerprint(tool.InputSchema), reply.Compact, sota}
	}
}

func (v schemaViews) attach(call map[string]any, name string) {
	if seen := v[name]; seen.hash != "" {
		call["client_schema_hash"] = seen.hash
		if seen.sota {
			call["client_schema_sota"] = true
		}
		if seen.compact {
			call["client_schema_compact"] = true
		}
	}
}

// Read once without a revision. Never replay a failed operation automatically.
func appendCurrentSchema(ctx context.Context, name string, res *proto.ToolResult) {
	if !res.IsError || res.ErrorKind != toolschema.Outdated {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	snap, err := fetchToolDirectory(ctx, toolSnapshot{})
	if err != nil {
		return
	}
	var raw json.RawMessage
	if snap.Fold != nil {
		for _, entry := range snap.Fold.entries {
			if compat.MCPToolIdentity(entry.Name()) == name {
				raw = entry.Schema()
				break
			}
		}
	}
	if len(raw) == 0 {
		for _, tool := range snap.Tools {
			if original, _ := tool["name"].(string); compat.MCPToolIdentity(original) == name {
				raw, _ = json.Marshal(tool["inputSchema"])
				break
			}
		}
	}
	if len(raw) == 0 {
		return
	}
	res.Content = append(res.Content, proto.Content{Type: "text", Text: "Current inputSchema for " + name + ": " + string(raw)})
	if staged, _ := ctx.Value(stagedSchemasKey{}).(schemaViews); staged != nil {
		staged[name] = schemaView{hash: toolschema.Fingerprint(raw), sota: snap.SOTA != nil}
	}
}
