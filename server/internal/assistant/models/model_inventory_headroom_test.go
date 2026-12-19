package models

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestInventoryHeadroomFiltersByModelAvailability(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	cool := now.Add(30 * time.Minute)
	availableAt := now.Add(45 * time.Minute)
	targetReset := now.Add(2 * time.Hour)
	otherReset := now.Add(time.Hour)
	pool := GatewayQuotaPool{Source: "pool", Provider: "claude"}
	account := func(id string, answers ...proto.GatewayModelAvailability) proto.GatewayAccount {
		return proto.GatewayAccount{Source: "pool", AccountID: id, Provider: "claude", Status: "active", Schedulable: true,
			ModelAvailability: answers}
	}
	answer := func(model, selectable, state string) proto.GatewayModelAvailability {
		return proto.GatewayModelAvailability{Model: model, Selectable: proto.GatewayModelSelectable(selectable),
			State: proto.GatewayModelState(state)}
	}

	for _, tc := range []struct {
		name        string
		model       string
		accounts    []proto.GatewayAccount
		wantKnown   bool
		wantH       float64
		wantStale   bool
		wantRecover *time.Time
	}{
		{
			name:      "no model answers keeps account-level behavior",
			model:     "target-model",
			accounts:  []proto.GatewayAccount{account("legacy")},
			wantKnown: true,
			wantH:     noReadingHeadroom,
		},
		{
			name:      "empty model roster keeps account-level behavior",
			model:     "target-model",
			accounts:  []proto.GatewayAccount{account("empty", []proto.GatewayModelAvailability{}...)},
			wantKnown: true,
			wantH:     noReadingHeadroom,
		},
		{
			name:  "unsupported target contributes nothing and borrows no other model reset",
			model: "target-model",
			accounts: []proto.GatewayAccount{func() proto.GatewayAccount {
				a := account("unsupported", answer("target-model", "no", "unsupported"))
				a.ModelAvailability[0].Capability = "unsupported"
				a.Status = "cooldown"
				a.CooldownUntil = &cool // ending the account hold does not make the model supported
				a.Windows = []proto.GatewayWindow{{Scope: "model", ScopedModel: "other-model", ResetsAt: &otherReset}}
				return a
			}()},
			wantKnown: true,
		},
		{
			name:      "unknown selectable contributes nothing",
			model:     "target-model",
			accounts:  []proto.GatewayAccount{account("unknown", answer("target-model", "unknown", "unknown"))},
			wantKnown: true,
		},
		{
			name:      "target absent from a reported roster is not assumed available",
			model:     "target-model",
			accounts:  []proto.GatewayAccount{account("other", answer("other-model", "yes", "available"))},
			wantKnown: true,
		},
		{
			name:  "one selectable account still counts beside an unsupported sibling",
			model: "target-model",
			accounts: []proto.GatewayAccount{
				account("ready", answer("target-model", "yes", "available")),
				account("unsupported", answer("target-model", "no", "unsupported")),
			},
			wantKnown: true,
			wantH:     noReadingHeadroom,
		},
		{
			name:  "only the cooling account supports the model",
			model: "target-model",
			accounts: []proto.GatewayAccount{
				{Source: "pool", AccountID: "cooling", Provider: "claude", Status: "cooldown", Schedulable: true,
					CooldownUntil: &cool, ModelAvailability: []proto.GatewayModelAvailability{answer("target-model", "yes", "cooldown")}},
				account("unsupported", answer("target-model", "no", "unsupported")),
			},
			wantKnown:   true,
			wantRecover: &cool,
		},
		{
			name:  "model available_at is the recovery clock",
			model: "target-model",
			accounts: []proto.GatewayAccount{func() proto.GatewayAccount {
				m := answer("target-model", "no", "cooldown")
				m.AvailableAt = availableAt
				return account("model-cooling", m)
			}()},
			wantKnown:   true,
			wantRecover: &availableAt,
		},
		{
			name:  "public alias selects the base model answer",
			model: "target-model-high",
			accounts: []proto.GatewayAccount{func() proto.GatewayAccount {
				m := answer("base-model", "yes", "available")
				m.PublicModels = []string{"target-model-high"}
				return account("alias", m)
			}()},
			wantKnown: true,
			wantH:     noReadingHeadroom,
		},
		{
			name:  "quota hold uses only a window that applies to the target model",
			model: "target-model",
			accounts: []proto.GatewayAccount{func() proto.GatewayAccount {
				m := answer("target-model", "no", "exhausted")
				m.Reason = "weekly"
				a := account("quota", m)
				a.Windows = []proto.GatewayWindow{
					{Scope: "model", ScopedModel: "other-model", ResetsAt: &otherReset},
					{Scope: "model", ScopedModel: "target-model", ResetsAt: &targetReset},
				}
				return a
			}()},
			wantKnown:   true,
			wantRecover: &targetReset,
		},
		{
			name:  "stale model answer is stale rather than known empty",
			model: "target-model",
			accounts: []proto.GatewayAccount{func() proto.GatewayAccount {
				m := answer("target-model", "yes", "available")
				m.Stale = true
				return account("stale", m)
			}()},
			wantStale: true,
		},
		{
			name:      "empty requested model keeps account-level behavior",
			model:     "",
			accounts:  []proto.GatewayAccount{account("any", answer("other-model", "no", "unsupported"))},
			wantKnown: true,
			wantH:     noReadingHeadroom,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := inventoryHeadroom(proto.GatewayAccounts{Accounts: tc.accounts}, pool, tc.model, now)
			if h.Known != tc.wantKnown || h.Stale != tc.wantStale || h.H != tc.wantH {
				t.Fatalf("headroom = %+v, want known=%v stale=%v H=%v", h, tc.wantKnown, tc.wantStale, tc.wantH)
			}
			if tc.wantRecover == nil {
				if h.RecoversAt != nil {
					t.Fatalf("recovers_at = %v, want nil", *h.RecoversAt)
				}
			} else if h.RecoversAt == nil || !h.RecoversAt.Equal(*tc.wantRecover) {
				t.Fatalf("recovers_at = %v, want %v", h.RecoversAt, *tc.wantRecover)
			}
		})
	}
}

func TestModelInventoryHeadroomFeedsQuotaWarning(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	at := now.Add(time.Hour)
	accounts := proto.GatewayAccounts{Accounts: []proto.GatewayAccount{{
		Source: "pool", Provider: "claude", Status: "cooldown", Schedulable: true, CooldownUntil: &at,
		ModelAvailability: []proto.GatewayModelAvailability{{
			Model: "target-model", Selectable: "yes", State: "cooldown",
		}},
	}}}
	h := inventoryHeadroom(accounts, GatewayQuotaPool{Source: "pool", Provider: "claude"}, "target-model", now)
	warning, ok := BuildProfileQuotaWarning("launcher", "target-model", CandidatePolicyPace, h, now)
	if !ok || warning.Basis != assistantwire.QuotaWarningBasisCapacity || warning.RecoversAt != at.Format(time.RFC3339Nano) {
		t.Fatalf("warning = %+v, ok=%v; want capacity warning recovering at %v", warning, ok, at)
	}
}

// A channel model's quota_pool name is a usage-window group. Model availability must still be matched against the
// requested model, including when resolvePoolProvider returns that group name for window scoring.
func TestCandidateHeadroomFiltersInventoryByRequestedModel(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	cool := now.Add(30 * time.Minute)
	s, d := routingRigL2(t)
	ctx := context.Background()
	if err := s.SaveChannel(ctx, proto.ChannelConfig{
		Name:    "gateway-a",
		BaseURL: "https://gateway-a.example.com",
		Endpoints: []proto.ChannelEndpoint{
			{Protocol: proto.ProtocolAnthropicMessages},
		},
		Quota: &proto.ChannelQuota{Source: "gateway-a", Provider: "claude"},
		Models: []proto.ChannelModel{
			{Canonical: "claude-opus-5-5", QuotaPool: "claude-quota-group"},
		},
		LegacyBindings: []proto.LegacyChannelBinding{{Runtime: "claude", Alias: "gw-claude"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	d.accounts = nil
	d.gateways = proto.GatewayAccounts{Accounts: []proto.GatewayAccount{
		{Source: "gateway-a", AccountID: "cooling", Provider: "claude", Status: "cooldown", Schedulable: true,
			CooldownUntil: &cool, ModelAvailability: []proto.GatewayModelAvailability{{
				Model: "claude-opus-5-5", Selectable: "yes", State: "cooldown",
			}}},
		{Source: "gateway-a", AccountID: "unsupported", Provider: "claude", Status: "active", Schedulable: true,
			ModelAvailability: []proto.GatewayModelAvailability{{
				Model: "claude-opus-5-5", Selectable: "no", State: "unsupported", Capability: "unsupported",
			}}},
	}}

	h := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-claude", "claude-opus-5-5", now)
	if !h.Known || h.H != 0 || h.RecoversAt == nil || !h.RecoversAt.Equal(cool) {
		t.Fatalf("headroom = %+v, want known zero with the supporting account's cooldown %v", h, cool)
	}
}
