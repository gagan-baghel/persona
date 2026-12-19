package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The exact 2026-12 incident answer: a free ChatGPT account cannot use codex/gpt-6.1-sol.
const terminalUnsupportedBody = `{"type":"invalid_request_error","error":{"type":"invalid_request_error","code":"invalid_request_error","message":"Codex: The 'gpt-6.1-sol' model is not supported when using Codex with a ChatGPT account."}}`

// End-to-end through ResolvePurposeClient + the counted client: the first terminal 400 trips the shared
// (provider, model) cooldown; every later purpose sharing the pair fails fast without an HTTP hit; after the term
// one half-open probe runs and a successful probe closes the book.
func TestTerminalCooldownHostTripSkipsAndProbeRecovers(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 11, 10, 51, 0, 0, time.UTC)
	s.terminalCooldown.Now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	s.terminalCooldown.Cooldown = 15 * time.Minute

	var hits atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if fail.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(terminalUnsupportedBody))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-6.1-sol", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "ok"}},
		})
	}))
	defer srv.Close()

	key, err := s.SealKey("tc-key")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s, StoredLauncher{KeySealed: key, ManagedLauncher: proto.ManagedLauncher{
		Name: "magpie-tc", Kind: "api", BaseURL: srv.URL, Model: "codex/gpt-6.1-sol",
	}})
	if err := s.SaveModelRecord(ctx, "info.tag", 0, assistantwire.ModelBinding{Provider: "launcher.magpie-tc", Model: "codex/gpt-6.1-sol"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveModelRecord(ctx, "inbox.triage", 0, assistantwire.ModelBinding{Provider: "launcher.magpie-tc", Model: "codex/gpt-6.1-sol"}); err != nil {
		t.Fatal(err)
	}

	// First call on info.tag reaches the server and fails with the typed model-unavailable kind.
	client := s.PurposeModel("info.tag")
	if _, err := client.Complete(ctx, "", "hello", 16); err == nil || !ai.IsModelUnavailable(err) {
		t.Fatalf("first call err = %v, want model unavailable", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits after first call = %d, want 1", hits.Load())
	}
	tcKey := terminalCooldownKey{Provider: "launcher.magpie-tc", Model: "codex/gpt-6.1-sol"}
	if !s.terminalCooldown.CoolingDown(tcKey) {
		t.Fatal("terminal cooldown did not open after the classified 400")
	}

	// A second info.tag call and a different purpose (inbox.triage) sharing the pair skip before sending.
	if _, err := s.PurposeModel("info.tag").Complete(ctx, "", "hello", 16); !IsTerminalModelCooldown(err) {
		t.Fatalf("second info.tag err = %v, want terminal cooldown skip", err)
	}
	if _, err := s.PurposeModel("inbox.triage").Complete(ctx, "", "hello", 16); !IsTerminalModelCooldown(err) {
		t.Fatalf("inbox.triage err = %v, want shared terminal cooldown skip", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits during cooldown = %d, want still 1 (no request sent)", hits.Load())
	}

	// Before the term elapses, still skipped.
	clockMu.Lock()
	now = now.Add(14 * time.Minute)
	clockMu.Unlock()
	if _, err := s.PurposeModel("info.tag").Complete(ctx, "", "hello", 16); !IsTerminalModelCooldown(err) {
		t.Fatalf("at 14m err = %v, want cooldown", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits at 14m = %d, want 1", hits.Load())
	}

	// Past the term: the single half-open probe goes out; the server recovered and answers.
	clockMu.Lock()
	now = now.Add(time.Minute + time.Second)
	clockMu.Unlock()
	fail.Store(false)
	got, err := s.PurposeModel("info.tag").Complete(ctx, "", "hello", 16)
	if err != nil || got != "ok" {
		t.Fatalf("probe call = %q, %v, want ok", got, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits after probe = %d, want 2", hits.Load())
	}
	if s.terminalCooldown.CoolingDown(tcKey) {
		t.Fatal("successful probe did not close the cooldown")
	}

	// Traffic is normal again and reaches the server.
	if _, err := s.PurposeModel("inbox.triage").Complete(ctx, "", "hello", 16); err != nil {
		t.Fatalf("post-recovery call: %v", err)
	}
	if hits.Load() != 3 {
		t.Fatalf("hits after recovery = %d, want 3", hits.Load())
	}
}

// When the half-open probe still answers the terminal 400, the cooldown re-opens and no flood resumes.
func TestTerminalCooldownHostFailedProbeReopens(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())
	now := time.Now().UTC()
	s.terminalCooldown.Now = func() time.Time { return now }
	s.terminalCooldown.Cooldown = time.Minute
	// Pin the resolved setting cache so config refresh does not replace the injected term with the 15m default.
	s.terminalCfgMu.Lock()
	s.terminalCfgAt = now
	s.terminalCfg = terminalCooldownConfig{Duration: time.Minute, Enabled: true, Match: terminalCooldownMatchStrict, Notify: true}
	s.terminalCfgMu.Unlock()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(terminalUnsupportedBody))
	}))
	defer srv.Close()
	key, _ := s.SealKey("tc-key-2")
	putLaunchers(t, s, StoredLauncher{KeySealed: key, ManagedLauncher: proto.ManagedLauncher{
		Name: "magpie-tc2", Kind: "api", BaseURL: srv.URL, Model: "codex/gpt-6.1-sol",
	}})
	if err := s.SaveModelRecord(ctx, "info.tag", 0, assistantwire.ModelBinding{Provider: "launcher.magpie-tc2", Model: "codex/gpt-6.1-sol"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PurposeModel("info.tag").Complete(ctx, "", "hi", 16); err == nil {
		t.Fatal("first call expected failure")
	}
	now = now.Add(time.Minute + time.Second)
	if _, err := s.PurposeModel("info.tag").Complete(ctx, "", "hi", 16); err == nil || !ai.IsModelUnavailable(err) {
		t.Fatalf("probe err = %v, want the upstream 400 again", err)
	}
	if _, err := s.PurposeModel("info.tag").Complete(ctx, "", "hi", 16); !IsTerminalModelCooldown(err) {
		t.Fatalf("post-failed-probe err = %v, want cooldown skip", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want exactly first + probe (the third skipped)", hits.Load())
	}
}
