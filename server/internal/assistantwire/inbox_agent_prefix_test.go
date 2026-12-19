package assistantwire

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestAsksAgentDefaultAndCustomPrefixes(t *testing.T) {
	t.Run("default /agent rules", func(t *testing.T) {
		for _, text := range []string{
			"/agent",
			"/agent check build",
			"  /AGENT: check build",
			"/agent：check build",
			"/agent\ncheck build",
			"/agent\tcheck build",
			"@Alice /agent check build",
			"@Alice @Bob /AGENT: check",
		} {
			if !AsksAgent(text) {
				t.Errorf("AsksAgent(%q) = false, want true", text)
			}
		}
		for _, text := range []string{
			"",
			"   ",
			"hello /agent",
			"/agents check build",
			"/agentx",
			"@Alice",
			"@ /agent check",
		} {
			if AsksAgent(text) {
				t.Errorf("AsksAgent(%q) = true, want false", text)
			}
		}
	})

	t.Run("custom primary alias route non-slash and symbol prefixes", func(t *testing.T) {
		prefixes := []string{"/ask", ">>", "/ai", "ai2", "助手"}
		for _, text := range []string{
			"/ask check",
			"/ASK: check",
			"/ask：check",
			"/ask\ncheck",
			"/ask",
			"@Alice /ask check",
			">>check directly",
			">> check with space",
			">>",
			">>>triple",
			"@Alice @Bob >>check",
			"/ai summarize",
			"/AI: summarize",
			"AI2 check",
			"ai2:check",
			"助手 看看",
			"助手：看看",
			"助手",
		} {
			if !AsksAgentWith(text, prefixes) {
				t.Errorf("AsksAgentWith(%q, %v) = false, want true", text, prefixes)
			}
		}
		for _, text := range []string{
			"ordinary reply",
			"/askx check",
			"/ask2 check",
			"/aix check",
			"ai20 check",
			"ai2x check",
			"助手们看看",
			"hello >> world",
			"/agent check", // not in custom prefix set
		} {
			if AsksAgentWith(text, prefixes) {
				t.Errorf("AsksAgentWith(%q, %v) = true, want false", text, prefixes)
			}
		}
	})

	t.Run("empty or whitespace-only prefix list falls back to default", func(t *testing.T) {
		for _, list := range [][]string{nil, {}, {"", "   "}} {
			if !AsksAgentWith("/agent check", list) {
				t.Errorf("AsksAgentWith(/agent check, %v) = false, want true", list)
			}
			if AsksAgentWith("/ask check", list) {
				t.Errorf("AsksAgentWith(/ask check, %v) = true, want false", list)
			}
		}
	})
}

func TestParseAgentPrefixConfig(t *testing.T) {
	t.Run("disabled or absent returns inactive", func(t *testing.T) {
		for _, tc := range []struct {
			name             string
			saved, effective string
		}{
			{"empty", "", ""},
			{"null", "null", "null"},
			{"empty object", "{}", `{"agent":false,"agent_prefix":"/agent"}`},
			{"agent off with custom prefix", `{"agent":false,"agent_prefix":"/ask","agent_prefix_aliases":[">>"]}`, `{"agent":false,"agent_prefix":"/ask","agent_prefix_aliases":[">>"]}`},
			{"prefix trigger off", `{"agent":true,"agent_prefix":"/ask","agent_trigger_prefix":false}`, `{"agent":true,"agent_prefix":"/ask","agent_trigger_prefix":false}`},
		} {
			prefixes, active, err := ParseAgentPrefixConfig(json.RawMessage(tc.saved), json.RawMessage(tc.effective))
			if err != nil || active || len(prefixes) != 0 {
				t.Errorf("%s: got (%v, %v, %v), want (nil, false, nil)", tc.name, prefixes, active, err)
			}
		}
	})

	t.Run("active with primary aliases and routes", func(t *testing.T) {
		raw := json.RawMessage(`{
			"agent": true,
			"agent_prefix": " /ask ",
			"agent_prefix_aliases": [">>", "/ASK", "助手"],
			"agent_prefix_routes": [
				"/ai=main",
				"/cx=target=conversation,launcher=codex",
				">>=target=main",
				" /fast = target=session,launcher=fast "
			]
		}`)
		prefixes, active, err := ParseAgentPrefixConfig(raw, raw)
		if err != nil || !active {
			t.Fatalf("got (%v, %v, %v), want active", prefixes, active, err)
		}
		want := []string{"/fast", "/ask", "/ai", "/cx", "助手", ">>"}
		if !slices.Equal(prefixes, want) {
			t.Fatalf("prefixes = %v, want %v", prefixes, want)
		}
	})

	t.Run("structured object entries in agent_prefix_routes", func(t *testing.T) {
		raw := json.RawMessage(`{
			"agent": true,
			"agent_prefix": "/ask",
			"agent_prefix_routes": [
				{"prefix": "/main", "target": "main"},
				{"prefix": " /work ", "target": "session", "launcher": "synth-gw", "model": "synth-m1"},
				"/legacy=target=conversation,launcher=synth-gw"
			]
		}`)
		prefixes, active, err := ParseAgentPrefixConfig(raw, raw)
		if err != nil || !active {
			t.Fatalf("got (%v, %v, %v), want active", prefixes, active, err)
		}
		want := []string{"/legacy", "/main", "/work", "/ask"}
		if !slices.Equal(prefixes, want) {
			t.Fatalf("prefixes = %v, want %v", prefixes, want)
		}
	})

	t.Run("default primary when agent_prefix empty or omitted", func(t *testing.T) {
		raw := json.RawMessage(`{"agent": true, "agent_prefix": "  ", "agent_prefix_aliases": [">>"]}`)
		prefixes, active, err := ParseAgentPrefixConfig(raw, raw)
		if err != nil || !active {
			t.Fatalf("got (%v, %v, %v), want active", prefixes, active, err)
		}
		want := []string{"/agent", ">>"}
		if !slices.Equal(prefixes, want) {
			t.Fatalf("prefixes = %v, want %v", prefixes, want)
		}
	})

	t.Run("older extension config without aliases routes or trigger switch", func(t *testing.T) {
		raw := json.RawMessage(`{"agent": true, "agent_prefix": "/ask"}`)
		prefixes, active, err := ParseAgentPrefixConfig(raw, raw)
		if err != nil || !active || !slices.Equal(prefixes, []string{"/ask"}) {
			t.Fatalf("got (%v, %v, %v), want ([/ask], true, nil)", prefixes, active, err)
		}
	})

	t.Run("malformed saved config returns error even when effective has schema defaults", func(t *testing.T) {
		defaults := json.RawMessage(`{"agent":false,"agent_prefix":"/agent"}`)
		for _, bad := range []string{
			`{corrupt`,
			`[]`,
			`"string"`,
			`{"agent":"yes"}`,
			`{"agent":true,"agent_prefix":123}`,
			`{"agent":true,"agent_prefix_aliases":">>"}`,
			`{"agent":true,"agent_prefix_routes":{"a":"b"}}`,
			`{"agent":true,"agent_trigger_prefix":"off"}`,
		} {
			if prefixes, active, err := ParseAgentPrefixConfig(json.RawMessage(bad), defaults); err == nil {
				t.Errorf("saved=%s: got (%v, %v, nil), want error", bad, prefixes, active)
			}
		}
	})
}
