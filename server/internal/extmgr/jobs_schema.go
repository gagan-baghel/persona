package extmgr

import (
	"bytes"
	"encoding/json"
	"io"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

// Each gate belongs to one extension and serializes access. Keep only
// the current revision, and compare schema bytes even on same-time reloads.
type statusSchemas struct {
	updated time.Time
	tools   map[string]statusSchema
}
type statusSchema struct {
	source   string
	compiled *jsonschema.Schema
}

// Compile only the installed schema. Neither remote nor local external
// references may cause I/O on behalf of a supervised job.
func (cache *statusSchemas) validStatusArgs(t offeredTool, args []byte) bool {
	schema := t.item.InputSchema
	if len(args) > 2048 || !json.Valid(args) || !json.Valid(schema) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	var obj map[string]any
	if dec.Decode(&obj) != nil || obj == nil {
		return false
	}
	if cache.tools == nil || !cache.updated.Equal(t.ext.Record.UpdatedAt) {
		cache.updated = t.ext.Record.UpdatedAt
		cache.tools = make(map[string]statusSchema)
	}
	key := string(t.item.ID)
	if hit, ok := cache.tools[key]; ok && hit.source == string(schema) {
		return hit.compiled.Validate(obj) == nil
	}
	c := jsonschema.NewCompiler()
	c.LoadURL = func(string) (io.ReadCloser, error) { return nil, errJobArgs }
	const name = "https://example.invalid/status.json"
	if c.AddResource(name, bytes.NewReader(schema)) != nil {
		return false
	}
	compiled, err := c.Compile(name)
	if err != nil {
		return false
	}
	cache.tools[key] = statusSchema{string(schema), compiled}
	return compiled.Validate(obj) == nil
}
