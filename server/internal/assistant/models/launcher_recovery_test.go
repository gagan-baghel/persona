package models

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestMainChatLauncherRecoversWithFreshDiscovery(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	productionWaitM7(t, &launcherRecoverySecond)
	s, f := kindFixtureM7(t)
	setLauncherRecoveryM7(f, 1, nil)
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}}
	params := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5"}
	type result struct {
		note string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		note, err := s.FinishMainChatModel(context.Background(), "server", "assistant", params, false)
		done <- result{note: note, err: err}
	}()
	waitForT5(t, "a fresh launcher-discovery retry", func() bool {
		for _, call := range launcherListCallsM7(f) {
			if call["refresh"] == true {
				return true
			}
		}
		return false
	})
	f.mu.Lock()
	f.launcherList = []proto.Launcher{{Name: "wrap"}, {Name: "cx", Agent: "codex"}}
	f.mu.Unlock()
	select {
	case got := <-done:
		if got.err != nil || got.note != "" || params["launcher"] != "wrap" || params["model"] != "claude-opus-5-5" {
			t.Fatalf("recovery: params %v, note %q, err %v", params, got.note, got.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("recovery did not finish after the launcher returned")
	}
	calls := launcherListCallsM7(f)
	if len(calls) < 2 || calls[0]["refresh"] == true {
		t.Fatalf("discovery calls = %v, want an ordinary initial read followed by fresh retries", calls)
	}
}

func TestMainChatLauncherRefreshFailureDoesNotCountAsRecovery(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	s, f := kindFixtureM7(t)
	setLauncherRecoveryM7(f, 1, nil)
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}}
	f.failLauncherRefresh = true
	params := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5"}
	note, err := s.FinishMainChatModel(context.Background(), "server", "assistant", params, false)
	if err == nil || !strings.Contains(err.Error(), "launcher refresh failed") || note != "" {
		t.Fatalf("failed refresh was accepted as recovery: params %v, note %q, err %v", params, note, err)
	}
	if params["launcher"] != "wrap" || params["model"] != "claude-opus-5-5" {
		t.Fatalf("failed refresh changed the binding: %v", params)
	}
	refreshes := 0
	for _, call := range launcherListCallsM7(f) {
		if call["refresh"] == true {
			refreshes++
		}
	}
	if refreshes < 2 {
		t.Fatalf("recovery stopped after the first failed refresh: %v", launcherListCallsM7(f))
	}
}

func TestMainChatLauncherRefreshFailurePreservedOnBudgetCutoff(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	t.Run("preserves_earlier_error", func(t *testing.T) {
		old := launcherRecoveryPoll
		launcherRecoveryPoll = 20 * time.Millisecond
		t.Cleanup(func() { launcherRecoveryPoll = old })
		s, f := kindFixtureM7(t)
		f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}}
		f.failLauncherRefresh = true
		gate := make(chan struct{})
		t.Cleanup(func() { close(gate) })
		done := make(chan MainChatFitResult, 1)
		go func() {
			done <- s.WaitMainChatLauncher(context.Background(), "server", "wrap", 250*time.Millisecond)
		}()
		waitForT5(t, "first failed refresh", func() bool {
			for _, call := range launcherListCallsM7(f) {
				if call["refresh"] == true {
					return true
				}
			}
			return false
		})
		f.mu.Lock()
		f.launcherGate = gate
		f.mu.Unlock()
		select {
		case r := <-done:
			if r.Fit != MainChatGone || r.DiscoveryErr == nil || !strings.Contains(r.DiscoveryErr.Error(), "launcher refresh failed") {
				t.Fatalf("budget cutoff overwrote earlier refresh failure: %+v", r)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("waitMainChatLauncher did not return at budget expiry")
		}
	})

	t.Run("returns_deadline_when_first_refresh_hangs", func(t *testing.T) {
		s, f := kindFixtureM7(t)
		f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}}
		gate := make(chan struct{})
		t.Cleanup(func() { close(gate) })
		f.launcherGate = gate
		r := s.WaitMainChatLauncher(context.Background(), "server", "wrap", 50*time.Millisecond)
		if r.Fit != MainChatGone || !errors.Is(r.DiscoveryErr, context.DeadlineExceeded) {
			t.Fatalf("hanging first refresh = %+v, want DeadlineExceeded", r)
		}
	})
}

func TestMainChatLauncherIncompleteRefreshDoesNotCountAsRecovery(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	s, f := kindFixtureM7(t)
	// An older node, or a response whose shell entries are all hidden, may contain only managed/built-in entries.
	// Those entries can be explicit substitutes, but they do not prove that the requested shell alias is back.
	f.launcherList = []proto.Launcher{{Name: "managed", Source: "persona"}}
	r := s.MainChatFitState(context.Background(), "server", "wrap", true)
	if r.Fit != MainChatGone || !r.Transient {
		t.Fatalf("incomplete forced catalog released the original send: %+v", r)
	}
}

func TestMainChatLauncherUsesCatalogFromWithinRecoveryBudget(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	// A 250 ms second makes WaitSeconds 2 a 500 ms budget; a poll longer than that leaves one fresh read in it.
	shortenM7(t, &launcherRecoverySecond, 250*time.Millisecond)
	budget := 2 * launcherRecoverySecond
	shortenM7(t, &launcherRecoveryPoll, 2*time.Second)
	s, f := kindFixtureM7(t)
	setLauncherRecoveryM7(f, 2, map[string][]string{"wrap": {"claude"}})
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}}
	params := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5"}
	type result struct {
		note string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		note, err := s.FinishMainChatModel(context.Background(), "server", "assistant", params, false)
		done <- result{note: note, err: err}
	}()
	fresh := func() bool {
		for _, call := range launcherListCallsM7(f) {
			if call["refresh"] == true {
				return true
			}
		}
		return false
	}
	deadline := time.NewTimer(500 * time.Millisecond)
	poll := time.NewTicker(2 * time.Millisecond)
	defer deadline.Stop()
	defer poll.Stop()
	for !fresh() {
		select {
		case <-deadline.C:
			t.Fatal("recovery did not make a fresh discovery at the start of its budget")
		case <-poll.C:
		}
	}
	// Any discovery after the recovery budget now fails. The fresh catalog obtained inside the budget must still be
	// enough to select the explicit fallback; an additional post-deadline read would instead return this error.
	f.mu.Lock()
	f.failLauncherRefresh = true
	f.mu.Unlock()
	select {
	case got := <-done:
		if got.err != nil || params["launcher"] != "claude" || !strings.Contains(got.note, "claude") {
			t.Fatalf("post-budget discovery displaced the in-budget catalog: params %v, note %q, err %v", params, got.note, got.err)
		}
	case <-time.After(budget + time.Second):
		t.Fatal("recovery did not finish within its budget")
	}
}

func TestMainChatLauncherUsesOnlyConfiguredOrderedFallbacks(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	s, f := kindFixtureM7(t)
	setLauncherRecoveryM7(f, 1, map[string][]string{"wrap": {"cx", "unhealthy", "custom-b", "claude"}})
	f.launcherList = []proto.Launcher{
		{Name: "cx", Agent: "codex"},
		{Name: "unhealthy"},
		{Name: "custom-b"},
	}
	f.agentModels["custom-b"] = []proto.AgentModel{{ID: "claude-opus-5-5"}}
	s.RecordHealth(context.Background(), "server", "unhealthy", HealthResult{Err: "signed out", Source: HealthSourceCheck})
	params := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5"}
	note, err := s.FinishMainChatModel(context.Background(), "server", "assistant", params, false)
	if err != nil || params["launcher"] != "custom-b" || params["model"] != "claude-opus-5-5" || !strings.Contains(note, "custom-b") {
		t.Fatalf("ordered fallback: params %v, note %q, err %v", params, note, err)
	}
}

func TestMainChatLauncherWithoutRecoveryConfigRefusesInsteadOfUsingDefault(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	s, f := kindFixtureM7(t)
	setLauncherRecoveryM7(f, 1, nil)
	// Both another Claude launcher and built-in claude are usable, but neither was approved as a substitute.
	f.launcherList = []proto.Launcher{{Name: "custom-b"}}
	params := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5"}
	note, err := s.FinishMainChatModel(context.Background(), "server", "assistant", params, false)
	if err == nil || !strings.Contains(err.Error(), "wrap") || note != "" {
		t.Fatalf("missing terminal refusal: params %v, note %q, err %v", params, note, err)
	}
	if params["launcher"] != "wrap" || params["model"] != "claude-opus-5-5" {
		t.Fatalf("refusal changed the resolved binding: %v", params)
	}
}

func TestMainChatIncompatibleLauncherDoesNotWaitForDiscovery(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	s, _ := mainChatFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	params := map[string]any{"launcher": "cc-relay"}
	_, err := s.FinishMainChatModel(ctx, "server", "assistant", params, false)
	if err == nil || errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "cc-relay") {
		t.Fatalf("incompatible launcher waited or lost its refusal: %v", err)
	}
}

func TestMainChatLauncherRecoveryHonorsCancellation(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	s, f := kindFixtureM7(t)
	setLauncherRecoveryM7(f, 30, map[string][]string{"wrap": {"claude"}})
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	params := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5"}
	done := make(chan error, 1)
	go func() {
		_, err := s.FinishMainChatModel(ctx, "server", "assistant", params, false)
		done <- err
	}()
	waitForT5(t, "the first fresh discovery", func() bool {
		for _, call := range launcherListCallsM7(f) {
			if call["refresh"] == true {
				return true
			}
		}
		return false
	})
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation left launcher recovery blocked")
	}
	if params["launcher"] != "wrap" {
		t.Fatalf("cancellation selected a substitute: %v", params)
	}
}

func TestMainChatLauncherFallbackDiscoveryHonorsCancellation(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	s, f := kindFixtureM7(t)
	setLauncherRecoveryM7(f, 1, map[string][]string{"wrap": {"claude"}})
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type fallbackLookup struct{}
	ctx = context.WithValue(ctx, fallbackLookup{}, true)
	var lookedUp atomic.Bool
	f.mu.Lock()
	f.onLauncherModels = func(callCtx context.Context, name string) {
		if name == "claude" && callCtx.Value(fallbackLookup{}) == true {
			lookedUp.Store(true)
			cancel()
		}
	}
	f.mu.Unlock()
	wanted := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5", "permission_mode": "plan"}
	params := maps.Clone(wanted)
	ctx, reported := WithLauncherNote(ctx)
	note, err := s.FinishMainChatModel(ctx, "server", "assistant", params, false)
	if !lookedUp.Load() {
		t.Fatal("the configured fallback never reached model discovery")
	}
	if !errors.Is(err, context.Canceled) || note != "" || *reported != "" {
		t.Fatalf("fallback discovery cancellation returned note %q, error %v", note, err)
	}
	if !maps.Equal(params, wanted) {
		t.Fatalf("cancellation changed the requested launch: %v", params)
	}
}

func TestLauncherRecoveryWaitDefaultsAndIsBounded(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	productionWaitM7(t, &launcherRecoverySecond)
	s, f := kindFixtureM7(t)
	if wait, _ := s.LauncherRecovery(context.Background(), "server", "wrap"); wait != 30*time.Second {
		t.Fatalf("default wait = %s", wait)
	}
	setLauncherRecoveryM7(f, 999, nil)
	if wait, _ := s.LauncherRecovery(context.Background(), "server", "wrap"); wait != 2*time.Minute {
		t.Fatalf("configured wait was not capped: %s", wait)
	}
}

func TestMainChatLauncherAllowsExplicitDefaultFallback(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	s, f := kindFixtureM7(t)
	setLauncherRecoveryM7(f, 1, map[string][]string{"wrap": {"claude"}})
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}}
	params := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5"}
	note, err := s.FinishMainChatModel(context.Background(), "server", "assistant", params, false)
	if err != nil || params["launcher"] != "claude" || params["model"] != "claude-opus-5-5" || !strings.Contains(note, "claude") {
		t.Fatalf("explicit default fallback: params %v, note %q, err %v", params, note, err)
	}
}

func TestMissingShellCodexUsesLastSeenAgentKindForFallback(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	s, f := kindFixtureM7(t)
	setLauncherRecoveryM7(f, 1, map[string][]string{"shell-codex": {"custom-b", "cx"}})
	f.launcherList = []proto.Launcher{{Name: "custom-b"}, {Name: "cx", Agent: "codex"}}
	s.models.ZshrcMu.Lock()
	s.models.Zshrc = map[string][]proto.Launcher{"server": {{Name: "shell-codex", Agent: "codex", Source: "zshrc"}}}
	s.models.ZshrcSync = map[string]LauncherSync{}
	s.models.ZshrcMu.Unlock()
	params := map[string]any{"launcher": "shell-codex", "model": "gpt-5"}
	note, err := s.FinishMainChatModel(context.Background(), "server", "assistant", params, false)
	if err != nil || params["launcher"] != "cx" || !strings.Contains(note, "cx") {
		t.Fatalf("missing shell Codex was treated as Claude: params %v, note %q, err %v", params, note, err)
	}
}

func TestMissingLauncherWithUnknownKindDoesNotUseFallback(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	s, f := kindFixtureM7(t)
	s.models.ZshrcMu.Lock()
	s.models.Zshrc = nil // no successful discovery has established the disappeared launcher's agent
	s.models.ZshrcSync = nil
	s.models.ZshrcMu.Unlock()
	setLauncherRecoveryM7(f, 1, map[string][]string{"wrap": {"claude", "cx"}})
	f.launcherList = []proto.Launcher{{Name: "custom-b"}, {Name: "cx", Agent: "codex"}}
	params := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5"}
	note, err := s.FinishMainChatModel(context.Background(), "server", "assistant", params, false)
	if err == nil || note != "" || params["launcher"] != "wrap" || params["model"] != "claude-opus-5-5" {
		t.Fatalf("unknown original kind selected a fallback: params %v, note %q, err %v", params, note, err)
	}
}
