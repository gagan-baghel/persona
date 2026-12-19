package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// assistantToolsTurn is one owner turn that searched, read a result and answered, with credentials in its call and
// its result that a share must redact.
func assistantToolsTurn(from int, user, answer string, ts int64) []proto.Item {
	return []proto.Item{
		{ID: "u" + user, Seq: from, Role: "user", Kind: proto.KindText, Text: user, TS: time.Unix(ts, 0)},
		{ID: "th" + user, Seq: from + 1, Role: "assistant", Kind: proto.KindThinking, Text: "private chain of thought", TS: time.Unix(ts+1, 0)},
		{ID: "mid" + user, Seq: from + 2, Role: "assistant", Kind: proto.KindText, Text: "Let me look that up.", TS: time.Unix(ts+2, 0)},
		{ID: "tu" + user, Seq: from + 3, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "toolu_" + user, ToolName: "web_search",
			ToolInput: json.RawMessage(`{"q":"release date","api_key":"abc-not-public"}`), TS: time.Unix(ts+3, 0)},
		{ID: "tr" + user, Seq: from + 4, Role: "user", Kind: proto.KindToolResult, ToolUseID: "toolu_" + user,
			Text: "Release on May 5; token sk-1234567890abcdef123456", TS: time.Unix(ts+4, 0)},
		{ID: "img" + user, Seq: from + 5, Role: "assistant", Kind: proto.KindImage, Text: "screenshot", TS: time.Unix(ts+5, 0)},
		{ID: "a" + user, Seq: from + 6, Role: "assistant", Kind: proto.KindText, Text: answer, TS: time.Unix(ts+6, 0)},
	}
}

// assistantMessages decodes the messages of a share response.
func assistantMessages(t *testing.T, raw string) []devicewire.PublicShareMessage {
	t.Helper()
	var out struct {
		Messages []devicewire.PublicShareMessage `json:"messages"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode messages: %v: %s", err, raw)
	}
	return out.Messages
}

// assertAssistantWork checks the reply at index i carries the turn's work details, redacted, and nothing private.
func assertAssistantWork(t *testing.T, label, raw string, i int) {
	t.Helper()
	msgs := assistantMessages(t, raw)
	if len(msgs) <= i {
		t.Fatalf("%s: %d messages: %s", label, len(msgs), raw)
	}
	exec := msgs[i].Execution
	if len(exec) != 2 || exec[0].Kind != devicewire.ShareExecutionKindText || exec[0].Text != "Let me look that up." ||
		exec[1].Kind != devicewire.ShareExecutionKindTool || exec[1].Name != "web_search" || exec[1].ToolID == "" ||
		exec[1].Arguments != `{"api_key":"[REDACTED]","q":"release date"}` ||
		len(exec[1].Results) != 1 || !strings.HasPrefix(exec[1].Results[0].Text, "Release on May 5; token ") {
		t.Fatalf("%s: execution = %+v", label, exec)
	}
	for _, private := range []string{"abc-not-public", "sk-1234567890", "private chain of thought", "screenshot", "toolu_"} {
		if strings.Contains(raw, private) {
			t.Fatalf("%s leaked %q: %s", label, private, raw)
		}
	}
}

func assertNoAssistantWork(t *testing.T, label, raw string) {
	t.Helper()
	for _, m := range assistantMessages(t, raw) {
		if len(m.Execution) != 0 {
			t.Fatalf("%s carries work details: %s", label, raw)
		}
	}
	if strings.Contains(raw, "web_search") || strings.Contains(raw, "Let me look that up.") || strings.Contains(raw, `"execution"`) {
		t.Fatalf("%s leaked work details: %s", label, raw)
	}
}

func TestAssistantShareShowToolsPreviewCreateReadAndToggle(t *testing.T) {
	store := openAssistantShareTestDB(t)
	const issuer = "hub-asst-tools"
	const managerID = "assistant"
	const subject = "20000000-0000-4000-8000-000000000031"
	const machine = "box-asst-tools"
	const session = "asst-conv-tools-1"
	seedAssistantConversationPage(t, store, machine, session, "gen-tools", "", 0, 7,
		assistantToolsTurn(1, "When does it ship?", "It ships on May 5.", 1000))
	_, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)
	conv := "/api/v1/assistant-shares/conversations/" + machine + "/" + session

	code, catalog, rawCat, _ := call(caller, &auth, http.MethodGet, conv+"/share-catalog", nil)
	if code != http.StatusOK || catalog["can_share"] != true {
		t.Fatalf("catalog: %d %s", code, rawCat)
	}
	if strings.Contains(rawCat, "web_search") || strings.Contains(rawCat, `"execution"`) {
		t.Fatalf("catalog lists work details: %s", rawCat)
	}
	snapID, snapVer := catalog["snapshot_id"].(string), catalog["snapshot_version"].(string)
	toolsOn, toolsOff := true, false

	// A preview with show_tools on shows the work details; with it off (or omitted) it does not.
	code, previewOn, rawOn, _ := call(caller, &auth, http.MethodPost, conv+"/share-preview", sharePolicy{
		Operation: "create", SnapshotID: snapID, SnapshotVersion: snapVer,
		Selection: &devicewire.ShareSelection{Mode: "all"}, Tools: &toolsOn, Days: 3,
	})
	if code != http.StatusOK || previewOn["can_create"] != true {
		t.Fatalf("tools-on preview: %d %s", code, rawOn)
	}
	assertAssistantWork(t, "tools-on preview", rawOn, 1)
	code, previewOff, rawOff, _ := call(caller, &auth, http.MethodPost, conv+"/share-preview", sharePolicy{
		Operation: "create", SnapshotID: snapID, SnapshotVersion: snapVer,
		Selection: &devicewire.ShareSelection{Mode: "all"}, Tools: &toolsOff, Days: 3,
	})
	if code != http.StatusOK {
		t.Fatalf("tools-off preview: %d %s", code, rawOff)
	}
	assertNoAssistantWork(t, "tools-off preview", rawOff)
	onMsgs, offMsgs := assistantMessages(t, rawOn), assistantMessages(t, rawOff)
	if len(onMsgs) != len(offMsgs) || onMsgs[1].Text != offMsgs[1].Text || onMsgs[1].Text != "It ships on May 5." {
		t.Fatalf("show_tools changed the messages themselves: on=%+v off=%+v", onMsgs, offMsgs)
	}

	// Creating with show_tools on against the tools-off preview is a different policy.
	createReq := shareCreateRequest{
		RequestID: "30000000-0000-4000-8000-000000000031", Machine: machine, Session: session,
		SnapshotID: snapID, SnapshotVersion: snapVer, Selection: devicewire.ShareSelection{Mode: "all"}, Tools: true, Days: 3,
		Ack: shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: previewOff["preview_id"].(string)},
	}
	if code, out, _, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", createReq); code != http.StatusConflict || out["code"] != "preview_changed" {
		t.Fatalf("create with a tools-off preview: %d %v, want 409 preview_changed", code, out)
	}
	createReq.RequestID = "30000000-0000-4000-8000-000000000032"
	createReq.Ack.Preview = previewOn["preview_id"].(string)
	code, created, rawCreate, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", createReq)
	if code != http.StatusCreated || created["share"].(map[string]any)["show_tools"] != true {
		t.Fatalf("create with show_tools: %d %s", code, rawCreate)
	}
	shareID := created["share"].(map[string]any)["share_id"].(string)
	token := strings.TrimPrefix(created["public_url"].(string), "https://share.example.test/share/")
	anon := devicewire.Caller{Kind: devicewire.CallerKindAnonymous}

	code, _, rawPub, _ := call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	if code != http.StatusOK {
		t.Fatalf("public read: %d %s", code, rawPub)
	}
	assertAssistantWork(t, "public read with tools on", rawPub, 1)
	pubTool := assistantMessages(t, rawPub)[1].Execution[1].ToolID
	if pubTool == assistantMessages(t, rawOn)[1].Execution[1].ToolID {
		t.Fatalf("public tool id %q equals the preview's: ids must be per namespace", pubTool)
	}
	code, _, rawOwner, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/"+shareID+"/messages", nil)
	if code != http.StatusOK {
		t.Fatalf("owner messages: %d %s", code, rawOwner)
	}
	assertAssistantWork(t, "owner messages with tools on", rawOwner, 1)
	code, list, rawList, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares?machine="+machine+"&session_id="+session, nil)
	if shares, _ := list["shares"].([]any); code != http.StatusOK || len(shares) != 1 || shares[0].(map[string]any)["show_tools"] != true {
		t.Fatalf("list: %d %s", code, rawList)
	}
	code, got, rawGot, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/"+shareID, nil)
	if code != http.StatusOK || got["share"].(map[string]any)["show_tools"] != true {
		t.Fatalf("get: %d %s", code, rawGot)
	}

	// Turning work details off is narrowing: no preview, no content version, and readers lose them at once.
	code, patched, rawPatch, _ := call(caller, &auth, http.MethodPatch, "/api/v1/assistant-shares/"+shareID, sharePatchRequest{Revision: 1, Tools: &toolsOff})
	meta, _ := patched["share"].(map[string]any)
	if code != http.StatusOK || meta["show_tools"] != false || meta["revision"] != float64(2) || meta["content_version"] != float64(2) {
		t.Fatalf("tools off: %d %s", code, rawPatch)
	}
	_, _, rawPub, _ = call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	assertNoAssistantWork(t, "public read with tools off", rawPub)
	_, _, rawOwner, _ = call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/"+shareID+"/messages", nil)
	assertNoAssistantWork(t, "owner messages with tools off", rawOwner)

	// Turning them back on widens the share: it needs the current content version and an exactly matching preview.
	code, out, _, _ := call(caller, &auth, http.MethodPatch, "/api/v1/assistant-shares/"+shareID, sharePatchRequest{Revision: 2, ContentVersion: 1, Tools: &toolsOn})
	if code != http.StatusConflict || out["code"] != "revision_conflict" {
		t.Fatalf("tools on with a stale content version: %d %v, want 409 revision_conflict", code, out)
	}
	code, offUpdate, rawOffUpdate, _ := call(caller, &auth, http.MethodPost, conv+"/share-preview", sharePolicy{
		Operation: "update", ShareID: shareID, Revision: 2, ContentVersion: 2, Tools: &toolsOff,
	})
	if code != http.StatusOK {
		t.Fatalf("tools-off update preview: %d %s", code, rawOffUpdate)
	}
	assertNoAssistantWork(t, "tools-off update preview", rawOffUpdate)
	code, out, _, _ = call(caller, &auth, http.MethodPatch, "/api/v1/assistant-shares/"+shareID, sharePatchRequest{
		Revision: 2, ContentVersion: 2, Tools: &toolsOn,
		Ack: &shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: offUpdate["preview_id"].(string)},
	})
	if code != http.StatusConflict || out["code"] != "preview_changed" {
		t.Fatalf("tools on with a tools-off preview: %d %v, want 409 preview_changed", code, out)
	}
	code, onUpdate, rawOnUpdate, _ := call(caller, &auth, http.MethodPost, conv+"/share-preview", sharePolicy{
		Operation: "update", ShareID: shareID, Revision: 2, ContentVersion: 2, Tools: &toolsOn,
	})
	if code != http.StatusOK {
		t.Fatalf("tools-on update preview: %d %s", code, rawOnUpdate)
	}
	assertAssistantWork(t, "tools-on update preview", rawOnUpdate, 1)
	code, patched, rawPatch, rec := call(caller, &auth, http.MethodPatch, "/api/v1/assistant-shares/"+shareID, sharePatchRequest{
		Revision: 2, ContentVersion: 2, Tools: &toolsOn,
		Ack: &shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: onUpdate["preview_id"].(string)},
	})
	meta, _ = patched["share"].(map[string]any)
	if code != http.StatusOK || meta["show_tools"] != true || meta["content_version"] != float64(3) {
		t.Fatalf("tools on: %d %s", code, rawPatch)
	}
	if rec.assistantAuth == nil || *rec.assistantAuth != auth {
		t.Fatalf("widening did not report the assistant authority: %+v", rec.assistantAuth)
	}
	_, _, rawPub, _ = call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	assertAssistantWork(t, "public read with tools back on", rawPub, 1)
}

func TestAssistantShareShowToolsOnExistingShareAndLiveIngest(t *testing.T) {
	ctx := context.Background()
	store := openAssistantShareTestDB(t)
	const issuer = "hub-asst-tools-old"
	const managerID = "assistant"
	const subject = "20000000-0000-4000-8000-000000000032"
	const machine = "box-asst-tools-old"
	const session = "asst-conv-tools-old"
	seedAssistantConversationPage(t, store, machine, session, "gen-old", "", 0, 7,
		assistantToolsTurn(1, "When does it ship?", "It ships on May 5.", 2000))
	d, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)
	conv := "/api/v1/assistant-shares/conversations/" + machine + "/" + session

	// An older client: no show_tools anywhere, include_future on.
	_, catalog, _, _ := call(caller, &auth, http.MethodGet, conv+"/share-catalog", nil)
	snapID, snapVer := catalog["snapshot_id"].(string), catalog["snapshot_version"].(string)
	futureOn := true
	_, preview, rawPrev, _ := call(caller, &auth, http.MethodPost, conv+"/share-preview", map[string]any{
		"operation": "create", "snapshot_id": snapID, "snapshot_version": snapVer,
		"selection": map[string]any{"mode": "all"}, "include_future": true, "expires_in_days": 3,
	})
	assertNoAssistantWork(t, "older client's preview", rawPrev)
	code, created, rawCreate, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", map[string]any{
		"client_request_id": "30000000-0000-4000-8000-000000000033", "machine": machine, "session_id": session,
		"snapshot_id": snapID, "snapshot_version": snapVer, "selection": map[string]any{"mode": "all"},
		"include_future": futureOn, "expires_in_days": 3,
		"acknowledgement": map[string]any{"sensitive_content": true, "policy_version": sharePolicyVersion, "preview_id": preview["preview_id"]},
	})
	if code != http.StatusCreated || created["share"].(map[string]any)["show_tools"] != false {
		t.Fatalf("older client's create: %d %s", code, rawCreate)
	}
	shareID := created["share"].(map[string]any)["share_id"].(string)
	token := strings.TrimPrefix(created["public_url"].(string), "https://share.example.test/share/")
	anon := devicewire.Caller{Kind: devicewire.CallerKindAnonymous}
	_, _, rawPub, _ := call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	assertNoAssistantWork(t, "older client's public read", rawPub)

	// Make it a share sealed before work details existed: its stored messages carry no execution.
	if err := store.ShareTransaction(ctx, func(tx *db.ShareTx) error {
		row, s, err := loadSealed(tx, shareID)
		if err != nil {
			return err
		}
		for i := range s.Messages {
			s.Messages[i].Message.Execution = nil
		}
		return saveSealed(tx, row, s)
	}); err != nil {
		t.Fatal(err)
	}

	// Turning work details on (no preview: the server prepares it from the sealed messages) keeps the old messages as
	// they were.
	code, patched, rawPatch, _ := call(caller, &auth, http.MethodPatch, "/api/v1/assistant-shares/"+shareID, sharePatchRequest{Revision: 1, ContentVersion: 1, Tools: &futureOn})
	if code != http.StatusOK || patched["share"].(map[string]any)["show_tools"] != true {
		t.Fatalf("tools on for an existing share: %d %s", code, rawPatch)
	}
	_, _, rawPub, _ = call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	if msgs := assistantMessages(t, rawPub); len(msgs) != 2 || msgs[1].Text != "It ships on May 5." || len(msgs[1].Execution) != 0 {
		t.Fatalf("existing share changed when tools turned on: %s", rawPub)
	}

	// Live ingestion appends only the new turn, with its work details.
	seedAssistantConversationPage(t, store, machine, session, "gen-old", "gen-old", 7, 14,
		assistantToolsTurn(8, "And the next one?", "The next one ships in June.", 3000))
	if err := d.ingestShare(ctx, shareID); err != nil {
		t.Fatalf("ingestShare: %v", err)
	}
	_, _, rawPub, _ = call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	msgs := assistantMessages(t, rawPub)
	if len(msgs) != 4 || len(msgs[1].Execution) != 0 || msgs[3].Text != "The next one ships in June." {
		t.Fatalf("ingest after tools on: %s", rawPub)
	}
	assertAssistantWork(t, "ingested turn", rawPub, 3)
}

func TestFitAssistantShareWorkKeepsTextAndNewestWork(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	work := func() []devicewire.ShareExecution {
		return []devicewire.ShareExecution{{Kind: devicewire.ShareExecutionKindTool, Name: "read", Results: []devicewire.ShareResult{{Text: big}}}}
	}
	msgs := make([]devicewire.ShareProjectionMessage, 6)
	for i := range msgs {
		msgs[i].Message = devicewire.PublicShareMessage{Role: devicewire.PublicShareRoleAssistant, Text: "reply", Execution: work()}
	}
	fitAssistantShareWork(msgs)
	// Six 1 MiB results do not fit the 4 MiB work budget: the oldest go first, the newest three stay, text stays.
	for i, m := range msgs {
		if m.Message.Text != "reply" || (i < 3) != (len(m.Message.Execution) == 0) {
			t.Fatalf("msg[%d] execution kept=%v, want kept=%v", i, len(m.Message.Execution) > 0, i >= 3)
		}
	}

	// Text past the messages budget keeps every word and loses all work details, as before work details existed.
	heavy := []devicewire.ShareProjectionMessage{{Message: devicewire.PublicShareMessage{Text: strings.Repeat("y", assistantShareMessagesBudget), Execution: work()}}}
	fitAssistantShareWork(heavy)
	if len(heavy[0].Message.Execution) != 0 || len(heavy[0].Message.Text) != assistantShareMessagesBudget {
		t.Fatalf("heavy text kept its work details or lost text")
	}

	// Small shares are untouched.
	small := []devicewire.ShareProjectionMessage{{Message: devicewire.PublicShareMessage{Text: "hi", Execution: []devicewire.ShareExecution{{Kind: devicewire.ShareExecutionKindText, Text: "step"}}}}}
	fitAssistantShareWork(small)
	if len(small[0].Message.Execution) != 1 {
		t.Fatalf("small share lost its work details")
	}
}
