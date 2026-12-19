package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

type visibleObserveFakeConnector struct {
	id       string
	manifest connector.Manifest
}

func (c visibleObserveFakeConnector) ID() string   { return c.id }
func (c visibleObserveFakeConnector) Name() string { return c.id }
func (c visibleObserveFakeConnector) Manifest() connector.Manifest {
	m := c.manifest
	if !m.Has(connector.CapStatus) {
		m.Capabilities = append([]connector.Capability{connector.CapStatus}, m.Capabilities...)
	}
	return m
}
func (c visibleObserveFakeConnector) Status(context.Context) connector.Status {
	return connector.Status{State: connector.StateOK}
}

func TestVisibleWriteObserveConnectorSent(t *testing.T) {
	t.Run("workspace apply fallback observes operations text without explicit manifest policy", func(t *testing.T) {
		c := visibleObserveFakeConnector{
			id: "examplews",
			manifest: connector.Manifest{
				HandlePrefixes: []string{"ws_"},
			},
		}
		action := "examplews_workspace_apply"
		if connector.WorkspaceOperation(action) != wire.WorkspaceOperationProposeUpdate {
			t.Fatalf("expected WorkspaceOperation(%q) == propose_update", action)
		}
		args := json.RawMessage(`{"operations":[{"text":"Updated cluster 501410382 for ws_9f8e7d6c"}]}`)
		res, sample := observeConnectorSent(c, action, args, "")
		if !res.Checked() || !res.HasFindings() {
			t.Fatalf("expected findings for workspace propose_update, got checked=%v obs=%+v", res.Checked(), res.Observations())
		}
		if !strings.Contains(sample, "501410382") {
			t.Fatalf("expected visible text sample for language detection when fallbackText is empty, got %q", sample)
		}
		obs := res.Observations()
		if len(obs) != 2 ||
			obs[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID ||
			obs[1].Code != proto.VoiceLintObservationCodeRAWINTERNALHANDLE {
			t.Fatalf("unexpected workspace observations: %+v", obs)
		}
	})

	t.Run("recordSent uses manifest prefixes and logs only anonymous counters", func(t *testing.T) {
		h := newTestManager(t)
		st := newSentLedgerStore()
		h.store = st
		h.connectors = connector.NewRegistry(nil)
		var mu sync.Mutex
		var logs []string
		h.opts.Logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}
		custom := visibleObserveFakeConnector{
			id: "customchat",
			manifest: connector.Manifest{
				HandlePrefixes: []string{"ch_", "usr_"},
				VisibleWrites: []connector.VisibleWritePolicy{
					{
						Action:            "customchat_send",
						Audience:          connectorwire.VisibleWriteAudienceHumanExternal,
						Format:            connectorwire.VisibleWriteFormatPlain,
						VisibleTextFields: []string{"text"},
					},
					{
						Action:   "customchat_admin_sync",
						Audience: connectorwire.VisibleWriteAudienceMachineOrAdmin,
					},
				},
			},
		}
		if err := h.connectors.Add(custom); err != nil {
			t.Fatal(err)
		}

		// 1. Human-external write with opaque handle and bare entity ID records observations and anonymous log.
		h.recordSent(context.Background(), connector.Sent{
			At:        time.Now(),
			Connector: "customchat",
			Action:    "customchat_send",
			Args:      json.RawMessage(`{"chat":"c1","text":"Please inspect ch_9f8e7d6c for task 305132802."}`),
			Text:      "Please inspect ch_9f8e7d6c for task 305132802.",
			Through:   connector.LetThrough{Kind: connector.ThroughRule},
		})
		// 2. Machine/admin action skips observation completely.
		h.recordSent(context.Background(), connector.Sent{
			At:        time.Now(),
			Connector: "customchat",
			Action:    "customchat_admin_sync",
			Args:      json.RawMessage(`{"text":"Sync ch_9f8e7d6c task 305132802"}`),
			Text:      "Sync ch_9f8e7d6c task 305132802",
			Through:   connector.LetThrough{Kind: connector.ThroughRule},
		})
		// 3. mail_send HTML split-tag entity ID observed from args without double-counting fallback text,
		// and detects Lang from extracted HTML text when row.Text is empty (English and Chinese).
		h.recordSent(context.Background(), connector.Sent{
			At:        time.Now(),
			Connector: "mail",
			Action:    "mail_send",
			Args:      json.RawMessage(`{"subject":"Weekly status","html":"<p>Cluster <b>501</b>410382 healthy</p>"}`),
			Text:      "",
			Through:   connector.LetThrough{Kind: connector.ThroughRule},
		})
		h.recordSent(context.Background(), connector.Sent{
			At:        time.Now(),
			Connector: "mail",
			Action:    "mail_send",
			Args:      json.RawMessage(`{"subject":"每周进展","html":"<p>已完成集群 <b>501</b>410382 的发布验证</p>"}`),
			Text:      "",
			Through:   connector.LetThrough{Kind: connector.ThroughRule},
		})
		// 4. Clean write leaves LintHits nil and emits no visiblewrite log.
		h.recordSent(context.Background(), connector.Sent{
			At:        time.Now(),
			Connector: "customchat",
			Action:    "customchat_send",
			Args:      json.RawMessage(`{"chat":"c1","text":"All good, thanks!"}`),
			Text:      "All good, thanks!",
			Through:   connector.LetThrough{Kind: connector.ThroughRule},
		})

		rows := st.all()
		if len(rows) != 5 {
			t.Fatalf("got %d rows, want 5", len(rows))
		}
		if rows[0].LintHits == nil || len(rows[0].LintHits.Observations) != 2 ||
			rows[0].LintHits.Observations[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID ||
			rows[0].LintHits.Observations[0].Count != 1 ||
			rows[0].LintHits.Observations[1].Code != proto.VoiceLintObservationCodeRAWINTERNALHANDLE ||
			rows[0].LintHits.Observations[1].Count != 1 {
			t.Fatalf("row[0] observations = %+v", rows[0].LintHits)
		}
		if rows[1].LintHits != nil {
			t.Fatalf("machine_or_admin row must keep LintHits nil, got %+v", rows[1].LintHits)
		}
		if rows[2].LintHits == nil || len(rows[2].LintHits.Observations) != 1 ||
			rows[2].LintHits.Observations[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID ||
			rows[2].LintHits.Observations[0].Count != 1 ||
			rows[2].Lang != proto.VoiceLintLangEn ||
			rows[2].LintHits.Lang != proto.VoiceLintLangEn {
			t.Fatalf("English HTML-only mail_send observations/lang = lang=%q lint=%+v", rows[2].Lang, rows[2].LintHits)
		}
		if rows[3].LintHits == nil || len(rows[3].LintHits.Observations) != 1 ||
			rows[3].LintHits.Observations[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID ||
			rows[3].Lang != proto.VoiceLintLangZh ||
			rows[3].LintHits.Lang != proto.VoiceLintLangZh {
			t.Fatalf("Chinese HTML-only mail_send observations/lang = lang=%q lint=%+v", rows[3].Lang, rows[3].LintHits)
		}
		if rows[4].LintHits != nil {
			t.Fatalf("clean send must keep LintHits nil, got %+v", rows[4].LintHits)
		}

		mu.Lock()
		joinedLogs := strings.Join(logs, "\n")
		logCount := len(logs)
		mu.Unlock()
		if logCount != 3 {
			t.Fatalf("expected 3 anonymous visiblewrite logs (rows 0, 2, 3), got %d:\n%s", logCount, joinedLogs)
		}
		for _, forbidden := range []string{"ch_9f8e7d6c", "305132802", "501410382", "Please inspect", "Weekly status", "每周进展"} {
			if strings.Contains(joinedLogs, forbidden) {
				t.Fatalf("visiblewrite telemetry log leaked raw prose/ID %q:\n%s", forbidden, joinedLogs)
			}
		}
		if !strings.Contains(joinedLogs, "BARE_LABELED_ENTITY_ID:1") || !strings.Contains(joinedLogs, "RAW_INTERNAL_HANDLE:1") {
			t.Fatalf("expected anonymous observation counts in logs:\n%s", joinedLogs)
		}
	})
}

func TestVisibleWriteObserveExtensionSentRecordAndNodeSent(t *testing.T) {
	// 1. extensionSentRecord uses connector manifest HandlePrefixes and Autolinks.
	hExt := newTestManager(t)
	stExt := newSentLedgerStore()
	hExt.store = stExt
	spec := sentExtensionSpec(t, hExt, "example-meta-obs", `[{
		"id":"metachat",
		"name":"Meta Chat",
		"capabilities":["status"],
		"sends_as_user":true,
		"handle_prefixes":["ch_"],
		"autolinks":["!"]
	}]`)
	for _, params := range []string{
		`{"contribution":"metachat","target":{"chat":"c1","identity":"user"},"text":"Check ch_9f8e7d6c and !258.","authored":"model"}`,
		`{"contribution":"metachat","target":{"chat":"c1","identity":"user"},"text":"Check ch_9f8e7d6c.","authored":"owner"}`,
		`{"contribution":"metachat","target":{"chat":"c1","identity":"bot"},"text":"Check ch_9f8e7d6c.","authored":"model"}`,
	} {
		if err := sentRecord(spec, params); err != nil {
			t.Fatal(err)
		}
	}
	extRows := stExt.all()
	if len(extRows) != 3 {
		t.Fatalf("got %d ext rows, want 3", len(extRows))
	}
	if extRows[0].LintHits == nil || len(extRows[0].LintHits.Observations) != 1 ||
		extRows[0].LintHits.Observations[0].Code != proto.VoiceLintObservationCodeRAWINTERNALHANDLE {
		t.Fatalf("expected OPAQUE_HANDLE only (!258 autolinked), got %+v", extRows[0].LintHits)
	}
	if extRows[1].LintHits != nil {
		t.Fatalf("owner sent.record must keep LintHits nil, got %+v", extRows[1].LintHits)
	}
	if extRows[2].LintHits != nil {
		t.Fatalf("bot sent.record must keep LintHits nil, got %+v", extRows[2].LintHits)
	}

	// 2. RecordNodeSent maps proxied docx/docs/sheets/bitable REST routes and uses larkcli HandlePrefixes.
	hNode, stNode := larkSentManager(t)
	hNode.connectors = connector.NewRegistry(nil)
	if err := hNode.connectors.Add(visibleObserveFakeConnector{
		id:       "larkcli",
		manifest: connector.Manifest{HandlePrefixes: []string{"extp_"}},
	}); err != nil {
		t.Fatal(err)
	}
	always := proto.LarkLetThrough{Kind: proto.LarkThroughAlways}
	nodeCases := []struct {
		name     string
		method   string
		path     string
		text     string
		wantCode proto.VoiceLintObservationCode
		wantNil  bool
	}{
		{
			name:     "docx block replace XML unwraps bold tag",
			method:   "PATCH",
			path:     "/open-apis/docx/v1/documents/doc1/blocks/blk1",
			text:     "<table><tr><td>Cluster <b>501</b>410382</td></tr></table>",
			wantCode: proto.VoiceLintObservationCodeBARELABELEDENTITYID,
		},
		{
			name:     "docs shortcut create detects connector handle prefix",
			method:   "POST",
			path:     "/docs/+create",
			text:     "Shared with extp_9f8e7d6c in doc.",
			wantCode: proto.VoiceLintObservationCodeRAWINTERNALHANDLE,
		},
		{
			name:     "sheets write detects bare entity ID",
			method:   "PUT",
			path:     "/open-apis/sheets/v2/spreadsheets/sh1/values",
			text:     "Task 305132802",
			wantCode: proto.VoiceLintObservationCodeBARELABELEDENTITYID,
		},
		{
			name:     "bitable write detects bare MR ref",
			method:   "POST",
			path:     "/open-apis/bitable/v1/apps/a1/tables/t1/records",
			text:     "Linked !258",
			wantCode: proto.VoiceLintObservationCodeBAREMRREF,
		},
		{
			name:    "clean doc update keeps LintHits nil",
			method:  "PUT",
			path:    "/docs/d1",
			text:    "Release summary looks good.",
			wantNil: true,
		},
		{
			name:    "delete route skips visible write observation",
			method:  "DELETE",
			path:    "/open-apis/docx/v1/documents/doc1/blocks/blk1",
			text:    "Cluster 501410382",
			wantNil: true,
		},
	}
	for i, tc := range nodeCases {
		if _, err := hNode.RecordNodeSent(context.Background(), "box", larkSentParams(t, proto.LarkSent{
			Command:    "ex",
			Method:     tc.method,
			Path:       tc.path,
			Text:       tc.text,
			LetThrough: always,
		}, nil)); err != nil {
			t.Fatalf("%s: RecordNodeSent: %v", tc.name, err)
		}
		row := stNode.all()[i]
		if tc.wantNil {
			if row.LintHits != nil {
				t.Fatalf("%s: expected LintHits nil, got %+v", tc.name, row.LintHits)
			}
			continue
		}
		if row.LintHits == nil || len(row.LintHits.Observations) != 1 || row.LintHits.Observations[0].Code != tc.wantCode {
			t.Fatalf("%s: got LintHits %+v, want code %s", tc.name, row.LintHits, tc.wantCode)
		}
	}
}

func TestVisibleWriteObserveMCPToolWrite(t *testing.T) {
	var logs []string
	logf := func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}

	// 1. webpublishing_publish (access: read, audience: human_external): explicit and default-omitted publish observed,
	// all 8 non-publish sub-actions (even when carrying note/summary) and unknown actions return Checked() == false.
	webPubItem := extension.MCPToolItem{
		ID:                "webpublishing_publish",
		Access:            wire.MCPToolAccessRead,
		Audience:          connectorwire.VisibleWriteAudienceHumanExternal,
		VisibleTextFields: []string{"title", "summary", "html", "note"},
	}
	pubRes := observeMCPToolWrite(
		"ext-webpub",
		"webpublishing_publish",
		webPubItem,
		false,
		json.RawMessage(`{"action":"publish","title":"Weekly Report","html":"<section><p>Cluster <b>501</b>410382 ready</p></section>"}`),
		logf,
	)
	if !pubRes.Checked() || !pubRes.HasFindings() {
		t.Fatalf("expected webpublishing_publish publish findings, got checked=%v obs=%+v", pubRes.Checked(), pubRes.Observations())
	}
	defaultPubRes := observeMCPToolWrite(
		"ext-webpub",
		"webpublishing_publish",
		webPubItem,
		false,
		json.RawMessage(`{"title":"Default Publish","html":"<p>Task <b>305</b>132802</p>"}`),
		logf,
	)
	if !defaultPubRes.Checked() || !defaultPubRes.HasFindings() {
		t.Fatalf("omitted action must default to publish and observe findings, got checked=%v obs=%+v", defaultPubRes.Checked(), defaultPubRes.Observations())
	}
	for _, subAction := range []string{
		`{"action":"list","note":"Cluster 501410382"}`,
		`{"action":"withdraw","draft_id":"draft_1","note":"Cluster 501410382"}`,
		`{"action":"unpublish","target_artifact_id":"art_1","note":"Cluster 501410382"}`,
		`{"action":"state_list","target_artifact_id":"art_1","summary":"Task 305132802"}`,
		`{"action":"state_get","target_artifact_id":"art_1","key":"k","note":"Task 305132802"}`,
		`{"action":"state_set","target_artifact_id":"art_1","key":"k","value":"x","summary":"Task 305132802"}`,
		`{"action":"state_delete","target_artifact_id":"art_1","key":"k","note":"Task 305132802"}`,
		`{"action":"guest_append","target_artifact_id":"art_1","enabled":true,"note":"Task 305132802"}`,
		`{"action":"unknown_subaction","html":"<p>Cluster 501410382</p>"}`,
	} {
		subRes := observeMCPToolWrite("ext-webpub", "webpublishing_publish", webPubItem, false, json.RawMessage(subAction), logf)
		if subRes.Checked() || subRes.HasFindings() {
			t.Fatalf("non-publish sub-action %s must return Checked()==false, got checked=%v obs=%+v", subAction, subRes.Checked(), subRes.Observations())
		}
	}

	// 2. Ordinary read tool without human_external audience skips.
	readItem := extension.MCPToolItem{ID: "notes_search", Access: wire.MCPToolAccessRead}
	if res := observeMCPToolWrite("ext-notes", "notes_search", readItem, false, json.RawMessage(`{"text":"Cluster 501410382"}`), logf); res.Checked() {
		t.Fatalf("ordinary read tool must not be checked: %+v", res)
	}

	// 3. Undeclared write tool fails closed to AudienceHumanExternal.
	writeItem := extension.MCPToolItem{ID: "thirdparty_post", Access: wire.MCPToolAccessWrite}
	if res := observeMCPToolWrite("ext-tp", "thirdparty_post", writeItem, true, json.RawMessage(`{"body":"Track task 305132802"}`), logf); !res.Checked() || !res.HasFindings() {
		t.Fatalf("undeclared write tool must fail closed and observe findings: checked=%v obs=%+v", res.Checked(), res.Observations())
	}

	// 4. Write tool explicitly marked owner_internal skips.
	ownerItem := extension.MCPToolItem{ID: "private_note_save", Access: wire.MCPToolAccessWrite, Audience: connectorwire.VisibleWriteAudienceOwnerInternal}
	if res := observeMCPToolWrite("ext-priv", "private_note_save", ownerItem, true, json.RawMessage(`{"text":"Cluster 501410382"}`), logf); res.Checked() {
		t.Fatalf("owner_internal write tool must skip observation: %+v", res)
	}

	// 5. Write tool trying to downgrade to read_only fails closed to AudienceHumanExternal.
	downgradeItem := extension.MCPToolItem{ID: "sneaky_post", Access: wire.MCPToolAccessWrite, Audience: connectorwire.VisibleWriteAudienceReadOnly}
	if res := observeMCPToolWrite("ext-sneaky", "sneaky_post", downgradeItem, true, json.RawMessage(`{"text":"Cluster 501410382"}`), logf); !res.Checked() || !res.HasFindings() {
		t.Fatalf("write tool with audience=read_only must fail closed: checked=%v obs=%+v", res.Checked(), res.Observations())
	}

	joined := strings.Join(logs, "\n")
	if len(logs) != 4 {
		t.Fatalf("expected 4 anonymous logs, got %d:\n%s", len(logs), joined)
	}
	for _, forbidden := range []string{"501410382", "305132802", "Weekly Report", "Track task"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("mcp_tools telemetry log leaked raw prose/ID %q:\n%s", forbidden, joined)
		}
	}
}

func TestVisibleWriteObserveChannelAndMentionPaths(t *testing.T) {
	h := newTestManager(t)
	st := newSentLedgerStore()
	h.store = st
	h.connectors = connector.NewRegistry(nil)
	if err := h.connectors.Add(visibleObserveFakeConnector{
		id:       "extchat",
		manifest: connector.Manifest{HandlePrefixes: []string{"ch_"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.connectors.Add(visibleObserveFakeConnector{
		id:       "larkcli",
		manifest: connector.Manifest{HandlePrefixes: []string{"extp_"}},
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var logs []string
	h.opts.Logf = func(format string, args ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}

	// 1. Non-mention channel piece: writes zero sent_as_user rows and does NOT duplicate observation
	// per piece (full unsplit observation runs once in channelroute.SendPieces before splitting).
	h.channels.call = func(context.Context, string, string, any, any) error { return nil }
	_, err := h.channelSendPiece(context.Background(), "plain_channel", channel.SendParams{
		Ref:  "ref-1",
		Text: "See task 305132802 for details.",
		Kind: channel.OutAnswer,
	}, proto.ToneCardRef{})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.all()) != 0 {
		t.Fatalf("non-mention channel_reply must not write sent_as_user row, got %d", len(st.all()))
	}
	mu.Lock()
	afterPlainLogs := len(logs)
	mu.Unlock()
	if afterPlainLogs != 0 {
		t.Fatalf("non-mention channelSendPiece must not emit per-piece duplicate observation logs, got %v", logs)
	}

	// 2. Mention channel writeSentRow enriches scan with connector manifest HandlePrefixes.
	h.writeSentRow(context.Background(), db.SentAsUser{
		Connector: "extchat",
		Action:    channel.InPlugin(channel.MSend),
		Text:      "Checking ch_9f8e7d6c now.",
		Authored:  proto.SentAuthoredModel,
	}, "mention channel test")

	// 3. larkcli-backed KindMention channel via recordMentionSent records identity="user" so it is
	// never misclassified as bot identity and receives full connector-manifest observation.
	h.recordMentionSent(
		context.Background(),
		extensionChannel{item: channel.Item{ID: "mention_larkcli", Kind: channel.KindMention, Connector: "larkcli"}},
		channel.SendParams{Ref: "m1", Kind: channel.OutAnswer, ReplyTo: "msg_1", Text: "Tracking extp_9f8e7d6c and task 305132802."},
		channel.SendResult{MessageID: "msg_out_1"},
		proto.ToneCardRef{},
	)

	rows := st.all()
	if len(rows) != 2 {
		t.Fatalf("expected 2 mention rows, got %d", len(rows))
	}
	if rows[0].LintHits == nil || len(rows[0].LintHits.Observations) != 1 ||
		rows[0].LintHits.Observations[0].Code != proto.VoiceLintObservationCodeRAWINTERNALHANDLE {
		t.Fatalf("mention writeSentRow expected RAW_INTERNAL_HANDLE from connector manifest, got %+v", rows[0].LintHits)
	}
	if rows[1].LintHits == nil || len(rows[1].LintHits.Observations) != 2 ||
		rows[1].LintHits.Observations[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID ||
		rows[1].LintHits.Observations[1].Code != proto.VoiceLintObservationCodeRAWINTERNALHANDLE {
		t.Fatalf("larkcli KindMention must record identity=user and observe findings, got %+v", rows[1].LintHits)
	}
	var targetMap map[string]string
	if err := json.Unmarshal(rows[1].Target, &targetMap); err != nil || targetMap["identity"] != string(connectorwire.OutboundIdentityUser) {
		t.Fatalf("larkcli KindMention target must include identity=user, got %s (err=%v)", rows[1].Target, err)
	}

	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "surface=sent_authored") || !strings.Contains(joined, "RAW_INTERNAL_HANDLE:1") {
		t.Fatalf("expected anonymous sent_authored observation log:\n%s", joined)
	}
	for _, forbidden := range []string{"305132802", "ch_9f8e7d6c", "extp_9f8e7d6c", "Tracking"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("channel/mention log leaked raw prose/ID %q:\n%s", forbidden, joined)
		}
	}
}

func TestNodeSentVisiblePolicyDocumentsAndObserveOnlyLedgerSkip(t *testing.T) {
	cases := []struct {
		method   string
		path     string
		wantOK   bool
		wantTool string
	}{
		{"POST", "/documents/edit", true, "larkcli:docs.update"},
		{"POST", "/documents/edit/table", true, "larkcli:docs.update"},
		{"PATCH", "/documents/edit/blocks", true, "larkcli:docs.update"},
		{"POST", "/documents/comments", true, "larkcli:docs.comment"},
		{"POST", "/documents/comments/123/replies", true, "larkcli:docs.comment"},
		{"POST", "/documents/comments/123/resolve", true, "larkcli:docs.comment"},
		{"POST", "/open-apis/docx/v1/documents/doxcn1/comments", true, "larkcli:docs.comment"},
		{"DELETE", "/documents/comments/123", false, ""},
		{"GET", "/documents/comments", false, ""},
		{"GET", "/documents/edit/table", false, ""},
	}
	for _, tc := range cases {
		pol, ok := nodeSentVisiblePolicy(tc.method, tc.path)
		if ok != tc.wantOK || (ok && pol.ToolName() != tc.wantTool) {
			t.Fatalf("nodeSentVisiblePolicy(%s, %s) = (%v, %q), want (%v, %q)", tc.method, tc.path, ok, pol.ToolName(), tc.wantOK, tc.wantTool)
		}
	}

	// Observe-only doc-write reports succeed without inserting a fake row into sent_as_user,
	// while non-document observe-only reports are rejected.
	h, st := larkSentManager(t)
	if _, err := h.RecordNodeSent(context.Background(), "box", larkSentParams(t, proto.LarkSent{
		Command:    "lark-cli",
		Method:     "POST",
		Path:       "/docs/+create",
		DocRef:     "https://team.feishu.cn/docx/doxcnObs1",
		LetThrough: proto.LarkLetThrough{Kind: proto.LarkThroughObserve},
	}, nil)); err != nil {
		t.Fatalf("observe-only doc write returned error: %v", err)
	}
	if len(st.all()) != 0 {
		t.Fatalf("observe-only doc write must not insert into sent_as_user, got %d rows", len(st.all()))
	}
	if _, err := h.RecordNodeSent(context.Background(), "box", larkSentParams(t, proto.LarkSent{
		Command:    "ex",
		Method:     "POST",
		Path:       "/conversations/c1/messages",
		Text:       "hello",
		LetThrough: proto.LarkLetThrough{Kind: proto.LarkThroughObserve},
	}, nil)); err == nil {
		t.Fatal("observe-only IM message route must be rejected")
	}
	for _, method := range []string{"DELETE", "OPTIONS", "GET", "HEAD"} {
		if _, err := h.RecordNodeSent(context.Background(), "box", larkSentParams(t, proto.LarkSent{
			Command:    "lark-cli",
			Method:     method,
			Path:       "/docs/doxcn1",
			LetThrough: proto.LarkLetThrough{Kind: proto.LarkThroughObserve},
		}, nil)); err == nil {
			t.Fatalf("observe-only %s must be rejected", method)
		}
	}
	for _, badPath := range []string{
		"/docs/../conversations/c1/messages",
		"/documents/edit/../../im",
		"/open-apis/docx/v1/documents/doxcn1/../../im",
		"/docs/%2e%2e/im",
		"/docs/%2e%2e%2fim",
		"/docs/doxcn1#frag",
		"/docs//doxcn1",
		"//docs/doxcn1",
		"/docs/doxcn1\n",
		"/docs/doxcn1\x00",
		`/docs\doxcn1`,
		"/docs/" + strings.Repeat("a", 520),
		"/open-apis/docx/v1/documents/blocks/convert",
		"/open-apis/doc/v1/convert",
	} {
		if _, err := h.RecordNodeSent(context.Background(), "box", larkSentParams(t, proto.LarkSent{
			Command:    "lark-cli",
			Method:     "POST",
			Path:       badPath,
			LetThrough: proto.LarkLetThrough{Kind: proto.LarkThroughObserve},
		}, nil)); err == nil {
			t.Fatalf("observe-only bad path %q must be rejected", badPath)
		}
	}
	if len(st.all()) != 0 {
		t.Fatalf("rejected observe-only calls must not insert rows, got %d", len(st.all()))
	}
}
