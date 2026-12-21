//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func launchCatalogFixture(t *testing.T) (*Service, *a2aTestHub, a2aCaller) {
	t.Helper()
	s, h, _, parent := presetsA2AFixture(t)
	ctx := t.Context()

	// Build 18 models on a managed gateway: model #2 is a cross-family experimental bridge over Anthropic Messages.
	modelList := make([]proto.ChannelModel, 0, 18)
	for i := 1; i <= 18; i++ {
		cm := proto.ChannelModel{
			Canonical: "claude-synth-" + strconv.Itoa(i),
			Efforts:   []string{"low", "medium", "high"},
		}
		if i == 2 {
			cm = proto.ChannelModel{
				Canonical: "gemini-synth-bridge",
				Family:    "gemini",
				Efforts:   []string{"medium", "high"},
				Edges: []proto.ChannelEdge{{
					Protocol: proto.ProtocolAnthropicMessages,
					Tier:     proto.EdgeBridgedExperimental,
				}},
			}
		}
		modelList = append(modelList, cm)
	}
	ch := proto.ChannelConfig{
		Name:          "gw-synth",
		DisplayName:   "Synth Gateway",
		BaseURL:       "https://gateway.example.invalid",
		APIKey:        "test-key-synthetic",
		Endpoints:     []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
		Models:        modelList,
		ModelPolicy:   &proto.ModelPolicy{Mode: proto.ModelPolicyFixed},
		Share:         "selected",
		ScopeMachines: []string{"mac", "box"},
	}
	if err := s.models().SaveChannel(ctx, ch, nil); err != nil {
		t.Fatalf("saveChannel: %v", err)
	}
	// Persist per-machine launcher snapshots so execDecl sees mac and box as known online machines.
	if err := s.store().PutSetting(ctx, models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"mac": {{Name: "claude", Agent: "claude", Source: "zshrc"}},
		"box": {{Name: "claude", Agent: "claude", Source: "zshrc"}, {Name: "codex", Agent: "codex", Source: "zshrc"}},
	}); err != nil {
		t.Fatalf("put launchersZshrcKey: %v", err)
	}
	s.models().ModelsConfigState().ZshrcMu.Lock()
	s.models().ModelsConfigState().Zshrc = nil
	s.models().ModelsConfigState().ZshrcMu.Unlock()
	return s, h, parent
}

func TestLaunchCatalogSingleProjectionAcrossFourOutlets(t *testing.T) {
	s, h, parent := launchCatalogFixture(t)
	ctx := t.Context()
	h.mu.Lock()
	h.hello.Locale = "zh-Hans"
	h.mu.Unlock()

	// 1. Outlet 1: GET /api/v1/execution/catalog preserves proto.ExecutionCatalog contract.
	code, body := launcherCall(t, s, "GET", "/api/v1/execution/catalog?machine=mac", "")
	if code != 200 {
		t.Fatalf("GET /api/v1/execution/catalog = %d: %s", code, body)
	}
	var execCat proto.ExecutionCatalog
	if err := json.Unmarshal([]byte(body), &execCat); err != nil {
		t.Fatalf("decode ExecutionCatalog: %v", err)
	}
	if len(execCat.Runtimes) == 0 || len(execCat.Channels) == 0 || len(execCat.Verdicts) == 0 {
		t.Fatalf("ExecutionCatalog missing declarations/verdicts: %+v", execCat)
	}

	// 2. Outlet 2: a2a_sessions(presets=true) returns computers[] with both presets and runtimes (capped at 16 + overflow).
	res := presetsCall(ctx, s, parent, "a2a_sessions", `{"presets":true}`)
	if res.IsError {
		t.Fatalf("a2a_sessions(presets=true): %s", resultText(res))
	}
	var a2aOut struct {
		Sessions  []map[string]any `json:"sessions"`
		Computers []a2aComputer    `json:"computers"`
	}
	if err := json.Unmarshal([]byte(resultText(res)), &a2aOut); err != nil {
		t.Fatalf("decode a2a_sessions: %v (%s)", err, resultText(res))
	}
	byMachine := map[string]a2aComputer{}
	for _, c := range a2aOut.Computers {
		byMachine[c.Machine] = c
	}
	macComp, ok := byMachine["mac"]
	if !ok || len(macComp.Presets) == 0 || len(macComp.Runtimes) == 0 {
		t.Fatalf("mac computer missing presets or runtimes: %+v", macComp)
	}

	// Verify 16-model cap, overflow count/note, and experimental bridge annotation.
	var gwChannel *assistantwire.LaunchCatalogChannel
	for ri := range macComp.Runtimes {
		if macComp.Runtimes[ri].Runtime != "claude" {
			continue
		}
		for ci := range macComp.Runtimes[ri].Channels {
			if macComp.Runtimes[ri].Channels[ci].Channel == "gw-synth" {
				gwChannel = &macComp.Runtimes[ri].Channels[ci]
			}
		}
	}
	if gwChannel == nil {
		t.Fatalf("mac claude runtimes missing gw-synth: %+v", macComp.Runtimes)
	}
	if len(gwChannel.Models) != 16 || gwChannel.MoreModels != 2 || !strings.Contains(gwChannel.MoreNote, "还有 2 个") {
		t.Fatalf("gw-synth cap/overflow = %d models, more=%d (%q), want 16 + 2", len(gwChannel.Models), gwChannel.MoreModels, gwChannel.MoreNote)
	}
	if gwChannel.Models[0].Bridged || !gwChannel.Models[0].Recommended {
		t.Fatalf("model 0 = %+v, want native recommended", gwChannel.Models[0])
	}
	if !gwChannel.Models[1].Bridged || gwChannel.Models[1].Tier != proto.EdgeBridgedExperimental ||
		gwChannel.Models[1].BridgeNote != "兼容桥（实验）" || gwChannel.Models[1].Recommended {
		t.Fatalf("model 1 = %+v, want bridged_experimental with 兼容桥（实验） and recommended=false", gwChannel.Models[1])
	}

	// Single-machine filtering on a2a_sessions.
	oneRes := presetsCall(ctx, s, parent, "a2a_sessions", `{"machine_id":"box","presets":true}`)
	if oneRes.IsError {
		t.Fatalf("a2a_sessions single machine: %s", resultText(oneRes))
	}
	var oneOut struct {
		Computers []a2aComputer `json:"computers"`
	}
	if err := json.Unmarshal([]byte(resultText(oneRes)), &oneOut); err != nil {
		t.Fatalf("decode single a2a_sessions: %v", err)
	}
	if len(oneOut.Computers) != 1 || oneOut.Computers[0].Machine != "box" {
		t.Fatalf("single machine computers = %+v, want only box", oneOut.Computers)
	}

	// 3. Outlet 3: machines_list(detail="launch") returns the exact same runtimes projection as a2a_sessions(presets=true).
	mlText, err := s.runTool(ctx, "", "", "machines_list", json.RawMessage(`{"detail":"launch"}`))
	if err != nil {
		t.Fatalf("machines_list detail=launch: %v", err)
	}
	var mlOut machinesLaunchCatalogResult
	if err := json.Unmarshal([]byte(mlText), &mlOut); err != nil {
		t.Fatalf("decode machines_list detail=launch: %v (%s)", err, mlText)
	}
	if mlOut.Detail != "launch" || len(mlOut.Computers) != 2 {
		t.Fatalf("machines_list detail=launch = %+v, want 2 online computers", mlOut)
	}
	for _, mc := range mlOut.Computers {
		a2aComp := byMachine[string(mc.Machine)]
		if !reflect.DeepEqual(mc.Runtimes, a2aComp.Runtimes) {
			t.Fatalf("machine %s runtimes diverged between machines_list and a2a_sessions:\nmachines_list: %+v\na2a_sessions:  %+v",
				mc.Machine, mc.Runtimes, a2aComp.Runtimes)
		}
	}

	// Single-machine filter on machines_list(detail="launch", machine_id="mac").
	mlOneText, err := s.runTool(ctx, "", "", "machines_list", json.RawMessage(`{"detail":"launch","machine_id":"mac"}`))
	if err != nil {
		t.Fatalf("machines_list detail=launch machine_id=mac: %v", err)
	}
	var mlOne machinesLaunchCatalogResult
	if err := json.Unmarshal([]byte(mlOneText), &mlOne); err != nil {
		t.Fatalf("decode machines_list one: %v", err)
	}
	if len(mlOne.Computers) != 1 || mlOne.Computers[0].Machine != "mac" {
		t.Fatalf("machines_list one = %+v, want only mac", mlOne.Computers)
	}

	// Unsupported detail is refused clearly.
	if _, err := s.runTool(ctx, "", "", "machines_list", json.RawMessage(`{"detail":"unknown"}`)); err == nil {
		t.Fatal("expected unsupported detail error")
	}

	// 4. Outlet 4: refusal model list formatter from the exact same CatalogView projection (capped at 8 + overflow).
	refusalList := models.FormatLaunchRefusalFromCatalog(mlOut.Computers, "mac", "claude", "gw-synth", i18n.ZhHans)
	if !strings.Contains(refusalList, "claude-synth-1 (low/medium/high)") ||
		!strings.Contains(refusalList, "gemini-synth-bridge (medium/high; 兼容桥（实验）)") ||
		!strings.Contains(refusalList, "还有 10 个，用 a2a_sessions 查") ||
		strings.Contains(refusalList, "claude-synth-9") {
		t.Fatalf("refusal list from catalog = %q", refusalList)
	}

	// Space context stays bounded (<= 600 chars) and never carries the catalog.
	spaceCtx := s.spaceContext(ctx, "qa-plain", "")
	if len([]rune(spaceCtx)) > spaceContextMax || strings.Contains(spaceCtx, "gw-synth") || strings.Contains(spaceCtx, "claude-synth") {
		t.Fatalf("space context leaked catalog or exceeded budget: %q", spaceCtx)
	}
}
