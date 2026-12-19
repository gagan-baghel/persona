//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestPurposeCircuitModelRPCExtensionAndTodoTitleAndDefaultRecovery(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, &memStore{})

	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	)
	s.models().PurposeHealthState().Now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	var primaryFail atomic.Bool
	primaryFail.Store(true)
	var primaryHits, backupHits atomic.Int32
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		if primaryFail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"primary down"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m-primary", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "primary-ok"}},
		})
	}))
	defer primarySrv.Close()

	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m-backup", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "backup-ok"}},
		})
	}))
	defer backupSrv.Close()

	kp, _ := s.models().SealKey("kp")
	kb, _ := s.models().SealKey("kb")
	putLaunchers(t, s,
		models.StoredLauncher{KeySealed: kp, ManagedLauncher: proto.ManagedLauncher{
			Name: "p-main", Kind: "api", BaseURL: primarySrv.URL, Model: "m-primary",
		}},
		models.StoredLauncher{KeySealed: kb, ManagedLauncher: proto.ManagedLauncher{
			Name: "p-bak", Kind: "api", BaseURL: backupSrv.URL, Model: "m-backup",
		}},
	)
	if err := s.models().SaveModelRecord(ctx, "inbox.triage", 0, ModelBinding{Provider: "launcher.p-main", Model: "m-primary"}); err != nil {
		t.Fatal(err)
	}
	if err := s.store().PutSetting(ctx, models.PurposeFallbacksKey, map[string][]assistantwire.PurposeFallbackBinding{
		"*": {{Provider: "launcher.p-bak", Model: "m-backup"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Subtest A: laterTodoTitleModel routes through resolvePurposeClient and uses configured fallback once tripped!
	for range 10 {
		cl, _, err := s.laterTodoTitleModel(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = cl.Complete(ctx, "", "title this", 16)
	}
	cl, _, err := s.laterTodoTitleModel(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cl.Complete(ctx, "", "title this", 16)
	if err != nil || got != "backup-ok" {
		t.Fatalf("laterTodoTitleModel fallback = %q, %v, want backup-ok", got, err)
	}

	// Subtest A2: runModelCall non-candidate-chain path routes through resolvePurposeClient once tripped!
	if err := s.models().SaveModelRecord(ctx, "kb", 0, ModelBinding{Provider: "launcher.p-main", Model: "m-primary"}); err != nil {
		t.Fatal(err)
	}
	nonChainCall := models.CheckedCall{
		P:       assistantwire.ModelCompleteParams{MaxTokens: 16},
		Turns:   []ai.Message{{Role: ai.RoleUser, Content: "summarize"}},
		Timeout: 5 * time.Second,
	}
	for range 10 {
		_, _ = s.models().RunModelCall(ctx, "kb.project", "synthetic", "kb", nonChainCall)
	}
	if res, err := s.models().RunModelCall(ctx, "kb.project", "synthetic", "kb", nonChainCall); err != nil || res.Text != "backup-ok" {
		t.Fatalf("runModelCall non-chain fallback = %q, %v, want backup-ok", res.Text, err)
	}

	// Subtest B: runModelCall on extension.<id> with Candidates.Custom skips tripped candidate #0 and recovers after cooldown!
	extPurpose := "extension.synthetic_ext"
	if err := s.store().PutSetting(ctx, models.ModelRecordKey(extPurpose), models.ModelRecord{
		Revision: 1,
		Binding:  ModelBinding{Provider: "launcher.p-main", Model: "m-primary"},
		Candidates: &models.CandidateSetting{
			Mode: models.CandidatesCustom,
			Custom: []ModelBinding{
				{Provider: "launcher.p-main", Model: "m-primary"},
				{Provider: "launcher.p-bak", Model: "m-backup"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	call := models.CheckedCall{
		P:       assistantwire.ModelCompleteParams{MaxTokens: 16},
		Turns:   []ai.Message{{Role: ai.RoleUser, Content: "ping"}},
		Timeout: 5 * time.Second,
	}
	// First 10 calls try candidate #0 (fails) then succeed on #1 -> trips candidate #0!
	for i := range 10 {
		res, err := s.models().RunModelCall(ctx, extPurpose, "synthetic", "synthetic", call)
		if err != nil || res.Text != "backup-ok" {
			t.Fatalf("ext call #%d = %q, %v", i, res.Text, err)
		}
	}
	// Call #11 MUST skip tripped candidate #0 completely (0 hits on primarySrv) and go straight to #1!
	pHitsBefore := primaryHits.Load()
	res, err := s.models().RunModelCall(ctx, extPurpose, "synthetic", "synthetic", call)
	if err != nil || res.Text != "backup-ok" {
		t.Fatalf("ext call #11 = %q, %v", res.Text, err)
	}
	if primaryHits.Load() != pHitsBefore {
		t.Fatalf("runCandidates did not skip tripped candidate #0: primaryHits %d -> %d", pHitsBefore, primaryHits.Load())
	}
	// Advance past cooldown with primary healthy -> half-open probe succeeds and restores candidate #0!
	primaryFail.Store(false)
	clockMu.Lock()
	now = now.Add(models.PurposeCircuitCooldown + time.Second)
	clockMu.Unlock()
	res, err = s.models().RunModelCall(ctx, extPurpose, "synthetic", "synthetic", call)
	if err != nil || res.Text != "primary-ok" {
		t.Fatalf("ext recovery call = %q, %v, want primary-ok", res.Text, err)
	}

	// Subtest C: default branch defensive recovery closes expired open circuit on direct success.
	defKey := models.PurposeHealthKey{Purpose: "agent.title", Provider: "launcher.p-main", Model: "m-primary"}
	for range 10 {
		s.models().PurposeHealthState().Record(defKey, errors.New("500"), false, 0, false, nil)
	}
	if !s.models().PurposeHealthState().IsTripped(defKey) {
		t.Fatal("expected defKey open")
	}
	clockMu.Lock()
	now = now.Add(models.PurposeCircuitCooldown + time.Second)
	clockMu.Unlock()
	s.models().PurposeHealthState().Record(defKey, nil, false, 0, false, nil)
	if s.models().PurposeHealthState().IsTripped(defKey) {
		t.Fatal("default record branch failed to close expired open circuit on success")
	}
}
