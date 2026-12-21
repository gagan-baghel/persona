//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestFeishuModelCommands(t *testing.T) {
	needsLarkLayer(t)
	ctx := t.Context()
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, todoTestDB(t))
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example", Model: "m1"}})
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.gw"})
	setSettings(t, s, func(v *Settings) { v.Main = "main" })
	f.setSessions("server", proto.Session{SessionID: "main", Assistant: true, Launcher: "gw"}, proto.Session{SessionID: "side", Assistant: true, Launcher: "gw"})
	f.agentModels = map[string][]proto.AgentModel{"gw": {{ID: "m1"}, {ID: "m2"}}}
	f.answerApp(AppFeishu, FeishuText, func(json.RawMessage) (any, error) { return struct{}{}, nil })
	var note string
	s.larkModule().SetTarget(botTarget{Kind: targetMain})
	said := 0
	command := func(text string) {
		t.Helper()
		before, notes := len(sendOnces(f)), len(topicNotes(f))
		said++
		botSay(t, s, f, FeishuFeatures{Main: true}, fmt.Sprintf("om_%d", said), text, "", "")
		note = lastNote(t, f)
		if sent := len(sendOnces(f)) - before; sent != 0 || note == "" || len(topicNotes(f)) != notes+1 { // handled: answered with a note, nothing sent on
			t.Fatalf("%s: sent %d, note %q", text, sent, note)
		}
	}
	command("/modellist")
	if !strings.Contains(note, "m1") || !strings.Contains(note, "m2") {
		t.Fatalf("list: %q", note)
	}
	command("/modelchange absent")
	if _, ok := s.models().ModelPickOf(ctx, "server", "main"); ok {
		t.Fatal("unknown model was saved")
	}
	command("/modelchange m2")
	if pick, ok := s.models().ModelPickOf(ctx, "server", "main"); !ok || pick.Launcher != "gw" || pick.Model != "m2" {
		t.Fatalf("pick: %+v %v; note %q", pick, ok, note)
	}
	if p, err := send(t, s, "main", map[string]any{}); err != nil || p["model"] != "m2" {
		t.Fatalf("next message: %v %v", p, err)
	}
	for _, kind := range []string{targetAgent, targetPersona} {
		s.larkModule().SetTarget(botTarget{Kind: kind, MachineID: "server", SessionID: "side"})
		command("/modelchange m1")
		if p, _ := s.models().ModelPickOf(ctx, "server", "main"); p.Model != "m2" {
			t.Fatalf("%s changed main: %+v", kind, p)
		}
		if p, ok := s.models().ModelPickOf(ctx, "server", "side"); ok != (kind == targetPersona) || ok && p.Model != "m1" {
			t.Fatalf("%s: %+v %v %s", kind, p, ok, note)
		}
	}
	s.models().RememberCustomModel(ctx, "server", "gw", "gpt-custom")
	command("/modelchange gpt-custom")
	if p, ok := s.models().ModelPickOf(ctx, "server", "side"); !ok || p.Launcher != "gw" || p.Runtime != "claude" || p.Channel != "gw" || p.Model != "gpt-custom" {
		t.Fatalf("custom pick %+v: %s", p, note)
	}
}
