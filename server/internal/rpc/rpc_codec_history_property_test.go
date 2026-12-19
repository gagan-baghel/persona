package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
)

// Each historical row has its own replayable PCG stream. Traces 0 and 1
// exercise the boundary and its ordinary control before the random cases.
func history(t *testing.T, id string, seed uint64, check func(*testing.T, *rand.Rand, int)) {
	t.Helper()
	t.Run(id, func(t *testing.T) { historyTraces(t, seed, check) })
}

func historyClock(t *testing.T, id string, seed uint64, check func(*testing.T, *rand.Rand, int)) {
	t.Helper()
	t.Run(id, func(t *testing.T) { synctest.Test(t, func(t *testing.T) { historyTraces(t, seed, check) }) })
}

func historyTraces(t *testing.T, seed uint64, check func(*testing.T, *rand.Rand, int)) {
	r := rand.New(rand.NewPCG(seed, 0x4e45542d41554431))
	trace := 0
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("seed %#x, trace %d", seed, trace)
		}
	})
	for trace = 0; trace < 128; trace++ {
		check(t, r, trace)
	}
}

func TestCodecHistory(t *testing.T) {
	history(t, "RPC-BOUNDED-REPLY", 0x7ba3349a8fdf955a, func(t *testing.T, r *rand.Rand, i int) { // #17886
		var wire bytes.Buffer
		p := New("h", &wire)
		body := strings.Repeat("x", 128+r.IntN(256))
		raw, _ := Marshal(body)
		id := MessageID(fmt.Sprint(i + 1))
		line, _ := encodeLine(message{ID: id, Result: raw})
		delta := []int{-1, 0, 1}[i%3]
		p.WriteLimit = len(line) + delta
		p.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { return body, nil }
		p.handle(context.Background(), message{ID: id, Method: "read"})
		var got message
		if wire.Len() > p.WriteLimit || json.Unmarshal(wire.Bytes(), &got) != nil || got.ID != id ||
			(delta < 0) != (got.Error != nil) || delta >= 0 && !bytes.Equal(line, wire.Bytes()) {
			t.Fatalf("budget %d, reply %s", p.WriteLimit, wire.Bytes())
		}
		wire.Reset()
		p.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { return true, nil }
		p.handle(context.Background(), message{ID: "next", Method: "ping"})
		if wire.String() != "{\"id\":\"next\",\"result\":true}\n" {
			t.Fatal(wire.String())
		}
	})
	history(t, "RPC-WRITE-BUDGET", 0xfa2cfe55a7ec8604, func(t *testing.T, r *rand.Rand, i int) { // #17886
		name := []string{"e", "<&", "say\"hi"}[i%3]
		raw := json.RawMessage(fmt.Sprintf(`{"n":%d,"s":"%s"}`, r.Uint32(), strings.Repeat("a", r.IntN(100))))
		line, err := oldNotify(name, raw)
		if err != nil {
			t.Fatal(err)
		}
		var wire bytes.Buffer
		p := New("h", &wire)
		p.WriteLimit = len(line) - 1
		if err = p.Notify("ping", nil); err != nil {
			t.Fatal(err)
		}
		before := wire.String()
		if err = p.Notify(name, raw); !errors.Is(err, ErrMessageTooLarge) || wire.String() != before {
			t.Fatalf("over budget %v, %q", err, wire.String())
		}
		p.WriteLimit++
		if err = p.Notify(name, raw); err != nil || wire.String() != before+string(line) {
			t.Fatalf("exact budget %v, %q", err, wire.Bytes())
		}
		if err = p.Notify("ping", nil); err != nil || !strings.HasSuffix(wire.String(), before) {
			t.Fatal(err)
		}
	})
	history(t, "RPC-ERROR-NULL", 0x6e12f45379aaa1f0, func(t *testing.T, r *rand.Rand, i int) { // #8580
		data := []string{"null", `{"why":1}`, `{}`}[i%3]
		wire := fmt.Appendf(nil, `{"id":"%d","error":{"message":"busy","code":"refused","data":%s}}`, r.Uint32(), data)
		var m message
		if err := new(envelopeDecoder).decodeEnvelope(wire, i%2 == 0, false, &m); err != nil {
			t.Fatal(err)
		}
		clear(wire)
		var e *Error
		if !errors.As(decodeReply(m, nil), &e) || e.Message != "busy" {
			t.Fatal(m.Error)
		}
		if code, raw := e.WireError(); code != "refused" || string(raw) != data {
			t.Fatal(code, string(raw))
		}
	})
	history(t, "RPC-READ-BUDGET", 0x943f56f910291e47, func(t *testing.T, r *rand.Rand, i int) { // #12455
		raw := json.RawMessage(`"` + strings.Repeat("a", 32+r.IntN(160)) + `"`)
		line, _ := oldNotify("snapshot", raw)
		next, _ := oldNotify("after", nil)
		for _, limit := range []int{len(line) - 1, len(line), len(line) + 1} {
			p := New("h", io.Discard)
			p.ReadLimit = limit
			if i%2 != 0 {
				p.Limits.FrameBytes = limit
				p.ReadLimit = 2 * limit
			}
			var events []string
			p.OnEvent = func(name string, _ json.RawMessage) { events = append(events, name) }
			err := p.Serve(context.Background(), readsOf{bytes.NewReader(append(bytes.Clone(line), next...)), 1 + r.IntN(len(line))})
			if limit < len(line) {
				if err != bufio.ErrTooLong || len(events) != 0 {
					t.Fatal(limit, events, err)
				}
			} else if err != io.EOF || strings.Join(events, ",") != "snapshot,after" {
				t.Fatal(limit, events, err)
			}
		}
	})
	history(t, "RPC-READER-RETENTION", 0xc5abae0703be9f56, func(t *testing.T, r *rand.Rand, i int) { // #2900, #3584
		first := 8 + r.IntN(20)
		large := first * (6 + r.IntN(7))
		lr := newLineReaderSize(readsOf{strings.NewReader(strings.Repeat("x", large) + "\ny\nz"), 1 + r.IntN(first)}, first, large+64)
		if !lr.Scan() || len(lr.Bytes()) != large || !lr.Scan() || string(lr.Bytes()) != "y" || !lr.Scan() || string(lr.Bytes()) != "z" || lr.Scan() || lr.Err() != nil {
			t.Fatal("line sequence")
		}
		if lr.grown || len(lr.buf) != first || lr.held != 0 || lr.parts != nil || lr.Bytes() != nil {
			t.Fatal("long-line storage still reachable")
		}
	})
	history(t, "RPC-POOL-TAIL", 0x0853609e9dd10202, func(t *testing.T, r *rand.Rand, i int) { // #8680, #8004
		if i == 0 {
			checkSpentTail(t, spentFirstLen+r.IntN(3)*(32<<10), spentSecondLen)
		}

		var data []byte
		first := 4 + r.IntN(8)
		piece := 4 * first
		var want [][]byte
		for _, n := range []int{2*piece + 1 + r.IntN(piece), 3, piece + 1 + r.IntN(piece-1), piece * 3} {
			line := bytes.Repeat([]byte{byte('a' + r.IntN(26))}, n)
			data = append(append(data, line...), '\n')
			want = append(want, line)
		}
		lr := newLineReaderSize(readsOf{bytes.NewReader(data), 1 + r.IntN(48)}, first, len(data))
		lr.piece = piece
		var held [][]byte
		for j, line := range want {
			if !lr.Scan() || !bytes.Equal(lr.Bytes(), line) {
				t.Fatal(j)
			}
			if j != 1 {
				if !lr.Owned() {
					t.Fatal("borrowed multipiece line")
				}
				held = append(held, lr.Bytes())
			}
		}
		if lr.Scan() || lr.Err() != nil || !bytes.Equal(held[0], want[0]) || !bytes.Equal(held[1], want[2]) || !bytes.Equal(held[2], want[3]) {
			t.Fatal("changed after reuse")
		}
	})
	history(t, "RPC-WIRE-OWNERSHIP", 0x0cebb9138f7b7a7e, func(t *testing.T, r *rand.Rand, i int) { // #4889, #3252
		body := strings.Repeat([]string{"<&>", "\\\"", "日本語", "\u2028"}[i%4], 64+r.IntN(100))
		raw, _ := Marshal(body)
		want, _ := oldNotify("forward", json.RawMessage(raw))
		wire := bytes.Clone(want)
		for range 2 {
			var m message
			if err := new(envelopeDecoder).decodeEnvelope(wire[:len(wire)-1], true, false, &m); err != nil || !bytes.Equal(m.Params, raw) || partOf(wire, m.Params) < 0 || cap(m.Params) != len(m.Params) {
				t.Fatalf("owned body: %v", err)
			}
			var next bytes.Buffer
			if err := New("h", &next).Notify(m.Event, json.RawMessage(m.Params)); err != nil || !bytes.Equal(next.Bytes(), want) {
				t.Fatal("forward changed encoding", err)
			}
			wire = next.Bytes()
		}
	})
}

func FuzzHistoryEnvelope(f *testing.F) {
	for _, s := range []string{`{"event":"x","params":{"n":123}}`, `{"id":"1","method":"m","params":[]}`, `{"id":"1","result":null}`, `{"event":"e","params":1,"event":""}`, `{"params":1,"ev\u0065nt":"y"}`, `{"id":"x","result":"a\"b"}`, `{"id":"1","result":{},"error":null}`, `{"event":"e","params":0,}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var want message
		e := json.Unmarshal(b, &want)
		for _, owned := range []bool{false, true} {
			var got message
			err := new(envelopeDecoder).decodeEnvelope(b, owned, false, &got)
			if (err == nil) != (e == nil) || e == nil && !reflect.DeepEqual(got, want) {
				t.Fatalf("owned %v, got %+v (%v), want %+v (%v)", owned, got, err, want, e)
			}
		}
		var wire bytes.Buffer
		err := New("h", &wire).Notify("event", json.RawMessage(b))
		line, ref := oldNotify("event", json.RawMessage(b))
		if fmt.Sprint(err) != fmt.Sprint(ref) || !bytes.Equal(wire.Bytes(), line) {
			t.Fatalf("raw got %q (%v), want %q (%v)", wire.Bytes(), err, line, ref)
		}
	})
}

func TestDecodedSmallFieldsStayIndependent(t *testing.T) {
	var decoder envelopeDecoder
	var kept []Marshaled
	for i := range 50 {
		line := []byte(`{"event":"e","params":"` + strings.Repeat(string(byte('a'+i%26)), 64) + `"}`)
		var m message
		if err := decoder.decodeEnvelope(line, false, false, &m); err != nil {
			t.Fatal(err)
		}
		if cap(m.Params) != len(m.Params) {
			t.Fatal("uncapped field")
		}
		m.Params[1] = byte(i)
		kept = append(kept, m.Params)
		clear(line)
	}
	for i, b := range kept {
		if b[1] != byte(i) || b[2] != byte('a'+i%26) {
			t.Fatal("neighbor changed a retained field", i)
		}
	}
}

type marshalDepth struct{}

func (marshalDepth) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Int(int64(enc.StackDepth())))
}

func TestStandaloneStreamingParams(t *testing.T) {
	for _, value := range []any{marshalDepth{}, struct{ Nested marshalDepth }{}} {
		raw, err := Marshal(value)
		requireOK(t, err)
		for _, name := range []string{"send", ""} {
			got, err := callWrote(name, value, 0)
			requireOK(t, err)
			want, err := callWrote(name, Marshaled(raw), 0)
			requireOK(t, err)
			requireEqual(t, string(got), string(want))
			var direct, preencoded bytes.Buffer
			requireOK(t, New("h", &direct).Notify(name, value))
			requireOK(t, New("h", &preencoded).Notify(name, Marshaled(raw)))
			requireEqual(t, direct.String(), preencoded.String())
		}
	}
}

func TestEmptyOperationDiagnostics(t *testing.T) {
	p := New("h", io.Discard)
	p.WriteLimit = 1
	var log rejectionLog
	p.OnWriteRejected = log.record
	requireErrorIs(t, p.Notify("", json.RawMessage("null")), ErrMessageTooLarge)
	requireErrorIs(t, p.Call(t.Context(), "", nil, nil), ErrMessageTooLarge)
	want := []writeRejectRecord{{"message", "", 16, 1}, {"reply", "h1", 26, 1}}
	require(t, reflect.DeepEqual(log.snapshot(), want), "wire operation labels: %v", log.snapshot())

	p = historyResumable()
	defer p.Close(nil)
	p.Lose(io.EOF)
	err := p.Resume(t.Context(), strings.NewReader("[]\n"), io.Discard)
	var decode *json.UnmarshalTypeError
	require(t, errors.As(err, &decode) && decode.Type.Name() == "message" && strings.Contains(err.Error(), "rpc.message"), "resume diagnostic: %v", err)
}
