package hub

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestRepoAdaptersDiscoveryRequiresOnlineNodeAnnouncement(t *testing.T) {
	for _, test := range []struct {
		name     string
		online   bool
		protocol int
		caps     []string
		want     bool
	}{
		{"old node", true, 0, []string{nodeproto.RepoAdapters}, false},
		{"ordinary node", true, nodeproto.Version, []string{nodeproto.ExternalLauncherInventory}, false},
		{"offline adapter node", false, nodeproto.Version, []string{nodeproto.RepoAdapters}, false},
		{"online adapter node", true, nodeproto.Version, []string{nodeproto.RepoAdapters}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newTestHub(t)
			m := newMachine(h, MachineConfig{ID: "example-node", Kind: "ssh"})
			m.online, m.info = test.online, proto.NodeInfo{Protocol: test.protocol, Capabilities: test.caps}
			h.machines, h.byID[m.cfg.ID] = append(h.machines, m), m
			raw, err := (assistantLink{h}).DeviceCall(t.Context(), assistantwire.DeviceCall{
				Device: assistantwire.DeviceAll, Method: assistantwire.DeviceDevicesList,
			})
			if err != nil {
				t.Fatal(err)
			}
			var listed struct{ Devices []assistantwire.Device }
			if err := json.Unmarshal(raw, &listed); err != nil {
				t.Fatal(err)
			}
			if len(listed.Devices) != 1 || listed.Devices[0].RepoAdapters != test.want ||
				bytes.Contains(raw, []byte(`"repo_adapters":`)) != test.want {
				t.Fatalf("devices.list did not reflect the node's capability and presence: %s", raw)
			}
		})
	}
}
