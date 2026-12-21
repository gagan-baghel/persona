package assistant

import (
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestChannelStartPolicyFallsBackAfterUnavailablePrimary(t *testing.T) {
	candidates := []channelStartCandidate{{Tier: "primary", Model: "model-a"}, {Tier: "backup", Model: "model-b"}}
	var tried []channelStartCandidate
	session, err := tryChannelStartPolicy(candidates, func(candidate channelStartCandidate) (proto.Session, bool, error) {
		tried = append(tried, candidate)
		if candidate.Tier == "primary" {
			return proto.Session{}, false, errors.New("404 model unavailable")
		}
		return proto.Session{SessionID: "backup-session"}, false, nil
	})
	if err != nil || session.SessionID != "backup-session" {
		t.Fatalf("fallback session = %+v, err = %v", session, err)
	}
	if len(tried) != 2 || tried[1].Tier != "backup" || tried[1].Model != "model-b" {
		t.Fatalf("start candidates = %+v", tried)
	}
}

func TestChannelStartPolicyFallsBackAfterQuotaExhaustedPrimary(t *testing.T) {
	candidates := []channelStartCandidate{{Tier: "primary"}, {Tier: "backup"}}
	var tried []channelStartCandidate
	session, err := tryChannelStartPolicy(candidates, func(candidate channelStartCandidate) (proto.Session, bool, error) {
		tried = append(tried, candidate)
		if candidate.Tier == "primary" {
			return proto.Session{}, false, errors.New("429 account_quota_exhausted")
		}
		return proto.Session{SessionID: "backup-session"}, false, nil
	})
	if err != nil || session.SessionID != "backup-session" {
		t.Fatalf("quota fallback session = %+v, err = %v", session, err)
	}
	if len(tried) != 2 {
		t.Fatalf("start attempts = %+v", tried)
	}
}

func TestChannelStartPolicyNeverFallsBackForExplicitTier(t *testing.T) {
	start := &channelFirstTurn{Tier: "neon", Model: "model-a", FallbackTiers: []string{"backup"}, FallbackModels: []string{"model-b"}, ExplicitTier: true}
	candidates := channelStartCandidates(start)
	if len(candidates) != 1 || candidates[0].Tier != "neon" || candidates[0].Model != "model-a" {
		t.Fatalf("explicit candidates = %+v", candidates)
	}
	_, err := tryChannelStartPolicy(candidates, func(candidate channelStartCandidate) (proto.Session, bool, error) {
		return proto.Session{}, false, errors.New("404 model unavailable")
	})
	if err == nil || !strings.Contains(err.Error(), "neon") {
		t.Fatalf("explicit tier error = %v", err)
	}
}

func TestChannelStartPolicyReportsAllFailures(t *testing.T) {
	candidates := []channelStartCandidate{{Tier: "primary"}, {Tier: "backup"}}
	_, err := tryChannelStartPolicy(candidates, func(candidate channelStartCandidate) (proto.Session, bool, error) {
		return proto.Session{}, false, errors.New(candidate.Tier + " unavailable")
	})
	if err == nil || !strings.Contains(err.Error(), "primary") || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("all-failed error = %v", err)
	}
}
