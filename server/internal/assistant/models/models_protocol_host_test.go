package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestProviderProtocolProbe(t *testing.T) {
	for _, api := range []string{"messages", "responses", "chat"} {
		t.Run(api, func(t *testing.T) {
			var gotPath, gotKey string
			var payload map[string]any
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath, gotKey = r.URL.Path, r.Header.Get("x-api-key")
				// Responses and Chat Completions send Bearer alone; a Messages probe's header depends on its auth.
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/messages") &&
					(r.Header.Get("Authorization") != "Bearer "+fakeKey || gotKey != "") {
					t.Errorf("method or auth: %s %q %q", r.Method, r.Header.Get("Authorization"), gotKey)
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				if strings.HasSuffix(r.URL.Path, "/chat/completions") {
					if r.Header.Get("Accept") != "text/event-stream" {
						t.Errorf("accept: %s", r.Header.Get("Accept"))
					}
					_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"pong\"},\"finish_reason\":\"stop\"}]}\n\n"))
				}
				if strings.HasSuffix(r.URL.Path, "/responses") {
					if r.Header.Get("Accept") != "text/event-stream" {
						t.Errorf("accept: %s", r.Header.Get("Accept"))
					}
					_, _ = w.Write([]byte("data: {\"type\":\"response.completed\"}\n\n"))
				}
			}))
			defer gw.Close()
			s, mux := launcherTestService(t)
			in := ProbeInput{BaseURL: gw.URL + "/team/v1", APIKey: fakeKey, Model: "m", API: api}
			out := s.ProviderTest(i18n.With(context.Background(), i18n.En), in)
			path := api
			if api == "chat" {
				path = "chat/completions"
			}
			if out["ok"] != true || gotPath != "/team/v1/"+path || payload["model"] != "m" {
				t.Fatalf("out=%v path=%s body=%v", out, gotPath, payload)
			}
			if api == "chat" && (payload["stream"] != true || !strings.Contains(jsonText(payload["messages"]), "ping")) {
				t.Fatalf("chat body: %v", payload)
			}
			if api == "responses" && (payload["stream"] != true || !strings.Contains(jsonText(payload["input"]), "ping") ||
				!strings.Contains(jsonText(payload["input"]), `"role":"developer"`)) { // as the real calls send their system prompt
				t.Fatalf("body: %v", payload)
			}
			if api == "messages" && (payload["max_tokens"] != float64(1) || !strings.Contains(jsonText(payload["messages"]), "ping")) {
				t.Fatalf("body: %v", payload)
			}
			if api == "chat" {
				status, body := launcherCall(t, mux, "POST", "/api/v1/launchers", fmt.Sprintf(`{"name":"chat","kind":"api","api":"chat","base_url":%q,"model":"m","api_key":%q}`, gw.URL+"/team", fakeKey))
				if status != http.StatusOK && status != http.StatusCreated {
					t.Fatalf("save: %d %s", status, body)
				}
				if out := s.ProviderTest(i18n.With(context.Background(), i18n.En), ProbeInput{Name: "chat"}); out["ok"] != true || gotPath != "/team/v1/chat/completions" {
					t.Fatalf("stored chat: %v %s", out, gotPath)
				}
			}
			if api == "responses" {
				_, body := launcherCall(t, mux, "POST", "/api/v1/launchers", fmt.Sprintf(`{"name":"resp","kind":"api","api":"responses","base_url":%q,"model":"m","api_key":%q}`, gw.URL+"/team", fakeKey))
				if out := s.ProviderTest(i18n.With(context.Background(), i18n.En), ProbeInput{Name: "resp"}); out["ok"] != true || gotPath != "/team/v1/responses" {
					t.Fatalf("stored: %v %s %s", out, gotPath, body)
				}
				// Tested as Messages it sends what the stored method (empty: x-api-key) would launch with.
				if out := s.ProviderTest(i18n.With(context.Background(), i18n.En), ProbeInput{Name: "resp", API: "messages"}); out["ok"] != true || gotPath != "/team/v1/messages" || gotKey != fakeKey {
					t.Fatalf("override: %v %s %q", out, gotPath, gotKey)
				}
			}
		})
	}
}

func TestProviderProtocolPreset(t *testing.T) {
	var path string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\"}\n\n"))
	}))
	defer gw.Close()
	s, hub, _ := modelService(t)
	hub.presets = []LauncherPreset{{ID: "team/api", Kind: "api", API: "responses", BaseURL: gw.URL + "/prefix", Model: "example"}}
	out := s.ProviderTest(i18n.With(context.Background(), i18n.En), ProbeInput{Preset: "team/api"})
	if out["ok"] != true || path != "/prefix/v1/responses" || out["model"] != "example" {
		t.Fatalf("%v path=%s", out, path)
	}
}

func TestResponsesProbeRejectsUnfinishedStreams(t *testing.T) {
	for _, body := range []string{
		`data: {"type":"response.failed"}` + "\n\n",
		`data: {"type":"response.incomplete"}` + "\n\n",
		`{"error":"not a stream"}`,
		`data: {"type":"response.created"}` + "\n\n",
	} {
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
		s, _ := launcherTestService(t)
		out := s.ProviderTest(i18n.With(context.Background(), i18n.En), ProbeInput{BaseURL: gw.URL, Model: "m", API: "responses"})
		gw.Close()
		if out["ok"] != false || out["error"] == nil {
			t.Fatalf("body %s: %v", body, out)
		}
	}
}

// The probe passes exactly the Responses streams the runtime reads to a reply: both frame events with ai.SSEEvents, so
// an event split over data lines, or events sent one data line each without a blank line between, read the same.
func TestResponsesProbeReadsStreamsLikeTheRuntime(t *testing.T) {
	delta := `data: {"type":"response.output_text.delta","delta":"hi"}`
	for name, c := range map[string]struct {
		body string
		ok   bool
	}{
		"completed over two data lines":    {delta + "\n\n" + "data: {\"type\":\n" + "data: \"response.completed\"}\n\n", true},
		"no blank line between events":     {delta + "\n" + `data: {"type":"response.completed"}` + "\n", true},
		"cut before the terminal event":    {delta + "\n\n", false},
		"failed without a blank line":      {delta + "\n" + `data: {"type":"response.failed"}` + "\n", false},
		"completed after failed, no blank": {delta + "\n" + `data: {"type":"response.failed"}` + "\n" + `data: {"type":"response.completed"}`, false},
		"completed after a comment and id": {": ping\n\n" + delta + "\n\nid: 2\n" + `data: {"type":"response.completed"}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ResponsesProbeCompleted(strings.NewReader(c.body)); got != c.ok {
				t.Errorf("probe ok %v, want %v", got, c.ok)
			}
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(c.body)) }))
			defer gw.Close()
			_, err := ai.New(ai.Config{API: "responses", BaseURL: gw.URL, APIKey: "k", Model: "m"}).Chat(context.Background(),
				ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "a"}}})
			if (err == nil) != c.ok {
				t.Errorf("runtime err %v, want ok %v", err, c.ok)
			}
		})
	}
}

func TestProviderProbeFailureClasses(t *testing.T) {
	for status, code := range map[int]string{401: "auth", 403: "auth", 404: "not_found", 405: "wrong_protocol", 415: "wrong_protocol"} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
			defer gw.Close()
			s, _ := launcherTestService(t)
			out := s.ProviderTest(i18n.With(context.Background(), i18n.En), ProbeInput{BaseURL: gw.URL, Model: "m", API: "responses"})
			if out["ok"] != false || out["code"] != code {
				t.Fatalf("%v", out)
			}
		})
	}
}

func TestProviderDiscoveryPaginationAndWindows(t *testing.T) {
	for _, kind := range []string{"after_id", "cursor", "page_token", "pageToken", "page", "next-number", "link", "links"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/prefix/v1/model-capabilities" { // asked once the list is read; none here
					http.NotFound(w, r)
					return
				}
				calls++
				if r.URL.Path != "/prefix/v1/models" {
					t.Errorf("path: %s", r.URL.Path)
				}
				if calls == 1 {
					page := map[string]any{"data": []any{
						map[string]any{"id": "claude-opus-4-8", "context_window": 123, "owned_by": " first "},
						map[string]any{"id": "own"},
					}}
					switch kind {
					case "after_id":
						page["has_more"], page["last_id"] = true, "own"
					case "cursor":
						page["next_cursor"] = "a+b"
					case "page_token":
						page["next_page_token"] = "a+b"
					case "pageToken":
						page["nextPageToken"] = "a+b"
					case "page":
						page["next_page"] = 2
					case "next-number":
						page["next"] = 2
						page["links"] = []any{}
					case "link":
						page["next"] = "?cursor=a%2Bb"
					case "links":
						page["links"] = map[string]string{"next": "?cursor=a%2Bb"}
					}
					_ = json.NewEncoder(w).Encode(page)
					return
				}
				key, value := kind, "a+b"
				if kind == "after_id" {
					value = "own"
				}
				if kind == "link" || kind == "links" {
					key = "cursor"
				}
				if kind == "page" || kind == "next-number" {
					key, value = "page", "2"
				}
				if r.URL.Query().Get(key) != value {
					t.Errorf("query: %s", r.URL.RawQuery)
				}
				_, _ = w.Write([]byte(`{"data":[{"id":"own","max_model_len":64000,"owned_by":"second"},{"id":"other","context_length":32768,"owned_by":42}]}`))
			}))
			defer gw.Close()
			s, _ := launcherTestService(t)
			out := s.ProviderDiscover(i18n.With(context.Background(), i18n.En), ProbeInput{BaseURL: gw.URL + "/prefix"})
			models, ok := out["models"].([]proto.ProviderModel)
			if !ok || out["error"] != nil || calls != 2 || len(models) != 3 {
				t.Fatalf("%v calls=%d", out, calls)
			}
			if models[0].ContextWindow != 1000000 || models[1].ContextWindow != 64000 || models[2].ContextWindow != 32768 {
				t.Fatalf("models: %+v", models)
			}
			if models[0].OwnedBy != "first" || models[1].OwnedBy != "second" || models[2].OwnedBy != "" {
				t.Fatalf("reported owners: %+v", models)
			}
		})
	}
}

func TestProviderDiscoveryPageLimitAndLaterFailure(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			calls := 0
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if failure && calls == 2 {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = fmt.Fprintf(w, `{"data":["m"],"next_cursor":%q}`, fmt.Sprint(calls))
			}))
			defer gw.Close()
			s, _ := launcherTestService(t)
			out := s.ProviderDiscover(i18n.With(context.Background(), i18n.En), ProbeInput{BaseURL: gw.URL})
			if out["error"] == nil || len(out["models"].([]proto.ProviderModel)) != 1 {
				t.Fatalf("%v", out)
			}
			if failure && (calls != 2 || out["code"] != "auth") || !failure && calls != 100 {
				t.Fatalf("calls=%d out=%v", calls, out)
			}
		})
	}
}

func TestProviderDiscoveryRejectsUnsafeOrRepeatedPagination(t *testing.T) {
	for name, page := range map[string]string{
		"cross-origin":   `{"data":["m"],"next":"https://other.example.com/v1/models?cursor=1"}`,
		"cross-path":     `{"data":["m"],"next":"/v1/other?cursor=1"}`,
		"missing-cursor": `{"data":["m"],"has_more":true}`,
		"repeated":       `{"data":["m"],"next_cursor":"same"}`,
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; _, _ = w.Write([]byte(page)) }))
			defer gw.Close()
			s, _ := launcherTestService(t)
			out := s.ProviderDiscover(i18n.With(context.Background(), i18n.En), ProbeInput{BaseURL: gw.URL})
			if out["error"] == nil || calls > 2 || len(out["models"].([]proto.ProviderModel)) != 1 {
				t.Fatalf("%v calls=%d", out, calls)
			}
		})
	}
}

func TestChatProbeMultilineEvents(t *testing.T) {
	for _, ending := range []string{"\n", "\r\n"} {
		for _, tc := range []struct {
			name, body string
			ok         bool
		}{
			{"answer", "data: {\ndata: \"choices\": [{\"index\": 0,\ndata: \"delta\": {\"content\": \"pong\"},\ndata: \"finish_reason\": \"stop\"}]}\n\ndata: [DONE]\n\n", true},
			{"refusal", "data: {\ndata: \"choices\": [{\"delta\": {\"refusal\": \"No\"}}]}\n\ndata: [DONE]\n\n", false},
			{"empty", "data: {\ndata: \"choices\": [{\"finish_reason\": \"stop\"}]}\n\ndata: [DONE]\n\n", false},
			{"error after answer", "data: {\ndata: \"choices\": [{\"delta\": {\"content\": \"pong\"}, \"finish_reason\": \"stop\"}]}\n\ndata: {\ndata: \"error\": {\"message\": \"failed\"}}\n\n", false},
		} {
			t.Run(fmt.Sprintf("%q/%s", ending, tc.name), func(t *testing.T) {
				gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte(strings.ReplaceAll(tc.body, "\n", ending)))
				}))
				defer gw.Close()
				s, _ := launcherTestService(t)
				out := s.ProviderTest(i18n.With(context.Background(), i18n.En), ProbeInput{BaseURL: gw.URL, Model: "m", API: "chat"})
				if out["ok"] != tc.ok {
					t.Fatalf("probe: %v", out)
				}
			})
		}
	}
}

func TestChatProviderDiscovery(t *testing.T) {
	var report string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/prefix/v1/model-capabilities" { // the report about the protocol the provider speaks
			report = r.URL.RawQuery + "|" + r.Header.Get("Authorization")
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/prefix/v1/models" || r.Header.Get("Authorization") != "Bearer "+fakeKey {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"local-model","max_model_len":32000}]}`))
	}))
	defer gw.Close()
	s, _ := launcherTestService(t)
	out := s.ProviderDiscover(i18n.With(context.Background(), i18n.En), ProbeInput{BaseURL: gw.URL + "/prefix/v1", API: "chat", APIKey: fakeKey})
	models, ok := out["models"].([]proto.ProviderModel)
	if !ok || out["error"] != nil || len(models) != 1 || models[0].ID != "local-model" || models[0].ContextWindow != 32000 {
		t.Fatalf("%v", out)
	}
	if report != "protocol=chat_completions|Bearer "+fakeKey {
		t.Fatalf("capability report asked as %q", report)
	}
}
