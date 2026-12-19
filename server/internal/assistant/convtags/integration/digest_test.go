package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/modapi"
)

func workspaceCompiled() bool {
	return slices.ContainsFunc(kernel.Builtin(), func(m modapi.Module) bool { return m.Info().ID == "task-workspace" })
}
func digestManager(t *testing.T, st assistant.Store) *assistant.Service {
	t.Helper()
	n := g.Inventory("server", g.Main, g.Other)
	return assistant.New(assistant.Options{Hub: g.ObservedHub{Hub: n}, Store: func() assistant.Store { return st }, ModulesOff: assistant.ReadModuleSwitch(t.Context(), st, t.Logf)})
}
func digestHTTP(t *testing.T, ctx context.Context, s *assistant.Service, method string, minutes, status int) {
	t.Helper()
	body := ""
	if method == http.MethodPut {
		body = g.JSON(t, map[string]int{"digest_window_minutes": minutes})
	}
	r := g.HTTP(ctx, s, "full", method, g.Attention, body)
	if r.Code != status {
		t.Fatalf("%s attention prefs = %d, want %d: %s", method, r.Code, status, r.Body)
	}
	if status == 200 {
		var v modapi.WorkspaceAttentionPrefs
		if json.Unmarshal(r.Body.Bytes(), &v) != nil || v.DigestWindowMinutes != minutes {
			t.Fatalf("%s attention prefs = %s, want %d", method, r.Body, minutes)
		}
	}
}

// The observer reads the public preference at the very first settings notification, before later snapshots.
// All four schedules leave the authoritative side row to its only writer, never to the group commit.
func TestProfileGroupWritersMovePreservesDigest(t *testing.T) {
	if !workspaceCompiled() {
		t.Skip("task-workspace not compiled")
	}
	for _, order := range g.DigestOrders() {
		t.Run(string(order), func(t *testing.T) {
			st := new(g.CompositeStore)
			g.Seed(t, st, "server")
			g.SeedSideRows(t, st)
			s, other := digestManager(t, st), digestManager(t, st)
			ctx := t.Context()
			digestHTTP(t, ctx, s, "GET", 60, 200)
			p, check := order.Arm(t, st, nil, func(local bool) {
				target := other
				if local {
					target = s
				}
				digestHTTP(t, ctx, target, "PUT", 120, 200)
			})
			p.OnSettings = func(ctx context.Context) {
				if order == g.Unreadable {
					digestHTTP(t, ctx, s, "GET", 0, 503)
					st.FailSettings(nil)
				} else {
					digestHTTP(t, ctx, s, "GET", 120, 200)
				}
			}
			p.Edit(t, s, http.MethodPut, g.Move, g.Trip, 200, true)
			check()
			digestHTTP(t, ctx, s, "GET", 120, 200)
		})
	}
}

// Start the HTTP preference read on a fresh Service so its very first snapshot hits the store.
func TestProfileGroupWritersHeldDigestRead(t *testing.T) {
	if !workspaceCompiled() {
		t.Skip("task-workspace not compiled")
	}
	for _, run := range g.HeldReads() {
		t.Run(run.Name, func(t *testing.T) {
			st := new(g.CompositeStore)
			g.Seed(t, st, "server")
			g.SeedSideRows(t, st)
			s := digestManager(t, st)
			ctx := run.Arm(t, st, s).Context(t.Context())
			status := http.StatusServiceUnavailable
			if run.Recovered {
				status = http.StatusOK
			}
			digestHTTP(t, ctx, s, http.MethodGet, run.Minutes, status)
			st.FailKey(g.DigestRow, nil)
			digestHTTP(t, t.Context(), s, http.MethodGet, run.Minutes, http.StatusOK)
			if got := g.JSON(t, profile(t, st).ConversationGroups); got != run.Groups {
				t.Fatalf("committed groups %s, want %s", got, run.Groups)
			}
		})
	}
}
