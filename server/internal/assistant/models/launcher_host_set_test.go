package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// listOn is New Agent's list on sbox for query, and the host the manager asked sbox's node for ("" for none).
func listOn(t *testing.T, f *hostM7, query string) (names []string, asked string) {
	t.Helper()
	f.mu.Lock()
	f.launcherListParams = nil
	f.mu.Unlock()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/machines/sbox/launchers"+query, nil)
	w := httptest.NewRecorder()
	f.ServeHTTP(w, req.WithContext(context.Background()))
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", query, w.Code, w.Body)
	}
	var body struct {
		Launchers []struct {
			Name string `json:"name"`
		} `json:"launchers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, l := range body.Launchers {
		names = append(names, l.Name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.launcherListParams {
		if h, _ := p["host"].(string); h != "" {
			asked = h
		}
	}
	return names, asked
}

// ownList: the computer's own launchers (the shell's and plain claude), which a start in a terminal host can run; none
// of Paseo's own providers.
func ownList(names []string) bool {
	return slices.Contains(names, "codex") && slices.Contains(names, "traex") && slices.Contains(names, "claude") &&
		!slices.Contains(names, "claude-sub") && !slices.Contains(names, "codex-cpa")
}

func TestNewAgentListFollowsTheStartsHost(t *testing.T) {
	paseo := []string{"claude-sub", "codex-cpa", "krcc"}
	t.Run("orca default", func(t *testing.T) {
		_, f := hostSetHubM7(t, proto.EngineOrca)
		// No host, or a terminal host of the set (the default one too): the computer's own list, asked with no host, so
		// the default's answer and Open in Orca share one read.
		for _, query := range []string{"", "?host=orca", "?host=herdr", "?purpose=agent.new&host=orca"} {
			names, asked := listOn(t, f, query)
			if !ownList(names) || asked != "" {
				t.Fatalf("%q lists %v (asked the node for host %q)", query, names, asked)
			}
		}
		// Open in Paseo: Paseo's providers alone, in its order, asked for that host.
		if names, asked := listOn(t, f, "?host=paseo"); !slices.Equal(names, paseo) || asked != proto.EnginePaseo {
			t.Fatalf("?host=paseo lists %v (asked %q)", names, asked)
		}
	})
	t.Run("paseo default", func(t *testing.T) {
		_, f := hostSetHubM7(t, proto.EnginePaseo)
		if names, asked := listOn(t, f, ""); !slices.Equal(names, paseo) || asked != proto.EnginePaseo {
			t.Fatalf("the default lists %v (asked %q)", names, asked)
		}
		// Open in Orca (or herdr) on a computer whose default is Paseo: the terminal's list, not Paseo's.
		for _, query := range []string{"?host=orca", "?host=herdr"} {
			names, asked := listOn(t, f, query)
			if !ownList(names) || asked != "" {
				t.Fatalf("%q lists %v (asked the node for host %q)", query, names, asked)
			}
		}
	})
}
