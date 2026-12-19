package settings

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type tierTestHost struct {
	*platformtest.FakeBase
	revision int64
	paths    []string
}

func (h *tierTestHost) ReadTierProfiles(ctx context.Context, _ string) (int64, []assistantwire.ModelProfile, error) {
	var profiles []assistantwire.ModelProfile
	_, err := h.Store().Setting(ctx, "model_profiles", &profiles)
	return h.revision, profiles, err
}

func (h *tierTestHost) ListTierProfiles(ctx context.Context) (string, []assistantwire.ModelProfile, error) {
	_, profiles, err := h.ReadTierProfiles(ctx, "")
	return "economy", profiles, err
}

func (h *tierTestHost) SaveTierProfiles(ctx context.Context, _ bool, edit func(int64, []assistantwire.ModelProfile, time.Time) ([]string, error)) (string, error) {
	revision, profiles, err := h.ReadTierProfiles(ctx, "")
	if err != nil {
		return "", err
	}
	paths, err := edit(revision, profiles, time.Now())
	if err != nil {
		return "", err
	}
	if err := h.Store().PutSetting(ctx, "model_profiles", profiles); err != nil {
		return "", err
	}
	h.revision++
	h.paths = paths
	return "economy", nil
}

func (h *tierTestHost) CheckEditedTiers(context.Context, map[string]assistantwire.ModelTier, string, *assistantwire.ModelTier) error {
	return nil
}

func (h *tierTestHost) ManagedTierLaunchers(context.Context) iter.Seq2[string, bool] {
	return maps.All(map[string]bool{"fast": true, "connection": false})
}

func (h *tierTestHost) ComputerTierLaunchers(_ context.Context, refresh bool) []string {
	if refresh {
		return []string{"codex"}
	}
	return nil
}

func (h *tierTestHost) TierPermissionModes(context.Context, string) []string {
	return []string{"auto"}
}

func TestModelTierRoleContractEdit(t *testing.T) {
	h := &tierTestHost{FakeBase: platformtest.NewBase(t), revision: 1}
	ctx := t.Context()
	profiles := []assistantwire.ModelProfile{{ID: "economy", Name: "Economy", Tiers: map[string]assistantwire.ModelTier{
		"dev": {Launcher: "claude"},
	}}}
	if err := h.Store().PutSetting(ctx, "model_profiles", profiles); err != nil {
		t.Fatal(err)
	}
	apply := func(value string) {
		t.Helper()
		p, err := PrepareTierEdit(ctx, h, json.RawMessage(value))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Apply(ctx); err != nil {
			t.Fatal(err)
		}
	}
	apply(`{"tier":"dev","readonly":true,"delegation_mode":"always"}`)
	if _, current, err := h.ReadTierProfiles(ctx, ""); err != nil {
		t.Fatal(err)
	} else if tier := current[0].Tiers["dev"]; !tier.Readonly || tier.Delegation() != assistantwire.DelegationModeAlways {
		t.Fatalf("saved role contract = %+v", tier)
	}

	proposal, err := PrepareTierEdit(ctx, h, json.RawMessage(`{"tier":"dev","model":"m2"}`))
	if err != nil {
		t.Fatal(err)
	}
	if card := proposal.CardText(i18n.En); !strings.Contains(card, "read-only role") || !strings.Contains(card, "always delegate") {
		t.Fatalf("card lost the role contract: %q", card)
	}
	if _, err := proposal.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if _, current, err := h.ReadTierProfiles(ctx, ""); err != nil {
		t.Fatal(err)
	} else if tier := current[0].Tiers["dev"]; !tier.Readonly || tier.Delegation() != assistantwire.DelegationModeAlways || tier.Model != "m2" {
		t.Fatalf("omitted role contract fields were not kept: %+v", tier)
	}

	clear, err := PrepareTierEdit(ctx, h, json.RawMessage(`{"tier":"dev","readonly":false,"delegation_mode":"prefer"}`))
	if err != nil {
		t.Fatal(err)
	}
	if diff := clear.CardDiff(i18n.En); diff == nil || len(diff.Groups) != 1 {
		t.Fatalf("diff = %+v", diff)
	} else {
		labels := map[string]bool{}
		for _, field := range diff.Groups[0].Fields {
			labels[field.Label] = true
		}
		if !labels["Read-only"] || !labels["Delegation"] {
			t.Fatalf("diff fields = %+v", diff.Groups[0].Fields)
		}
	}
	if _, err := clear.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if _, current, err := h.ReadTierProfiles(ctx, ""); err != nil {
		t.Fatal(err)
	} else if tier := current[0].Tiers["dev"]; tier.Readonly || tier.DelegationMode != "" {
		t.Fatalf("role contract was not cleared: %+v", tier)
	}
}

func TestModelTiersSetting(t *testing.T) {
	h := &tierTestHost{FakeBase: platformtest.NewBase(t), revision: 1}
	profiles := []assistantwire.ModelProfile{
		{ID: "economy", Name: "Economy", Tiers: map[string]assistantwire.ModelTier{"dev": {Launcher: "claude", Aliases: []string{"standard"}}}},
		{ID: "performance", Name: "Performance"},
	}
	ctx := t.Context()
	if err := h.Store().PutSetting(ctx, "model_profiles", profiles); err != nil {
		t.Fatal(err)
	}
	prepare := func(value string) *TierProposal {
		t.Helper()
		p, err := PrepareTierEdit(ctx, h, json.RawMessage(value))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	apply := func(p *TierProposal) string {
		t.Helper()
		text, err := p.Apply(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}

	for _, bad := range []string{
		`{"tier":"review","launcher":"does-not-exist"}`, `{"tier":"review","launcher":"connection"}`,
		`{"tier":"review"}`, `{"tier":"Review","launcher":"fast"}`,
		`{"tier":"review","launcher":"fast","colour":"red"}`, `{"tier":"review","remove":true,"launcher":"fast"}`,
	} {
		if _, err := PrepareTierEdit(ctx, h, json.RawMessage(bad)); err == nil {
			t.Errorf("prepared invalid edit %s", bad)
		}
	}
	add := prepare(`{"tier":"review","launcher":"fast","model":"m-review","effort":"high","description":"Code review","permission_mode":"auto"}`)
	for _, want := range []string{"Economy · review", "Performance · review", "fast · m-review · high · auto — Code review"} {
		if card := add.CardText(i18n.En); !strings.Contains(card, want) {
			t.Errorf("card %q lacks %q", card, want)
		}
	}
	if _, current, err := h.ReadTierProfiles(ctx, ""); err != nil || len(current[0].Tiers) != 1 || len(current[1].Tiers) != 0 {
		t.Fatalf("preview changed the saved profiles: %v, %v", current, err)
	}
	if text := apply(add); !strings.Contains(text, "economy, performance") ||
		!slices.Equal(h.paths, []string{"economy.tiers.review", "performance.tiers.review"}) {
		t.Fatalf("applied edit: %q, paths %v", text, h.paths)
	}
	apply(prepare(`{"tier":"review","description":"Careful review","profiles":["economy"]}`))
	switchLauncher := prepare(`{"tier":"review","launcher":"codex","profiles":["performance"]}`)
	want := assistantwire.ModelTier{Launcher: "codex", Description: "Code review"}
	if got := switchLauncher.ProfilesAfter()["performance"].Tiers["review"]; !got.Equal(want) {
		t.Fatalf("new launcher kept a prior candidate's options: %+v", got)
	}
	apply(switchLauncher)
	if got := prepare(`{"tier":"review","launcher":"codex","profiles":["performance"]}`).Summary(); !strings.Contains(got, "Nothing to change") {
		t.Fatalf("same value: %q", got)
	}
	if _, err := PrepareTierEdit(ctx, h, json.RawMessage(`{"tier":"bulk","model":"m-fast"}`)); err == nil || !strings.Contains(err.Error(), "give its launcher") {
		t.Fatalf("missing launcher: %v", err)
	}
	remove := prepare(`{"tier":"review","remove":true}`)
	apply(prepare(`{"tier":"standard","description":"Default work","profiles":["economy"]}`))
	if _, err := remove.Apply(ctx); !errors.Is(err, approvalops.ErrStale) {
		t.Fatalf("stale removal: %v", err)
	}
	out, err := ListModelTiers(ctx, h)
	if err != nil || !strings.Contains(out, "Careful review") || !strings.Contains(out, "codex") {
		t.Fatalf("stale removal or partial edit changed the wrong profiles: %q, %v", out, err)
	}
	if text := apply(prepare(`{"tier":"review","remove":true}`)); !strings.Contains(text, "Removed") {
		t.Fatalf("remove: %q", text)
	}
	out, err = ListModelTiers(ctx, h)
	if err != nil || !strings.Contains(out, "- Economy (economy), in use:\n  - @dev = claude — Default work (also answers to standard)") ||
		!strings.Contains(out, "- Performance (performance): no tiers") {
		t.Fatalf("list: %q, %v", out, err)
	}
}

func TestPrepareTierEditBatchAtomicMergeAliasesAndRestore(t *testing.T) {
	h := &tierTestHost{FakeBase: platformtest.NewBase(t), revision: 1}
	ctx := t.Context()
	seed := func() {
		t.Helper()
		h.revision, h.paths = 1, nil
		if err := h.Store().PutSetting(ctx, "model_profiles", []assistantwire.ModelProfile{
			{ID: "economy", Name: "Economy", Tiers: map[string]assistantwire.ModelTier{
				"core": {Launcher: "claude", Model: "old_core", Aliases: []string{"strong"}},
				"dev":  {Launcher: "claude", Model: "old_coding", Aliases: []string{"standard"}},
			}},
			{ID: "performance", Name: "Performance", Tiers: map[string]assistantwire.ModelTier{
				"core": {Launcher: "claude", Model: "perf_core", Aliases: []string{"strong"}},
				"dev":  {Launcher: "claude", Model: "perf_coding", Aliases: []string{"standard"}},
			}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	prepBatch := func(host tierHost, raws ...string) (*TierProposal, *batchTierState, error) {
		items := make([]batchTierItem, len(raws))
		for i, r := range raws {
			items[i] = batchTierItem{index: i + 1, raw: json.RawMessage(r)}
		}
		st := &batchTierState{items: items}
		p, err := PrepareTierEdit(withBatchTierState(ctx, st), host, marshalBatchTierValues(items))
		return p, st, err
	}

	// 1. Distinct tiers merge into one atomic save and revision bump.
	seed()
	prop, _, err := prepBatch(h, `{"tier":"core","launcher":"fast","model":"new_core","profiles":["economy"]}`, `{"tier":"dev","launcher":"codex","model":"new_coding","profiles":["economy"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if card := prop.CardText(i18n.En); !strings.Contains(card, "Economy · core") || !strings.Contains(card, "Economy · dev") || len(prop.CardDiff(i18n.En).Groups) != 2 {
		t.Fatalf("merged card/diff:\n%s", card)
	}
	if text, err := prop.Apply(ctx); err != nil || !strings.Contains(text, "Saved tier core in economy.") || !strings.Contains(text, "Saved tier dev in economy.") || h.revision != 2 || !slices.Equal(h.paths, []string{"economy.tiers.core", "economy.tiers.dev"}) {
		t.Fatalf("apply=(%q,%v) rev=%d paths=%v", text, err, h.revision, h.paths)
	}

	// 2. Multi-profile RestoreArgs replays cleanly through PrepareBatch + ApplyBatch.
	seed()
	multi, err := PrepareTierEdit(ctx, h, json.RawMessage(`{"tier":"dev","launcher":"fast","model":"switched_coding"}`))
	if err != nil {
		t.Fatal(err)
	}
	restoreArgs := multi.RestoreArgs()
	if _, err := multi.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	restoreReq, isBatch, err := ParseBatchRequest(restoreArgs)
	if err != nil || !isBatch || len(restoreReq.Changes()) != 2 {
		t.Fatalf("RestoreArgs=(%v,%d,%v)", isBatch, len(restoreReq.Changes()), err)
	}
	restoreHooks := NewBatchHooks(nil, nil, nil, nil, nil, nil, func(callCtx context.Context, action, key string, value json.RawMessage, l i18n.Lang) (PreparedSetting, error) {
		p, err := PrepareTierEdit(callCtx, h, value)
		if err != nil {
			return PreparedSetting{}, err
		}
		if p.Summary() != "" {
			return NewPreparedSettingNoop(p.Summary()), nil
		}
		txt := p.CardText(l)
		return NewPreparedSetting(NewBatchCardEntry("Agent presets", key, action, txt, value, WithCardDiff(nil, p.CardDiff(l), ""), false, ProposalDigest(key, action, txt, "")), proto.DecisionDirection, true, p.Apply), nil
	})
	plan, err := PrepareBatch(ctx, restoreReq, i18n.En, restoreHooks)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyBatch(ctx, restoreReq, i18n.En, restoreHooks, plan, plan.Summary(), plan.Digest()); err != nil {
		t.Fatal(err)
	}
	if _, cur, err := h.ReadTierProfiles(ctx, ""); err != nil || cur[0].Tiers["dev"].Model != "old_coding" || cur[1].Tiers["dev"].Model != "perf_coding" {
		t.Fatalf("restored=%+v %v", cur, err)
	}

	// 3. Mixed no-op + effective records skipped notice; stale revision writes nothing.
	seed()
	mixProp, mix, err := prepBatch(h, `{"tier":"core","launcher":"claude","model":"old_core","profiles":["economy"]}`, `{"tier":"dev","launcher":"fast","model":"mix_coding","profiles":["economy"]}`)
	if err != nil || len(mix.skipped) != 1 || !strings.Contains(mix.skipped[0], "tier core") {
		t.Fatalf("mix=(%v,%v)", err, mix.skipped)
	}
	h.revision++
	if _, err := mixProp.Apply(ctx); !errors.Is(err, approvalops.ErrStale) {
		t.Fatalf("want ErrStale, got %v", err)
	}
	if _, cur, err := h.ReadTierProfiles(ctx, ""); err != nil || cur[0].Tiers["dev"].Model != "old_coding" {
		t.Fatalf("stale write leaked: %+v %v", cur, err)
	}

	// 4. Alias conflicts and incompatible live/saved or supervise mixes fail at change #2.
	seed()
	liveHost := &liveRoleSwitchTestHost{tierTestHost: h}
	for _, tc := range []struct {
		name, a, b, want string
		host             tierHost
	}{
		{"existing alias", `{"tier":"dev","model":"a","profiles":["economy"]}`, `{"tier":"standard","model":"b","profiles":["economy"]}`, "conflicts with an earlier change", h},
		{"dropped alias", `{"tier":"dev","aliases":[],"profiles":["economy"]}`, `{"tier":"standard","launcher":"fast","model":"b","profiles":["economy"]}`, "conflicts with an earlier change", h},
		{"new alias", `{"tier":"review","launcher":"fast","aliases":["rev"],"profiles":["economy"]}`, `{"tier":"rev","model":"b","profiles":["economy"]}`, "conflicts with an earlier change", h},
		{"live and saved mix", `{"tier":"dev","launcher":"fast","model":"a"}`, `{"tier":"core","launcher":"fast","model":"b","profiles":["economy"]}`, "cannot mix live roles and saved profiles", liveHost},
		{"live supervise mix", `{"tier":"dev","launcher":"fast","model":"a"}`, `{"tier":"supervise","launcher":"fast","model":"b"}`, "supervise must be changed separately", liveHost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := prepBatch(tc.host, tc.a, tc.b)
			var itemErr batchItemError
			if err == nil || !strings.Contains(err.Error(), tc.want) || !errors.As(err, &itemErr) || itemErr.index != 2 {
				t.Fatalf("err=%v want %q at #2", err, tc.want)
			}
		})
	}
}

type liveRoleSwitchTestHost struct{ *tierTestHost }

func (h *liveRoleSwitchTestHost) ReadTierProfiles(ctx context.Context, target string) (int64, []assistantwire.ModelProfile, error) {
	if target != "" {
		return h.revision, []assistantwire.ModelProfile{{ID: LiveTierProfileID, Name: "Collaboration roles",
			Tiers: map[string]assistantwire.ModelTier{"dev": {Launcher: "claude"}, "supervise": {Launcher: "claude"}}}}, nil
	}
	return h.tierTestHost.ReadTierProfiles(ctx, target)
}
