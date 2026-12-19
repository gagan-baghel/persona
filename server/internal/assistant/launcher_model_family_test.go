//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Bare family names ("gemini", "gpt", "claude") resolve to a model ID on the launcher or fail before start.

func familyModelFixture(t *testing.T, agyModels []proto.AgentModel) (*Service, *fakeHub) {
	t.Helper()
	s, f := newSpeedAgentService11141(t)
	f.agentModels = map[string][]proto.AgentModel{"agy": agyModels, "codex": {{ID: "gpt-test-main", Default: true}}}
	return s, f
}

var agyFamilyList = []proto.AgentModel{{ID: "claude-test-x"}, {ID: "gemini-test-pro"}, {ID: "gemini-test-neon-xhigh", Default: true}}

// agentStartOnce runs agent_start with args, approving its card, and answers the one session.start it sent.
func agentStartOnce(t *testing.T, s *Service, f *fakeHub, args string) (proto.ToolResult, map[string]any) {
	t.Helper()
	out := runSpeedTool11141(t, s, f, ToolCall{MachineID: "server", SessionID: "sleep-000-0000", Name: "agent_start",
		Arguments: json.RawMessage(`{"machine":"server","cwd":"/home/me/src/app","prompt":"check the build",` + args + `}`)}, true)
	starts := startsOf(f)
	if out.result.IsError {
		if len(starts) != 0 {
			t.Fatalf("a refused start reached the node: %v", starts)
		}
		return out.result, nil
	}
	if len(starts) != 1 {
		t.Fatalf("agent_start(%s): starts = %v, result %+v", args, starts, out.result)
	}
	return out.result, starts[0]
}

// The failure case: agent_start(launcher agy, model gemini) on a computer whose agy lists its models. The fit named
// the concrete model, but the launcher was not swapped and the bare name went out anyway.
func TestAgentStartSendsTheFittedModelWithoutASwap(t *testing.T) {
	s, f := familyModelFixture(t, agyFamilyList)
	res, st := agentStartOnce(t, s, f, `"launcher":"agy","model":"gemini"`)
	if res.IsError {
		t.Fatalf("agent_start: %+v", res)
	}
	if st["launcher"] != "agy" || st["model"] != "gemini-test-neon-xhigh" || st["explicit_model"] != "gemini-test-neon-xhigh" {
		t.Fatalf("session.start = %v, want agy with gemini-test-neon-xhigh (model and explicit_model)", st)
	}
	// The family name in any case, and a model ID the list has, as before.
	s, f = familyModelFixture(t, agyFamilyList)
	if _, st = agentStartOnce(t, s, f, `"launcher":"agy","model":" Gemini "`); st["model"] != "gemini-test-neon-xhigh" {
		t.Fatalf("a family name in another case: %v", st)
	}
	s, f = familyModelFixture(t, agyFamilyList)
	if _, st = agentStartOnce(t, s, f, `"launcher":"agy","model":"gemini-test-pro"`); st["model"] != "gemini-test-pro" {
		t.Fatalf("a listed model ID changed: %v", st)
	}
}

// agy's node answers an empty list on some paths (the companion away, launcher_models.go): the hub cannot read it, and
// the bare name used to go out as it was. Now agy starts on its own default, which is a Gemini model.
func TestAgentStartFamilyOnAnUnreadableListRunsTheDefault(t *testing.T) {
	s, f := familyModelFixture(t, nil)
	res, st := agentStartOnce(t, s, f, `"launcher":"agy","model":"gemini"`)
	if res.IsError {
		t.Fatalf("agent_start: %+v", res)
	}
	if !unset(st["model"]) || !unset(st["explicit_model"]) {
		t.Fatalf("session.start = %v, want no model (agy's own default)", st)
	}
	// Another family's bare name on that launcher is refused before anything starts.
	s, f = familyModelFixture(t, nil)
	if res, _ = agentStartOnce(t, s, f, `"launcher":"agy","model":"gpt"`); !res.IsError {
		t.Fatalf("gpt on agy with no list was not refused: %+v", res)
	}
}

// Existing behaviour is kept: a model of another family the list says nothing of is refused, and a model ID of no
// family the hub can tell goes on unchanged.
func TestAgentStartKeepsRefusalsAndUnknownModels(t *testing.T) {
	s, f := familyModelFixture(t, agyFamilyList)
	if res, _ := agentStartOnce(t, s, f, `"launcher":"agy","model":"gpt"`); !res.IsError {
		t.Fatalf("gpt on agy was not refused: %+v", res)
	}
	s, f = familyModelFixture(t, agyFamilyList)
	s.models().LauncherModelSet(context.Background(), "server", "agy") // a list read a moment ago, as fitStartModel checks IDs against
	if res, _ := agentStartOnce(t, s, f, `"launcher":"agy","model":"gpt-test-9"`); !res.IsError {
		t.Fatalf("a GPT model on agy was not refused: %+v", res)
	}
	s, f = familyModelFixture(t, nil)
	if _, st := agentStartOnce(t, s, f, `"launcher":"agy","model":"vendor-custom-z"`); st["model"] != "vendor-custom-z" {
		t.Fatalf("a model of no known family was touched: %v", st)
	}
}

// A preset (tier) that names a bare family, as a routing profile's dev tier may: one candidate (no candidate check)
// and several (chooseTierCandidate) both send the concrete model.
func TestAgentStartTierWithAFamilyName(t *testing.T) {
	for _, tc := range []struct {
		name string
		tier models.ModelTier
	}{
		{name: "one candidate", tier: models.ModelTier{Launcher: "agy", Model: "gemini"}},
		{name: "candidates", tier: models.ModelTier{Launcher: "agy", Model: "gemini", Candidates: []models.TierCandidate{
			{Launcher: "agy", Model: "gemini"}, {Launcher: "codex", Model: "gpt"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := familyModelFixture(t, agyFamilyList)
			putTierProfiles(t, s, "economy", map[string]models.ModelTier{"dev": tc.tier}, nil)
			res, st := agentStartOnce(t, s, f, `"tier":"dev"`)
			if res.IsError {
				t.Fatalf("agent_start: %+v", res)
			}
			if st["launcher"] != "agy" || st["model"] != "gemini-test-neon-xhigh" {
				t.Fatalf("session.start = %v, want agy with gemini-test-neon-xhigh", st)
			}
		})
	}
}

// task_plan's start (startTaskAgent): the task's bare family name is fitted on the node's start and on the task, with
// and without a swap of launcher.
func TestTaskStartSendsTheFittedModel(t *testing.T) {
	for _, tc := range []struct {
		name      string
		agyModels []proto.AgentModel
		want      string
	}{
		{name: "a readable list", agyModels: agyFamilyList, want: "gemini-test-neon-xhigh"},
		{name: "an unreadable list", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newQuietService(t)
			f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy"}, {Name: "codex", Agent: "codex"}}
			f.agentModels = map[string][]proto.AgentModel{"agy": tc.agyModels}
			task := PlanTask{Title: "Draft a synthetic summary", Prompt: "Draft a synthetic summary", Machine: "box",
				Cwd: "/code/app", Launcher: "agy", Model: "gemini"}
			if _, _, err := s.startTaskAgent(context.Background(), &task, false); err != nil {
				t.Fatalf("startTaskAgent: %v", err)
			}
			starts := startsOf(f)
			if len(starts) != 1 {
				t.Fatalf("starts: %v", starts)
			}
			st := starts[0]
			if tc.want == "" {
				if !unset(st["model"]) || !unset(st["explicit_model"]) || task.Model != "" {
					t.Fatalf("session.start = %v, task model %q; want the launcher's default", st, task.Model)
				}
				return
			}
			if st["model"] != tc.want || st["explicit_model"] != tc.want || task.Model != tc.want {
				t.Fatalf("session.start = %v, task model %q; want %q", st, task.Model, tc.want)
			}
		})
	}
}

// dispatch_start goes out without a launcher fit of its own: a bare family name Model configuration › Agents names for
// its launcher is held as a2a_send's is, so the node gets the launcher's model of that family.
func TestDispatchStartHoldsAFamilyNameFromModelConfiguration(t *testing.T) {
	s, h, _, parent := startedHostFixture(t, companionLaunchers())
	ctx := t.Context()
	h.mu.Lock()
	h.agentModels = map[string][]proto.AgentModel{"agy": agyFamilyList}
	h.mu.Unlock()
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.agy", Model: "gemini"})
	dispatch := `{"machine":"box","cwd":"/code/app","prompt":"Review the change.","message_id":"d-family"}`
	dCtx := devicewire.WithSourcePermission(ctx, testSourcePermission(parent.Ref.Session, "dispatch_start", json.RawMessage(dispatch), "bypass"))
	if res := startedCall(dCtx, s, parent, "dispatch_start", dispatch); res.IsError {
		t.Fatalf("dispatch_start: %s", resultText(res))
	}
	starts := startsOf(h.fakeHub)
	if len(starts) != 1 || starts[0]["model"] != "gemini-test-neon-xhigh" {
		t.Fatalf("starts = %v; want one start with gemini-test-neon-xhigh", starts)
	}
}

func TestAgentNotesDispatchPaths(t *testing.T) {
	for _, path := range []string{"task_plan", "agent_start"} {
		t.Run(path, func(t *testing.T) {
			start := func(t *testing.T, enabled *bool, lang string) string {
				t.Helper()
				var s *Service
				var f *fakeHub
				if path == "task_plan" {
					s, f = newQuietService(t)
				} else {
					s, f = newSpeedAgentService11141(t)
				}
				f.hello.KB = &assistantwire.KBSettings{}
				f.hello.Locale = lang
				archive := t.TempDir()
				s.knowledge = newKnowledge(s, &knowledge.Options{Dir: archive})
				t.Cleanup(s.knowledge.End)
				setSettings(t, s, func(v *Settings) { v.AgentNotesDispatch = enabled })
				for name, text := range map[string]string{
					"projects/shared": "---\nagent_notes: {always: true}\n---\n# Shared\nUse synthetic fixtures.",
					"projects/widget": "---\nagent_notes: {repos: [example/widget]}\n---\n# Widget\nCheck the repository.",
					"topics/named":    "# Named\nRead the acceptance criteria.",
					"topics/other":    "# Other\nIndex-only content.",
					"topics/large":    "# Large\n" + strings.Repeat("x", 8192),
				} {
					dir := filepath.Join(archive, name)
					if err := os.MkdirAll(dir, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "agent-notes.md"), []byte(text), 0600); err != nil {
						t.Fatal(err)
					}
				}
				f.answerNode(proto.MethodGitStatus, func(_ string, raw json.RawMessage) (any, error) {
					var in proto.GitIdentityParams
					if json.Unmarshal(raw, &in) != nil || !in.IdentityOnly || in.Cwd == "" || enabled == nil || !*enabled {
						t.Errorf("unexpected Git identity probe: %s", raw)
					}
					return proto.RepositoryIdentity{IsRepo: true, Origin: "github.com/example/widget"}, nil
				})
				const params = `"launcher":"codex","agent_notes":["named","large"]`
				var prompt string
				if path == "task_plan" {
					startPlanTask(t, s, json.RawMessage(`{"tasks":[{"title":"Check synthetic fixture","prompt":"Check the build","machine":"box","cwd":"/code/widget",`+params+`}]}`))
					starts := startsOf(f)
					if len(starts) != 1 {
						t.Fatalf("session starts: %v", starts)
					}
					prompt = starts[0]["prompt"].(string)
				} else {
					out, args := agentStartOnce(t, s, f, params)
					if out.IsError {
						t.Fatalf("agent_start failed: %s", resultText(out))
					}
					prompt = args["prompt"].(string)
				}
				return prompt
			}
			baseline := start(t, nil, "en")
			if explicit := start(t, new(false), "en"); explicit != baseline || strings.Contains(explicit, "<persona-agent-notes>") {
				t.Fatalf("explicitly disabled prompt changed:\n%s\ndefault:\n%s", explicit, baseline)
			}
			for _, lang := range []string{"en", "zh-Hans", "ja"} {
				t.Run(lang, func(t *testing.T) {
					prompt := start(t, new(true), lang)
					_, block, ok := strings.Cut(prompt, "<persona-agent-notes>")
					block, _, closed := strings.Cut(block, "</persona-agent-notes>")
					if !ok || !closed || strings.Count(prompt, "<persona-agent-notes>") != 1 ||
						!strings.Contains(block, "Read the acceptance criteria.") || !strings.Contains(block, "Check the repository.") ||
						strings.Contains(block, "Index-only content.") || strings.Contains(block, strings.Repeat("x", 100)) {
						t.Fatalf("unexpected notes block: %q", block)
					}
					golden(t, "agent_notes_dispatch_"+lang, "<persona-agent-notes>"+block+"</persona-agent-notes>")
				})
			}
		})
	}
}
