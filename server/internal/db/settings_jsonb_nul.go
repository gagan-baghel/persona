package db

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// ErrSettingJSONBNULKey is returned when a JSON object key destined for a
// PostgreSQL JSONB settings column contains a NUL byte (U+0000). Unlike
// string values (which may carry noisy terminal output or error text and can
// safely have NUL stripped), mutating an object key could silently collide
// with or corrupt map entries, so key-level NUL fails closed.
var ErrSettingJSONBNULKey = errors.New("db: setting JSON object key contains NUL byte")

// sanitizeSettingJSONB ensures raw contains no raw 0x00 bytes or JSON \u0000 /
// \U0000 NUL escapes in string values before writing to PostgreSQL JSONB
// (which rejects U+0000 with SQLSTATE 22P05).
//
// Fast path: returns raw unchanged when no 0x00 byte or \u0000 / \U0000
// sequence is present.
// Object keys containing NUL fail closed with ErrSettingJSONBNULKey.
func sanitizeSettingJSONB(key string, raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	if bytes.IndexByte(raw, 0) < 0 &&
		!bytes.Contains(raw, []byte("\\u0000")) &&
		!bytes.Contains(raw, []byte("\\U0000")) {
		return raw, nil
	}

	out := make([]byte, 0, len(raw))
	i := 0
	for i < len(raw) {
		b := raw[i]
		if b == 0 {
			// Strip stray raw NUL outside strings.
			i++
			continue
		}
		if b != '"' {
			out = append(out, b)
			i++
			continue
		}

		// Parse JSON string literal raw[i : end+1].
		start := i
		i++ // consume opening quote
		var cleaned []byte
		hasNUL := false
		for i < len(raw) {
			c := raw[i]
			if c == '\\' && i+1 < len(raw) {
				next := raw[i+1]
				if next == 0 {
					// Never skip a raw 0x00 that immediately follows a backslash.
					if !hasNUL {
						cleaned = append(cleaned, raw[start:i]...)
						hasNUL = true
					}
					cleaned = append(cleaned, c)
					i += 2
					continue
				}
				if (next == 'u' || (next == 'U' && !hasFourHex(raw, i+6))) &&
					i+5 < len(raw) &&
					raw[i+2] == '0' && raw[i+3] == '0' && raw[i+4] == '0' && raw[i+5] == '0' {
					if !hasNUL {
						cleaned = append(cleaned, raw[start:i]...)
						hasNUL = true
					}
					i += 6
					continue
				}
				// Preserve any other escape sequence (including \\, \", etc.) verbatim
				// so backslash parity is handled accurately.
				if hasNUL {
					cleaned = append(cleaned, c, next)
				}
				i += 2
				continue
			}
			if c == 0 {
				if !hasNUL {
					cleaned = append(cleaned, raw[start:i]...)
					hasNUL = true
				}
				i++
				continue
			}
			if hasNUL {
				cleaned = append(cleaned, c)
			}
			i++
			if c == '"' {
				break
			}
		}

		if hasNUL {
			// In JSON, a string token is an object key iff the first non-whitespace
			// byte following its closing quote is ':'.
			if nextNonSpaceIsColon(raw, i) {
				return nil, fmt.Errorf("%w (setting %q)", ErrSettingJSONBNULKey, key)
			}
			out = append(out, cleaned...)
		} else {
			out = append(out, raw[start:i]...)
		}
	}
	return out, nil
}

func nextNonSpaceIsColon(raw []byte, idx int) bool {
	for idx < len(raw) {
		switch raw[idx] {
		case ' ', '\t', '\r', '\n', 0:
			idx++
		case ':':
			return true
		default:
			return false
		}
	}
	return false
}

// marshalSettingJSONB marshals v to JSON and strips NUL bytes from string
// values (or returns ErrSettingJSONBNULKey if an object key contains NUL)
// before persisting into PostgreSQL JSONB columns.
func marshalSettingJSONB(key string, v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return sanitizeSettingJSONB(key, raw)
}

func hasFourHex(raw []byte, idx int) bool {
	if idx+4 > len(raw) {
		return false
	}
	for _, b := range raw[idx : idx+4] {
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')) {
			return false
		}
	}
	return true
}
