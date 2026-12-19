package models

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAssistantLauncherPickerUsesTargetMachine(t *testing.T) {
	s, f, _ := modelService(t)
	f.sessions["other"] = nil
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "local-only", Source: "zshrc"}},
		"other":  {{Name: "remote-only", Source: "zshrc"}},
	}
	r := request(s, http.MethodGet, "/api/v1/machines/other/launchers?purpose=assistant", "")
	if r.Code != http.StatusOK {
		t.Fatalf("target machine picker: %d %s", r.Code, r.Body.String())
	}
	var out struct {
		Launchers []assistantwire.ConfiguredLauncher `json:"launchers"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range out.Launchers {
		names = append(names, l.Name)
	}
	if !slices.Equal(names, []string{"remote-only"}) {
		t.Fatalf("picker used the current assistant's machine instead of the target: %v", names)
	}
}

// The main chat's picker default says when its model is only its launcher's own default (the purpose names none), so a
// client names what a session started on it answers as; a purpose that names its model does not say so.
func TestAssistantPickerDefaultSaysWhenItFollowsTheLauncher(t *testing.T) {
	s, f, _ := modelService(t)
	f.launcherList = []proto.Launcher{{Name: "claude", Source: "zshrc"}}
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gate", BaseURL: "https://gate.example.com", Model: "claude-opus-5-5"}})
	read := func() map[string]any {
		r := request(s, http.MethodGet, "/api/v1/machines/server/launchers?purpose=assistant", "")
		if r.Code != http.StatusOK {
			t.Fatalf("picker: %d %s", r.Code, r.Body.String())
		}
		var out struct {
			Default map[string]any `json:"default"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Default
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.gate"})
	if d := read(); d["model"] != "claude-opus-5-5" || d["model_source"] != "launcher" {
		t.Fatalf("a launcher's own default = %v", d)
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.gate", Model: "claude-opus-5-5"})
	if d := read(); d["model"] != "claude-opus-5-5" || d["model_source"] != nil {
		t.Fatalf("a purpose naming its model = %v", d)
	}
}
