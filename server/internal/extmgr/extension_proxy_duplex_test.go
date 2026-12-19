package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/testkit"
)

// A request with a body that the hub relays to an extension (a voice extension's /speak) gets the extension's whole
// answer even when the proxy's transport is slow to finish with the body. The transport reads a body up to its length
// and then once more to see it end; on a busy machine the extension's answer could come in between, and the relay
// stream's HTTP/1 server (relayServer) closed the body as the answer's first bytes went out. The second read failed, the
// transport dropped its connection to the extension and the phone heard the audio cut off. testkit.HoldBodyEnd makes
// that order certain: before the fix every request here failed.
func TestRelayedBodyOutlivesTheAnswer(t *testing.T) {
	h, _ := callerTestManager(t)
	h.routes() // the manager's routes on h.apiMux
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = h.relayServer()
	srv.Config.Handler = testkit.HoldBodyEnd(srv.Config.Handler)
	srv.Start()
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	const size = 640 << 10 // more than one flush, as /speak's audio
	for i := range 3 {
		url := fmt.Sprintf("%s/api/v1/extensions/callee/stream?n=%d", srv.URL, size)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"text":"Good morning"}`))
		req.Header = relayedFromPhone(ctx, url).Header
		req.Header.Set("Content-Type", "application/json")
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || err != nil || !bytes.Equal(b, relayBody(size)) {
			t.Fatalf("request %d: %d, %d of %d bytes, %v", i, res.StatusCode, len(b), size, err)
		}
	}
}

// A messaging send is answered from a buffer (messagingAnswer checks the receipt against its schema first): nothing
// reaches the relay stream until the proxy is done, so the body may close then without cutting anything off, and the
// full duplex serveExtensionHTTP asks for finds no connection under the buffer (it is not needed there). The same order
// TestRelayedBodyOutlivesTheAnswer makes certain must still give the whole receipt.
func TestRelayedMessagingSendOutlivesTheAnswer(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	code, pv := call(t, mux, "POST", "/api/v1/plugins/-/preview", master, `{"source": "dir:`+messagingPackage(t)+`"}`)
	if code != 200 {
		t.Fatalf("preview: %d %v", code, pv)
	}
	if code, out := call(t, mux, "POST", "/api/v1/plugins/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	waitLong(t, "the extension up", func() bool {
		hp := h.extensions.get("example-chat")
		return hp != nil && hp.proc != nil && hp.proc.Ready()
	})
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = h.relayServer()
	srv.Config.Handler = testkit.HoldBodyEnd(srv.Config.Handler)
	srv.Start()
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	url := srv.URL + "/api/v1/messaging/examplechat/conversations/good/messages"
	for i := range 3 {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url,
			strings.NewReader(`{"client_id": "0b6d3c1e-7f2a-4a55-9d8e-2c1a4f5b6e7d", "text": "hi"}`))
		req.Header = relayedFromPhone(ctx, url).Header
		req.Header.Set("Content-Type", "application/json")
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		var receipt map[string]any
		err = json.NewDecoder(res.Body).Decode(&receipt)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || err != nil || receipt["message_id"] != fmt.Sprintf("s%d", i+1) {
			t.Fatalf("send %d: %d %v %v", i, res.StatusCode, receipt, err)
		}
	}
}
