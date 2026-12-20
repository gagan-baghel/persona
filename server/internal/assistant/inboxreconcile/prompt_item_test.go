package inboxreconcile

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

func TestBuildInboxPromptItemForwardsCoverageAndAlertFields(t *testing.T) {
	conn := &assistantwire.InboxConnector{
		ContentCoverage:       connectorwire.ContentCoveragePartial,
		ContentCoverageReason: "card_title_only",
		Oncall: &connectorwire.OncallSignal{
			Severity:  connectorwire.OncallSeverityP0,
			TicketRef: "INC-9021",
			Assigned:  true,
		},
	}
	got := BuildInboxPromptItem("English", "bot", "chat", "Bot alert", "Bot: Alert", false, conn, nil, nil, nil)
	if got.ContentCoverage != "partial" || got.ContentCoverageReason != "card_title_only" {
		t.Fatalf("coverage = (%q, %q), want (partial, card_title_only)", got.ContentCoverage, got.ContentCoverageReason)
	}
	if got.AlertSeverity != "P0" || got.AlertTicketRef != "INC-9021" || !got.AlertAssigned {
		t.Fatalf("alert fields = (%q, %q, %v), want (P0, INC-9021, true)", got.AlertSeverity, got.AlertTicketRef, got.AlertAssigned)
	}

	plain := BuildInboxPromptItem("", "dm", "", "", "Hi", false, nil, nil, nil, nil)
	if plain.ContentCoverage != "" || plain.ContentCoverageReason != "" || plain.AlertSeverity != "" || plain.AlertTicketRef != "" || plain.AlertAssigned {
		t.Fatalf("unexpected non-empty fields on plain item: %+v", plain)
	}

	// Legacy connector item without explicit ContentCoverage falls back to opaque for bare [カード]/[卡片]/[card].
	legacyConn := &assistantwire.InboxConnector{Thread: "chat:oc_legacy"}
	jaLegacy := BuildInboxPromptItem("日本語", "bot", "chat", "Bot alert", "AlertBot: [カード]", false, legacyConn, nil, nil, nil)
	if jaLegacy.ContentCoverage != "opaque" || jaLegacy.ContentCoverageReason != "card_opaque" {
		t.Fatalf("Japanese legacy [カード] coverage = (%q, %q), want (opaque, card_opaque)", jaLegacy.ContentCoverage, jaLegacy.ContentCoverageReason)
	}
	// Earlier [カード] in Background history must NOT mark a clean current message opaque.
	cleanWithBg := BuildInboxPromptItem("日本語", "bot", "chat", "Bot alert",
		"Current messages (new activity):\nAlertBot: Deployment succeeded\n\nBackground history (context only, not new requests):\nAlertBot: [カード]",
		false, legacyConn, nil, nil, nil)
	if cleanWithBg.ContentCoverage != "" || cleanWithBg.ContentCoverageReason != "" {
		t.Fatalf("background [カード] polluted clean current message: (%q, %q)", cleanWithBg.ContentCoverage, cleanWithBg.ContentCoverageReason)
	}
}

func TestOwnerReplyInstructionCollectsDraftAgentAndUnconsumedInstructions(t *testing.T) {
	type entry struct {
		kind, via, detail, linkType, lm, ls string
	}
	inspect := func(e entry) (string, string, string, string, string, string) {
		return e.kind, e.via, e.detail, e.linkType, e.lm, e.ls
	}
	chain := []entry{
		{kind: "instructed", detail: "old INC-1111"},
		{kind: "confirmed"},
		{kind: "handling", via: "assistant", detail: "assistant text INC-2222", linkType: "session", lm: "mac", ls: "s1"},
		{kind: "handling", via: "user", detail: "check INC-9999", linkType: "session", lm: "mac", ls: "s1"},
	}
	got := OwnerReplyInstruction(chain, "", "mac", "s1", inspect)
	if !strings.Contains(got, "check INC-9999") {
		t.Fatalf("missing draft-agent user instruction: %q", got)
	}
	if strings.Contains(got, "INC-1111") || strings.Contains(got, "INC-2222") {
		t.Fatalf("leaked consumed or assistant entry: %q", got)
	}
}
