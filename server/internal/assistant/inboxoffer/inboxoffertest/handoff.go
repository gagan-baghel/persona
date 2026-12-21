package inboxoffertest

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func CheckItemPage(t *testing.T, h http.Handler, itemID, roleHeader, roleExtension string) {
	t.Helper()
	get := func(lang, role string) (assistantwire.InboxHandoffOffers, bool) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/inbox/"+itemID, nil)
		req.Header.Set("Accept-Language", lang)
		if role != "" {
			req.Header.Set(roleHeader, role)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("GET the item: %d %s", w.Code, w.Body)
		}
		var out struct {
			CanReply *bool                             `json:"can_reply"`
			Handoff  *assistantwire.InboxHandoffOffers `json:"handoff"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.CanReply == nil || !*out.CanReply {
			t.Errorf("the item's page leaves out can_reply: %s", w.Body)
		}
		if out.Handoff == nil {
			return assistantwire.InboxHandoffOffers{}, false
		}
		return *out.Handoff, true
	}
	en, ok := get("en", "")
	if !ok {
		t.Fatal("the user's own device got no handoff")
	}
	var ids []assistantwire.InboxHandoffPresetID
	for _, p := range en.Presets {
		ids = append(ids, p.ID)
	}
	if !slices.Equal(ids, assistantwire.InboxHandoffPresetIDs) || en.Presets[0].Ask != "Summarize it, tell me what to do, and suggest a reply" {
		t.Errorf("presets %+v", en.Presets)
	}
	var targets []string
	for _, x := range en.Targets {
		targets = append(targets, string(x.MachineID)+"/"+string(x.SessionID)+" "+x.Machine)
	}
	if want := []string{"studio/agent_2 Studio", "studio/agent_1 Studio"}; !slices.Equal(targets, want) || en.More != 0 {
		t.Errorf("targets %q more %d, want %q and none more", targets, en.More, want)
	}
	if zh, _ := get("zh-Hans", ""); len(zh.Presets) != 3 || zh.Presets[0].Ask != "总结一下，告诉我要做什么，给出建议的回复" { // i18n-ignore
		t.Errorf("zh-Hans presets %+v", zh.Presets)
	}
	if _, ok := get("en", roleExtension); ok {
		t.Error("an extension reading the item learned the user's Agents")
	}
}

func ConversationRows(conversation func(string, int) proto.Session, foreign proto.Session, legacyStoppedReason string) []proto.Session {
	deleted, closed := conversation("deleted", 14), conversation("closed", 13)
	deleted.SetDeleted(true)
	closed.Status = proto.StatusOffline
	closed.Agent = "codex"
	readOnly, stopped, guest, runtime := closed, closed, closed, closed
	readOnly.SessionID, readOnly.Capabilities = "read-only", &proto.SessionCapabilities{Read: true}
	stopped.SessionID, stopped.Capabilities = "stopped", &proto.SessionCapabilities{Read: true, Send: true, StopCause: proto.StopUser}
	runtime.SessionID, runtime.SourceKind = "unknown-runtime", "runtime"
	guest.SessionID = "guest"
	guest.ReadOnlyReason = "stopped"
	legacy, silent, unknown, idle, interrupted := closed, closed, closed, closed, closed
	legacy.SessionID, legacy.ReadOnlyReason, legacy.Capabilities = "legacy", legacyStoppedReason, &proto.SessionCapabilities{Read: true, Terminal: true}
	silent.SessionID, silent.TurnErrorKind, silent.ReadOnlyReason = "silent", proto.TurnErrorStopped, "read-only"
	unknown.SessionID, unknown.Capabilities = "no-access", &proto.SessionCapabilities{}
	sendOnly := closed
	sendOnly.SessionID, sendOnly.Capabilities = "send-only", &proto.SessionCapabilities{Send: true}
	idle.SessionID, idle.Capabilities = "automatic", &proto.SessionCapabilities{Read: true, Send: true, StopCause: proto.StopIdle}
	interrupted.SessionID, interrupted.TurnErrorKind = "interrupted", proto.TurnErrorNoOutput

	track := conversation("track", 19)
	track.Cwd = filepath.Join(track.Cwd, "spaces", "health")
	track.Space = "health"
	return []proto.Session{
		conversation("notes", 0), conversation("planning", 3), conversation("research", 2), conversation("design", 1),
		conversation("main", 20), conversation("supervisor", 19), conversation("internal", 18),
		conversation("processing", 17), conversation("archived", 16), deleted, closed, track, readOnly, stopped, guest, runtime, legacy, silent, unknown, sendOnly, idle, interrupted,
		foreign,
	}
}

func CheckConversationOffers(t *testing.T, owner, other http.Handler, itemID, roleHeader, roleExtension string) {
	t.Helper()
	const picker = "?handoff_conversations=all&handoff_resume=1"
	get := func(h http.Handler, query, role string) *assistantwire.InboxHandoffOffers {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/inbox/"+itemID+query, nil)
		r.Header.Set(roleHeader, role)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct {
			Handoff     *assistantwire.InboxHandoffOffers
			Unavailable []struct {
				MachineID string `json:"machine_id"`
				SessionID string `json:"session_id"`
				Title     string `json:"title"`
				Reason    string `json:"reason"`
			} `json:"handoff_unavailable"`
		}
		if w.Code != 200 {
			t.Fatalf("GET inbox detail: %d %s", w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if query == picker && h == owner && role == "" {
			reasons := map[string]string{}
			for _, u := range out.Unavailable {
				if u.MachineID != "server" || u.Title == "" {
					t.Fatalf("missing display data %+v", u)
				}
				reasons[u.SessionID] = u.Reason
			}
			want := map[string]string{"archived": "archived", "read-only": "read_only", "stopped": "stopped", "legacy": "stopped", "silent": "stopped"}
			if !maps.Equal(reasons, want) || len(out.Unavailable) != len(want) {
				t.Fatalf("unavailable %v, want %v", reasons, want)
			}
		} else if out.Unavailable != nil {
			t.Fatalf("private explanations escaped owner picker: %+v", out.Unavailable)
		}
		return out.Handoff
	}
	check := func(out *assistantwire.InboxHandoffOffers, more int, want ...string) {
		t.Helper()
		if out == nil || out.MoreConversations == nil || *out.MoreConversations != more {
			t.Fatalf("offers %+v, want %d more conversations", out, more)
		}
		var got []string
		for _, c := range out.Conversations {
			got = append(got, string(c.MachineID)+"/"+string(c.SessionID))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("conversation offers %v, want %v", got, want)
		}
	}
	check(get(owner, "", ""), 1, "server/planning", "server/research", "server/design")
	check(get(owner, "?handoff_resume=1", ""), 1, "server/planning", "server/research", "server/design")
	check(get(owner, "?handoff_conversations=all", ""), 0, "server/planning", "server/research", "server/design", "server/notes")
	check(get(owner, picker, ""), 0, "server/automatic", "server/closed", "server/interrupted", "server/planning", "server/research", "server/design", "server/notes")
	check(get(other, picker, ""), 0, "server/other-conversation")
	if get(owner, picker, roleExtension) != nil {
		t.Fatal("extension saw the conversation picker")
	}
	check(get(other, "?handoff_conversations=all", ""), 0, "server/other-conversation")
	if got := get(owner, "?handoff_conversations=all", roleExtension); got != nil {
		t.Fatalf("extension got private session offers: %+v", got)
	}
}

type SessionChange struct {
	Name   string
	Change func(*proto.Session)
}

func QueuedChanges() []SessionChange {
	return []SessionChange{
		{"resume", nil},
		{"explicit stop", func(r *proto.Session) { r.TurnErrorKind = proto.TurnErrorStopped }},
		{"legacy stop", func(r *proto.Session) { r.ReadOnlyReason = "stopped" }},
		{"read-only reason", func(r *proto.Session) { r.ReadOnlyReason = "read only" }},
		{"lost read access", func(r *proto.Session) { r.Capabilities = &proto.SessionCapabilities{Send: true} }},
		{"read-only", func(r *proto.Session) { r.Capabilities = &proto.SessionCapabilities{Read: true} }},
		{"stopped", func(r *proto.Session) {
			r.Capabilities = &proto.SessionCapabilities{Read: true, Send: true, StopCause: proto.StopUser}
		}},
		{"space", func(r *proto.Session) { r.Space = "health" }},
		{"other manager", func(r *proto.Session) { r.Assistant = false; r.Cwd = "/example/.persona/assistant-m-abcdef" }},
		{"archived", func(r *proto.Session) { r.Archived = true }},
		{"internal", func(r *proto.Session) { r.Origin = "inbox" }},
		{"aside", func(r *proto.Session) { r.Origin = "aside" }},
		{"missing transcript row", func(r *proto.Session) { r.SessionID = "other" }},
	}
}

func FleetChanges() []SessionChange {
	return []SessionChange{
		{"resting", nil},
		{"disconnected", func(*proto.Session) {}},
		{"legacy terminal stop", func(r *proto.Session) {
			r.ReadOnlyReason = "stopped"
			r.Capabilities = &proto.SessionCapabilities{Read: true, Terminal: true}
		}},
		{"stopped without capabilities", func(r *proto.Session) { r.TurnErrorKind = proto.TurnErrorStopped }},
		{"interrupted", func(r *proto.Session) { r.Status = proto.StatusInterrupted }},
		{"user stop", func(r *proto.Session) {
			r.Capabilities = &proto.SessionCapabilities{Read: true, StopCause: proto.StopUser}
		}},
		{"automatic retirement", func(r *proto.Session) {
			r.Capabilities = &proto.SessionCapabilities{Read: true, Send: true, StopCause: proto.StopIdle}
		}},
	}
}
