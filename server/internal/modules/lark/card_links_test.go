package lark

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"strings"
	"testing"
)

func TestCardLinksEscalatedLarkCard(t *testing.T) {
	ix := proto.Interaction{ID: "links", Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "Choose", Options: []proto.QuestionOption{{Label: "Allow"}}}}, Delegate: &proto.Delegate{Links: []proto.TodoCardLink{{Label: "Search change", URL: "https://example.com/search"}, {Label: "API change", URL: "https://example.com/api"}, {Label: "Unsafe", URL: "javascript:alert(1)"}}}}
	card := interactionCard(i18n.En, ix, assistantwire.AskView{}).JSON()
	for _, link := range ix.Delegate.Links[:2] {
		if !strings.Contains(card, link.URL) || !strings.Contains(card, link.Label) {
			t.Errorf("card missing %+v", link)
		}
	}
	if strings.Contains(card, "javascript:") {
		t.Fatal("unsafe link rendered")
	}
}
