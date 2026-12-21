package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/settingshape"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

type profileDigestStore struct{ *platformtest.MemStore }

func (store profileDigestStore) SettingsWithAttentionDigest(ctx context.Context, key string, out any) (*int, error) {
	if _, err := store.Setting(ctx, key, out); err != nil {
		return nil, err
	}
	var minutes *int
	_, err := store.Setting(ctx, "test.digest", &minutes)
	return minutes, err
}

func (store profileDigestStore) PutAttentionDigest(ctx context.Context, minutes int) error {
	return store.PutSetting(ctx, "test.digest", minutes)
}

func (store profileDigestStore) PutSettingsWithAttentionDigest(ctx context.Context, values map[string]any, minutes int) error {
	values["test.digest"] = minutes
	return store.PutSettings(ctx, values)
}

func TestProfilePreservesOnlyStoredMembers(t *testing.T) {
	const future = `{"steps":[null,false,9007199254740993],"mode":"keep"}`
	for _, test := range []struct {
		name, patch string
		digest      int
		retention   taskworkspace.Retention
	}{
		{"ordinary", "", 0, ""},
		{"digest", `,"todos_v2_digest_window_minutes":60`, 60, ""},
		{"retention", `,"workspace_cleanup_retention":"168h"`, 0, "168h"},
		{"both", `,"workspace_cleanup_retention":"168h","todos_v2_digest_window_minutes":60`, 60, "168h"},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &platformtest.MemStore{}
			var backend assistant.Store = store
			if test.digest != 0 {
				store.SetRaw("test.digest", []byte("30"))
				backend = profileDigestStore{store}
			}
			service := newBatchService(t, newBatchTestHub("en", false), backend)
			request := func(method, body string) map[string]json.RawMessage {
				t.Helper()
				response := assistantHTTPRequest(t, service, method, "/api/v1/assistant", "assistant", "full", body)
				var view map[string]json.RawMessage
				if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil {
					t.Fatalf("%s: %d %s", method, response.Code, response.Body)
				}
				for _, key := range []string{"future_policy", "retired_choice", "client_only"} {
					if _, found := view[key]; found {
						t.Errorf("%s exposed %s", method, key)
					}
				}
				return view
			}
			request(http.MethodGet, "")
			store.SetRaw("assistant", []byte(`{"notes":"before","retired_choice":false,"future_policy":`+future+`}`))
			request(http.MethodPut, `{"notes":"edited","future_policy":null,"client_only":true`+test.patch+`}`)
			if view := request(http.MethodGet, ""); string(view["notes"]) != `"edited"` {
				t.Fatalf("cached notes = %s", view["notes"])
			}
			var saved map[string]json.RawMessage
			if _, err := store.Setting(t.Context(), "assistant", &saved); err != nil {
				t.Fatal(err)
			}
			if string(saved["future_policy"]) != future || string(saved["retired_choice"]) != "false" || saved["client_only"] != nil ||
				string(saved["notes"]) != `"edited"` || saved["todos_v2_digest_window_minutes"] != nil {
				t.Fatalf("unexpected persisted profile: %s", saved)
			}
			var digest int
			if _, err := store.Setting(t.Context(), "test.digest", &digest); err != nil || digest != test.digest {
				t.Fatalf("digest = %d, want %d: %v", digest, test.digest, err)
			}
			var retention taskworkspace.RetentionSetting
			if _, err := store.Setting(t.Context(), taskworkspace.RetentionSettingKey, &retention); err != nil || retention.Override != test.retention {
				t.Fatalf("retention = %s, want %s: %v", retention.Override, test.retention, err)
			}
		})
	}
}

func TestProfileUpgradeEditRollback(t *testing.T) {
	type newerProfile struct {
		assistant.Settings
		Future []int64 `json:"future_policy"`
	}
	store := &platformtest.MemStore{}
	store.SetRaw("assistant", []byte(`{"machine_id":"server","launcher":"claude","tasks_kernel":false,"settings_v2":true,"todos_v2":false,"integrations_v2":true,"retired_choice":false}`))
	var upgrade settingshape.Preserving[newerProfile]
	if _, err := store.Setting(t.Context(), "assistant", &upgrade); err != nil {
		t.Fatal(err)
	}
	next := upgrade.Value()
	next.Future, next.Timezone = []int64{42, 9007199254740993}, "UTC"
	if err := store.PutSetting(t.Context(), "assistant", upgrade.With(next)); err != nil {
		t.Fatal(err)
	}
	raw, _ := store.Raw("assistant")
	if err := settingshape.CheckRoundTrip[assistant.Settings](raw); err != nil {
		t.Fatal(err)
	}
	older := newBatchService(t, newBatchTestHub("en", false), store)
	response := assistantHTTPRequest(t, older, http.MethodPut, "/api/v1/assistant", "assistant", "full", `{"notes":"after rollback"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("rollback save: %d %s", response.Code, response.Body)
	}
	var restored settingshape.Preserving[newerProfile]
	if _, err := store.Setting(t.Context(), "assistant", &restored); err != nil {
		t.Fatal(err)
	}
	next.Notes = new("after rollback")
	if want := upgrade.With(next); !reflect.DeepEqual(restored, want) {
		gotJSON, _ := store.Raw("assistant")
		wantJSON, err := json.Marshal(want)
		t.Fatalf("rollback changed unrelated settings: got %s, want %s (encode: %v)", gotJSON, wantJSON, err)
	}
}

// A rollback writer knows only notes. Each handoff decodes the persisted
// JSON again so no in-memory copy can hide a lost field or rounded integer.
func TestMenuRollingProfile(t *testing.T) {
	type legacy struct {
		Notes string `json:"notes"`
	}
	type current = settingshape.Preserving[assistant.Settings]
	store := new(g.Store)
	const key = settings.ProfileKey
	// A patch with extra client keys follows the mixed writer, which
	// resolves the selected machine against the manager's inventory.
	g.Put(t, store, key, json.RawMessage(`{"machine_id":"default-machine","launcher":"claude","timezone":"UTC","pinned_directions_migrated":true,
		"future_policy":{"id":9007199254740993,"choices":[null,false,{"limit":9223372036854775807}]},"retired":false}`))
	initial := g.Read[current](t, store, key)
	want := initial.Value()
	check := func() {
		t.Helper()
		if got := g.Read[current](t, store, key); !reflect.DeepEqual(got, initial.With(want)) {
			t.Fatalf("profile after handoff = %s, want %s", g.JSON(t, got), g.JSON(t, initial.With(want)))
		}
	}
	editOld := func(notes string) {
		t.Helper()
		old := g.Read[settingshape.Preserving[legacy]](t, store, key)
		g.Put(t, store, key, old.With(legacy{Notes: notes}))
		want.Notes = &notes
		check()
	}
	s, _ := menuService(store)
	new(g.Trace).Do(t, s, "PUT", g.Root, `{"main_context_menu":false}`, 200)
	want.MainContextMenu = w.LabOff
	check()
	editOld("older writer")
	restarted, _ := menuService(store)
	out := new(g.Trace).Do(t, restarted, "PATCH", g.Root, `{"main_context_menu":true,"expected_ui_labs":{"main_context_menu":false},"future_policy":null,"client_only":true}`, 200)
	var reply map[string]json.RawMessage
	if json.Unmarshal(out.Body.Bytes(), &reply) != nil || reply["client_only"] != nil || reply["future_policy"] != nil {
		t.Fatal("unknown fields in response")
	}
	want.MainContextMenu = w.LabOn
	check()
	new(g.Trace).Do(t, restarted, "PATCH", g.Root, `{"main_context_menu":null,"expected_ui_labs":{"main_context_menu":true}}`, 200)
	want.MainContextMenu = w.LabUnset
	check()
	editOld("rollback")
}
