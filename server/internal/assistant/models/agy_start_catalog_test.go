package models

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAgyPickerAndExplicitTurnsUseRuntimeIDs(t *testing.T) {
	const name, extra, current, added = "example-agy", "gemini-test-extra", "gemini-test-current", "gemini-test-added"
	ch := StoredChannel{Name: "example", Models: []proto.ChannelModel{{Canonical: extra}, {Canonical: current}}}
	alias := ch.Alias(ChannelRun{ChannelAliasName: ChannelAliasName{Name: name, Runtime: "agy"}, Protocol: proto.ProtocolGeminiNative, BaseURL: "https://gateway.example.com"})
	ctx := context.WithValue(WithLauncherPurpose(t.Context(), "assistant"), ManagedSnapshotKey{}, []StoredLauncher{alias})
	c, h, _ := modelService(t)
	h.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "builtin", Assistant: true, BuiltinCompanion: true}}
	if !c.managedChannelOffersModel(ctx, name, extra) {
		t.Fatal("fixture must advertise the gateway-only model")
	}
	var calls []bool
	var empty, failRead, failRefresh bool
	h.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var req struct {
			Name, Purpose string
			Refresh       bool
		}
		if err := json.Unmarshal(raw, &req); err != nil || req.Name != name || req.Purpose != "assistant" {
			t.Fatalf("catalog request %s: %v", raw, err)
		}
		calls = append(calls, req.Refresh)
		if failRead || (req.Refresh && failRefresh) {
			return nil, context.DeadlineExceeded
		}
		rows := []proto.AgentModel{{ID: current}}
		if req.Refresh {
			rows = append(rows, proto.AgentModel{ID: added})
		} else if empty {
			rows = nil
		}
		return proto.LauncherModels{Agent: "agy", Models: rows}, nil
	})
	picker, err := c.AskLauncherModels(ctx, "server", name, false)
	if err != nil || len(picker.Models) != 1 || picker.Models[0].ID != current || picker.ModelPolicy != proto.ModelPolicyFixed {
		t.Fatalf("picker: %+v, %v", picker, err)
	}
	for _, send := range []bool{false, true} {
		check := func(model, wire string, refuse bool, want ...bool) {
			t.Helper()
			calls = nil
			p := map[string]any{"launcher": name, "model": model, "exec": proto.ExecTurn{Spec: proto.ExecutionSpec{Runtime: "agy", Model: model}, WireModel: wire}}
			var err error
			if send {
				err = c.FinishAndCheckSendModel(ctx, "server", "", PurposeMain, p, true, true)
			} else {
				err = c.CheckPickedStartModel(ctx, "server", name, model, p)
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("send=%v model=%q wire=%q refresh calls %v, want %v: %v", send, model, wire, calls, want, err)
			}
			if !refuse {
				if err != nil {
					t.Fatalf("send=%v model=%q wire=%q: %v", send, model, wire, err)
				}
				return
			}
			var re *rpc.Error
			if !errors.As(err, &re) || re.Code != proto.CodeModelNotOffered {
				t.Fatalf("send=%v model=%q: %v", send, model, err)
			}
			var data struct {
				Available []string `json:"available_models"`
				Delivered string
			}
			if json.Unmarshal(re.Data, &data) != nil || data.Delivered != "none" || !slices.Equal(data.Available, []string{current, added}) {
				t.Fatalf("refusal: %s", re.Data)
			}
		}
		check(current, "", false, false)
		check(extra, current, false, false)
		check(current, extra, true, false, true)
		check(extra, "", true, false, true)
		check("route/"+current, "", true, false, true)
		check(added, "", false, false, true)
		empty = true
		check(current, "", false, false, true)
		failRefresh = true
		check(current, "", false, false, true)
		empty, failRefresh = false, false
		failRead = true
		check(current, "", false, false)
		failRead = false
	}
}

func TestAssistantCatalogLeavesAgyPicksToLauncher(t *testing.T) {
	ch := proto.ChannelSupply{Name: "example", Kind: proto.ChannelManaged, Runtimes: []string{"agy", "codex"}, ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough}}
	d := ExecDecl{purpose: "assistant", Channels: map[string]proto.ChannelSupply{ch.Name: ch}}
	got := d.executionCatalog("", i18n.En)
	if len(got.Channels) != 1 || !slices.Equal(got.Channels[0].Runtimes, []string{"codex"}) || !slices.Equal(ch.Runtimes, []string{"agy", "codex"}) {
		t.Fatalf("channels: %+v, source: %+v", got.Channels, ch)
	}
}

func TestAgyEmptyCatalogAfterRefreshKeepsNoModelRefusal(t *testing.T) {
	c, h, _ := modelService(t)
	var calls []bool
	h.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var req struct{ Refresh bool }
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		calls = append(calls, req.Refresh)
		return proto.LauncherModels{Agent: "agy", Models: []proto.AgentModel{}}, nil
	})
	const model = "gemini-test-empty"
	err := c.CheckPickedStartModel(t.Context(), "server", "agy", model, map[string]any{"model": model})
	var pick *PickError
	var msg *i18n.Message
	if !errors.As(err, &pick) || pick.Status != http.StatusBadRequest || !errors.As(err, &msg) || msg.Key != "assistant-model_pick.err_no_model" {
		t.Fatalf("empty catalog should refuse model selection with HTTP 400, got %v", err)
	}
	if !slices.Equal(calls, []bool{false, true}) {
		t.Fatalf("refresh flags = %v, want [false true]", calls)
	}
}

func sharedVariantChannel() StoredChannel {
	return StoredChannel{
		Name: "example", BaseURL: "https://gateway.example.com", Share: ShareAll,
		Endpoints:   []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}, {Protocol: proto.ProtocolGeminiNative}},
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough},
		Models:      []proto.ChannelModel{{Canonical: "sample", Efforts: []string{"low", "medium", "high"}}},
		AliasNames:  []ChannelAliasName{{Runtime: "agy", Name: "example-agy"}, {Runtime: "claude", Name: "example-claude"}},
	}
}

func TestAgySharedChannelColdCatalog(t *testing.T) {
	ctx := WithLauncherPurpose(t.Context(), "assistant")
	const name = "example-agy"
	rows := []proto.AgentModel{{ID: "sample-medium"}, {ID: "sample-high"}, {ID: "sample-low"}}
	for _, path := range []string{"switch", "logical", "remembered", "legacy", "send", "start", "fit", "invalid", "refresh"} {
		t.Run(path, func(t *testing.T) {
			c, h, st := modelService(t)
			if err := st.PutSetting(ctx, ExecChannelsKey, []StoredChannel{sharedVariantChannel()}); err != nil {
				t.Fatal(err)
			}
			h.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", Assistant: true, BuiltinCompanion: true}}
			var calls []bool
			h.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
				var req struct {
					Name, Purpose string
					Refresh       bool
				}
				if err := json.Unmarshal(raw, &req); err != nil || req.Name != name || req.Purpose != "assistant" {
					t.Fatalf("unexpected lookup %s: %v", raw, err)
				}
				calls = append(calls, req.Refresh)
				got := rows
				if path == "refresh" && !req.Refresh {
					got = []proto.AgentModel{{ID: "other"}}
				}
				return proto.LauncherModels{Agent: "agy", Models: got}, nil
			})
			spec := proto.ExecutionSpec{Runtime: "agy", Channel: "example", Model: "sample", Effort: "medium"}
			if path == "legacy" {
				spec.Effort = ""
			}
			p := map[string]any{"launcher": name, "model": spec.Model, "effort": spec.Effort,
				"exec": proto.ExecTurn{Spec: spec, WireModel: spec.Model, WireEffort: spec.Effort}}
			var err error
			want := "sample-medium"
			switch path {
			case "switch":
				for _, effort := range []string{"medium", "max", "bogus"} {
					_, out, e := c.ProjectSwitchSpec(ctx, "server", name, proto.ExecutionSpec{Model: "sample", Effort: effort})
					if effort == "bogus" {
						if e == nil {
							t.Fatal("invalid effort accepted")
						}
						continue
					}
					if effort == "max" {
						want = "sample-high"
					}
					if e != nil || out.Model != want || out.Effort != "" {
						t.Fatalf("switch = %+v, %v", out, e)
					}
				}
				if _, _, err := c.ProjectSwitchSpec(ctx, "server", name, proto.ExecutionSpec{Model: "missing", Effort: "medium"}); err == nil {
					t.Fatal("unknown switch target accepted")
				}
				return
			case "logical":
				delete(p, "effort")
				err = c.FinishLogicalSendPick(ctx, "server", "chat", "server", name, "", "", false, p)
			case "remembered", "legacy":
				p = map[string]any{}
				if path == "legacy" {
					want = "sample-high"
				}
				err = c.ApplyAndCheckPickFor(ctx, "server", PurposeMain, p, ModelPick{Launcher: name, Runtime: spec.Runtime, Channel: spec.Channel, Model: spec.Model, Effort: spec.Effort})
			case "send":
				err = c.FinishAndCheckSendModel(ctx, "server", "", PurposeMain, p, true, true)
			case "start", "refresh":
				err = c.CheckPickedStartModel(ctx, "server", name, spec.Model, p)
				if path == "refresh" && !slices.Equal(calls, []bool{false, true}) {
					t.Fatalf("probes = %v", calls)
				}
			case "fit":
				if err := c.CheckSendLauncherFit(ctx, "server", "chat", name, p, true, false, i18n.En); err != nil || p["model"] != "sample" {
					t.Fatalf("fit = %+v, %v", p, err)
				}
				if !ListsModel(proto.LauncherModels{Agent: "agy", Models: rows}, "sample") || !c.LauncherHasModel(ctx, "server", name, "sample") {
					t.Fatal("family base missing")
				}
				return
			case "invalid":
				for _, effort := range []string{"max", "bogus"} {
					p["effort"] = effort
					var msg *i18n.Message
					if e := c.FinishLogicalSendPick(ctx, "server", "chat", "server", name, "", "", false, p); !errors.As(e, &msg) || msg.Key != "assistant-models.err_effort_unsupported" {
						t.Fatalf("effort %q: %v", effort, e)
					}
				}
				if !slices.Equal(calls, []bool{false, false}) {
					t.Fatalf("unexpected refresh: %v", calls)
				}
				var refusal *rpc.Error
				if e := c.PickedModelEffortRefusal(ctx, "server", name, "missing", "high"); !errors.As(e, &refusal) || refusal.Code != proto.CodeModelNotOffered {
					t.Fatalf("unknown model: %v", e)
				}
				return
			}
			turn, ok := p["exec"].(proto.ExecTurn)
			if err != nil || !ok || p["model"] != want || p["effort"] != nil || turn.Spec != spec || turn.WireModel != want || turn.WireEffort != "" {
				t.Fatalf("params = %+v, err = %v", p, err)
			}
			expected := map[string]any{}
			c.stampBindingFingerprints(ctx, expected, assistantwire.ModelBinding{Provider: LauncherProvider(name), Model: want})
			for k, v := range expected {
				if p[k] != v {
					t.Errorf("stale %s", k)
				}
			}
			if spec.Effort != "" {
				row := proto.Session{Agent: "agy", Model: want, Effort: "low", ModelPick: &proto.ModelPick{Model: turn.Spec.Model, Effort: turn.Spec.Effort}}
				FillRequestedModel(&row)
				ReconcileFoldedEffort(&row)
				if row.RequestedModel == nil || *row.RequestedModel != want || row.Effort != "medium" {
					t.Fatalf("requested = %v, effort = %q", row.RequestedModel, row.Effort)
				}
			}
		})
	}
}

func TestPickedModelEffortOnlyUnavailableFixedCatalog(t *testing.T) {
	c, h, store := modelService(t)
	ctx := t.Context()
	ch := sharedVariantChannel()
	ch.ModelPolicy = &proto.ModelPolicy{Mode: proto.ModelPolicyFixed}
	if err := store.PutSetting(ctx, ExecChannelsKey, []StoredChannel{ch}); err != nil {
		t.Fatal(err)
	}
	for _, failure := range []error{context.DeadlineExceeded, nil} {
		h.answerNode(assistantwire.DeviceLaunchersModels, func(string, json.RawMessage) (any, error) {
			return proto.LauncherModels{}, failure
		})
		if _, err := c.ResolvePickedModelEffort(ctx, "server", "example-agy", "", "medium"); err != nil {
			t.Fatalf("default with unavailable catalog: %v", err)
		}
		if failure != nil {
			var refusal *rpc.Error
			if err := c.PickedModelEffortRefusal(ctx, "server", "example-agy", "missing", "medium"); !errors.As(err, &refusal) || refusal.Code != proto.CodeModelNotOffered {
				t.Fatalf("explicit fixed choice: %v", err)
			}
		}
	}
}

func TestPickEffortDiscoveryOutsideWriteLock(t *testing.T) {
	for _, replace := range []bool{false, true} {
		c, h := newPickTestComponent(t)
		ctx := WithManagedSnapshot(t.Context(), nil)
		pick := ModelPick{MachineID: "server", Launcher: "agy", Model: "sample-low"}
		if err := c.SetModelPick(ctx, "chat", &pick); err != nil {
			t.Fatal(err)
		}
		called := false
		h.onCall = func(ctx context.Context, _, method string, _, out any) error {
			if method != assistantwire.DeviceLaunchersModels {
				return assistantwire.ErrNoDevice
			}
			called = true
			if !c.modelPicks.Write.TryLock() {
				t.Fatal("catalog read held the pick writer")
			}
			c.modelPicks.Write.Unlock()
			if replace {
				other := pick
				other.Model = "replacement"
				if err := c.SetModelPick(ctx, "chat", &other); err != nil {
					t.Fatal(err)
				}
			}
			*out.(*proto.LauncherModels) = proto.LauncherModels{Agent: "agy", Models: []proto.AgentModel{{ID: "sample-low"}, {ID: "sample-high"}}}
			return nil
		}
		c.pickEffortSet(ctx, "server", "chat", "high")
		want := "sample-high"
		if replace {
			want = "replacement"
		}
		if got, ok := c.ModelPickOf(ctx, "server", "chat"); !called || !ok || got.Model != want || got.Effort != "" {
			t.Fatalf("probed=%v pick=%+v, want %q", called, got, want)
		}
	}
}
