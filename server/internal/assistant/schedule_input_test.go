//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/promptcontent"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskInputSourceUsesOneSkillEnvironment(t *testing.T) {
	f := readyHub()
	s := newTestService(t, f)
	const (
		machine  = "server"
		source   = "source-chat"
		cwd      = "/work/review"
		launcher = "claude-review"
	)
	f.known[source] = true
	f.setSessions(machine, proto.Session{SessionID: source, Cwd: cwd, Launcher: launcher, Assistant: true})
	f.zshrc = map[string][]proto.Launcher{machine: {{Name: "claude", Agent: "claude"}, {Name: launcher, Agent: "claude"}}}
	task := schedule.Task{ID: "review", Title: "Review", Prompt: "Read the notes", Repeat: schedule.RepeatOnce,
		At: time.Now().Add(time.Hour), Enabled: true, MachineID: machine, SessionID: source}
	setTasks(s, task)

	// The source owns its profile on the node. A task-owned chat without this session
	// would have a different inventory, even if it exposed a skill with the same name.
	profile := t.TempDir()
	catalog := assistantskills.Catalog{Version: 1, Complete: true,
		Skills: assistantskills.Bind(profile, []assistantskills.Entry{{Name: "Review notes", Source: "user"}})}
	readContext := func(node string, raw json.RawMessage) map[string]any {
		t.Helper()
		var p map[string]any
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if node != machine || p["session_id"] != source || p["cwd"] != cwd || p["launcher"] != launcher ||
			p["config_dir"] != nil || p["skill_owner"] != s.skillOwner() {
			t.Fatalf("source skill context differs: %s %v", node, p)
		}
		return p
	}
	contentCalls, catalogCalls := 0, 0
	f.answerNode("assistant.content", func(node string, raw json.RawMessage) (any, error) {
		p := readContext(node, raw)
		if len(p) != 5 {
			t.Errorf("assistant.content received unexpected fields: %v", p)
		}
		if text, _ := p["text"].(string); contentCalls > 0 {
			if _, err := assistantskills.Resolve(text, catalog.Skills); err != nil || text == "" {
				t.Fatalf("save did not validate the selected source skill: %q, %v", text, err)
			}
		}
		contentCalls++
		return map[string]bool{"valid": true}, nil
	})
	f.answerNode("skills.list", func(node string, raw json.RawMessage) (any, error) {
		p := readContext(node, raw)
		if len(p) != 6 || p["catalog"] != true || p["machine_id"] != machine {
			t.Fatalf("catalog received unexpected fields: %v", p)
		}
		catalogCalls++
		return catalog, nil
	})

	w := request(s, "POST", "/api/v1/assistant/tasks/input-context", `{"id":"review","catalog":true}`)
	var preview struct {
		TaskInput bool `json:"task_input"`
		Catalog   assistantskills.Catalog
	}
	if err := json.Unmarshal(w.Body.Bytes(), &preview); w.Code != 200 || err != nil || !preview.TaskInput || len(preview.Catalog.Skills) != 1 {
		t.Fatalf("preview: %d %s (%v)", w.Code, w.Body, err)
	}
	prompt := `<persona-context kind="skill" ref="` + preview.Catalog.Skills[0].ID + `">Review notes</persona-context>` + "\n\nReview the notes"
	body, _ := json.Marshal(map[string]any{"structured_prompt": prompt})
	if r := request(s, "PUT", "/api/v1/assistant/tasks/review", string(body)); r.Code != 200 {
		t.Fatalf("save: %d %s", r.Code, r.Body)
	}
	if r := request(s, "POST", "/api/v1/assistant/tasks/review/run", "{}"); r.Code != 200 {
		t.Fatalf("run: %d %s", r.Code, r.Body)
	}
	last := f.lastSend(t)
	if last["session_id"] != source || last["launcher"] != launcher || last["config_dir"] != nil ||
		last["task_input"] != true || last["skill_owner"] != s.skillOwner() || contentCalls != 2 || catalogCalls != 2 {
		t.Fatalf("dispatch did not retain the previewed source: %v; content %d, catalog %d", last, contentCalls, catalogCalls)
	}
}

func TestTaskInputContentUsesManagerOriginDecision(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newStorelessService(t, f)
	const machine, source = "server", "inbox-source"
	target := schedule.TaskInputTarget{TaskExecution: schedule.TaskExecution{MachineID: machine, Cwd: "/work", Launcher: "claude"}, Session: source}
	for _, tc := range []struct{ stored, expected string }{{OriginInbox, OriginInbox}, {OriginUser, ""}} {
		s.originSet(t.Context(), machine, source, tc.stored, "", "")
		f.answerNode("assistant.content", func(node string, raw json.RawMessage) (any, error) {
			var params map[string]any
			if err := json.Unmarshal(raw, &params); err != nil {
				t.Fatal(err)
			}
			if node != machine || params["session_id"] != source || params["origin"] != tc.expected || params["origin_known"] != true {
				t.Fatalf("content check used a different origin decision: %s %v", node, params)
			}
			return map[string]bool{"valid": true}, nil
		})
		if err := s.schedule().CheckTaskContent(t.Context(), target, ""); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTaskInputPreviewMatchesSavedCronDestination(t *testing.T) {
	const oldCron = "0 9 * * *"
	const ownDir = "/home/me/.persona/assistant"
	const sourceDir = "/work/source"
	scopes := make(map[string]string)
	for _, tc := range []struct {
		name, repeat string
		cron         *string
		wantRule     string
		wantSession  string
		wantDir      string
	}{
		{"legacy one-off echo", schedule.RepeatOnce, nil, oldCron, "", ownDir},
		{"explicit one-off", schedule.RepeatOnce, new(""), "", "origin", sourceDir},
		{"explicit cron update", schedule.RepeatCron, new("@hourly"), "@hourly", "", ownDir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := readyHub()
			f.known["origin"] = true
			f.setSessions("server", proto.Session{SessionID: "origin", Assistant: true, Cwd: sourceDir, Launcher: "claude"})
			f.answerNode("assistant.directory", func(string, json.RawMessage) (any, error) {
				return map[string]string{"cwd": ownDir}, nil
			})
			f.answerNode("skills.list", func(string, json.RawMessage) (any, error) {
				return assistantskills.Catalog{Version: 1, Complete: true, Skills: []assistantskills.Entry{{ID: "review", Name: "Review"}}}, nil
			})
			contentCalls := 0
			f.answerNode("assistant.content", func(_ string, raw json.RawMessage) (any, error) {
				var target struct {
					SessionID string `json:"session_id"`
					Cwd       string `json:"cwd"`
				}
				if err := json.Unmarshal(raw, &target); err != nil {
					return nil, err
				}
				if target.SessionID != tc.wantSession || target.Cwd != tc.wantDir {
					t.Errorf("content check %d resolved session %q and cwd %q, want %q and %q", contentCalls+1, target.SessionID, target.Cwd, tc.wantSession, tc.wantDir)
				}
				contentCalls++
				return map[string]bool{"valid": true}, nil
			})
			s := newTestService(t, f)
			old := schedule.Task{ID: "job", Title: "Review", Prompt: "Original", Repeat: schedule.RepeatCron, Cron: oldCron,
				Enabled: true, MachineID: "server", SessionID: "origin", FreshEachRun: true}
			setTasks(s, old)

			draft := map[string]any{"id": old.ID, "repeat": tc.repeat, "session_id": old.SessionID}
			if tc.cron != nil {
				draft["cron"] = *tc.cron
			}
			body, _ := json.Marshal(draft)
			preview := request(s, "POST", "/api/v1/assistant/tasks/input-context", string(body))
			var context struct {
				TaskInput  bool   `json:"task_input"`
				SkillScope string `json:"skill_scope"`
			}
			if err := json.Unmarshal(preview.Body.Bytes(), &context); err != nil || preview.Code != http.StatusOK ||
				!context.TaskInput || context.SkillScope == "" || contentCalls != 1 {
				t.Fatalf("context preview: %d %s", preview.Code, preview.Body.String())
			}
			scopes[tc.name] = context.SkillScope
			if kept, _ := taskByID(s, old.ID); kept.Repeat != old.Repeat || kept.Cron != old.Cron || kept.Prompt != old.Prompt {
				t.Fatal("preview changed the stored task")
			}

			draft["title"] = old.Title
			draft["at"] = time.Now().Add(time.Hour).UTC()
			draft["enabled"] = true
			draft["structured_prompt"] = `<persona-context kind="skill" ref="review">Review</persona-context>` + "\n\nCheck the notes"
			body, _ = json.Marshal(draft)
			saved := request(s, "PUT", "/api/v1/assistant/tasks/"+old.ID, string(body))
			if saved.Code != http.StatusOK || contentCalls != 2 {
				t.Fatalf("save: %d %s", saved.Code, saved.Body.String())
			}
			task, _ := taskByID(s, old.ID)
			if task.Cron != tc.wantRule || task.ContinuesSource() != (tc.wantSession != "") || !task.PromptSelections {
				t.Fatalf("saved rule or destination differs from preview: repeat %q, cron %q, continues source %t", task.Repeat, task.Cron, task.ContinuesSource())
			}

			run := request(s, "POST", "/api/v1/assistant/tasks/"+old.ID+"/run", "{}")
			if run.Code != http.StatusOK {
				t.Fatalf("Run now: %d %s", run.Code, run.Body.String())
			}
			send := f.lastSend(t)
			session, _ := send["session_id"].(string)
			if session != tc.wantSession || send["task_input"] != true {
				t.Fatalf("run used the wrong session or selection mode: session %q, task_input %v", session, send["task_input"])
			}
		})
	}
	if scopes["legacy one-off echo"] != scopes["explicit cron update"] || scopes["explicit one-off"] == scopes["explicit cron update"] {
		t.Fatal("catalog scope must follow the resolved conversation, including when the schedule changes")
	}
}

func TestTaskInputSaveReopenAndBothRunPaths(t *testing.T) {
	f := newFakeHub().withMachine()
	f.sessions["remote"] = nil
	f.zshrc = map[string][]proto.Launcher{"remote": {{Name: "claude", Agent: "claude"}}}
	s := newTestService(t, f)
	setTasks(s)
	content := 0
	var resumedSession string
	f.answerNode("assistant.content", func(machine string, raw json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if p["text"] == "" {
			return map[string]bool{"valid": true}, nil
		}
		content++
		if machine != "remote" || p["cwd"] != "/work/project" || p["launcher"] != "claude" || p["skill_owner"] != s.skillOwner() || p["config_dir"] != meetingProfile || strings.Contains(p["text"].(string), "Literal reference") {
			t.Fatalf("save context: %s %v", machine, p)
		}
		return map[string]any{"valid": true}, nil
	})
	f.answerNode("skills.list", func(machine string, raw json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if machine != "remote" || p["cwd"] != "/work/project" {
			t.Fatalf("run catalog: %s %v", machine, p)
		}
		catalog := assistantskills.Catalog{Version: 1, Complete: true}
		if (p["session_id"] == "" && p["config_dir"] == meetingProfile) || (resumedSession != "" && p["session_id"] == resumedSession) {
			catalog.Skills = []assistantskills.Entry{{ID: "review", Name: "Review"}}
		}
		return catalog, nil
	})
	prompt := `<persona-context kind="skill" ref="review">Review</persona-context>` + "\n" + `<persona-context kind="file" path="notes.txt" machine="remote" cwd="/work/project" launcher="claude" runtime="">Notes</persona-context>` + "\n\n" + `<persona-context kind="skill" ref="literal">Literal reference</persona-context>` + "\nReview files"
	preview := func(payload map[string]any) {
		t.Helper()
		payload["catalog"] = true
		body, _ := json.Marshal(payload)
		got := request(s, "POST", "/api/v1/assistant/tasks/input-context", string(body))
		if got.Code != 200 || !strings.Contains(got.Body.String(), `"id":"review"`) {
			t.Fatalf("profile-specific preview: %d %s", got.Code, got.Body.String())
		}
	}
	preview(map[string]any{"execution_machine_id": "remote", "cwd": "/work/project", "model": "test-model"})
	body, _ := json.Marshal(map[string]any{"title": "Review", "structured_prompt": prompt, "repeat": "interval", "every_minutes": 30, "enabled": true, "execution_machine_id": "remote", "cwd": "/work/project", "model": "test-model"})
	r := request(s, "POST", "/api/v1/assistant/tasks", string(body))
	if r.Code != 200 {
		t.Fatalf("save: %d %s", r.Code, r.Body.String())
	}
	var reply struct{ Task schedule.Task }
	_ = json.Unmarshal(r.Body.Bytes(), &reply)
	if reply.Task.Prompt != prompt || !reply.Task.PromptSelections || content != 1 {
		t.Fatalf("save lost references: %+v", reply)
	}
	restarted := newServiceOn(t, f, s.store())
	reopened := restarted.schedule().TasksView(context.Background(), nil)
	if len(reopened) != 1 || reopened[0].Prompt != prompt || !reopened[0].PromptSelections {
		t.Fatalf("reopen: %+v", reopened)
	}
	manual := request(s, "POST", "/api/v1/assistant/tasks/"+reply.Task.ID+"/run", "{}")
	if manual.Code != 200 {
		t.Fatal(manual.Body.String())
	}
	var first proto.Session
	err := json.Unmarshal(manual.Body.Bytes(), &first)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.lastSend(t); got["task_input"] != true || got["skill_owner"] != s.skillOwner() || !strings.Contains(got["text"].(string), `path="notes.txt"`) || got["cwd"] != "/work/project" || got["model"] != "test-model" || got["config_dir"] != meetingProfile {
		t.Fatalf("manual start lost selection or execution parameters: %v", got)
	}
	f.setSessions("remote", proto.Session{SessionID: first.SessionID, Assistant: true, Cwd: "/work/project", Launcher: "claude", Agent: "claude"})
	resumedSession = first.SessionID
	preview(map[string]any{"id": reply.Task.ID})
	task, _ := taskByID(s, reply.Task.ID)
	if _, err := s.schedule().RunTask(task, time.Now(), time.Now(), false, false); err != nil {
		t.Fatal(err)
	}
	if got := f.lastSend(t); got["task_input"] != true || got["skill_owner"] != s.skillOwner() || got["session_id"] != resumedSession || !strings.Contains(got["text"].(string), `ref="review"`) {
		t.Fatalf("resume lost refs: %v", got)
	}
	f.answerNode("assistant.content", func(string, json.RawMessage) (any, error) { return nil, errors.New("reference changed") })
	before, err := s.models().ModelRecord(t.Context(), "task."+reply.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	edit := strings.NewReplacer(`"title":"Review"`, `"title":"Changed"`, `"model":"test-model"`, `"model":"new-model"`).Replace(string(body))
	r = request(s, "PUT", "/api/v1/assistant/tasks/"+reply.Task.ID, edit)
	if r.Code == 200 {
		t.Fatal("stale reference accepted")
	}
	kept, _ := taskByID(s, reply.Task.ID)
	after, err := s.models().ModelRecord(t.Context(), "task."+reply.Task.ID)
	if err != nil || before != after || kept.Prompt != prompt || kept.Title != "Review" {
		t.Fatal("failed save changed task")
	}
}

func TestTaskInputOfflineRefusalIsAtomic(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	setTasks(s, schedule.Task{ID: "offline", Title: "Plain", Prompt: "Notes", Repeat: schedule.RepeatInterval, EveryMinutes: 30})
	f.devices = []Device{{ID: "server", Online: false}}
	prompt := `<persona-context kind="file" machine="server" path="notes" cwd="/work" launcher="claude">Notes</persona-context>`
	body, _ := json.Marshal(map[string]any{"title": "Changed", "structured_prompt": prompt, "repeat": "interval", "every_minutes": 30})
	r := request(s, "PUT", "/api/v1/assistant/tasks/offline", string(body))
	task, _ := taskByID(s, "offline")
	if r.Code == 200 || task.Prompt != "Notes" || task.Title != "Plain" || f.sent() != 0 {
		t.Fatalf("offline edit: %d %+v", r.Code, task)
	}
}

func TestTaskInputLiteralPromptsStayLiteral(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	setTasks(s)
	const block = `<persona-context kind="skill" ref="review">Review</persona-context>`
	const prompt = block + "\n\nExplain the example"
	body, _ := json.Marshal(map[string]any{"prompt": prompt, "prompt_selections": true, "repeat": "interval", "every_minutes": 30})
	got := request(s, "POST", "/api/v1/assistant/tasks", string(body))
	if got.Code != 200 {
		t.Fatal(got.Body.String())
	}
	attestScheduleOwner(t, s, "server", "source")
	routine, _ := json.Marshal(map[string]any{"title": "Routine", "prompt": prompt, "time": "12:00", "user_requested": true})
	if _, err := s.schedule().ToolScheduleRoutine(t.Context(), "server", "source", routine); err != nil {
		t.Fatal(err)
	}
	followup, _ := json.Marshal(map[string]any{"prompt": prompt, "at": "30m"})
	if _, err := s.schedule().ToolScheduleFollowup(t.Context(), "server", "source", followup); err != nil {
		t.Fatal(err)
	}
	tasks := s.schedule().TasksView(t.Context(), nil)
	if len(tasks) != 3 {
		t.Fatalf("expected three independent tasks, got %d", len(tasks))
	}
	for _, task := range tasks {
		msg := schedule.TaskPrompt(task, time.Now(), time.Now(), time.UTC, true, false, false)
		refs, err := assistantskills.References(msg)
		if task.Prompt != prompt || task.PromptSelections || !strings.Contains(msg, prompt) || err != nil || len(refs) != 0 {
			t.Fatalf("literal task promoted to a selection: %+v %s", task, msg)
		}
	}
	body, _ = json.Marshal(map[string]any{"structured_prompt": "Read the notes", "repeat": "interval", "every_minutes": 30})
	if r := request(s, "POST", "/api/v1/assistant/tasks", string(body)); r.Code != 400 {
		t.Fatalf("structured writes require selections: %d %s", r.Code, r.Body.String())
	}
}

func TestTaskInputDispatchKeepsLiteralFileExample(t *testing.T) {
	const prompt = `<persona-context kind="file" title="Notes" path="notes.txt" machine="server" cwd="/work" launcher="claude">Notes</persona-context>` +
		"\n\nExplain this example from our documentation."

	check := func(t *testing.T, send map[string]any, session string) {
		t.Helper()
		text, _ := send["text"].(string)
		gotSession, _ := send["session_id"].(string)
		if gotSession != session || !strings.Contains(text, prompt) {
			t.Fatalf("literal task content or destination changed: session %q, text %q", gotSession, text)
		}
		files, err := promptcontent.Files(text)
		if err != nil || len(files) != 0 || send["task_input"] != nil || send["skill_owner"] != nil {
			t.Fatalf("literal file example was sent as a selection: task_input %v, skill_owner %v, files %d, error %v",
				send["task_input"], send["skill_owner"], len(files), err)
		}
	}

	t.Run("saved task starts and resumes its own chat", func(t *testing.T) {
		f := newFakeHub().withMachine()
		s := newStorelessService(t, f)
		task := schedule.Task{ID: "legacy", Title: "Review", Prompt: prompt, Repeat: schedule.RepeatDaily, Time: "12:00", Enabled: true}
		setTasks(s, task)
		first, err := runNow(t, s, task.ID)
		if err != nil || first.SessionID == "" {
			t.Fatalf("start: %+v, %v", first, err)
		}
		check(t, f.lastSend(t), "")
		resumed, err := runNow(t, s, task.ID)
		if err != nil || resumed.SessionID != first.SessionID {
			t.Fatalf("resume: %+v, %v", resumed, err)
		}
		check(t, f.lastSend(t), first.SessionID)
	})

	t.Run("tool-authored follow-up continues its source", func(t *testing.T) {
		f := readyHub()
		s := newStorelessService(t, f)
		const source = "source"
		f.known[source] = true
		f.setSessions("server", proto.Session{SessionID: source, Assistant: true, Cwd: "/work", Launcher: "claude"})
		setTasks(s)
		args, _ := json.Marshal(map[string]any{"title": "Review", "prompt": prompt, "at": "30m"})
		if _, err := s.schedule().ToolScheduleFollowup(t.Context(), "server", source, args); err != nil {
			t.Fatal(err)
		}
		tasks := s.schedule().TasksView(t.Context(), nil)
		if len(tasks) != 1 || tasks[0].Prompt != prompt || tasks[0].PromptSelections || tasks[0].SessionID != source {
			t.Fatalf("tool did not save the literal follow-up: %+v", tasks)
		}
		resumed, err := runNow(t, s, tasks[0].ID)
		if err != nil || resumed.SessionID != source {
			t.Fatalf("source: %+v, %v", resumed, err)
		}
		check(t, f.lastSend(t), source)
	})
}

func TestTaskInputToolPromptEditsAreLiteral(t *testing.T) {
	for _, tool := range []string{"followup", "routine"} {
		t.Run(tool, func(t *testing.T) {
			s := newStorelessService(t, newFakeHub())
			const prefix = `<persona-context kind="skill" ref="example">Example</persona-context>`
			task := schedule.Task{ID: "job", Title: "Review", Prompt: prefix + "\n\nReview notes", PromptSelections: true, Repeat: schedule.RepeatDaily, Time: "12:00", Enabled: true}
			setTasks(s, task)
			run := schedule.ScheduleRun{Kind: "routine", RefID: task.ID, Title: task.Title, Status: schedule.RunOK, MachineID: "server", SessionID: "run"}
			s.schedule().RecordRun(run)
			rendered := schedule.TaskPrompt(task, time.Now(), time.Now(), time.UTC, false, false, false)
			if !schedule.SameText(rendered, task.Prompt) || !schedule.CopiesRun(run, "", rendered) {
				t.Fatalf("run header no longer identifies its task: %q", rendered)
			}

			metadata, _ := json.Marshal(map[string]any{"id": task.ID, "title": task.Title})
			if _, err := s.schedule().ToolScheduleRoutine(t.Context(), "server", "run", metadata); err != nil {
				t.Fatal(err)
			}
			kept, _ := taskByID(s, task.ID)
			if kept.Title != task.Title || kept.Prompt != task.Prompt || !kept.PromptSelections {
				t.Fatal("a metadata-only edit removed the owner's selections")
			}

			if tool == "followup" {
				args, _ := json.Marshal(map[string]any{"at": "30m", "prompt": rendered})
				if _, err := withConsentApproved(t, s, func() (string, error) {
					return s.schedule().ToolScheduleFollowup(t.Context(), "server", "run", args)
				}); err != nil {
					t.Fatal(err)
				}
			} else {
				args, _ := json.Marshal(map[string]any{"id": task.ID, "prompt": task.Prompt})
				if _, err := withConsentApproved(t, s, func() (string, error) {
					return s.schedule().ToolScheduleRoutine(t.Context(), "server", "run", args)
				}); err != nil {
					t.Fatal(err)
				}
			}
			tasks := s.schedule().TasksView(t.Context(), nil)
			if len(tasks) != 1 || tasks[0].ID != task.ID || tasks[0].Prompt != task.Prompt || tasks[0].PromptSelections {
				t.Fatalf("tool write must save literal text on the existing task: %+v", tasks)
			}
		})
	}
}

func TestTaskInputOwnerCanPauseWithUnavailableReferences(t *testing.T) {
	const prompt = `<persona-context kind="skill" ref="review">Review</persona-context>` + "\n\nReview notes"
	const path = "/api/v1/assistant/tasks/job"
	for _, unavailable := range []string{"offline", "stale"} {
		t.Run(unavailable, func(t *testing.T) {
			f := newFakeHub().withMachine()
			s := newTestService(t, f)
			if unavailable == "offline" {
				f.devices = []Device{{ID: "server", Online: false}}
			}
			f.answerNode("assistant.directory", func(string, json.RawMessage) (any, error) {
				return map[string]string{"cwd": "/work"}, nil
			})
			checks := 0
			f.answerNode("assistant.content", func(string, json.RawMessage) (any, error) {
				checks++
				return nil, errors.New("the selected skill was removed")
			})
			task := schedule.Task{ID: "job", Title: "Review", Prompt: prompt, PromptSelections: true, Enabled: true,
				Repeat: schedule.RepeatDaily, Time: "12:00", Weekdays: []int{1, 3}, ExecutionMachineID: "server"}
			for _, edit := range []struct {
				name, path string
				body       any
				enabled    bool
			}{
				{"Web toggle", path, map[string]any{"title": task.Title, "structured_prompt": prompt, "repeat": task.Repeat, "cron": "",
					"session_id": "", "time": task.Time, "weekdays": task.Weekdays, "enabled": false, "every_minutes": 0, "permission_mode": ""}, false},
				{"legacy task client", path, map[string]any{"title": task.Title, "prompt": prompt, "repeat": task.Repeat,
					"time": task.Time, "weekdays": task.Weekdays, "execution_machine_id": task.ExecutionMachineID, "enabled": false}, false},
				{"legacy routines client", "/api/v1/assistant/routines", map[string]any{"routines": []schedule.Task{{
					ID: task.ID, Title: task.Title, Prompt: prompt, Time: task.Time, Weekdays: task.Weekdays, Enabled: false,
				}}}, false},
				{"sparse pause", path, map[string]any{"enabled": false}, false},
				{"sparse rename", path, map[string]any{"title": "Renamed"}, true},
			} {
				t.Run(edit.name, func(t *testing.T) {
					setTasks(s, task)
					before := checks
					body, _ := json.Marshal(edit.body)
					r := request(s, "PUT", edit.path, string(body))
					kept, _ := taskByID(s, task.ID)
					if r.Code != 200 || kept.Enabled != edit.enabled || kept.DisabledAt.IsZero() != edit.enabled ||
						kept.Prompt != prompt || !kept.PromptSelections || kept.Repeat != task.Repeat || kept.Time != task.Time ||
						!slices.Equal(kept.Weekdays, task.Weekdays) || kept.ExecutionMachineID != task.ExecutionMachineID || checks != before || f.sent() != 0 {
						t.Fatalf("edit: %d %s; stored %+v; validation calls %d", r.Code, r.Body, kept, checks-before)
					}
					if edit.name == "sparse rename" && kept.Title != "Renamed" {
						t.Fatal("rename was not saved")
					}
				})
			}

			for _, edit := range []struct {
				name string
				body map[string]any
			}{
				{"enable", map[string]any{"enabled": true}},
				{"cadence", map[string]any{"enabled": false, "time": "13:00"}},
				{"new reference", map[string]any{"enabled": false, "structured_prompt": strings.ReplaceAll(prompt, "review", "other")}},
				{"execution context", map[string]any{"enabled": false, "cwd": "/work/new"}},
				{"delivery", map[string]any{"enabled": false, "inbox": "every"}},
			} {
				t.Run(edit.name, func(t *testing.T) {
					old := task
					if edit.name == "enable" {
						old.Enabled = false
					}
					setTasks(s, old)
					before := checks
					body, _ := json.Marshal(edit.body)
					r := request(s, "PUT", path, string(body))
					kept, _ := taskByID(s, task.ID)
					if r.Code == 200 || !reflect.DeepEqual(kept, old) || f.sent() != 0 {
						t.Fatalf("changed run settings with unavailable references: %d %s; stored %+v", r.Code, r.Body, kept)
					}
					if unavailable == "stale" && checks != before+1 {
						t.Fatalf("the stale reference was not validated: %d %s", r.Code, r.Body)
					}
				})
			}
		})
	}
}

func TestTaskInputOwnerEnableValidatesSavedSelections(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	const prefix = `<persona-context kind="skill" ref="review">Review</persona-context>`
	task := schedule.Task{ID: "job", Title: "Review", Prompt: prefix + "\n\nReview notes", PromptSelections: true, Repeat: schedule.RepeatDaily, Time: "12:00"}
	setTasks(s, task)
	f.answerNode("assistant.directory", func(string, json.RawMessage) (any, error) {
		return map[string]string{"cwd": "/work"}, nil
	})
	checks := 0
	f.answerNode("assistant.content", func(_ string, raw json.RawMessage) (any, error) {
		checks++
		var params map[string]any
		if err := json.Unmarshal(raw, &params); err != nil || params["text"] != prefix {
			t.Fatalf("unexpected validation request: %s (%v)", raw, err)
		}
		return map[string]bool{"valid": true}, nil
	})

	legacy := task
	legacy.Enabled = true
	body, _ := json.Marshal(map[string]any{"routines": []schedule.Task{legacy}})
	r := request(s, "PUT", "/api/v1/assistant/routines", string(body))
	kept, _ := taskByID(s, task.ID)
	if r.Code != 400 || kept.Enabled || checks != 0 {
		t.Fatalf("legacy bulk edit changed the approved schedule: %d %s; stored %+v", r.Code, r.Body, kept)
	}

	r = request(s, "PUT", "/api/v1/assistant/tasks/job", `{"enabled":true}`)
	kept, _ = taskByID(s, task.ID)
	if r.Code != 200 || !kept.Enabled || !kept.PromptSelections || kept.Prompt != task.Prompt || checks != 1 || f.sent() != 0 {
		t.Fatalf("enable: %d %s; stored %+v; validation calls %d", r.Code, r.Body, kept, checks)
	}
}

func TestTaskInputLegacyBatchKeepsStoredApproval(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	const approved = `<persona-context kind="skill" ref="review">Review</persona-context>` + "\n\nReview notes"
	task := schedule.Task{ID: "review", Title: "Review", Prompt: approved, PromptSelections: true, Repeat: schedule.RepeatDaily, Time: "12:00", Enabled: true}
	plain := schedule.Task{ID: "plain", Title: "Plain", Prompt: "Summarize yesterday", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true}
	setTasks(s, task, plain)
	batch := func(tasks ...schedule.Task) int {
		body, _ := json.Marshal(map[string]any{"routines": tasks})
		return request(s, "PUT", "/api/v1/assistant/routines", string(body)).Code
	}

	changed := task
	changed.Prompt = "Summarize the review notes"
	changed.Time = "13:00"
	renamed := plain
	renamed.Title = "Summary"
	status := batch(renamed, changed)
	kept, _ := taskByID(s, task.ID)
	keptPlain, _ := taskByID(s, plain.ID)
	if status != 400 || !reflect.DeepEqual(kept, task) || !reflect.DeepEqual(keptPlain, plain) {
		t.Fatalf("legacy batch changed an approved routine or partially saved: %d", status)
	}

	paused := task
	paused.Title, paused.Enabled = "Daily review", false
	renamed.Prompt = "Summarize today"
	status = batch(renamed, paused)
	kept, _ = taskByID(s, task.ID)
	keptPlain, _ = taskByID(s, plain.ID)
	if status != 200 || kept.Enabled || kept.Title != paused.Title || !kept.PromptSelections || kept.Prompt != approved ||
		keptPlain.Title != renamed.Title || keptPlain.Prompt != renamed.Prompt {
		t.Fatalf("legacy metadata or plain edit failed: %d", status)
	}

	body, _ := json.Marshal(map[string]any{"prompt": changed.Prompt, "time": changed.Time})
	r := request(s, "PUT", "/api/v1/assistant/tasks/review", string(body))
	kept, _ = taskByID(s, task.ID)
	if r.Code != 200 || kept.PromptSelections || kept.Prompt != changed.Prompt || kept.Time != changed.Time || f.sent() != 0 {
		t.Fatalf("single-task plain replacement failed: %d %s", r.Code, r.Body)
	}
}
