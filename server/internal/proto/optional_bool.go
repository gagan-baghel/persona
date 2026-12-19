package proto

import (
	"bytes"
	"errors"
)

// OptionalBool keeps unset distinct from an explicit false.
// Existing clients read and write null, false and true.
type OptionalBool uint8

const (
	BoolUnset OptionalBool = iota
	BoolFalse
	BoolTrue
)

func (c OptionalBool) MarshalJSON() ([]byte, error) {
	switch c {
	case BoolUnset:
		return []byte("null"), nil
	case BoolFalse:
		return []byte("false"), nil
	case BoolTrue:
		return []byte("true"), nil
	default:
		return nil, errors.New("invalid optional boolean")
	}
}

func (c *OptionalBool) UnmarshalJSON(data []byte) error {
	switch string(bytes.TrimSpace(data)) {
	case "null":
		*c = BoolUnset
	case "false":
		*c = BoolFalse
	case "true":
		*c = BoolTrue
	default:
		return errors.New("optional boolean must be a boolean or null")
	}
	return nil
}

func BoolOf(v bool) OptionalBool {
	if v {
		return BoolTrue
	}
	return BoolFalse
}
