package settings

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type copyTestHost struct {
	mainTasksQuiet *bool
	writes, relays int
}

func (h *copyTestHost) CopyManager() assistantwire.ManagerID { return "m-010203" }
func (h *copyTestHost) ReadCopyPreferences(context.Context) (CopyPreferences, error) {
	return CopyPreferences{
		assistantwire.CopyMainTasksQuiet: BindCopyPreference(&h.mainTasksQuiet, h.mainTasksQuiet == nil || *h.mainTasksQuiet),
	}, nil
}

func (h *copyTestHost) UpdateCopyPreferences(ctx context.Context, edit func(CopyPreferences) error) error {
	profile, _ := h.ReadCopyPreferences(ctx)
	if err := edit(profile); err != nil {
		return err
	}
	h.writes++
	return nil
}

func (*copyTestHost) CopySettingsChanged(context.Context) {}

func (h *copyTestHost) RelayCopyTarget(context.Context, assistantwire.SettingsCopyRelay) (assistantwire.SettingsCopyOutcome, error) {
	h.relays++
	return assistantwire.SettingsCopyOutcome{}, errors.New("unexpected relay")
}

func TestSettingsCopyRejectsNonportableKeys(t *testing.T) {
	h := &copyTestHost{}
	mux := http.NewServeMux()
	CopyRoutes(func(route string, f http.HandlerFunc) { mux.Handle(route, f) }, h)
	for _, key := range []assistantwire.SettingsCopyKey{
		"token", "hub_token", "api_key", "provider_credentials", "mail.accounts", "secret_handoffs",
		"default_permission_mode", "owner_reply_approval", "extension_owners", "standing_grants",
		"machine_id", "cwd", "claude_dirs", "task_workspace_preference", "owner_aliases", "avatar",
		"notes", "settings_v2", "future_setting",
	} {
		t.Run(string(key), func(t *testing.T) {
			for _, preview := range []bool{true, false} {
				path, targets := "/api/v1/assistant/settings/copy/preview", `[{"manager":"m-020304"}]`
				if !preview {
					path, targets = "/api/v1/assistant/settings/copy", `[{"manager":"m-020304","revision":"reviewed"}],"source_revision":"reviewed"`
				}
				w := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"keys":["main_tasks_quiet","`+string(key)+`"],"targets":`+targets+`}`))
				r.Header.Set(assistantwire.RoleHeader, "full")
				r.Header.Set(assistantwire.ManagerHeader, string(h.CopyManager()))
				r.Header.Set(assistantwire.SettingsCopyProofHeader, "proof")
				mux.ServeHTTP(w, r)
				if w.Code != http.StatusBadRequest {
					t.Fatalf("%s returned %d %s", path, w.Code, w.Body)
				}
			}
			out, err := CopyTargetHandler(h)(t.Context(), assistantwire.SettingsCopyEdit{
				Apply: true, Values: []assistantwire.SettingsCopyValue{{Key: assistantwire.CopyMainTasksQuiet}, {Key: key}}, Revision: "reviewed",
			})
			if err != nil || out.Status != assistantwire.SettingsCopyDenied || h.relays != 0 || h.writes != 0 || h.mainTasksQuiet != nil {
				t.Fatalf("unsupported key reached a target or write: %+v, %v", out, err)
			}
		})
	}
}

func TestSettingsCopyTargetRechecksSavedValues(t *testing.T) {
	h := &copyTestHost{}
	change := CopyTargetHandler(h)
	edit := assistantwire.SettingsCopyEdit{Values: []assistantwire.SettingsCopyValue{{Key: assistantwire.CopyMainTasksQuiet, Value: false}}}
	call := func(want assistantwire.SettingsCopyStatus) assistantwire.SettingsCopyOutcome {
		t.Helper()
		out, err := change(t.Context(), edit)
		if err != nil || out.Status != want {
			t.Fatalf("target = %+v, %v, want %s", out, err, want)
		}
		return out
	}
	preview := call(assistantwire.SettingsCopyOK)
	if preview.Revision == "" || !slices.Equal(preview.ChangedKeys, []assistantwire.SettingsCopyKey{assistantwire.CopyMainTasksQuiet}) || h.mainTasksQuiet != nil || h.writes != 0 {
		t.Fatalf("preview = %+v, saved = %v, writes = %d", preview, h.mainTasksQuiet, h.writes)
	}
	edit.Apply, edit.Revision = true, preview.Revision
	h.mainTasksQuiet = new(true) // The explicit write resolves to the old default but still changes the revision.
	call(assistantwire.SettingsCopyConflict)
	if h.writes != 0 || !*h.mainTasksQuiet {
		t.Fatal("a conflicting target was written")
	}
	edit.Revision = ""
	call(assistantwire.SettingsCopyConflict) // A target that recovered after preview has no approved before-image.
	edit.Apply = false
	edit.Revision = call(assistantwire.SettingsCopyOK).Revision
	edit.Apply = true
	if out := call(assistantwire.SettingsCopyOK); len(out.ChangedKeys) != 1 || h.writes != 1 || *h.mainTasksQuiet {
		t.Fatalf("copy = %+v, saved = %v, writes = %d", out, h.mainTasksQuiet, h.writes)
	}
	if out := call(assistantwire.SettingsCopyOK); len(out.ChangedKeys) != 0 || h.writes != 1 {
		t.Fatalf("retry = %+v, writes = %d", out, h.writes)
	}
}
