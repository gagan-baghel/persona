package toolschema

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

// Strip annotations only at schema positions. A property named description
// or an object inside const or enum is part of the contract.
func stripAnnotations(v any) {
	switch n := v.(type) {
	case map[string]any:
		delete(n, "description")
		delete(n, "title")
		delete(n, "examples")
		for k, value := range n {
			for _, child := range childSchemas(k, value) {
				stripAnnotations(child)
			}
		}
	case []any:
		for _, child := range n {
			stripAnnotations(child)
		}
	}
}

// Fingerprint preserves JSON numbers and ignores annotations and object key order.
func Fingerprint(raw json.RawMessage) string {
	v, err := decodeSchema(raw)
	if err != nil || v == nil {
		return ""
	}
	stripAnnotations(v)
	canonical, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

type SchemaStatus struct{ v uint8 }

var (
	Unknown = SchemaStatus{}
	Current = SchemaStatus{1}
	Stale   = SchemaStatus{2}
)

type schemaKey struct{}
type observation struct {
	name   string
	status func() SchemaStatus
	logf   func(string, ...any)
}

// WithClient compares the same session-specific declaration sent during discovery.
// Resolve lazily so tools without compatibility rules pay no catalog lookup cost.
// A digest is a compatibility hint only. It must never authorize a call.
func WithClient(ctx context.Context, name, hash string, compact bool, catalog func() ([]proto.Tool, error), logf func(string, ...any)) context.Context {
	status := sync.OnceValue(func() SchemaStatus {
		if hash == "" {
			return Unknown
		}
		tools, err := catalog()
		if err != nil {
			return Unknown
		}
		for _, t := range tools {
			if t.Name != name {
				continue
			}
			schema := SOTADefinition(t, "").InputSchema
			if compact {
				schema = toolfold.CompactSchema(schema)
			}
			current := Fingerprint(schema)
			if current == "" {
				return Unknown
			}
			if current == hash {
				return Current
			}
			return Stale
		}
		return Unknown
	})
	return context.WithValue(ctx, schemaKey{}, observation{name, status, logf})
}

func Status(ctx context.Context, name string) SchemaStatus {
	o, ok := ctx.Value(schemaKey{}).(observation)
	if !ok || o.name != name {
		return Unknown
	}
	return o.status()
}

type CompatPolicy struct{ v uint8 }

var (
	RequireCurrent  = CompatPolicy{}
	GracefulDegrade = CompatPolicy{1}
)

const Outdated = "schema_outdated"

var errOutdated = errors.New(Outdated)

// Failure preserves the existing outward text while classifying retryable validation errors.
func Failure(err error, text string) proto.ToolResult {
	if errors.Is(err, errOutdated) {
		return proto.ErrorResult(Outdated, text, 0)
	}
	return proto.TextResult(text, true)
}

// Resolve applies only to explicitly selected input validation failures.
func (p CompatPolicy) Resolve(ctx context.Context, name string, err error) error {
	if err == nil || Status(ctx, name) != Stale {
		return err
	}
	if p == GracefulDegrade {
		if logf := ctx.Value(schemaKey{}).(observation).logf; logf != nil {
			logf("mcp.call %s: stale client schema, relaxed legacy decision context", name)
		}
		return nil
	}
	return fmt.Errorf("%w: %w", errOutdated, err)
}
