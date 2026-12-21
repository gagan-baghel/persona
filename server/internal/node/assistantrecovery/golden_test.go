package assistantrecovery

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// This file carries the exact table cases the root node package used to keep for the pure recovery decisions. Moving
// them here is the golden-equivalence evidence for the W5-2 extraction: the inputs and expected outputs are unchanged;
// only the function under test became the package core.

// Golden: assistantRecoverableErrorClasses (assistant_recovery_test.go).
func TestGoldenRecoverableErrorClasses(t *testing.T) {
	for _, tc := range []struct {
		name, result string
		failed, want bool
	}{
		{"safeguards", "API Error: 400 safeguards flagged this message", true, true},
		{"429", "API Error: 429 Too Many Requests", true, true},
		{"subscription 429", "API Error: 429 account_quota_exhausted: Account usage limit reached", true, false},
		{"usage limit text", "API Error: 429 usage_limit_reached", true, false},
		{"rate limit", "API Error: rate_limit_error", true, true},
		{"500", "API Error: 500 internal server error", true, true},
		{"503", "API Error: 503 no eligible upstream", true, true},
		{"529", "API Error: 529 overloaded", true, true},
		{"own 400", "API Error: 400 invalid request", true, false},
		// Its own one resend in a new process, never an ordinary retry or a move to another model (#10365).
		{"tool search refused", "API Error: 400 request is not representable on this edge: ToolSearch is not supported on this endpoint (defer_loading:true, tool_search_*, tool_reference)", true, false},
		{"400 with upstream detail", "API Error: 400 rejected; upstream 500 was only diagnostic", true, false},
		{"401", "API Error: 401 invalid API key", true, false},
		{"model route", "API Error: 404 model not found", true, false},
		{"context", "Prompt is too long", true, false},
		{"4290 milliseconds is not 429", "API Error: timed out after 4290ms", true, false},
		{"successful result mentioning an error", "API Error: 503", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RecoverableError(tc.failed, tc.result, true); got != tc.want {
				t.Fatalf("RecoverableError(%v, %q) = %v, want %v", tc.failed, tc.result, got, tc.want)
			}
		})
	}
}

// Golden: assistantRecoverableKinds (assistant_recovery_test.go).
func TestGoldenRecoverableKinds(t *testing.T) {
	for _, tc := range []struct {
		text  string
		kinds []string
		want  bool
	}{
		{"API Error: 503 no eligible upstream", nil, true},
		{"API Error: 429 Too Many Requests", nil, true},
		{"API Error: Rate limit reached", nil, true},
		{"API Error: 403 Forbidden: upstream 502", nil, false},
		{"API Error: 401 Unauthorized, retry in 500 ms", nil, false},
		{"API Error: Rate limit reached", []string{proto.TurnErrorUsageLimit}, false},
		{"unexpected status 403 Forbidden: upstream 502", []string{proto.TurnErrorUser}, false},
		{"stream failed", []string{proto.TurnErrorUser, ModelServiceFailure}, false},
		{"API Error: safeguards flagged this message", []string{proto.TurnErrorUser}, true},
		{"stream failed", []string{"", ModelServiceFailure}, true},
	} {
		if got := Recoverable(true, tc.text, tc.kinds); got != tc.want {
			t.Errorf("%q %v: recoverable %v, want %v", tc.text, tc.kinds, got, tc.want)
		}
	}
}

// Golden: ModelRecoveryReason (assistant_model_recovery_test.go).
func TestGoldenReason(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"API Error: Opus 5.5's safeguards flagged this message (https://www.anthropic.com/legal/aup).", proto.ModelRecoveryReasonSafeguards},
		{"API Error: Request rejected (429) · upstream account quota usage limit has been reached; an account becomes available again at 15:48 UTC (in 32m)", proto.ModelRecoveryReasonQuota},
		{`API Error: 429 {"error":{"code":"quota_exhausted","message":"..."}}`, proto.ModelRecoveryReasonQuota},
		{"API Error: Request rejected (429) · Too many requests", proto.ModelRecoveryReasonRateLimit},
		{"API Error: 529 overloaded", proto.ModelRecoveryReasonServer},
		{"API Error: 503 no eligible upstream account is currently available", proto.ModelRecoveryReasonServer},
		{"There's an issue with the selected model (x). It may not exist or you may not have access to it.", proto.ModelRecoveryReasonUnavailable},
	} {
		if got := Reason(c.text); got != c.want {
			t.Errorf("%q: reason %q, want %q", c.text, got, c.want)
		}
	}
}

// Golden: probeStatusOK (assistant_model_recovery_test.go).
func TestGoldenProbeStatuses(t *testing.T) {
	for _, c := range []struct {
		status int
		want   bool
	}{{200, true}, {429, false}, {500, false}, {529, false}, {401, false}, {404, false}} {
		if got := StatusOK(c.status); got != c.want {
			t.Errorf("status %d: available %v, want %v", c.status, got, c.want)
		}
	}
}

// Golden: nextAssistantModel launcher order (assistant_recovery_test.go).
func TestGoldenNextModelFollowsLauncherOrderOnce(t *testing.T) {
	list := proto.LauncherModels{Models: []proto.AgentModel{
		{ID: "default", Default: true},
		{ID: "primary", Resolved: "resolved-primary"},
		{ID: "fallback", Resolved: "resolved-fallback"},
		{ID: "third"},
	}}
	fit := NewFit(0, 0, nil)
	if got, ok := NextModel(list, "resolved-primary", map[string]bool{"resolved-primary": true, "primary": true}, fit); !ok || got != "fallback" {
		t.Fatalf("next after a resolved alias = %q %v", got, ok)
	}
	if got, ok := NextModel(list, "fallback", map[string]bool{"fallback": true}, fit); !ok || got != "third" {
		t.Fatalf("next after fallback = %q %v", got, ok)
	}
	if got, ok := NextModel(list, "custom", map[string]bool{"custom": true}, fit); !ok || got != "primary" {
		t.Fatalf("a custom current model starts with the first concrete entry = %q %v", got, ok)
	}
	// Past the last entry the list goes on from the top (#10277); it is exhausted once every entry was tried.
	if got, ok := NextModel(list, "third", map[string]bool{"third": true}, fit); !ok || got != "primary" {
		t.Fatalf("next after the last entry = %q %v, want primary", got, ok)
	}
	tried := map[string]bool{"third": true, "primary": true, "fallback": true}
	if got, ok := NextModel(list, "third", tried, fit); ok || got != "" {
		t.Fatalf("the exhausted list selected %q", got)
	}
	list.Locked = "the launcher fixes its model"
	if got, ok := NextModel(list, "primary", nil, fit); ok || got != "" {
		t.Fatalf("a locked launcher selected %q", got)
	}
}

// Golden: unreported default resolution (assistant_recovery_test.go).
func TestGoldenNextModelResolvesAnUnreportedDefault(t *testing.T) {
	list := proto.LauncherModels{Models: []proto.AgentModel{
		{ID: "default", Default: true, Resolved: "primary-model"},
		{ID: "primary-model"},
		{ID: "fallback-model"},
	}}
	fit := NewFit(0, 0, nil)
	if got, ok := NextModel(list, "", map[string]bool{}, fit); !ok || got != "fallback-model" {
		t.Fatalf("an unreported default selected %q %v, want the genuinely different fallback-model", got, ok)
	}
	codex := proto.LauncherModels{Models: []proto.AgentModel{{ID: "primary-model", Default: true}, {ID: "fallback-model"}}}
	if got, ok := NextModel(codex, "", nil, fit); !ok || got != "fallback-model" {
		t.Fatalf("a native default model selected %q %v, want fallback-model", got, ok)
	}
	if got, ok := NextModel(list, "default", nil, fit); !ok || got != "fallback-model" {
		t.Fatalf("the literal default alias selected %q %v, want fallback-model", got, ok)
	}
}

// Golden: the gateway quota table from TestAssistantGatewayQuotaIsRecovered
// (assistant_fallback_hold_test.go). The transcript half of that test stays in the root package.
func TestGoldenGatewayQuotaRecordKinds(t *testing.T) {
	const gateway = "API Error: Request rejected (429) · upstream account quota usage limit has been reached; an account becomes available again at 13:30 UTC (in 23h45m)"
	for _, c := range []struct {
		name  string
		text  string
		kinds []string
		want  bool
	}{
		{"the gateway's quota, with its record", gateway, []string{"", RecordKind}, true},
		{"the same words, no record", gateway, nil, false},
		{"a subscription limit, by its record", "API Error: Rate limit reached", []string{proto.TurnErrorUsageLimit, RecordKind}, false},
		{"an authentication failure, by its record", "API Error: 503 upstream", []string{proto.TurnErrorUser, RecordKind}, false},
	} {
		if got := Recoverable(true, c.text, c.kinds); got != c.want {
			t.Errorf("%s: recoverable %v, want %v", c.name, got, c.want)
		}
	}
}

// Golden: effort follows the selected model (assistant_recovery_test.go). The root helper additionally stamps the
// chosen id and UseEffort; the pure decision it delegates to is NormalizeEffort.
func TestGoldenEffortFollowsTheNextModel(t *testing.T) {
	list := proto.LauncherModels{Models: []proto.AgentModel{{ID: "supports", Efforts: []string{"high", "max"}}, {ID: "limited", Efforts: []string{"low", "high"}}, {ID: "unknown"}}}
	for _, tc := range []struct {
		id, effort, want string
	}{
		{"supports", "max", "max"},
		{"limited", "max", effortAuto},
		{"unknown", "max", effortAuto},
		{"limited", effortAuto, effortAuto},
	} {
		if got := NormalizeEffort(list, tc.id, tc.effort); got != tc.want {
			t.Errorf("%s at %s: effort %q, want %q", tc.id, tc.effort, got, tc.want)
		}
	}
}
