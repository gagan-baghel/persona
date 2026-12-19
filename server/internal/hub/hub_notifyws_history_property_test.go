package hub

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/relayproto"
)

// HUB-NOTIFYWS-OFFLINE-RING (#10873) and HUB-NOTIFYWS-RECEIPT (#21545).
// Admission by any sibling prevents retention. Provider and socket outcomes
// can finish in either order and produce at most one failure receipt.
func TestHubNotifyWSHistoryAdmission(t *testing.T) {
	rng := rand.New(rand.NewPCG(10873, 21545))
	h := ringHub(t)
	for step := range 16 {
		sockets := make([]*client, 1+rng.IntN(4))
		live := false
		for i := range sockets {
			c := ringConnect(t, h, "phone", "ws_notify")
			sockets[i] = c
			if rng.IntN(3) == 0 || step == 0 {
				live = true
			} else {
				for range cap(c.out) {
					c.out <- []byte(`{}`)
				}
			}
		}
		payload := notifyPayload(notifyRequest{Title: strconv.Itoa(step), Level: levelActive}, "", "")
		reach := h.notifyWSFrom("", kindAlert, func(i18n.Lang) map[string]any { return payload }, nil, quietNone)
		kept := 0
		if !live {
			kept = 1
		}
		if reach.reachable != len(sockets) || reach.selected != len(sockets) || reach.kept != kept || reach.liveDelivered != live {
			t.Fatalf("step %d: %+v", step, reach)
		}
		for _, c := range sockets {
			ringDisconnect(h, c)
		}
		c := ringConnect(t, h, "phone", "ws_notify")
		if got := len(ringSent(c)); got != kept {
			t.Fatal(got, kept)
		}
		ringDisconnect(h, c)
		failures := 0
		tr := h.push.newDeliveryTracker(pushTrackMeta{pushID: "sample", notificationID: "notice", manager: "manager", waitLive: true, onZeroAccepted: func(string, assistantwire.PushDeliveryFailed) { failures++ }}, 2)
		if step%2 == 0 {
			tr.setLiveDelivered(live)
		}
		tr.record(pushRefused, nil)
		accepted := rng.IntN(2) == 0
		if accepted {
			tr.record(pushAccepted, nil)
		} else {
			tr.record(pushRefused, nil)
		}
		if step%2 != 0 {
			tr.setLiveDelivered(live)
		}
		h.push.sends.Wait()
		if (failures == 1) != (!accepted && !live) || failures > 1 {
			t.Fatal(step, failures, live, accepted)
		}
	}
}

// HUB-NOTIFYWS-SLOW-SUBSCRIBER (#3133, #2177). The cursor stops at the last
// in-flight write, regardless of the live queue capacity.
func TestHubNotifyWSHistoryCursorGap(t *testing.T) {
	for _, depth := range []int{1, 3, 8} {
		t.Run(strconv.Itoa(depth), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				h := &Hub{clients: map[*client]struct{}{}}
				c := &client{out: make(chan []byte, depth)}
				h.mu.Lock()
				h.clients[c] = struct{}{}
				h.mu.Unlock()
				w := &gatedSocket{gate: make(chan struct{})}
				go c.writeWS(ctx, w, func(heartbeatConfig) {})
				for range depth + 2 {
					h.broadcastRaw("notice", []byte(`{"type":"notice"}`))
					synctest.Wait()
				}
				close(w.gate)
				synctest.Wait()
				h.broadcastRaw("notice", []byte(`{"type":"notice"}`))
				synctest.Wait()
				if got := w.seqs(); !c.dropped.Load() || len(got) != 1 || got[0] != 1 {
					t.Fatal(got)
				}
			})
		})
	}
}

// HUB-NOTIFYWS-GRADING (#12578). Each independently keyed background alert
// stays in the held list and bypasses both the socket and provider.
func TestHubNotifyWSHistoryGrading(t *testing.T) {
	h, _ := gradingHub(t)
	h.clients = make(map[*client]struct{})
	if err := h.push.setPushGrading(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	attempts := gradingAttempts(h)
	c := &client{role: roleFull, out: make(chan []byte, 20), meta: clientMeta{features: map[string]bool{"ws_notify": true}}}
	addTestClient(h, c)
	for n := range 8 {
		id := fmt.Sprintf("subject-%d", n)
		if err := h.deliverPush(gradingNotification(assistantwire.LevelP2, id, id)); err != nil {
			t.Fatal(err)
		}
	}
	if *attempts != 0 || len(c.out) != 0 || len(h.push.heldPushesView("", 0)) != 8 {
		t.Fatal(*attempts, len(c.out))
	}
	for _, v := range []any{nil, 1, "", map[string]any{"alert": 1}} {
		raw, _ := json.Marshal(notifyMessage("notice", map[string]any{"aps": v}))
		if len(raw) == 0 {
			t.Fatal("malformed alert lost its envelope")
		}
	}
}

// HUB-NOTIFYWS-PUSH-REUSE (#4820). Vary idle gaps above the default HTTP idle
// timeout on the real transport under a virtual clock.
func TestHubNotifyWSHistoryProviderReuse(t *testing.T) {
	cert, roots := testCert(t)
	synctest.Test(t, func(t *testing.T) {
		l := newPipeListener()
		var opened atomic.Int32
		srv := &http.Server{Handler: http.HandlerFunc(okRelay), TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}}, ConnState: func(_ net.Conn, s http.ConnState) {
			if s == http.StateNew {
				opened.Add(1)
			}
		}}
		go srv.ServeTLS(l, "", "")
		p := newPusher(t.TempDir(), nil, t.Logf)
		tr := redirect(p.relay, l.dial, roots)
		defer srv.Close()
		defer tr.CloseIdleConnections()
		r := rand.New(rand.NewPCG(4820, 1))
		for range 6 {
			synctest.Sleep(time.Duration(91+r.IntN(900)) * time.Second)
			_, status, err := p.postRelayOnce(Device{RelayURL: "https://relay.example.com", RelayGrant: "fixture"}, relayproto.PushRequest{Type: "alert", Sealed: "x"})
			if status != 200 || err != nil || opened.Load() != 1 {
				t.Fatal(status, err, opened.Load())
			}
		}
	})
}

// HUB-NOTIFYWS-PUSH-START (#7655). Restart after the provider accepted a
// start but before the device answered. Every new instance sees the same hold.
func TestHubNotifyWSHistoryStartAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, sink, stop := localFleetLoop(t)
		stop()
		h.live.update("phone", func(v *db.LiveActivity) { v.PushToken = "" })
		for i := range 4 {
			la := newLiveActivities(h)
			la.load(t.Context())
			la.flush(FleetState{Phase: "working", Working: i + 1}, true, true)
			synctest.Wait()
			if got := sink.count("phone", "liveactivity", "start"); got != 1 {
				t.Fatalf("restart %d got %d starts", i, got)
			}
			synctest.Sleep(3 * time.Minute)
		}
	})
}

// HUB-NOTIFYWS-REGISTRATION-FENCE (#9613). Re-pair the same installation,
// then sign out stale credentials in different orders.
func TestHubNotifyWSHistoryRegistrationFence(t *testing.T) {
	h, _ := newPushRevokeTestHub(t)
	for i := range 8 {
		old, next := fmt.Sprint("credential-", i), fmt.Sprint("credential-", i+1)
		d := Device{DeviceID: "phone", APNSToken: "fixture", Credential: old, CredentialID: old, Kind: "phone"}
		if err := h.push.register(d); err != nil {
			t.Fatal(err)
		}
		d.Credential, d.CredentialID = next, next
		if err := h.push.register(d); err != nil {
			t.Fatal(err)
		}
		h.push.signedOut(old)
		got, ok := h.push.device("phone")
		if !ok || got.CredentialID != next {
			t.Fatalf("retiring %s removed %s", old, next)
		}
	}
}
