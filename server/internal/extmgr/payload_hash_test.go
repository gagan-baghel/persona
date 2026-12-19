package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

func TestDurableConnectorReplayRejectsPayloadDriftFailClosed(t *testing.T) {
	h := newTestManager(t)
	h.store = newSentLedgerStore()
	sample := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
	h.connectors = h.newConnectors(nil)
	if err := h.addConnector(sample); err != nil {
		t.Fatal(err)
	}

	approvedArgs := json.RawMessage(`{"channel":"general","text":"approved message"}`)
	approvedHash := connector.PayloadHash("sample", "sample_post", approvedArgs)

	// Build a durable approval whose persisted args drifted from the approved_payload_hash recorded in meta.
	tamperedArgs := json.RawMessage(`{"channel":"general","text":"tampered message"}`)
	d, err := approval.NewDurable(approval.FamilyExtConnector, "sample_post", tamperedArgs)
	if err != nil {
		t.Fatal(err)
	}
	d, err = d.WithMeta(extConnectorDurableMeta{
		ConnectorID:         "sample",
		PayloadHashVersion:  1,
		ApprovedPayloadHash: approvedHash,
		ThroughSummary:      "Post sample update",
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	d = d.WithOrigin("box", "conv1").
		WithPolicy(proto.DecisionOutward, false, false).
		WithOccurrence("ix_durable_drift", now, now.Add(15*time.Minute))

	allow := true
	_, execErr := h.ExecuteDurableApproval(context.Background(), d, proto.Resolution{Allow: &allow})
	if !errors.Is(execErr, approval.ErrNotApplied) || !errors.Is(execErr, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("ExecuteDurableApproval on drifted connector payload = %v, want ErrNotApplied wrapping ErrPayloadHashMismatch", execErr)
	}
	if got := sample.applied.Load(); got != 0 {
		t.Fatalf("drifted durable replay invoked connector Do %d times, want 0", got)
	}

	// Versioned durable record (PayloadHashVersion >= 1) with missing ApprovedPayloadHash MUST fail closed.
	missingHashDurable, err := approval.NewDurable(approval.FamilyExtConnector, "sample_post", approvedArgs)
	if err != nil {
		t.Fatal(err)
	}
	missingHashDurable, err = missingHashDurable.WithMeta(extConnectorDurableMeta{
		ConnectorID:        "sample",
		PayloadHashVersion: 1,
		ThroughSummary:     "Post sample update",
	})
	if err != nil {
		t.Fatal(err)
	}
	missingHashDurable = missingHashDurable.WithOrigin("box", "conv1").
		WithPolicy(proto.DecisionOutward, false, false).
		WithOccurrence("ix_durable_missing_hash", now, now.Add(15*time.Minute))
	if _, err := h.ExecuteDurableApproval(context.Background(), missingHashDurable, proto.Resolution{Allow: &allow}); !errors.Is(err, approval.ErrNotApplied) || !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("versioned durable record with empty hash = %v, want ErrNotApplied wrapping ErrPayloadHashMismatch", err)
	}
	if got := sample.applied.Load(); got != 0 {
		t.Fatalf("missing-hash durable replay invoked connector Do %d times, want 0", got)
	}

	// Untampered durable replay matching approved_payload_hash executes cleanly once.
	cleanDurable, err := approval.NewDurable(approval.FamilyExtConnector, "sample_post", approvedArgs)
	if err != nil {
		t.Fatal(err)
	}
	cleanDurable, err = cleanDurable.WithMeta(extConnectorDurableMeta{
		ConnectorID:         "sample",
		PayloadHashVersion:  1,
		ApprovedPayloadHash: approvedHash,
		ThroughSummary:      "Post sample update",
	})
	if err != nil {
		t.Fatal(err)
	}
	cleanDurable = cleanDurable.WithOrigin("box", "conv1").
		WithPolicy(proto.DecisionOutward, false, false).
		WithOccurrence("ix_durable_ok", now, now.Add(15*time.Minute))

	out, execErr := h.ExecuteDurableApproval(context.Background(), cleanDurable, proto.Resolution{Allow: &allow})
	if execErr != nil || out != "Posted." {
		t.Fatalf("clean durable replay = (%q, %v), want (Posted., nil)", out, execErr)
	}
	if got := sample.applied.Load(); got != 1 {
		t.Fatalf("clean durable replay invoked connector Do %d times, want 1", got)
	}
}

func TestCallConnectorFreezesCallerArgsBufferAndRecordsPayloadHashes(t *testing.T) {
	h := newTestManager(t)
	ledger := newSentLedgerStore()
	h.store = ledger
	sample := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
	h.connectors = h.newConnectors(nil)
	if err := h.addConnector(sample); err != nil {
		t.Fatal(err)
	}

	callerArgs := []byte(`{"channel":"general","text":"original hello"}`)
	var capturedOp approval.Operation
	var capturedIX proto.Interaction
	h.opts.AskPrepared = func(_ context.Context, ix proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		capturedIX = ix
		capturedOp = op
		// Mutate callerArgs while approval is waiting; must not affect approved or dispatched payload.
		copy(callerArgs, []byte(`{"channel":"general","text":"mutated!!!!!!!"}`))
		return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
	}

	res := h.callConnector(context.Background(), asker{machine: "box", session: "conv1"}, "sample_post", callerArgs)
	if res.IsError {
		t.Fatalf("callConnector failed: %+v", res)
	}
	if capturedOp.Durable == nil {
		t.Fatal("expected durable approval descriptor")
	}
	var meta extConnectorDurableMeta
	if err := json.Unmarshal(capturedOp.Durable.Meta(), &meta); err != nil {
		t.Fatalf("decode durable meta: %v", err)
	}
	wantHash := connector.PayloadHash("sample", "sample_post", json.RawMessage(`{"channel":"general","text":"original hello"}`))
	if meta.PayloadHashVersion != 1 || meta.ApprovedPayloadHash != wantHash {
		t.Fatalf("durable meta = (v=%d hash=%q), want (v=1 hash=%q)", meta.PayloadHashVersion, meta.ApprovedPayloadHash, wantHash)
	}

	allow := true
	if _, err := capturedOp.Apply(context.Background(), proto.Resolution{Allow: &allow}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	rows := ledger.all()
	if len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want 1", len(rows))
	}
	if rows[0].Text != "original hello" {
		t.Fatalf("sent ledger text = %q, want %q (caller buffer mutation must not leak)", rows[0].Text, "original hello")
	}
	through := objectOf(t, rows[0].LetThrough)
	if through["interaction_id"] != capturedIX.ID {
		t.Fatalf("interaction_id = %v, want %s", through["interaction_id"], capturedIX.ID)
	}
}

func TestMCPWritePayloadHashVerificationFailClosed(t *testing.T) {
	approvedArgs := json.RawMessage(`{"title":"Release Note","body":"v1.2"}`)
	approvedHash := mcpWritePayloadHash("ext-demo", "demo_publish", approvedArgs)
	if len(approvedHash) != 64 {
		t.Fatalf("mcpWritePayloadHash len = %d, want 64", len(approvedHash))
	}

	// Reordered keys match deterministically.
	if err := verifyMCPWritePayloadHash("ext-demo", "demo_publish", approvedHash, json.RawMessage(`{"body":"v1.2","title":"Release Note"}`)); err != nil {
		t.Fatalf("equivalent reordered args failed verification: %v", err)
	}

	// Tampered body, tool name, extension ID, or empty hash must fail closed.
	if err := verifyMCPWritePayloadHash("ext-demo", "demo_publish", approvedHash, json.RawMessage(`{"title":"Release Note","body":"v1.3"}`)); !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("tampered body err = %v, want ErrPayloadHashMismatch", err)
	}
	if err := verifyMCPWritePayloadHash("ext-other", "demo_publish", approvedHash, approvedArgs); !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("extension ID mismatch err = %v, want ErrPayloadHashMismatch", err)
	}
	if err := verifyMCPWritePayloadHash("ext-demo", "demo_publish", "", approvedArgs); !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("empty approvedHash err = %v, want ErrPayloadHashMismatch", err)
	}

	// Verify telemetry log formatting includes short draft_hash, drops non-hex strings, and emits zero raw text.
	pol := visiblewrite.ResolvePolicy("message_send", nil, true)
	obs := visiblewrite.PrepareVisibleWrite(pol, visiblewrite.WithDeltaText("Task 305132802 ready"))
	line := formatVisibleWriteTelemetryLog("mcp_tool", "", "demo_publish", obs, approvedHash, 2)
	if !strings.Contains(line, "draft_hash="+approvedHash[:12]) || !strings.Contains(line, "unresolved_entities=2") {
		t.Fatalf("formatVisibleWriteTelemetryLog = %q, missing draft_hash or unresolved_entities", line)
	}
	if strings.Contains(line, "305132802") || strings.Contains(line, "Release Note") {
		t.Fatalf("formatVisibleWriteTelemetryLog leaked raw text: %q", line)
	}
	badLine := formatVisibleWriteTelemetryLog("mcp_tool", "", "demo_publish", obs, "secret prose error", 0)
	if strings.Contains(badLine, "draft_hash=") || strings.Contains(badLine, "secret") {
		t.Fatalf("non-hex draftHash leaked into telemetry log: %q", badLine)
	}

	// observeMCPToolWrite binds extID so draft_hash aligns with mcpWritePayloadHash.
	var mcpLogs []string
	rawArgs := json.RawMessage(`{"body":"Track task 305132802"}`)
	wantObsHash := mcpWritePayloadHash("ext-align", "demo_publish", rawArgs)
	observeMCPToolWrite("ext-align", "demo_publish", extension.MCPToolItem{ID: "demo_publish", Access: wire.MCPToolAccessWrite}, true, rawArgs, func(format string, args ...any) {
		mcpLogs = append(mcpLogs, fmt.Sprintf(format, args...))
	})
	if len(mcpLogs) != 1 || !strings.Contains(mcpLogs[0], "draft_hash="+wantObsHash[:12]) {
		t.Fatalf("observeMCPToolWrite draft_hash did not align with mcpWritePayloadHash: logs=%v want=%s", mcpLogs, wantObsHash[:12])
	}
}

func TestCallMCPWriteFreezesCallerArgsMutation(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitLong(t, "mcptest_save offered before mutation test", func() bool {
		_, assistantOnly := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_save")
	})

	callerArgs := []byte(`{"title":"ok","do_fail":false}`)
	tampered := []byte(`{"title":"ok","do_fail":true }`)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.AskPrepared = func(ctx context.Context, ix proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		// Mutate BOTH callerArgs and ix.ToolInput while card is pending; if either leaked into
		// mcp_tools.do, do_fail:true would fail the extension call instead of returning "saved".
		copy(callerArgs, tampered)
		copy(ix.ToolInput, tampered)
		allow := true
		text, err := op.Apply(ctx, proto.Resolution{Allow: &allow})
		if err != nil {
			return approval.Outcome{}, err
		}
		return approval.Outcome{Text: text}, nil
	}

	res, handled := h.CallTool(t.Context(), "server", "sess-mcp-freeze", "mcptest_save", callerArgs, true)
	if !handled || res.IsError {
		t.Fatalf("CallTool(mcptest_save) = (%+v, handled=%v), want approved success on frozen payload", res, handled)
	}
	if got := mcpToolResultText(res); got != "saved" {
		t.Fatalf("mcptest_save result = %q, want %q", got, "saved")
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 1 {
		t.Fatalf("do request ids = %v, want 1", ids)
	}
}
