package capabilitymatrix

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const fixturePath = "../../../../spec/fixtures/capability-matrix/cases.json"

func TestSharedFixtures(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Version int `json:"version"`
		Cases   []struct {
			Name     string                                 `json:"name"`
			Input    assistantwire.CapabilityMatrixSnapshot `json:"input"`
			Expected assistantwire.CapabilityMatrix         `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("decode %s: %v", fixturePath, err)
	}
	wantNames := []string{"no-model", "no-launcher", "hub-offline", "no-push", "no-channel", "all-healthy"}
	if file.Version != 1 || len(file.Cases) != len(wantNames) {
		t.Fatalf("fixture version %d with %d cases; want version 1 with %d", file.Version, len(file.Cases), len(wantNames))
	}
	for i, tc := range file.Cases {
		if tc.Name != wantNames[i] {
			t.Fatalf("case %d is %q, want %q", i, tc.Name, wantNames[i])
		}
		t.Run(tc.Name, func(t *testing.T) {
			got := Build(tc.Input)
			if !reflect.DeepEqual(got, tc.Expected) {
				gotJSON, _ := json.MarshalIndent(got, "", "  ")
				wantJSON, _ := json.MarshalIndent(tc.Expected, "", "  ")
				t.Fatalf("matrix mismatch\ngot:\n%s\nwant:\n%s", gotJSON, wantJSON)
			}
			if !got.State.Valid() {
				t.Fatalf("invalid overall state %q", got.State)
			}
			for _, entry := range got.Capabilities {
				if !entry.State.Valid() {
					t.Fatalf("%s has invalid state %q", entry.ID, entry.State)
				}
			}
		})
	}
}

func TestOverallStateUsesTheMostSevereRow(t *testing.T) {
	t.Parallel()
	got := Build(assistantwire.CapabilityMatrixSnapshot{})
	if got.State != assistantwire.CapabilityMatrixBlocked {
		t.Fatalf("overall state = %q, want blocked", got.State)
	}
	want := []assistantwire.CapabilityMatrixState{
		assistantwire.CapabilityMatrixBlocked,
		assistantwire.CapabilityMatrixBlocked,
		assistantwire.CapabilityMatrixDegraded,
		assistantwire.CapabilityMatrixDegraded,
		assistantwire.CapabilityMatrixDegraded,
	}
	for i, entry := range got.Capabilities {
		if entry.State != want[i] {
			t.Errorf("%s state = %q, want %q", entry.ID, entry.State, want[i])
		}
	}
}

func TestWorkQueuedIsOnlyExposedForAnOfflineHub(t *testing.T) {
	t.Parallel()
	healthy := assistantwire.CapabilityMatrixSnapshot{ModelConfigured: true, LauncherInstalled: true, HubOnline: true, PushEnabled: true, ChannelConnected: true, WorkQueued: true}
	for _, entry := range Build(healthy).Capabilities {
		if entry.Queued {
			t.Fatalf("%s unexpectedly reports queued work", entry.ID)
		}
	}
	healthy.HubOnline = false
	got := Build(healthy)
	if !got.Capabilities[2].Queued || got.Capabilities[2].State != assistantwire.CapabilityMatrixDegraded {
		t.Fatalf("offline hub = %+v, want degraded and queued", got.Capabilities[2])
	}
}

func TestWireOmitsSensitiveSourceDetails(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(Build(assistantwire.CapabilityMatrixSnapshot{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"secret"`, `"token"`, `"password"`, `"credential"`, `"authorization"`, `"error"`, `"detail"`, `"address"`, `"model_name"`} {
		if strings.Contains(string(raw), field+":") {
			t.Fatalf("wire contains source detail field %s: %s", field, raw)
		}
	}
}

func TestCapabilityMatrixStateValidation(t *testing.T) {
	t.Parallel()
	for _, state := range []assistantwire.CapabilityMatrixState{
		assistantwire.CapabilityMatrixOK,
		assistantwire.CapabilityMatrixDegraded,
		assistantwire.CapabilityMatrixBlocked,
	} {
		if !state.Valid() {
			t.Errorf("%q is not valid", state)
		}
	}
	for _, state := range []assistantwire.CapabilityMatrixState{"", "unknown", "OK"} {
		if state.Valid() {
			t.Errorf("%q unexpectedly valid", state)
		}
	}
}
