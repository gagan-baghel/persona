package lark

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestBotModelsListsAndReplacesRemovedExternalModel(t *testing.T) {
	ctx := t.Context()
	f := newFakeHub()
	s := newTestService(t, f)
	s.ch().main = "main"
	s.chat().setBotCurrent(botTarget{Kind: targetMain})

	extLauncher := proto.ExternalLauncherName("sample-adapter", "sample-target")
	saved := proto.ModelPick{Launcher: extLauncher, Model: "vendor/model-one", Effort: "high"}
	available := []proto.AgentModel{{ID: "vendor/model-two", Name: "Second model"}}
	var pickCalls int
	var pickErr error
	var mainErr error

	s.ch().catalog = func(q assistantwire.ChatModelQuery) (assistantwire.ChatModelCatalog, error) {
		if !q.IncludeListed || q.Target.MachineID != "server" || q.Target.SessionID != "main" {
			t.Fatalf("target = %+v", q)
		}
		return assistantwire.ChatModelCatalog{Launcher: saved.Launcher, Current: proto.ExecutionSpec{Model: saved.Model, Effort: saved.Effort}, Listed: proto.LauncherModels{Models: available}, CandidateListed: q.Candidate == available[0].ID}, mainErr
	}
	s.ch().switchModel = func(q assistantwire.ChatModelSwitchReq) (assistantwire.ChatModelSwitchResult, error) {
		pickCalls++
		if q.Target.SessionID != "main" || q.Target.MachineID != "server" || q.ListedLauncher != extLauncher || q.MessageID != "om_model" || q.Patch.Effort != "" {
			t.Fatalf("unexpected switch %+v", q)
		}
		if pickErr == nil {
			saved.Model = q.Patch.Model
		}
		return assistantwire.ChatModelSwitchResult{Outcome: assistantwire.ChatSwitched}, pickErr
	}

	var notes []string
	f.answerApp(AppFeishu, FeishuText, func(raw json.RawMessage) (any, error) {
		var p struct{ Text string }
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		notes = append(notes, p.Text)
		return map[string]any{}, nil
	})
	run := func(cmd string) string {
		t.Helper()
		before := len(notes)
		handled, rest := s.chat().botCommand(ctx, FeishuFeatures{Main: true}, "om_model", cmd, "", "")
		if !handled || rest != "" || len(notes) != before+1 {
			t.Fatalf("botCommand(%q): handled=%v rest=%q notes=%d", cmd, handled, rest, len(notes)-before)
		}
		return notes[len(notes)-1]
	}

	// /modellist shows available replacements without writing.
	got := run("/modellist")
	if !strings.Contains(got, extLauncher) || !strings.Contains(got, "vendor/model-one") || !strings.Contains(got, "• vendor/model-two") {
		t.Fatalf("/modellist note = %q", got)
	}
	if pickCalls != 0 || saved.Model != "vendor/model-one" {
		t.Fatalf("/modellist mutated selection: pickCalls=%d saved=%+v", pickCalls, saved)
	}

	// Unknown model is rejected before PickModel and preserves saved selection.
	got = run("/modelchange vendor/absent")
	if !strings.Contains(got, "vendor/absent") {
		t.Fatalf("/modelchange unknown note = %q", got)
	}
	if pickCalls != 0 || saved.Model != "vendor/model-one" {
		t.Fatalf("unknown /modelchange mutated selection: pickCalls=%d saved=%+v", pickCalls, saved)
	}

	// PickModel error preserves saved selection.
	pickErr = errors.New("catalog changed")
	got = run("/modelchange vendor/model-two")
	if !strings.Contains(got, "catalog changed") || saved.Model != "vendor/model-one" {
		t.Fatalf("failed PickModel: note=%q saved=%+v", got, saved)
	}

	// Valid replacement saves on the same connection and keeps effort.
	pickErr = nil
	got = run("/modelchange vendor/model-two")
	if !strings.Contains(got, "vendor/model-two") {
		t.Fatalf("successful /modelchange note = %q", got)
	}
	if saved.Launcher != extLauncher || saved.Model != "vendor/model-two" || saved.Effort != "high" {
		t.Fatalf("saved pick after replacement = %+v", saved)
	}

	// A failed catalog lookup prevents a switch.
	mainErr = i18n.Err("external-adapter.credentials_missing")
	beforePick := pickCalls
	got = run("/modellist")
	if !strings.Contains(got, i18n.Localize(mainErr, s.chat().botLang(ctx))) || pickCalls != beforePick {
		t.Fatalf("catalog error on /modellist: note=%q pickCalls=%d", got, pickCalls)
	}
	got = run("/modelchange vendor/model-two")
	if !strings.Contains(got, i18n.Localize(mainErr, s.chat().botLang(ctx))) || pickCalls != beforePick {
		t.Fatalf("catalog error on /modelchange: note=%q pickCalls=%d", got, pickCalls)
	}
}

func TestModelChangeRememberedCustom(t *testing.T) {
	f := newFakeHub()
	s := newTestService(t, f)
	s.ch().main = "main"
	s.chat().setBotCurrent(botTarget{Kind: targetMain})
	const id = "vendor/sample-custom"
	s.chat().setBotCurrent(botTarget{Kind: targetPersona, SessionID: "side", MachineID: "server"})
	s.ch().catalog = func(q assistantwire.ChatModelQuery) (assistantwire.ChatModelCatalog, error) {
		if q.Target.SessionID != "side" {
			t.Fatalf("catalog target %+v", q)
		}
		return assistantwire.ChatModelCatalog{Launcher: "claude", Listed: proto.LauncherModels{Models: []proto.AgentModel{{ID: id, Custom: true}}}, CandidateListed: q.Candidate == id}, nil
	}
	var saved proto.ModelPick
	s.ch().switchModel = func(q assistantwire.ChatModelSwitchReq) (assistantwire.ChatModelSwitchResult, error) {
		if q.Target.SessionID != "side" {
			t.Fatalf("switch target %+v", q)
		}
		saved = proto.ModelPick{Launcher: q.ListedLauncher, Model: q.Patch.Model}
		return assistantwire.ChatModelSwitchResult{Outcome: assistantwire.ChatSwitched}, nil
	}
	var note struct{ Text string }
	f.answerApp(AppFeishu, FeishuText, func(raw json.RawMessage) (any, error) {
		return map[string]any{}, json.Unmarshal(raw, &note)
	})
	run := func(cmd string) {
		t.Helper()
		if handled, rest := s.chat().botCommand(t.Context(), FeishuFeatures{Main: true}, "om_model", cmd, "", ""); !handled || rest != "" {
			t.Fatalf("command %q not handled", cmd)
		}
	}
	run("/modellist")
	if !strings.Contains(note.Text, "• "+id) || saved.Model != "" {
		t.Fatalf("list = %q, saved = %+v", note.Text, saved)
	}
	run("/modelchange " + id)
	if saved.Model != id || saved.Launcher != "claude" {
		t.Fatalf("selection = %+v, note = %q", saved, note.Text)
	}
}

func TestBotModelsReceiptsAndTarget(t *testing.T) {
	f := newFakeHub()
	s := newTestService(t, f)
	s.ch().main = "main"
	s.chat().setBotCurrent(botTarget{Kind: targetMain})
	s.chat().rememberBotThread("parent", botTarget{Kind: targetPersona, MachineID: "server", SessionID: "selected"}, "")
	f.answerApp(AppFeishu, FeishuText, func(json.RawMessage) (any, error) { return struct{}{}, nil })
	s.ch().catalog = func(q assistantwire.ChatModelQuery) (assistantwire.ChatModelCatalog, error) {
		if q.Target.SessionID != "selected" {
			t.Fatal(q.Target)
		}
		return assistantwire.ChatModelCatalog{Launcher: "gw", CandidateListed: true}, nil
	}
	for outcome, key := range map[assistantwire.ChatSwitchOutcome]string{assistantwire.ChatQueued: "model_queued", assistantwire.ChatSwitching: "model_switching", assistantwire.ChatRefused: "model_refused"} {
		s.ch().switchModel = func(q assistantwire.ChatModelSwitchReq) (assistantwire.ChatModelSwitchResult, error) {
			if q.Target.SessionID != "selected" || q.MessageID != "om_change" {
				t.Fatal(q)
			}
			return assistantwire.ChatModelSwitchResult{Outcome: outcome}, nil
		}
		s.chat().botModels(t.Context(), FeishuFeatures{Main: true}, "om_change", "/modelchange", "m1", "", "parent")
		notes := f.appParams(AppFeishu, FeishuText)
		if len(notes) == 0 || notes[len(notes)-1]["text"] != i18n.T(s.chat().botLang(t.Context()), "assistant-feishu_cards."+key) {
			t.Fatalf("%s: %v", outcome, notes)
		}
	}
}

func TestBotModelsUnsetHooks(t *testing.T) {
	s := newTestService(t, newFakeHub())
	if got, err := s.SessionModelCatalog(t.Context(), assistantwire.ChatModelQuery{}); err != nil || got.Launcher != "" {
		t.Fatal(got, err)
	}
	if got, err := s.SwitchSessionModel(t.Context(), assistantwire.ChatModelSwitchReq{}); err != nil || got.Outcome != "" {
		t.Fatal(got, err)
	}
}
