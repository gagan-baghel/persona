package outboundvoice

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type stubVisibleMetaReader struct {
	prefixes  []string
	autolinks []string
}

func (r stubVisibleMetaReader) ConnectorVisibleMeta(string) ([]string, []string) {
	return r.prefixes, r.autolinks
}

func decodeLetThrough(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal let_through %q: %v", string(raw), err)
	}
	return m
}

func stringSliceField(t *testing.T, m map[string]any, key string) []string {
	t.Helper()
	raw, ok := m[key]
	if !ok {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("let_through[%q] = %T (%v), want []any", key, raw, raw)
	}
	out := make([]string, len(items))
	for i, it := range items {
		s, ok := it.(string)
		if !ok {
			t.Fatalf("let_through[%q][%d] = %T, want string", key, i, it)
		}
		out[i] = s
	}
	return out
}

func TestNewAndNormalizeOutboundEventID(t *testing.T) {
	seen := make(map[string]struct{}, 64)
	for range 64 {
		id := NewOutboundEventID()
		if len(id) != 36 || !strings.HasPrefix(id, OutboundEventIDPrefix) {
			t.Fatalf("NewOutboundEventID() = %q, want prefix %q and len 36", id, OutboundEventIDPrefix)
		}
		for i := len(OutboundEventIDPrefix); i < len(id); i++ {
			c := id[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				t.Fatalf("NewOutboundEventID() = %q contains non-lowercase-hex char %q", id, c)
			}
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate event ID %q", id)
		}
		seen[id] = struct{}{}
		if got := NormalizeOutboundEventID("  " + strings.ToUpper(id[len(OutboundEventIDPrefix):]) + "  "); got != "" {
			t.Fatalf("missing prefix must fail normalization, got %q", got)
		}
		upperHex := OutboundEventIDPrefix + strings.ToUpper(id[len(OutboundEventIDPrefix):])
		if got := NormalizeOutboundEventID(" " + upperHex + "\n"); got != id {
			t.Fatalf("NormalizeOutboundEventID(%q) = %q, want %q", upperHex, got, id)
		}
	}
	for _, bad := range []string{"", "obe_", "obe_123", "obe_" + strings.Repeat("g", 32), "evt_" + strings.Repeat("a", 32), "obe_" + strings.Repeat("a", 31), "obe_" + strings.Repeat("a", 33), "chat-raw-id"} {
		if got := NormalizeOutboundEventID(bad); got != "" {
			t.Fatalf("NormalizeOutboundEventID(%q) = %q, want empty", bad, got)
		}
	}
}

func TestStampSentVoiceMetaLetThroughCheckerTelemetry(t *testing.T) {
	const existingID = "obe_0123456789abcdef0123456789abcdef"

	t.Run("bot preserves LintHits isolation and records observations_only with connector meta", func(t *testing.T) {
		rep := &proto.VoiceLintReport{
			Lang: proto.VoiceLintLangEn,
			HardBlocks: []proto.VoiceLintHardBlock{
				{Code: proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT, Msg: "offer"},
			},
		}
		row := connectorwire.SentAsUser{
			Connector:  "examplechat",
			Text:       "Check 9876543 and ch_9f8e7d6c and usr_1a2b3c4d plus !42.",
			Target:     json.RawMessage(`{"chat":"ch_1","identity":"bot"}`),
			LetThrough: json.RawMessage(`{"kind":"card","selected_sender":"examplechat:bot","outbound_event_id":"` + existingID + `","keep":"yes"}`),
		}
		StampSentVoiceMetaWithMeta(&row, "bot", connectorwire.SentOriginMain, "node-1", connectorwire.VoiceTierA, rep, proto.VoiceLintEditReasonTone, []string{"ch_", "usr_"}, []string{"!"})

		if row.VoiceTier != "" || row.PipelineVersion != "" || row.LintHits != nil || row.EditReason != "" {
			t.Fatalf("bot row leaked user voice fields: %+v", row)
		}
		lt := decodeLetThrough(t, row.LetThrough)
		if lt["kind"] != "card" || lt["selected_sender"] != "examplechat:bot" || lt["keep"] != "yes" {
			t.Fatalf("existing let_through keys lost: %+v", lt)
		}
		if lt["outbound_event_id"] != existingID {
			t.Fatalf("outbound_event_id = %v, want %q", lt["outbound_event_id"], existingID)
		}
		if lt["checker_status"] != CheckerStatusObservationsOnly {
			t.Fatalf("checker_status = %v, want %q", lt["checker_status"], CheckerStatusObservationsOnly)
		}
		if lt["observation_count"] != float64(3) {
			t.Fatalf("observation_count = %v, want 3", lt["observation_count"])
		}
		wantCodes := []string{
			string(proto.VoiceLintObservationCodeBARENUMERICID),
			string(proto.VoiceLintObservationCodeRAWINTERNALHANDLE),
		}
		if gotCodes := stringSliceField(t, lt, "observation_codes"); !slices.Equal(gotCodes, wantCodes) {
			t.Fatalf("observation_codes = %v, want %v", gotCodes, wantCodes)
		}
	})

	t.Run("bot clean text records observations_only with count 0 and no observation_codes", func(t *testing.T) {
		row := connectorwire.SentAsUser{
			Connector: "examplechat",
			Text:      "Build finished cleanly.",
			Target:    json.RawMessage(`{"identity":"bot"}`),
		}
		StampSentVoiceMetaWithMeta(&row, "bot", connectorwire.SentOriginLeader, "node-1", "", nil, "", []string{"ch_"}, nil)
		if row.LintHits != nil {
			t.Fatalf("bot row LintHits = %+v, want nil", row.LintHits)
		}
		lt := decodeLetThrough(t, row.LetThrough)
		if NormalizeOutboundEventID(lt["outbound_event_id"].(string)) == "" {
			t.Fatalf("missing valid outbound_event_id: %+v", lt)
		}
		if lt["checker_status"] != CheckerStatusObservationsOnly || lt["observation_count"] != float64(0) {
			t.Fatalf("unexpected bot clean telemetry: %+v", lt)
		}
		if _, has := lt["observation_codes"]; has {
			t.Fatalf("clean bot row must omit observation_codes: %+v", lt)
		}
	})

	t.Run("bot and user empty text record skipped_empty", func(t *testing.T) {
		for _, id := range []string{"bot", "user"} {
			row := connectorwire.SentAsUser{
				Connector: "examplechat",
				Text:      "   ",
				Target:    json.RawMessage(`{"identity":"` + id + `"}`),
			}
			StampSentVoiceMeta(&row, id, connectorwire.SentOriginAPI, "node-1", "", nil, "")
			lt := decodeLetThrough(t, row.LetThrough)
			if lt["checker_status"] != CheckerStatusSkippedEmpty {
				t.Fatalf("identity=%s checker_status = %v, want %q", id, lt["checker_status"], CheckerStatusSkippedEmpty)
			}
			if _, has := lt["observation_count"]; has {
				t.Fatalf("identity=%s skipped_empty should omit observation_count: %+v", id, lt)
			}
			if _, has := lt["observation_codes"]; has {
				t.Fatalf("identity=%s skipped_empty should omit observation_codes: %+v", id, lt)
			}
			if NormalizeOutboundEventID(lt["outbound_event_id"].(string)) == "" {
				t.Fatalf("identity=%s missing valid outbound_event_id: %+v", id, lt)
			}
		}
	})

	t.Run("user non-owner records checked and forwards HandlePrefixes into LintHits and let_through", func(t *testing.T) {
		row := connectorwire.SentAsUser{
			Connector:  "examplechat",
			Text:       "Please review ch_9f8e7d6c and 9876543.",
			Target:     json.RawMessage(`{"identity":"user"}`),
			LetThrough: json.RawMessage(`{"kind":"card","draft_payload_hash":"abc"}`),
		}
		StampSentVoiceMetaWithMeta(&row, "user", connectorwire.SentOriginLeader, "node-1", connectorwire.VoiceTierA, nil, "", []string{"ch_"}, nil)
		if row.LintHits == nil || len(row.LintHits.Observations) != 2 {
			t.Fatalf("user row LintHits = %+v, want 2 observations", row.LintHits)
		}
		lt := decodeLetThrough(t, row.LetThrough)
		if lt["draft_payload_hash"] != "abc" || lt["kind"] != "card" {
			t.Fatalf("existing let_through keys lost: %+v", lt)
		}
		if lt["checker_status"] != CheckerStatusChecked || lt["observation_count"] != float64(2) {
			t.Fatalf("unexpected user telemetry: %+v", lt)
		}
		wantCodes := []string{
			string(proto.VoiceLintObservationCodeBARENUMERICID),
			string(proto.VoiceLintObservationCodeRAWINTERNALHANDLE),
		}
		if gotCodes := stringSliceField(t, lt, "observation_codes"); !slices.Equal(gotCodes, wantCodes) {
			t.Fatalf("observation_codes = %v, want %v", gotCodes, wantCodes)
		}
	})

	t.Run("owner_authored records skipped_owner_authored and clears stale counts on authorship flip", func(t *testing.T) {
		row := connectorwire.SentAsUser{
			Connector: "examplechat",
			Text:      "Checking 9876543 myself.",
			Target:    json.RawMessage(`{"identity":"user"}`),
		}
		StampSentVoiceMeta(&row, "user", connectorwire.SentOriginDesktop, "node-1", "", nil, "")
		StampSentAuthorship(&row, "user", "user_direct", SurfaceInboxReply, row.Text, proto.ToneCardRef{})
		if row.LintHits != nil {
			t.Fatalf("owner row must clear LintHits, got %+v", row.LintHits)
		}
		lt := decodeLetThrough(t, row.LetThrough)
		if lt["checker_status"] != CheckerStatusSkippedOwnerAuthored {
			t.Fatalf("checker_status = %v, want %q", lt["checker_status"], CheckerStatusSkippedOwnerAuthored)
		}
		if _, has := lt["observation_count"]; has {
			t.Fatalf("owner row must not keep observation_count: %+v", lt)
		}
		if _, has := lt["observation_codes"]; has {
			t.Fatalf("owner row must not keep observation_codes: %+v", lt)
		}
	})

	t.Run("BuildAuditedSentRow propagates event_id and connector meta cleanly", func(t *testing.T) {
		metaSrc := stubVisibleMetaReader{prefixes: []string{"ch_"}, autolinks: []string{"!"}}
		row, meta := BuildAuditedSentRow(
			"examplechat", "ch_room", "Check ch_9f8e7d6c and 9876543 and !12.", "Check", 4000,
			metaSrc, existingID, "ix_1", "card", "", "assistant_message", "bot", "mac-1", "sess-1", "", "", "examplechat:bot", "", "", "", "", "",
			false, connectorwire.SentOriginLeader, "", nil, "", proto.ToneCardRef{}, "dhash", "ahash", "shash", 1,
		)
		if row.LintHits != nil || row.PipelineVersion != "" || row.ToneCard != "" {
			t.Fatalf("bot audited row leaked user-voice columns: %+v", row)
		}
		if meta.EventID() != existingID || !meta.IsBot() || meta.CheckerStatus() != CheckerStatusObservationsOnly || meta.ObservationCount() != 2 {
			t.Fatalf("unexpected AuditedRowMeta: %+v", meta)
		}
		lt := decodeLetThrough(t, row.LetThrough)
		if lt["outbound_event_id"] != existingID || lt["outcome"] != "pending" || lt["kind"] != "card" {
			t.Fatalf("unexpected let_through: %+v", lt)
		}
		if _, leaked := lt["draft_payload_hash"]; leaked {
			t.Fatalf("bot let_through must remain isolated from draft_payload_hash: %+v", lt)
		}
	})
}

func TestEnsureLetThroughEventIDPreservesExisting(t *testing.T) {
	const existing = "obe_abcdef0123456789abcdef0123456789"
	const other = "obe_00000000000000000000000000000001"
	raw, id := EnsureLetThroughEventID(json.RawMessage(`{"kind":"card","outbound_event_id":"`+existing+`"}`), other)
	if id != existing {
		t.Fatalf("id = %q, want preserved %q", id, existing)
	}
	lt := decodeLetThrough(t, raw)
	if lt["kind"] != "card" || lt["outbound_event_id"] != existing {
		t.Fatalf("let_through = %+v", lt)
	}
}
