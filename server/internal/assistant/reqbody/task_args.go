package reqbody

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// FoldIDAlias normalizes a deprecated top-level ID alias (such as todo_id -> id or id -> todo_id)
// before strict unknown-field decoding. When both keys are present (including case-insensitive
// matches for the canonical key), matching trimmed values fold to the canonical key and disagreeing
// values return an error. Empty, non-object, or malformed JSON passes through unchanged so the
// caller's decoder reports its normal error.
func FoldIDAlias(args json.RawMessage, canonical, alias string) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return args, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return args, nil
	}
	aliasRaw, hasAlias := top[alias]
	if !hasAlias {
		return args, nil
	}
	canonKey := ""
	if _, ok := top[canonical]; ok {
		canonKey = canonical
	} else {
		for k := range top {
			if k != alias && strings.EqualFold(k, canonical) {
				canonKey = k
				break
			}
		}
	}
	if canonKey != "" {
		if !idValuesEqual(top[canonKey], aliasRaw) {
			return nil, fmt.Errorf("%q and %q must match when both are provided", canonical, alias)
		}
		delete(top, alias)
		return json.Marshal(top)
	}
	top[canonical] = aliasRaw
	delete(top, alias)
	return json.Marshal(top)
}

func idValuesEqual(a, b json.RawMessage) bool {
	var sa, sb string
	if json.Unmarshal(a, &sa) == nil && json.Unmarshal(b, &sb) == nil {
		return strings.TrimSpace(sa) == strings.TrimSpace(sb)
	}
	return bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b))
}

// DecodeTaskArgs strictly decodes task tool JSON arguments into input, rejecting unknown fields.
// When params is non-empty, decoding errors append "\nparams: <params>".
func DecodeTaskArgs(args json.RawMessage, input any, params string) error {
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(input); err != nil {
		return FormatTaskArgsError("arguments", err, params)
	}
	return nil
}

// DecodeTaskArgsWithAlias folds alias into canonical before calling DecodeTaskArgs.
func DecodeTaskArgsWithAlias(args json.RawMessage, input any, canonical, alias, params string) error {
	norm, err := FoldIDAlias(args, canonical, alias)
	if err != nil {
		return FormatTaskArgsError("arguments", err, params)
	}
	return DecodeTaskArgs(norm, input, params)
}

// FormatTaskArgsError wraps a task tool argument decoding failure with prefix and an optional params hint.
func FormatTaskArgsError(prefix string, err error, params string) error {
	if params == "" {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return fmt.Errorf("%s: %w\nparams: %s", prefix, err, params)
}
