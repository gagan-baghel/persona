package assistant

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// TestRelayedBodyReads: a relayed request's body reads as before (bytes.NewReader), and is read once decoded.
func TestRelayedBodyReads(t *testing.T) {
	body := []byte(`{"prompt":"a"} trailing`)
	seen := map[string]string{}
	for _, p := range []assistantwire.HTTPRequest{
		{Method: http.MethodPost, Path: "/read", Body: body},
		{Method: http.MethodPost, Path: "/copy", Body: body},
		{Method: http.MethodPost, Path: "/decode", Body: body},
		{Method: http.MethodPost, Path: "/empty"},
	} {
		_, err := serveHTTP(context.Background(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var b bytes.Buffer
			var err error
			switch r.URL.Path {
			case "/read":
				_, err = b.ReadFrom(struct{ io.Reader }{r.Body})
			case "/copy":
				_, err = io.Copy(&b, r.Body)
			case "/decode":
				var in struct{ Prompt string }
				err = decodeLargeBody(w, r, &in, 1<<20)
				b.WriteString(in.Prompt + " then ")
				_, _ = b.ReadFrom(r.Body)
			case "/empty":
				_, err = b.ReadFrom(r.Body)
				if r.Body != http.NoBody {
					err = fmt.Errorf("body %T", r.Body)
				}
			}
			seen[r.URL.Path] = fmt.Sprintf("%T %q %v %d", r.Body, b.String(), err, r.ContentLength)
		}), p, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{
		"/read":   `*reqbody.Relayed "{\"prompt\":\"a\"} trailing" <nil> 23`,
		"/copy":   `*reqbody.Relayed "{\"prompt\":\"a\"} trailing" <nil> 23`,
		"/decode": `*reqbody.Relayed "a then " <nil> 23`,
		"/empty":  `http.noBody "" <nil> 0`,
	}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("got %q\nwant %q", seen, want)
	}
}
