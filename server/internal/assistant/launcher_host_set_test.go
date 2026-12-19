//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// A computer with several engines enabled (an engine set, docs/integrations/engines.md "Host sets", #19313): New Agent
// asks for the launchers of the host a start opens in (?host=), and a start is fitted to that host, whichever of the
// set is the default.

// hostSetHub: sbox enables Orca and Paseo, def its default. Its login shell has codex, krcc and traex; Paseo's providers
// are claude-sub, codex-cpa and krcc.
func hostSetHub(t *testing.T, def string) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.sessions["sbox"] = nil
	f.devices = []Device{
		{ID: "server", Name: "server", Home: "/home/me", Online: true, Reachable: true},
		{ID: "sbox", Name: "sbox", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0", Engine: def},
	}
	f.zshrc = map[string][]proto.Launcher{"sbox": {{Name: "codex", Agent: "codex", Source: "zshrc"}, {Name: "krcc", Source: "zshrc"}, {Name: "traex", Agent: "traex", Source: "zshrc"}}}
	f.hostLaunchers = map[string][]proto.Launcher{"sbox": {
		{Name: "claude-sub", Source: "paseo"}, {Name: "codex-cpa", Source: "paseo", Agent: "codex", PromptOptional: true}, {Name: "krcc", Source: "paseo"},
	}}
	s := newServiceOn(t, f, &profileTaskStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}})
	return s, f
}

func TestNewAgentStartFitsTheStartsHost(t *testing.T) {
	start := func(t *testing.T, s *Service, params map[string]any) (map[string]any, error) {
		t.Helper()
		params["cwd"] = "/home/me/code"
		return s.AgentStartParams(context.Background(), AgentStartParams{MachineID: "sbox", Params: params, Lang: "en"})
	}
	t.Run("orca default", func(t *testing.T) {
		s, _ := hostSetHub(t, proto.EngineOrca)
		// In the terminal the shell's codex runs as picked.
		for _, host := range []string{"", proto.EngineOrca} {
			if p, err := start(t, s, map[string]any{"launcher": "codex", "host": host}); err != nil || p["launcher"] != "codex" {
				t.Fatalf("host %q: %v %v", host, p, err)
			}
		}
		// Open in Paseo: Paseo has no codex, so its provider of the same kind runs; one with none of its kind is refused.
		if p, err := start(t, s, map[string]any{"launcher": "codex", "host": proto.EnginePaseo}); err != nil || p["launcher"] != "codex-cpa" {
			t.Fatalf("codex in Paseo: %v %v", p, err)
		}
		if p, err := start(t, s, map[string]any{"launcher": "traex", "host": proto.EnginePaseo}); err == nil {
			t.Fatalf("traex in Paseo was not refused: %v", p)
		}
	})
	t.Run("paseo default", func(t *testing.T) {
		s, _ := hostSetHub(t, proto.EnginePaseo)
		if p, err := start(t, s, map[string]any{"launcher": "traex"}); err == nil {
			t.Fatalf("traex in the default Paseo was not refused: %v", p)
		}
		// Open in Orca or herdr: the terminal runs the shell's launchers, whatever the default.
		for _, host := range []string{proto.EngineOrca, proto.EngineHerdr} {
			if p, err := start(t, s, map[string]any{"launcher": "traex", "host": host}); err != nil || p["launcher"] != "traex" {
				t.Fatalf("traex in %s: %v %v", host, p, err)
			}
			if p, err := start(t, s, map[string]any{"launcher": "codex", "host": host}); err != nil || p["launcher"] != "codex" {
				t.Fatalf("codex in %s: %v %v", host, p, err)
			}
		}
	})
}
