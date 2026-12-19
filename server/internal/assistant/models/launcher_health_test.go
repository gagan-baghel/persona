package models

import (
	"errors"
	"testing"
	"time"
)

const agyThirdPartyQuotaWords = "Third-party quota reached. Please switch to Gemini models or upgrade your subscription to increase your limits. Resets in 5h38m11s."

// The errors seen on broken machines (placeholders for the machines; the texts as the CLIs and gateways wrote them).
func TestClassifyLauncherError(t *testing.T) {
	for text, want := range map[string]string{
		`API Error: 400 {"error":{"message":"Bare Claude model name cannot be routed"}}`: ErrKindModelRoute,
		`API Error: 400 no account match for model speech_o50`:                           ErrKindModelRoute,
		`API Error: 503 no eligible upstream account is currently available`:             ErrKindUpstream,
		`API Error: 503 no eligible upstream account for model claude-sonnet-4-5`:        ErrKindUpstream,
		`session.start: context deadline exceeded`:                                       ErrKindTimeout,
		`90 秒内没有回答`:                                                     ErrKindTimeout,
		`API Error: 401 {"error":"invalid or missing API key"}`:         ErrKindAuth,
		`Not logged in · Please run /login`:                             ErrKindAuth,
		`Authentication required`:                                       ErrKindAuth,
		`authentication required`:                                       ErrKindAuth,
		`agy: Authentication required. Please visit the URL to log in:`: ErrKindAuth,
		`auth_required`:                                                 ErrKindAuth,
		`unauthenticated`:                                               ErrKindAuth,
		"`model_provider = \"trae\"` requires Trae auth. Please run `traecli auth login --sso`":                                                                   ErrKindAuth,
		`ERROR codex_models_manager: No Trae auth token available for Trae model fetch`:                                                                           ErrKindAuth,
		`error: unknown option '--plugin-dir'`:                                                                                                                    ErrKindCLIOutdated,
		`Claude Code version 2.0.1 is no longer supported, please update`:                                                                                         ErrKindCLIOutdated,
		`Method not found: session/set_mode`:                                                                                                                      ErrKindCLIOutdated,
		`This Antigravity CLI (agy) is too old to switch to the "accept-edits" mode: it has no session/set_mode. Please update agy.`:                              ErrKindCLIOutdated,
		`Claude Code 还没完成首次引导（hasCompletedOnboarding 未置为 true）：请在这台机器的终端里运行一次 claude`:                                                                             ErrKindOnboarding,
		`claude did not become ready within 1m0s of starting: this machine's Claude Code has not completed its first-run setup (hasCompletedOnboarding is unset)`: ErrKindOnboarding,
		`zsh: command not found: work`: ErrKindOther,

		"⚠ " + agyThirdPartyQuotaWords:          ErrKindUsageLimit,
		"API Error: " + agyThirdPartyQuotaWords: ErrKindUsageLimit,
		"⚠ Verification Required":               ErrKindAuth,
		"Verification Required":                 ErrKindAuth,
	} {
		if got := ClassifyLauncherError(text); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
}

// First-run setup is a person's job: an onboarding failure never starts an automatic repair, however many probes
// failed in a row; periodic and on-demand checks clear it once the setup is finished.
func TestOnboardingFailureNeverRepairs(t *testing.T) {
	r := LauncherHealth{State: HealthFailing, CheckedAt: time.Now(), Kind: ErrKindOnboarding, Fails: 1}
	if r.RepairNow() {
		t.Fatal("an onboarding failure must not repair on its first failure")
	}
	r.Fails = 5
	if r.RepairNow() {
		t.Fatal("an onboarding failure must never enter auto repair")
	}
	r.Kind = ErrKindUpstream
	if r.RepairNow() {
		t.Fatal("an upstream pool outage must not trigger local launcher repair")
	}
}

func TestTransient429DoesNotPoisonHealthOrTriggerRepair(t *testing.T) {
	for _, transient := range []string{
		"API Error: 429 Too Many Requests",
		`API Error: 429 {"type":"error","error":{"type":"rate_limit_error","message":"rate limit"}}`,
		"HTTP 429 rate limit exceeded, try again in 15s",
		"API Error: Request rejected (429) \u00b7 upstream account capacity is temporarily unavailable",
	} {
		if !isTransientRateLimitError(transient) {
			t.Errorf("transient 429 not recognized: %q", transient)
		}
		r := LauncherHealth{State: HealthFailing, CheckedAt: time.Now(), Kind: ErrKindOther, Fails: 3, Error: transient}
		if r.RepairNow() {
			t.Errorf("transient 429 must not trigger auto repair: %q", transient)
		}
	}

	for _, nonTransient := range []string{
		"API Error: 401 Unauthorized",
		"API Error: 403 Forbidden",
		"API Error: Request rejected (429) \u00b7 quota reached",
		"API Error: 429 quota_exhausted",
		"\u26a0 RESOURCE_EXHAUSTED (code 429): Individual quota reached. Resets in 2h30m.",
		"You've hit your session limit \u00b7 resets 4:20pm (Asia/Shanghai)",
		"API Error: 503 no eligible upstream account is currently available",
		"session.start: context deadline exceeded",
		"dial tcp: connection refused",
		"zsh: command not found: work",
	} {
		if isTransientRateLimitError(nonTransient) {
			t.Errorf("non-transient failure misclassified as transient 429: %q", nonTransient)
		}
	}

	// Generic ErrKindOther failures with Fails>=2 still trigger repair.
	broken := LauncherHealth{State: HealthFailing, CheckedAt: time.Now(), Kind: ErrKindOther, Fails: 2, Error: "zsh: command not found: work"}
	if !broken.RepairNow() {
		t.Fatal("generic ErrKindOther with Fails>=2 must still trigger repair")
	}

	// RecordHealth & RecordStartFailure must keep a healthy launcher HealthOK on transient 429,
	// while still marking auth 401, hard quota 429, and unreachable errors as failing.
	h := newHealthCleanupHost(t)
	h.standalone = true
	c := New(h)
	ctx := t.Context()

	okRec := c.RecordHealth(ctx, "box", "gw", HealthResult{Ok: true, Agent: "claude", Model: "claude-sonnet", Source: HealthSourceCheck})
	if okRec.State != HealthOK {
		t.Fatalf("seed health = %+v, want HealthOK", okRec)
	}

	afterProbe429 := c.RecordHealth(ctx, "box", "gw", HealthResult{
		Err:    "API Error: 429 Too Many Requests; Retry-After: 15",
		Source: HealthSourceCheck,
	})
	if afterProbe429.State != HealthOK || afterProbe429.Fails != 0 {
		t.Fatalf("transient 429 probe poisoned health: %+v", afterProbe429)
	}

	c.RecordStartFailure(ctx, "box", "gw", errors.New(`API Error: 429 {"type":"error","error":{"type":"rate_limit_error","message":"rate limit"}}`))
	if cur, ok := c.LauncherHealth(ctx, "box", "gw"); !ok || cur.State != HealthOK || cur.Fails != 0 {
		t.Fatalf("transient 429 start failure poisoned health: ok=%v rec=%+v", ok, cur)
	}

	// Unchecked launcher stays unpoisoned on transient 429.
	c.RecordStartFailure(ctx, "box", "fresh-gw", errors.New("API Error: 429 Too Many Requests"))
	if cur, ok := c.LauncherHealth(ctx, "box", "fresh-gw"); ok && cur.State == HealthFailing {
		t.Fatalf("transient 429 created failing record on fresh launcher: %+v", cur)
	}

	// Real 401 auth failure and hard quota exhaustion still mark failing normally.
	authRec := c.RecordHealth(ctx, "box", "gw-auth", HealthResult{Err: "API Error: 401 invalid api key", Source: HealthSourceCheck})
	if authRec.State != HealthFailing || authRec.Kind != ErrKindAuth {
		t.Fatalf("401 auth record = %+v, want HealthFailing/ErrKindAuth", authRec)
	}
	quotaRec := c.RecordHealth(ctx, "box", "gw-quota", HealthResult{Err: "API Error: Request rejected (429) \u00b7 quota reached", Source: HealthSourceCheck})
	if quotaRec.State != HealthFailing || quotaRec.Kind != ErrKindOther {
		t.Fatalf("hard quota 429 record = %+v, want HealthFailing/ErrKindOther", quotaRec)
	}
	usageRec := c.RecordHealth(ctx, "box", "gw-usage", HealthResult{Err: "You've hit your session limit \u00b7 resets 4:20pm (Asia/Shanghai)", Source: HealthSourceCheck})
	if usageRec.State != HealthFailing || usageRec.Kind != ErrKindUsageLimit {
		t.Fatalf("usage limit record = %+v, want HealthFailing/ErrKindUsageLimit", usageRec)
	}
}
