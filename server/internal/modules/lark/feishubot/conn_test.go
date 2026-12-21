package feishubot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/botcard"
)

// newTestConn returns a connection with a controllable clock and no network.
func newTestConn() (*Conn, *time.Time) {
	c := NewConn(nil, nil, nil)
	now := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	return c, &now
}

func partsLen(c *Conn) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.parts)
}

func assertPartialBytes(t *testing.T, c *Conn, want int) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	actual := 0
	for id, p := range c.parts {
		payload := 0
		for _, b := range p.bufs {
			if b != nil {
				payload += len(b)
			}
		}
		if p.bytes != payload {
			t.Fatalf("partial %q counts %d bytes, buffers hold %d", id, p.bytes, payload)
		}
		actual += len(id) + payload
	}
	if c.partialBytes != want || c.partialBytes != actual {
		t.Fatalf("partialBytes=%d, want %d and actual %d", c.partialBytes, want, actual)
	}
	if c.partialBytes < 0 || c.partialBytes > maxPartialTotalBytes || len(c.parts) > maxPartialMessages {
		t.Fatalf("partial budget broken: %d bytes in %d messages", c.partialBytes, len(c.parts))
	}
}

func TestCombineAssemblesPartsInTime(t *testing.T) {
	c, now := newTestConn()
	if got := c.combine(t.Context(), "m", 2, 0, []byte("a")); got != nil {
		t.Fatalf("the first part assembled a message early: %q", got)
	}
	*now = now.Add(time.Second)
	if got := c.combine(t.Context(), "m", 2, 1, []byte("b")); string(got) != "ab" {
		t.Fatalf("got %q, want ab", got)
	}
	if partsLen(c) != 0 {
		t.Fatal("a completed message stays in the parts map")
	}
}

// A slow link can deliver the parts more than partsLifetime apart; each arriving part proves the
// sender is still sending this message, so it must still assemble.
func TestCombineAssemblesPartsAfterSlowLinkGap(t *testing.T) {
	c, now := newTestConn()
	if got := c.combine(t.Context(), "m", 2, 0, []byte("a")); got != nil {
		t.Fatalf("first part = %q, want nil", got)
	}
	*now = now.Add(partsLifetime + time.Second)
	if got := c.combine(t.Context(), "m", 2, 1, []byte("b")); string(got) != "ab" {
		t.Fatalf("parts arriving %s apart assembled to %q, want ab", partsLifetime+time.Second, got)
	}
}

func TestCombineAssemblesOutOfOrderParts(t *testing.T) {
	c, _ := newTestConn()
	if got := c.combine(t.Context(), "m", 2, 1, []byte("b")); got != nil {
		t.Fatalf("second part = %q, want nil", got)
	}
	assertPartialBytes(t, c, len("m")+1)
	if got := c.combine(t.Context(), "m", 2, 0, []byte("a")); !bytes.Equal(got, []byte("ab")) {
		t.Fatalf("assembled %q, want ab", got)
	}
	assertPartialBytes(t, c, 0)
}

func TestCombineReplacementAccounting(t *testing.T) {
	c, now := newTestConn()
	c.combine(t.Context(), "m", 3, 0, []byte("old"))
	c.combine(t.Context(), "m", 3, 2, []byte("!"))
	assertPartialBytes(t, c, len("m")+4)
	c.mu.Lock()
	created := c.parts["m"].createdAt
	c.mu.Unlock()

	*now = now.Add(time.Second)
	c.combine(t.Context(), "m", 2, 0, []byte("xy"))
	assertPartialBytes(t, c, len("m")+2)
	c.mu.Lock()
	createdUnchanged := c.parts["m"].createdAt.Equal(created)
	c.mu.Unlock()
	if !createdUnchanged {
		t.Fatal("a changed sum reset the absolute-age clock")
	}
	c.combine(t.Context(), "m", 2, 0, []byte("z"))
	assertPartialBytes(t, c, len("m")+1)
	if got := c.combine(t.Context(), "m", 2, 1, []byte("tail")); string(got) != "ztail" {
		t.Fatalf("assembled %q, want ztail", got)
	}
	assertPartialBytes(t, c, 0)
}

func TestCombineDropsMessageOverCombinedLimit(t *testing.T) {
	c, _ := newTestConn()
	c.combine(t.Context(), "m", 2, 0, bytes.Repeat([]byte{'x'}, maxCombinedBytes))
	assertPartialBytes(t, c, len("m")+maxCombinedBytes)
	if got := c.combine(t.Context(), "m", 2, 1, []byte{'x'}); got != nil {
		t.Fatalf("over-limit message returned %d bytes", len(got))
	}
	if partsLen(c) != 0 {
		t.Fatal("an over-limit message retained a partial")
	}
	assertPartialBytes(t, c, 0)
}

func TestCombineAggregateByteBudget(t *testing.T) {
	c, now := newTestConn()
	c.combine(t.Context(), "a", 2, 0, bytes.Repeat([]byte{'a'}, maxCombinedBytes))
	secondLen := maxPartialTotalBytes - maxCombinedBytes - len("a") - len("b")
	c.combine(t.Context(), "b", 2, 0, bytes.Repeat([]byte{'b'}, secondLen))
	assertPartialBytes(t, c, maxPartialTotalBytes)
	if got := c.combine(t.Context(), "c", 2, 0, []byte("c")); got != nil {
		t.Fatalf("over-budget new message returned %q", got)
	}
	if partsLen(c) != 2 {
		t.Fatalf("over-budget admission changed message count to %d", partsLen(c))
	}
	assertPartialBytes(t, c, maxPartialTotalBytes)

	c.mu.Lock()
	lastAccepted := c.parts["b"].at
	c.mu.Unlock()
	*now = now.Add(time.Second)
	if got := c.combine(t.Context(), "b", 2, 0, bytes.Repeat([]byte{'z'}, secondLen+1)); got != nil {
		t.Fatalf("over-budget replacement returned %d bytes", len(got))
	}
	assertPartialBytes(t, c, maxPartialTotalBytes)
	c.mu.Lock()
	unchanged := c.parts["b"].at.Equal(lastAccepted) && len(c.parts["b"].bufs[0]) == secondLen
	c.mu.Unlock()
	if !unchanged {
		t.Fatal("a rejected replacement changed the cached part or refreshed its idle clock")
	}

	*now = lastAccepted.Add(partsLifetime + time.Nanosecond)
	c.sweepParts()
	assertPartialBytes(t, c, 0)
	c.combine(t.Context(), "c", 2, 0, []byte("c"))
	assertPartialBytes(t, c, len("c")+1)
}

func TestCombineConcurrentMessageBudget(t *testing.T) {
	c, _ := newTestConn()
	want := 0
	for i := range maxPartialMessages {
		id := fmt.Sprintf("m%d", i)
		c.combine(t.Context(), id, 2, 0, []byte{1})
		want += len(id) + 1
	}
	assertPartialBytes(t, c, want)
	if got := c.combine(t.Context(), "overflow", 2, 0, nil); got != nil {
		t.Fatalf("message past the key limit returned %q", got)
	}
	assertPartialBytes(t, c, want)
	c.combine(t.Context(), "m0", 2, 0, []byte{1, 2})
	assertPartialBytes(t, c, want+1)
}

func TestCombineAbsoluteAgeCannotBeRenewed(t *testing.T) {
	for _, useSweep := range []bool{false, true} {
		t.Run(fmt.Sprintf("sweep=%t", useSweep), func(t *testing.T) {
			c, now := newTestConn()
			created := *now
			c.combine(t.Context(), "m", 2, 0, []byte("a"))
			for elapsed := partsLifetime + time.Second; elapsed < maxPartialAge; elapsed += partsLifetime + time.Second {
				*now = created.Add(elapsed)
				if got := c.combine(t.Context(), "m", 2, 0, []byte("a")); got != nil {
					t.Fatalf("duplicate returned %q", got)
				}
				assertPartialBytes(t, c, len("m")+1)
			}
			*now = created.Add(maxPartialAge + time.Nanosecond)
			if useSweep {
				c.sweepParts()
			} else if got := c.combine(t.Context(), "m", 2, 1, []byte("b")); got != nil {
				t.Fatalf("message past its absolute age assembled %q", got)
			}
			if partsLen(c) != 0 {
				t.Fatal("an absolute-age partial remains cached")
			}
			assertPartialBytes(t, c, 0)
		})
	}
}

func TestCombineSlowLinkWithinAbsoluteAge(t *testing.T) {
	c, now := newTestConn()
	c.combine(t.Context(), "m", 2, 0, []byte("a"))
	*now = now.Add(maxPartialAge - time.Nanosecond)
	if got := c.combine(t.Context(), "m", 2, 1, []byte("b")); string(got) != "ab" {
		t.Fatalf("slow but valid message assembled %q, want ab", got)
	}
	assertPartialBytes(t, c, 0)
}

func TestCombineConcurrentAccounting(t *testing.T) {
	c, _ := newTestConn()
	const count = 16
	start := make(chan struct{})
	results := make(chan error, count)
	var wg sync.WaitGroup
	for i := range count {
		id := fmt.Sprintf("concurrent-%d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if got := c.combine(t.Context(), id, 2, 0, []byte("a")); got != nil {
				results <- fmt.Errorf("%s first part = %q", id, got)
				return
			}
			if got := c.combine(t.Context(), id, 2, 1, []byte("b")); string(got) != "ab" {
				results <- fmt.Errorf("%s assembled %q", id, got)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		t.Error(err)
	}
	if partsLen(c) != 0 {
		t.Fatalf("%d partials remain after every message completed", partsLen(c))
	}
	assertPartialBytes(t, c, 0)
}

// Parts of one message keep arriving just under the lifetime apart; an unrelated split frame must
// not sweep the message, because a part of it arrived recently.
func TestCombineKeepsPartialAliveWhilePartsKeepArriving(t *testing.T) {
	c, now := newTestConn()
	c.combine(t.Context(), "m", 3, 0, []byte("a"))
	*now = now.Add(8 * time.Second)
	c.combine(t.Context(), "m", 3, 1, []byte("b"))
	*now = now.Add(8 * time.Second)
	c.combine(t.Context(), "n", 2, 0, []byte("x")) // triggers the expiry sweep inside combine
	*now = now.Add(8 * time.Second)
	if got := c.combine(t.Context(), "m", 3, 2, []byte("c")); string(got) != "abc" {
		t.Fatalf("got %q, want abc", got)
	}
}

func TestCombineRejectsBadSeq(t *testing.T) {
	c, _ := newTestConn()
	if got := c.combine(t.Context(), "m", 2, -1, []byte("a")); got != nil {
		t.Fatalf("seq -1 returned %q", got)
	}
	if got := c.combine(t.Context(), "m", 2, 2, []byte("a")); got != nil {
		t.Fatalf("seq 2 returned %q", got)
	}
	if partsLen(c) != 0 {
		t.Fatalf("a bad seq left %d partial(s) behind", partsLen(c))
	}
	assertPartialBytes(t, c, 0)
}

func TestCombineRejectsInvalidSum(t *testing.T) {
	c, _ := newTestConn()
	for _, sum := range []int{-1, 0, 1, maxParts + 1} {
		if got := c.combine(t.Context(), "m", sum, 0, []byte("a")); got != nil {
			t.Fatalf("sum %d returned %q", sum, got)
		}
	}
	if partsLen(c) != 0 {
		t.Fatalf("invalid sums left %d partial(s)", partsLen(c))
	}
	assertPartialBytes(t, c, 0)
}

func TestCombineAndDataSplitFrameValidation(t *testing.T) {
	t.Run("empty message_id rejected", func(t *testing.T) {
		c, _ := newTestConn()
		if got := c.combine(t.Context(), "", 2, 0, []byte("a")); got != nil {
			t.Fatalf("empty id returned %q", got)
		}
		if partsLen(c) != 0 {
			t.Fatalf("empty id left %d partial(s)", partsLen(c))
		}
	})

	t.Run("excessive sum rejected", func(t *testing.T) {
		c, _ := newTestConn()
		if got := c.combine(t.Context(), "huge", 10000, 0, []byte("a")); got != nil {
			t.Fatalf("excessive sum returned %q", got)
		}
		if partsLen(c) != 0 {
			t.Fatalf("excessive sum left %d partial(s)", partsLen(c))
		}
	})

	t.Run("nil payload part still completes", func(t *testing.T) {
		c, _ := newTestConn()
		if got := c.combine(t.Context(), "m1", 2, 0, []byte("hello")); got != nil {
			t.Fatalf("first part returned %q", got)
		}
		if got := c.combine(t.Context(), "m1", 2, 1, nil); got == nil || string(got) != "hello" {
			t.Fatalf("got %#v, want []byte(\"hello\")", got)
		}
		if partsLen(c) != 0 {
			t.Fatalf("completed partial remained: %d", partsLen(c))
		}
	})

	t.Run("all-nil payload parts return non-nil empty slice", func(t *testing.T) {
		c, _ := newTestConn()
		if got := c.combine(t.Context(), "m2", 2, 0, nil); got != nil {
			t.Fatalf("first part returned %#v", got)
		}
		got := c.combine(t.Context(), "m2", 2, 1, nil)
		if got == nil || len(got) != 0 {
			t.Fatalf("got %#v, want non-nil empty slice", got)
		}
		if partsLen(c) != 0 {
			t.Fatalf("completed partial remained: %d", partsLen(c))
		}
	})

	t.Run("data rejects missing or invalid seq without corrupting part 0", func(t *testing.T) {
		var delivered []string
		c, _ := newTestConn()
		c.logf = t.Logf
		c.handler = func(_ context.Context, payload []byte) (any, error) {
			delivered = append(delivered, string(payload))
			return nil, nil
		}
		noopWrite := func(*Frame) error { return nil }

		// Valid part 0 arrives.
		c.data(t.Context(), &Frame{Method: frameData, Payload: []byte("good"),
			Headers: []Header{{Key: "type", Value: "event"}, {Key: "message_id", Value: "e1"}, {Key: "sum", Value: "2"}, {Key: "seq", Value: "0"}}}, noopWrite)
		// Malformed split frames with missing or non-numeric seq must be ignored, not overwrite seq 0.
		c.data(t.Context(), &Frame{Method: frameData, Payload: []byte("BAD1"),
			Headers: []Header{{Key: "type", Value: "event"}, {Key: "message_id", Value: "e1"}, {Key: "sum", Value: "2"}}}, noopWrite)
		c.data(t.Context(), &Frame{Method: frameData, Payload: []byte("BAD2"),
			Headers: []Header{{Key: "type", Value: "event"}, {Key: "message_id", Value: "e1"}, {Key: "sum", Value: "2"}, {Key: "seq", Value: "abc"}}}, noopWrite)
		// Valid part 1 arrives and assembles with the original part 0.
		c.data(t.Context(), &Frame{Method: frameData, Payload: []byte("-tail"),
			Headers: []Header{{Key: "type", Value: "event"}, {Key: "message_id", Value: "e1"}, {Key: "sum", Value: "2"}, {Key: "seq", Value: "1"}}}, noopWrite)

		if len(delivered) != 1 || delivered[0] != "good-tail" {
			t.Fatalf("delivered = %v, want [good-tail]", delivered)
		}
	})

	t.Run("data rejects malformed sum and unknown frame types", func(t *testing.T) {
		var delivered []string
		c, _ := newTestConn()
		c.logf = t.Logf
		c.handler = func(_ context.Context, payload []byte) (any, error) {
			delivered = append(delivered, string(payload))
			return nil, nil
		}
		noopWrite := func(*Frame) error { return nil }

		for _, sum := range []string{"abc", "0", "-1"} {
			c.data(t.Context(), &Frame{Method: frameData, Payload: []byte("bad"),
				Headers: []Header{{Key: "type", Value: "event"}, {Key: "message_id", Value: "m"}, {Key: "sum", Value: sum}, {Key: "seq", Value: "0"}}}, noopWrite)
		}
		c.data(t.Context(), &Frame{Method: frameData, Payload: []byte("ignored"),
			Headers: []Header{{Key: "type", Value: "other"}, {Key: "message_id", Value: "u1"}, {Key: "sum", Value: "2"}, {Key: "seq", Value: "0"}}}, noopWrite)

		if len(delivered) != 0 {
			t.Fatalf("unexpected deliveries: %v", delivered)
		}
		if partsLen(c) != 0 {
			t.Fatalf("malformed or unknown frames left %d partial(s)", partsLen(c))
		}
	})
}

// The rest of a split message never arrives: once it is older than partsLifetime the periodic
// sweep reclaims it (each frame can be up to 16 MiB).
func TestAbandonedPartialIsReapedAfterTheLifetime(t *testing.T) {
	c, now := newTestConn()
	c.combine(t.Context(), "m", 2, 0, []byte("first half that never gets a second"))
	*now = now.Add(partsLifetime)
	c.sweepParts()
	if partsLen(c) != 1 {
		t.Fatalf("a partial exactly at the lifetime was swept")
	}
	*now = now.Add(time.Second)
	c.sweepParts()
	if partsLen(c) != 0 {
		t.Fatalf("an expired abandoned partial is still held: %d partial(s)", partsLen(c))
	}
}

func TestSweepPartsKeepsFreshPartials(t *testing.T) {
	c, now := newTestConn()
	c.combine(t.Context(), "old", 2, 0, []byte("a"))
	*now = now.Add(partsLifetime / 2)
	c.combine(t.Context(), "recent", 2, 0, []byte("x"))
	*now = now.Add(partsLifetime/2 + time.Second) // old is 11s old, recent is 6s old
	c.sweepParts()
	c.mu.Lock()
	_, old := c.parts["old"]
	_, recent := c.parts["recent"]
	c.mu.Unlock()
	if old || !recent {
		t.Fatalf("sweep kept old=%v recent=%v, want old=false recent=true", old, recent)
	}
}

func TestEndpointRejectsOversizedResponse(t *testing.T) {
	body := &countingBody{r: strings.NewReader(`{"code":0,"data":{"URL":"wss://socket.example.com/ws"}}` + strings.Repeat(" ", controlResponseLimit))}
	client := New("cli_x", "secret", "https://feishu.example.com").WithHTTP(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: body, Request: req}, nil
	})})
	conn := NewConn(client, nil, nil)
	raw, cfg, official, err := conn.endpoint(context.Background())
	if err == nil || !strings.Contains(err.Error(), "endpoint") || raw != "" || cfg != nil || official {
		t.Fatalf("URL=%q config=%v official=%t err=%v, want a closed empty result", raw, cfg, official, err)
	}
	if body.n > controlResponseLimit+1 {
		t.Fatalf("read %d bytes, want at most %d", body.n, controlResponseLimit+1)
	}
}

func TestCardCallbackTransportProof(t *testing.T) {
	for _, tc := range []struct {
		name, domain string
		plainSocket  bool
		redirect     bool
		want         bool
	}{
		{name: "official Feishu", domain: DomainFeishu, want: true},
		{name: "official Lark", domain: DomainLark, want: true},
		{name: "custom TLS"},
		{name: "custom plaintext", plainSocket: true},
		{name: "official plaintext socket", domain: DomainFeishu, plainSocket: true},
		{name: "official endpoint redirected to custom TLS", domain: DomainFeishu, redirect: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			mux := http.NewServeMux()
			var socketURL string
			var customEndpoint string
			mux.HandleFunc("POST /callback/ws/endpoint", func(w http.ResponseWriter, r *http.Request) {
				if tc.redirect && r.Host == strings.TrimPrefix(tc.domain, "https://") {
					http.Redirect(w, r, customEndpoint+r.URL.Path, http.StatusTemporaryRedirect)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]string{"URL": socketURL}})
			})
			mux.HandleFunc("GET /socket", func(w http.ResponseWriter, r *http.Request) {
				ws, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer ws.CloseNow()
				frame := Frame{Service: 9, Method: frameData, Headers: []Header{{Key: "type", Value: "card"}}, Payload: []byte("{}")}
				if err := ws.Write(ctx, websocket.MessageBinary, frame.Marshal()); err != nil {
					t.Error(err)
					return
				}
				for ctx.Err() == nil {
					if _, _, err := ws.Read(ctx); err != nil {
						return
					}
				}
			})
			tlsServer := httptest.NewTLSServer(mux)
			defer tlsServer.Close()
			customEndpoint = tlsServer.URL
			domain := tc.domain
			if domain == "" {
				domain = tlsServer.URL
			}
			socketURL = "wss" + strings.TrimPrefix(tlsServer.URL, "https") + "/socket"
			if tc.plainSocket {
				plain := httptest.NewServer(mux)
				defer plain.Close()
				socketURL = "ws" + strings.TrimPrefix(plain.URL, "http") + "/socket"
				if tc.domain == "" {
					domain = plain.URL
				}
			}
			client := tlsServer.Client()
			transport := client.Transport.(*http.Transport)
			transport.Proxy = nil
			// Route the official endpoint to the local certificate without disabling TLS verification.
			transport.TLSClientConfig.ServerName = "127.0.0.1"
			transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				if address == strings.TrimPrefix(tc.domain, "https://")+":443" {
					address = tlsServer.Listener.Addr().String()
				}
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}
			got := make(chan bool, 1)
			conn := NewConn(New("cli_fixture", "secret", domain).WithHTTP(client), func(ctx context.Context, _ []byte) (any, error) {
				got <- botcard.FromOfficialConnection(ctx)
				return nil, nil
			}, t.Logf)
			old, stopOld := context.WithCancel(ctx)
			conn.combine(old, "card", 2, 0, []byte("old connection"))
			stopOld()
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = conn.once(ctx)
			}()
			defer func() { cancel(); <-done }()
			select {
			case verified := <-got:
				if verified != tc.want {
					t.Fatalf("transport proof = %v, want %v", verified, tc.want)
				}
				if partsLen(conn) != 0 || conn.combine(old, "card", 2, 0, []byte("late part")) != nil || partsLen(conn) != 0 {
					t.Fatal("a partial from the old connection reached the current one")
				}
				assertPartialBytes(t, conn, 0)
			case <-ctx.Done():
				t.Fatal("no callback reached the event handler")
			}
		})
	}
}

// End to end: the ping tick reaps a partial whose rest never arrives, without any new data frame.
func TestConnPingTickSweepsAbandonedParts(t *testing.T) {
	f := newFakeFeishu(t)
	conn := NewConn(New("cli_x", "secret", f.srv.URL),
		func(context.Context, []byte) (any, error) { return nil, nil }, t.Logf)
	var clockMu sync.Mutex
	base := time.Now()
	conn.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return base
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go conn.Run(ctx)
	ws := <-f.conns

	// One half of a split event; the other half is never sent.
	f.send(ws, &Frame{SeqID: 1, Service: 9, Method: frameData, Payload: []byte("first"),
		Headers: []Header{{Key: "type", Value: "event"}, {Key: "message_id", Value: "z"}, {Key: "sum", Value: "2"}, {Key: "seq", Value: "0"}}})
	waitFor(t, func() bool { return partsLen(conn) == 1 }, "the first part to be stored")

	// A ping tick that happens strictly AFTER the partial was stored spares it while the clock is
	// still frozen (not the immediate connect ping, which may race ahead of the data frame).
	pings := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.pings
	}
	pingsAtStore := pings()
	waitFor(t, func() bool { return pings() > pingsAtStore && partsLen(conn) == 1 },
		"a post-store ping to spare the fresh partial")

	// After the lifetime, a later ping tick reaps it even though no data frame arrived.
	clockMu.Lock()
	base = base.Add(partsLifetime + time.Second)
	clockMu.Unlock()
	waitFor(t, func() bool { return partsLen(conn) == 0 }, "the ping tick to reap the expired partial")
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
