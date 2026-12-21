package descriptor

import (
	"encoding/json"
	"reflect"
	"testing"

	runtimesdk "github.com/nwverse/persona/integrations/runtime-sdk-go"
)

func TestBuildAlignsWithBuiltinTraex(t *testing.T) {
	d := Build(Options{Version: "1.2.3", CLIVersion: "traex 0.215.0"})
	if d.Family != runtimesdk.DriverFamilyTraex {
		t.Fatalf("family = %q", d.Family)
	}
	if d.Protocol != runtimesdk.DriverProtocolAppServer || string(d.Protocol) != "app-server" {
		t.Fatalf("protocol = %q, want app-server", d.Protocol)
	}
	if d.DisplayName != "TRAE CLI" {
		t.Fatalf("display = %q", d.DisplayName)
	}
	if d.RefusesStartPermissionModes != true {
		t.Fatal("traex must refuse start permission modes")
	}
	if len(d.ChatPermissionModes) != 5 {
		t.Fatalf("chat modes = %d, want 5", len(d.ChatPermissionModes))
	}
	if len(d.EffortLevels) != 7 || d.AllowAutoEffort {
		t.Fatalf("efforts = %v auto=%v", d.EffortLevels, d.AllowAutoEffort)
	}
	if d.Uses == nil || !d.Uses.InteractiveSession || !d.Uses.ResumeSession || !d.Uses.HealthProbe {
		t.Fatalf("uses incomplete: %+v", d.Uses)
	}
	if d.Behaviors == nil || len(d.Behaviors.TranscriptKinds) != 1 ||
		d.Behaviors.TranscriptKinds[0] != runtimesdk.DriverTranscriptCodexRollout {
		t.Fatalf("behaviors = %+v", d.Behaviors)
	}
	if d.Package == nil || d.Package.Version != "traex 0.215.0" {
		t.Fatalf("package = %+v", d.Package)
	}
	if d.ExtID != ExtID {
		t.Fatalf("ext id = %q", d.ExtID)
	}
	// The descriptor must marshal the closed-enum app-server protocol token.
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["protocol"] != "app-server" {
		t.Fatalf("wire protocol = %v", wire["protocol"])
	}
}

// TestProtocolTypedWireRoundTrip proves the protocol token survives a full
// raw-wire -> typed-decode -> raw-wire cycle without collapsing to the unknown
// value. An out-of-enum token such as the old "codex" would decode to "".
func TestProtocolTypedWireRoundTrip(t *testing.T) {
	d := Build(Options{})

	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}

	var decoded runtimesdk.DriverDescriptor
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Protocol != runtimesdk.DriverProtocolAppServer {
		t.Fatalf("typed decode protocol = %q, want %q (lossless)", decoded.Protocol, runtimesdk.DriverProtocolAppServer)
	}
	// The whole typed descriptor, not only the protocol token, must survive
	// the raw-wire -> typed-decode cycle with no field loss.
	if !reflect.DeepEqual(decoded, d) {
		t.Fatalf("descriptor round trip changed value:\n got %#v\nwant %#v", decoded, d)
	}

	// Re-marshal the typed value and confirm the raw token is unchanged.
	reencoded, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	var rewire map[string]any
	if err := json.Unmarshal(reencoded, &rewire); err != nil {
		t.Fatal(err)
	}
	if rewire["protocol"] != "app-server" {
		t.Fatalf("re-encoded wire protocol = %v, want app-server", rewire["protocol"])
	}

	// The closed enum must not silently accept the legacy "codex" token.
	var legacy runtimesdk.DriverDescriptor
	if err := json.Unmarshal([]byte(`{"protocol":"codex"}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Protocol != runtimesdk.DriverProtocolUnknown {
		t.Fatalf("legacy codex token must collapse to unknown, got %q", legacy.Protocol)
	}
}

func TestBuildDefaultVersion(t *testing.T) {
	d := Build(Options{})
	if d.Package == nil || d.Package.Version != Version {
		t.Fatalf("package version = %+v", d.Package)
	}
}
