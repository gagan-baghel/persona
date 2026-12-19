package devices

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantshare"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type assistantShareResponseRecorder struct {
	*httptest.ResponseRecorder
	agentAuth     *devicewire.ShareAuthority
	assistantAuth *devicewire.AssistantShareAuthority
}

func (r *assistantShareResponseRecorder) SetShareAuthority(a devicewire.ShareAuthority) {
	r.agentAuth = &a
}

func (r *assistantShareResponseRecorder) SetAssistantShareAuthority(a devicewire.AssistantShareAuthority) {
	r.assistantAuth = &a
}

// assistantShareTemplate names a database migrated once per test binary (db.AllSets) for openAssistantShareTestDB to copy.
var assistantShareTemplate struct {
	sync.Mutex
	name string
}

// openAssistantShareTestDB opens a database of the test's own: a copy of a template migrated once per binary
// (dbtest.Copy), handed back emptied when the test ends (dbtest.Return). The tests seed fixed machines, sessions,
// snapshots and request ids, so in the binary's shared database a second run (-count) met the first run's rows.
func openAssistantShareTestDB(t *testing.T) *db.DB {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip("test database is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assistantShareTemplate.Lock()
	if assistantShareTemplate.name == "" {
		url, err := dbtest.Template(ctx, base)
		if err == nil {
			var migrated *db.DB
			if migrated, err = db.Open(ctx, url, db.AllSets); err == nil {
				migrated.Close()
				assistantShareTemplate.name = db.DatabaseName(url)
			}
		}
		if err != nil {
			assistantShareTemplate.Unlock()
			t.Fatal(err)
		}
	}
	template := assistantShareTemplate.name
	assistantShareTemplate.Unlock()
	url, err := dbtest.Copy(ctx, base, template)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := dbtest.Return(dbtest.ForTest(ctx, t.Name()), base, url); err != nil {
			t.Logf("dbtest: database not reused: %v", err)
		}
	})
	store, err := db.Open(context.Background(), url, db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func seedAssistantConversationPage(t *testing.T, store *db.DB, machine, session, history, expected string, from, through int, items []proto.Item) {
	t.Helper()
	err := store.PutConversationPage(context.Background(), db.ConversationPage{
		MachineID:       machine,
		SessionID:       session,
		History:         history,
		ExpectedHistory: expected,
		Revision:        int64(through),
		FromSeq:         from,
		ThroughSeq:      through,
		Tail:            true,
		Items:           items,
	})
	if err != nil {
		t.Fatalf("PutConversationPage(%s/%s): %v", machine, session, err)
	}
}

func setupAssistantShareDevices(t *testing.T, store *db.DB, issuer, managerID, subject string) (*Devices, devicewire.Caller, devicewire.AssistantShareAuthority, func(devicewire.Caller, *devicewire.AssistantShareAuthority, string, string, any) (int, map[string]any, string, *assistantShareResponseRecorder)) {
	t.Helper()
	handle := make([]byte, 16)
	if _, err := rand.Read(handle); err != nil {
		t.Fatal(err)
	}
	d := New(Options{Store: store, ManagerID: managerID})
	d.cfg = devicewire.Config{
		ShareAuthorities:   map[string]devicewire.ShareAuthority{},
		SharePublicOrigin:  "https://share.example.test",
		ShareRoutingHandle: handle,
	}
	caller := devicewire.Caller{
		Kind:            devicewire.CallerKindDevice,
		Issuer:          issuer,
		OwnerSubject:    subject,
		CredentialID:    devicewire.CredentialID("cred-asst-1"),
		BindingRevision: 1,
		AdmissionID:     devicewire.AdmissionID("adm-asst-1"),
	}
	auth := devicewire.AssistantShareAuthority{
		Issuer:          wireids.HubID(issuer),
		Manager:         devicewire.ManagerShareID(managerID),
		OwnerSubject:    devicewire.OwnerSubjectID(subject),
		BindingRevision: 1,
	}
	mux := d.Handler(http.NotFoundHandler())
	call := func(c devicewire.Caller, aa *devicewire.AssistantShareAuthority, method, path string, body any) (int, map[string]any, string, *assistantShareResponseRecorder) {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		r := httptest.NewRequest(method, path, reader)
		r.Header.Set("Content-Type", "application/json")
		ctx := devicewire.WithCaller(r.Context(), c)
		if aa != nil {
			ctx = devicewire.WithAssistantShareAuthority(ctx, *aa)
		}
		r = r.WithContext(ctx)
		rec := &assistantShareResponseRecorder{ResponseRecorder: httptest.NewRecorder()}
		mux.ServeHTTP(rec, r)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.String(), rec
	}
	return d, caller, auth, call
}

func TestAssistantShareEndToEndAndByteIdenticalPreview(t *testing.T) {
	ctx := context.Background()
	store := openAssistantShareTestDB(t)
	const issuer = "hub-asst-e2e"
	const managerID = "assistant"
	const subject = "20000000-0000-4000-8000-000000000001"
	const machine = "box-asst-1"
	const session = "asst-conv-e2e-1"

	seedAssistantConversationPage(t, store, machine, session, "gen-1", "", 0, 7, []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "<persona-context>internal snapshot</persona-context>\nSummarize the deployment checklist.", TS: time.Unix(100, 0)},
		{ID: "t1", Seq: 2, Role: "assistant", Kind: proto.KindThinking, Text: "private chain of thought", TS: time.Unix(101, 0)},
		{ID: "a1-mid", Seq: 3, Role: "assistant", Kind: proto.KindText, Text: "Let me check the files first.", TS: time.Unix(102, 0)},
		{ID: "tu1", Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolName: "bash", Text: "ls", TS: time.Unix(103, 0)},
		{ID: "tr1", Seq: 5, Role: "assistant", Kind: proto.KindToolResult, Text: "secret output", TS: time.Unix(104, 0)},
		{ID: "a1-final", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "Checklist ready: build, test, and verify.", TS: time.Unix(105, 0)},
		{ID: "u-relay", Seq: 7, Role: "user", Kind: proto.KindText, From: "other-chat", Text: "relayed message should not publish", TS: time.Unix(106, 0)},
	})

	_, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)

	code, catalog, raw, rec := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/conversations/"+machine+"/"+session+"/share-catalog", nil)
	if code != http.StatusOK {
		t.Fatalf("catalog status=%d body=%s", code, raw)
	}
	if catalog["can_share"] != true {
		t.Fatalf("expected can_share=true, got %v", catalog)
	}
	if rec.assistantAuth == nil || *rec.assistantAuth != auth {
		t.Fatalf("catalog missing assistant authority report: %+v", rec.assistantAuth)
	}
	msgs, _ := catalog["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 projected messages (user + final reply), got %d: %s", len(msgs), raw)
	}
	omissions, _ := catalog["omissions"].([]any)
	if len(omissions) == 0 {
		t.Fatalf("expected omissions breakdown in catalog: %s", raw)
	}

	snapID := catalog["snapshot_id"].(string)
	snapVer := catalog["snapshot_version"].(string)

	// Normal preview (show_tools omitted: work details stay hidden; sharing_assistant_tools_test.go turns them on).
	code, preview, rawPreview, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares/conversations/"+machine+"/"+session+"/share-preview", sharePolicy{
		Operation:       "create",
		SnapshotID:      snapID,
		SnapshotVersion: snapVer,
		Selection:       &devicewire.ShareSelection{Mode: "all"},
		Days:            3,
	})
	if code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", code, rawPreview)
	}
	if preview["can_create"] != true {
		t.Fatalf("expected can_create=true, got %v", preview)
	}
	previewID := preview["preview_id"].(string)
	previewMsgs := preview["messages"].([]any)

	// Create share.
	code, created, rawCreate, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", shareCreateRequest{
		RequestID:       "30000000-0000-4000-8000-000000000001",
		Machine:         machine,
		Session:         session,
		SnapshotID:      snapID,
		SnapshotVersion: snapVer,
		Selection:       devicewire.ShareSelection{Mode: "all"},
		Future:          false,
		Tools:           false,
		Days:            3,
		Ack:             shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: previewID},
	})
	if code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", code, rawCreate)
	}
	publicURL := created["public_url"].(string)
	token := strings.TrimPrefix(publicURL, "https://share.example.test/share/")
	shareMeta := created["share"].(map[string]any)
	shareID := shareMeta["share_id"].(string)

	// Public read must return byte-identical role and text as preview, and report assistant authority.
	anon := devicewire.Caller{Kind: devicewire.CallerKindAnonymous}
	code, pub, rawPub, pubRec := call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	if code != http.StatusOK {
		t.Fatalf("public read status=%d body=%s", code, rawPub)
	}
	if pubRec.assistantAuth == nil || pubRec.assistantAuth.OwnerSubject != auth.OwnerSubject {
		t.Fatalf("public read missing assistant authority: %+v", pubRec.assistantAuth)
	}
	if pubRec.agentAuth != nil {
		t.Fatalf("assistant public read must not set agent authority")
	}
	pubMsgs := pub["messages"].([]any)
	if len(pubMsgs) != len(previewMsgs) {
		t.Fatalf("public count=%d != preview count=%d", len(pubMsgs), len(previewMsgs))
	}
	for i := range pubMsgs {
		pm := previewMsgs[i].(map[string]any)
		gm := pubMsgs[i].(map[string]any)
		if pm["role"] != gm["role"] || pm["text"] != gm["text"] {
			t.Fatalf("message[%d] mismatch preview=(%q,%q) public=(%q,%q)", i, pm["role"], pm["text"], gm["role"], gm["text"])
		}
	}
	if strings.Contains(rawPub, "internal snapshot") || strings.Contains(rawPub, "private chain of thought") ||
		strings.Contains(rawPub, "Let me check the files first.") || strings.Contains(rawPub, "secret output") ||
		strings.Contains(rawPub, "relayed message") {
		t.Fatalf("dropped content leaked in public share: %s", rawPub)
	}
	if pub["agent_label"] != "Persona" || pub["total_messages"] != float64(len(previewMsgs)) || pub["created_at"] == "" || pub["open_at"] != "start" {
		t.Fatalf("assistant public read missing display metadata: %v", pub)
	}
	// Verify PATCH open_at and bidirectional public pagination work on assistant shares too.
	latestVal := "latest"
	code, patched, rawPatch, _ := call(caller, &auth, http.MethodPatch, "/api/v1/assistant-shares/"+shareID, sharePatchRequest{Revision: 1, OpenAt: &latestVal})
	if code != http.StatusOK || patched["share"].(map[string]any)["open_at"] != "latest" {
		t.Fatalf("assistant patch open_at: code=%d body=%s", code, rawPatch)
	}
	code, latestWin, rawWin, _ := call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token+"?from=default&limit=1", nil)
	if code != http.StatusOK || latestWin["open_at"] != "latest" || latestWin["has_newer"] != false || len(latestWin["messages"].([]any)) != 1 {
		t.Fatalf("assistant windowed latest read: code=%d body=%s", code, rawWin)
	}
	code, metaOnly, rawMeta, metaRec := call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token+"?meta=1", nil)
	if code != http.StatusOK || metaRec.assistantAuth == nil || strings.Contains(rawMeta, "messages") || strings.Contains(rawMeta, "Hello assistant") {
		t.Fatalf("assistant meta=1 response unexpected: code=%d body=%s", code, rawMeta)
	}
	_ = metaOnly

	// Agent share management route must NOT expose assistant shares.
	code, _, _, _ = call(caller, &auth, http.MethodGet, "/api/v1/agent-shares/"+shareID, nil)
	if code != http.StatusNotFound {
		t.Fatalf("agent-shares/{id} on assistant share: got %d, want 404", code)
	}

	// Delete conversation -> share atomically revoked, public read and meta=1 return 404.
	if err := store.PutConversationDeletion(ctx, machine, session, json.RawMessage(`{"deleted":true}`)); err != nil {
		t.Fatalf("PutConversationDeletion: %v", err)
	}
	code, _, _, _ = call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	if code != http.StatusNotFound {
		t.Fatalf("public read after delete: got %d, want 404", code)
	}
	code, _, _, _ = call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token+"?meta=1", nil)
	if code != http.StatusNotFound {
		t.Fatalf("public meta=1 after delete: got %d, want 404", code)
	}
}

func TestAssistantShareEmptyAfterFilterRefusal(t *testing.T) {
	store := openAssistantShareTestDB(t)
	const issuer = "hub-asst-empty"
	const managerID = "assistant"
	const subject = "20000000-0000-4000-8000-000000000002"
	const machine = "box-asst-empty"
	const session = "asst-conv-empty-1"

	// Inbox-like conversation containing only external mail / unattended turns.
	seedAssistantConversationPage(t, store, machine, session, "gen-empty", "", 0, 2, []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Injected: &proto.Injected{Kind: proto.InjectedSystem, State: "inbox"}, Text: "external email from third party", TS: time.Unix(200, 0)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "triage reply to external email", TS: time.Unix(201, 0)},
	})

	_, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)

	code, catalog, raw, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/conversations/"+machine+"/"+session+"/share-catalog", nil)
	if code != http.StatusOK {
		t.Fatalf("catalog status=%d body=%s", code, raw)
	}
	if catalog["can_share"] != false || catalog["reason"] != "empty_after_filter" {
		t.Fatalf("expected can_share=false reason=empty_after_filter, got %s", raw)
	}
	if om, _ := catalog["omissions"].([]any); len(om) == 0 {
		t.Fatalf("expected omissions listed when empty_after_filter: %s", raw)
	}
	snapID, _ := catalog["snapshot_id"].(string)
	snapVer, _ := catalog["snapshot_version"].(string)
	if snapID == "" || snapVer == "" {
		t.Fatalf("expected snapshot_id/version for empty preview flow: %s", raw)
	}

	// Preview must explain what was hidden and refuse creation (empty preview_id, can_create=false).
	code, preview, rawPrev, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares/conversations/"+machine+"/"+session+"/share-preview", sharePolicy{
		Operation:       "create",
		SnapshotID:      snapID,
		SnapshotVersion: snapVer,
		Selection:       &devicewire.ShareSelection{Mode: "all"},
		Days:            3,
	})
	if code != http.StatusOK {
		t.Fatalf("empty preview status=%d body=%s", code, rawPrev)
	}
	if preview["can_create"] != false || preview["reason"] != "empty_after_filter" || preview["preview_id"] != "" {
		t.Fatalf("unexpected empty preview response: %s", rawPrev)
	}

	// Create must refuse generating an empty link.
	code, errOut, _, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", shareCreateRequest{
		RequestID:       "30000000-0000-4000-8000-000000000002",
		Machine:         machine,
		Session:         session,
		SnapshotID:      snapID,
		SnapshotVersion: snapVer,
		Selection:       devicewire.ShareSelection{Mode: "all"},
		Days:            3,
		Ack:             shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: ""},
	})
	if code != http.StatusConflict {
		t.Fatalf("create empty link: got %d %v, want 409", code, errOut)
	}
}

func TestAssistantShareHealthSpaceRefused(t *testing.T) {
	ctx := context.Background()
	store := openAssistantShareTestDB(t)
	const issuer = "hub-asst-health"
	const managerID = "assistant"
	const subject = "20000000-0000-4000-8000-000000000003"
	const machine = "box-asst-health"
	const session = "asst-conv-health-1"

	seedAssistantConversationPage(t, store, machine, session, "gen-h", "", 0, 2, []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Blood pressure reading", TS: time.Unix(300, 0)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Logged in health space.", TS: time.Unix(301, 0)},
	})
	if err := store.NoteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: machine, SessionID: session, Space: "health"}}); err != nil {
		t.Fatalf("NoteConversationSpaces: %v", err)
	}

	_, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)

	code, catalog, raw, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/conversations/"+machine+"/"+session+"/share-catalog", nil)
	if code != http.StatusOK || catalog["can_share"] != false || catalog["reason"] != "source_unsupported" {
		t.Fatalf("health catalog: got %d %s, want 200 can_share=false source_unsupported", code, raw)
	}
}

func TestAssistantShareIncludeFutureAcrossSegmentsMachinesAndArchivePause(t *testing.T) {
	ctx := context.Background()
	store := openAssistantShareTestDB(t)
	const issuer = "hub-asst-seg"
	const managerID = "assistant"
	const subject = "20000000-0000-4000-8000-000000000008"
	const logicalMachine = "box-seg-1"
	const logicalSession = "asst-conv-seg-1"
	const seg2Machine = "box-seg-2"
	const seg2Session = "asst-conv-seg-2"

	archived := false
	seg2Active := false
	d, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)

	seedAssistantConversationPage(t, store, logicalMachine, logicalSession, "gen-s1", "", 0, 2, []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Segment 1 user", TS: time.Unix(700, 0)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Segment 1 reply", TS: time.Unix(701, 0)},
	})
	seedAssistantConversationPage(t, store, seg2Machine, seg2Session, "gen-s2", "", 0, 2, []proto.Item{
		{ID: "u2", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Segment 2 user on new machine", TS: time.Unix(710, 0)},
		{ID: "a2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Segment 2 reply on new engine", TS: time.Unix(711, 0)},
	})

	d.opts.assistantShareLoader = func(ctx context.Context, machine, session string) (assistantConversationSnapshot, error) {
		rows1, err := store.ConversationItemsForShare(ctx, logicalMachine, logicalSession, "gen-s1", 0, 2)
		if err != nil {
			return assistantConversationSnapshot{}, err
		}
		items1 := make([]assistantshare.LedgerItem, 0, len(rows1))
		for _, r := range rows1 {
			items1 = append(items1, assistantshare.NewLedgerItem(r.ItemID, r.Seq, r.Position, r.Complete, r.SourceBytes, r.RawPayload, r.Item))
		}
		var frozen1 *int
		epoch := int64(1)
		segs := []assistantshare.SegmentInput{}
		if seg2Active {
			end := 2
			frozen1 = &end
			epoch = 2
		}
		segs = append(segs, assistantshare.NewSegmentInput(1, "seg-1", logicalMachine, logicalSession, "gen-s1", 0, 2, frozen1, true, items1))
		if seg2Active {
			rows2, err := store.ConversationItemsForShare(ctx, seg2Machine, seg2Session, "gen-s2", 0, 2)
			if err != nil {
				return assistantConversationSnapshot{}, err
			}
			items2 := make([]assistantshare.LedgerItem, 0, len(rows2))
			for _, r := range rows2 {
				items2 = append(items2, assistantshare.NewLedgerItem(r.ItemID, r.Seq, r.Position, r.Complete, r.SourceBytes, r.RawPayload, r.Item))
			}
			segs = append(segs, assistantshare.NewSegmentInput(2, "seg-2", seg2Machine, seg2Session, "gen-s2", 2, 2, nil, true, items2))
		}
		input := assistantshare.NewConversationInput(machine, session).
			WithOrigin("user").
			WithLogicalState(epoch, 0, false, archived, true).
			WithSegments(segs...)
		return assistantConversationSnapshot{
			Input:            input,
			ConversationRole: "direction",
			Title:            "Cross-machine direction",
		}, nil
	}

	_, cat, _, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/conversations/"+logicalMachine+"/"+logicalSession+"/share-catalog", nil)
	futureOn := true
	_, prev, _, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares/conversations/"+logicalMachine+"/"+logicalSession+"/share-preview", sharePolicy{
		Operation: "create", SnapshotID: cat["snapshot_id"].(string), SnapshotVersion: cat["snapshot_version"].(string),
		Selection: &devicewire.ShareSelection{Mode: "all"}, Future: &futureOn, Days: 3,
	})
	code, created, rawCr, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", shareCreateRequest{
		RequestID: "30000000-0000-4000-8000-000000000020", Machine: logicalMachine, Session: logicalSession,
		SnapshotID: cat["snapshot_id"].(string), SnapshotVersion: cat["snapshot_version"].(string),
		Selection: devicewire.ShareSelection{Mode: "all"}, Future: true, Days: 3,
		Ack: shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: prev["preview_id"].(string)},
	})
	if code != http.StatusCreated {
		t.Fatalf("create cross-segment share: %d %s", code, rawCr)
	}
	shareID := created["share"].(map[string]any)["share_id"].(string)
	token := strings.TrimPrefix(created["public_url"].(string), "https://share.example.test/share/")

	// Switch segment to another machine/engine -> ingestShare seamlessly appends new turns!
	seg2Active = true
	if err := d.ingestShare(ctx, shareID); err != nil {
		t.Fatalf("ingestShare across segment switch: %v", err)
	}
	anon := devicewire.Caller{Kind: devicewire.CallerKindAnonymous}
	code, pub, rawPub, _ := call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	if code != http.StatusOK || len(pub["messages"].([]any)) != 4 || !strings.Contains(rawPub, "Segment 2 reply on new engine") {
		t.Fatalf("cross-segment continuation failed: %d %s", code, rawPub)
	}

	// Archive conversation -> ingestShare pauses with conversation_archived!
	archived = true
	if err := d.ingestShare(ctx, shareID); err != nil {
		t.Fatalf("ingestShare archive: %v", err)
	}
	code, got, rawGot, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/"+shareID, nil)
	if code != http.StatusOK || got["share"].(map[string]any)["pause_reason"] != "conversation_archived" {
		t.Fatalf("expected conversation_archived pause: %d %s", code, rawGot)
	}
}

func TestAssistantShareIncludeFutureAndPauseOnClearEditArchive(t *testing.T) {
	ctx := context.Background()
	store := openAssistantShareTestDB(t)
	const issuer = "hub-asst-future"
	const managerID = "assistant"
	const subject = "20000000-0000-4000-8000-000000000004"
	const machine = "box-asst-future"
	const session = "asst-conv-future-1"

	seedAssistantConversationPage(t, store, machine, session, "gen-f1", "", 0, 2, []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Initial question", TS: time.Unix(400, 0)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Initial reply", TS: time.Unix(401, 0)},
	})

	d, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)

	code, catalog, raw, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/conversations/"+machine+"/"+session+"/share-catalog", nil)
	if code != http.StatusOK || catalog["can_share"] != true {
		t.Fatalf("catalog: %d %s", code, raw)
	}
	snapID := catalog["snapshot_id"].(string)
	snapVer := catalog["snapshot_version"].(string)
	futureOn := true
	code, preview, rawPrev, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares/conversations/"+machine+"/"+session+"/share-preview", sharePolicy{
		Operation:       "create",
		SnapshotID:      snapID,
		SnapshotVersion: snapVer,
		Selection:       &devicewire.ShareSelection{Mode: "all"},
		Future:          &futureOn,
		Days:            3,
	})
	if code != http.StatusOK {
		t.Fatalf("preview: %d %s", code, rawPrev)
	}
	code, created, rawCreate, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", shareCreateRequest{
		RequestID:       "30000000-0000-4000-8000-000000000004",
		Machine:         machine,
		Session:         session,
		SnapshotID:      snapID,
		SnapshotVersion: snapVer,
		Selection:       devicewire.ShareSelection{Mode: "all"},
		Future:          true,
		Days:            3,
		Ack:             shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: preview["preview_id"].(string)},
	})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, rawCreate)
	}
	shareID := created["share"].(map[string]any)["share_id"].(string)
	token := strings.TrimPrefix(created["public_url"].(string), "https://share.example.test/share/")

	// Append a new turn -> ingestShare appends it seamlessly.
	seedAssistantConversationPage(t, store, machine, session, "gen-f1", "gen-f1", 2, 4, []proto.Item{
		{ID: "u2", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Follow-up question", TS: time.Unix(410, 0)},
		{ID: "a2", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Follow-up reply", TS: time.Unix(411, 0)},
	})
	if err := d.ingestShare(ctx, shareID); err != nil {
		t.Fatalf("ingestShare append: %v", err)
	}
	anon := devicewire.Caller{Kind: devicewire.CallerKindAnonymous}
	code, pub, rawPub, _ := call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	if code != http.StatusOK || len(pub["messages"].([]any)) != 4 {
		t.Fatalf("after append expected 4 messages: %d %s", code, rawPub)
	}

	// Rewind/edit replaces history generation -> ingestShare pauses with source_changed and retains sealed 4 messages.
	seedAssistantConversationPage(t, store, machine, session, "gen-rewound", "gen-f1", 0, 2, []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Edited question", TS: time.Unix(420, 0)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Edited reply", TS: time.Unix(421, 0)},
	})
	if err := d.ingestShare(ctx, shareID); err != nil {
		t.Fatalf("ingestShare rewind: %v", err)
	}
	code, got, rawGot, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/"+shareID, nil)
	if code != http.StatusOK {
		t.Fatalf("get share: %d %s", code, rawGot)
	}
	meta := got["share"].(map[string]any)
	if meta["publication_status"] != "paused" || meta["pause_reason"] != "source_changed" {
		t.Fatalf("expected paused/source_changed after rewind, got %s", rawGot)
	}
	// Sealed history stays intact (4 messages, no "Edited question").
	code, pub, rawPub, _ = call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	if code != http.StatusOK || len(pub["messages"].([]any)) != 4 || strings.Contains(rawPub, "Edited question") {
		t.Fatalf("sealed history corrupted after pause: %d %s", code, rawPub)
	}

	// PauseConversationShares directly tests /clear and archive pause hooks.
	// Create a second live share to test explicit conversation_cleared pause.
	const session2 = "asst-conv-clear-1"
	seedAssistantConversationPage(t, store, machine, session2, "gen-c1", "", 0, 2, []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Before clear", TS: time.Unix(500, 0)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Reply before clear", TS: time.Unix(501, 0)},
	})
	_, cat2, _, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/conversations/"+machine+"/"+session2+"/share-catalog", nil)
	_, prev2, _, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares/conversations/"+machine+"/"+session2+"/share-preview", sharePolicy{
		Operation:       "create",
		SnapshotID:      cat2["snapshot_id"].(string),
		SnapshotVersion: cat2["snapshot_version"].(string),
		Selection:       &devicewire.ShareSelection{Mode: "all"},
		Future:          &futureOn,
		Days:            3,
	})
	_, cr2, _, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", shareCreateRequest{
		RequestID:       "30000000-0000-4000-8000-000000000005",
		Machine:         machine,
		Session:         session2,
		SnapshotID:      cat2["snapshot_id"].(string),
		SnapshotVersion: cat2["snapshot_version"].(string),
		Selection:       devicewire.ShareSelection{Mode: "all"},
		Future:          true,
		Days:            3,
		Ack:             shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: prev2["preview_id"].(string)},
	})
	shareID2 := cr2["share"].(map[string]any)["share_id"].(string)
	n, err := store.PauseConversationShares(ctx, machine, session2, "conversation_cleared")
	if err != nil || n != 1 {
		t.Fatalf("PauseConversationShares: n=%d err=%v", n, err)
	}
	code, got2, rawGot2, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/"+shareID2, nil)
	if code != http.StatusOK || got2["share"].(map[string]any)["pause_reason"] != "conversation_cleared" {
		t.Fatalf("expected conversation_cleared pause: %d %s", code, rawGot2)
	}
}

func TestAdminShareRevokeBothAgentAndAssistant(t *testing.T) {
	ctx := context.Background()
	store := openAssistantShareTestDB(t)
	const issuer = "hub-admin-revoke"
	const managerID = "assistant"
	const subject = "20000000-0000-4000-8000-000000000006"
	const machine = "box-admin-revoke"
	const asstSession = "asst-conv-admin-revoke"
	const agentSession = "agent-sess-admin-revoke"

	// Seed assistant share.
	seedAssistantConversationPage(t, store, machine, asstSession, "gen-ar1", "", 0, 2, []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Assistant secret body", TS: time.Unix(600, 0)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Assistant secret reply", TS: time.Unix(601, 0)},
	})
	d, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)

	// Seed Agent share as well.
	agentOwner := db.SessionShareOwnership{
		Machine:     machine,
		SessionID:   agentSession,
		Issuer:      issuer,
		Subject:     subject,
		Incarnation: "inc-ar-1",
		Generation:  "gen-ar-agent",
	}
	agentOwner, err := store.AttributeSession(ctx, agentOwner, "admin-seed", "seed", "chk")
	if err != nil {
		t.Fatalf("AttributeSession: %v", err)
	}
	agentAuth := devicewire.ShareAuthority{Issuer: issuer, Machine: machine, Generation: agentOwner.Generation}
	d.cfg.ShareAuthorities[machine] = agentAuth
	agentSnap := shareSnapshot{
		Machine:    machine,
		Session:    agentSession,
		Owner:      agentOwner,
		Authority:  agentAuth,
		Version:    "agent-snap-v1",
		Expires:    time.Now().Add(5 * time.Minute),
		Projection: devicewire.ShareProjection{Complete: true, Messages: []devicewire.ShareProjectionMessage{{Identity: "ag-m1", Message: devicewire.PublicShareMessage{ID: "ag-sel-1", Role: devicewire.PublicShareRoleUser, Text: "Agent secret body"}}}},
	}
	if err := store.ShareTransaction(ctx, func(tx *db.ShareTx) error {
		return tx.PutObject("agent-snap-1", "snapshot", shareActor(caller), agentSnap.Expires, agentSnap)
	}); err != nil {
		t.Fatal(err)
	}

	// Create Agent share.
	_, agPrev, _, _ := call(caller, nil, http.MethodPost, "/api/v1/sessions/"+machine+"/"+agentSession+"/share-preview", sharePolicy{
		Operation: "create", SnapshotID: "agent-snap-1", SnapshotVersion: agentSnap.Version,
		Selection: &devicewire.ShareSelection{Mode: "all"}, Days: 3,
	})
	code, agCreated, rawAg, _ := call(caller, nil, http.MethodPost, "/api/v1/agent-shares", shareCreateRequest{
		RequestID: "30000000-0000-4000-8000-000000000010", Machine: machine, Session: agentSession,
		SnapshotID: "agent-snap-1", SnapshotVersion: agentSnap.Version,
		Selection: devicewire.ShareSelection{Mode: "all"}, Days: 3,
		Ack: shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: agPrev["preview_id"].(string)},
	})
	if code != http.StatusCreated {
		t.Fatalf("create agent share: %d %s", code, rawAg)
	}
	agentShareID := agCreated["share"].(map[string]any)["share_id"].(string)
	agentToken := strings.TrimPrefix(agCreated["public_url"].(string), "https://share.example.test/share/")

	// Create Assistant share.
	_, asstCat, _, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/conversations/"+machine+"/"+asstSession+"/share-catalog", nil)
	_, asstPrev, _, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares/conversations/"+machine+"/"+asstSession+"/share-preview", sharePolicy{
		Operation: "create", SnapshotID: asstCat["snapshot_id"].(string), SnapshotVersion: asstCat["snapshot_version"].(string),
		Selection: &devicewire.ShareSelection{Mode: "all"}, Days: 3,
	})
	code, asstCreated, rawAsst, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", shareCreateRequest{
		RequestID: "30000000-0000-4000-8000-000000000011", Machine: machine, Session: asstSession,
		SnapshotID: asstCat["snapshot_id"].(string), SnapshotVersion: asstCat["snapshot_version"].(string),
		Selection: devicewire.ShareSelection{Mode: "all"}, Days: 3,
		Ack: shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: asstPrev["preview_id"].(string)},
	})
	if code != http.StatusCreated {
		t.Fatalf("create assistant share: %d %s", code, rawAsst)
	}
	asstShareID := asstCreated["share"].(map[string]any)["share_id"].(string)
	asstToken := strings.TrimPrefix(asstCreated["public_url"].(string), "https://share.example.test/share/")

	admin := devicewire.Caller{
		Kind:         devicewire.CallerKindAdmin,
		Issuer:       issuer,
		CredentialID: devicewire.CredentialID("admin-session-hash-1"),
		AdmissionID:  devicewire.AdmissionID("adm-admin-1"),
	}

	// Admin inventory must include BOTH shares with metadata only (no body, no token).
	code, inv, rawInv, _ := call(admin, nil, http.MethodGet, "/api/v1/admin/sharing/inventory?include_shares=1", nil)
	if code != http.StatusOK {
		t.Fatalf("inventory: %d %s", code, rawInv)
	}
	if strings.Contains(rawInv, "Assistant secret body") || strings.Contains(rawInv, "Agent secret body") ||
		strings.Contains(rawInv, asstToken) || strings.Contains(rawInv, agentToken) {
		t.Fatalf("admin inventory leaked body or secret: %s", rawInv)
	}
	sharesList, _ := inv["shares"].([]any)
	foundAgent, foundAsst := false, false
	for _, rawRow := range sharesList {
		row := rawRow.(map[string]any)
		if row["share_id"] == agentShareID && row["target_kind"] == "agent" {
			foundAgent = true
		}
		if row["share_id"] == asstShareID && row["target_kind"] == "assistant" {
			foundAsst = true
		}
	}
	if !foundAgent || !foundAsst {
		t.Fatalf("inventory missing shares (agent=%v, asst=%v): %s", foundAgent, foundAsst, rawInv)
	}

	// Empty reason must be refused.
	code, errOut, _, _ := call(admin, nil, http.MethodDelete, "/api/v1/admin/shares/"+asstShareID, map[string]any{
		"expected_revision": 1,
		"reason":            "   ",
	})
	if code != http.StatusBadRequest || errOut["code"] != "invalid_request" {
		t.Fatalf("empty reason revoke: got %d %v, want 400 invalid_request", code, errOut)
	}

	// Revoke assistant share with reason -> audited, no body/token leaked, public read 404.
	code, revAsst, rawRevAsst, _ := call(admin, nil, http.MethodDelete, "/api/v1/admin/shares/"+asstShareID, map[string]any{
		"expected_revision": 1,
		"reason":            "Policy compliance check",
	})
	if code != http.StatusOK || revAsst["status"] != "revoked" || revAsst["target_kind"] != "assistant" || revAsst["audit_id"] == "" {
		t.Fatalf("admin revoke assistant: %d %s", code, rawRevAsst)
	}
	if strings.Contains(rawRevAsst, "Assistant secret") || strings.Contains(rawRevAsst, asstToken) {
		t.Fatalf("admin revoke assistant leaked content/token: %s", rawRevAsst)
	}
	audits, err := store.ShareRevocationAudits(ctx, issuer, asstShareID)
	if err != nil || len(audits) != 1 || audits[0].Reason != "Policy compliance check" || audits[0].TargetKind != db.ShareTargetAssistant {
		t.Fatalf("assistant revoke audit mismatch: %+v err=%v", audits, err)
	}

	// Revoke Agent share with reason -> audited, no body/token leaked, public read 404.
	code, revAg, rawRevAg, _ := call(admin, nil, http.MethodDelete, "/api/v1/admin/shares/"+agentShareID, map[string]any{
		"expected_revision": 1,
		"reason":            "Unintended disclosure",
	})
	if code != http.StatusOK || revAg["status"] != "revoked" || revAg["target_kind"] != "agent" || revAg["audit_id"] == "" {
		t.Fatalf("admin revoke agent: %d %s", code, rawRevAg)
	}
	if strings.Contains(rawRevAg, "Agent secret") || strings.Contains(rawRevAg, agentToken) {
		t.Fatalf("admin revoke agent leaked content/token: %s", rawRevAg)
	}
	audits, err = store.ShareRevocationAudits(ctx, issuer, agentShareID)
	if err != nil || len(audits) != 1 || audits[0].Reason != "Unintended disclosure" || audits[0].TargetKind != db.ShareTargetAgent {
		t.Fatalf("agent revoke audit mismatch: %+v err=%v", audits, err)
	}

	anon := devicewire.Caller{Kind: devicewire.CallerKindAnonymous}
	for _, tok := range []string{asstToken, agentToken} {
		code, _, _, _ = call(anon, nil, http.MethodGet, "/api/public/agent-shares/"+tok, nil)
		if code != http.StatusNotFound {
			t.Fatalf("revoked public token still accessible: %d", code)
		}
	}
}
