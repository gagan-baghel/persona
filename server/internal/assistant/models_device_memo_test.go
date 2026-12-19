//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

func readModelRouteWithDeviceMemo(t *testing.T, s *Service, f *fakeHub, path string, wantDeviceReads int) []byte {
	t.Helper()
	var calls []DeviceCall
	ctx := context.WithValue(t.Context(), deviceCallsForTest{}, &calls)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	reads := make(map[string]int)
	for _, call := range calls {
		reads[call.Method]++
	}
	if reads[DeviceDevicesList] != wantDeviceReads || reads[DeviceLaunchersList] != 0 {
		t.Fatalf("GET %s sent %d devices.list and %d launchers.list calls, want %d and 0",
			path, reads[DeviceDevicesList], reads[DeviceLaunchersList], wantDeviceReads)
	}
	return w.Body.Bytes()
}

func TestModelConfigRequestDeviceMemo(t *testing.T) {
	const path = "/api/v1/model-config"
	s, f, _ := modelService(t)
	f.mu.Lock()
	f.devices = []Device{{ID: "server", Online: true, ClaudeVersion: "2.1.308"}}
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "claude"}}}
	f.mu.Unlock()
	assistant := ModelBinding{Provider: "launcher.claude", Model: "main-model"}
	room := ModelBinding{Provider: "launcher.claude", Model: "room-model"}
	setModel(t, s, "assistant", assistant)
	setModel(t, s, purposeMeetingRoom, room)
	s.models().ZshrcLaunchers(t.Context(), false)

	checkBinding := func(p models.ModelPurpose, want ModelBinding) {
		t.Helper()
		if p.MachineID != "server" || p.Effective.Provider != want.Provider || p.Effective.Model != want.Model || p.Status != models.ModelUnverified {
			t.Fatalf("purpose %s on %q resolved to %+v (%q), want %+v on the online server", p.ID, p.MachineID, p.Effective, p.Status, want)
		}
	}
	checkCatalog := func(wantMachines []string) {
		t.Helper()
		var out struct {
			Providers []models.ModelProvider `json:"providers"`
			Purposes  []models.ModelPurpose  `json:"purposes"`
		}
		if err := json.Unmarshal(readModelRouteWithDeviceMemo(t, s, f, path, 1), &out); err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(out.Providers, func(p models.ModelProvider) bool { return p.ID == "launcher.claude" })
		if i < 0 || !slices.Equal(out.Providers[i].Machines, wantMachines) {
			t.Fatalf("providers = %+v, want built-in Claude on %v", out.Providers, wantMachines)
		}
		for _, id := range []string{"assistant", purposeMeetingRoom} {
			i := slices.IndexFunc(out.Purposes, func(p models.ModelPurpose) bool { return p.ID == id })
			if i < 0 {
				t.Fatalf("missing purpose %s", id)
			}
			want := assistant
			if id == purposeMeetingRoom {
				want = room
			}
			checkBinding(out.Purposes[i], want)
		}
	}
	// Before memoization, provider discovery read devices.list three times, the meeting room
	// read it for its launcher snapshot, and Assistant read it to check its bound machine (at least five calls).
	checkCatalog([]string{"server"})
	f.mu.Lock()
	f.devices = append(f.devices, Device{ID: "new-machine", Online: true, ClaudeVersion: "2.1.308"})
	f.mu.Unlock()
	checkCatalog([]string{"server", "new-machine"})

	var detail struct {
		Purpose models.ModelPurpose `json:"purpose"`
	}
	if err := json.Unmarshal(readModelRouteWithDeviceMemo(t, s, f, path+"/purposes/"+purposeMeetingRoom, 1), &detail); err != nil {
		t.Fatal(err)
	}
	checkBinding(detail.Purpose, room)
}

func TestMachineLaunchersRequestDeviceMemo(t *testing.T) {
	const path = "/api/v1/machines/server/launchers"
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "claude"}}}
	s := newTestService(t, f)
	freezeDeviceListCache(s)
	launcherListTestClock(s)
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude"})
	s.models().ZshrcLaunchers(t.Context(), false)
	if n := countLauncherListRPCs(f, "server"); n != 1 {
		t.Fatalf("cache warm-up sent %d launchers.list calls, want 1", n)
	}

	// With launchers already cached, each picker needs one inventory read on a miss and none on a hit.
	for _, suffix := range []string{"?purpose=assistant", ""} {
		s.invalidateDevicesList()
		for _, wantDeviceReads := range []int{1, 0} {
			var out struct {
				Launchers []ConfiguredLauncher `json:"launchers"`
				Default   map[string]any       `json:"default"`
			}
			if err := json.Unmarshal(readModelRouteWithDeviceMemo(t, s, f, path+suffix, wantDeviceReads), &out); err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(out.Launchers, func(l ConfiguredLauncher) bool { return l.Name == "claude" }) || out.Default["provider"] != "claude" {
				t.Fatalf("GET %s returned %+v, want Claude in the list and as the default", path+suffix, out)
			}
		}
	}
}
