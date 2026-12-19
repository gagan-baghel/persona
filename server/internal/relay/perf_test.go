package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func BenchmarkDecodePushBody(b *testing.B) {
	body := `{"type":"background","sealed":"` + sealed + `"}`
	w := httptest.NewRecorder()
	r := &http.Request{ContentLength: int64(len(body))}
	var input strings.Reader
	for b.Loop() {
		input.Reset(body)
		r.Body = io.NopCloser(&input)
		var req PushRequest
		if !decodeJSONBody(w, r, &req) {
			b.Fatal("valid body refused")
		}
	}
}

func BenchmarkAlertEnvelope(b *testing.B) {
	s := &Server{}
	req := PushRequest{Type: "alert", Sealed: sealed}
	for b.Loop() {
		if _, _, msg := s.envelope(grant{Topic: topic}, req); msg != "" {
			b.Fatal(msg)
		}
	}
}

// All requests are admitted. With one more identity than seats, each takes
// a refilled seat from a different key. Key formatting is outside the timing.
func BenchmarkLimiterRecycledKey(b *testing.B) {
	const seats = 256
	keys := make([]string, seats+1)
	for i := range keys {
		keys[i] = "device-" + strconv.Itoa(i)
	}
	l := newLimiter(60, 1)
	l.maxKeys = seats
	now := time.Unix(1000, 0)
	for _, key := range keys[:seats] {
		l.allowAt(key, now)
	}
	next := seats
	for b.Loop() {
		now = now.Add(l.refill + time.Nanosecond)
		if !l.allowAt(keys[next], now) {
			b.Fatal("refilled key refused")
		}
		next = (next + 1) % len(keys)
	}
}
