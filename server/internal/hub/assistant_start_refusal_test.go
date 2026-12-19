package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// An extension that starts conversations for the owner (a chat app's /agent) relays a start the node refused into the
// chat (#27898). Through the hub and the real manager it gets what it needs for that: 409, the node's code, the hub's
// sentence in the request's language naming the computer and what to do there, and machine_name; the node's own words,
// which can name a profile's path, only in detail. A code the hub does not word keeps the node's words in error and
// has no detail (nor machine_name), so a relay can tell the two apart.
func TestAnExtensionsStartRefusedByTheNodeCarriesItsCodeAndReason(t *testing.T) {
	const profile = "/home/me/.persona/claude-profiles/p1"
	for _, tc := range []struct {
		code, raw string
		data      map[string]any
		worded    []string // what the hub's sentence says besides the computer
	}{
		{proto.TurnErrorNotLoggedIn,
			"the new conversation's dedicated Claude Code profile is not signed in; on this computer run CLAUDE_CONFIG_DIR='" + profile + "' claude and sign in",
			map[string]any{"delivered": "none", "retryable": false, "launcher": "claude"}, []string{"Claude Code"}},
		{proto.CodeClaudeNotLoggedIn,
			`Claude Code for launcher "claude" is not signed in on this computer; run ` + "`claude auth login`" + ` in a terminal using that launcher/profile, then start the agent again. Nothing was started.`,
			map[string]any{"delivered": "none", "retryable": false, "launcher": "claude", "config_dir": profile}, []string{"claude auth login"}},
		{proto.CodeCodexNotLoggedIn, "Codex stopped on its sign-in screen", map[string]any{"delivered": "none"}, []string{"codex login"}},
		{proto.CodeAgentStartStalled, "the agent opened but its session never showed up in " + profile, nil, nil},
	} {
		t.Run(tc.code, func(t *testing.T) {
			h, n := conversationsHub(t)
			n.m.setName("Studio")
			raw, _ := json.Marshal(tc.data)
			n.mu.Lock()
			n.startErr = func(map[string]any) error {
				refusal := &rpc.Error{Code: tc.code, Message: tc.raw}
				if tc.data != nil {
					refusal.Data = raw
				}
				return refusal
			}
			n.mu.Unlock()
			start := h.startConversationOnce()
			for _, lang := range []i18n.Lang{"", i18n.En, i18n.ZhHans, i18n.Ja} {
				r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations",
					strings.NewReader(`{"prompt":"look into it","purpose":"lark.agent","report_tasks":true,"machine_id":"server"}`))
				if lang != "" {
					r.Header.Set("Accept-Language", string(lang))
				}
				r = r.WithContext(context.WithValue(r.Context(), principalKey{}, principal{
					ID: "extension:chat", Role: roleExtension, Extension: "chat", Manager: assistantwire.AssistantID}))
				w := httptest.NewRecorder()
				start(w, r)
				var out map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
					t.Fatalf("%q: %d %s", lang, w.Code, w.Body)
				}
				said, _ := out["error"].(string)
				if w.Code != http.StatusConflict || out["code"] != tc.code {
					t.Fatalf("%q: %d %v", lang, w.Code, out)
				}
				if tc.worded == nil {
					if said != tc.raw || out["detail"] != nil {
						t.Fatalf("%q: a code the hub does not word keeps the node's words and no detail: %v", lang, out)
					}
					continue
				}
				want := apierr.Sentence(lang.Or(i18n.Default), tc.code, map[string]any{"machine_name": "Studio", "launcher": "claude"})
				if said != want || !strings.Contains(said, "Studio") || strings.Contains(said, profile) || out["detail"] != tc.raw ||
					out["machine_name"] != "Studio" {
					t.Fatalf("%q: error %q, want %q naming Studio, the node's words only in detail: %v", lang, said, want, out)
				}
				for _, s := range tc.worded {
					if !strings.Contains(said, s) {
						t.Fatalf("%q: %q does not say %q", lang, said, s)
					}
				}
			}
		})
	}
}
