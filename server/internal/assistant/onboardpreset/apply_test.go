package onboardpreset_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/onboardpreset"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type memoryStore struct {
	mu     sync.Mutex
	values map[string]assistantwire.OnboardPresetValue
	puts   [][]assistantwire.OnboardPresetSetting
	getErr error
	putErr error
}

func newMemoryStore(enabled bool) *memoryStore {
	return &memoryStore{values: map[string]assistantwire.OnboardPresetValue{
		assistantwire.OnboardPresetsFeatureKey: assistantwire.OnboardPresetBoolean(enabled),
		"assistant.owner_notes":                assistantwire.OnboardPresetText("keep this profile"),
		"modules":                              assistantwire.OnboardPresetText("keep these module choices"),
	}}
}

func (s *memoryStore) Get(_ context.Context, key string) (assistantwire.OnboardPresetValue, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return assistantwire.OnboardPresetValue{}, false, s.getErr
	}
	value, found := s.values[key]
	return value, found, nil
}

func (s *memoryStore) Put(_ context.Context, settings []assistantwire.OnboardPresetSetting) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.putErr != nil {
		return s.putErr
	}
	batch := slices.Clone(settings)
	s.puts = append(s.puts, batch)
	for _, setting := range batch {
		s.values[string(setting.Key)] = setting.Value
	}
	return nil
}

func (s *memoryStore) snapshot() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(s.values)
	if err != nil {
		panic(err)
	}
	return raw
}

func (s *memoryStore) writeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.puts)
}

func (s *memoryStore) batch(at int) []assistantwire.OnboardPresetSetting {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.puts[at])
}

func (s *memoryStore) value(key string) assistantwire.OnboardPresetValue {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[key]
}

func TestPreviewIsReadOnlyAndByteStable(t *testing.T) {
	for _, preset := range onboardpreset.Catalog().Presets {
		t.Run(string(preset.ID), func(t *testing.T) {
			store := newMemoryStore(true)
			before := store.snapshot()
			request := assistantwire.OnboardPresetRequest{Preset: preset.ID}
			first, err := onboardpreset.Preview(context.Background(), store, request)
			if err != nil {
				t.Fatal(err)
			}
			firstJSON, err := json.Marshal(first)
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
				t.Fatalf("repeated preview changed bytes:\n%s\n%s", firstJSON, secondJSON)
			}
			if store.writeCount() != 0 {
				t.Fatalf("preview made %d writes", store.writeCount())
			}
			if after := store.snapshot(); !bytes.Equal(before, after) {
				t.Fatalf("preview changed the profile:\n%s\n%s", before, after)
			}
		})
	}
}

func TestApplyUsesPreviewAndPreservesOtherSettings(t *testing.T) {
	for _, preset := range onboardpreset.Catalog().Presets {
		t.Run(string(preset.ID), func(t *testing.T) {
			store := newMemoryStore(true)
			request := assistantwire.OnboardPresetRequest{Preset: preset.ID}
			preview, err := onboardpreset.Preview(context.Background(), store, request)
			if err != nil {
				t.Fatal(err)
			}
			response, err := onboardpreset.Apply(context.Background(), store, request)
			if err != nil {
				t.Fatal(err)
			}
			if !response.Applied {
				t.Fatal("changed preset was not applied")
			}
			if !reflect.DeepEqual(response.Preview, preview) {
				t.Fatalf("apply preview differs:\n%+v\n%+v", response.Preview, preview)
			}
			if store.writeCount() != 1 {
				t.Fatalf("apply made %d batches, want one", store.writeCount())
			}
			batch := store.batch(0)
			if len(batch) != len(preview.Changes) {
				t.Fatalf("wrote %d keys, preview has %d", len(batch), len(preview.Changes))
			}
			for i, setting := range batch {
				if !setting.Key.Valid() {
					t.Errorf("wrote non-whitelisted key %q", setting.Key)
				}
				if setting.Key != preview.Changes[i].Key || setting.Value != preview.Changes[i].After {
					t.Errorf("write %d differs from preview", i)
				}
			}
			if got := store.value("modules"); got.Text != "keep these module choices" {
				t.Errorf("module choices changed: %+v", got)
			}
			if got := store.value("assistant.owner_notes"); got.Text != "keep this profile" {
				t.Errorf("existing profile changed: %+v", got)
			}
			afterFirst := store.snapshot()
			unchanged, err := onboardpreset.Apply(context.Background(), store, request)
			if err != nil {
				t.Fatal(err)
			}
			if unchanged.Applied || len(unchanged.Preview.Changes) != 0 || store.writeCount() != 1 {
				t.Errorf("unchanged apply wrote again: %+v, batches=%d", unchanged, store.writeCount())
			}
			if after := store.snapshot(); !bytes.Equal(afterFirst, after) {
				t.Fatal("unchanged apply altered the profile")
			}
		})
	}
}

func TestDisabledPresetIsUnavailableAndWritesNothing(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "false", true: "missing"}[missing], func(t *testing.T) {
			store := newMemoryStore(false)
			if missing {
				delete(store.values, assistantwire.OnboardPresetsFeatureKey)
			}
			before := store.snapshot()
			request := assistantwire.OnboardPresetRequest{Preset: assistantwire.OnboardPresetIDDaily}
			if _, err := onboardpreset.Preview(context.Background(), store, request); !errors.Is(err, onboardpreset.ErrUnavailable) {
				t.Fatalf("Preview error = %v, want unavailable", err)
			}
			if _, err := onboardpreset.Apply(context.Background(), store, request); !errors.Is(err, onboardpreset.ErrUnavailable) {
				t.Fatalf("Apply error = %v, want unavailable", err)
			}
			if store.writeCount() != 0 {
				t.Fatalf("disabled feature made %d writes", store.writeCount())
			}
			if after := store.snapshot(); !bytes.Equal(before, after) {
				t.Fatal("disabled feature changed the old profile")
			}
		})
	}
}

func TestNonWhitelistAndInvalidValuesWriteNothing(t *testing.T) {
	badKey := assistantwire.OnboardPresetSetting{Key: "modules", Value: assistantwire.OnboardPresetBoolean(true)}
	badValue := assistantwire.OnboardPresetSetting{Key: assistantwire.OnboardPresetKeySupervisionMode, Value: assistantwire.OnboardPresetText("everything")}
	duplicate := assistantwire.OnboardPresetSetting{Key: assistantwire.OnboardPresetKeySupervisionMode, Value: assistantwire.OnboardPresetText("off")}
	for name, request := range map[string]assistantwire.OnboardPresetRequest{
		"unknown preset": {Preset: "unknown"},
		"module key":     {Preset: assistantwire.OnboardPresetIDDaily, Changes: []assistantwire.OnboardPresetSetting{badKey}},
		"feature key": {Preset: assistantwire.OnboardPresetIDDaily, Changes: []assistantwire.OnboardPresetSetting{
			{Key: assistantwire.OnboardPresetsFeatureKey, Value: assistantwire.OnboardPresetBoolean(true)},
		}},
		"bad value": {Preset: assistantwire.OnboardPresetIDDaily, Changes: []assistantwire.OnboardPresetSetting{badValue}},
		"duplicate": {Preset: assistantwire.OnboardPresetIDDaily, Changes: []assistantwire.OnboardPresetSetting{duplicate, duplicate}},
		"key outside preset": {Preset: assistantwire.OnboardPresetIDDaily, Changes: []assistantwire.OnboardPresetSetting{
			{Key: assistantwire.OnboardPresetKeyReadOnlyMode, Value: assistantwire.OnboardPresetText("sandbox")},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			store := newMemoryStore(true)
			before := store.snapshot()
			if _, err := onboardpreset.Preview(context.Background(), store, request); !errors.Is(err, onboardpreset.ErrInvalid) {
				t.Fatalf("Preview error = %v, want invalid", err)
			}
			if _, err := onboardpreset.Apply(context.Background(), store, request); !errors.Is(err, onboardpreset.ErrInvalid) {
				t.Fatalf("Apply error = %v, want invalid", err)
			}
			if store.writeCount() != 0 || !bytes.Equal(before, store.snapshot()) {
				t.Fatal("invalid request changed settings")
			}
		})
	}
}

func TestMalformedStoredStateFailsClosed(t *testing.T) {
	store := newMemoryStore(true)
	store.values[assistantwire.OnboardPresetsFeatureKey] = assistantwire.OnboardPresetText("true")
	request := assistantwire.OnboardPresetRequest{Preset: assistantwire.OnboardPresetIDDaily}
	if _, err := onboardpreset.Preview(context.Background(), store, request); !errors.Is(err, onboardpreset.ErrUnavailable) {
		t.Fatalf("text feature flag error = %v", err)
	}
	store = newMemoryStore(true)
	store.values[string(assistantwire.OnboardPresetKeyWorkspacePreference)] = assistantwire.OnboardPresetValue{}
	if _, err := onboardpreset.Preview(context.Background(), store, request); !errors.Is(err, onboardpreset.ErrUnavailable) {
		t.Fatalf("unknown stored value error = %v", err)
	}
	if store.writeCount() != 0 {
		t.Fatal("malformed stored state caused a write")
	}
}

func TestStoreFailuresDoNotReportSuccess(t *testing.T) {
	request := assistantwire.OnboardPresetRequest{Preset: assistantwire.OnboardPresetIDDaily}
	store := newMemoryStore(true)
	store.getErr = errors.New("read failed")
	if _, err := onboardpreset.Preview(context.Background(), store, request); err == nil {
		t.Fatal("read failure was ignored")
	}
	store = newMemoryStore(true)
	store.putErr = errors.New("write failed")
	response, err := onboardpreset.Apply(context.Background(), store, request)
	if err == nil || response.Applied {
		t.Fatalf("write failure returned success: %+v, %v", response, err)
	}
}
