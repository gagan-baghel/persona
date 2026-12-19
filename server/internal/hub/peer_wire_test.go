package hub

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The peer-link calls keep the wire they had before they were typed (#18101).
func TestPeerHelloMethodKeepsLegacyWire(t *testing.T) {
	t.Run("with version", func(t *testing.T) {
		checkPeerWire(t, peerHelloMethod, "hello",
			peerHello{HubID: wireids.HubID("hub-test"), Name: "Test Hub", Version: "1.2.3", Epoch: 42},
			`{"hub_id":"hub-test","name":"Test Hub","version":"1.2.3","epoch":42}`)
	})
	t.Run("without version", func(t *testing.T) {
		checkPeerWire(t, peerHelloMethod, "hello",
			peerHello{HubID: wireids.HubID("hub-test"), Name: "Test Hub"},
			`{"hub_id":"hub-test","name":"Test Hub","epoch":0}`)
	})
}

func TestPeerUnpairMethodKeepsLegacyWire(t *testing.T) {
	checkPeerWire(t, peerUnpairMethod, "unpair", buswire.None{}, `{}`)
}

func TestPeerStreamOpenMethodKeepsLegacyWire(t *testing.T) {
	meshEqual(t, "stream method", peerStreamMethod.Name, "stream.open")
	checkPeerJSON(t, peerStreamOpen{ID: "d3_0a1b2c3d"}, `{"id":"d3_0a1b2c3d"}`)
	decoded := meshDecode[peerStreamOpen](t, []byte(`{"id":"a1_ffff","future":true}`))
	meshEqual(t, "future stream field", decoded.ID, "a1_ffff")
}

func TestPeerRelayMethodKeepsLegacyWire(t *testing.T) {
	meshEqual(t, "relay method", peerRelayMethod.Name, "relay")
	req := meshRelayReq{To: "hub-b", From: "hub-a", TTL: 8, Method: "creds.import", Params: json.RawMessage(`{"tokens":[]}`)}
	checkPeerJSON(t, req, `{"to":"hub-b","from":"hub-a","ttl":8,"method":"creds.import","params":{"tokens":[]}}`)
	checkPeerJSON(t, meshRelayReq{To: "hub-b", From: "hub-a", TTL: 1, Method: "creds.revoked"},
		`{"to":"hub-b","from":"hub-a","ttl":1,"method":"creds.revoked"}`)
}

type peerCallerFunc func(context.Context, string, any, any) error

func (f peerCallerFunc) Call(ctx context.Context, method string, params, out any) error {
	return f(ctx, method, params, out)
}

// relayCall sends the relay request as before and decodes the relayed reply into the caller's destination; an empty
// reply leaves the destination as it was, as the untyped call did.
func TestRelayCallKeepsTheWireAndDecodesTheReply(t *testing.T) {
	for _, tc := range []struct{ reply, want string }{{`{"ok":true}`, `{"kept":1,"ok":true}`}, {``, `{"kept":1}`}} {
		c := peerCallerFunc(func(_ context.Context, method string, params, out any) error {
			meshEqual(t, "relay method", method, "relay")
			checkPeerJSON(t, params, `{"to":"hub-b","from":"hub-a","ttl":8,"method":"creds.revoked","params":{"id":"x"}}`)
			if tc.reply == "" { // the rpc peer decodes nothing for an empty result
				return nil
			}
			return json.Unmarshal([]byte(tc.reply), out)
		})
		out := map[string]any{"kept": 1}
		req := meshRelayReq{To: "hub-b", From: "hub-a", TTL: 8, Method: "creds.revoked", Params: json.RawMessage(`{"id":"x"}`)}
		meshNoError(t, relayCall(t.Context(), c, req, &out))
		checkPeerJSON(t, out, tc.want)
		if err := relayCall(t.Context(), c, req, nil); err != nil {
			t.Fatalf("nil destination: %v", err)
		}
	}
}

// Both directions use the same wire type for each of these methods.
func checkPeerWire[T comparable](t *testing.T, method buswire.Method[T, T], wantName string, value T, wantJSON string) {
	t.Helper()
	meshEqual(t, "peer method", method.Name, wantName)
	raw := checkPeerJSON(t, value, wantJSON)
	meshEqual(t, "round trip", meshDecode[T](t, raw), value)
}

func checkPeerJSON(t *testing.T, value any, want string) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	meshNoError(t, err)
	meshEqual(t, "wire JSON", string(raw), want)
	return raw
}
