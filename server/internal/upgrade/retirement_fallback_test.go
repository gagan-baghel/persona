package upgrade

import (
	"os"
	"strings"
	"testing"
)

func TestRetirementFallbackConsumersRealLedger(t *testing.T) {
	raw, err := os.ReadFile("testdata/retirements.json")
	if err != nil {
		t.Fatal(err)
	}
	l, err := decodeRetirements(raw)
	if err != nil {
		t.Fatal(err)
	}
	// The scoped field is additive: the locked inventory is unchanged.
	if len(l.Items) != 101 {
		t.Fatalf("items = %d, want 101", len(l.Items))
	}
	if len(l.Keep) != 41 {
		t.Fatalf("keep targets = %d, want 41", len(l.Keep))
	}
	for _, id := range []string{"assistant.legacy-todos-get", "assistant.legacy-todos-post"} {
		r := l.byID(id)
		if r.ID == "" {
			t.Fatalf("missing %s", id)
		}
		if len(r.FallbackConsumers) != 1 {
			t.Fatalf("%s: want one fallback consumer, got %+v", id, r.FallbackConsumers)
		}
		f := r.FallbackConsumers[0]
		if f.MinSupportedHubProtocol != 1 || f.Match != "route" {
			t.Fatalf("%s: unexpected fallback window %+v", id, f)
		}
	}
}

func TestRetirementFallbackConsumersValidation(t *testing.T) {
	withFallback := func(body string) string {
		// Insert at the item-level evidence array (the requires block also has
		// an "evidence" key), identified by its object entries.
		return strings.Replace(retirementFixture, `"evidence": [{"check"`,
			body+`, "evidence": [{"check"`, 1)
	}
	cases := []struct {
		name string
		json string
		want string
	}{
		{
			name: "zero window is rejected",
			json: withFallback(`"fallback_consumers":[{"match":"literal","value":"legacy-flag","min_supported_hub_protocol":0}]`),
			want: "invalid fallback consumer",
		},
		{
			name: "negative window is rejected",
			json: withFallback(`"fallback_consumers":[{"match":"literal","value":"legacy-flag","min_supported_hub_protocol":-1}]`),
			want: "invalid fallback consumer",
		},
		{
			name: "invalid selector is rejected",
			json: withFallback(`"fallback_consumers":[{"match":"bogus","value":"x","min_supported_hub_protocol":1}]`),
			want: "invalid fallback consumer",
		},
		{
			name: "unknown field is rejected",
			json: withFallback(`"fallback_consumers":[{"match":"literal","value":"legacy-flag","min_hub_protocol":1}]`),
			want: "unknown field",
		},
		{
			name: "legal window decodes",
			json: withFallback(`"fallback_consumers":[{"match":"route","value":"GET /api/v1/todos","min_supported_hub_protocol":1}]`),
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, err := decodeRetirements([]byte(tc.json))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("legal fallback rejected: %v", err)
				}
				if len(l.Items[0].FallbackConsumers) != 1 {
					t.Fatalf("fallback not decoded: %+v", l.Items[0].FallbackConsumers)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

// A removed server Provider must not be blocked by client literals that are
// declared legacy-Hub fallbacks inside a legal protocol window.
func TestRetirementFallbackProtectsInWindow(t *testing.T) {
	l := exampleLedger(t)
	r := &l.Items[0]
	r.State, r.RemovedIn = "removed", "v1.1.0"
	r.FallbackConsumers = []fallbackConsumer{{
		selector:                selector{Match: "route", Value: "GET /api/v1/todos"},
		MinSupportedHubProtocol: 1,
	}}
	// The Provider file is gone (server deleted the route); only a client
	// fallback literal remains.
	tree := retirementTree{
		"apple/Shared/LegacyFallback.swift": {text: "let response = try await request(\"GET\", \"/api/v1/todos\")\n"},
	}
	policy := releasePolicy{MinClientProtocol: 2, Protocol: 1, RecommendedBridge: "v0.20.0"}
	if err := l.audit(tree, policy, nil); err != nil {
		t.Fatalf("in-window fallback must not block removal: %v", err)
	}
}

// The same literal is still a strict residual when the window is closed or
// when no fallback declaration covers it.
func TestRetirementFallbackWindowClosedBlocks(t *testing.T) {
	clientTree := retirementTree{
		"apple/Shared/LegacyFallback.swift": {text: "let response = try await request(\"GET\", \"/api/v1/todos\")\n"},
	}
	for _, tc := range []struct {
		name   string
		policy releasePolicy
		fb     []fallbackConsumer
	}{
		{
			name:   "declared floor ahead of current protocol",
			policy: releasePolicy{MinClientProtocol: 2, Protocol: 1, RecommendedBridge: "v0.20.0"},
			fb:     []fallbackConsumer{{selector: selector{Match: "route", Value: "GET /api/v1/todos"}, MinSupportedHubProtocol: 2}},
		},
		{
			name:   "no fallback declaration",
			policy: releasePolicy{MinClientProtocol: 2, Protocol: 1, RecommendedBridge: "v0.20.0"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := exampleLedger(t)
			r := &l.Items[0]
			r.State, r.RemovedIn = "removed", "v1.1.0"
			r.FallbackConsumers = tc.fb
			err := l.audit(clientTree, tc.policy, nil)
			if err == nil || !strings.Contains(err.Error(), "removal blocked") {
				t.Fatalf("closed/absent window must block removal, got %v", err)
			}
		})
	}
}

// An undeclared residual consumer is blocked even when another literal is a
// protected fallback. The protection is location-scoped, not a blanket pardon.
func TestRetirementUndeclaredResidualStillBlocked(t *testing.T) {
	l := exampleLedger(t)
	r := &l.Items[0]
	r.State, r.RemovedIn = "removed", "v1.1.0"
	r.FallbackConsumers = []fallbackConsumer{{
		selector:                selector{Match: "route", Value: "GET /api/v1/todos"},
		MinSupportedHubProtocol: 1,
	}}
	// Add a second consumer pattern that no fallback entry covers.
	r.Consumers = append(r.Consumers, selector{Match: "literal", Value: "legacy-residual-token"})
	tree := retirementTree{
		"apple/Shared/LegacyFallback.swift": {text: "let response = try await request(\"GET\", \"/api/v1/todos\")\n"},
		"scripts/legacy-scan.sh":            {text: "echo legacy-residual-token\n"},
	}
	policy := releasePolicy{MinClientProtocol: 2, Protocol: 1, RecommendedBridge: "v0.20.0"}
	err := l.audit(tree, policy, nil)
	if err == nil {
		t.Fatal("undeclared residual consumer must still block")
	}
	if !strings.Contains(err.Error(), "legacy-scan.sh") {
		t.Fatalf("error must name the undeclared residual location, got %v", err)
	}
}

// For a still-deprecated item with complete evidence, an undeclared hit takes
// the dedicated residual-consumer branch; a fully fallback-covered tree passes.
func TestRetirementDeprecatedResidualBranch(t *testing.T) {
	provider := "server/internal/list.go"
	providerSrc := `package example
const list = "GET /api/v1/todos"`
	covered := retirementTree{
		provider:                            {text: providerSrc},
		"apple/Shared/LegacyFallback.swift": {text: "request(\"GET\", \"/api/v1/todos\")\n"},
	}
	policy := releasePolicy{MinClientProtocol: 2, Protocol: 1, RecommendedBridge: "v0.20.0"}

	t.Run("fallback covered passes", func(t *testing.T) {
		l := exampleLedger(t)
		l.Items[0].FallbackConsumers = []fallbackConsumer{{
			selector:                selector{Match: "route", Value: "GET /api/v1/todos"},
			MinSupportedHubProtocol: 1,
		}}
		if err := l.audit(covered, policy, nil); err != nil {
			t.Fatalf("covered fallback must pass: %v", err)
		}
	})
	t.Run("extra undeclared hit blocks", func(t *testing.T) {
		l := exampleLedger(t)
		l.Items[0].FallbackConsumers = []fallbackConsumer{{
			selector:                selector{Match: "route", Value: "GET /api/v1/todos"},
			MinSupportedHubProtocol: 1,
		}}
		tree := covered
		tree["scripts/extra.sh"] = retirementSource{text: "curl legacy-residual-token\n"}
		l.Items[0].Consumers = append(l.Items[0].Consumers, selector{Match: "literal", Value: "legacy-residual-token"})
		err := l.audit(tree, policy, nil)
		if err == nil || !strings.Contains(err.Error(), "residual consumers") {
			t.Fatalf("want residual consumers error, got %v", err)
		}
	})
}

func TestFallbackWindowPredicate(t *testing.T) {
	p := releasePolicy{Protocol: 2}
	for _, tc := range []struct {
		min  int
		want bool
	}{{1, true}, {2, true}, {3, false}, {0, false}, {-1, false}} {
		if got := fallbackWindowActive(tc.min, p); got != tc.want {
			t.Errorf("fallbackWindowActive(%d, Protocol=2)=%v want %v", tc.min, got, tc.want)
		}
	}
}
