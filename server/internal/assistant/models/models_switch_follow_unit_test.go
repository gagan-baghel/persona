package models

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type multiStageFollowHost struct {
	*roleLaunchTestHost
	acrossAgents bool
	logical      []db.LogicalConversation
	byKey        map[[2]string]*db.LogicalConversation
	execMachines map[[2]string]string
	launchersByM map[string][]proto.Launcher
	resetCalled  []string
	resetFlags   []bool
}

func (h *multiStageFollowHost) FollowAcrossAgents(context.Context) bool { return h.acrossAgents }
func (h *multiStageFollowHost) StoreInstalled() bool                    { return true }
func (h *multiStageFollowHost) LogicalIndex() ([]db.LogicalConversation, map[[2]string]*db.LogicalConversation, error) {
	return h.logical, h.byKey, nil
}
func (h *multiStageFollowHost) LogicalPickConversation(_ context.Context, machine, sid string) (*db.LogicalConversation, error) {
	return h.byKey[[2]string{machine, sid}], nil
}
func (h *multiStageFollowHost) LogicalExecutionMachine(_ context.Context, machine, sid string) string {
	if m := h.execMachines[[2]string{machine, sid}]; m != "" {
		return m
	}
	return machine
}
func (h *multiStageFollowHost) LogicalUpdatePick(ctx context.Context, sid string, change func(ModelPick, bool) (*ModelPick, bool)) (bool, error) {
	for i := range h.logical {
		c := &h.logical[i]
		if c.SessionID != sid {
			continue
		}
		a, ok := c.Active()
		if !ok || a.Ordinal == 1 {
			return false, nil
		}
		next, changed := change(ModelPick{MachineID: c.MachineID, Launcher: a.Launcher, Model: a.Model, Effort: a.Effort}, true)
		if !changed {
			return true, nil
		}
		h.resetCalled = append(h.resetCalled, sid)
		h.resetFlags = append(h.resetFlags, FollowDefaultsReset(ctx))
		if next == nil {
			for j := range c.Segments {
				if c.Segments[j].State == "active" {
					c.Segments[j].Model, c.Segments[j].Effort = "", ""
				}
			}
		}
		return true, nil
	}
	return false, nil
}

func testSwitchFollowSegment(id string, ordinal int, machine, sid, engine, launcher, model, state string) logwire.Segment {
	var s logwire.Segment
	s.ID, s.Ordinal, s.MachineID, s.SessionID = id, ordinal, machine, sid
	s.Engine, s.Launcher, s.Model, s.State = engine, launcher, model, state
	return s
}

func TestConversationPicksAndPlanFollowMultiStageAndRuntime(t *testing.T) {
	c, base := newRoleLaunchComponent(t,
		proto.Launcher{Name: "claude", Source: "builtin", Agent: "claude", Assistant: true},
		proto.Launcher{Name: "agy", Source: "runtime-agy", Agent: "agy", Assistant: true},
		proto.Launcher{Name: "custom-rt", Source: "runtime-agy", Agent: "agy", Assistant: true},
	)
	activeSegConv := db.LogicalConversation{
		MachineID: "box", SessionID: "lead-multi", Epoch: 2,
		Segments: []logwire.Segment{
			testSwitchFollowSegment("seg-1", 1, "box", "lead-multi", "agy|runtime:agy", "agy", "", "retired"),
			testSwitchFollowSegment("seg-2", 2, "worker-b", "phys-2", "claude", "claude", "claude-old", "active"),
		},
	}
	deletedConv := db.LogicalConversation{
		MachineID: "box", SessionID: "lead-deleted", Epoch: 2, Deleted: true,
		Segments: []logwire.Segment{
			testSwitchFollowSegment("seg-d", 2, "box", "phys-d", "claude", "claude", "", "active"),
		},
	}
	h := &multiStageFollowHost{
		roleLaunchTestHost: base,
		acrossAgents:       true,
		logical:            []db.LogicalConversation{activeSegConv, deletedConv},
		byKey: map[[2]string]*db.LogicalConversation{
			{"box", "lead-multi"}: &activeSegConv,
		},
		execMachines: map[[2]string]string{
			{"box", "lead-multi"}: "worker-b",
		},
		launchersByM: map[string][]proto.Launcher{
			"box":      {{Name: "claude", Source: "builtin", Agent: "claude", Assistant: true}, {Name: "agy", Source: "runtime-agy", Agent: "agy", Assistant: true}},
			"worker-b": {{Name: "claude", Source: "builtin", Agent: "claude", Assistant: true}, {Name: "agy", Source: "runtime-agy", Agent: "agy", Assistant: true}},
		},
	}
	base.SetDevices(
		assistantwire.Device{ID: "box", Name: "box", Online: true, Reachable: true},
		assistantwire.Device{ID: "worker-b", Name: "worker-b", Online: true, Reachable: true},
	)
	base.HandleCalls(func(_ context.Context, machine, method string, _ any) (any, error) {
		if method == assistantwire.DeviceLaunchersList {
			return map[string]any{"launchers": h.launchersByM[machine]}, nil
		}
		return nil, assistantwire.ErrNoDevice
	})
	c.host = h
	ctx := t.Context()

	// Seed an external-adapter pick alongside the multi-stage conversation.
	extName := proto.ExternalLauncherName("adapter", "demo")
	if err := base.MemStore().PutSetting(ctx, ModelPicksKey, map[string]ModelPick{
		"chat-ext": {MachineID: "box", Launcher: extName, Model: "ext-m", At: time.Unix(10, 0).UTC()},
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveModelRecord(ctx, "assistant", 0, assistantwire.ModelBinding{Provider: "launcher.agy", Model: "gemini-4-neon"}); err != nil {
		t.Fatal(err)
	}

	e := c.modelEvaluator(ctx)
	picks := c.conversationPicks(e, nil)
	if len(picks) != 2 {
		t.Fatalf("conversationPicks = %+v, want 2 (deleted logical conversation excluded)", picks)
	}
	var multiPick assistantwire.ModelConversationPick
	for _, p := range picks {
		if string(p.SessionID) == "lead-multi" {
			multiPick = p
		}
	}
	if !multiPick.OtherEngine || multiPick.Current.Provider != "launcher.claude" {
		t.Fatalf("multi-stage pick = %+v, want OtherEngine=true and Current.Provider=launcher.claude", multiPick)
	}

	// planFollow includes multi-stage claude -> agy when acrossAgents is on, and still skips external adapters.
	out := &assistantwire.ModelSwitchAllResult{}
	sw := &switchAllPlan{
		plan: &overridePlan{live: e, next: e, inputs: inheritanceInputs{}},
		out:  out,
	}
	follow := sw.planFollow(map[string]bool{})
	if len(follow) != 1 || string(follow[0].SessionID) != "lead-multi" {
		t.Fatalf("planFollow = %+v, want only lead-multi; skipped=%+v", follow, out.Skipped)
	}
	if len(out.Skipped) != 1 || out.Skipped[0].ID != "chat-ext" || out.Skipped[0].Code != assistantwire.ModelSwitchSkipCodeKeepsItsAgent {
		t.Fatalf("expected external adapter skipped as keeps_its_agent, got %+v", out.Skipped)
	}

	// followDefaults clears the multi-stage segment pick with FollowDefaultsReset(ctx)=true and marks FollowsDefaults.
	c.followDefaults(ctx, out, follow)
	if len(h.resetCalled) != 1 || h.resetCalled[0] != "lead-multi" || !h.resetFlags[0] {
		t.Fatalf("reset calls = %v flags = %v, want lead-multi with FollowDefaultsReset=true", h.resetCalled, h.resetFlags)
	}
	if !c.FollowsDefaults(ctx, "box", "lead-multi") {
		t.Fatal("lead-multi was not marked FollowsDefaults")
	}
	if a, ok := h.logical[0].Active(); !ok || a.Model != "" || a.Effort != "" {
		t.Fatalf("active segment pick not cleared: %+v", a)
	}
}
