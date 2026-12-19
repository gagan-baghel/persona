package filetransfer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type fakePhysical struct {
	machines  map[string]devices.Summary
	transfers []devices.AgentTransfer
	onRun     func(devices.AgentTransfer) (devices.AgentTransferResult, error)
}

func (f *fakePhysical) Has(id string) bool { _, ok := f.machines[id]; return ok }
func (f *fakePhysical) Canonical(id string) string {
	return id
}
func (f *fakePhysical) Summary(id string) (devices.Summary, bool) {
	m, ok := f.machines[id]
	return m, ok
}
func (f *fakePhysical) List() []devices.Summary {
	out := make([]devices.Summary, 0, len(f.machines))
	for _, m := range f.machines {
		out = append(out, m)
	}
	return out
}
func (f *fakePhysical) AgentTransfer(_ context.Context, t devices.AgentTransfer) (devices.AgentTransferResult, error) {
	f.transfers = append(f.transfers, t)
	if f.onRun != nil {
		return f.onRun(t)
	}
	return devices.AgentTransferResult{Kind: proto.FilePackFile, Name: "a.txt", Source: t.Path, ResultPath: "/home/u/a.txt", Size: 12, SHA256: "ab"}, nil
}

func TestExecuteRefusalsAndList(t *testing.T) {
	phys := &fakePhysical{machines: map[string]devices.Summary{
		"mac":  {ID: "mac", Name: "Mac", Home: "/home/u", Online: true},
		"box":  {ID: "box", Name: "Box", Home: "/home/u", Online: true},
		"lab":  {ID: "lab", Name: "Lab", Home: "/home/u", Online: true},
		"old":  {ID: "old", Name: "Old", Home: "/home/u", Online: false},
		"pend": {ID: "pend", Name: "Pending", Home: "/home/u", Online: true},
	}}
	catalog := phys.List()
	trustErr := func(_ context.Context, id string) error {
		if id == "pend" {
			return errors.New("pending")
		}
		return nil
	}
	run := func(args string) (string, error) {
		return execute(context.Background(), call{
			Enabled: true, Physical: phys, Catalog: catalog, Here: "mac", Session: "agent-1",
			Args: json.RawMessage(args), TrustErr: trustErr,
		})
	}

	out, err := run(`{"direction":"list"}`)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, want := range []string{"You are on Mac.", "- box, Box, online, /home/u", "- lab, Lab, online, /home/u", "- old, Old, offline, /home/u"} {
		if !strings.Contains(out, want) {
			t.Errorf("list %q lacks %q", out, want)
		}
	}
	if strings.Contains(out, "pend") || strings.Contains(out, "- mac") {
		t.Errorf("list named self or unconfirmed: %q", out)
	}

	for _, c := range []struct{ args, says string }{
		{`{"direction":"copy","machine":"box","path":"~/a"}`, `direction must be "send", "fetch" or "list"`},
		{`{"direction":"send","path":"~/a"}`, "machine is required"},
		{`{"direction":"send","machine":"box"}`, "path is required"},
		{`{"direction":"send","machine":"box","path":"a.txt"}`, "must be absolute or start with ~/"},
		{`{"direction":"fetch","machine":"box","path":"~/a","dest":"in"}`, `dest "in" must be absolute`},
		{`{"direction":"send","machine":"mac","path":"~/a"}`, "that is the computer you run on"},
		{`{"direction":"send","machine":"nope","path":"~/a"}`, `there is no computer "nope" (computers: box (online), lab (online), old (offline))`},
		{`{"direction":"fetch","machine":"pend","path":"~/a"}`, "Pending is not confirmed in Persona yet"},
	} {
		if _, err := run(c.args); err == nil || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), "nothing was copied") {
			t.Errorf("%s: err=%v, want %q", c.args, err, c.says)
		}
	}
	if len(phys.transfers) != 0 {
		t.Fatalf("refused calls moved files: %+v", phys.transfers)
	}

	phys.onRun = func(devices.AgentTransfer) (devices.AgentTransferResult, error) {
		return devices.AgentTransferResult{}, &devices.AgentTransferError{Code: "offline", Message: "Box is offline (not connected to Persona now); nothing was sent"}
	}
	if _, err := run(`{"direction":"send","machine":"box","path":"~/a"}`); err == nil || !strings.Contains(err.Error(), "Box is offline") {
		t.Fatalf("offline err=%v", err)
	}
}

func TestTargetIgnoresVirtualRootsSharingDisplayName(t *testing.T) {
	phys := &fakePhysical{machines: map[string]devices.Summary{
		"new-host": {ID: "new-host", Name: "Workstation", Home: "/home/u", Online: true},
		"peer":     {ID: "peer", Name: "PeerBox", Home: "/home/u", Online: true},
	}}
	// Projected logical root appears before the physical computer sharing the same display name.
	catalog := []devices.Summary{
		{ID: "retired-root", Name: "Workstation", Online: true},
		{ID: "new-host", Name: "Workstation", Home: "/home/u", Online: true},
		{ID: "peer", Name: "PeerBox", Home: "/home/u", Online: true},
	}

	// Targeting virtual root by ID is rejected before AgentTransfer.
	if _, err := execute(context.Background(), call{
		Enabled: true, Physical: phys, Catalog: catalog, Here: "new-host", Session: "s1", Assistant: true,
		Args: json.RawMessage(`{"direction":"send","machine":"retired-root","path":"~/a"}`),
	}); err == nil || !strings.Contains(err.Error(), `there is no computer "retired-root"`) {
		t.Fatalf("expected virtual root rejection, got err=%v", err)
	}

	// Peer targeting shared display name resolves to physical new-host, not retired-root.
	if _, err := execute(context.Background(), call{
		Enabled: true, Physical: phys, Catalog: catalog, Here: "peer", Session: "s2",
		Args: json.RawMessage(`{"direction":"send","machine":"Workstation","path":"~/report.md"}`),
	}); err != nil {
		t.Fatalf("peer send by shared display name failed: %v", err)
	}
	if len(phys.transfers) != 1 || phys.transfers[0].From != "peer" || phys.transfers[0].To != "new-host" {
		t.Fatalf("unexpected transfers: %+v", phys.transfers)
	}

	// Self-transfer by shared display name is refused as self.
	if _, err := execute(context.Background(), call{
		Enabled: true, Physical: phys, Catalog: catalog, Here: "new-host", Session: "s1", Assistant: true,
		Args: json.RawMessage(`{"direction":"send","machine":"Workstation","path":"~/a"}`),
	}); err == nil || !strings.Contains(err.Error(), "that is the computer you run on") {
		t.Fatalf("expected self refusal by shared display name, got err=%v", err)
	}

	// list excludes virtual roots and names physical host.
	out, err := execute(context.Background(), call{
		Enabled: true, Physical: phys, Catalog: catalog, Here: "new-host", Session: "s1", Assistant: true,
		Args: json.RawMessage(`{"direction":"list"}`),
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out, "You are on Workstation.") || !strings.Contains(out, "- peer, PeerBox, online") || strings.Contains(out, "retired-root") {
		t.Fatalf("unexpected list output: %q", out)
	}
}
