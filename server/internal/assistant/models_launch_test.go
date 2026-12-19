//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestModelLaunchJSONIsDerivedAndReadOnly(t *testing.T) {
	s, _, _ := modelService(t)
	r := modelRequest(s, "GET", "", "")
	var list struct {
		Purposes []map[string]any `json:"purposes"`
	}
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &list) != nil {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	var sample []map[string]any
	for _, p := range list.Purposes {
		item := map[string]any{"id": p["id"], "kind": p["kind"]}
		if launch, ok := p["launch"]; ok {
			item["launch"] = launch
		}
		sample = append(sample, item)
		want := map[string]string{"assistant": "headless", "agent.new": "engine", "inbox.agent": "headless", "lark.agent": "headless", models.PurposeLarkxGuest: "headless", models.PurposeMain: "headless", models.PurposeSupervise: "headless", purposeMeetingRoom: "headless", models.PurposeReviewCode: "engine"}[p["id"].(string)]
		if want == "" {
			if _, ok := p["launch"]; ok {
				t.Fatalf("non-launcher serialized launch: %v", p)
			}
		} else if p["launch"] != want {
			t.Fatalf("catalog: %v, want %s", p, want)
		}
		detail := purposeOf(t, s, p["id"].(string))
		if detail.Launch != want {
			t.Fatalf("detail: %+v, want %s", detail, want)
		}
	}
	raw, err := json.Marshal(sample)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("GET /api/v1/model-config: purposes=%s", raw)
	for _, verb := range []string{"PATCH", "PUT"} {
		if r := modelRequest(s, verb, "assistant", `{"revision":0,"launch":"engine"}`); r.Code != 400 {
			t.Fatalf("%s accepted a derived field: %d %s", verb, r.Code, r.Body)
		}
	}
}

func TestConversationStartRequiresHeadless(t *testing.T) {
	s, f, _ := modelService(t)
	f.voice = []assistantwire.VoicePlugin{{ID: "voice", Name: "Voice", Default: "v1", Models: []models.ModelChoice{{ID: "v1"}}}}
	for _, id := range []string{"agent.new", "kb", "plugin.voice"} {
		setModel(t, s, models.ModelCategoryID(id), ModelBinding{Provider: "launcher.claude"})
		if _, err := s.startOn(context.Background(), "server", StartParams{Purpose: id}, false); err == nil || !strings.Contains(err.Error(), "headless") {
			t.Fatalf("%s entered assistant.send: %v", id, err)
		}
	}
	if f.sent() != 0 {
		t.Fatal("a rejected purpose reached the node")
	}
	for _, id := range []string{"", "inbox.agent", "lark.agent", "schedule"} {
		if _, err := s.startOn(context.Background(), "server", StartParams{Purpose: id}, false); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if send := f.lastSend(t); send["launch"] != "headless" {
			t.Fatalf("%s: headless launch missing: %v", id, send)
		}
	}
}

func TestAgentStartRequiresEngine(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	params, err := s.AgentStartParams(ctx, AgentStartParams{Params: map[string]any{"launch": "headless"}})
	if err != nil || params["launch"] != "engine" {
		t.Fatalf("engine launch missing: %v %v", params, err)
	}
	// A catalog regression must not send an API/plugin purpose into session.start,
	// even with a launcher binding that finishModel can otherwise apply.
	before := models.ModelPurposes
	models.ModelPurposes = append([]models.ModelPurpose(nil), models.ModelPurposes...)
	t.Cleanup(func() { models.ModelPurposes = before })
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.claude"})
	for _, kind := range []string{"api", "plugin"} {
		for i := range models.ModelPurposes {
			if models.ModelPurposes[i].ID == "agent.new" {
				models.ModelPurposes[i].Kind = kind
			}
		}
		if _, err := s.AgentStartParams(ctx, AgentStartParams{}); err == nil || !strings.Contains(err.Error(), "engine") {
			t.Fatalf("%s entered session.start: %v", kind, err)
		}
	}
}
