package turnrecovery

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestRepeatedUpstreamFailure(t *testing.T) {
	if !RepeatedUpstreamFailure(proto.TurnErrorUpstreamUnavailable, "") {
		t.Fatal("derived upstream code not recognized")
	}
	if !RepeatedUpstreamFailure("", proto.TurnErrorUpstreamUnavailable) {
		t.Fatal("recorded upstream code not recognized")
	}
	if RepeatedUpstreamFailure("", proto.TurnErrorRateLimited) {
		t.Fatal("rate limit must not stop as repeated upstream failure")
	}
}

func TestEarlyUpstreamStop(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		derived, recorded          string
		accountExhausted, capacity bool
		stop                       bool
	}{
		{"first failure still retries", "", "", false, false, false},
		{"second derived failure stops", proto.TurnErrorUpstreamUnavailable, "", false, false, true},
		{"second recorded failure stops", "", proto.TurnErrorUpstreamUnavailable, false, false, true},
		{"account pool keeps its own budget", proto.TurnErrorUpstreamUnavailable, "", true, false, false},
		{"capacity queue keeps waiting", proto.TurnErrorUpstreamUnavailable, "", false, true, false},
		{"rate limit code is not upstream streak", proto.TurnErrorRateLimited, "", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := EarlyUpstreamStop(tc.derived, tc.recorded, tc.accountExhausted, tc.capacity)
			if got != tc.stop {
				t.Fatalf("EarlyUpstreamStop = %v, want %v", got, tc.stop)
			}
		})
	}
}

func TestGatewayBackupAllowed(t *testing.T) {
	if !GatewayBackupAllowed(true, false, false, true, false) {
		t.Fatal("a main-chat upstream stream failure should try the configured backup")
	}
	for _, tc := range []struct {
		name                            string
		assistant, exhausted, local     bool
		gatewayFailure, invalidArgument bool
	}{
		{"coding agent", false, false, false, true, false},
		{"account pool", true, true, false, true, false},
		{"local network", true, false, true, true, false},
		{"ordinary model error", true, false, false, false, false},
		{"invalid argument", true, false, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if GatewayBackupAllowed(tc.assistant, tc.exhausted, tc.local, tc.gatewayFailure, tc.invalidArgument) {
				t.Fatal("fallback must not be offered")
			}
		})
	}
}

func TestStoppedUpstreamLineExplainsSwitch(t *testing.T) {
	en := StoppedTransientLine(i18n.En, false, false, false, true, "502 upstream request failed", true)
	for _, want := range []string{"repeatedly failed without progress", "switch model or channel", "protocol rejection"} {
		if !strings.Contains(en, want) {
			t.Fatalf("English diagnosis %q lacks %q", en, want)
		}
	}
	zh := StoppedTransientLine(i18n.ZhHans, false, false, false, true, "502 upstream request failed", true)
	for _, want := range []string{"无进展失败", "切换模型或通道", "协议拒绝"} {
		if !strings.Contains(zh, want) {
			t.Fatalf("Chinese diagnosis %q lacks %q", zh, want)
		}
	}
}

func TestLocalNetworkStopKeepsOriginalDiagnosis(t *testing.T) {
	line := StoppedTransientLine(i18n.En, false, false, false, true, "connection refused", false)
	if !strings.Contains(line, "Model service unavailable, stopped") {
		t.Fatalf("old upstream diagnosis changed: %q", line)
	}
	if strings.Contains(line, "repeatedly failed without progress") || strings.Contains(line, "switch model or channel") {
		t.Fatalf("local-network/budget stop inherited the repeated-failure diagnosis: %q", line)
	}
}
