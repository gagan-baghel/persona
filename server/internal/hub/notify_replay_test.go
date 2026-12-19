package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestNotifyReplayUntilDeviceAck(t *testing.T) {
	const feature = "ws_notify_replay_v1"
	h := ringHub(t)
	connect := func(device string) *client { return ringConnect(t, h, device, "ws_notify", feature) }
	phone, other := connect("phone"), connect("other")
	legacy := ringConnect(t, h, "old", "ws_notify")
	send := func(title string) {
		payload := notifyPayload(notifyRequest{Title: title, Level: levelActive}, "", "")
		payload["id"] = "same-replacement-key"
		h.notifyWSFrom("", kindAlert, func(i18n.Lang) map[string]any { return payload }, nil, quietNone)
	}
	send("first")
	send("replacement")
	live := ringDecoded(t, ringSent(phone))
	old := ringDecoded(t, ringSent(legacy))
	if len(live) != 2 || len(old) != 2 || old[0]["delivery_id"] != nil || live[0]["event_seq"] != nil {
		t.Fatalf("unexpected live frames: modern %v, legacy %v", live, old)
	}
	first, _ := live[0]["delivery_id"].(string)
	second, _ := live[1]["delivery_id"].(string)
	if first == "" || second == "" || first == second || live[1]["id"] != live[0]["id"] {
		t.Fatalf("ordinary alerts need distinct delivery IDs even when replacing one alert: %v", live)
	}
	ack := func(c *client, id string) {
		msg, _ := json.Marshal(map[string]string{"type": "notify_ack", "delivery_id": id, "device_id": "phone"})
		h.onClientMessage(context.Background(), c, msg)
	}
	ack(other, first)
	ack(legacy, first)
	ringDisconnect(h, phone)
	phone = connect("phone")
	replayed := ringDecoded(t, ringSent(phone))
	if len(replayed) != 2 || replayed[0]["delivery_id"] != first || replayed[1]["delivery_id"] != second {
		t.Fatalf("reconnect lost admitted alerts: %v", replayed)
	}
	ack(phone, second)
	ack(phone, second)
	ringDisconnect(h, phone)
	phone = connect("phone")
	if got := ringDecoded(t, ringSent(phone)); len(got) != 1 || got[0]["delivery_id"] != first {
		t.Fatalf("out-of-order ACK lost another alert: %v", got)
	}
	ack(phone, first)
	ringDisconnect(h, phone)
	ringDisconnect(h, legacy)
	if got := ringSent(connect("phone")); len(got) != 0 {
		t.Fatalf("replayed an acknowledged alert: %q", got)
	}
	if got := ringSent(ringConnect(t, h, "old", "ws_notify")); len(got) != 0 {
		t.Fatalf("legacy admitted alerts were replayed: %q", got)
	}
	if !slices.Contains(proto.Features, feature) {
		t.Fatal("hub hello does not advertise notification replay")
	}
}

func TestNotifyReplayUsesCurrentPreferencesWhenRetainingOffline(t *testing.T) {
	h := ringHub(t)
	connect := func(device string) *client {
		return ringConnect(t, h, device, "ws_notify", proto.FeatureNotifyReplay)
	}
	live := connect("live")
	ringDisconnect(h, connect("away"))
	h.notifyWSFrom("manager", kindAlert, func(i18n.Lang) map[string]any {
		requireNoError(t, h.push.setPrefs("away", NotifyPrefs{MutedManagers: []string{"manager"}}))
		return notifyPayload(notifyRequest{Title: "notice"}, "", "")
	}, nil, quietNone)

	frames := ringDecoded(t, ringSent(live))
	if len(frames) != 1 {
		t.Fatalf("expected one live delivery, got %v", frames)
	}
	deliveryID, _ := frames[0]["delivery_id"].(string)
	if deliveryID == "" {
		t.Fatal("missing live delivery ID")
	}
	if got := ringSent(connect("away")); len(got) != 0 {
		t.Fatalf("muted offline device received %q", got)
	}
	ringDisconnect(h, live)
	replayed := ringDecoded(t, ringSent(connect("live")))
	if len(replayed) != 1 || replayed[0]["delivery_id"] != deliveryID {
		t.Fatalf("unacknowledged live delivery was not preserved: %v", replayed)
	}
}

func TestNotifyReplaySurvivesTwoFullQueues(t *testing.T) {
	h := ringHub(t)
	phone := ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)
	fill := func(c *client) {
		for len(c.out) < cap(c.out) {
			c.out <- []byte(`{"type":"pending"}`)
		}
	}
	fill(phone)
	ringAlert(h, "unique alert at capacity")
	if !phone.dropped.Load() {
		t.Fatal("live queue admitted an alert beyond capacity")
	}
	ringDisconnect(h, phone)
	phone = &client{device: "phone", out: make(chan []byte, 1)}
	ringHello(t, h, phone, "ws_notify", proto.FeatureNotifyReplay)
	if !phone.dropped.Load() || len(ringSent(phone)) != 0 {
		t.Fatal("replay should have been rejected behind the hello acknowledgment")
	}
	phone = ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)
	got := ringDecoded(t, ringSent(phone))
	if len(got) != 1 || got[0]["title"] != "unique alert at capacity" || got[0]["delivery_id"] == nil {
		t.Fatalf("second reconnect lost the alert: %v", got)
	}
}

func TestNotifyReplayPrefersCapableSocketOfSameDevice(t *testing.T) {
	h := ringHub(t)
	phone := ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)
	ringAlert(h, "already on capable socket")
	before := ringDecoded(t, ringSent(phone))
	old := ringConnect(t, h, "phone", "ws_notify")
	ringAlert(h, "overlapping sockets")
	live := ringDecoded(t, ringSent(phone))
	if len(before) != 1 || len(live) != 1 || live[0]["delivery_id"] == nil || len(ringSent(old)) != 0 {
		t.Fatalf("mixed sockets duplicated a delivery or lost its ID: %v, %v", before, live)
	}
	ringDisconnect(h, phone)
	ringDisconnect(h, old)
	got := ringDecoded(t, ringSent(ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)))
	if len(got) != 2 || got[0]["delivery_id"] != before[0]["delivery_id"] || got[1]["delivery_id"] != live[0]["delivery_id"] {
		t.Fatalf("legacy socket cleared a capable socket's receipts: %v", got)
	}
}

func TestNotifyReplaySkipsLostCapability(t *testing.T) {
	h := ringHub(t)
	ringDisconnect(h, ringConnect(t, h, "phone", "elicitation", "ws_notify", proto.FeatureNotifyReplay))
	payload := notifyPayload(notifyRequest{Title: "form", Level: levelActive}, "", "")
	h.notifyWSFrom("", "interaction", func(i18n.Lang) map[string]any { return payload }, nil, quietNone, "elicitation")
	if len(h.rings.devices["phone"].events) != 1 {
		t.Fatal("capable device did not retain its notification")
	}
	if got := ringSent(ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)); len(got) != 0 {
		t.Fatalf("delivered a form to an incapable socket: %q", got)
	}
}

func TestNotifyReplayPreservesUnackedCapabilityForOverlappingReplaySocket(t *testing.T) {
	h := ringHub(t)
	capable := ringConnect(t, h, "phone", "elicitation", "ws_notify", proto.FeatureNotifyReplay)
	payload := notifyPayload(notifyRequest{Title: "form", Level: levelActive}, "", "")
	h.notifyWSFrom("", "interaction", func(i18n.Lang) map[string]any { return payload }, nil, quietNone, "elicitation")
	live := ringDecoded(t, ringSent(capable))
	if len(live) != 1 || live[0]["delivery_id"] == nil {
		t.Fatalf("capable socket did not receive elicitation with delivery_id: %v", live)
	}
	incapable := ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)
	if got := ringSent(incapable); len(got) != 0 {
		t.Fatalf("incapable replay socket should not receive elicitation: %q", got)
	}
	ringDisconnect(h, capable)
	ringDisconnect(h, incapable)
	reconnected := ringConnect(t, h, "phone", "elicitation", "ws_notify", proto.FeatureNotifyReplay)
	got := ringDecoded(t, ringSent(reconnected))
	if len(got) != 1 || got[0]["delivery_id"] != live[0]["delivery_id"] {
		t.Fatalf("overlapping incapable replay socket dropped unacked elicitation: %v", got)
	}
}

func TestNotifyReplayPreservesRingWhenOverlappingSocketOmitsWSNotify(t *testing.T) {
	h := ringHub(t)
	capable := ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)
	ringAlert(h, "pending alert")
	live := ringDecoded(t, ringSent(capable))
	if len(live) != 1 || live[0]["delivery_id"] == nil {
		t.Fatalf("capable socket did not receive alert: %v", live)
	}
	aux := ringConnect(t, h, "phone", "app_ping")
	if got := ringSent(aux); len(got) != 0 {
		t.Fatalf("aux socket without ws_notify should not receive alert: %q", got)
	}
	ringDisconnect(h, capable)
	ringDisconnect(h, aux)
	reconnected := ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)
	got := ringDecoded(t, ringSent(reconnected))
	if len(got) != 1 || got[0]["delivery_id"] != live[0]["delivery_id"] {
		t.Fatalf("overlapping non-ws_notify socket wiped unacked ring: %v", got)
	}
}

func TestNotifyReplayEligibility(t *testing.T) {
	for _, mode := range []string{"muted", "push-route", "missing-capability", "unremembered", "unpaired"} {
		t.Run(mode, func(t *testing.T) {
			h := ringHub(t)
			device := "phone"
			if mode == "unpaired" {
				device = "pair_example"
			}
			phone := ringConnect(t, h, device, "ws_notify", proto.FeatureNotifyReplay)
			var required []string
			switch mode {
			case "muted":
				if err := h.push.setPrefs(device, NotifyPrefs{MutedManagers: []string{"manager"}}); err != nil {
					t.Fatal(err)
				}
			case "push-route":
				h.push.mu.Lock()
				h.push.devices["registration"] = Device{DeviceID: "registration", CredentialID: device, APNSToken: "token", RelayURL: "https://relay.example", RelayGrant: "grant", PushKey: "key"}
				h.push.mu.Unlock()
			case "missing-capability":
				required = []string{"elicitation"}
			case "unremembered":
				h.mu.Lock()
				delete(h.rings.devices, device)
				h.mu.Unlock()
			}
			payload := notifyPayload(notifyRequest{Title: mode, Level: levelActive}, "", "")
			h.notifyWSFrom("manager", kindAlert, func(i18n.Lang) map[string]any { return payload }, nil, quietNone, required...)
			got := ringDecoded(t, ringSent(phone))
			wantLive := mode == "push-route" || mode == "unremembered" || mode == "unpaired"
			if (len(got) == 1) != wantLive || len(got) > 0 && got[0]["delivery_id"] != nil {
				t.Fatalf("ineligible live delivery: %v", got)
			}
			ringDisconnect(h, phone)
			if got := ringSent(ringConnect(t, h, device, "ws_notify", proto.FeatureNotifyReplay)); len(got) != 0 {
				t.Fatalf("ineligible replay: %q", got)
			}
		})
	}
}

func TestNotifyReplayUpgradeDowngradeAndExpiry(t *testing.T) {
	h := ringHub(t)
	now := time.Now()
	h.rings.now = func() time.Time { return now }
	ringDisconnect(h, ringConnect(t, h, "phone", "ws_notify"))
	ringAlert(h, "offline before upgrade")
	phone := ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)
	upgraded := ringDecoded(t, ringSent(phone))
	if len(upgraded) != 1 || upgraded[0]["delivery_id"] == nil {
		t.Fatalf("upgraded replay: %v", upgraded)
	}
	ringDisconnect(h, phone)
	legacy := ringConnect(t, h, "phone", "ws_notify")
	downgraded := ringDecoded(t, ringSent(legacy))
	if len(downgraded) != 1 || downgraded[0]["delivery_id"] != nil || downgraded[0]["title"] != upgraded[0]["title"] {
		t.Fatalf("downgraded replay: %v", downgraded)
	}
	ringDisconnect(h, legacy)
	phone = ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)
	if len(ringSent(phone)) != 0 {
		t.Fatal("legacy acceptance did not release the event")
	}
	for index := range notifyRingMax + 1 {
		ringAlert(h, fmt.Sprint(index))
	}
	ringDisconnect(h, phone)
	phone = ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)
	got := ringDecoded(t, ringSent(phone))
	if len(got) != notifyRingMax || got[0]["title"] != "1" {
		t.Fatalf("unacknowledged ring exceeded its window: %v", got)
	}
	ringDisconnect(h, phone)
	now = now.Add(notifyRingMaxAge)
	if got := ringSent(ringConnect(t, h, "phone", "ws_notify", proto.FeatureNotifyReplay)); len(got) != 0 {
		t.Fatalf("replayed expired notifications: %q", got)
	}
}
