package models

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type pickTestHost struct {
	*reviewCodeHost
}

func (h *pickTestHost) LogicalUpdatePick(context.Context, string, func(ModelPick, bool) (*ModelPick, bool)) (bool, error) {
	return false, nil
}

func (h *pickTestHost) LogicalPickConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return nil, nil
}

func (h *pickTestHost) Publish(context.Context) {}

func (h *pickTestHost) Lang(context.Context) i18n.Lang { return i18n.En }

func (h *pickTestHost) Device(_ context.Context, machine string) (assistantwire.Device, bool) {
	return assistantwire.Device{ID: machine, Name: machine, Online: true}, true
}

func (h *pickTestHost) AdmissionLauncherGroups(context.Context) ([]LauncherGroup, bool) {
	return nil, false
}

func newPickTestComponent(t *testing.T) (*Component, *reviewCodeHost) {
	t.Helper()
	_, base := newReviewCodeComponent(t)
	return New(&pickTestHost{reviewCodeHost: base}), base
}

func TestKeepStartPickAndFillRequestedModel(t *testing.T) {
	c, _ := newPickTestComponent(t)
	ctx := context.Background()

	t.Run("explicit purpose start persists launcher, model, and effort", func(t *testing.T) {
		req := "synth-beta"
		sess := proto.Session{
			MachineID:      "box-a",
			SessionID:      "conv-explicit",
			Launcher:       "synth-gw",
			Model:          "synth-beta",
			RequestedModel: &req,
		}
		c.KeepStartPick(ctx, &sess, "synth-gw", "synth-beta", "high", "", "", true)
		if sess.ModelPick == nil || sess.ModelPick.Launcher != "synth-gw" || sess.ModelPick.Model != "synth-beta" || sess.ModelPick.Effort != "high" {
			t.Fatalf("sess.ModelPick = %+v", sess.ModelPick)
		}
		got, ok := c.ModelPickOf(ctx, "box-a", "conv-explicit")
		if !ok || got.Launcher != "synth-gw" || got.Model != "synth-beta" || got.Effort != "high" {
			t.Fatalf("stored pick = %+v ok=%v", got, ok)
		}
	})

	t.Run("effort-only start persists only when allowed", func(t *testing.T) {
		req := "synth-alpha"
		noPurpose := proto.Session{MachineID: "box-a", SessionID: "conv-effort-no-purpose", Launcher: "synth-gw", Model: "synth-alpha", RequestedModel: &req}
		c.KeepStartPick(ctx, &noPurpose, "", "", "high", "", "", false)
		if noPurpose.ModelPick != nil {
			t.Fatalf("unexpected pick without purpose: %+v", noPurpose.ModelPick)
		}
		withPurpose := proto.Session{MachineID: "box-a", SessionID: "conv-effort-purpose", Launcher: "synth-gw", Model: "synth-alpha", RequestedModel: &req}
		c.KeepStartPick(ctx, &withPurpose, "", "", "high", "", "", true)
		if withPurpose.ModelPick == nil || withPurpose.ModelPick.Model != "synth-alpha" || withPurpose.ModelPick.Effort != "high" {
			t.Fatalf("expected effort-only purpose pick, got %+v", withPurpose.ModelPick)
		}
	})

	t.Run("nothing named keeps no pick and fallback keeps no pick", func(t *testing.T) {
		plain := proto.Session{MachineID: "box-a", SessionID: "conv-default", Launcher: "synth-gw"}
		c.KeepStartPick(ctx, &plain, "", "", "", "", "", true)
		if plain.ModelPick != nil {
			t.Fatalf("unexpected pick when nothing named: %+v", plain.ModelPick)
		}
		fellBack := proto.Session{MachineID: "box-a", SessionID: "conv-fallback", Launcher: "other-gw", Model: "synth-alpha"}
		c.KeepStartPick(ctx, &fellBack, "synth-gw", "synth-beta", "high", "", "", true)
		if fellBack.ModelPick != nil {
			t.Fatalf("unexpected pick after fallback: %+v", fellBack.ModelPick)
		}
	})

	t.Run("FillRequestedModel populates pre-reply requested_model without overwriting real transcript model", func(t *testing.T) {
		empty := ""
		beforeReply := proto.Session{
			ModelPick:      &proto.ModelPick{Launcher: "synth-gw", Model: "synth-beta"},
			RequestedModel: &empty,
		}
		FillRequestedModel(&beforeReply)
		if beforeReply.RequestedModel == nil || *beforeReply.RequestedModel != "synth-beta" {
			t.Fatalf("beforeReply.RequestedModel = %v", beforeReply.RequestedModel)
		}

		afterReply := proto.Session{
			Model:          "synth-actual",
			ModelPick:      &proto.ModelPick{Launcher: "synth-gw", Model: "synth-beta"},
			RequestedModel: &empty,
		}
		FillRequestedModel(&afterReply)
		if *afterReply.RequestedModel != "" {
			t.Fatalf("must not overwrite requested_model once transcript reported a model: %q", *afterReply.RequestedModel)
		}
	})
}

func TestKeepSendPickAndApplyAndCheckPickForFixedChannelRefusal(t *testing.T) {
	c, h := newPickTestComponent(t)
	ctx := context.Background()

	// Seed a managed fixed channel offering synth-alpha and synth-beta.
	ch := StoredChannel{
		Name:        "synth-fixed",
		DisplayName: "Synth Fixed",
		BaseURL:     "https://fixed.example.com/v1",
		Endpoints:   []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
		Models: []proto.ChannelModel{
			{Canonical: "synth-alpha", Name: "Synth Alpha", Efforts: []string{"low", "high"}},
			{Canonical: "synth-beta", Name: "Synth Beta", Efforts: []string{"medium"}},
		},
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed},
	}
	if err := h.base.Store().PutSetting(ctx, ExecChannelsKey, []StoredChannel{ch}); err != nil {
		t.Fatal(err)
	}
	if err := h.base.Store().PutSetting(ctx, LaunchersManagedKey, []StoredLauncher{{
		ManagedLauncher: proto.ManagedLauncher{
			Name:    "synth-fixed-claude",
			Agent:   "claude",
			Kind:    "api",
			API:     "messages",
			BaseURL: "https://fixed.example.com/v1",
			Model:   "synth-alpha",
			Channel: "synth-fixed",
			Models:  []proto.ProviderModel{{ID: "synth-alpha"}, {ID: "synth-beta"}},
		},
	}}); err != nil {
		t.Fatal(err)
	}

	// KeepSendPick saves an explicit follow-up model choice.
	p := map[string]any{"launcher": "synth-fixed-claude", "model": "synth-beta", "effort": "medium"}
	c.KeepSendPick(ctx, "box-a", "conv-fixed", "synth-fixed-claude", true, true, p)
	pick, ok := c.ModelPickOf(ctx, "box-a", "conv-fixed")
	if !ok || pick.Launcher != "synth-fixed-claude" || pick.Model != "synth-beta" || pick.Effort != "medium" {
		t.Fatalf("KeepSendPick stored %+v ok=%v", pick, ok)
	}

	// While synth-beta is offered, ApplyAndCheckPickFor succeeds.
	sendParams := map[string]any{}
	if err := c.ApplyAndCheckPickFor(ctx, "box-a", PurposeLarkAgent, sendParams, pick); err != nil {
		t.Fatalf("ApplyAndCheckPickFor offered model failed: %v", err)
	}
	if sendParams["launcher"] != "synth-fixed-claude" || sendParams["model"] != "synth-beta" || sendParams["effort"] != "medium" {
		t.Fatalf("sendParams = %v", sendParams)
	}

	// Remove synth-beta from the fixed channel: ApplyAndCheckPickFor must refuse with model_not_offered.
	ch.Models = []proto.ChannelModel{{Canonical: "synth-alpha", Name: "Synth Alpha", Efforts: []string{"low", "high"}}}
	if err := h.base.Store().PutSetting(ctx, ExecChannelsKey, []StoredChannel{ch}); err != nil {
		t.Fatal(err)
	}
	c.execChannels.Set([]StoredChannel{ch})
	refusedParams := map[string]any{}
	err := c.ApplyAndCheckPickFor(ctx, "box-a", PurposeLarkAgent, refusedParams, pick)
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != proto.CodeModelNotOffered {
		t.Fatalf("expected model_not_offered after removal, got %v", err)
	}
	if !slices.Contains(availableChannelModelIDs(ch.Models), "synth-alpha") {
		t.Fatalf("unexpected channel models")
	}
}
