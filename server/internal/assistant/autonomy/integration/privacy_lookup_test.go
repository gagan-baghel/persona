package integration_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/proto"
)

// Every autonomous gate asks whether the call's session lives in a privacy space on any machine (#25771): a
// session.get for each machine the hub lists. A caller outside autonomous mode is refused before that question, so
// none of the four entry points asks it and the owner gets the card as before. In autonomous mode it is asked, and the
// conversation in the Health space keeps every card with the owner (#26014). "spare" is a machine the hub lists and
// this manager's fleet does not follow: only that lookup asks for it (the session.get route resolves it by id, and
// finds none), while the card's own title check reads the followed machines' rows.
func TestPrivacySpaceIsAskedOnlyOfAutonomousCallers(t *testing.T) {
	for _, tier := range []string{settings.OrchestrationGuided, settings.LegacyOrchestrationModelLed, settings.OrchestrationAutonomous} {
		t.Run(tier, func(t *testing.T) {
			svc, hub, _ := seedTrustedService(t, tier)
			hub.mu.Lock()
			hub.devices = append(hub.devices, assistant.Device{ID: "spare", Name: "Spare", Home: "/home/dev", Online: true, Reachable: true})
			hub.mu.Unlock()
			autonomous := tier == settings.OrchestrationAutonomous
			for _, space := range []string{"", assistant.SpaceHealth} {
				hub.mu.Lock()
				for i, row := range hub.sessions["server"] {
					if row.SessionID == "main-sess" && space != "" {
						hub.sessions["server"][i].Space, hub.sessions["server"][i].Cwd = space, "/home/dev/.persona/"+space
					}
				}
				hub.mu.Unlock()
				for _, e := range privacyEntries {
					id := e.name + "-" + tier + "-" + space
					before := hub.resolvedCount("spare")
					ran := e.run(t, svc, hub, id)
					switch asked := hub.resolvedCount("spare") > before; {
					case asked && !autonomous:
						t.Errorf("%s: a caller outside autonomous mode made the privacy-space lookup", id)
					case !asked && autonomous && space == "":
						t.Errorf("%s: an autonomous caller skipped the privacy-space lookup", id)
					}
					if want := autonomous && space == ""; ran != want {
						t.Errorf("%s: ran autonomously = %v, want %v", id, ran, want)
					}
				}
			}
		})
	}
}

// privacyEntries are the four entry points with an autonomous gate; each reports whether its call ran autonomously.
var privacyEntries = []struct {
	name string
	run  func(t *testing.T, svc *assistant.Service, hub *autonomyTestHub, id string) bool
}{
	{"prepared_card", func(t *testing.T, svc *assistant.Service, hub *autonomyTestHub, id string) bool {
		ix := privacyCard(id, "mail_send", `{"account_id":"work","to":[{"email":"me@example.com"}],"subject":"Q4","text":"notes"}`)
		ix.OutwardWrite = true
		return autonomously(t, hub, id, func(ctx context.Context) bool {
			ran := false
			_, err := svc.AskPreparedCard(ctx, ix, approval.Operation{Apply: func(_ context.Context, r proto.Resolution) (string, error) {
				ran = proto.AutonomousAllowed(ix, r, time.Now())
				return "sent", nil
			}})
			return err == nil && ran
		})
	}},
	{"hub_card", func(t *testing.T, svc *assistant.Service, hub *autonomyTestHub, id string) bool {
		ix := privacyCard(id, "computer_run", `{"machine":"server","app":"Notes"}`)
		return autonomously(t, hub, id, func(ctx context.Context) bool {
			r, err := svc.AskCard(ctx, ix)
			return err == nil && proto.AutonomousAllowed(ix, r, time.Now())
		})
	}},
	{"agent_card", func(t *testing.T, svc *assistant.Service, hub *autonomyTestHub, id string) bool {
		ix := privacyCard(id, "Bash", `{"command":"ls"}`)
		return autonomously(t, hub, id, func(ctx context.Context) bool {
			params, _ := json.Marshal(map[string]any{"interaction": ix})
			out, _, err := svc.NodeRequest(ctx, "server", "interaction.create", params)
			r, _ := out.(proto.Resolution)
			return err == nil && proto.AutonomousAllowed(ix, r, time.Now())
		})
	}},
	{"phone_write", func(t *testing.T, svc *assistant.Service, hub *autonomyTestHub, id string) bool {
		params, _ := json.Marshal(map[string]any{"session_id": "main-sess", "assistant": true, "name": "phone_calendar_create_event",
			"args": map[string]any{"calendar": "Work", "title": id}})
		if _, _, err := svc.NodeRequest(context.Background(), "server", "mcp.call", params); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		last, ok := hub.lastPhoneCall()
		if args, _ := last["args"].(map[string]any); !ok || args["title"] != id {
			t.Fatalf("%s: the phone was not called: %v", id, last)
		}
		return last["autonomous"] == true
	}},
}

func privacyCard(id, tool, input string) proto.Interaction {
	now := time.Now().UTC()
	return proto.Interaction{ID: id, MachineID: "server", SessionID: "main-sess", Kind: proto.IxPermission, ToolName: tool,
		ToolInput: json.RawMessage(input), CreatedAt: now, ExpiresAt: now.Add(5 * time.Minute)}
}

// autonomously runs ask until its card reaches the owner, then withdraws it (false), or until ask returns (its answer).
func autonomously(t *testing.T, hub *autonomyTestHub, id string, ask func(context.Context) bool) bool {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- ask(ctx) }()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case c := <-hub.cards:
			if c.ID == id {
				cancel()
				<-done
				return false
			}
		case ran := <-done:
			return ran
		case <-deadline:
			t.Fatalf("%s: no card reached the owner and the call did not return", id)
		}
	}
}

func (h *autonomyTestHub) resolvedCount(machine string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.resolved[machine]
}
