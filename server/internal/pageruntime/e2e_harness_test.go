package pageruntime

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
)

// TestPageRuntimeE2EHarness starts a throwaway local HTTP server serving published
// and preview HTML pages with InlineScript injected plus mocked __state/* and
// __persona/* endpoints for scripts/test/page_runtime_e2e.mjs.
// Skipped during ordinary `go test` unless PERSONA_PAGERUNTIME_E2E_HARNESS=1 is set.
func TestPageRuntimeE2EHarness(t *testing.T) {
	if os.Getenv("PERSONA_PAGERUNTIME_E2E_HARNESS") != "1" {
		t.Skip("set PERSONA_PAGERUNTIME_E2E_HARNESS=1 (used by scripts/test/page_runtime_e2e.mjs)")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	var (
		mu          sync.Mutex
		stopCh      = make(chan struct{})
		stopOnce    sync.Once
		sessionHits = map[string]int{}
		store       = map[string]map[string]any{}
		signedOut   = map[string]bool{}
	)

	renderPage := func(title, ns, basePath string, preview bool, extraHead, body string) string {
		return "<!doctype html><html><head><meta charset=\"utf-8\"><title>" + title + "</title>" +
			InlineScript(ns, basePath, preview) + extraHead +
			"</head><body>" + body + "</body></html>"
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/__ctrl/stop", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		stopOnce.Do(func() { close(stopCh) })
	})
	mux.HandleFunc("/__ctrl/stats", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"session_hits": sessionHits})
	})

	serveState := func(pageID string, defaultOwner bool, isPreview bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Header.Get("X-Persona-State") != "1" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": "OWNER_REQUIRED", "error": "missing header"})
				return
			}
			tail := strings.TrimPrefix(r.URL.Path, "/s/"+pageID+"/")
			if isPreview {
				tail = strings.TrimPrefix(r.URL.Path, "/p/"+pageID+"/")
			}

			mu.Lock()
			defer mu.Unlock()
			isOwner := isPreview || (defaultOwner && !signedOut[pageID])

			switch {
			case tail == "__state/_session" && r.Method == http.MethodGet:
				sessionHits[pageID]++
				mode := "visitor"
				if isPreview {
					mode = "preview"
				} else if isOwner {
					mode = "owner"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"mode":           mode,
					"canWriteMine":   isOwner,
					"canWritePublic": isOwner,
				})
				return
			case tail == "__persona/logout" && r.Method == http.MethodPost:
				signedOut[pageID] = true
				w.WriteHeader(http.StatusNoContent)
				return
			case strings.HasPrefix(tail, "__state/") && strings.HasSuffix(tail, "/item"):
				parts := strings.Split(tail, "/")
				if len(parts) != 3 {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				scope := parts[1]
				key := r.URL.Query().Get("key")
				fullKey := pageID + ":" + scope + ":" + key
				switch r.Method {
				case http.MethodGet:
					if scope == "mine" && !isOwner {
						w.WriteHeader(http.StatusForbidden)
						_ = json.NewEncoder(w).Encode(map[string]any{"code": "OWNER_REQUIRED"})
						return
					}
					item, ok := store[fullKey]
					if !ok {
						w.WriteHeader(http.StatusNotFound)
						_ = json.NewEncoder(w).Encode(map[string]any{"code": "KEY_NOT_FOUND"})
						return
					}
					_ = json.NewEncoder(w).Encode(item)
					return
				case http.MethodPut:
					if !isOwner {
						w.WriteHeader(http.StatusForbidden)
						_ = json.NewEncoder(w).Encode(map[string]any{"code": "OWNER_REQUIRED"})
						return
					}
					var req struct {
						Value any `json:"value"`
					}
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						w.WriteHeader(http.StatusBadRequest)
						_ = json.NewEncoder(w).Encode(map[string]any{"code": "INVALID_VALUE"})
						return
					}
					rev := 1
					if prev, ok := store[fullKey]; ok {
						if pr, ok := prev["rev"].(int); ok {
							rev = pr + 1
						}
					}
					item := map[string]any{
						"key":        key,
						"scope":      scope,
						"value":      req.Value,
						"rev":        rev,
						"bytes":      len(fmt.Sprintf("%v", req.Value)),
						"updated_at": "2026-12-09T00:00:00Z",
					}
					store[fullKey] = item
					_ = json.NewEncoder(w).Encode(item)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "NOT_FOUND"})
		}
	}

	// Pre-populate one public-read item on page-a so visitor reads succeed.
	store["page-a:public-read:greeting"] = map[string]any{
		"key":        "greeting",
		"scope":      "public-read",
		"value":      map[string]any{"text": "hello visitors"},
		"rev":        1,
		"bytes":      25,
		"updated_at": "2026-12-09T00:00:00Z",
	}

	mux.HandleFunc("/s/page-a/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/__state/") || strings.Contains(r.URL.Path, "/__persona/") {
			serveState("page-a", false, false)(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(renderPage("Page A", Namespace("art_page_a"), "/s/page-a/", false, "", "<h1>Page A (Visitor)</h1>")))
	})
	mux.HandleFunc("/s/page-b/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/__state/") || strings.Contains(r.URL.Path, "/__persona/") {
			serveState("page-b", true, false)(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(renderPage("Page B", Namespace("art_page_b"), "/s/page-b/", false, "", "<h1>Page B (Owner)</h1>")))
	})
	mux.HandleFunc("/s/page-optout/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/__state/") || strings.Contains(r.URL.Path, "/__persona/") {
			serveState("page-optout", false, false)(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(renderPage("Page OptOut", Namespace("art_page_optout"), "/s/page-optout/", false,
			`<meta name="persona-login-badge" content="off">`, "<h1>Page Opt-Out</h1>")))
	})
	mux.HandleFunc("/s/page-plain/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/__state/") || strings.Contains(r.URL.Path, "/__persona/") {
			serveState("page-plain", false, false)(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(renderPage("Page Plain", Namespace("art_page_plain"), "/s/page-plain/", false, "", "<h1>Plain Page</h1>")))
	})
	mux.HandleFunc("/p/prev-a/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/__state/") {
			serveState("prev-a", true, true)(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(renderPage("Preview A", PreviewNamespace("prev-a"), "/p/prev-a/", true, "", "<h1>Preview A</h1>")))
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	origin := "http://" + ln.Addr().String()
	readyJSON, _ := json.Marshal(map[string]any{
		"origin":    origin,
		"ctrl_url":  origin + "/__ctrl",
		"min_bytes": MinifiedSize(),
	})
	fmt.Printf("HARNESS_READY %s\n", readyJSON)
	<-stopCh
}
