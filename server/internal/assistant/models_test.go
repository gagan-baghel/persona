//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

// The model configuration (models.go, models_launchers.go): its records, providers and keys are the assistant's; the
// hub's facts (the machines' launchers, the plugins') come from the fake hub.

// The schedule tools take a task's launcher / model / effort when they create or edit it.
func TestScheduleToolsSetATasksOwnModel(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "cheap", Model: "cheap-default"}}}
	main := ModelBinding{Provider: "launcher.claude", Model: "claude-opus-5-5", Effort: "high"}
	setModel(t, s, "assistant", main)
	tool := func(name, args string) string {
		t.Helper()
		out, err := s.runTool(ctx, "server", "main", name, json.RawMessage(args))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return out
	}
	task := func(title string) schedule.Task {
		t.Helper()
		sc := s.schedule().LoadSchedule(ctx)
		sc.Mu.Lock()
		defer sc.Mu.Unlock()
		for _, t := range sc.Tasks {
			if t.Title == title {
				return t
			}
		}
		t.Fatalf("no task %q", title)
		return schedule.Task{}
	}
	attestScheduleOwner(t, s, "server", "main")
	tool("schedule_routine", `{"title":"巡检","prompt":"看看","time":"09:00","launcher":"cheap","model":"cheap-model","effort":"low","user_requested":true}`)
	rt := task("巡检")
	if b, err := s.models().ResolveModel(ctx, "task."+rt.ID); err != nil ||
		b != (ModelBinding{Provider: "launcher.cheap", Model: "cheap-model", Effort: "low"}) {
		t.Fatalf("routine model: %+v %v", b, err)
	}
	tool("schedule_followup", `{"title":"看一眼","prompt":"看看","at":"30m","new_conversation":true,"launcher":"cheap"}`)
	fu := task("看一眼")
	if b, _ := s.models().ResolveModel(ctx, "task."+fu.ID); b.Provider != "launcher.cheap" || b.Model != "" || b.Effort != "" {
		t.Fatalf("follow-up model: %+v", b)
	}
	// An unknown launcher creates no task that cannot run.
	if _, err := s.runTool(ctx, "server", "main", "schedule_routine",
		json.RawMessage(`{"title":"坏的","prompt":"看看","time":"10:00","launcher":"no-such-launcher","user_requested":true}`)); err == nil {
		t.Fatal("an unknown launcher was accepted")
	}
	if _, ok := func() (schedule.Task, bool) {
		sc := s.schedule().LoadSchedule(ctx)
		sc.Mu.Lock()
		defer sc.Mu.Unlock()
		for _, t := range sc.Tasks {
			if t.Title == "坏的" {
				return t, true
			}
		}
		return schedule.Task{}, false
	}(); ok {
		t.Fatal("a routine that could not take its launcher was left behind")
	}
	// Editing an existing routine checks the model before saving the rest of the change.
	if _, err := s.runTool(ctx, "server", "main", "schedule_routine",
		json.RawMessage(`{"id":"`+rt.ID+`","time":"10:30","launcher":"no-such-launcher"}`)); err == nil {
		t.Fatal("an unknown launcher was accepted on an existing routine")
	}
	if got := task("巡检"); got.Time != "09:00" {
		t.Fatalf("the refused edit was partly saved: %+v", got)
	}
	// A follow-up that continues this conversation keeps its launcher; its own needs new_conversation.
	if _, err := s.runTool(ctx, "server", "main", "schedule_followup",
		json.RawMessage(`{"title":"跟进的","prompt":"看看","at":"30m","launcher":"cheap"}`)); err == nil {
		t.Fatal("a model override for a follow-up into this conversation was accepted")
	}
	if _, ok := func() (schedule.Task, bool) {
		sc := s.schedule().LoadSchedule(ctx)
		sc.Mu.Lock()
		defer sc.Mu.Unlock()
		for _, t := range sc.Tasks {
			if t.Title == "跟进的" {
				return t, true
			}
		}
		return schedule.Task{}, false
	}(); ok {
		t.Fatal("a refused follow-up was saved")
	}
	// The routine has its own model; Main chat still does not.
	if b, _ := s.models().ResolveModel(ctx, "assistant"); b != main {
		t.Fatalf("Main chat changed: %+v", b)
	}
	// Deleting it clears that, so a later task that got the same id cannot inherit it.
	tool("delete_routine", `{"id":"`+rt.ID+`"}`)
	if r, err := s.models().ModelRecord(ctx, "task."+rt.ID); err != nil || r.Binding != (ModelBinding{}) {
		t.Fatalf("deleted task kept its model configuration: %+v %v", r, err)
	}
}

// The keys are sealed with the hub's secret.key, so the keys of the providers added before they were the assistant's
// still open; a missing file is made (once, whoever comes first).
func TestProviderKeysUseTheHubsSecretKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.key")
	a := New(Options{Hub: newFakeHub(), SecretKey: path})
	sealed, err := a.models().SealKey("sk-old")
	if err != nil || sealed == "" || sealed == "sk-old" {
		t.Fatalf("%q %v", sealed, err)
	}
	if b, err := os.ReadFile(path); err != nil || len(b) != 32 {
		t.Fatalf("secret.key: %d bytes, %v", len(b), err)
	}
	b := New(Options{Hub: newFakeHub(), SecretKey: path}) // a restart, or the hub: the same file
	if plain, err := b.models().OpenKey(sealed); err != nil || plain != "sk-old" {
		t.Fatalf("%q %v", plain, err)
	}
}

// TestAutoTabNameLive names a few tasks with a real model:
// PERSONA_LIVE_AI='{"base_url":"…","api_key_file":"…","model":"…"}' go test -run AutoTabNameLive -v ./internal/assistant
func TestAutoTabNameLive(t *testing.T) {
	raw := os.Getenv("PERSONA_LIVE_AI")
	if raw == "" {
		t.Skip("PERSONA_LIVE_AI not set")
	}
	var cfg ai.Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	f := newFakeHub()
	f.hello.Models.AI = cfg
	s := newTestService(t, f)
	for _, p := range []string{"iPhone Duo 展开点击切换 agent，侧边会先收起再展开请修复", "把终端从 tab 栏去掉",
		"研究和实现怎么做飞书的 AI 分身：自动收集重要信息，判断是否需要处理，用 agent 处理并草拟回复", "fix the flaky login test on CI"} {
		start := time.Now()
		name := s.tabName(context.Background(), p)
		t.Logf("%-6s %q ← %s", time.Since(start).Round(10*time.Millisecond), name, p)
		if name == "" {
			t.Errorf("no name for %q", p)
		}
	}
}

// The model agent.new resolves to is explicit for the start: a managed gateway node keeps that Claude ID instead of
// dropping it as a mere default (node launcher_settings.go). A caller's own explicit_model stays.
func TestAgentNewModelIsExplicit(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.ag", Model: "claude-opus-5-5"})
	params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "server", Params: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if params["model"] != "claude-opus-5-5" || params["explicit_model"] != "claude-opus-5-5" {
		t.Fatalf("model %v, explicit_model %v, want claude-opus-5-5", params["model"], params["explicit_model"])
	}
	params, err = s.AgentStartParams(ctx, AgentStartParams{MachineID: "server", Params: map[string]any{"model": "claude-sonnet-5-5"}})
	if err != nil {
		t.Fatal(err)
	}
	if params["explicit_model"] != "claude-sonnet-5-5" {
		t.Fatalf("caller's explicit_model replaced: %v", params["explicit_model"])
	}
}
