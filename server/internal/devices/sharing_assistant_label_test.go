package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
)

// TestAssistantShareUpdatePreviewKeepsFrozenAgentLabel guards the narrow round-2 review
// finding: an update preview must report the sealed share's frozen assistant name, not
// the product constant. A renamed ("Nova") sealed share keeps Nova on the update preview
// and when that stored preview is read back by id.
func TestAssistantShareUpdatePreviewKeepsFrozenAgentLabel(t *testing.T) {
	store := openAssistantShareTestDB(t)
	const issuer = "hub-asst-label"
	const managerID = "assistant"
	const subject = "20000000-0000-4000-8000-000000000041"
	const machine = "box-asst-label"
	const session = "asst-conv-label-1"
	seedAssistantConversationPage(t, store, machine, session, "gen-label", "", 0, 7,
		assistantToolsTurn(1, "What is your name?", "I am Persona.", 1000))
	_, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)
	conv := "/api/v1/assistant-shares/conversations/" + machine + "/" + session

	code, catalog, rawCat, _ := call(caller, &auth, http.MethodGet, conv+"/share-catalog", nil)
	if code != http.StatusOK || catalog["can_share"] != true {
		t.Fatalf("catalog: %d %s", code, rawCat)
	}
	if catalog["agent_label"] != assistantShareAgentLabel {
		t.Fatalf("catalog agent_label = %v, want %q", catalog["agent_label"], assistantShareAgentLabel)
	}
	snapID, snapVer := catalog["snapshot_id"].(string), catalog["snapshot_version"].(string)

	toolsOff := false
	code, preview, rawPreview, _ := call(caller, &auth, http.MethodPost, conv+"/share-preview", sharePolicy{
		Operation: "create", SnapshotID: snapID, SnapshotVersion: snapVer,
		Selection: &devicewire.ShareSelection{Mode: "all"}, Tools: &toolsOff, Days: 3,
	})
	if code != http.StatusOK || preview["can_create"] != true {
		t.Fatalf("create preview: %d %s", code, rawPreview)
	}

	createReq := shareCreateRequest{
		RequestID: "40000000-0000-4000-8000-000000000041", Machine: machine, Session: session,
		SnapshotID: snapID, SnapshotVersion: snapVer, Selection: devicewire.ShareSelection{Mode: "all"}, Days: 3,
		Ack: shareAck{Sensitive: true, Policy: sharePolicyVersion, Preview: preview["preview_id"].(string)},
	}
	code, created, rawCreate, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", createReq)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, rawCreate)
	}
	shareID := created["share"].(map[string]any)["share_id"].(string)

	// Simulate an existing/imported/future frozen share whose assistant was renamed.
	if err := store.ShareTransaction(context.Background(), func(tx *db.ShareTx) error {
		row, err := tx.Share(shareID)
		if err != nil {
			return err
		}
		var s sealedShare
		if err := json.Unmarshal(row.Body, &s); err != nil {
			return err
		}
		s.AgentLabel = "Nova"
		body, err := json.Marshal(s)
		if err != nil {
			return err
		}
		row.Body = body
		return tx.SaveShare(row)
	}); err != nil {
		t.Fatalf("rename sealed label: %v", err)
	}

	// An update preview that reuses the sealed content must carry the frozen name.
	code, update, rawUpdate, _ := call(caller, &auth, http.MethodPost, conv+"/share-preview", sharePolicy{
		Operation: "update", ShareID: shareID, Revision: 1, ContentVersion: 1,
	})
	if code != http.StatusOK {
		t.Fatalf("update preview: %d %s", code, rawUpdate)
	}
	if update["agent_label"] != "Nova" {
		t.Fatalf("update preview agent_label = %v, want Nova; body %s", update["agent_label"], rawUpdate)
	}

	// Reading the stored preview back by id reconstructs the same response (pagination/read path).
	pid, _ := update["preview_id"].(string)
	if pid == "" {
		t.Fatalf("update preview missing preview_id: %s", rawUpdate)
	}
	code, read, rawRead, _ := call(caller, &auth, http.MethodGet, conv+"/share-preview/"+pid, nil)
	if code != http.StatusOK {
		t.Fatalf("read preview: %d %s", code, rawRead)
	}
	if read["agent_label"] != "Nova" {
		t.Fatalf("read preview agent_label = %v, want Nova; body %s", read["agent_label"], rawRead)
	}
}
