package proto

import (
	"encoding/json"
	"reflect"
	"testing"
)

// oldLauncherWire is a representative Launcher payload from a node built
// before the driver descriptor field existed. It must decode with Driver nil
// and keep every legacy field.
const oldLauncherWire = `{
  "name": "claude",
  "base_url": "",
  "model": "",
  "agent": "claude",
  "prompt_optional": false,
  "run_here": true,
  "permission_modes": ["default","acceptEdits","plan","auto","bypassPermissions"],
  "assistant": true,
  "auto_accept": false,
  "display_name": "Claude Code",
  "model_run": true,
  "inbox_policy": true,
  "guest_isolation": false
}`

func TestLauncherWithoutDriverDecodesAsNil(t *testing.T) {
	var l Launcher
	if err := json.Unmarshal([]byte(oldLauncherWire), &l); err != nil {
		t.Fatalf("old launcher wire failed to decode: %v", err)
	}
	if l.Driver != nil {
		t.Fatalf("old launcher produced a driver descriptor: %+v", l.Driver)
	}
	if l.Name != "claude" || l.Agent != "claude" || !l.RunHere || !l.Assistant || !l.ModelRun || !l.InboxPolicy {
		t.Fatalf("legacy fields not preserved: %+v", l)
	}
	if got := l.PermissionModes.List(); len(got) != len(PermissionModes) {
		t.Fatalf("permission modes = %v, want all %d", got, len(PermissionModes))
	}

	// Re-marshalling an old launcher must not invent a driver block.
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var again map[string]json.RawMessage
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatal(err)
	}
	if _, present := again["driver"]; present {
		t.Fatalf("marshalled old launcher gained a driver key: %s", raw)
	}
}

// A descriptor block from a newer node carrying fields this build does not
// know, and a family/protocol/vocabulary values this build does not know, must
// decode without error. Unknown enum values collapse to the explicit unknown
// case (never a real value), while the known fields still decode so the client
// can render a generic driver with its brand and affordances.
const futureDriverWire = `{
  "version": 2,
  "family": "future-driver",
  "protocol": "runtime-sock",
  "display_name": "Future Agent",
  "aliases": ["future", "future-cli"],
  "icon": {"kind": "builtin", "key": "future"},
  "permission_modes": ["default", "plan", "future-mode"],
  "chat_permission_modes": ["acceptEdits", "future-chat-mode"],
  "effort_levels": ["low", "high", "future-effort"],
  "default_effort": "future-effort",
  "mode_mapping": {
    "permission": {"plan": "read-only", "future-mode": "future-argv"},
    "effort": {"high": "HIGH", "future-effort": "FUTURE"}
  },
  "uses": {"interactive_session": true, "model_invocation": true},
  "takeover": {"supported": true, "kind": "driver"},
  "unknown_future_capability": {"quantum": true},
  "extension_only_field": 42
}`

func TestDriverDescriptorWireToleratesUnknownFieldsAndFamily(t *testing.T) {
	var d DriverDescriptorWire
	if err := json.Unmarshal([]byte(futureDriverWire), &d); err != nil {
		t.Fatalf("future descriptor failed to decode: %v", err)
	}
	// Unknown closed enums stop at the explicit unknown case, never a value.
	if d.Family != DriverFamilyUnknown {
		t.Errorf("Family = %q, want DriverFamilyUnknown for a newer-peer family", d.Family)
	}
	if d.Protocol != DriverProtocolUnknown {
		t.Errorf("Protocol = %q, want DriverProtocolUnknown", d.Protocol)
	}
	if d.DefaultEffort != DriverEffortLevelUnknown {
		t.Errorf("DefaultEffort = %q, want DriverEffortLevelUnknown", d.DefaultEffort)
	}
	// Known vocabulary elements survive; unknown elements collapse to unknown.
	wantModes := []DriverPermissionMode{
		DriverPermissionModeDefault, DriverPermissionModePlan, DriverPermissionModeUnknown,
	}
	if !reflect.DeepEqual(d.PermissionModes, wantModes) {
		t.Errorf("PermissionModes = %v, want %v", d.PermissionModes, wantModes)
	}
	wantChat := []DriverPermissionMode{DriverPermissionModeAcceptEdits, DriverPermissionModeUnknown}
	if !reflect.DeepEqual(d.ChatPermissionModes, wantChat) {
		t.Errorf("ChatPermissionModes = %v, want %v", d.ChatPermissionModes, wantChat)
	}
	wantEfforts := []DriverEffortLevel{DriverEffortLow, DriverEffortHigh, DriverEffortLevelUnknown}
	if !reflect.DeepEqual(d.EffortLevels, wantEfforts) {
		t.Errorf("EffortLevels = %v, want %v", d.EffortLevels, wantEfforts)
	}
	// Unknown mapping keys collapse to the unknown key; known keys stay typed.
	if got := d.ModeMapping.Permission[DriverPermissionModePlan]; got != "read-only" {
		t.Errorf("known permission map value lost: %q", got)
	}
	if _, ok := d.ModeMapping.Permission[DriverPermissionModeUnknown]; !ok {
		t.Errorf("unknown permission map key did not collapse to DriverPermissionModeUnknown: %v", d.ModeMapping.Permission)
	}
	if got := d.ModeMapping.Effort[DriverEffortHigh]; got != "HIGH" {
		t.Errorf("known effort map value lost: %q", got)
	}
	if _, ok := d.ModeMapping.Effort[DriverEffortLevelUnknown]; !ok {
		t.Errorf("unknown effort map key did not collapse to DriverEffortLevelUnknown: %v", d.ModeMapping.Effort)
	}

	// Known scalar/object fields remain usable for generic rendering.
	if d.DisplayName != "Future Agent" {
		t.Fatalf("known identity fields lost: %+v", d)
	}
	if len(d.Aliases) != 2 || d.Aliases[1] != "future-cli" {
		t.Fatalf("aliases lost: %+v", d.Aliases)
	}
	if d.Icon.Kind != DriverIconKindBuiltin || d.Icon.Key != "future" {
		t.Fatalf("icon lost: %+v", d.Icon)
	}
	if !d.Uses.InteractiveSession || !d.Uses.ModelInvocation {
		t.Fatalf("uses lost: %+v", d.Uses)
	}
	if d.Takeover.Kind != DriverTakeoverDriver || !d.Takeover.Supported {
		t.Fatalf("takeover lost: %+v", d.Takeover)
	}
}

// Known canonical families decode to their typed constants and round-trip, so
// the closed enum does not reject the four built-in drivers.
func TestDriverDescriptorWireKnownEnums(t *testing.T) {
	raw := `{"family":"traex","protocol":"cli","permission_modes":["default","plan","bypassPermissions"],` +
		`"effort_levels":["minimal","ultra"],"default_effort":"high"}`
	var d DriverDescriptorWire
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatalf("known descriptor failed to decode: %v", err)
	}
	if d.Family != DriverFamilyTraex || d.Protocol != DriverProtocolCLI {
		t.Fatalf("family/protocol = %q/%q, want traex/cli", d.Family, d.Protocol)
	}
	if d.DefaultEffort != DriverEffortHigh {
		t.Fatalf("DefaultEffort = %q, want high", d.DefaultEffort)
	}
	if !d.Family.Known() {
		t.Fatal("traex family should be known")
	}
}

// A new node's Launcher with a driver block round-trips and is omitted when nil.
func TestLauncherDriverBlockRoundTripAndOmitempty(t *testing.T) {
	l := Launcher{
		Name:   "traex",
		Agent:  "traex",
		Driver: &DriverDescriptorWire{Family: "traex", DisplayName: "TRAE CLI", AllowAutoEffort: false},
	}
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Launcher
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Driver == nil || decoded.Driver.Family != "traex" || decoded.Driver.DisplayName != "TRAE CLI" {
		t.Fatalf("driver block did not round-trip: %+v", decoded.Driver)
	}

	// All capability flags are omitempty: a zero descriptor serializes to {}.
	zero, err := json.Marshal(DriverDescriptorWire{})
	if err != nil {
		t.Fatal(err)
	}
	if string(zero) != "{}" {
		t.Fatalf("zero descriptor marshalled as %s, want {}", zero)
	}
}
