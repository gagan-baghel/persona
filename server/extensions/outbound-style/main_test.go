package outboundstyle

import (
	"testing"

	"github.com/nwverse/persona/sdk/go/exttest"
)

// TestConformance holds the program to the extension protocol in process:
// handshake, contribution echo, ping and unknown-method handling.
func TestConformance(t *testing.T) {
	exttest.Check(t, Manifest, exttest.Serve(t, Program()))
}

func TestProgramIdentityAndContribution(t *testing.T) {
	p := Program()
	if p.ID != extensionID {
		t.Fatalf("program id = %q, want %q", p.ID, extensionID)
	}
	if p.Version != extensionVersion {
		t.Fatalf("version = %q, want %q", p.Version, extensionVersion)
	}
	if len(p.Manifest) == 0 {
		t.Fatal("embedded manifest is empty")
	}
	h, ok := p.Namespaces["outbound"]
	if !ok || h == nil {
		t.Fatal("outbound namespace handler is missing")
	}
}
