package models

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type botMainTestHost struct {
	*serviceHost
	store              platform.Store
	externalScope      func(context.Context, string, string) bool
	externalStartScope func(context.Context, string, string, ModelPick) bool
	logicalPickErr     error
}

func (h *botMainTestHost) Store() platform.Store {
	if h.store != nil {
		return h.store
	}
	return h.serviceHost.Store()
}

func (h *botMainTestHost) ConversationMachine(_ context.Context, _, machine string) string {
	return machine
}

func (h *botMainTestHost) LogicalPickConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return nil, h.logicalPickErr
}

func (h *botMainTestHost) LogicalExecutionMachine(_ context.Context, machine, _ string) string {
	return machine
}

func (h *botMainTestHost) LogicalAdapterPick(context.Context, string, proto.Session, string) error {
	return nil
}

func (h *botMainTestHost) LogicalUpdatePick(context.Context, string, func(ModelPick, bool) (*ModelPick, bool)) (bool, error) {
	return false, nil
}

func (h *botMainTestHost) ExternalScope(ctx context.Context, machine, sid string) bool {
	if h.externalScope != nil {
		return h.externalScope(ctx, machine, sid)
	}
	return machine == "server" && sid == "main"
}

func (h *botMainTestHost) ExternalStartScope(ctx context.Context, machine, sid string, pick ModelPick) bool {
	if h.externalStartScope != nil {
		return h.externalStartScope(ctx, machine, sid, pick)
	}
	return false
}

func (h *botMainTestHost) Publish(context.Context) {}

type countingPutStore struct {
	platform.Store
	puts int
}

func (s *countingPutStore) PutSetting(ctx context.Context, key string, value any) error {
	s.puts++
	return s.Store.PutSetting(ctx, key, value)
}

func newBotMainExternalFixture(t *testing.T) (*Component, *botMainTestHost, *countingPutStore, proto.Launcher) {
	t.Helper()
	c, f, l := externalPickFixture(t)
	st := &countingPutStore{Store: f.Store()}
	h := &botMainTestHost{serviceHost: f, store: st}
	c.host = h
	return c, h, st, l
}

func updateExternalCatalog(f *serviceHost, l proto.Launcher) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := slices.Clone(f.launcherList)
	for i := range list {
		if list[i].Name == l.Name {
			list[i] = l
		}
	}
	f.launcherList = list
	if l.External != nil {
		f.agentModels[l.Name] = l.External.Models
	} else {
		delete(f.agentModels, l.Name)
	}
}

func TestBotMainModelRecoversRemovedExternalModel(t *testing.T) {
	ctx := WithLauncherPurpose(t.Context(), "assistant")
	c, h, st, l := newBotMainExternalFixture(t)

	old, err := c.PickModelWithSource(ctx, "main", "server", proto.ModelPick{
		Launcher: l.Name,
		Model:    "vendor/model-one",
		Effort:   "high",
	}, i18n.En, assistantwire.ModelPickSourceChat)
	if err != nil {
		t.Fatalf("seed external pick: %v", err)
	}

	// Remove the selected model from the external connection while leaving a usable replacement.
	l.External.Models = l.External.Models[1:]
	updateExternalCatalog(h.serviceHost, l)

	// Ordinary send-time validation must continue to reject the removed model.
	if _, err := c.ExternalPickContext(ctx, "server", "main", old); err == nil || err.Error() != i18n.Err("external-adapter.model_not_found").Error() {
		t.Fatalf("ExternalPickContext before recovery = %v, want external-adapter.model_not_found", err)
	}

	// BotMainModel resolves the saved external selection without calling sendModel or mutating settings.
	putsBefore := st.puts
	sendCalled := false
	launcher, current, effort, err := c.BotMainModel(ctx, "server", "main", i18n.En, func(context.Context, string, string, map[string]any, i18n.Lang) error {
		sendCalled = true
		return errors.New("sendModel must not be called for persisted external pick")
	})
	if err != nil {
		t.Fatalf("BotMainModel failed for removed external model: %v", err)
	}
	if sendCalled {
		t.Fatal("BotMainModel unexpectedly called sendModel for external pick")
	}
	if launcher != old.Launcher || current != "vendor/model-one" || effort != "high" {
		t.Fatalf("BotMainModel = (%q, %q, %q), want (%q, %q, %q)", launcher, current, effort, old.Launcher, "vendor/model-one", "high")
	}
	if st.puts != putsBefore {
		t.Fatalf("BotMainModel wrote settings %d times, want 0", st.puts-putsBefore)
	}
	if kept, ok := c.ModelPickOf(ctx, "server", "main"); !ok || kept != old {
		t.Fatalf("saved pick changed during read: got %+v (ok=%v), want %+v", kept, ok, old)
	}

	// Catalog lookup lists the usable replacement and omits the removed model.
	res, err := c.AskLauncherModels(ctx, "server", launcher, false)
	if err != nil {
		t.Fatalf("AskLauncherModels: %v", err)
	}
	if !ListsModel(res, "vendor/model-two") || ListsModel(res, "vendor/model-one") {
		t.Fatalf("catalog after removal = %+v, want only vendor/model-two", res.Models)
	}

	// A failed replacement attempt preserves the prior saved pick.
	if _, err := c.PickModelWithSource(ctx, "main", "server", proto.ModelPick{
		Launcher: launcher,
		Model:    "vendor/missing",
		Effort:   effort,
	}, i18n.En, assistantwire.ModelPickSourceChat); err == nil {
		t.Fatal("expected unknown replacement model to fail")
	}
	if kept, ok := c.ModelPickOf(ctx, "server", "main"); !ok || kept != old {
		t.Fatalf("failed replacement mutated saved pick: got %+v (ok=%v), want %+v", kept, ok, old)
	}

	// Selecting the usable replacement persists it on the same connection and restores send validation.
	replaced, err := c.PickModelWithSource(ctx, "main", "server", proto.ModelPick{
		Launcher: launcher,
		Model:    "vendor/model-two",
		Effort:   effort,
	}, i18n.En, assistantwire.ModelPickSourceChat)
	if err != nil {
		t.Fatalf("PickModelWithSource replacement: %v", err)
	}
	if replaced.Launcher != old.Launcher || replaced.Model != "vendor/model-two" || replaced.Effort != "high" {
		t.Fatalf("replacement pick = %+v", replaced)
	}
	if _, err := c.ExternalPickContext(ctx, "server", "main", replaced); err != nil {
		t.Fatalf("ExternalPickContext after recovery = %v", err)
	}
}

func TestBotMainModelExternalRefusals(t *testing.T) {
	noopSend := func(context.Context, string, string, map[string]any, i18n.Lang) error {
		return errors.New("sendModel should not run")
	}

	t.Run("scope required", func(t *testing.T) {
		ctx := WithLauncherPurpose(t.Context(), "assistant")
		c, h, _, l := newBotMainExternalFixture(t)
		if _, err := c.PickModelWithSource(ctx, "main", "server", proto.ModelPick{Launcher: l.Name, Model: "vendor/model-one"}, i18n.En, assistantwire.ModelPickSourceChat); err != nil {
			t.Fatal(err)
		}
		h.externalScope = func(context.Context, string, string) bool { return false }
		_, _, _, err := c.BotMainModel(ctx, "server", "main", i18n.En, noopSend)
		requireExternalError(t, err, "scope_required")
	})

	t.Run("credentials missing", func(t *testing.T) {
		ctx := WithLauncherPurpose(t.Context(), "assistant")
		c, h, _, l := newBotMainExternalFixture(t)
		if _, err := c.PickModelWithSource(ctx, "main", "server", proto.ModelPick{Launcher: l.Name, Model: "vendor/model-one"}, i18n.En, assistantwire.ModelPickSourceChat); err != nil {
			t.Fatal(err)
		}
		l.External.CredentialState = "missing"
		updateExternalCatalog(h.serviceHost, l)
		_, _, _, err := c.BotMainModel(ctx, "server", "main", i18n.En, noopSend)
		requireExternalError(t, err, "credentials_missing")
	})

	t.Run("connection removed", func(t *testing.T) {
		ctx := WithLauncherPurpose(t.Context(), "assistant")
		c, h, _, l := newBotMainExternalFixture(t)
		if _, err := c.PickModelWithSource(ctx, "main", "server", proto.ModelPick{Launcher: l.Name, Model: "vendor/model-one"}, i18n.En, assistantwire.ModelPickSourceChat); err != nil {
			t.Fatal(err)
		}
		h.serviceHost.mu.Lock()
		h.serviceHost.launcherList = slices.DeleteFunc(slices.Clone(h.serviceHost.launcherList), func(x proto.Launcher) bool { return x.Name == l.Name })
		h.serviceHost.mu.Unlock()
		_, _, _, err := c.BotMainModel(ctx, "server", "main", i18n.En, noopSend)
		requireExternalError(t, err, "target_not_found")
	})

	t.Run("other agent kind", func(t *testing.T) {
		ctx := WithLauncherPurpose(t.Context(), "assistant")
		c, h, _, l := newBotMainExternalFixture(t)
		if _, err := c.PickModelWithSource(ctx, "main", "server", proto.ModelPick{Launcher: l.Name, Model: "vendor/model-one"}, i18n.En, assistantwire.ModelPickSourceChat); err != nil {
			t.Fatal(err)
		}
		h.serviceHost.setSessions("server", proto.Session{SessionID: "main", Assistant: true, Agent: "codex", Launcher: "cx"})
		_, _, _, err := c.BotMainModel(ctx, "server", "main", i18n.En, noopSend)
		var other *LauncherOtherKind
		if !errors.As(err, &other) {
			t.Fatalf("BotMainModel on codex conversation = %v, want *LauncherOtherKind", err)
		}
	})

	t.Run("unreadable pick book fails closed", func(t *testing.T) {
		ctx := WithLauncherPurpose(t.Context(), "assistant")
		c, h, _, _ := newBotMainExternalFixture(t)
		h.logicalPickErr = errors.New("synthetic store failure")
		_, _, _, err := c.BotMainModel(ctx, "server", "main", i18n.En, noopSend)
		if err == nil || err.Error() != i18n.Err("assistant-model_pick.err_unreadable").Error() {
			t.Fatalf("BotMainModel with unreadable pick book = %v, want err_unreadable", err)
		}
	})
}

func TestBotMainModelDelegatesNonExternalToSendModel(t *testing.T) {
	ctx := WithLauncherPurpose(t.Context(), "assistant")
	c, _, _, _ := newBotMainExternalFixture(t)

	// No persisted pick: delegates to sendModel.
	calls := 0
	launcher, current, effort, err := c.BotMainModel(ctx, "server", "main", i18n.En, func(_ context.Context, machine, sid string, p map[string]any, _ i18n.Lang) error {
		calls++
		if machine != "server" || sid != "main" {
			t.Fatalf("unexpected target %s/%s", machine, sid)
		}
		p["launcher"], p["model"], p["effort"] = "gw", "m1", "medium"
		return nil
	})
	if err != nil || calls != 1 || launcher != "gw" || current != "m1" || effort != "medium" {
		t.Fatalf("unpicked BotMainModel = (%q, %q, %q, %v) calls=%d", launcher, current, effort, err, calls)
	}

	// Non-external persisted pick: still delegates to sendModel and propagates its error.
	if err := c.SetModelPick(ctx, "main", &ModelPick{MachineID: "server", Launcher: "gw", Model: "m2"}); err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("synthetic sendModel refusal")
	_, _, _, err = c.BotMainModel(ctx, "server", "main", i18n.En, func(context.Context, string, string, map[string]any, i18n.Lang) error {
		calls++
		return wantErr
	})
	if !errors.Is(err, wantErr) || calls != 2 {
		t.Fatalf("non-external pick BotMainModel = %v (calls=%d), want %v", err, calls, wantErr)
	}
}
