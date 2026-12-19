package larkcli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/connectorwire"
	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
)

func exampleReleaseRule() ReleaseCardRule {
	return ReleaseCardRule{BotID: "cli_example", BotIDType: "app_id", Host: "releases.example.com", Path: "/workspaces/{scope}/releases/{id}", Platform: "example", Site: "region-a"}
}
func exampleReleaseMessage() adapter.Message {
	raw, _ := json.Marshal(`<card title="Release review">
**Applicant**: example-user
**Service**: example-service
**Status**: Pending review
[Approve] [View details](https://releases.example.com/workspaces/example/releases/0009007199254740993)
</card>`)
	return adapter.Message{MessageID: "om_example", MsgType: "interactive", ChatType: "p2p", ChatID: "oc_example", Sender: adapter.Sender{ID: "cli_example", IDType: "app_id", SenderType: "app"}, Content: raw}
}
func TestReleaseCardVerification(t *testing.T) {
	rules := []ReleaseCardRule{exampleReleaseRule()}
	m := exampleReleaseMessage()
	if e := releaseFromMessage(m, rules); e == nil || e.ID != "0009007199254740993" || e.Scope != "example" {
		t.Fatal("verified detail link not parsed losslessly")
	}
	for _, name := range []string{"group", "human", "wrong-bot", "wrong-id-type", "plain-text", "wrong-host", "port", "credentials", "encoded-path", "other-path", "ambiguous", "deleted"} {
		t.Run(name, func(t *testing.T) {
			x := m
			switch name {
			case "group":
				x.ChatType = "group"
			case "human":
				x.Sender.SenderType = "user"
				x.Sender.IDType = "open_id"
			case "wrong-bot":
				x.Sender.ID = "cli_other"
			case "wrong-id-type":
				x.Sender.IDType = "open_id"
			case "plain-text":
				x.MsgType = "text"
			case "deleted":
				x.Deleted = true
			default:
				text := messageText(x)
				switch name {
				case "wrong-host":
					text = strings.ReplaceAll(text, "releases.example.com", "other.example.com")
				case "port":
					text = strings.ReplaceAll(text, "releases.example.com", "releases.example.com:443")
				case "credentials":
					text = strings.ReplaceAll(text, "https://", "https://user@")
				case "encoded-path":
					text = strings.ReplaceAll(text, "/example/", "/%65xample/")
				case "other-path":
					text = strings.ReplaceAll(text, "/releases/", "/builds/")
				case "ambiguous":
					text += " https://releases.example.com/workspaces/example/releases/other"
				}
				x.Content, _ = json.Marshal(text)
			}
			if releaseFromMessage(x, rules) != nil {
				t.Fatal("unverified card accepted")
			}
		})
	}
}

// TestReleaseCardRepeatedDetailLinks mirrors the real card shape: the same release appears in several buttons
// with different query parameters, while unrelated links (for example an environment ticket) use another path.
// Identical entities are not ambiguity, and unrelated paths are ignored rather than making the card ambiguous.
func TestReleaseCardRepeatedDetailLinks(t *testing.T) {
	rule := exampleReleaseRule()
	rule.Query = map[string]string{"is_from_lark_aggregate": "true"}
	m := exampleReleaseMessage()
	text := messageText(m) + `
[Pipeline](https://releases.example.com/workspaces/example/releases/0009007199254740993?is_from_lark_aggregate=true&pipelineId=1)
[Pipeline](https://releases.example.com/workspaces/example/releases/0009007199254740993?is_from_lark_aggregate=true&stage=2)
[Environment](https://releases.example.com/environments/tickets/3)
`
	m.Content, _ = json.Marshal(text)
	e := releaseFromMessage(m, []ReleaseCardRule{rule})
	if e == nil || e.ID != "0009007199254740993" || e.Scope != "example" {
		t.Fatal("repeated links to one verified release were not normalized")
	}
	// A second release on the same configured path is still ambiguous.
	ambiguous := text + " [Other](https://releases.example.com/workspaces/example/releases/4?is_from_lark_aggregate=true)"
	m.Content, _ = json.Marshal(ambiguous)
	if e := releaseFromMessage(m, []ReleaseCardRule{rule}); e != nil {
		t.Fatal("two releases on one card accepted")
	}
}

// TestReleaseCardSanitizedProviderShapes keeps the two observed provider layouts without any real app ID, namespace,
// person, workspace or ticket: a TCC review card with one detail link, and a Bits update card whose repeated links
// carry changing pipeline parameters and whose environment-ticket link is a different entity kind.
func TestReleaseCardSanitizedProviderShapes(t *testing.T) {
	cases := []struct {
		name string
		rule ReleaseCardRule
		card string
		want *connectorwire.ReleaseEntity
	}{
		{
			name: "tcc review",
			rule: ReleaseCardRule{BotID: "cli_tcc_example", BotIDType: "app_id", Host: "cloud.example.test",
				Path: "/tcc/namespace/{scope}/publish-details/{id}", Platform: "tcc", Site: "cn",
				Query: map[string]string{"x-bc-region-id": "example"}},
			card: `<card title="Release review">
Applicant: example-user
Reviewer: example-reviewer
Target: TCC example.namespace release 2830000000000001 (prod)
[Open](https://cloud.example.test/tcc/namespace/example.namespace/publish-details/2830000000000001?x-bc-region-id=example)
</card>`,
			want: &connectorwire.ReleaseEntity{Platform: "tcc", Site: "cn", Scope: "example.namespace", ID: "2830000000000001"},
		},
		{
			name: "bits update",
			rule: ReleaseCardRule{BotID: "cli_bits_example", BotIDType: "app_id", Host: "bits.example.test",
				Path: "/devops/{scope}/release/releaseTicket/detail/{id}", Platform: "bits", Site: "cn"},
			card: `<card title="Release update">
[Ticket](https://bits.example.test/devops/3900000000/release/releaseTicket/detail/1260000000001?is_from_lark_aggregate=true&template=example)
[Pipeline](https://bits.example.test/devops/3900000000/release/releaseTicket/detail/1260000000001?is_from_lark_aggregate=true&stage=0001&pipelineId=0002)
[Environment](https://bits.example.test/env/life/example/pipelines/ticket/2120000000000000)
</card>`,
			want: &connectorwire.ReleaseEntity{Platform: "bits", Site: "cn", Scope: "3900000000", ID: "1260000000001"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := exampleReleaseMessage()
			m.Sender.ID = string(tc.rule.BotID)
			m.Content, _ = json.Marshal(tc.card)
			got := releaseFromMessage(m, []ReleaseCardRule{tc.rule})
			if got == nil || got.Key() != tc.want.Key() {
				t.Fatalf("entity = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestReleaseGroupingEditsAndOptions(t *testing.T) {
	c := &Connector{}
	raw, _ := json.Marshal(InboxOptions{ReleaseCardRules: []ReleaseCardRule{exampleReleaseRule()}})
	if err := c.SetOptions(raw); err != nil {
		t.Fatal(err)
	}
	m := exampleReleaseMessage()
	other := m
	other.MessageID = "om_other"
	other.Content = json.RawMessage(strings.ReplaceAll(string(m.Content), "0009007199254740993", "other"))
	groups := c.groupMessages([]adapter.Message{m, other}, adapter.AuthStatus{OpenID: "ou_owner"}, nil)
	if len(groups) != 2 {
		t.Fatal("one robot's different releases share a topic")
	}
	if got := c.dedupMessages([]adapter.Message{m, m}); len(got) != 1 {
		t.Fatal("duplicate card not idempotent")
	}
	m.Content, _ = json.Marshal(strings.ReplaceAll(messageText(m), "Pending review", "Approved"))
	if got := c.dedupMessages([]adapter.Message{m}); len(got) != 1 {
		t.Fatal("card edit ignored")
	}
	last := releaseSeenKey(m, c.releaseCardRules)
	if releaseMessageID(last) != m.MessageID {
		t.Fatal("reply target not preserved")
	}
	thread := "larkcli:chat:oc_example:release:" + releaseSuffix(c.messageRelease(m))
	if id, ok := chatIDFromThread(thread); !ok || id != "oc_example" {
		t.Fatal("release suffix corrupted reply chat")
	}
	if err := c.SetOptions(json.RawMessage(`{"triage_rules":"example"}`)); err != nil {
		t.Fatal(err)
	}
	if c.messageRelease(m) == nil {
		t.Fatal("older options update discarded release rules")
	}
	restored := &Connector{}
	if err := restored.SetOptions(c.Options()); err != nil || restored.messageRelease(m) == nil {
		t.Fatal("rules lost on restart")
	}
	if err := restored.SetOptions(json.RawMessage(`{"release_card_rules":[]}`)); err != nil || restored.messageRelease(m) != nil {
		t.Fatal("explicit opt-out failed")
	}
}

func TestReleaseCardNormalizationKeepsMattersAndReplyTargets(t *testing.T) {
	m := exampleReleaseMessage()
	m.CreateTime = "2030-01-01T00:00:00Z"
	other := m
	other.MessageID = "om_other"
	other.Content = json.RawMessage(strings.ReplaceAll(string(m.Content), "0009007199254740993", "other"))
	c := followupConnector(t, []adapter.Message{m, other}, []adapter.Message{m, other})
	raw, _ := json.Marshal(InboxOptions{ReleaseCardRules: []ReleaseCardRule{exampleReleaseRule()}})
	if err := c.SetOptions(raw); err != nil {
		t.Fatal(err)
	}
	auth := adapter.AuthStatus{OpenID: "ou_owner"}
	groups := c.groupMessages([]adapter.Message{m, other}, auth, nil)
	if len(groups) != 2 {
		t.Fatalf("expected two distinct releases, got %d", len(groups))
	}
	a := c.thingForGroup(context.Background(), groups[0], auth)
	b := c.thingForGroup(context.Background(), groups[1], auth)
	if a.ReleaseEntity == nil || b.ReleaseEntity == nil || a.ReleaseEntity.Key() == b.ReleaseEntity.Key() || a.Thread == b.Thread {
		t.Fatal("card normalization lost release isolation")
	}
	if releaseMessageID(a.Last) != m.MessageID || !a.CanReply {
		t.Fatal("normalization lost the source reply target")
	}
	if strings.Contains(a.Context, "releases/other") {
		t.Fatal("another release leaked into this matter's context")
	}
}
