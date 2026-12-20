// Package reqbody decodes the JSON bodies of the assistant's HTTP routes: within a size limit, as encoding/json's
// Decoder does, and, for a body the hub relayed (already in memory), where it is instead of through another copy. It
// holds no state; the assistant's root package serves the routes and calls it (docs/server/architecture.md "The
// assistant root package"), and the recording module calls it directly for its large uploads.
//
//persona:layer library
package reqbody

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/proto"
)

// Decode decodes the request's JSON body into v, reading at most limit bytes: a larger body stops the read with an
// *http.MaxBytesError (as the hub's decodeJSONBody).
func Decode(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
}

// DecodeLarge is Decode for the routes that take bodies of megabytes (a new conversation's attachments, a
// recording's transcript), with the same results and errors. A relayed body (serveHTTP) is in memory already: it is
// decoded where it is, as encoding/json's Decoder decodes it (jsontext reads the first value, json/v2 unmarshals it
// with encoding/json's options), where the Decoder reads it again through buffers it grows (89.5 MB for a 22.4 MB
// upload; it hides a *bytes.Buffer from jsontext, so that does not help). Any error, a body over limit, one that was
// read already, or v not pointing to a zero value: Decode, over the same bytes, says what it says.
func DecodeLarge(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	if b, ok := r.Body.(*Relayed); ok && b.r.Len() == len(b.b) && int64(len(b.b)) <= limit && zeroAt(v) {
		if err := decodeInPlace(b.b, v); err == nil {
			_, _ = b.r.Seek(0, io.SeekEnd) // read, as by the Decoder
			return nil
		}
		reflect.ValueOf(v).Elem().SetZero() // as before the try
	}
	return Decode(w, r, v, limit)
}

// decodeInPlace is encoding/json's Decoder.Decode of b's first value into v, reading b where it is.
// A buffered decoder borrows the original slice; decoding the first value directly avoids a second copy of the whole object.
func decodeInPlace(b []byte, v any) error {
	dec := jsontext.NewDecoder(bytes.NewBuffer(b), json.DefaultOptionsV1())
	return jsonv2.UnmarshalDecode(dec, v, json.DefaultOptionsV1())
}

// zeroAt: v is a non-nil pointer to a zero value (what a failed try puts back).
func zeroAt(v any) bool {
	p := reflect.ValueOf(v)
	return p.Kind() == reflect.Pointer && !p.IsNil() && p.Elem().IsZero()
}

// Relayed is the body of a request the hub relayed (serveHTTP), read as io.NopCloser(bytes.NewReader(b)) reads
// it; DecodeLarge finds its bytes in b.
type Relayed struct {
	r *bytes.Reader
	b []byte
}

func NewRelayed(b []byte) *Relayed { return &Relayed{r: bytes.NewReader(b), b: b} }

func (b *Relayed) Read(p []byte) (int, error)         { return b.r.Read(p) }
func (b *Relayed) WriteTo(w io.Writer) (int64, error) { return b.r.WriteTo(w) }
func (b *Relayed) Close() error                       { return nil }

// WriteErr answers a body Decode could not use: 413 (proto.CodeTooLarge) when err is over the limit, else 400
// with bad (the caller's own message, or err itself).
func WriteErr(w http.ResponseWriter, err, bad error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		apierr.WriteCode(w, http.StatusRequestEntityTooLarge, proto.CodeTooLarge, fmt.Errorf("request body is larger than %d bytes", tooLarge.Limit))
		return
	}
	apierr.Write(w, http.StatusBadRequest, bad)
}
