package visiblewrite

import (
	"bytes"
	"encoding/json"
	"strings"
)

const (
	maxExtractPathDepth = 16
	maxExtractedValues  = 256
	maxLeafArrayDepth   = 4
)

type extractedField struct {
	path  string
	value string
}

type pathStep struct {
	key     string
	isArray bool
}

// ExtractFieldValues extracts non-blank string leaves from argsJSON matching any of fieldPaths.
// Supports top-level ("text", "subject", "body", "html"), dot-nested ("payload.body", "content.text"),
// array wildcard traversal ("operations[].text", "questions[].body", "changes[].value",
// "comments[].body", "values[]"), and bounded recursive expansion of nested string arrays at leaves
// (for example 2D spreadsheet rows under "values"). Bounded in depth and output count; skips blank
// strings and non-string leaves cleanly and never panics on invalid, truncated, or non-object JSON.
func ExtractFieldValues(argsJSON []byte, fieldPaths []string) []string {
	entries := extractFieldEntries(argsJSON, fieldPaths)
	if len(entries) == 0 {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.value)
	}
	return out
}

func extractFieldEntries(argsJSON []byte, fieldPaths []string) []extractedField {
	trimmed := bytes.TrimSpace(argsJSON)
	if len(trimmed) == 0 || len(fieldPaths) == 0 || trimmed[0] != '{' {
		return nil
	}
	var root any
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return nil
	}
	obj, ok := root.(map[string]any)
	if !ok || len(obj) == 0 {
		return nil
	}
	var out []extractedField
	for _, rawPath := range fieldPaths {
		if len(out) >= maxExtractedValues {
			break
		}
		steps, ok := parseFieldPath(rawPath)
		if !ok {
			continue
		}
		walkFieldPath(obj, steps, rawPath, &out)
	}
	return out
}

func parseFieldPath(raw string) ([]pathStep, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	parts := strings.Split(trimmed, ".")
	if len(parts) > maxExtractPathDepth {
		return nil, false
	}
	steps := make([]pathStep, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, false
		}
		isArray := strings.HasSuffix(part, "[]")
		key := strings.TrimSuffix(part, "[]")
		if key == "" || strings.ContainsAny(key, "[] \t\r\n") {
			return nil, false
		}
		steps = append(steps, pathStep{key: key, isArray: isArray})
	}
	return steps, true
}

func walkFieldPath(node any, steps []pathStep, fullPath string, out *[]extractedField) {
	if len(*out) >= maxExtractedValues {
		return
	}
	if len(steps) == 0 {
		collectStringLeaves(node, fullPath, 0, out)
		return
	}
	obj, ok := node.(map[string]any)
	if !ok {
		return
	}
	step := steps[0]
	next, exists := obj[step.key]
	if !exists || next == nil {
		return
	}
	rest := steps[1:]
	if step.isArray {
		arr, ok := next.([]any)
		if !ok {
			return
		}
		for _, elem := range arr {
			if len(*out) >= maxExtractedValues {
				return
			}
			walkFieldPath(elem, rest, fullPath, out)
		}
		return
	}
	walkFieldPath(next, rest, fullPath, out)
}

func collectStringLeaves(node any, fullPath string, depth int, out *[]extractedField) {
	if len(*out) >= maxExtractedValues || node == nil {
		return
	}
	switch v := node.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return
		}
		*out = append(*out, extractedField{path: fullPath, value: v})
	case []any:
		if depth >= maxLeafArrayDepth {
			return
		}
		for _, elem := range v {
			if len(*out) >= maxExtractedValues {
				return
			}
			collectStringLeaves(elem, fullPath, depth+1, out)
		}
	}
}

func fieldLeafName(fieldPath string) string {
	trimmed := strings.TrimSpace(fieldPath)
	if idx := strings.LastIndexByte(trimmed, '.'); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}
	return strings.ToLower(strings.TrimSuffix(trimmed, "[]"))
}
