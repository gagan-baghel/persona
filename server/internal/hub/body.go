package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// decodeJSONBody decodes the request's JSON body into v, reading at most limit bytes: a larger body stops the read
// with an *http.MaxBytesError (and the server closes the connection instead of draining the rest).
func decodeJSONBody(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
}

func isASCIIKey(k string) bool {
	for i := 0; i < len(k); i++ {
		if k[i] >= 0x80 {
			return false
		}
	}
	return true
}

// optionalObject accepts an empty body or a JSON object and writes any decoding error.
// Top-level keys are decoded sequentially so duplicate identical keys, case-folded collisions
// (e.g. "permission_mode" + "Permission_Mode"), and non-ASCII Unicode-folding keys (such as
// U+017F 'ſ' or U+212A 'K') are rejected with 400, and remaining ASCII keys are canonicalized
// to lowercase so downstream map lookups and struct unmarshaling always see the exact same keys.
func optionalObject(w http.ResponseWriter, r *http.Request, limit int64) (map[string]any, bool) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	tok, err := dec.Token()
	if errors.Is(err, io.EOF) {
		return map[string]any{}, true
	}
	if err != nil {
		writeBodyErr(w, err, err)
		return nil, false
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		writeErr(w, http.StatusBadRequest, errors.New("request body must be a JSON object"))
		return nil, false
	}
	p := map[string]any{}
	for dec.More() {
		ktok, err := dec.Token()
		if err != nil {
			writeBodyErr(w, err, err)
			return nil, false
		}
		key, ok := ktok.(string)
		if !ok {
			writeErr(w, http.StatusBadRequest, errors.New("request body must be a JSON object"))
			return nil, false
		}
		if !isASCIIKey(key) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("request field %q must be ASCII", key))
			return nil, false
		}
		lower := strings.ToLower(key)
		if _, dup := p[lower]; dup {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("duplicate request field %q", lower))
			return nil, false
		}
		var val any
		if err := dec.Decode(&val); err != nil {
			writeBodyErr(w, err, err)
			return nil, false
		}
		p[lower] = val
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		if err != nil {
			writeBodyErr(w, err, err)
		} else {
			writeErr(w, http.StatusBadRequest, errors.New("request body must be a JSON object"))
		}
		return nil, false
	}
	return p, true
}

// bodyTooLarge reports whether err is decodeJSONBody's over-the-limit error.
func bodyTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// writeBodyErr answers a body decodeJSONBody could not use: 413 (proto.CodeTooLarge) when err is over the limit,
// else 400 with bad (the caller's own message, or err itself).
func writeBodyErr(w http.ResponseWriter, err, bad error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeErrCode(w, http.StatusRequestEntityTooLarge, proto.CodeTooLarge,
			fmt.Errorf("request body is larger than %d bytes", tooLarge.Limit))
		return
	}
	writeErr(w, http.StatusBadRequest, bad)
}
