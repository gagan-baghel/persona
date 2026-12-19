package guestworkspace

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"testing"
)

func TestWorkspacePathScope(t *testing.T) {
	for _, path := range []string{"/outside", "../outside", "src/../../outside", "src/.env", "src/project.key", "src/secret.txt", "config/settings.json", `src\other.go`, "src/./good.go"} {
		t.Run(path, func(t *testing.T) {
			raw := fmt.Sprintf(`{"request_id":"example","resource":"api","path":%q,"first_line":1,"last_line":2}`, path)
			if _, err := Parse(CodeRead, json.RawMessage(raw)); err == nil {
				t.Fatalf("accepted path %q", path)
			}
		})
	}
}

func TestWorkspaceRequestScopes(t *testing.T) {
	valid := json.RawMessage(`{"request_id":"example","resource":"api","path":"src/main.go","first_line":10,"last_line":20}`)
	if _, err := Parse(CodeRead, valid); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse("workspace_write", valid); err == nil {
		t.Fatal("accepted write")
	}
	sql := json.RawMessage(`{"request_id":"example","resource":"metrics","key":"item","start":"2026-01-01T01:00:00Z","end":"2026-01-01T01:05:00Z","sql":"UPDATE slot SET amount=0"}`)
	if _, err := Parse(RDSRead, sql); err == nil {
		t.Fatal("accepted a caller-provided query")
	}
	wide := json.RawMessage(`{"request_id":"example","resource":"metrics","key":"item","start":"2026-01-01T01:00:00Z","end":"2026-01-01T02:00:00Z"}`)
	if _, err := Parse(RDSRead, wide); err == nil {
		t.Fatal("accepted an oversized database window")
	}
}

func TestWorkspaceEvidenceRefusesPrivateAddresses(t *testing.T) {
	privateV4 := netip.AddrFrom4([4]byte{10, 0, 0, 1})
	privateV6 := netip.AddrFrom16([16]byte{0xfc, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1})
	for _, text := range []string{
		"host " + netip.AddrPortFrom(privateV4, 5432).String(),
		"host " + netip.AddrPortFrom(privateV6, 443).String(),
		"host " + netip.AddrFrom4([4]byte{127, 0, 0, 1}).String(),
		"host sample.internal",
	} {
		if !Restricted(text) {
			t.Fatalf("failed to flag %q", text)
		}
	}
	if Restricted("The value is 10.21 and the revision is de12cafe.") {
		t.Fatal("ordinary evidence was rejected")
	}
}
