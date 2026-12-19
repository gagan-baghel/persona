package models

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Each alias of a channel reads "<runtime> · <channel>" in the launcher pickers that list one row per launcher (an
// iPhone's native picker reads display_name only); its ID, which selection and presets use, is unchanged and not shown.
func TestChannelAliasTitleNamesRuntimeAndChannel(t *testing.T) {
	s, f := scopeService(t)
	f.launcherList = []proto.Launcher{{Name: "claude"}}
	var mux http.Handler = f
	ctx := context.Background()
	body := strings.Replace(testChannelM8, `{"base_url"`, `{"display_name":"Team Gateway","base_url"`, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
	want := map[string]string{"gw-claude": "Claude Code · Team Gateway", "gw-codex": "Codex · Team Gateway", "gw-omp": "Oh My Pi · Team Gateway"}
	for _, l := range s.StoredLaunchers(ctx) {
		if got := ChannelAliasTitle(l); got != want[l.Name] {
			t.Errorf("%s: %q, want %q", l.Name, got, want[l.Name])
		}
		if strings.Contains(ChannelAliasTitle(l), l.Name) {
			t.Errorf("%s: title shows the launcher ID", l.Name)
		}
	}
	code, raw := launcherCall(t, mux, "GET", "/api/v1/machines/server/launchers?purpose=assistant", "")
	if code != 200 {
		t.Fatal(code, raw)
	}
	var out struct {
		Launchers []struct {
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
		} `json:"launchers"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, l := range out.Launchers {
		if w, ok := want[l.Name]; ok {
			seen++
			if l.DisplayName != w {
				t.Errorf("picker row %s: %q, want %q", l.Name, l.DisplayName, w)
			}
		}
	}
	if seen == 0 {
		t.Fatalf("no channel alias in the picker: %s", raw)
	}
}
