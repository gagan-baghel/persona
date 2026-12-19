package onboardpreset_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/onboardpreset"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type fixtureSetting struct {
	Key   string                           `json:"key"`
	Value assistantwire.OnboardPresetValue `json:"value"`
}

type fixtureCase struct {
	Name           string                               `json:"name"`
	Preset         assistantwire.OnboardPresetID        `json:"preset"`
	Enabled        bool                                 `json:"enabled"`
	Before         []fixtureSetting                     `json:"before"`
	RequestChanges []assistantwire.OnboardPresetSetting `json:"request_changes"`
	Expected       []assistantwire.OnboardPresetDiff    `json:"expected"`
	ExpectedError  string                               `json:"expected_error"`
}

func TestSharedFixtures(t *testing.T) {
	raw, err := os.ReadFile("../../../../spec/fixtures/onboard-presets/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Version int           `json:"version"`
		Cases   []fixtureCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	if document.Version != 1 || len(document.Cases) == 0 {
		t.Fatalf("unexpected fixture document: version=%d cases=%d", document.Version, len(document.Cases))
	}
	seen := make(map[assistantwire.OnboardPresetID]bool)
	for _, tc := range document.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			store := newMemoryStore(tc.Enabled)
			for _, setting := range tc.Before {
				store.values[setting.Key] = setting.Value
			}
			before := store.snapshot()
			request := assistantwire.OnboardPresetRequest{Preset: tc.Preset, Changes: tc.RequestChanges}
			preview, err := onboardpreset.Preview(context.Background(), store, request)
			if tc.ExpectedError != "" {
				assertFixtureError(t, err, tc.ExpectedError)
				_, applyErr := onboardpreset.Apply(context.Background(), store, request)
				assertFixtureError(t, applyErr, tc.ExpectedError)
				if store.writeCount() != 0 || !bytes.Equal(before, store.snapshot()) {
					t.Fatal("refused fixture changed settings")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			seen[tc.Preset] = true
			if !reflect.DeepEqual(preview.Changes, tc.Expected) {
				t.Fatalf("diff:\n%+v\nwant:\n%+v", preview.Changes, tc.Expected)
			}
			firstJSON, err := json.Marshal(preview)
			if err != nil {
				t.Fatal(err)
			}
			second, err := onboardpreset.Preview(context.Background(), store, request)
			if err != nil {
				t.Fatal(err)
			}
			secondJSON, err := json.Marshal(second)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(firstJSON, secondJSON) {
				t.Fatal("fixture preview bytes changed between reads")
			}
			if store.writeCount() != 0 || !bytes.Equal(before, store.snapshot()) {
				t.Fatal("fixture preview changed settings")
			}
			response, err := onboardpreset.Apply(context.Background(), store, request)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(response.Preview, preview) {
				t.Fatal("apply did not use the same preview")
			}
			wantWrites := 0
			if len(tc.Expected) > 0 {
				wantWrites = 1
			}
			if store.writeCount() != wantWrites {
				t.Fatalf("apply made %d batches, want %d", store.writeCount(), wantWrites)
			}
			if got := store.value("modules"); got.Text != "keep these module choices" {
				t.Fatal("fixture changed module choices")
			}
			if got := store.value("assistant.owner_notes"); got.Text != "keep this profile" {
				t.Fatal("fixture changed an existing profile value")
			}
		})
	}
	for _, preset := range onboardpreset.Catalog().Presets {
		if !seen[preset.ID] {
			t.Errorf("fixtures do not cover scenario %q", preset.ID)
		}
	}
}

func assertFixtureError(t *testing.T, err error, want string) {
	t.Helper()
	switch want {
	case "invalid":
		if !errors.Is(err, onboardpreset.ErrInvalid) {
			t.Fatalf("error = %v, want invalid", err)
		}
	case "unavailable":
		if !errors.Is(err, onboardpreset.ErrUnavailable) {
			t.Fatalf("error = %v, want unavailable", err)
		}
	default:
		t.Fatalf("unknown expected error %q", want)
	}
}
