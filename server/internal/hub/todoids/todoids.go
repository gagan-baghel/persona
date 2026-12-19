// Package todoids reads the top-level id of a raw to-do item while the hub's list scan already walks its members.
// It keeps the cases encoding/json resolves differently explicit, so the caller can fall back to decoding once.
//
//persona:layer library
package todoids

import "bytes"

// Valid ids are printable ASCII without a backslash, so these control-byte values can never be a real id.
var (
	unknown      = []byte{0}
	notDecodable = []byte{1}
)

// NonObject records a non-object item. Null decodes to a row without an id; any other scalar or array makes decoding
// the []struct fail. The returned slice is passed back to IsUnknown/IsNotDecodable or appended as the id bytes.
func NonObject(first byte) []byte {
	if first != 'n' {
		return notDecodable
	}
	return nil
}

// Observe feeds one top-level member to the id read. key is the raw bytes between its quotes, value includes its
// quotes when it is a string, and encoded says jsonString found an escape or a character encoding/json would rewrite.
// seen tracks whether an id key was observed before; current is the id result so far. It returns the next result.
func Observe(key, value []byte, encoded bool, seen *bool, current []byte) []byte {
	if IsNotDecodable(current) {
		return current
	}
	ambiguous := encoded
	for _, c := range key {
		if c < 0x20 || c > 0x7e {
			ambiguous = true
			break
		}
	}
	if !bytes.EqualFold(key, []byte("id")) {
		if ambiguous {
			return unknown
		}
		return current
	}
	if *seen || string(key) != "id" {
		return unknown
	}
	*seen = true
	if ambiguous || IsUnknown(current) || len(value) == 0 {
		return unknown
	}
	switch value[0] {
	case '"':
		raw := value[1 : len(value)-1]
		for _, c := range raw {
			if c < 0x20 || c > 0x7e || c == '\\' {
				return unknown
			}
		}
		return raw
	case 'n':
		return nil
	default:
		return notDecodable
	}
}

// IsUnknown reports whether encoding/json must decode the whole answer to settle this item's id.
func IsUnknown(id []byte) bool { return bytes.Equal(id, unknown) }

// IsNotDecodable reports whether this item makes decoding the list into []struct fail, so no owner ids are read.
func IsNotDecodable(id []byte) bool { return bytes.Equal(id, notDecodable) }
