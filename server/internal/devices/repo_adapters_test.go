package devices

import (
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestRepoAdaptersInManagerDeviceSummary(t *testing.T) {
	d := newTestDevices(t)
	m := newMachine(d, MachineConfig{ID: "example-node", Kind: "ssh"})
	d.addEntry(m)
	for _, test := range []struct {
		name   string
		online bool
		info   proto.NodeInfo
		want   bool
	}{
		{"before handshake", true, proto.NodeInfo{}, false},
		{"online adapter node", true, proto.NodeInfo{Protocol: nodeproto.Version, Capabilities: []string{nodeproto.RepoAdapters}}, true},
		{"retained handshake after disconnect", false, proto.NodeInfo{Protocol: nodeproto.Version, Capabilities: []string{nodeproto.RepoAdapters}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			m.mu.Lock()
			m.online, m.info = test.online, test.info
			m.mu.Unlock()
			list := d.List()
			if len(list) != 1 || list[0].RepoAdapters != test.want {
				t.Fatalf("manager device list: %+v", list)
			}
		})
	}
}
