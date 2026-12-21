package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func setAnyPathSetting(t *testing.T, f *evidenceFixture, on bool) {
	t.Helper()
	v := on
	settings := assistant.Settings{MachineID: "server", Main: "conv1", VisualEvidenceAnyPath: &v}
	if err := f.store.MemStore.PutSetting(context.Background(), "assistant", settings); err != nil {
		t.Fatal(err)
	}
}

// An arbitrary absolute path outside every fixed root is refused while the owner switch is off.
func TestEvidenceArbitraryPathDefaultOff(t *testing.T) {
	scratch := t.TempDir()
	outside := scratchPNG(t, t.TempDir(), "workspace-shot.png")
	f := newEvidenceFixture(t, nil, scratch)
	setAnyPathSetting(t, f, false)
	before := f.store.puts()
	res := f.review(decisionArgs(outside, ""))
	if !res.IsError || !strings.Contains(resultText(res), "invalid_path") {
		t.Fatalf("arbitrary path with gate off: error=%v text=%s", res.IsError, resultText(res))
	}
	if f.store.puts() != before {
		t.Fatal("refused review wrote supervision")
	}
}

// With the owner switch on, the same workspace path passes content/size checks and commits.
func TestEvidenceArbitraryPathAllowedWhenSettingOn(t *testing.T) {
	scratch := t.TempDir()
	outside := scratchPNG(t, filepath.Join(t.TempDir(), "workspace", ".scratch"), "ask-direction.png")
	f := newEvidenceFixture(t, nil, scratch)
	setAnyPathSetting(t, f, true)
	res := f.review(decisionArgs(outside, ""))
	if res.IsError {
		t.Fatalf("arbitrary path with gate on rejected: %s", resultText(res))
	}
	if f.store.puts() == 0 {
		t.Fatal("accepted review was not committed")
	}
}

// Credential locations stay denied even with the switch on and an image extension.
func TestEvidenceArbitraryPathSensitiveDeniedWithGateOn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home) // ReadArbitraryHub resolves the real home for the .ssh rule.
	scratch := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	shot := scratchPNG(t, sshDir, "key.png")
	f := newEvidenceFixture(t, nil, scratch)
	setAnyPathSetting(t, f, true)
	res := f.review(decisionArgs(shot, ""))
	if !res.IsError || !strings.Contains(resultText(res), "sensitive_path") {
		t.Fatalf("credential path: error=%v text=%s", res.IsError, resultText(res))
	}
}

// A path under the Persona data directory is denied even with the switch on.
func TestEvidenceArbitraryPathPersonaDataDeniedWithGateOn(t *testing.T) {
	scratch := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), ".persona", "tls")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	shot := scratchPNG(t, dataDir, "cert.png")
	f := newEvidenceFixture(t, nil, scratch)
	setAnyPathSetting(t, f, true)
	res := f.review(decisionArgs(shot, ""))
	if !res.IsError || !strings.Contains(resultText(res), "sensitive_path") {
		t.Fatalf("persona data path: error=%v text=%s", res.IsError, resultText(res))
	}
}

// A needs_user review without screenshots hints when the latest Agent turn returned images.
func TestEvidenceMissingImagesHintIsAdvisory(t *testing.T) {
	scratch := t.TempDir()
	now := time.Now().UTC()
	f := newEvidenceFixture(t, []db.TodoAgentRow{{TodoID: "todo_evidence", MachineID: "server",
		SessionID: "s1", Cwd: scratch, LinkedAt: now.Add(-time.Hour)}}, scratch)
	f.hub.turnItems = []proto.Item{
		{Role: "user", Kind: proto.KindText, Text: "run the browser check", TS: now.Add(-time.Minute)},
		{Role: "assistant", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png"}, TS: now},
	}
	args := map[string]any{
		"todo_id": "todo_evidence", "verdict": "needs_user", "why_owner": "irreversible",
		"headline": "Please confirm", "reason": "Please confirm", "recommend": "Approve",
		"cost_of_waiting": "Work stays paused.", "prior_decision": "none", "new_context": "done",
		"options": []map[string]any{{"label": "Approve", "leads_to": "Ships."}, {"label": "Hold", "leads_to": "Waits."}},
	}
	raw, _ := json.Marshal(args)
	res := f.svc.Tool(context.Background(), assistant.ToolCall{Name: "task_review", Arguments: raw,
		MachineID: "server", SessionID: "conv1"})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("review blocked by hint: %s", text)
	}
	if !strings.Contains(text, "1 image") || !strings.Contains(text, "not attached") {
		t.Fatalf("missing-image hint absent: %s", text)
	}
}

// Regression for #33507: once the owner accepts a decision, the ask leaves the open-round scan
// but its committed image bytes must still be served instead of 404.
func TestDecisionImageServedAfterAskAccepted(t *testing.T) {
	scratch := t.TempDir()
	f := newEvidenceFixture(t, nil, scratch)
	png := scratchPNG(t, scratch, "review.png")
	rawPNG, err := os.ReadFile(png)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	ask := map[string]any{
		"asked_at": at.Format(time.RFC3339Nano), "conclusion": true, "outcome": "decide",
		"headline": "Approve?", "reason": "Approve?", "why_owner": "irreversible",
		"recommend": "Approve", "accepted_at": at.Add(time.Second).Format(time.RFC3339Nano),
		"options":         []map[string]any{{"label": "Approve", "leads_to": "Ships."}, {"label": "Hold", "leads_to": "Waits."}},
		"visual_evidence": map[string]any{"screenshots": []any{map[string]any{"label": "Layout", "path": png}}},
	}
	askRaw, _ := json.Marshal(map[string]any{"todo_evidence": ask})
	f.store.SetRaw("assistant.acceptance", askRaw)
	f.store.committedImages = map[string]db.DecisionImage{
		"todo_evidence|" + at.Format(time.RFC3339Nano) + "|0": {
			TodoID: "todo_evidence", AskKey: at.Format(time.RFC3339Nano), Position: 0,
			Mime: "image/png", Name: "review.png", Data: rawPNG,
		},
	}
	url := "/api/v1/todos/todo_evidence/images/decision-" + at.Format(time.RFC3339Nano) + "-0"
	rec := httptest.NewRecorder()
	f.svc.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != len(rawPNG) {
		t.Fatalf("accepted-ask image: code=%d bytes=%d want 200/%d body=%s", rec.Code, rec.Body.Len(), len(rawPNG), rec.Body.String())
	}
}
