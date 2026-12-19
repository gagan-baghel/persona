package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestNotifyMarshaledIsTheSameLine(t *testing.T) {
	values := []any{
		map[string]any{"sessions": []map[string]any{{"title": `<b>fix</b> & "ship" \ it`, "text": "a b c \x00\x1f\x7f", "bad": "\xff\xfe \xe2\x82"}}},
		map[string]any{"sessions": nil}, map[string]any{"sessions": []int{}}, nil, "é", 12.5, []any{true, false, map[string]any{}},
	}
	for _, event := range []string{"sessions.changed", "", "a<b", "é", `q"`} {
		for _, v := range values {
			raw, err := json.Marshal(v)
			requireOK(t, err)
			var got bytes.Buffer
			err = New("t", &got).Notify(event, Marshaled(raw))
			want, werr := oldNotify(event, json.RawMessage(raw))
			if err != nil || werr != nil || !bytes.Equal(got.Bytes(), want) {
				t.Errorf("Notify(%q, %s):\n%q, %v\nwas %q, %v", event, raw, got.Bytes(), err, want, werr)
			}
		}
	}
	for _, raw := range []Marshaled{nil, {}} { // null, and an error
		var got bytes.Buffer
		err := New("t", &got).Notify("e", raw)
		want, werr := oldNotify("e", json.RawMessage(raw))
		if !bytes.Equal(got.Bytes(), want) || fmt.Sprint(err) != fmt.Sprint(werr) {
			t.Errorf("Notify of %#v wrote %q, %v; was %q, %v", raw, got.Bytes(), err, want, werr)
		}
	}
	if b, err := json.Marshal(map[string]any{"p": Marshaled(`{"a":1}`)}); err != nil || string(b) != `{"p":{"a":1}}` {
		t.Errorf("Marshaled inside a value: %s, %v", b, err)
	}
}

func TestNotifyMarshaledAllocatesTheLine(t *testing.T) {
	p, raw := New("t", io.Discard), marshaledList(260<<10)
	line := len(`{"event":"sessions","params":}`+"\n") + len(raw)
	per := testing.AllocsPerRun(20, func() { _ = p.Notify("sessions", raw) })
	check(t, per <= 2, "a Notify of %d bytes json.Marshal wrote allocated %.0f times, want at most twice", len(raw), per)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 20 {
		_ = p.Notify("sessions", raw)
	}
	runtime.ReadMemStats(&after)
	if per, most := float64(after.TotalAlloc-before.TotalAlloc)/20, 1.03*float64(line); per > most {
		t.Errorf("a Notify of a %d-byte line allocated %.0f bytes, want at most %.0f", line, per, most)
	}
}

// marshaledList is sessionList(size) as json.Marshal writes it (its HTML characters escaped).
func marshaledList(size int) Marshaled {
	b, err := json.Marshal(sessionList(size))
	if err != nil {
		panic(err)
	}
	return b
}

// BenchmarkNotifyMarshaled sends the session lists of BenchmarkNotifyRaw as json.Marshal wrote them, as a node sends
// sessions.changed.
func BenchmarkNotifyMarshaled(b *testing.B) {
	for _, size := range []int{39 << 10, 260 << 10} {
		b.Run(fmt.Sprintf("%dK", size>>10), func(b *testing.B) {
			p, raw := New("t", io.Discard), marshaledList(size)
			b.SetBytes(int64(len(raw)))
			b.ReportAllocs()
			for range b.N {
				if err := p.Notify("sessions", raw); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// oldCall is the line Call wrote before it took Appended params, and writes for a value still: params through the
// encoder, then the envelope and its newline.
func oldCall(id, method string, params any) ([]byte, error) {
	return legacyLine(legacyMessage{ID: id, Method: method}, params)
}

// The compatibility oracle uses the original two-pass encoder independently of the production fast paths.
func legacyLine(m legacyMessage, params any) ([]byte, error) {
	var body, line bytes.Buffer
	if err := plainEncoder(&body).Encode(params); err != nil {
		return nil, err
	}
	m.Params = bytes.TrimSuffix(body.Bytes(), []byte("\n"))
	if err := plainEncoder(&line).Encode(m); err != nil {
		return nil, err
	}
	return line.Bytes(), nil
}

// lineCatcher keeps what a peer writes and closes it then, so a Call returns without an answer.
type lineCatcher struct {
	p    *Peer
	line []byte
}

func (c *lineCatcher) Write(b []byte) (int, error) {
	c.line = append(c.line, b...)
	c.p.Close(io.EOF)
	return len(b), nil
}

// callWrote is the line one Call of method with params writes on a peer with the frame budget given, or Call's error.
func callWrote(method string, params any, budget int) ([]byte, error) {
	w := &lineCatcher{}
	w.p = New("t", w)
	w.p.Limits.FrameBytes = budget
	if err := w.p.Call(context.Background(), method, params, nil); !errors.Is(err, ErrDropped) {
		return w.line, err
	}
	return w.line, nil
}

// appended is raw as Appended params.
func appended(raw []byte) Appended {
	return Appended{Size: len(raw), Append: func(b []byte) []byte { return append(b, raw...) }}
}

func TestCallAppendedIsTheSameLine(t *testing.T) {
	values := []any{
		map[string]any{"header": map[string][]string{"X-A": {`<b>&</b>`, "  ", "\xff\xfe", "日本"}}, "body": []byte{0, 1, 2}},
		nil, "é", 12.5, []any{true, map[string]any{}},
	}
	for _, method := range []string{"http.request", "", "a<b", "é", `q"`} {
		for _, v := range values {
			raw, err := Marshal(v)
			requireOK(t, err)
			got, err := callWrote(method, appended(raw), 0)
			want, werr := oldCall("t1", method, v)
			value, verr := callWrote(method, v, 0) // and what Call writes for the value now
			check(t, err == nil && werr == nil && verr == nil && bytes.Equal(got, want) && bytes.Equal(got, value), "Call(%q, %s):\n%q, %v\nwas %q, %v\nas a value %q, %v", method, raw, got, err, want, werr, value, verr)
		}
	}
	got, err := callWrote("m", appended([]byte{}), 0)
	_, werr := oldCall("t1", "m", json.RawMessage{})
	check(t, len(got) == 0 && err != nil && fmt.Sprint(err) == fmt.Sprint(werr), "empty Appended params: wrote %q, %v; was %v", got, err, werr)
}

func TestCallAppendedFrameBudget(t *testing.T) {
	raw := []byte(`{"body":"` + strings.Repeat("QUJD", 64) + `"}`)
	line, err := oldCall("t1", "http.request", json.RawMessage(raw))
	requireOK(t, err)
	for _, budget := range []int{len(line), len(line) - 1} {
		ran := false
		a := appended(raw)
		add := a.Append
		a.Append = func(b []byte) []byte { ran = true; return add(b) }
		got, err := callWrote("http.request", a, budget)
		value, verr := callWrote("http.request", json.RawMessage(raw), budget)
		fits := budget == len(line)
		check(t, !(!bytes.Equal(got, value) || err != verr || (fits && (err != nil || !bytes.Equal(got, line))) ||
			(!fits && (err != errFrameBudget || len(got) != 0 || ran))), "budget %d for a %d-byte line: wrote %d bytes, %v (Append ran: %v); as a value %d bytes, %v", budget, len(line), len(got), err, ran, len(value), verr)
	}
}

// legacyMessage is the wire envelope before its ID and payload fields gained named types.
type legacyMessage struct {
	ID     string          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Event  string          `json:"event,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// The named envelope types keep both the decoded values and the encoded lines of the original wire shapes.
func TestMessageWireJSONCompatibility(t *testing.T) {
	t.Run("a cached prefix still needs a complete value", func(t *testing.T) {
		var d envelopeDecoder
		var full message
		requireOK(t, d.decodeEnvelope([]byte(`{"event":"tick","params":1}`), false, false, &full))
		for _, tail := range []string{"", "1", "}", "1]"} {
			var partial message
			require(t, d.decodeEnvelope(append(bytes.Clone(d.prefix), tail...), false, true, &partial) != nil, "accepted incomplete payload %q", tail)
		}
	})

	for _, line := range []string{
		`{"id":"h1","method":"m","params":{"html":"<b>&amp;</b>","n":1}}`,
		`{"id":"h2","result":[1,{"text":"  ","ok":true}]}`,
		`{"id":"h3","result":null}`,
		`{"event":"e","params":"raw"}`,
		`{"event":"e","params":[1,2,3]}`,
		`{"id":"h4","error":{"message":"no","code":"refused","data":{"why":[1,2]}}}`,
		`{"method":"m"}`,
	} {
		var old legacyMessage
		requireOK(t, json.Unmarshal([]byte(line), &old))
		var got message
		requireOK(t, json.Unmarshal([]byte(line), &got))
		decoded := legacyMessage{ID: string(got.ID), Method: got.Method, Event: got.Event, Params: json.RawMessage(got.Params), Result: json.RawMessage(got.Result), Error: got.Error}
		check(t, reflect.DeepEqual(decoded, old), "%s decoded differently: got %+v, want %+v", line, decoded, old)
		var want bytes.Buffer
		requireOK(t, plainEncoder(&want).Encode(old))
		encoded, err := encodeLine(got)
		require(t, err == nil, "message encode of %s: %v", line, err)
		if !bytes.Equal(encoded, want.Bytes()) {
			t.Errorf("%s encoded differently:\nnew: %s\nold: %s", line, encoded, want.Bytes())
		}
	}
}

func plainEncoder(w io.Writer) *json.Encoder {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc
}

// oldNotify is the line Notify wrote before it took encoded params as they are: params encoded, then the envelope,
// then the newline, each by an encoder that leaves HTML characters as they are.
func oldNotify(event string, params any) ([]byte, error) {
	return legacyLine(legacyMessage{Event: event}, params)
}

func TestNotifyRawIsTheSameLine(t *testing.T) {
	for _, params := range []any{
		json.RawMessage(`{"html":"<a href='x'>&amp;</a>","sep":"\u2028\u2029   "}`),
		json.RawMessage(" {\n\t\"a\" : [ 1 , 2.50 , \"\\u003c\" ] ,\r\n \"b\":{ } }\n"),
		json.RawMessage(`null`), json.RawMessage(`"é\u00e9"`), json.RawMessage(`12e3`),
		json.RawMessage(`{"a":`), json.RawMessage(`[1,2,]`), json.RawMessage("{\"bad\":\"\xff\"}"), json.RawMessage("  "),
		json.RawMessage(``), json.RawMessage(nil), map[string]any{"html": "<&>"},
	} {
		var got bytes.Buffer
		err := New("t", &got).Notify("e", params)
		want, werr := oldNotify("e", params)
		if fmt.Sprint(err) != fmt.Sprint(werr) || !bytes.Equal(got.Bytes(), want) {
			t.Errorf("Notify(%q):\n%q, %v\nwas %q, %v", params, got.Bytes(), err, want, werr)
		}
	}
}

func sessionList(size int) json.RawMessage {
	b := []byte(`{"sessions":[`)
	for i := 0; len(b) < size; i++ {
		b = fmt.Appendf(b, `{"id":"s%06d","title":"a <b>session</b> & more","cwd":"/home/u/work"},`, i)
	}
	return append(b[:len(b)-1], "]}"...)
}

// BenchmarkNotifyRaw sends a computer's session list (50 and 200 sessions' worth) as encoded params.
func BenchmarkNotifyRaw(b *testing.B) {
	for _, size := range []int{39 << 10, 260 << 10} {
		b.Run(fmt.Sprintf("%dK", size>>10), func(b *testing.B) {
			p, raw := New("t", io.Discard), sessionList(size)
			b.SetBytes(int64(len(raw)))
			b.ReportAllocs()
			for range b.N {
				if err := p.Notify("sessions", raw); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

const notifyRawAllocationLimit = 371566

func TestNotifyRawAllocates(t *testing.T) {
	p, raw := New("t", io.Discard), sessionList(260<<10)
	per := notifyAllocatedBytes(t, func() error { return p.Notify("sessions", raw) })
	// The line is 266,301 bytes (360,744 with its HTML characters escaped); it was 721,168.
	check(t, per <= notifyRawAllocationLimit || raceEnabled, "a Notify of %d encoded bytes allocated %d bytes, want at most %d", len(raw), per, notifyRawAllocationLimit)
}

// The same measurement and limit must still reject the historical double-encoding implementation.
func TestNotifyRawAllocationLimitRejectsDoubleEncoding(t *testing.T) {
	raw := sessionList(260 << 10)
	per := notifyAllocatedBytes(t, func() error {
		_, err := oldNotify("sessions", raw)
		return err
	})
	check(t, per > notifyRawAllocationLimit, "double encoding allocated %d bytes, want more than %d", per, notifyRawAllocationLimit)
}

// notifyAllocatedBytes measures the warmed steady state, like testing.AllocsPerRun: a single processor keeps
// json's warmed encoder in the same sync.Pool shard. Disabling GC alone does not prevent a switch to a cold shard.
func notifyAllocatedBytes(t *testing.T, send func() error) uint64 {
	t.Helper()
	const runs = 50
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	defer debug.SetGCPercent(debug.SetGCPercent(-1)) // no GC empties json's pool of encoder buffers
	requireOK(t, send())
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		requireOK(t, send())
	}
	runtime.ReadMemStats(&after)
	return (after.TotalAlloc - before.TotalAlloc) / runs
}

// raceEnabled: built with -race, whose sync.Pool drops buffers at random (race_test.go).
var raceEnabled bool
