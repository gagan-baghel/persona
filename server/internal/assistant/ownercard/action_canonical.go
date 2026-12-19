package ownercard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
)

// An owner action's canonical input: the one form of the JSON the owner sees and approves, and its fingerprint. It
// moved here from the assistant root's owner_action_book.go (#7891), which keeps the approvals.

// maxActionInput is the most input an owner action may carry, in bytes.
const maxActionInput = 256 << 10

// CanonicalAction is an owner action's input as the bytes shown and approved. Object keys are
// sorted and insignificant whitespace is removed; strings, numbers, array order
// and every recipient/body field remain significant. Duplicate keys are
// rejected rather than silently choosing one of two possible payloads.
func CanonicalAction(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || len(raw) > maxActionInput {
		return nil, errors.New("owner-action input must contain 1 to 262144 bytes")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	out, err := canonicalOwnerValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("owner-action input must contain exactly one JSON value")
	}
	return out, nil
}

type ownerActionField struct {
	key   string
	value json.RawMessage
}

func canonicalOwnerValue(dec *json.Decoder, depth int) (json.RawMessage, error) {
	if depth > 100 {
		return nil, errors.New("owner-action input is nested too deeply")
	}
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, compound := token.(json.Delim)
	if !compound {
		raw, err := json.Marshal(token)
		return json.RawMessage(raw), err
	}
	switch delim {
	case '{':
		fields := []ownerActionField{}
		seen := map[string]bool{}
		for dec.More() {
			keyToken, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errors.New("owner-action object key is not a string")
			}
			if seen[key] {
				return nil, fmt.Errorf("owner-action object contains duplicate key %q", key)
			}
			seen[key] = true
			value, err := canonicalOwnerValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			fields = append(fields, ownerActionField{key: key, value: value})
		}
		if end, err := dec.Token(); err != nil || end != json.Delim('}') {
			return nil, errors.New("owner-action object is not complete")
		}
		sort.Slice(fields, func(i, j int) bool { return fields[i].key < fields[j].key })
		var out bytes.Buffer
		out.WriteByte('{')
		for i, field := range fields {
			if i > 0 {
				out.WriteByte(',')
			}
			key, _ := json.Marshal(field.key)
			out.Write(key)
			out.WriteByte(':')
			out.Write(field.value)
		}
		out.WriteByte('}')
		return out.Bytes(), nil
	case '[':
		values := []json.RawMessage{}
		for dec.More() {
			value, err := canonicalOwnerValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		if end, err := dec.Token(); err != nil || end != json.Delim(']') {
			return nil, errors.New("owner-action array is not complete")
		}
		var out bytes.Buffer
		out.WriteByte('[')
		for i, value := range values {
			if i > 0 {
				out.WriteByte(',')
			}
			out.Write(value)
		}
		out.WriteByte(']')
		return out.Bytes(), nil
	default:
		return nil, errors.New("owner-action input has an unexpected delimiter")
	}
}

// ActionDigest is the fingerprint of an owner action's canonical input (CanonicalAction).
func ActionDigest(canonical json.RawMessage) string {
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}
