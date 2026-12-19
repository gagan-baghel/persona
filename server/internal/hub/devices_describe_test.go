package hub

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// TestDevicesDescribe: devices.describe names those of the ids that are the owner's signed-in devices now (#21320):
// not a revoked or expired credential, a computer's Persona Link or a scoped one; a kind the hub does not name is
// other; more than 16 ids is refused.
func TestDevicesDescribe(t *testing.T) {
	h := newTestHub(t)
	past, later := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	h.store = &tokenStore{memStore: *newMemStore(), rev: map[string]bool{}, rows: map[string]db.DeviceToken{
		"h1": {ID: "dev_phone", Name: "iPhone", Kind: "phone", Role: roleFull},
		"h2": {ID: "dev_web", Name: "Browser", Kind: "web", Role: roleFull, ExpiresAt: &later},
		"h3": {ID: "dev_watch", Name: "Apple Watch", Kind: "watch", Role: roleAnswer},
		"h4": {ID: "dev_odd", Name: "Tablet", Kind: "tablet", Role: roleFull},
		"h5": {ID: "dev_gone", Name: "Old phone", Kind: "phone", Role: roleFull, RevokedAt: &past},
		"h6": {ID: "dev_late", Name: "Old browser", Kind: "web", Role: roleFull, ExpiresAt: &past},
		"h7": {ID: "dev_link", Name: "Studio's Persona Link", Kind: "link", Role: roleLink, MachineID: "studio"},
		"h8": {ID: "dev_script", Name: "Script", Kind: "other", Role: roleScoped},
		"h9": {ID: "dev_other", Name: "Not asked for", Kind: "phone", Role: roleFull},
	}}
	ids := `["dev_phone","dev_web","dev_watch","dev_odd","dev_gone","dev_late","dev_link","dev_script","dev_unknown"]`
	p := assistantwire.AppCall{AppID: assistantwire.AppDevices, Method: assistantwire.DevicesDescribeMethod, Params: json.RawMessage(`{"ids":` + ids + `}`)}
	raw, handled, err := h.assistantAppCall(context.Background(), assistantwire.AssistantID, p)
	if err != nil || !handled {
		t.Fatalf("describe: %v %v", handled, err)
	}
	var out assistantwire.DevicesDescribed
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]assistantwire.OwnerDevice{}
	for _, d := range out.Devices {
		got[string(d.ID)] = d
	}
	want := map[string]assistantwire.OwnerDevice{
		"dev_phone": {ID: "dev_phone", Name: "iPhone", Kind: assistantwire.OwnerDeviceKindPhone},
		"dev_web":   {ID: "dev_web", Name: "Browser", Kind: assistantwire.OwnerDeviceKindWeb},
		"dev_watch": {ID: "dev_watch", Name: "Apple Watch", Kind: assistantwire.OwnerDeviceKindWatch},
		"dev_odd":   {ID: "dev_odd", Name: "Tablet", Kind: assistantwire.OwnerDeviceKindOther},
	}
	if len(got) != len(want) {
		t.Fatalf("described %+v, want %+v", got, want)
	}
	for id, d := range want {
		if got[id] != d {
			t.Errorf("%s = %+v, want %+v", id, got[id], d)
		}
	}

	many := make([]string, devicesDescribeMost+1)
	for i := range many {
		many[i] = "dev_phone"
	}
	b, _ := json.Marshal(map[string]any{"ids": many})
	p.Params = b
	if _, handled, err := h.assistantAppCall(context.Background(), assistantwire.AssistantID, p); !handled || err == nil {
		t.Fatalf("%d ids: %v %v, want refused", len(many), handled, err)
	}
	p.Params = json.RawMessage(`{"ids":[]}`)
	if raw, _, err := h.assistantAppCall(context.Background(), assistantwire.AssistantID, p); err != nil || string(raw) != `{"devices":[]}` {
		t.Fatalf("no ids: %s %v", raw, err)
	}
}
