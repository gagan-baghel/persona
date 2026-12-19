package models

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestExternalUnavailableUsesExistingProjection(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*proto.Launcher)
	}{
		{"credentials missing", func(l *proto.Launcher) { l.External.CredentialState = "missing" }},
		{"adapter unavailable", func(l *proto.Launcher) { l.External.UnavailableCode = "adapter_not_configured" }},
		{"SDK only", func(l *proto.Launcher) { l.External.Capabilities.Runtimes = []string{"agentsdk"} }},
		{"not an assistant engine", func(l *proto.Launcher) { l.External.Engine = "another-engine" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, l := externalPickFixtureM8(t)
			tc.edit(&l)
			setExternalAdvertisementM8(f, l)
			r := appRequestM8(t, s, "GET", "/api/v1/machines/server/launchers?purpose=assistant", "", "en")
			var out struct {
				Launchers   []assistantwire.ConfiguredLauncher `json:"launchers"`
				Unavailable []UnavailableLauncher              `json:"unavailable"`
			}
			if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil {
				t.Fatalf("directory: %d %s", r.Code, r.Body.String())
			}
			if slices.ContainsFunc(out.Launchers, func(x assistantwire.ConfiguredLauncher) bool { return x.Name == l.Name }) {
				t.Fatal("unavailable external connection stayed selectable")
			}
			i := slices.IndexFunc(out.Unavailable, func(x UnavailableLauncher) bool { return x.Name == l.Name })
			if i < 0 || out.Unavailable[i].DisplayName != l.External.Name || out.Unavailable[i].Reason == "" || out.Unavailable[i].Code == "" {
				t.Fatalf("unavailable source lost its reason/name: %s", r.Body.String())
			}
		})
	}
}

func TestExternalDirectoryNameStaysTheSameWhenUnavailable(t *testing.T) {
	s, f, l := externalPickFixtureM8(t)
	l.DisplayName = "Another display label"
	for _, available := range []bool{true, false} {
		if !available {
			external := *l.External
			external.CredentialState = "missing"
			l.External = &external
		}
		setExternalAdvertisementM8(f, l)
		r := appRequestM8(t, s, "GET", "/api/v1/machines/server/launchers?purpose=assistant&refresh=1", "", "en")
		var out struct {
			Launchers   []assistantwire.ConfiguredLauncher `json:"launchers"`
			Unavailable []UnavailableLauncher              `json:"unavailable"`
		}
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil {
			t.Fatalf("directory: %d %s", r.Code, r.Body.String())
		}
		name := ""
		if available {
			for _, item := range out.Launchers {
				if item.Name == l.Name {
					name = item.DisplayName
				}
			}
		} else {
			for _, item := range out.Unavailable {
				if item.Name == l.Name {
					name = item.DisplayName
				}
			}
		}
		if name != l.External.Name {
			t.Fatalf("available %v: display name %q, want %q", available, name, l.External.Name)
		}
	}
}

func TestExternalModelListKeepsDirectoryOrderWithoutGuessedModels(t *testing.T) {
	s, f, l := externalPickFixture(t)
	if err := s.PutSetting(t.Context(), LaunchersCustomModelsKey, []CustomModel{{Machine: "server", Launcher: l.Name, Model: "vendor/typed-old"}}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.presets = []assistantwire.LauncherPreset{{ID: "sample/preset", Kind: "launcher", BaseURL: "https://example.invalid",
		Models: []extwire.ProviderModel{{ID: "vendor/guessed"}}}}
	f.mu.Unlock()
	r := request(s, "GET", fmt.Sprintf("/api/v1/machines/server/launchers/%s/models", l.Name), "")
	var res proto.LauncherModels
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &res) != nil || len(res.Models) != len(l.External.Models) {
		t.Fatalf("models: %d %s", r.Code, r.Body.String())
	}
	for i, model := range res.Models {
		if model.ID != l.External.Models[i].ID || model.Name != l.External.Models[i].Name || model.Default != l.External.Models[i].Default {
			t.Fatalf("external model order/identity changed: %+v", res.Models)
		}
	}
}

func TestExternalDirectoryFailureIsNotAHealthyEmptySnapshot(t *testing.T) {
	s, f, l := externalPickFixture(t)
	ordinary := proto.Launcher{Name: "ordinary-before", Source: "path"}
	if err := s.PutSetting(t.Context(), LaunchersZshrcKey, map[string][]proto.Launcher{"server": {ordinary}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncExternalDirectory(t.Context(), f.devices[0], false); err != nil {
		t.Fatal(err)
	}
	f.answerNode(assistantwire.DeviceLaunchersList, func(_ string, _ json.RawMessage) (any, error) {
		return nil, &rpc.Error{Code: "adapter_timeout", Message: "example private adapter diagnostic"}
	})
	if err := s.SyncExternalDirectory(t.Context(), f.devices[0], true); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("source error was hidden or leaked diagnostics: %v", err)
	}
	s.models.ZshrcMu.Lock()
	list := slices.Clone(s.models.Zshrc["server"])
	s.models.ZshrcMu.Unlock()
	if !slices.ContainsFunc(list, func(x proto.Launcher) bool { return x.Name == ordinary.Name }) {
		t.Fatal("a failed external source removed the ordinary last-seen provider")
	}
	for _, item := range list {
		if item.Name == l.Name {
			if item.External == nil || item.External.UnavailableCode != "adapter_timeout" || ExternalLauncherError(item) == nil {
				t.Fatalf("a failed external source remained healthy: %+v", item)
			}
			return
		}
	}
	t.Fatal("the failed source lost its unavailable diagnostic row")
}
