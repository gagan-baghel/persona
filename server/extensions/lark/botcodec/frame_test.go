package botcodec

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"testing"
)

// A callback fragment encoded by the original bot. An explicitly empty
// payload has a length field, unlike a ping with no payload.
func TestFrameBytes(t *testing.T) {
	const wire = "088001102a18ffffffffffffffffff0120012a0c0a04747970651204636172642a080a0373756d1201322a080a037365711201303204757466383a046a736f6e42004a057472616365"
	want := &Frame{SeqID: 128, LogID: 42, Service: -1, Method: FrameData,
		Headers:         []Header{{Key: "type", Value: "card"}, {Key: "sum", Value: "2"}, {Key: "seq", Value: "0"}},
		PayloadEncoding: "utf8", PayloadType: PayloadJSON, Payload: []byte{}, LogIDNew: "trace"}
	if got := hex.EncodeToString(want.Marshal()); got != wire {
		t.Fatalf("frame = %s, want %s", got, wire)
	}
	raw, err := hex.DecodeString(wire)
	if err != nil {
		t.Fatal(err)
	}
	f, err := UnmarshalFrame(raw)
	if err != nil || !reflect.DeepEqual(f, want) {
		t.Fatalf("decoded %+v, %v", f, err)
	}
	if n, ok := f.HeaderInt("seq"); !ok || n != 0 {
		t.Fatalf("seq = %d, %v", n, ok)
	}
	if _, ok := f.HeaderInt("type"); ok {
		t.Fatal("non-numeric header parsed")
	}
}

func TestFrameForwardCompatibility(t *testing.T) {
	// SDK ping followed by an unknown varint and fixed-width field.
	ping, err := hex.DecodeString("08001000182a20002a0c0a0474797065120470696e6732003a004a00")
	if err != nil {
		t.Fatal(err)
	}
	f, err := UnmarshalFrame(append(ping, 0x50, 1, 0x5d, 1, 2, 3, 4))
	if err != nil || f.Payload != nil || !f.PayloadType.Valid() || !bytes.Equal(f.Marshal(), ping) {
		t.Fatalf("ping = %+v, %v", f, err)
	}
	f.PayloadType = "future"
	raw := f.Marshal()
	got, err := UnmarshalFrame(raw)
	if err != nil || got.PayloadType.Valid() || !bytes.Equal(got.Marshal(), raw) {
		t.Fatalf("future payload type = %+v, %v", got, err)
	}
}

func TestMalformedFrame(t *testing.T) {
	for _, raw := range [][]byte{{0x80}, {8, 0x80}, {0x2a, 2, 0x0a, 1}, {0x42, 3, 0}, {0x51, 1}, {0x5d, 1}, {0x07}} {
		if f, err := UnmarshalFrame(raw); f != nil || err != errFrame {
			t.Errorf("%x decoded as %+v, %v", raw, f, err)
		}
	}
}
