package node

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// node.info carries the darwin signing probe result as the typed signing field (#21415), caches one probe per
// Node, passes the running executable to the probe, and omits the field when the platform probe returns nil.
func TestNodeInfoSigningReport(t *testing.T) {
	n, _ := testNode(t)
	n.exe = "/Users/owner/.persona/bin/persona-node"
	var gotExe string
	calls := 0
	n.signingProbe = func(_ context.Context, exe string) *proto.NodeSigning {
		calls++
		gotExe = exe
		return &proto.NodeSigning{
			Available:  true,
			Configured: false,
			AdHoc:      true,
			Suggest:    true,
			Identities: []proto.NodeSigningIdentity{{SHA1: "0123456789ABCDEF0123456789ABCDEF01234567", Name: "Apple Development: me@example.com (ABCDE12345)"}},
		}
	}

	info := n.info(context.Background())
	if info.Signing == nil {
		t.Fatal("node.info must carry the signing report when the probe reports one")
	}
	if !info.Signing.Suggest || !info.Signing.AdHoc || info.Signing.Configured || !info.Signing.Available {
		t.Errorf("signing report = %+v", info.Signing)
	}
	if len(info.Signing.Identities) != 1 || info.Signing.Identities[0].SHA1 != "0123456789ABCDEF0123456789ABCDEF01234567" {
		t.Errorf("wire identities = %+v", info.Signing.Identities)
	}
	if gotExe != n.exe {
		t.Errorf("probe executable = %q, want %q", gotExe, n.exe)
	}

	// A second node.info reuses the cached probe (the Node lives for one connection and one executable).
	again := n.info(context.Background())
	if again.Signing == nil || again.Signing.Suggest != info.Signing.Suggest {
		t.Errorf("cached signing report changed: %+v vs %+v", again.Signing, info.Signing)
	}
	if calls != 1 {
		t.Errorf("probe ran %d times, want 1 (once per Node)", calls)
	}
}

// A nil probe result (non-darwin platform gate) omits signing so older hubs and Linux nodes see no new field.
func TestNodeInfoSigningOmittedWhenUnavailable(t *testing.T) {
	n, _ := testNode(t)
	n.signingProbe = func(context.Context, string) *proto.NodeSigning { return nil }
	if info := n.info(context.Background()); info.Signing != nil {
		t.Fatalf("signing field must be omitted when the probe returns nil: %+v", info.Signing)
	}
}

// Without an explicit exe the probe inspects the process spelling (n.bin), the same precedence as info.executable.
func TestNodeInfoSigningUsesBinWhenExeUnknown(t *testing.T) {
	n, _ := testNode(t)
	n.bin = "/usr/local/bin/persona-node"
	var got string
	n.signingProbe = func(_ context.Context, exe string) *proto.NodeSigning {
		got = exe
		return &proto.NodeSigning{Available: true}
	}
	_ = n.info(context.Background())
	if got != n.bin {
		t.Errorf("probe executable = %q, want bin %q", got, n.bin)
	}
}
