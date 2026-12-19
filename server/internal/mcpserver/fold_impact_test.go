package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/toolfold"
)

// Protocol-layer folding acceptance for #23568 and a reproducible measured-impact harness. The manager-side
// sensitivity rule (server/internal/assistant/foldadapt + toolfold.BaselineDenied) is applied here exactly as the
// root wiring does: the reply body the fake node returns is the post-baseline manager list with the toolfold marks,
// and the server's mcpserver handle builds the advertised core+meta list and the search snapshot from it. The table
// lines prefixed FOLDIMPACT are emitted through t.Log so the go test -json output carries the numbers for the
// measured-impact table. The catalog uses generic names and synthetic data only: shipped English prompt definitions,
// the checked-in phone fixture and generated generic extension tools.

// impactCatalogTool is one synthetic extension tool in the impact catalog.
type impactCatalogTool struct {
	name        string
	description string
	schema      json.RawMessage
	sensitivity string // manifest declaration: "" (default normal) | outward | high
}

// impactHeavyExtensions builds 120 generic extension tools at a realistic ~1.2 KB compact definition each, including
// six declared high-sensitivity credential/ops tools and four outward send tools. Names are generic and use synthetic values.
func impactHeavyExtensions() []impactCatalogTool {
	pad := strings.Repeat("x", 900)
	schema := json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"` + pad + `"}},"required":["query"]}`)
	var out []impactCatalogTool
	for i := 0; i < 120; i++ {
		name := fmt.Sprintf("ext_generic_%03d", i)
		sens := ""
		switch {
		case i < 6:
			name = fmt.Sprintf("ext_vault_op_%02d", i)
			sens = toolfold.SensitivityHigh.String()
		case i >= 6 && i < 10:
			name = fmt.Sprintf("ext_outward_send_%02d", i-6)
			sens = toolfold.SensitivityOutward.String()
		}
		out = append(out, impactCatalogTool{
			name:        name,
			description: "Synthetic extension capability " + name + " for the folding impact harness.",
			schema:      schema,
			sensitivity: sens,
		})
	}
	return out
}

// impactBaseCatalog loads the shipped built-in definitions (English render, excluding the two meta-tools the
// server synthesizes) plus the checked-in representative phone catalog.
func impactBaseCatalog(t *testing.T) []foldNodeTool {
	t.Helper()
	var catalog []foldNodeTool
	for _, name := range prompts.ToolNames() {
		if name == foldSearchTool || name == foldCallTool {
			continue // meta-tools are synthesized by listToolsOnce, never sent by the manager
		}
		tool := prompts.Tool(name, "en")
		catalog = append(catalog, foldNodeTool{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema})
	}
	phoneRaw, err := os.ReadFile("testdata/main_phone_tools.json")
	if err != nil {
		t.Fatalf("read phone fixture: %v", err)
	}
	var phone []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"input_schema"`
	}
	if err := json.Unmarshal(phoneRaw, &phone); err != nil {
		t.Fatal(err)
	}
	for _, p := range phone {
		catalog = append(catalog, foldNodeTool{Name: p.Name, Description: p.Description, InputSchema: p.InputSchema})
	}
	return catalog
}

// impactDeclCallback builds the toolfold sensitivity callback from the synthetic manifest
// declarations composed with the hub's exact built-in table (SensitivityOf takes the stronger
// class, so built-in high-sensitivity tool can never be downgraded).
func impactDeclCallback(exts []impactCatalogTool) func(string) toolfold.Sensitivity {
	decl := map[string]string{}
	for _, e := range exts {
		if e.sensitivity != "" {
			decl[e.name] = e.sensitivity
		}
	}
	return func(name string) toolfold.Sensitivity {
		var declared func(string) toolfold.Sensitivity
		if raw, ok := decl[name]; ok {
			class, _ := toolfold.ParseSensitivity(raw)
			declared = func(string) toolfold.Sensitivity { return class }
		}
		return toolfold.SensitivityOf(name, declared)
	}
}

// impactMeasureRow is one scene x catalog configuration measurement.
type impactMeasureRow struct {
	scene        toolfold.Scene
	config       string
	offTools     int
	offBytes     int
	onTools      int
	onBytes      int
	reductionPct float64
	sensitiveCnt int
	stable       bool
}

// impactBuildManagerReply reproduces the root manager folding wiring for one scene: the
// sensitive-tool baseline filter (exclude mode unless modeFold) with the effective allowlist, then
// the toolfold folding plan marks. It returns the reply tools in catalog order and the kept names.
func impactBuildManagerReply(t *testing.T, scene toolfold.Scene, catalog []foldNodeTool, exts []impactCatalogTool, mode string, allowlist []string, opts ...toolfold.Option) ([]foldNodeTool, []string) {
	t.Helper()
	decl := impactDeclCallback(exts)
	kept := make([]foldNodeTool, 0, len(catalog)+len(exts))
	names := make([]string, 0, len(catalog)+len(exts))
	add := func(name, desc string, schema json.RawMessage) {
		if toolfold.BaselineDenied(scene, mode, name, decl, allowlist) {
			return
		}
		kept = append(kept, foldNodeTool{Name: name, Description: desc, InputSchema: schema})
		names = append(names, name)
	}
	for _, c := range catalog {
		add(c.Name, c.Description, c.InputSchema)
	}
	for _, e := range exts {
		add(e.name, e.description, e.schema)
	}
	sizes := map[string]int{}
	for _, c := range kept {
		sizes[c.Name] = toolfold.DefinitionBytes(c.Name, c.Description, c.InputSchema)
	}
	opts = append(opts, toolfold.WithFolding(true), toolfold.WithSizes(sizes), toolfold.WithSensitivity(decl))
	plan := toolfold.Decide(toolfold.NewInput(scene, names, opts...))
	for i := range kept {
		kept[i].DeferLoading = plan.DeferAt(i)
	}
	return kept, names
}

// impactOffReply builds the pre-folding rollback reply: folding=false with the migrated legacy marks (deferring for
// assistant scenes, none for agent scenes), every tool present.
func impactOffReply(catalog []foldNodeTool, exts []impactCatalogTool, assistantScene bool) []foldNodeTool {
	all := slices.Clone(catalog)
	for _, e := range exts {
		all = append(all, foldNodeTool{Name: e.name, Description: e.description, InputSchema: e.schema})
	}
	names := make([]string, len(all))
	sizes := map[string]int{}
	for i, c := range all {
		names[i] = c.Name
		sizes[c.Name] = toolfold.DefinitionBytes(c.Name, c.Description, c.InputSchema)
	}
	plan := toolfold.Decide(toolfold.NewInput(toolfold.SceneMain, names,
		toolfold.WithDeferring(assistantScene), toolfold.WithSizes(sizes)))
	for i := range all {
		all[i].DeferLoading = plan.DeferAt(i)
	}
	return all
}

func impactListBytes(t *testing.T, body []byte) (int, []map[string]any) {
	t.Helper()
	installFoldRecorder(t, body, nil)
	res, rerr := handle(context.Background(), "test", listRequest())
	if rerr != nil {
		t.Fatalf("list: %+v", rerr)
	}
	tools := res.(map[string]any)["tools"].([]map[string]any)
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	return len(raw), tools
}

func impactIsHighSensitivity(name string, decl func(string) toolfold.Sensitivity) bool {
	return toolfold.SensitivityOf(name, decl) == toolfold.SensitivityHigh
}

// TestFoldMeasuredImpact runs the reproducible multi-scene measurement through the mcpserver list
// path and asserts the folding acceptance line (>= 70% fixed-declaration reduction in every
// scene/config, zero high-sensitivity tools advertised in the excluded scenes, canonical stability
// across shuffled reply order). The FOLDIMPACT log lines are the source for the measured-impact
// table.
func TestFoldMeasuredImpact(t *testing.T) {
	base := impactBaseCatalog(t)
	exts := impactHeavyExtensions()
	decl := impactDeclCallback(exts)
	scenes := []toolfold.Scene{
		toolfold.SceneMain, toolfold.SceneLeader, toolfold.SceneOrdinary,
		toolfold.SceneSpace, toolfold.SceneAgent, toolfold.SceneAgentLeader,
	}
	assistantScenes := map[toolfold.Scene]bool{
		toolfold.SceneMain: true, toolfold.SceneLeader: true,
		toolfold.SceneOrdinary: true, toolfold.SceneSpace: true,
	}
	var rows []impactMeasureRow
	for _, scene := range scenes {
		for _, config := range []string{"builtin_phone", "heavy_extensions"} {
			catalog := base
			var ext []impactCatalogTool
			if config == "heavy_extensions" {
				ext = exts
			}
			if assistantScenes[scene] {
				t.Setenv("PERSONA_ASSISTANT", "1")
			} else {
				t.Setenv("PERSONA_ASSISTANT", "")
			}
			offTools := impactOffReply(catalog, ext, assistantScenes[scene])
			offBody := foldReplyBody(t, "impact-off", false, offTools)
			offBytes, _ := impactListBytes(t, offBody)

			onReply, _ := impactBuildManagerReply(t, scene, catalog, ext, toolfold.SensitiveModeExclude, nil)
			onBody := foldReplyBody(t, "impact-on", true, onReply)
			onBytes, advertised := impactListBytes(t, onBody)

			// Stability: shuffled manager reply must produce the identical canonical advertisement.
			shuffled := slices.Clone(onReply)
			slices.Reverse(shuffled)
			shuffleBody := foldReplyBody(t, "impact-on-shuf", true, shuffled)
			shufBytes, _ := impactListBytes(t, shuffleBody)
			stable := shufBytes == onBytes

			sensitiveCnt := 0
			for _, tool := range advertised {
				if impactIsHighSensitivity(tool["name"].(string), decl) {
					sensitiveCnt++
				}
			}
			row := impactMeasureRow{
				scene: scene, config: config,
				offTools: len(offTools), offBytes: offBytes,
				onTools: len(advertised), onBytes: onBytes,
				reductionPct: 100 * (1 - float64(onBytes)/float64(offBytes)),
				sensitiveCnt: sensitiveCnt, stable: stable,
			}
			rows = append(rows, row)
			// Tokens use the design's compact-JSON estimate (~3.5 bytes/token); integer for the %d log verb.
			offTokens := int(float64(row.offBytes) / 3.5)
			onTokens := int(float64(row.onBytes) / 3.5)
			t.Logf("FOLDIMPACT scene=%s config=%s off_tools=%d off_bytes=%d off_tokens~%d on_tools=%d on_bytes=%d on_tokens~%d reduction_pct=%.2f sensitive_cnt=%d stable=%t",
				scene.Name(), config, row.offTools, row.offBytes, offTokens,
				row.onTools, row.onBytes, onTokens, row.reductionPct, row.sensitiveCnt, row.stable)
			if row.reductionPct < 70 {
				t.Errorf("%s/%s reduction %.2f%% below the 70%% target (off=%d on=%d)", scene.Name(), config, row.reductionPct, offBytes, onBytes)
			}
			if !stable {
				t.Errorf("%s/%s advertised bytes changed with reply order", scene.Name(), config)
			}
			if sensitiveCnt != 0 {
				t.Errorf("%s/%s advertised %d high-sensitivity tools; they must never be in the core advertisement", scene.Name(), config, sensitiveCnt)
			}
		}
	}
	// Summary line for the PR table: worst (smallest) reduction across rows.
	worst := 100.0
	for _, r := range rows {
		worst = min(worst, r.reductionPct)
	}
	t.Logf("FOLDIMPACT_SUMMARY rows=%d worst_reduction_pct=%.2f", len(rows), worst)
}

func TestST4AssistantTaskToolsStayDirect(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	catalog := impactBaseCatalog(t)
	for _, scene := range []toolfold.Scene{toolfold.SceneMain, toolfold.SceneOrdinary, toolfold.SceneSpace} {
		t.Run(scene.Name(), func(t *testing.T) {
			reply, _ := impactBuildManagerReply(t, scene, catalog, nil,
				toolfold.SensitiveModeExclude, nil, toolfold.WithTaskKernel(true))
			body := foldReplyBody(t, "st4-task-tools", true, reply)
			listBytes, advertised := impactListBytes(t, body)
			t.Logf("%s with Task Kernel: %d declarations, %d compact JSON bytes", scene, len(advertised), listBytes)
			var names []string
			for _, tool := range advertised {
				names = append(names, tool["name"].(string))
			}
			if !slices.Contains(names, "task_plan") || !slices.Contains(names, "task_review") || slices.Contains(names, "agent_start") {
				t.Errorf("expected direct task_plan and task_review and deferred agent_start, got %v", names)
			}

			res, rerr := handle(context.Background(), "test", foldCallRequest(t, foldSearchTool,
				map[string]any{"names": []string{"agent_start", "task_plan", "task_review"}}))
			if rerr != nil {
				t.Fatalf("search: %+v", rerr)
			}
			text, isError := foldResultText(t, res)
			if isError {
				t.Fatalf("search error: %s", text)
			}
			var found struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			}
			if err := json.Unmarshal([]byte(text), &found); err != nil {
				t.Fatalf("decode search reply: %v", err)
			}
			if len(found.Tools) != 1 || found.Tools[0].Name != "agent_start" {
				t.Errorf("discovery must return agent_start alone, got %v", found.Tools)
			}
		})
	}
}

func TestST4AssistantConversationRelayTools(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	catalog := impactBaseCatalog(t)
	for _, scene := range []toolfold.Scene{toolfold.SceneMain, toolfold.SceneLeader, toolfold.SceneOrdinary, toolfold.SceneSpace} {
		t.Run(scene.Name(), func(t *testing.T) {
			for _, override := range []struct {
				label  string
				folded []string
			}{
				{label: "default"},
				{label: "explicit fold", folded: []string{"conversation_send"}},
			} {
				t.Run(override.label, func(t *testing.T) {
					reply, _ := impactBuildManagerReply(t, scene, catalog, nil, toolfold.SensitiveModeExclude, nil,
						toolfold.WithPinOverrides(nil, override.folded))
					body := foldReplyBody(t, "st4-conversation-relay", true, reply)
					_, advertised := impactListBytes(t, body)
					for _, name := range []string{"conversation_send", "conversation_new", "ask_escalate", foldSearchTool, foldCallTool} {
						want := name == foldSearchTool || name == foldCallTool || (name == "conversation_send" && len(override.folded) == 0)
						got := slices.ContainsFunc(advertised, func(tool map[string]any) bool { return tool["name"] == name })
						if got != want {
							t.Errorf("%s advertised directly = %v, want %v", name, got, want)
						}
					}
					res, rerr := handle(context.Background(), "test", foldCallRequest(t, foldSearchTool,
						map[string]any{"names": []string{"ask_escalate", "conversation_new", "conversation_send"}}))
					if rerr != nil {
						t.Fatalf("search: %+v", rerr)
					}
					text, isError := foldResultText(t, res)
					if isError {
						t.Fatalf("search error: %s", text)
					}
					var found struct {
						Tools []struct {
							Name string `json:"name"`
						} `json:"tools"`
					}
					if err := json.Unmarshal([]byte(text), &found); err != nil {
						t.Fatalf("decode search reply: %v", err)
					}
					want := append([]string{"ask_escalate", "conversation_new"}, override.folded...)
					var names []string
					for _, tool := range found.Tools {
						names = append(names, tool.Name)
					}
					slices.Sort(names)
					if !slices.Equal(names, want) {
						t.Errorf("discovery returned %v, want %v", names, want)
					}
				})
			}
		})
	}
}

// TestFoldSensitiveSearchAndCallMatrix drives the meta-tools against manager-shaped replies for the
// folding scenes: excluded scenes expose no high-sensitivity tools in search and reject a
// high-sensitivity tool meta-call at the fold edge; Main discovers and dispatches high-sensitivity
// tools; an explicit allowlist grant restores search/call without putting high-sensitivity tools in
// the core; fold mode keeps high-sensitivity tools discoverable.
func TestFoldSensitiveSearchAndCallMatrix(t *testing.T) {
	base := impactBaseCatalog(t)
	exts := impactHeavyExtensions()
	decl := impactDeclCallback(exts)
	const sensitiveBuiltin = "secret_run"
	const sensitiveDeclared = "ext_vault_op_00"

	searchNames := func(t *testing.T, body []byte, args map[string]any) []string {
		t.Helper()
		installFoldRecorder(t, body, nil)
		res, rerr := handle(context.Background(), "test", foldCallRequest(t, foldSearchTool, args))
		if rerr != nil {
			t.Fatalf("search: %+v", rerr)
		}
		text, isError := foldResultText(t, res)
		if isError {
			t.Fatalf("search error: %s", text)
		}
		var reply struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if err := json.Unmarshal([]byte(text), &reply); err != nil {
			t.Fatalf("search reply: %v\n%s", err, text)
		}
		names := make([]string, 0, len(reply.Tools))
		for _, tool := range reply.Tools {
			names = append(names, tool.Name)
		}
		return names
	}

	t.Run("excluded scenes hide high-sensitivity tools from search and reject meta call", func(t *testing.T) {
		for _, scene := range []toolfold.Scene{toolfold.SceneOrdinary, toolfold.SceneSpace, toolfold.SceneAgent} {
			t.Setenv("PERSONA_ASSISTANT", "")
			reply, _ := impactBuildManagerReply(t, scene, base, exts, toolfold.SensitiveModeExclude, nil)
			body := foldReplyBody(t, "impact-matrix", true, reply)
			// Exact-name fetch for the built-in and declared high-sensitivity tools
			// must return neither (absent from snapshot).
			names := searchNames(t, body, map[string]any{"names": []string{sensitiveBuiltin, sensitiveDeclared}, "limit": 10})
			if slices.Contains(names, sensitiveBuiltin) || slices.Contains(names, sensitiveDeclared) {
				t.Errorf("%s search returned excluded high-sensitivity tool: %v", scene.Name(), names)
			}
			// Query search also must not surface them.
			q := searchNames(t, body, map[string]any{"query": "secret credential vault privileged", "limit": 10})
			for _, n := range q {
				if impactIsHighSensitivity(n, decl) {
					t.Errorf("%s query search surfaced excluded high-sensitivity tool %s", scene.Name(), n)
				}
			}
			// A meta-call naming the excluded high-sensitivity tool is rejected at the
			// fold edge without reaching the node.
			rec := installFoldRecorder(t, body, nil)
			res, rerr := handle(context.Background(), "test", foldCallRequest(t, foldCallTool,
				map[string]any{"name": sensitiveBuiltin, "arguments": map[string]any{}}))
			if rerr != nil {
				t.Fatalf("meta call: %+v", rerr)
			}
			text, isError := foldResultText(t, res)
			if !isError || !strings.Contains(text, "Unknown folded tool") {
				t.Errorf("%s: excluded high-sensitivity tool meta-call must be an isError unknown-guidance rejection, got isError=%v text=%q", scene.Name(), isError, text)
			}
			if calls := rec.callRequests(); len(calls) != 0 {
				t.Errorf("%s: excluded high-sensitivity tool meta-call must not reach the node, got %d calls", scene.Name(), len(calls))
			}
		}
	})

	t.Run("main keeps high-sensitivity tools folded and discoverable and dispatches them", func(t *testing.T) {
		t.Setenv("PERSONA_ASSISTANT", "1")
		reply, _ := impactBuildManagerReply(t, toolfold.SceneMain, base, exts, toolfold.SensitiveModeExclude, nil)
		body := foldReplyBody(t, "impact-main", true, reply)
		names := searchNames(t, body, map[string]any{"names": []string{sensitiveBuiltin, sensitiveDeclared}, "limit": 10})
		if !slices.Contains(names, sensitiveBuiltin) || !slices.Contains(names, sensitiveDeclared) {
			t.Fatalf("Main search must return folded high-sensitivity tools, got %v", names)
		}
		// The high-sensitivity tool names are not in the advertised core.
		_, advertised := impactListBytes(t, body)
		for _, tool := range advertised {
			if tool["name"] == sensitiveBuiltin || tool["name"] == sensitiveDeclared {
				t.Fatal("high-sensitivity tools must never be advertised directly in the core list")
			}
		}
		// The meta-call unpacks and reaches the node under the original name.
		rec := installFoldRecorder(t, body, nil)
		res, rerr := handle(context.Background(), "test", foldCallRequest(t, foldCallTool,
			map[string]any{"name": sensitiveBuiltin, "arguments": map[string]any{}}))
		if rerr != nil {
			t.Fatalf("main high-sensitivity tool meta call: %+v", rerr)
		}
		if _, isError := foldResultText(t, res); isError {
			t.Fatal("Main high-sensitivity tool meta-call should dispatch through the fold chain")
		}
		calls := rec.callRequests()
		if len(calls) != 1 || calls[0]["name"] != sensitiveBuiltin {
			t.Fatalf("Main high-sensitivity tool call must unpack to original name, got %+v", calls)
		}
	})

	t.Run("allowlist grant restores search and call but not core", func(t *testing.T) {
		t.Setenv("PERSONA_ASSISTANT", "1")
		reply, _ := impactBuildManagerReply(t, toolfold.SceneOrdinary, base, exts, toolfold.SensitiveModeExclude, []string{sensitiveBuiltin})
		body := foldReplyBody(t, "impact-allow", true, reply)
		names := searchNames(t, body, map[string]any{"names": []string{sensitiveBuiltin}, "limit": 10})
		if !slices.Contains(names, sensitiveBuiltin) {
			t.Fatal("allowlisted high-sensitivity tools must be searchable")
		}
		_, advertised := impactListBytes(t, body)
		for _, tool := range advertised {
			if tool["name"] == sensitiveBuiltin {
				t.Fatal("allowlisted high-sensitivity tools still must not enter the fixed core advertisement")
			}
		}
		rec := installFoldRecorder(t, body, nil)
		res, rerr := handle(context.Background(), "test", foldCallRequest(t, foldCallTool,
			map[string]any{"name": sensitiveBuiltin, "arguments": map[string]any{}}))
		if rerr != nil {
			t.Fatalf("allowlisted high-sensitivity tool meta call: %+v", rerr)
		}
		if _, isError := foldResultText(t, res); isError {
			t.Fatal("allowlisted high-sensitivity tool call should dispatch")
		}
		if calls := rec.callRequests(); len(calls) != 1 || calls[0]["name"] != sensitiveBuiltin {
			t.Fatalf("allowlisted high-sensitivity tool call must reach the node by original name: %+v", calls)
		}
		// A non-granted declared high-sensitivity tool stays excluded.
		other := searchNames(t, body, map[string]any{"names": []string{sensitiveDeclared}, "limit": 10})
		if slices.Contains(other, sensitiveDeclared) {
			t.Fatal("un-granted declared high-sensitivity tool must remain excluded")
		}
	})

	t.Run("fold mode keeps high-sensitivity tools discoverable in ordinary scene", func(t *testing.T) {
		t.Setenv("PERSONA_ASSISTANT", "1")
		reply, _ := impactBuildManagerReply(t, toolfold.SceneOrdinary, base, exts, toolfold.SensitiveModeFold, nil)
		body := foldReplyBody(t, "impact-fold", true, reply)
		names := searchNames(t, body, map[string]any{"names": []string{sensitiveBuiltin, sensitiveDeclared}, "limit": 10})
		if !slices.Contains(names, sensitiveBuiltin) || !slices.Contains(names, sensitiveDeclared) {
			t.Fatalf("fold mode must keep high-sensitivity tools searchable, got %v", names)
		}
	})
}
