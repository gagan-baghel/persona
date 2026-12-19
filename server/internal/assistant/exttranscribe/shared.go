package exttranscribe

import (
	"bytes"
	"encoding/json"
)

// What the transcription used of the root package's small helpers, here so it does not reach back for it. It is a
// copy of the root's (named after it), which keeps its own.

// strictParams decodes a call's params into out, refusing a field out does not have (the root's conversations_rpc.go;
// its invalid_params error words it as invalidTranscription does).
func strictParams(method string, raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return invalidTranscription(method, "%s", err)
	}
	return nil
}
