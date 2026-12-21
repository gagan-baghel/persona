package exttools

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// benchCatalog is n tools with schemas of a few properties each, about the size of the assistant's visible list.
func benchCatalog(n int) []proto.Tool {
	tools := make([]proto.Tool, n)
	for i := range tools {
		schema := map[string]any{"type": "object", "required": []string{"query"}, "properties": map[string]any{
			"query":   map[string]any{"type": "string", "description": "what to look for, in the owner's words"},
			"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "how many to answer"},
			"since":   map[string]any{"type": "string", "format": "date-time", "description": "only items after this moment"},
			"folders": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "where to look"},
		}}
		raw, _ := json.Marshal(schema)
		tools[i] = proto.Tool{Name: fmt.Sprintf("tool_%03d", i), Description: "Searches the owner's items and answers the matches, newest first.", InputSchema: raw}
	}
	return tools
}

// BenchmarkCatalogDigest: one discovery's catalog digest (mcpdiscovery.Discover) of an unchanged visible list (#34657, item 3).
func BenchmarkCatalogDigest(b *testing.B) {
	for _, n := range []int{50, 200} {
		b.Run(fmt.Sprintf("tools=%d", n), func(b *testing.B) {
			tools := benchCatalog(n)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := CatalogDigest(tools); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
