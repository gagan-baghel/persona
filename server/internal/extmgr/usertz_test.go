package extmgr

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
)

func TestHubTimezonePublishesOnlyValidatedIANAZones(t *testing.T) {
	manager := newTestManager(t)
	var setting string
	manager.opts.Timezone = func() string { return setting }

	spec := kbExtensionSpec(t, manager, "sample-timezone", extension.Permissions{})
	nodeExt := &extension.Extension{
		Record:   extension.Record{ID: "sample-timezone", Version: "1.0.0"},
		Manifest: &extension.Manifest{Node: &extension.NodeRuntime{}},
	}

	cases := []struct {
		setting  string
		wantWire string
		wantLoc  string
	}{
		{setting: "", wantWire: "", wantLoc: time.Local.String()},
		{setting: "   ", wantWire: "", wantLoc: time.Local.String()},
		{setting: "Invalid/Zone", wantWire: "", wantLoc: time.Local.String()},
		{setting: "Local", wantWire: "", wantLoc: time.Local.String()},
		{setting: "local", wantWire: "", wantLoc: time.Local.String()},
		{setting: "  Local  ", wantWire: "", wantLoc: time.Local.String()},
		{setting: "UTC", wantWire: "UTC", wantLoc: "UTC"},
		{setting: "Asia/Shanghai", wantWire: "Asia/Shanghai", wantLoc: "Asia/Shanghai"},
		{setting: " America/New_York ", wantWire: "America/New_York", wantLoc: "America/New_York"},
	}

	for _, tc := range cases {
		setting = tc.setting

		// 1. Manager-local clock calculations preserve their fallback to time.Local.
		if gotLoc := manager.userLocation().String(); gotLoc != tc.wantLoc {
			t.Errorf("%q: userLocation() = %q, want %q", tc.setting, gotLoc, tc.wantLoc)
		}

		// 2. Extension initialize.
		initParams, err := spec.Init(t.Context())
		if err != nil {
			t.Fatalf("%q: spec.Init failed: %v", tc.setting, err)
		}
		if initParams.Hub.Timezone != tc.wantWire {
			t.Errorf("%q: initialize Hub.Timezone = %q, want %q", tc.setting, initParams.Hub.Timezone, tc.wantWire)
		}

		// 3. Live hub.context.
		ctxRes, err := spec.Handle(t.Context(), "hub.context", nil)
		if err != nil {
			t.Fatalf("%q: hub.context failed: %v", tc.setting, err)
		}
		hubInfo, ok := ctxRes.(extension.HubInfo)
		if !ok {
			t.Fatalf("%q: hub.context returned %T, want extension.HubInfo", tc.setting, ctxRes)
		}
		if hubInfo.Timezone != tc.wantWire {
			t.Errorf("%q: hub.context Timezone = %q, want %q", tc.setting, hubInfo.Timezone, tc.wantWire)
		}

		// 4. Computer-side node initialize.
		nodeRaw, err := manager.extensions.nodeInit(t.Context(), nodeExt)
		if err != nil {
			t.Fatalf("%q: nodeInit failed: %v", tc.setting, err)
		}
		var nodeParams extension.InitializeParams
		if err := json.Unmarshal(nodeRaw, &nodeParams); err != nil {
			t.Fatalf("%q: unmarshal nodeInit: %v", tc.setting, err)
		}
		if nodeParams.Hub.Timezone != tc.wantWire {
			t.Errorf("%q: nodeInit Hub.Timezone = %q, want %q", tc.setting, nodeParams.Hub.Timezone, tc.wantWire)
		}
		if tc.wantWire == "" && strings.Contains(string(nodeRaw), `"timezone"`) {
			t.Errorf("%q: nodeInit JSON unexpectedly included timezone field: %s", tc.setting, nodeRaw)
		}
	}

	// 5. Nil manager remains safe and omits Hub.Timezone while keeping local fallback.
	var nilMgr *Manager
	if got := nilMgr.runtimeInfo().Timezone; got != "" {
		t.Errorf("nil manager runtimeInfo().Timezone = %q, want empty", got)
	}
	if got := nilMgr.userLocation(); got != time.Local {
		t.Errorf("nil manager userLocation() = %v, want time.Local", got)
	}
}
