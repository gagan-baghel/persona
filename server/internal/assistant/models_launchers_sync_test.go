//go:build !assistant_shard || assistant_models

package assistant

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

type launcherSyncReply struct {
	Launchers []models.LauncherView `json:"launchers"`
	Sync      []models.LauncherSync `json:"sync"`
}

// A restored snapshot still names an offline machine before its background refresh can answer (#3198).
func TestRestoredLauncherListKeepsOfflineStale(t *testing.T) {
	s, f, _ := modelService(t)
	freezeDeviceListCache(s)
	f.mu.Lock()
	f.devices = []Device{{ID: "away", Name: "Away", Online: true, Reachable: true}}
	f.zshrc = map[string][]proto.Launcher{"away": {{Name: "kcc", BaseURL: "https://gw.example.com", Source: "zshrc"}}}
	f.sessions["away"] = nil
	f.mu.Unlock()
	_ = s.models().ZshrcLaunchers(t.Context(), true)
	s.models().ModelsConfigState().ZshrcMu.Lock()
	s.models().ModelsConfigState().Zshrc, s.models().ModelsConfigState().ZshrcSync = nil, nil
	s.models().ModelsConfigState().ZshrcMu.Unlock()
	s.invalidateDevicesList()                 // The detach callback can run before the hub applies the offline report.
	s.devices(withCachedDevices(t.Context())) // A display read in that window can cache the last online state again.
	f.mu.Lock()
	f.devices = []Device{{ID: "away", Name: "Away"}}
	f.mu.Unlock()

	code, raw := launcherCall(t, s, "GET", "/api/v1/launchers", "")
	var res launcherSyncReply
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &res) != nil {
		t.Fatalf("%d %s", code, raw)
	}
	i := slices.IndexFunc(res.Launchers, func(v models.LauncherView) bool { return v.Name == "kcc" })
	if i < 0 || !slices.Equal(res.Launchers[i].Stale, []string{"away"}) {
		t.Fatalf("the restored row lost its offline mark: %s", raw)
	}
	if len(res.Sync) != 1 || res.Sync[0].State != "offline" || res.Sync[0].SyncedAt == nil {
		t.Fatalf("the restored sync lost its offline state: %+v", res.Sync)
	}
}

// With nothing to list, the launchers field is an empty array, never null (#28600).
func TestEmptyLauncherListIsArray(t *testing.T) {
	s, f, _ := modelService(t)
	freezeDeviceListCache(s)
	f.mu.Lock()
	f.devices = []Device{{ID: "bare", Name: "Bare", Online: true, Reachable: true}}
	f.zshrc = map[string][]proto.Launcher{"bare": {}}
	f.sessions["bare"] = nil
	f.mu.Unlock()

	code, raw := launcherCall(t, s, "GET", "/api/v1/launchers", "")
	var res map[string]json.RawMessage
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &res) != nil {
		t.Fatalf("%d %s", code, raw)
	}
	if got := string(res["launchers"]); got != "[]" {
		t.Fatalf("launchers = %s, want []: %s", got, raw)
	}
}
