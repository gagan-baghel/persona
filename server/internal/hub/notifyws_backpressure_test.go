package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestNotifyRequestDoesNotLosePushWhenWebSocketQueueIsFull(t *testing.T) {
	const title = "Example task result"
	h := ringHub(t)
	phone := ringConnect(t, h, "phone", "ws_notify")
	// Leave a device without a platform push route behind a full socket queue.
	for range cap(phone.out) {
		phone.out <- []byte(`{"type":"pending"}`)
	}
	req := assistantwire.NotifyRequest{Notification: assistantwire.Notification{
		ID: "ntf_example", Kind: assistantwire.NotifyPush, Title: title,
	}}
	call := func(method string, input any) []byte {
		t.Helper()
		raw, err := json.Marshal(input)
		requireNoError(t, err)
		response, err := busMethods[method](h, context.Background(), nil, raw)
		requireNoError(t, err)
		wire, err := json.Marshal(response)
		requireNoError(t, err)
		t.Logf("%s: %s", method, wire)
		return wire
	}
	call(assistantwire.MethodNotify, req)
	requireThat(t, phone.dropped.Load(), "fixture did not exercise rejection by the full WebSocket queue")
	for _, msg := range ringDecoded(t, ringSent(phone)) {
		requireThat(t, msg["type"] == "pending", "full queue unexpectedly admitted the frame: %v", msg)
	}
	ringDisconnect(h, phone)
	// Replay the same outbox ID after a lost acknowledgment.
	retry := assistantwire.Outbox{Items: []assistantwire.OutboxItem{{
		ID: req.Notification.ID, At: time.Now(), Notification: &req.Notification,
	}}}
	var handover assistantwire.OutboxResult
	requireNoError(t, json.Unmarshal(call(assistantwire.MethodOutbox, retry), &handover))
	if len(handover.Done) != 1 || handover.Done[0] != req.Notification.ID {
		t.Fatalf("same-ID handover not acknowledged: %v", handover.Done)
	}
	reconnected := ringConnect(t, h, "phone", "ws_notify")
	replayed := ringDecoded(t, ringSent(reconnected))
	checkThat(t, len(replayed) == 1 && replayed[0]["title"] == title, "want one result after reconnect, got %v", replayed)
}

// Any accepted live copy suppresses replay across overlapping sockets.
func TestNotifyBackpressureWithOverlappingSockets(t *testing.T) {
	for _, healthy := range []bool{false, true} {
		t.Run(fmt.Sprint("healthy=", healthy), func(t *testing.T) {
			h := ringHub(t)
			sockets := []*client{ringConnect(t, h, "phone", "ws_notify"), ringConnect(t, h, "phone", "ws_notify")}
			for i, c := range sockets {
				if healthy && i == 1 {
					continue
				}
				for range cap(c.out) {
					c.out <- []byte(`{"type":"pending"}`)
				}
			}
			payload := notifyPayload(notifyRequest{Title: "result", Level: levelActive}, "", "")
			reach := h.notifyWSFrom("", kindAlert, func(i18n.Lang) map[string]any { return payload }, nil, quietNone)
			wantKept := 1
			if healthy {
				wantKept = 0
			}
			requireThat(t, reach.selected == 2 && reach.reachable == 2 && reach.kept == wantKept, "reach = %+v, want selected=2 reachable=2 kept=%d", reach, wantKept)
			for i, c := range sockets {
				messages := ringDecoded(t, ringSent(c))
				if healthy && i == 1 {
					requireThat(t, len(messages) == 1 && messages[0]["title"] == "result", "healthy socket: %v", messages)
				}
				ringDisconnect(h, c)
			}
			reconnected := ringConnect(t, h, "phone", "ws_notify")
			requireEqual(t, len(ringDecoded(t, ringSent(reconnected))), wantKept, "replayed")
			ringHello(t, h, reconnected, "ws_notify")
			requireEqual(t, len(ringSent(reconnected)), 0, "replayed twice")
		})
	}
}

func TestNotifyBackpressurePreservesReplayEligibility(t *testing.T) {
	for _, mode := range []string{"muted", "push-route", "missing-capability", "unremembered"} {
		t.Run(mode, func(t *testing.T) {
			h := ringHub(t)
			c := ringConnect(t, h, "phone", "ws_notify")
			for range cap(c.out) {
				c.out <- []byte(`{"type":"pending"}`)
			}
			var required []string
			switch mode {
			case "muted":
				requireNoError(t, h.push.setPrefs("phone", NotifyPrefs{MutedManagers: []string{"manager"}}))
			case "push-route":
				h.push.mu.Lock()
				h.push.devices["registration"] = Device{DeviceID: "registration", CredentialID: "phone", APNSToken: "token", RelayURL: "https://relay.example", RelayGrant: "grant", PushKey: "key"}
				h.push.mu.Unlock()
			case "missing-capability":
				required = []string{"elicitation"}
			case "unremembered":
				h.mu.Lock()
				delete(h.rings.devices, "phone")
				h.mu.Unlock()
			}
			payload := notifyPayload(notifyRequest{Title: "result", Level: levelActive}, "", "")
			reach := h.notifyWSFrom("manager", kindAlert, func(i18n.Lang) map[string]any { return payload }, nil, quietNone, required...)
			requireThat(t, reach.kept == 0, "ineligible device kept event: %+v", reach)
			ringDisconnect(h, c)
			requireEqual(t, len(ringSent(ringConnect(t, h, "phone", "ws_notify"))), 0, "ineligible replay")
		})
	}
}

func TestNotifyRetiredSubscriptionCannotEnterDeliveryQueue(t *testing.T) {
	h := newTestHub(t)
	w := h.push.web
	requireNoError(t, w.subscribe(webSub{Device: "browser", Credential: "signed-out", Endpoint: "https://push.example/old"}))
	// The dispatch has selected this browser. Retire it while its payload is built.
	building, release := make(chan struct{}), make(chan struct{})
	done := make(chan wsReach, 1)
	go func() {
		done <- h.notifyWSFrom("", kindAlert, func(i18n.Lang) map[string]any {
			close(building)
			<-release
			return notifyPayload(notifyRequest{Title: "private alert"}, "", "")
		}, nil, quietNone)
	}()
	receiveWithin(t, building, time.Second, "browser selection")
	w.signedOut("signed-out")
	close(release)
	got := receiveWithin(t, done, time.Second, "notification admission")
	requireThat(t, got.selected == 0 && !got.liveDelivered, "retired subscription admitted: %+v", got)
}

func TestNotifyReadsPreferencesAtSelection(t *testing.T) {
	h := ringHub(t)
	live := ringConnect(t, h, "live", "ws_notify")
	away := ringConnect(t, h, "away", "ws_notify")
	ringDisconnect(h, away)
	reach := h.notifyWSFrom("manager", kindAlert, func(i18n.Lang) map[string]any {
		requireNoError(t, h.push.setPrefs("away", NotifyPrefs{MutedManagers: []string{"manager"}}))
		return notifyPayload(notifyRequest{Title: "notice"}, "", "")
	}, nil, quietNone)
	requireThat(t, reach.selected == 1 && len(live.out) == 1 && reach.kept == 0, "committed mute missed: %+v", reach)
}

func BenchmarkNotifyWithoutSocketRecipients(b *testing.B) {
	for _, n := range []int{0, 4096} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			p := &Pusher{devices: make(map[string]Device, n)}
			for i := range n {
				id := fmt.Sprint(i)
				p.devices[id] = Device{DeviceID: id}
			}
			h := &Hub{push: p}
			b.ReportAllocs()
			for b.Loop() {
				h.notifyWSFrom("", kindAlert, nil, nil, quietNone)
			}
		})
	}
}

func TestNotifyProviderAndSocketAgreeOnReplacementOrder(t *testing.T) {
	f := newFakePushService(t)
	h := webPushHub(t, f)
	b := f.browser(t, "/push/updates")
	subscribe(t, h, h.routes(), "browser", b, "")
	live := &client{role: roleFull, device: "desktop", out: make(chan []byte, 2), meta: clientMeta{Locale: "ja", features: map[string]bool{"ws_notify": true}}}
	addTestClient(h, live)
	building, release := make(chan struct{}), make(chan struct{})
	publish := func(title string) {
		h.notifyWSFrom("", kindAlert, func(l i18n.Lang) map[string]any {
			if title == "first" && l == i18n.En {
				close(building)
				<-release
			}
			return notifyPayload(notifyRequest{ID: "progress", Title: title}, "", "")
		}, nil, quietNone)
	}
	first, second := make(chan struct{}), make(chan struct{})
	go func() { defer close(first); publish("first") }()
	receiveWithin(t, building, time.Second, "first provider payload")
	id := make(chan string, 1)
	go func() { defer close(second); id <- goroutineID(); publish("second") }()
	caller := <-id
	waitFor(t, "second dispatch to reach the registry", func() bool {
		select {
		case <-second:
			return true
		default:
			return goroutineWaitsOnLockIn(caller, "notifyWSFrom")
		}
	})
	close(release)
	receiveWithin(t, first, time.Second, "first dispatch")
	receiveWithin(t, second, time.Second, "second dispatch")
	for _, want := range []string{"first", "second"} {
		requireEqual(t, queuedNotify(t, live, true)["title"], want, "live notice")
		requireEqual(t, webOpened(t, b, f.next(t))["title"], any(want), "provider notice")
	}
}
