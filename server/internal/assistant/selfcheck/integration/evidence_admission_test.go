package integration_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func decisionArgs(path, machine string) map[string]any {
	shot := map[string]any{"label": "Layout", "path": path}
	if machine != "" {
		shot["machine_id"] = machine
	}
	return map[string]any{
		"todo_id": "todo_evidence",
		"verdict": "needs_user", "why_owner": "irreversible", "headline": "Approve the visual result?",
		"reason": "Approve the visual result?", "recommend": "Approve", "cost_of_waiting": "Work stays paused.", "prior_decision": "none", "new_context": "new screenshots",
		"options":         []map[string]any{{"label": "Approve", "leads_to": "Ships."}, {"label": "Hold", "leads_to": "Waits."}},
		"visual_evidence": map[string]any{"screenshots": []any{shot}},
	}
}

func (f *evidenceFixture) review(args map[string]any) proto.ToolResult {
	raw, _ := json.Marshal(args)
	return f.svc.Tool(context.Background(), assistant.ToolCall{Name: "task_review", Arguments: raw,
		MachineID: "server", SessionID: "conv1"})
}

func (f *evidenceFixture) ask(session string, args map[string]any) proto.ToolResult {
	raw, _ := json.Marshal(args)
	return f.svc.Tool(context.Background(), assistant.ToolCall{Name: "ask_user", Arguments: raw,
		MachineID: "server", SessionID: session})
}

func resultText(r proto.ToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func scratchPNG(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A minimal valid 1x1 PNG; the admission reader checks magic bytes, not full pixel decoding.
	data := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R',
		0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1f, 0x15, 0xc4, 0x89,
		0, 0, 0, 13, 'I', 'D', 'A', 'T', 0x78, 0x9c, 0x62, 0, 1, 0, 0, 5, 0, 1,
		0x0d, 0x0a, 0x2d, 0xb4, 0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEvidencePreflightRefusesBeforeAnySupervisionWrite(t *testing.T) {
	scratch := t.TempDir()
	f := newEvidenceFixture(t, nil, scratch)
	before := f.store.puts()
	res := f.review(decisionArgs(filepath.Join(scratch, "missing.png"), ""))
	if !res.IsError || !strings.Contains(resultText(res), "not_found") || !strings.Contains(resultText(res), "before the review was committed") {
		t.Fatalf("missing screenshot result: error=%v text=%s", res.IsError, resultText(res))
	}
	if f.store.puts() != before {
		t.Fatalf("refused review wrote supervision: %d -> %d", before, f.store.puts())
	}
	if posts, _ := f.hub.counts(); posts != 0 {
		t.Fatalf("refused review posted %d cards", posts)
	}
	if raw, _ := f.store.MemStore.Raw("assistant.acceptance"); !strings.Contains(string(raw), "om_old_card") ||
		strings.Contains(string(raw), "om_evidence_new") || strings.Contains(string(raw), "Approve the visual result?") {
		t.Fatalf("refused review changed the previous ask/card: %s", raw)
	}
	rows, _ := f.store.ListTodoSupervision(context.Background())
	if len(rows) != 1 || strings.Contains(string(rows[0].Reviews), "Approve the visual result?") {
		t.Fatalf("old review ledger changed: %+v", rows)
	}
}

func TestEvidenceScratchMachineMatrixAndSymlinkEscape(t *testing.T) {
	for _, tc := range []struct{ name, machine string }{{"empty", ""}, {"explicit hub", "server"}} {
		t.Run(tc.name, func(t *testing.T) {
			scratch := t.TempDir()
			png := scratchPNG(t, scratch, "review.png")
			f := newEvidenceFixture(t, nil, scratch)
			res := f.review(decisionArgs(png, tc.machine))
			if res.IsError {
				t.Fatalf("valid scratch image refused: %s", resultText(res))
			}
			if f.store.puts() == 0 {
				t.Fatal("accepted review was not committed")
			}
		})
	}
	t.Run("remote machine cannot use hub scratch", func(t *testing.T) {
		scratch := t.TempDir()
		png := scratchPNG(t, scratch, "review.png")
		f := newEvidenceFixture(t, []db.TodoAgentRow{{TodoID: "todo_evidence", MachineID: "box", SessionID: "s1",
			Cwd: "/code/app", LinkedAt: time.Now()}}, scratch)
		res := f.review(decisionArgs(png, "box"))
		if !res.IsError || !strings.Contains(resultText(res), "invalid_path") {
			t.Fatalf("remote machine read hub scratch: error=%v text=%s", res.IsError, resultText(res))
		}
		if f.store.puts() != 0 {
			t.Fatal("remote path refusal committed review")
		}
	})
	t.Run("symlink escape rejected", func(t *testing.T) {
		scratch := t.TempDir()
		outside := scratchPNG(t, t.TempDir(), "secret.png")
		if err := os.Symlink(outside, filepath.Join(scratch, "escape.png")); err != nil {
			t.Fatal(err)
		}
		f := newEvidenceFixture(t, nil, scratch)
		res := f.review(decisionArgs(filepath.Join(scratch, "escape.png"), ""))
		if !res.IsError || !strings.Contains(resultText(res), "invalid_path") {
			t.Fatalf("symlink escape result: %v %s", res.IsError, resultText(res))
		}
	})
}

func TestEvidenceRemoteOutageStillCommitsAndPosts(t *testing.T) {
	f := newEvidenceFixture(t, []db.TodoAgentRow{{TodoID: "todo_evidence", MachineID: "box", SessionID: "s1",
		Cwd: "/code/app", LinkedAt: time.Now()}}, "")
	f.hub.node = func(string, json.RawMessage) (json.RawMessage, error) {
		return nil, &rpc.Error{Code: "machine_offline", Message: "node unavailable"}
	}
	args := decisionArgs("/code/app/out/shot.png", "box")
	res := f.review(args)
	if res.IsError {
		t.Fatalf("remote outage blocked the decision: %s", resultText(res))
	}
	if f.store.puts() == 0 {
		t.Fatal("fail-open decision was not committed")
	}
}

func TestEvidenceRemoteMissingIsRefused(t *testing.T) {
	f := newEvidenceFixture(t, []db.TodoAgentRow{{TodoID: "todo_evidence", MachineID: "box", SessionID: "s1",
		Cwd: "/code/app", LinkedAt: time.Now()}}, "")
	f.hub.node = func(string, json.RawMessage) (json.RawMessage, error) {
		return nil, &rpc.Error{Code: proto.CodeNotFound, Message: "missing"}
	}
	res := f.review(decisionArgs("/code/app/out/missing.png", "box"))
	if !res.IsError || !strings.Contains(resultText(res), "not_found") {
		t.Fatalf("remote missing result: %v %s", res.IsError, resultText(res))
	}
	if f.store.puts() != 0 {
		t.Fatal("remote missing review committed")
	}
}

func TestAskUserTodoIDRedirectsOnlyReviewableAcceptance(t *testing.T) {
	question := map[string]any{"question": "Please inspect the screenshot and approve?",
		"options": []map[string]string{{"label": "Looks good"}, {"label": "Not yet"}}}
	args := map[string]any{"todo_id": "todo_evidence", "why_owner": "acceptance", "wait": false,
		"questions": []any{question}}
	f := newEvidenceFixture(t, nil, "")
	res := f.ask("conv1", args)
	if !res.IsError || !strings.Contains(resultText(res), "task_review") || !strings.Contains(resultText(res), `"todo_id": "todo_evidence"`) ||
		!strings.Contains(resultText(res), `"prior_decision"`) || !strings.Contains(resultText(res), `"new_context"`) {
		t.Fatalf("reviewable acceptance ask was not redirected: %v %s", res.IsError, resultText(res))
	}
	if raw, _ := f.store.MemStore.Raw("assistant.acceptance"); len(raw) > 0 && strings.Contains(string(raw), "inspect the screenshot") {
		t.Fatal("redirected ask was persisted")
	}

	// An internal execution question is outside the routing rule. wait=false persists an asynchronous receipt and
	// returns without blocking; it must not be converted into a task decision.
	internal := map[string]any{"todo_id": "todo_evidence", "decision_scope": "internal", "wait": false,
		"questions": []any{map[string]any{"question": "Which test shard?", "options": []map[string]string{{"label": "A"}, {"label": "B"}}}}}
	if r := f.ask("conv1", internal); r.IsError && strings.Contains(resultText(r), "task_review") {
		t.Fatalf("internal ask was redirected: %s", resultText(r))
	}

	// Another conversation cannot review this task: the explicit todo_id must not become an oracle or a new denial.
	unauthorized := map[string]any{"todo_id": "todo_evidence", "why_owner": "acceptance", "wait": false,
		"questions": []any{map[string]any{"question": "Approve the task output?", "options": []map[string]string{{"label": "Yes"}, {"label": "No"}}}}}
	if r := f.ask("side-other", unauthorized); r.IsError && strings.Contains(resultText(r), "task_review") {
		t.Fatalf("unauthorized caller was blocked by task routing: %s", resultText(r))
	}
}
