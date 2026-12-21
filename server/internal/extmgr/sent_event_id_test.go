package extmgr

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func hasValidSentEventID(m map[string]any) bool {
	s, ok := m["outbound_event_id"].(string)
	if !ok || len(s) != 36 || !strings.HasPrefix(s, "obe_") {
		return false
	}
	for i := 4; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func TestSentLedgerPathsStampOutboundEventIDAndPreserveExisting(t *testing.T) {
	ctx := context.Background()

	// 1. recordSent stamps outbound_event_id alongside existing let_through keys.
	row := sentRow(connector.Sent{
		At:        time.Now(),
		Connector: "example",
		Action:    "example_send",
		Text:      "Hello",
		Args:      json.RawMessage(`{"chat":"c1"}`),
		Through:   connector.LetThrough{Kind: connector.ThroughCard},
	}, &sentTrace{card: "ix_1"})
	lt := objectOf(t, row.LetThrough)
	if lt["kind"] != connector.ThroughCard || lt["interaction_id"] != "ix_1" || !hasValidSentEventID(lt) {
		t.Fatalf("recordSent let_through = %+v", lt)
	}

	// 2. RecordNodeSent stamps outbound_event_id without dropping existing provenance.
	h, st := larkSentManager(t)
	report := proto.LarkSent{
		Command:    "ex",
		Method:     "POST",
		Path:       "/conversations/c1/messages",
		SessionID:  "s1",
		Text:       "Hi",
		LetThrough: proto.LarkLetThrough{Kind: proto.LarkThroughCard, InteractionID: "ix_2"},
	}
	if _, err := h.RecordNodeSent(ctx, "box", larkSentParams(t, report, nil)); err != nil {
		t.Fatal(err)
	}
	rows := st.all()
	if len(rows) != 1 {
		t.Fatalf("RecordNodeSent rows = %d, want 1", len(rows))
	}
	nodeLT := objectOf(t, rows[0].LetThrough)
	if nodeLT["kind"] != proto.LarkThroughCard || nodeLT["interaction_id"] != "ix_2" || !hasValidSentEventID(nodeLT) {
		t.Fatalf("RecordNodeSent let_through = %+v", nodeLT)
	}

	// 3. writeSentRow preserves an existing outbound_event_id and stamps one when absent.
	const existingID = "obe_0123456789abcdef0123456789abcdef"
	h.writeSentRow(ctx, db.SentAsUser{
		Connector:  "example",
		Action:     "message_send",
		Text:       "Keep id",
		LetThrough: json.RawMessage(`{"kind":"user_direct","keep":"yes","outbound_event_id":"` + existingID + `"}`),
	}, "test preserve")
	rows = st.all()
	preservedLT := objectOf(t, rows[len(rows)-1].LetThrough)
	if preservedLT["outbound_event_id"] != existingID || preservedLT["keep"] != "yes" || preservedLT["kind"] != "user_direct" {
		t.Fatalf("writeSentRow overwrote existing event_id: %+v", preservedLT)
	}

	// 4. recordMentionSent stamps outbound_event_id via writeSentRow.
	pc := extensionChannel{
		item:      channel.Item{ID: "agent-ch", Connector: "example", Kind: channel.KindMention},
		extension: nil,
	}
	h.recordMentionSent(ctx, pc, channel.SendParams{Kind: channel.OutAnswer, Text: "Answer body"}, channel.SendResult{MessageID: "m_1"}, proto.ToneCardRef{})
	rows = st.all()
	mentionLT := objectOf(t, rows[len(rows)-1].LetThrough)
	if mentionLT["kind"] != string(channel.KindMention) || mentionLT["channel"] != "agent-ch" || !hasValidSentEventID(mentionLT) {
		t.Fatalf("recordMentionSent let_through = %+v", mentionLT)
	}
}

func TestManagerConnectorVisibleMetaReturnsClonedManifestMetadata(t *testing.T) {
	var nilMgr *Manager
	if p, a := nilMgr.ConnectorVisibleMeta("example"); p != nil || a != nil {
		t.Fatalf("nil manager returned %v, %v", p, a)
	}
	reg := connector.NewRegistry(nil)
	origPrefixes := []string{"ch_", "usr_"}
	origAutolinks := []string{"!"}
	if err := reg.Add(visibleObserveFakeConnector{
		id: "examplechat",
		manifest: connector.Manifest{
			HandlePrefixes: origPrefixes,
			Autolinks:      origAutolinks,
		},
	}); err != nil {
		t.Fatal(err)
	}
	m := &Manager{connectors: reg}
	prefixes, autolinks := m.ConnectorVisibleMeta("examplechat")
	if !slices.Equal(prefixes, origPrefixes) || !slices.Equal(autolinks, origAutolinks) {
		t.Fatalf("ConnectorVisibleMeta = (%v, %v), want (%v, %v)", prefixes, autolinks, origPrefixes, origAutolinks)
	}
	prefixes[0] = "mutated_"
	if again, _ := m.ConnectorVisibleMeta("examplechat"); again[0] != "ch_" {
		t.Fatalf("ConnectorVisibleMeta aliased manifest slice: %v", again)
	}
}
