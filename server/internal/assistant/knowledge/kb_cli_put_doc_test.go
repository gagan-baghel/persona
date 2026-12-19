package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// TestKBCLIPutDocOwnerContract covers `personad kb put-doc`'s manager side (kb.cli_put_doc through the kernel
// registry, the same handler the node link's generic module fallback reaches): the write is the owner's
// PutUserDoc (writer "user") and keeps every #19192 contract — create, SHA-256 unchanged replay, revision bump on
// update, invalid id and unknown project rejection, cross-writer refusal, conflict and finance/health forcing.
// All data here is synthetic.
func TestKBCLIPutDocOwnerContract(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	c, reg := kernelComponent(t, f)
	e := kbEng(t, c)
	if err := e.Store.PutProject(&kb.Project{Slug: "bills", Name: "Synthetic Bills", Kind: "long", Status: "active"}); err != nil {
		t.Fatal(err)
	}

	put := func(raw string) (kbwire.DocWriteResult, error) {
		t.Helper()
		reply, ok, err := reg.Answer(ctx, assistantwire.MethodKBCLIPutDoc, json.RawMessage(raw))
		if !ok {
			t.Fatalf("kb.cli_put_doc not registered/answered")
		}
		if err != nil {
			return kbwire.DocWriteResult{}, err
		}
		var res kbwire.DocWriteResult
		if err := json.Unmarshal(reply, &res); err != nil {
			t.Fatal(err)
		}
		return res, nil
	}
	rpcCode := func(err error) string {
		var re *rpc.Error
		if errors.As(err, &re) {
			return re.Code
		}
		return ""
	}

	financePayload := `{
		"id":"finance-monthly-2026-11",
		"title":"Finance Monthly 2026-11",
		"summary":"Synthetic aggregated monthly summary.",
		"body":"Category totals are sample figures; no account numbers or transactions.",
		"category":"finance",
		"tags":["finance","monthly"],
		"projects":["bills"],
		"at":"2026-11-30T12:00:00Z"
	}`

	// 1. First write: created revision 1, finance forces sensitive even without the flag.
	res, err := put(financePayload)
	if err != nil {
		t.Fatalf("create finance doc: %v", err)
	}
	if !res.Created || res.Revision != 1 || !res.Sensitive || res.Category != "finance" {
		t.Fatalf("create result = %+v", res)
	}
	it, ok := e.Store.Item(kb.KindDoc, "finance-monthly-2026-11")
	if !ok {
		t.Fatal("stored doc missing")
	}
	if it.Writer == nil || it.Writer.By != kb.UserWriter {
		t.Fatalf("writer = %+v, want %q (the owner user write)", it.Writer, kb.UserWriter)
	}
	if !it.Locked || !it.Sensitive {
		t.Fatalf("controlled doc must be locked and sensitive: locked=%v sensitive=%v", it.Locked, it.Sensitive)
	}
	if p, ok := e.Store.Project("bills"); !ok || !containsString(p.Items, kb.KindDoc+"/finance-monthly-2026-11") {
		t.Fatalf("project link missing: %+v", p)
	}

	// 2. Identical replay: SHA-256 digest hits, unchanged, same revision, no new created flag.
	res, err = put(financePayload)
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if !res.Unchanged || res.Created || res.Revision != 1 {
		t.Fatalf("replay result = %+v", res)
	}

	// 3. Changed body: revision increments to 2 and the result is an update (not created, not unchanged).
	updated := `{
		"id":"finance-monthly-2026-11",
		"title":"Finance Monthly 2026-11",
		"summary":"Synthetic aggregated monthly summary (revised).",
		"body":"Category totals are sample figures; the revised body adds a note.",
		"category":"finance",
		"tags":["finance","monthly"],
		"projects":["bills"],
		"at":"2026-11-30T12:00:00Z"
	}`
	res, err = put(updated)
	if err != nil {
		t.Fatalf("update finance doc: %v", err)
	}
	if res.Created || res.Unchanged || res.Revision != 2 {
		t.Fatalf("update result = %+v", res)
	}
	it, _ = e.Store.Item(kb.KindDoc, "finance-monthly-2026-11")
	if it.Revision != 2 || it.Writer.By != kb.UserWriter {
		t.Fatalf("stored after update: revision=%d writer=%+v", it.Revision, it.Writer)
	}

	// 4. health category is also forced sensitive.
	res, err = put(`{"id":"health-weekly-2026-w49","title":"Health Weekly W49","body":"Synthetic recovery summary.","category":"health","tags":["health"]}`)
	if err != nil {
		t.Fatalf("create health doc: %v", err)
	}
	if !res.Created || res.Revision != 1 || !res.Sensitive || res.Category != "health" {
		t.Fatalf("health result = %+v", res)
	}

	// 5. Invalid doc id rejected as invalid params.
	if _, err := put(`{"id":"../escape","title":"Bad","body":"Bad"}`); rpcCode(err) != bus.CodeInvalidParams {
		t.Fatalf("traversal id err = %v (%s), want %s", err, rpcCode(err), bus.CodeInvalidParams)
	}
	if _, err := put(`{"id":"bad id","title":"Bad","body":"Bad"}`); rpcCode(err) != bus.CodeInvalidParams {
		t.Fatalf("bad id err = %v (%s)", err, rpcCode(err))
	}

	// 6. Unknown project rejected (the engine checks project existence).
	if _, err := put(`{"id":"finance-unknown-project","title":"X","body":"Y","projects":["no-such-project"]}`); rpcCode(err) != bus.CodeInvalidParams {
		t.Fatalf("unknown project err = %v (%s), want invalid_params", err, rpcCode(err))
	} else if !strings.Contains(err.Error(), `no project "no-such-project"`) {
		t.Fatalf("unknown project error = %v", err)
	}

	// 7. A document owned by an extension cannot be overwritten by the user CLI channel.
	if _, err := e.PutExtensionDoc(kbwire.DocWrite{
		ID: "extension-owned-doc", Title: "Extension Doc", Body: "written by an extension",
	}, "synthetic-extension", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := put(`{"id":"extension-owned-doc","title":"Hijack","body":"user overwrite"}`); rpcCode(err) != assistantwire.CodeKBNotWriter {
		t.Fatalf("cross-writer err = %v (%s), want %s", err, rpcCode(err), assistantwire.CodeKBNotWriter)
	}

	// 8. Optimistic concurrency conflict.
	if _, err := put(`{"id":"finance-monthly-2026-11","title":"Finance Monthly 2026-11","body":"conflict probe","category":"finance","expected_revision":99}`); rpcCode(err) != assistantwire.CodeKBConflict {
		t.Fatalf("conflict err = %v (%s), want %s", err, rpcCode(err), assistantwire.CodeKBConflict)
	}

	// 9. Strict decoding: an unknown field is refused before the engine runs.
	if _, err := put(`{"id":"strict-x","title":"T","body":"B","unexpected":true}`); rpcCode(err) != bus.CodeInvalidParams {
		t.Fatalf("unknown field err = %v (%s)", err, rpcCode(err))
	}

	// 10. The Request test hook answers the same method with the same handler (parity with the kernel path).
	out, ok, err := c.Request(ctx, assistantwire.MethodKBCLIPutDoc,
		json.RawMessage(`{"id":"request-hook-doc","title":"Request Hook","body":"via Component.Request","category":"notes"}`))
	if !ok || err != nil {
		t.Fatalf("Request kb.cli_put_doc: ok=%v err=%v", ok, err)
	}
	reqRes, ok := out.(kbwire.DocWriteResult)
	if !ok || !reqRes.Created || reqRes.Revision != 1 {
		t.Fatalf("Request result = %#v ok=%v", out, ok)
	}
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
