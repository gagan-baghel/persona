package modapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestDefaultValidityAndHelper(t *testing.T) {
	for _, tc := range []struct {
		raw        Default
		valid      bool
		defaultOff bool
	}{
		{"", true, false},
		{DefaultOn, true, false},
		{DefaultOff, true, true},
		{"sometimes", false, false},
		{"ON", false, false},
		{"true", false, false},
	} {
		if got := tc.raw.Valid(); got != tc.valid {
			t.Errorf("Default(%q).Valid() = %v, want %v", tc.raw, got, tc.valid)
		}
		info := Info{ID: "sample", API: API, Origin: OriginBuiltin, Default: tc.raw}
		if got := info.DefaultOff(); got != tc.defaultOff {
			t.Errorf("Info{Default:%q}.DefaultOff() = %v, want %v", tc.raw, got, tc.defaultOff)
		}
	}
}

func TestInfoCatalogMetadata(t *testing.T) {
	var info Info
	if err := json.Unmarshal([]byte(`{
		"id":"sample", "api":1, "origin":"builtin",
		"categories":["my-category","voice_media"], "tier":"advanced",
		"host_target":{"kind":"service","id":"example"}
	}`), &info); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(info.Categories, []string{"my-category", "voice_media"}) || info.Tier != TierAdvanced {
		t.Fatalf("catalog metadata = %+v", info)
	}
	if want := (HostTarget{Kind: HostTargetService, ID: "example"}); info.HostTarget == nil || *info.HostTarget != want {
		t.Fatalf("host target = %+v, want %+v", info.HostTarget, want)
	}
	if info.HotReload {
		t.Fatal("omitting hot_reload should leave it disabled")
	}
}

func TestInfoDefaultJSON(t *testing.T) {
	var offInfo Info
	if err := json.Unmarshal([]byte(`{"id":"execution-pools","api":1,"origin":"builtin","default":"off"}`), &offInfo); err != nil {
		t.Fatalf("unmarshal default off: %v", err)
	}
	if !offInfo.DefaultOff() || !offInfo.Default.Valid() {
		t.Fatalf("offInfo = %+v", offInfo)
	}
	var omitted Info
	if err := json.Unmarshal([]byte(`{"id":"briefing","api":1,"origin":"builtin"}`), &omitted); err != nil {
		t.Fatalf("unmarshal omitted default: %v", err)
	}
	if omitted.Default != "" || omitted.DefaultOff() || !omitted.Default.Valid() {
		t.Fatalf("omitted = %+v", omitted)
	}
}

func TestFullDeviceRequest(t *testing.T) {
	for _, headers := range []http.Header{
		nil,
		{assistantwire.RoleHeader: {""}},
		{assistantwire.RoleHeader: {"full", "guest"}},
		{assistantwire.RoleHeader: {"full", "full"}},
		{assistantwire.RoleHeader: {"full, answer"}},
		{assistantwire.RoleHeader: {"answer"}},
		{assistantwire.RoleHeader: {"guest"}},
		{assistantwire.RoleHeader: {"extension"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.ExtensionHeader: {"other"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.ExtensionHeader: {""}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.DeviceIDHeader: {"extension:other"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.DeviceIDHeader: {"phone", "extension:other"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.DeviceIDHeader: {"phone, extension:other"}},
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header = headers
		if FullDeviceRequest(req) {
			t.Errorf("accepted %v", headers)
		}
	}
	req := httptest.NewRequest("POST", "/", nil)
	req.Header.Set(assistantwire.RoleHeader, "full")
	if !FullDeviceRequest(req) {
		t.Error("rejected full credentials")
	}
}
