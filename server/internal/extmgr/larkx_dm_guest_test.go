package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/larkxdm"
	"github.com/nwverse/persona/server/internal/rpc"
)

func larkxDMTestMessage(id, sender, trigger string) json.RawMessage {
	owner := false
	raw, _ := json.Marshal(map[string]any{
		"id": id, "text": "hello", "chat_id": "oc_dm", "chat_kind": "direct", "owner": owner,
		"guest": map[string]any{"version": 1, "sender_id": sender, "chat_id": "oc_dm", "trigger": trigger, "request_id": id},
	})
	return raw
}

func larkxDMTestWorld(t *testing.T, mode string) *channelWorld {
	t.Helper()
	w := newChannelWorld(t)
	w.h.guestDM = &larkxdm.Service{}
	reg := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	manifest := &extension.Manifest{ManifestVersion: extension.ManifestVersion, ID: "larkx", Name: "larkx", Version: "1.0.0",
		Engines: extension.Engines{ExtensionProtocol: extension.Protocol}, ActivationEvents: []string{extension.OnStartup},
		Configuration: json.RawMessage(`{"type":"object","properties":{
			"guest_dm_enabled":{"type":"boolean"},"guest_dm_mode":{"type":"string"},
			"guest_dm_allowed_senders":{"type":"array","items":{"type":"string"}}}}`)}
	if err := reg.AddBuiltin(manifest, t.TempDir(), true); err != nil {
		t.Fatal(err)
	}
	config, _ := json.Marshal(map[string]any{"guest_dm_enabled": true, "guest_dm_mode": mode,
		"guest_dm_allowed_senders": []string{"u_guest"}})
	if err := reg.SetConfig(context.Background(), "larkx", config, "test"); err != nil {
		t.Fatal(err)
	}
	w.h.extensions.reg = reg
	return w
}

func TestLarkxDMReceiveForwardsOnlyAdmittedGuest(t *testing.T) {
	w := larkxDMTestWorld(t, "shadow")
	raw := larkxDMTestMessage("om_1", "u_guest", "agent")
	handled, err := w.h.receiveLarkxDM(context.Background(), raw)
	if !handled || err != nil {
		t.Fatalf("receive handled=%v err=%v", handled, err)
	}
	got := w.a.got(assistantwire.MethodLarkxDMGuest)
	if len(got) != 1 {
		t.Fatalf("larkx.guest calls=%d", len(got))
	}
	var turn assistantwire.LarkxDMGuestTurn
	if err := json.Unmarshal(got[0], &turn); err != nil || turn.RequestID != "om_1" || turn.Mode != "shadow" {
		t.Fatalf("turn=%+v err=%v", turn, err)
	}
	if len(w.a.got(assistantwire.MethodChannelReceive)) != 0 {
		t.Fatal("visitor entered the owner channel receive path")
	}
	if _, err := w.h.receiveLarkxDM(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if _, err := w.h.receiveLarkxDM(context.Background(), larkxDMTestMessage("om_2", "u_stranger", "agent")); err != nil {
		t.Fatal(err)
	}
	if len(w.a.got(assistantwire.MethodLarkxDMGuest)) != 1 {
		t.Fatal("duplicate or stranger started another guest turn")
	}
}

// A busy assistant refusal is retried with the same id; the failed hand-over consumes no quota.
func TestLarkxDMGuestBusyIsRetriedNotDropped(t *testing.T) {
	w := larkxDMTestWorld(t, "auto")
	busy := true
	w.a.on(assistantwire.MethodLarkxDMGuest, func(json.RawMessage) (any, error) {
		if busy {
			return nil, &rpc.Error{Code: assistantwire.CodeGuestBusy, Message: "the previous question is still being answered"}
		}
		return map[string]any{}, nil
	})
	raw := larkxDMTestMessage("om_q", "u_guest", "mention")
	w.st.takeAudit()
	if _, err := w.h.receiveLarkxDM(context.Background(), raw); err == nil {
		t.Fatal("a busy refusal must fail so the extension retries")
	}
	var reasons []string
	for _, row := range w.st.takeAudit() {
		reasons = append(reasons, row.Action+":"+fmt.Sprint(row.Detail["reason"]))
	}
	if !slices.Contains(reasons, "larkx_dm_failed:guest_busy") {
		t.Fatalf("audit = %v, want larkx_dm_failed:guest_busy", reasons)
	}
	busy = false
	if _, err := w.h.receiveLarkxDM(context.Background(), raw); err != nil {
		t.Fatalf("retry of the same id: %v", err)
	}
	if n := len(w.a.got(assistantwire.MethodLarkxDMGuest)); n != 2 {
		t.Fatalf("assistant calls=%d, want the retry delivered", n)
	}
	if got := w.h.guestDM.(*larkxdm.Service).HourlyCount("u_guest/oc_dm"); got != 1 {
		t.Fatalf("hourly count=%d, want only the accepted attempt", got)
	}
	if _, err := w.h.receiveLarkxDM(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if n := len(w.a.got(assistantwire.MethodLarkxDMGuest)); n != 2 {
		t.Fatalf("accepted id handed over again: %d", n)
	}
}
