//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

func conversationSpecFixture(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	s, f := spaceTrackService(t)
	f.ownModels = true
	f.launcherList = []proto.Launcher{{Name: "claude"}, {Name: "codex", Agent: "codex"}}
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude", Model: "previous-model"})
	if err := s.models().SaveChannel(t.Context(), proto.ChannelConfig{
		Name: "fresh-route", BaseURL: "https://gateway.example.com", APIKey: fakeKey,
		Endpoints:   []proto.ChannelEndpoint{{Protocol: proto.ProtocolOpenAIResponses}},
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough},
	}, nil); err != nil {
		t.Fatal(err)
	}
	return s, f
}

func TestConversationStartExecutionSpec(t *testing.T) {
	for _, tc := range []struct {
		name, space, model string
		main, bus, carried bool
	}{
		{name: "Persona HTTP", main: true, model: "vendor/custom-model"},
		{name: "Space HTTP", space: "qa-plain", model: "vendor/custom-model"},
		{name: "Persona bus", main: true, bus: true, model: "vendor/custom-model"},
		{name: "Space bus", space: "qa-plain", bus: true, model: "vendor/custom-model"},
		{name: "empty-list placeholder", main: true, model: "default"},
		{name: "route overrides carried setup", main: true, carried: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := conversationSpecFixture(t)
			if tc.space != "" {
				fd := newFleetDevs()
				node := fd.add("server", "Example computer")
				node.home = f.devices[0].Home
				node.call = func(method string, params json.RawMessage) (any, error) {
					return f.DeviceCall(t.Context(), DeviceCall{Device: "server", Method: method, Params: params})
				}
				fd.setSessions("server", append([]proto.Session(nil), f.sessions["server"]...))
				s.devs = spaceDevs{fleetDevs: fd} // the fixture announces support for track spaces and SPACE.md
			}
			if tc.carried {
				if err := s.saveHandoff(t.Context(), mainHandoff{Pick: &models.ModelPick{Launcher: "claude", Model: "carried-model"}}); err != nil {
					t.Fatal(err)
				}
			}
			launcher := "claude"
			if tc.carried {
				launcher = ""
			}
			var sess proto.Session
			if tc.bus {
				var err error
				sess, err = s.Start(t.Context(), StartParams{Text: "Start on the chosen route", Launcher: launcher, Runtime: "codex", Channel: "fresh-route", Model: tc.model, Effort: "high", Main: tc.main, Space: tc.space})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				body := fmt.Sprintf(`{"prompt":"Start on the chosen route","launcher":%q,"runtime":"codex","channel":"fresh-route","model":%q,"effort":"high","main":%t,"space":%q}`, launcher, tc.model, tc.main, tc.space)
				code, started := startConv(t, s, body)
				if code != 200 {
					t.Fatalf("start HTTP status=%d", code)
				}
				sess = started
			}
			wantModel := tc.model
			if wantModel == "default" {
				wantModel = ""
			}
			params := f.lastSend(t)
			raw, err := json.Marshal(params["exec"])
			if err != nil {
				t.Fatal(err)
			}
			var turn proto.ExecTurn
			if err := json.Unmarshal(raw, &turn); err != nil {
				t.Fatal(err)
			}
			if params["launcher"] != "fresh-route-codex" || turn.Spec.Runtime != "codex" || turn.Spec.Channel != "fresh-route" || turn.Spec.Model != wantModel || turn.WireModel != wantModel {
				t.Fatalf("chosen route did not reach the node: %v, turn=%+v", params, turn)
			}
			if model, _ := params["model"].(string); model != wantModel || params["runtime"] != nil {
				t.Fatalf("legacy model/runtime hint overrode the spec: %v", params)
			}
			if sess.Space != tc.space || sess.ModelPick == nil || sess.ModelPick.Runtime != "codex" || sess.ModelPick.Channel != "fresh-route" || sess.ModelPick.Model != wantModel {
				t.Fatalf("response lost the route: %+v pick=%+v", sess, sess.ModelPick)
			}
			kept, ok, err := s.models().ReadModelPick(t.Context(), sess.MachineID, sess.SessionID)
			if err != nil || !ok || kept.Runtime != "codex" || kept.Channel != "fresh-route" || kept.Model != wantModel {
				t.Fatalf("later turns lost the route: %+v %v %v", kept, ok, err)
			}
		})
	}
}

func TestConversationStartRejectsUnknownExecutionChannel(t *testing.T) {
	s, f := conversationSpecFixture(t)
	code, _ := startConv(t, s, `{"prompt":"Do not fall back","runtime":"codex","channel":"missing","main":true}`)
	if code != 400 || f.sent() != 0 {
		t.Fatalf("invalid route reached a node: status=%d sends=%d", code, f.sent())
	}
}
