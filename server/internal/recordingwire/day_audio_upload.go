package recordingwire

import (
	"bytes"
	"encoding/json"
	"errors"
)

// ParseDayAudioUploadEnabled decodes the phone's settings mirror body: exactly one boolean field named enabled.
func ParseDayAudioUploadEnabled(raw []byte) (bool, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 1 || fields["enabled"] == nil {
		return false, errors.New("enabled must be the only field and a boolean")
	}
	value := bytes.TrimSpace(fields["enabled"])
	if bytes.Equal(value, []byte("true")) {
		return true, nil
	}
	if bytes.Equal(value, []byte("false")) {
		return false, nil
	}
	return false, errors.New("enabled must be true or false")
}
