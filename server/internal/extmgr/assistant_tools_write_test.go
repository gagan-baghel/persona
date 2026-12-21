package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// mcpWriteRequestIDRe pins the hub request id shape: "mt_" followed by 16 random bytes rendered as 32 lowercase hex.
var mcpWriteRequestIDRe = regexp.MustCompile(`^mt_[0-9a-f]{32}$`)

// approveMCPWritePrepared makes the AskPrepared stub act as the owner approving the card synchronously: it records
// the interaction and operation, runs the prepared Apply (the single mcp_tools.do) and returns its text as the
// outcome. The production AskPreparedCard instead shows the card and runs Apply when the owner answers; the manager
// mapping under test is the same waitPrepared/Outcome path.
func approveMCPWritePrepared(t *testing.T, h *Manager, lang i18n.Lang) (prepared *int, captured *proto.Interaction) {
	t.Helper()
	var calls int
	var ix proto.Interaction
	h.opts.Lang = func() i18n.Lang { return lang }
	h.opts.AskPrepared = func(ctx context.Context, got proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		calls++
		ix = got
		allow := true
		text, err := op.Apply(ctx, proto.Resolution{Allow: &allow})
		if err != nil {
			return approval.Outcome{}, err
		}
		return approval.Outcome{Text: text}, nil
	}
	return &calls, &ix
}

// TestMCPWriteApproveCardRunsDoOnce is the slice's happy path: the write tool is listed for the assistant, the call
// describes first, exactly one outward IxPermission card is built with the localized write_card summary and the
// 15-minute TTL, approval runs mcp_tools.do exactly once with an mt_<32 hex> request id, and the do text is the
// tool result.
func TestMCPWriteApproveCardRunsDoOnce(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitLong(t, "mcptest_save offered before the write approval test", func() bool {
		_, assistantOnly := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_save")
	})
	prepared, captured := approveMCPWritePrepared(t, h, i18n.En)

	args := json.RawMessage(`{"title":"note"}`)
	res, handled := h.CallTool(t.Context(), "server", "sess-write-approve", "mcptest_save", args, true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if res.IsError {
		t.Fatalf("an approved write must return the do text, not an error: %+v", res)
	}
	if got := mcpToolResultText(res); got != "saved" {
		t.Fatalf("mcptest_save result text = %q, want %q", got, "saved")
	}
	if *prepared != 1 {
		t.Fatalf("AskPrepared calls = %d, want exactly 1 card per call", *prepared)
	}
	ids := countMCPWriteRequestIDs(t, doLog)
	if len(ids) != 1 || !mcpWriteRequestIDRe.MatchString(ids[0]) {
		t.Fatalf("do request ids = %v, want exactly one mt_<32 hex> per approved call", ids)
	}

	ix := *captured
	if ix.Kind != proto.IxPermission {
		t.Fatalf("card Kind = %q, want %q", ix.Kind, proto.IxPermission)
	}
	if ix.DecisionClass != proto.DecisionOutward {
		t.Fatalf("card DecisionClass = %q, want %q", ix.DecisionClass, proto.DecisionOutward)
	}
	if ix.ToolName != "mcptest_save" {
		t.Fatalf("card ToolName = %q, want mcptest_save", ix.ToolName)
	}
	if ix.MachineID != "server" || ix.SessionID != "sess-write-approve" {
		t.Fatalf("card origin = %q/%q, want server/sess-write-approve", ix.MachineID, ix.SessionID)
	}
	if ix.SessionTitle != "Persona" {
		t.Fatalf("card SessionTitle = %q, want Persona", ix.SessionTitle)
	}
	if string(ix.ToolInput) != string(args) {
		t.Fatalf("card ToolInput = %s, want the model's args %s", ix.ToolInput, args)
	}
	if ttl := ix.ExpiresAt.Sub(ix.CreatedAt); ttl != mcpWriteCardTTL {
		t.Fatalf("card TTL = %v, want %v", ttl, mcpWriteCardTTL)
	}
	wantSummary := `MCP Tools Test: Save a note "x"`
	if ix.Summary != wantSummary {
		t.Fatalf("card Summary = %q, want the en write_card rendering %q", ix.Summary, wantSummary)
	}
	if !strings.HasPrefix(ix.ID, "ix_") || len(ix.ID) != len("ix_")+12 {
		t.Fatalf("card ID = %q, want ix_ plus 6 random hex bytes", ix.ID)
	}
}

// TestMCPWriteDenyNeverRunsDo: a denial returns an error result carrying the declined wording, the card is asked once
// and mcp_tools.do is never invoked (no request id is logged).
func TestMCPWriteDenyNeverRunsDo(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitLong(t, "mcptest_save offered before the deny test", func() bool {
		_, assistantOnly := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_save")
	})
	var prepared int
	h.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		prepared++
		return approval.Outcome{Text: op.Denied}, nil // the owner declines: no Apply
	}

	res, handled := h.CallTool(t.Context(), "server", "sess-write-deny", "mcptest_save", json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if !res.IsError {
		t.Fatalf("a denied write must be an error result: %+v", res)
	}
	if text := mcpToolResultText(res); !strings.Contains(text, "declined") {
		t.Fatalf("deny result text = %q, want it to name the decline", text)
	}
	if prepared != 1 {
		t.Fatalf("AskPrepared calls = %d, want 1", prepared)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after a denial: request ids %v", ids)
	}
}

// TestMCPWriteDescribeErrorPutsNoCard: when mcp_tools.describe fails, the write is refused with the program's
// message, no approval card is asked and do never runs.
func TestMCPWriteDescribeErrorPutsNoCard(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitLong(t, "mcptest_bad offered before the describe-error test", func() bool {
		_, assistantOnly := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_bad")
	})
	var prepared int
	h.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		prepared++
		return approval.Outcome{Text: op.Denied}, nil
	}

	res, handled := h.CallTool(t.Context(), "server", "sess-write-describe-bad", "mcptest_bad", json.RawMessage(`{}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_bad")
	}
	if !res.IsError {
		t.Fatalf("a describe failure must be an error result: %+v", res)
	}
	if text := mcpToolResultText(res); !strings.Contains(text, "describe boom") {
		t.Fatalf("describe-error text = %q, want the program's message", text)
	}
	if prepared != 0 {
		t.Fatalf("AskPrepared calls = %d after a describe error, want 0 (no card)", prepared)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after a describe error: request ids %v", ids)
	}
}

// TestMCPWriteDoErrorReportedUncertainOnce: an approved do that fails is reported as an uncertain outcome (the
// manager cannot know whether the write happened) and the call is not retried: the helper counts exactly one do.
func TestMCPWriteDoErrorReportedUncertainOnce(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitLong(t, "mcptest_save offered before the do-error test", func() bool {
		_, assistantOnly := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_save")
	})
	approveMCPWritePrepared(t, h, i18n.En)

	res, handled := h.CallTool(t.Context(), "server", "sess-write-do-bad", "mcptest_save",
		json.RawMessage(`{"title":"note","do_fail":true}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if !res.IsError {
		t.Fatalf("a failed do must be an error result: %+v", res)
	}
	text := mcpToolResultText(res)
	if !strings.Contains(text, "outcome is uncertain") {
		t.Fatalf("do-error text = %q, want the uncertain-outcome wording", text)
	}
	if !strings.Contains(text, "do boom") {
		t.Fatalf("uncertain text = %q, want the do error's message preserved", text)
	}
	ids := countMCPWriteRequestIDs(t, doLog)
	if len(ids) != 1 || !mcpWriteRequestIDRe.MatchString(ids[0]) {
		t.Fatalf("do request ids after a failed do = %v, want exactly one (no retry)", ids)
	}
}

// TestMCPWriteToolsNeverReachAgentsAndAccess: even for a dev-source package whose agents flag is honoured for read
// tools, a write tool carrying agents:true stays out of the Agents list and ToolAccess classifies it known and not
// read-only; the forced exclusion is logged once.
func TestMCPWriteToolsNeverReachAgentsAndAccess(t *testing.T) {
	h, _ := extensionTestHub(t)
	installMCPToolsExtension(t, h)
	// Make the package one the Agents flag allowance honours (the same SourceDev rule TestMCPToolsAgentsGateForDevPackage uses).
	for _, p := range h.extensions.reg.List() {
		if p.Record.ID == "mcptest" {
			p.Record.Source = extension.SourceDev
		}
	}
	waitLong(t, "the dev package's agents read tool is listed", func() bool {
		agents, _ := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(agents, "mcptest_shared")
	})

	agents, _ := h.AgentTools(t.Context(), false)
	if !mcpTestHasTool(agents, "mcptest_shared") {
		t.Fatalf("the dev package's read agents tool must reach the Agents list: %v", agents)
	}
	for _, name := range []string{"mcptest_save", "mcptest_bad", "mcptest_find", "mcptest_err", "mcptest_slow", "mcptest_timeoutcode"} {
		if mcpTestHasTool(agents, name) {
			t.Fatalf("tool %s must not reach the Agents list (writes are never Agent tools; reads lack agents): %v", name, agents)
		}
	}
	for _, name := range []string{"mcptest_save", "mcptest_bad"} {
		known, readOnly := h.ToolAccess(name)
		if !known || readOnly {
			t.Fatalf("ToolAccess(%s) = (%v, %v), want (true, false)", name, known, readOnly)
		}
		if !h.ExtensionAssistantTool(name) {
			t.Fatalf("ExtensionAssistantTool(%s) must be true for the assistant main space", name)
		}
	}
	if _, ok := h.extensions.dataLogged.Load("mcp_tools/write_agents/mcptest_save"); !ok {
		t.Fatal("the write tool's agents:true contradiction must be logged once under mcp_tools/write_agents/mcptest_save")
	}
}

// TestMCPWriteCardLocales pins the three shipped write_card renderings: the en template uses an ASCII colon and the
// zh-Hans and ja templates use the full-width colon, all with the extension name and summary filled.
func TestMCPWriteCardLocales(t *testing.T) {
	args := i18n.Args{"extension": "MCP Tools Test", "summary": `Save a note "x"`}
	cases := []struct {
		lang i18n.Lang
		want string
	}{
		{i18n.En, `MCP Tools Test: Save a note "x"`},
		{i18n.ZhHans, `MCP Tools Test：Save a note "x"`},
		{i18n.Ja, `MCP Tools Test：Save a note "x"`},
	}
	for _, tc := range cases {
		if got := i18n.T(tc.lang, "extmgr-assistant_tools.write_card", args); got != tc.want {
			t.Errorf("write_card in %s = %q, want %q", tc.lang, got, tc.want)
		}
	}
}

// clarifyMCPWritePrepared makes the AskPrepared stub capture the prepared operation and answer the owner's first
// question with a non-final Clarifying outcome WITHOUT running Apply. The test then drives the captured Apply
// itself with a bare context, exactly as the assistant coordinator does for the later Allow after a clarification
// (server/internal/assistant/approval_resolve.go passes the owner-resolution ctx, which carries no connector
// CallContext). It returns the captured operation pointer and the AskPrepared call counter.
func clarifyMCPWritePrepared(t *testing.T, h *Manager) (op *approval.Operation, asked *int) {
	t.Helper()
	var captured approval.Operation
	var calls int
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, got approval.Operation) (approval.Outcome, error) {
		calls++
		captured = got
		return approval.Outcome{Clarifying: true, Text: approval.ClarifyingText}, nil
	}
	return &captured, &calls
}

// TestMCPWriteClarifiedApplyKeepsOriginalCallContext covers the prepared-approval context finding: the do params
// are built from the CallContext snapshot taken before the card waited. After a clarification the late Apply runs
// under context.Background() with no connector CallContext, yet the single mcp_tools.do still reaches the program
// with the original conversation's categories, conversation id and origin device. The synchronous approve stub
// always reused the original ctx and could not catch the loss.
func TestMCPWriteClarifiedApplyKeepsOriginalCallContext(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	ctxLog := mcpWriteDoCtxLogPath(callLog)
	waitLong(t, "mcptest_save offered before the clarified-context test", func() bool {
		_, assistantOnly := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_save")
	})
	op, asked := clarifyMCPWritePrepared(t, h)

	cc := connector.CallContext{
		Track:          "main",
		TrackKind:      "main",
		Categories:     []string{"health", "finance"},
		ConversationID: "sess-write-clarify-ctx",
		OriginDeviceID: "dev_test_origin",
	}
	callCtx := connector.WithCallContext(t.Context(), cc)
	res, handled := h.CallTool(callCtx, "server", "sess-write-clarify-ctx", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if res.IsError {
		t.Fatalf("the clarifying outcome is non-final and must not be an error result: %+v", res)
	}
	if got := mcpToolResultText(res); got != approval.ClarifyingText {
		t.Fatalf("first result text = %q, want the clarifying text %q", got, approval.ClarifyingText)
	}
	if *asked != 1 {
		t.Fatalf("AskPrepared calls = %d, want exactly 1 card", *asked)
	}

	// The later owner Allow arrives on a resolution context with no call metadata (the clarified production path).
	allow := true
	text, err := (*op).Apply(context.Background(), proto.Resolution{Allow: &allow})
	if err != nil {
		t.Fatalf("the late Apply after clarification must run the do: %v", err)
	}
	if text != "saved" {
		t.Fatalf("late Apply text = %q, want %q", text, "saved")
	}
	ids := countMCPWriteRequestIDs(t, doLog)
	if len(ids) != 1 || !mcpWriteRequestIDRe.MatchString(ids[0]) {
		t.Fatalf("do request ids = %v, want exactly one mt_<32 hex>", ids)
	}
	recs := readMCPWriteDoCtxRecords(t, ctxLog)
	if len(recs) != 1 {
		t.Fatalf("do context records = %d, want 1: %v", len(recs), recs)
	}
	rec := recs[0]
	if rec.RequestID != ids[0] {
		t.Fatalf("context record request_id = %q, want %q", rec.RequestID, ids[0])
	}
	if rec.ConversationID != "sess-write-clarify-ctx" {
		t.Fatalf("do conversation_id = %q, want the original calling conversation %q", rec.ConversationID, "sess-write-clarify-ctx")
	}
	if rec.OriginDeviceID != "dev_test_origin" {
		t.Fatalf("do origin_device_id = %q, want the original origin device %q", rec.OriginDeviceID, "dev_test_origin")
	}
	if !slices.Equal(rec.Categories, []string{"health", "finance"}) {
		t.Fatalf("do categories = %v, want [health finance] from the original call context", rec.Categories)
	}
}

// TestMCPWriteLateApprovalAfterContributionDisabledStale covers the approval-staleness finding's disable case: if
// the mcptest_save contribution is switched off while the card waits, the late Apply re-resolves the live offer,
// returns approval.ErrStale and never runs mcp_tools.do (no request id is logged).
func TestMCPWriteLateApprovalAfterContributionDisabledStale(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitLong(t, "mcptest_save offered before the disable-stale test", func() bool {
		_, assistantOnly := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_save")
	})
	op, asked := clarifyMCPWritePrepared(t, h)

	res, handled := h.CallTool(t.Context(), "server", "sess-write-stale-off", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if res.IsError {
		t.Fatalf("the clarifying outcome must be non-final and not an error: %+v", res)
	}
	if *asked != 1 {
		t.Fatalf("AskPrepared calls = %d, want 1", *asked)
	}

	mux := h.routes()
	code, out := call(t, mux, "PUT", "/api/v1/extensions/mcptest/-/contributions/mcp_tools/mcptest_save",
		h.cfg.Token, `{"enabled":false}`)
	if code != 200 {
		t.Fatalf("switch mcptest_save off: HTTP %d %v", code, out)
	}
	waitLong(t, "mcptest_save removed from the live offer after the contribution switch", func() bool {
		_, ok := h.offered(context.Background(), "mcptest_save", true)
		return !ok
	})

	allow := true
	_, err := (*op).Apply(context.Background(), proto.Resolution{Allow: &allow})
	if !errors.Is(err, approval.ErrStale) {
		t.Fatalf("late Apply after disabling the contribution: err = %v, want approval.ErrStale", err)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after the contribution was disabled: request ids %v", ids)
	}
}

// installMCPToolsReplacementPackage installs a second mcptest package over the same id through the preview+upgrade
// route: a newer version whose mcptest_save declaration is replaced (a new description). It reuses the mcptools test
// binary launcher and the same fixture logs so a late approval's do calls are counted.
func installMCPToolsReplacementPackage(t *testing.T, h *Manager, callLog, doLog, doCtxLog, version, saveDescription string) {
	t.Helper()
	dir := t.TempDir()
	platform := runtime.GOOS + "-" + runtime.GOARCH
	manifest := fmt.Sprintf(`{
  "manifest_version": 1,
  "id": "mcptest",
  "name": "MCP Tools Test",
  "version": %q,
  "engines": {"plugin_protocol": 1},
  "activation_events": ["on_call"],
  "runtime": {"command": {%q: "mcptest"}},
  "contributes": {"mcp_tools": [
    {"id": "mcptest_find", "description": "Find a thing.", "access": "read",
     "input_schema": {"type": "object", "properties": {"query": {"type": "string"}}, "required": ["query"]}},
    {"id": "mcptest_save", "description": %q, "access": "write", "agents": true,
     "input_schema": {"type": "object", "properties": {"title": {"type": "string"}}, "required": ["title"]}}
  ]}
}`, version, platform, saveDescription)
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	launcher := fmt.Sprintf("#!/bin/sh\nMCP_TOOLS_FIXTURE_LOG=%q MCP_TOOLS_DO_LOG=%q MCP_TOOLS_DO_CTX_LOG=%q PERSONA_TEST_PLUGIN=mcptools exec %q \"$@\"\n",
		callLog, doLog, doCtxLog, self)
	if err := os.WriteFile(filepath.Join(dir, "mcptest"), []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	mux := h.routes()
	code, pv := call(t, mux, "POST", "/api/v1/extensions/-/preview", h.cfg.Token,
		fmt.Sprintf(`{"source": "dir:%s", "upgrade": "mcptest"}`, dir))
	if code != 200 {
		t.Fatalf("upgrade preview for the replaced mcptest package: HTTP %d %v", code, pv)
	}
	code, out := call(t, mux, "POST", "/api/v1/extensions/mcptest/-/upgrade", h.cfg.Token,
		fmt.Sprintf(`{"preview_id": %q}`, pv["preview_id"]))
	if code != 200 {
		t.Fatalf("upgrade install of the replaced mcptest package: HTTP %d %v", code, out)
	}
	if got, _ := out["version"].(string); got != version {
		t.Fatalf("upgraded extension version = %q, want %q (response %v)", got, version, out)
	}
}

// TestMCPWriteLateApprovalAfterContributionReplacedStale covers the approval-staleness finding's replace case: the
// package is upgraded to a new version with a replaced mcptest_save declaration while the card waits. The late Apply
// re-resolves the live offer, sees the extension version/contribution no longer match the card's snapshot, returns
// approval.ErrStale and never runs mcp_tools.do.
func TestMCPWriteLateApprovalAfterContributionReplacedStale(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	ctxLog := mcpWriteDoCtxLogPath(callLog)
	waitLong(t, "mcptest_save offered before the replace-stale test", func() bool {
		_, assistantOnly := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_save")
	})
	op, asked := clarifyMCPWritePrepared(t, h)

	res, handled := h.CallTool(t.Context(), "server", "sess-write-stale-replace", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if res.IsError {
		t.Fatalf("the clarifying outcome must be non-final and not an error: %+v", res)
	}
	if *asked != 1 {
		t.Fatalf("AskPrepared calls = %d, want 1", *asked)
	}

	installMCPToolsReplacementPackage(t, h, callLog, doLog, ctxLog, "1.0.1", "Save a thing (write, replaced)")
	waitLong(t, "the replaced mcptest_save offer reports version 1.0.1", func() bool {
		fresh, ok := h.offered(context.Background(), "mcptest_save", true)
		return ok && fresh.ext.Record.Version == "1.0.1" &&
			fresh.item.Description == "Save a thing (write, replaced)"
	})

	allow := true
	_, err := (*op).Apply(context.Background(), proto.Resolution{Allow: &allow})
	if !errors.Is(err, approval.ErrStale) {
		t.Fatalf("late Apply after replacing the contribution: err = %v, want approval.ErrStale", err)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after the contribution was replaced: request ids %v", ids)
	}
}

// TestMCPWriteLateApprovalAfterShadowedStale covers the finding's shadow case with the program still live: while the
// card waits the assistant's own tool list starts offering the same name, so offeredTools drops the extension tool
// (the built-in wins). The captured call-time proc is still running, so without the Apply-time recheck the old
// closure would invoke the write; the recheck must instead return approval.ErrStale and leave the do log empty.
func TestMCPWriteLateApprovalAfterShadowedStale(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitLong(t, "mcptest_save offered before the shadow-stale test", func() bool {
		_, assistantOnly := h.AgentTools(t.Context(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_save")
	})
	op, asked := clarifyMCPWritePrepared(t, h)

	res, handled := h.CallTool(t.Context(), "server", "sess-write-stale-shadow", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if res.IsError {
		t.Fatalf("the clarifying outcome must be non-final and not an error: %+v", res)
	}
	if *asked != 1 {
		t.Fatalf("AskPrepared calls = %d, want 1", *asked)
	}

	// The assistant's own tool now takes the name; the extension offer is dropped on the next live walk.
	h.opts.AssistantTools = func() []proto.Tool {
		return []proto.Tool{{Name: "mcptest_save", Description: "the assistant's own write tool"}}
	}
	waitLong(t, "mcptest_save shadowed by the assistant tool", func() bool {
		return !h.ExtensionAssistantTool("mcptest_save")
	})

	allow := true
	_, err := (*op).Apply(context.Background(), proto.Resolution{Allow: &allow})
	if !errors.Is(err, approval.ErrStale) {
		t.Fatalf("late Apply after the tool was shadowed: err = %v, want approval.ErrStale", err)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after the offer was shadowed: request ids %v", ids)
	}
}

// productionMCPWritePrepared installs an AskPrepared stub that reproduces the PRODUCTION prepared-approval
// coordinator's synchronous terminal mapping (server/internal/assistant/approval_resolve.go) around the real
// Apply closure callMCPWrite built. It records the card, runs an optional mutation while the card waits (the real
// describe → owner-decision window), then runs Apply with an owner Allow and maps the result exactly as
// resolvePreparedAnswerAt does: a nil Apply error becomes Outcome{Text}; an ErrStale/ErrNotApplied is rewritten
// into terminal prose and returned with a NIL error (the coordinator resets applyErr to nil); any other Apply
// error is returned as the wait error. The extmgr classification is thus exercised against the same outcome
// shapes the production coordinator delivers, rather than an idealised stub.
func productionMCPWritePrepared(t *testing.T, h *Manager, lang i18n.Lang, mutate func(t *testing.T, h *Manager)) *int {
	t.Helper()
	var calls int
	h.opts.Lang = func() i18n.Lang { return lang }
	h.opts.AskPrepared = func(ctx context.Context, got proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		calls++
		if mutate != nil {
			mutate(t, h)
		}
		allow := true
		text, err := op.Apply(ctx, proto.Resolution{Allow: &allow})
		if err == nil {
			return approval.Outcome{Text: text}, nil
		}
		switch {
		case errors.Is(err, approval.ErrStale):
			// Mirror approval_resolve.go's stale branch: terminal prose only; the sentinel is swallowed.
			return approval.Outcome{Text: fmt.Sprintf("The setting or resource changed after this card was prepared. Nothing was applied; a fresh approval card is required. (%v)", err)}, nil
		case errors.Is(err, approval.ErrNotApplied):
			// Mirror its not-applied branch: terminal prose only; the sentinel is swallowed.
			return approval.Outcome{Text: fmt.Sprintf("The approved change was not started: %v. Nothing was applied; correct the request or ask for a fresh approval before retrying.", err)}, nil
		default:
			return approval.Outcome{}, err
		}
	}
	return &calls
}

// waitMCPWriteOffered waits until mcptest_save is offered to the assistant.
func waitMCPWriteOffered(t *testing.T, h *Manager, what string) {
	t.Helper()
	waitLong(t, what, func() bool {
		_, assistantOnly := h.AgentTools(context.Background(), true)
		return mcpTestHasTool(assistantOnly, "mcptest_save")
	})
}

// TestMCPWriteProductionStaleOutcomeIsErrorNoWrite holds the outcome-classification finding's stale case through
// the production coordinator's actual shape: the contribution is disabled while the card waits (inside the
// AskPrepared stand-in, as the owner's decision arrives after the change), the real Apply recheck returns
// ErrStale, and the coordinator-shaped stub converts it to prose with a nil error. callMCPWrite must still return
// an error result (its structural Apply record knows do never ran) with the fixed nothing-applied wording and
// zero do calls. The old text-prefix switch fell through to the success branch and returned IsError=false.
func TestMCPWriteProductionStaleOutcomeIsErrorNoWrite(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitMCPWriteOffered(t, h, "mcptest_save offered before the production-stale test")
	prepared := productionMCPWritePrepared(t, h, i18n.En, func(t *testing.T, h *Manager) {
		mux := h.routes()
		code, out := call(t, mux, "PUT", "/api/v1/extensions/mcptest/-/contributions/mcp_tools/mcptest_save",
			h.cfg.Token, `{"enabled":false}`)
		if code != 200 {
			t.Fatalf("switch mcptest_save off during the card wait: HTTP %d %v", code, out)
		}
		waitLong(t, "mcptest_save gone from the live offer before Apply", func() bool {
			_, ok := h.offered(context.Background(), "mcptest_save", true)
			return !ok
		})
	})

	res, handled := h.CallTool(t.Context(), "server", "sess-write-prod-stale", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if !res.IsError {
		t.Fatalf("a coordinator-swallowed stale outcome must be an error result: %+v", res)
	}
	if text := mcpToolResultText(res); !strings.Contains(text, "nothing was applied") || !strings.Contains(text, "fresh approval") {
		t.Fatalf("stale result text = %q, want the fixed nothing-applied/fresh-approval mapping", text)
	}
	if prepared == nil || *prepared != 1 {
		t.Fatalf("AskPrepared calls = %v, want exactly 1", prepared)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after a stale recheck: request ids %v", ids)
	}
}

// TestMCPWriteProductionNotAppliedOutcomeIsErrorNoWrite covers the ErrNotApplied conversion: the offer stays
// current but the live program handle is unavailable at Apply time. The real recheck returns ErrNotApplied; the
// coordinator-shaped stub swallows it into prose with a nil error; callMCPWrite must return the nothing-applied
// error and never call do.
func TestMCPWriteProductionNotAppliedOutcomeIsErrorNoWrite(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitMCPWriteOffered(t, h, "mcptest_save offered before the production-not-applied test")
	prepared := productionMCPWritePrepared(t, h, i18n.En, func(t *testing.T, h *Manager) {
		hp := h.extensions.get("mcptest")
		if hp == nil || hp.proc == nil {
			t.Fatal("the mcptest runtime should be live before the not-applied mutation")
		}
		hp.proc.Stop()
		hp.proc = nil // model the program being unavailable when Apply rechecks
	})

	res, handled := h.CallTool(t.Context(), "server", "sess-write-prod-not-applied", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if !res.IsError {
		t.Fatalf("a coordinator-swallowed not-applied outcome must be an error result: %+v", res)
	}
	if text := mcpToolResultText(res); !strings.Contains(text, "nothing was applied") {
		t.Fatalf("not-applied result text = %q, want the fixed nothing-applied mapping", text)
	}
	if prepared == nil || *prepared != 1 {
		t.Fatalf("AskPrepared calls = %v, want exactly 1", prepared)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after a not-applied recheck: request ids %v", ids)
	}
}

// TestMCPWriteProductionExpiredWrappedOutcomeIsErrorNoWrite covers the expiry case the text-prefix classifier
// got wrong: the coordinator ends the card expired without Apply and finishPrepared wraps the text as
// "Approval <id> is expired and is no longer pending. Original request: <summary>. …"
// (server/internal/assistant/approval_journal.go approvalResultTextWithSummary, called from
// approval_resolve.go finishPrepared). That string neither equals op.Unanswered nor starts with the denial
// sentence, so the old switch returned IsError=false. The stub returns the exact wrapped shape; callMCPWrite must
// report an error because the structural Apply record shows do never ran.
func TestMCPWriteProductionExpiredWrappedOutcomeIsErrorNoWrite(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitMCPWriteOffered(t, h, "mcptest_save offered before the production-expired test")
	var prepared int
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.AskPrepared = func(_ context.Context, got proto.Interaction, _ approval.Operation) (approval.Outcome, error) {
		prepared++
		// Mirror endPreparedIfBy(status="expired") choosing the expiry default and finishPrepared's wrap.
		base := "The approval window ended before the owner answered; nothing was executed."
		wrapped := fmt.Sprintf("Approval %s is expired and is no longer pending. Original request: %s. %s", got.ID, got.Summary, base)
		return approval.Outcome{Text: wrapped}, nil
	}

	res, handled := h.CallTool(t.Context(), "server", "sess-write-prod-expired", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if !res.IsError {
		t.Fatalf("an expired card whose wrapped prose is not the exact unanswered text must be an error result: %+v", res)
	}
	if text := mcpToolResultText(res); !strings.Contains(text, "expired") {
		t.Fatalf("expiry result text = %q, want the wrapped expiry wording", text)
	}
	if prepared != 1 {
		t.Fatalf("AskPrepared calls = %d, want 1", prepared)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after expiry: request ids %v", ids)
	}
}

// TestMCPWriteProductionSentinelCollisionReturnsApprovedText is the inverse classification: an approved do
// succeeds and its program text is exactly the card's denial sentence (extension-controlled prose). The manager
// must return that text verbatim as the approved NON-error result with exactly one do id; the old
// HasPrefix(denied) switch falsely marked it declined with IsError=true and prefixed the tool name.
func TestMCPWriteProductionSentinelCollisionReturnsApprovedText(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitMCPWriteOffered(t, h, "mcptest_save offered before the sentinel-collision test")
	prepared := productionMCPWritePrepared(t, h, i18n.En, nil)

	res, handled := h.CallTool(t.Context(), "server", "sess-write-sentinel", "mcptest_save",
		json.RawMessage(`{"title":"note","echo_denied":true}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if res.IsError {
		t.Fatalf("a successful do whose text collides with the denial sentinel must be the approved non-error result: %+v", res)
	}
	if got := mcpToolResultText(res); got != mcpWriteDeniedText {
		t.Fatalf("sentinel-collision result text = %q, want the program's exact approved text %q", got, mcpWriteDeniedText)
	}
	if prepared == nil || *prepared != 1 {
		t.Fatalf("AskPrepared calls = %v, want exactly 1", prepared)
	}
	ids := countMCPWriteRequestIDs(t, doLog)
	if len(ids) != 1 || !mcpWriteRequestIDRe.MatchString(ids[0]) {
		t.Fatalf("do request ids = %v, want exactly one mt_<32 hex>", ids)
	}
}

// installMCPToolsSameVersionReinstallPackage installs a fresh mcptest package at the SAME version 1.0.0 with the
// identical manifest and the same fixture logs after the old package was uninstalled. The new installation has a
// new InstalledAt/UpdatedAt (installation identity) while id, version and every mcp_tools item are unchanged.
func installMCPToolsSameVersionReinstallPackage(t *testing.T, h *Manager, callLog, doLog, doCtxLog string) {
	t.Helper()
	dir := t.TempDir()
	platform := runtime.GOOS + "-" + runtime.GOARCH
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(mcpToolsTestManifest(platform)), 0o644); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	launcher := fmt.Sprintf("#!/bin/sh\nMCP_TOOLS_FIXTURE_LOG=%q MCP_TOOLS_DO_LOG=%q MCP_TOOLS_DO_CTX_LOG=%q PERSONA_TEST_PLUGIN=mcptools exec %q \"$@\"\n",
		callLog, doLog, doCtxLog, self)
	if err := os.WriteFile(filepath.Join(dir, "mcptest"), []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	installForTest(t, h, dir)
}

// TestMCPWriteLateApprovalAfterSameVersionReinstallStale holds the revision-safety finding's reinstall case: the
// mcptest package is uninstalled and reinstalled at the same version with the same declaration while the card
// waits. The card's captured snapshot is the old installation (old InstalledAt/UpdatedAt); the Apply recheck must
// require sameExtensionRevision and return approval.ErrStale even though id, version and the item match, and the
// new process must never run do. The round-1 recheck compared only id/version/item and would have invoked the
// replacement process.
func TestMCPWriteLateApprovalAfterSameVersionReinstallStale(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	ctxLog := mcpWriteDoCtxLogPath(callLog)
	waitMCPWriteOffered(t, h, "mcptest_save offered before the reinstall-stale test")
	before, ok := h.offered(context.Background(), "mcptest_save", true)
	if !ok {
		t.Fatal("mcptest_save not offered before the reinstall")
	}
	oldInstalled, oldUpdated := before.ext.Record.InstalledAt, before.ext.Record.UpdatedAt

	op, asked := clarifyMCPWritePrepared(t, h)
	res, handled := h.CallTool(t.Context(), "server", "sess-write-stale-reinstall", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if res.IsError {
		t.Fatalf("the clarifying outcome must be non-final and not an error: %+v", res)
	}
	if *asked != 1 {
		t.Fatalf("AskPrepared calls = %d, want 1", *asked)
	}

	mux := h.routes()
	if code, out := call(t, mux, "DELETE", "/api/v1/extensions/mcptest/-/", h.cfg.Token, ""); code != 200 {
		t.Fatalf("uninstall mcptest: HTTP %d %v", code, out)
	}
	waitLong(t, "mcptest removed from the registry and runtime map after uninstall", func() bool {
		return h.extensions.get("mcptest") == nil && h.extensions.reg.Get("mcptest") == nil
	})

	installMCPToolsSameVersionReinstallPackage(t, h, callLog, doLog, ctxLog)
	waitLong(t, "the same-version reinstall offers a new revision with a matching runtime", func() bool {
		fresh, ok := h.offered(context.Background(), "mcptest_save", true)
		if !ok || fresh.ext.Record.Version != "1.0.0" {
			return false
		}
		hp := h.extensions.get("mcptest")
		return fresh.ext.Record.InstalledAt.After(oldInstalled) && fresh.ext.Record.UpdatedAt.After(oldUpdated) &&
			hp != nil && hp.proc != nil && hp.recordUpdatedAt.Equal(fresh.ext.Record.UpdatedAt)
	})

	allow := true
	_, err := (*op).Apply(context.Background(), proto.Resolution{Allow: &allow})
	if !errors.Is(err, approval.ErrStale) {
		t.Fatalf("late Apply after a same-version reinstall: err = %v, want approval.ErrStale", err)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after the same-version reinstall: request ids %v", ids)
	}
}

// TestMCPWriteLateApprovalAfterConfigChangeStale holds the revision-safety finding's configuration case: saving
// the extension configuration while the card waits bumps Record.UpdatedAt and restarts the program onto the new
// revision (the test waits for the live runtime's recordUpdatedAt to match the fresh record). id, version and the
// mcp_tools item are unchanged, so the round-1 id/version/item recheck passed and invoked the restarted process;
// the full-revision comparison must instead return approval.ErrStale with zero do calls.
func TestMCPWriteLateApprovalAfterConfigChangeStale(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitMCPWriteOffered(t, h, "mcptest_save offered before the config-change-stale test")
	oldHP := h.extensions.get("mcptest")
	if oldHP == nil || oldHP.proc == nil {
		t.Fatal("the mcptest runtime should be live before the config change")
	}
	oldUpdated := oldHP.recordUpdatedAt

	op, asked := clarifyMCPWritePrepared(t, h)
	res, handled := h.CallTool(t.Context(), "server", "sess-write-stale-config", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if res.IsError {
		t.Fatalf("the clarifying outcome must be non-final and not an error: %+v", res)
	}
	if *asked != 1 {
		t.Fatalf("AskPrepared calls = %d, want 1", *asked)
	}

	mux := h.routes()
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/mcptest/-/config", h.cfg.Token,
		`{"config":{"note":"changed-while-card-waits"}}`); code != 200 {
		t.Fatalf("save mcptest config during the card wait: HTTP %d %v", code, out)
	}
	waitLong(t, "the config change bumps the record revision and restarts the runtime to it", func() bool {
		fresh, ok := h.offered(context.Background(), "mcptest_save", true)
		if !ok {
			return false
		}
		hp := h.extensions.get("mcptest")
		return hp != nil && hp.proc != nil && hp.recordUpdatedAt.After(oldUpdated) &&
			hp.recordUpdatedAt.Equal(fresh.ext.Record.UpdatedAt)
	})

	allow := true
	_, err := (*op).Apply(context.Background(), proto.Resolution{Allow: &allow})
	if !errors.Is(err, approval.ErrStale) {
		t.Fatalf("late Apply after a configuration change: err = %v, want approval.ErrStale", err)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran after the configuration change: request ids %v", ids)
	}
}

// TestMCPWriteLateApprovalAfterRuntimeRevisionMismatchStale holds the recheck's runtime-revision guard directly:
// the registry revision is unchanged (so sameExtensionRevision and the contribution checks pass) but the live
// runtime handle carries a different recordUpdatedAt, as if a process from another revision were still serving.
// The recheck must return approval.ErrStale before invoking that process and do must not run.
func TestMCPWriteLateApprovalAfterRuntimeRevisionMismatchStale(t *testing.T) {
	h, _ := extensionTestHub(t)
	callLog := installMCPToolsExtension(t, h)
	doLog := mcpWriteDoLogPath(callLog)
	waitMCPWriteOffered(t, h, "mcptest_save offered before the runtime-revision-mismatch test")

	op, asked := clarifyMCPWritePrepared(t, h)
	res, handled := h.CallTool(t.Context(), "server", "sess-write-stale-runtime-rev", "mcptest_save",
		json.RawMessage(`{"title":"note"}`), true)
	if !handled {
		t.Fatal("CallTool did not handle mcptest_save")
	}
	if res.IsError {
		t.Fatalf("the clarifying outcome must be non-final and not an error: %+v", res)
	}
	if *asked != 1 {
		t.Fatalf("AskPrepared calls = %d, want 1", *asked)
	}

	hp := h.extensions.get("mcptest")
	if hp == nil || hp.proc == nil {
		t.Fatal("the mcptest runtime should be live before the revision mismatch")
	}
	hp.recordUpdatedAt = hp.recordUpdatedAt.Add(time.Hour) // a runtime for a different record revision

	allow := true
	_, err := (*op).Apply(context.Background(), proto.Resolution{Allow: &allow})
	if !errors.Is(err, approval.ErrStale) {
		t.Fatalf("late Apply with a mismatched runtime revision: err = %v, want approval.ErrStale", err)
	}
	if ids := countMCPWriteRequestIDs(t, doLog); len(ids) != 0 {
		t.Fatalf("mcp_tools.do ran against a runtime from another revision: request ids %v", ids)
	}
}

func TestDescribeReadOnly(t *testing.T) {
	ctx := connector.WithToolCallScope(connector.WithCallContext(t.Context(), connector.CallContext{Track: "main", ConversationID: "session", Categories: []string{}}), true, false)
	var tool offeredTool
	tool.item.ID = "example_manage"
	tool.item.Access = wire.MCPToolAccessMixed
	raw := json.RawMessage(`{"summary":"List items","read_only":true}`)
	d := wire.MCPToolDescribeResult{Summary: "List items", ReadOnly: true}
	args := json.RawMessage(`{"action":"list"}`)
	if !mixedRead(ctx, tool, args, raw, d) || mixedRead(t.Context(), tool, args, raw, d) {
		t.Fatal("invalid scope classification")
	}
	for _, bad := range []string{`{}`, `{"action":"send"}`, `{"action":"list","delete":true}`, `{"action":"delete","action":"list"}`, `{"action":"list","args":{"pay":true}}`} {
		if mixedRead(ctx, tool, []byte(bad), raw, d) {
			t.Error(bad)
		}
	}
	for _, name := range []wire.MCPToolName{"example_send", "example_delete", "example_pay"} {
		tool.item.ID = name
		if mixedRead(ctx, tool, args, raw, d) {
			t.Error(name)
		}
	}
	tool.item.ID = "example_manage"
	tool.item.Access = wire.MCPToolAccessWrite
	if mixedRead(ctx, tool, args, raw, d) {
		t.Fatal("write treated as mixed")
	}
}

func TestDescribeReadOnlySingleDo(t *testing.T) {
	h, _ := extensionTestHub(t)
	log := installMCPToolsExtension(t, h)
	prepared, _ := approveMCPWritePrepared(t, h, i18n.En)
	ctx := connector.WithToolCallScope(connector.WithCallContext(t.Context(), connector.CallContext{Track: "main", ConversationID: "session", Categories: []string{}}), true, false)
	waitLong(t, "mixed tool available", func() bool { _, tools := h.AgentTools(ctx, true); return mcpTestHasTool(tools, "mcptest_manage") })
	for i, arg := range []string{`{"action":"list"}`, `{"action":"delete"}`} {
		res, handled := h.CallTool(ctx, "server", "session", "mcptest_manage", []byte(arg), true)
		if !handled || res.IsError || *prepared != i || len(countMCPWriteRequestIDs(t, mcpWriteDoLogPath(log))) != i+1 {
			t.Fatalf("args=%s cards=%d result=%+v", arg, *prepared, res)
		}
	}
}
