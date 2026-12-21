//go:build !persona_core_only && !persona_without_imessage

package connector_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/conformance"
	"github.com/nwverse/persona/server/internal/connector/conformance/imessagetest"
	"github.com/nwverse/persona/server/internal/imessagewire"
	_ "github.com/nwverse/persona/server/internal/modules/all"
)

func init() { imessagetest.RunChild() }

func TestIMessageConformance(t *testing.T) {
	c := imessagetest.Open(t)
	conformance.Check(t, c)
}

func TestIMessageReadOnlyAdmission(t *testing.T) {
	c := imessagetest.Open(t)
	reg := connector.NewRegistry(nil)
	if err := reg.Add(c); err != nil {
		t.Fatal(err)
	}
	if reg.Get(imessagewire.ID) != c || reg.Owner("imessage_read") != c {
		t.Fatal("the registry did not admit the Messages reader")
	}
	if _, ok := connector.As[connector.Actions](c); ok || c.Manifest().Has(connector.CapOutboundSend) {
		t.Fatal("the reader acquired write access")
	}
	if action, result := reg.PrepareCall(t.Context(), "imessage_send", json.RawMessage(`{}`)); action != nil || result == nil || !result.IsError {
		t.Fatal("the registry allowed a send")
	}
	if err := c.Reply(t.Context(), connector.InboxReply{Thread: "imessage-000000000001", Text: "reply"}); err == nil {
		t.Fatal("the Inbox allowed a reply")
	}
}
