package autonomy

import (
	"context"
	"errors"
	"testing"
)

func TestParseParkWatchRequester(t *testing.T) {
	lookup := func(session string) string {
		if session == "worker-1" {
			return "mac"
		}
		return ""
	}
	for _, tc := range []struct {
		name                     string
		waitM, waitS, recordedBy string
		wantM, wantS             string
		wantOK                   bool
	}{
		{
			name:  "agent_wait_with_machine",
			waitM: "box", waitS: "worker-1",
			wantM: "box", wantS: "worker-1", wantOK: true,
		},
		{
			name:  "agent_wait_falls_back_to_agent_machine",
			waitS: "worker-1",
			wantM: "mac", wantS: "worker-1", wantOK: true,
		},
		{
			name:       "recorded_by_agent_prefix",
			recordedBy: "agent:worker-1",
			wantM:      "mac", wantS: "worker-1", wantOK: true,
		},
		{
			name:       "recorded_by_empty_agent_prefix_fails_closed",
			recordedBy: "agent:",
			wantOK:     false,
		},
		{
			name:       "recorded_by_supervisor_session",
			recordedBy: "conv1",
			wantM:      "", wantS: "conv1", wantOK: true,
		},
		{
			name:   "unattributed_watch_fails_closed",
			wantOK: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, s, ok := ParseParkWatchRequester(tc.waitM, tc.waitS, tc.recordedBy, lookup)
			if ok != tc.wantOK || m != tc.wantM || s != tc.wantS {
				t.Fatalf("ParseParkWatchRequester = (%q, %q, %v), want (%q, %q, %v)", m, s, ok, tc.wantM, tc.wantS, tc.wantOK)
			}
		})
	}
}

func TestAuthorizeParkWatchExecution(t *testing.T) {
	ctx := context.Background()
	trustedMain := EvaluateCaller(NewCallerContext("autonomous", "server", "main-sess").WithRoles(true, false, false, false))
	guidedMain := EvaluateCaller(NewCallerContext("guided", "server", "main-sess").WithRoles(true, false, false, false))
	guestCaller := EvaluateCaller(NewCallerContext("autonomous", "server", "guest-sess").WithGuest(true).WithRoles(true, false, false, false))

	t.Run("low_risk_executes_without_store_or_autonomy", func(t *testing.T) {
		calledStore, calledAuto := false, false
		ok, reason, err := AuthorizeParkWatchExecution(ctx, "low", "box", "gh run list", false,
			func(context.Context, string, string) (bool, error) { calledStore = true; return false, nil },
			func() (TrustDecision, bool) { calledAuto = true; return trustedMain, true },
		)
		if !ok || reason != "low_risk" || err != nil || calledStore || calledAuto {
			t.Fatalf("got (%v, %q, %v) store=%v auto=%v", ok, reason, err, calledStore, calledAuto)
		}
	})

	for _, badRisk := range []string{"forbidden", "", "medium"} {
		t.Run("always_denies_risk_"+badRisk, func(t *testing.T) {
			ok, _, err := AuthorizeParkWatchExecution(ctx, badRisk, "box", "cat .persona/hub.json", true,
				func(context.Context, string, string) (bool, error) { return true, nil },
				func() (TrustDecision, bool) { return trustedMain, true },
			)
			if ok || err != nil {
				t.Fatalf("risk %q unexpectedly allowed: ok=%v err=%v", badRisk, ok, err)
			}
		})
	}

	t.Run("high_risk_setting_allowed", func(t *testing.T) {
		ok, reason, err := AuthorizeParkWatchExecution(ctx, "high", "box", "custom-cli get 1", true, nil, nil)
		if !ok || reason != "park_watch_auto_approve" || err != nil {
			t.Fatalf("got (%v, %q, %v)", ok, reason, err)
		}
	})

	t.Run("high_risk_exact_approval", func(t *testing.T) {
		ok, reason, err := AuthorizeParkWatchExecution(ctx, "high", "box", "custom-cli get 1", false,
			func(context.Context, string, string) (bool, error) { return true, nil },
			func() (TrustDecision, bool) { return guidedMain, true },
		)
		if !ok || reason != "exact_approval" || err != nil {
			t.Fatalf("got (%v, %q, %v)", ok, reason, err)
		}
	})

	t.Run("high_risk_store_error_fails_closed", func(t *testing.T) {
		storeErr := errors.New("db offline")
		calledAuto := false
		ok, reason, err := AuthorizeParkWatchExecution(ctx, "high", "box", "custom-cli get 1", false,
			func(context.Context, string, string) (bool, error) { return false, storeErr },
			func() (TrustDecision, bool) { calledAuto = true; return trustedMain, true },
		)
		if ok || reason != "approval_store_error" || !errors.Is(err, storeErr) || calledAuto {
			t.Fatalf("got (%v, %q, %v) auto=%v", ok, reason, err, calledAuto)
		}
	})

	t.Run("high_risk_autonomous_trusted_allowed", func(t *testing.T) {
		ok, reason, err := AuthorizeParkWatchExecution(ctx, "high", "box", "custom-cli get 1", false,
			func(context.Context, string, string) (bool, error) { return false, nil },
			func() (TrustDecision, bool) { return trustedMain, true },
		)
		if !ok || reason != "autonomous_park_watch" || err != nil {
			t.Fatalf("got (%v, %q, %v)", ok, reason, err)
		}
	})

	t.Run("high_risk_guided_denied", func(t *testing.T) {
		ok, reason, err := AuthorizeParkWatchExecution(ctx, "high", "box", "custom-cli get 1", false,
			func(context.Context, string, string) (bool, error) { return false, nil },
			func() (TrustDecision, bool) { return guidedMain, true },
		)
		if ok || reason != "policy_not_autonomous" || err != nil {
			t.Fatalf("got (%v, %q, %v)", ok, reason, err)
		}
	})

	t.Run("high_risk_untrusted_caller_denied", func(t *testing.T) {
		ok, reason, err := AuthorizeParkWatchExecution(ctx, "high", "box", "custom-cli get 1", false,
			func(context.Context, string, string) (bool, error) { return false, nil },
			func() (TrustDecision, bool) { return guestCaller, true },
		)
		if ok || reason != "guest_session" || err != nil {
			t.Fatalf("got (%v, %q, %v)", ok, reason, err)
		}
	})

	t.Run("high_risk_missing_requester_denied", func(t *testing.T) {
		ok, reason, err := AuthorizeParkWatchExecution(ctx, "high", "box", "custom-cli get 1", false,
			func(context.Context, string, string) (bool, error) { return false, nil },
			func() (TrustDecision, bool) { return TrustDecision{}, false },
		)
		if ok || reason != "missing_watch_requester" || err != nil {
			t.Fatalf("got (%v, %q, %v)", ok, reason, err)
		}
	})
}
