// Command sandboxprogram is the extension program the extension manager's sandbox tests install from a package
// (sandboxProgram in extension_sandbox_test.go builds it once per test run). A sandboxed extension sees its package
// only, so the program goes into the package: this one is a few MiB, where the test binary itself, built with -race, is
// larger than a package may be (extension.PackageMost). PERSONA_TEST_PLUGIN says which program it is.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/rpc"
)

func main() {
	switch os.Getenv("PERSONA_TEST_PLUGIN") {
	case "boxed": // extension_sandbox_test.go and the others that install boxedPackage
		serveBoxed()
	case "eventer": // assistant.event from a real program (extension_assistant_event_test.go)
		serveEventer()
	case "speech": // a speech and transcription provider (speech_provider_test.go)
		serveSpeechProvider()
	default:
		fmt.Fprintln(os.Stderr, "sandboxprogram: unknown PERSONA_TEST_PLUGIN")
		os.Exit(2)
	}
}

// serveBoxed answers GET /probe on its HTTP side with what it may do from where it runs.
func serveBoxed() {
	ln, err := net.Listen("unix", os.Getenv("PERSONA_EXTENSION_SOCKET"))
	if err != nil {
		os.Exit(1)
	}
	var mu sync.Mutex
	var init extension.HubInfo
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hub := init
		mu.Unlock()
		oomAdj := ""
		if b, err := os.ReadFile("/proc/self/oom_score_adj"); err == nil {
			oomAdj = strings.TrimSpace(string(b))
		}
		out := map[string]any{"home": os.Getenv("HOME"), "proxy": os.Getenv("HTTPS_PROXY"), "hub_url": os.Getenv("PERSONA_HUB_URL"),
			"init_url": hub.URL, "gomemlimit": os.Getenv("GOMEMLIMIT"), "oom_score_adj": oomAdj}
		get := func(u, token string) string {
			req, _ := http.NewRequest("GET", u, nil)
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			c := &http.Client{Timeout: 10 * time.Second}
			resp, err := c.Do(req)
			if err != nil {
				return "error"
			}
			resp.Body.Close()
			return fmt.Sprint(resp.StatusCode)
		}
		out["hub"] = get(hub.URL+"/api/v1/kb-search?q=x", hub.Token)
		out["denied"] = get("http://denied.example.org/", "")
		c, err := net.DialTimeout("tcp", "192.0.2.1:80", 2*time.Second)
		if c != nil {
			c.Close()
		}
		out["dial"] = err == nil
		// An agent runtime's way to the node (permissions.agent_runtimes): its socket, and the node's own path.
		if sock := os.Getenv("PERSONA_RUNTIME_SOCKET"); sock != "" {
			out["runtime"] = askLine(sock)
		}
		if p := r.URL.Query().Get("node"); p != "" {
			out["node_direct"] = askLine(p)
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{ID: "boxed", Version: "1.0.0",
		Init: func(_ context.Context, ip extension.InitializeParams, _ *pserve.Hub) (map[string]any, error) {
			mu.Lock()
			init = ip.Hub
			mu.Unlock()
			return nil, nil
		}})
}

// askLine sends a line on the unix socket at path and is the line answered, or "error".
func askLine(path string) string {
	c, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return "error"
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("ping\n")); err != nil {
		return "error"
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return "error"
	}
	return strings.TrimSpace(line)
}

// serveEventer is a real extension program: on its HTTP side it calls assistant.event over its process connection
// with the body it is given and says how that went. It is given no hub URL or token.
func serveEventer() {
	ln, err := net.Listen("unix", os.Getenv("PERSONA_EXTENSION_SOCKET"))
	if err != nil {
		os.Exit(1)
	}
	var mu sync.Mutex
	var hub *pserve.Hub
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		h := hub
		mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		out := map[string]any{"hub_url_env": os.Getenv("PERSONA_HUB_URL")}
		var res json.RawMessage
		if err := h.Call(r.Context(), "assistant.event", json.RawMessage(body), &res); err != nil {
			var re *rpc.Error
			if errors.As(err, &re) {
				out["code"], out["data"] = re.Code, string(re.Data)
			} else {
				out["code"] = err.Error()
			}
		} else {
			out["reply"] = string(res)
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{ID: "eventer", Version: "1.0.0",
		Init: func(_ context.Context, _ extension.InitializeParams, h *pserve.Hub) (map[string]any, error) {
			mu.Lock()
			hub = h
			mu.Unlock()
			return nil, nil
		}})
}

// serveSpeechProvider is a speech and transcription provider that checks it is given only what its manifest asks for:
// its one credential, through the settings check and the initialization, never the hub's token or the meetings'
// configuration.
func serveSpeechProvider() {
	env := ext.Env()
	var configured atomic.Bool
	setup := func() string {
		if configured.Load() {
			return ""
		}
		return "key"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /speech/{id}/info", func(out http.ResponseWriter, request *http.Request) {
		_ = json.NewEncoder(out).Encode(wire.SpeechInfo{Protocol: 1, Rate: 24000, Setup: setup()})
	})
	mux.HandleFunc("POST /speech/{id}/speak", func(out http.ResponseWriter, request *http.Request) {
		var params wire.SpeechSpeakParams
		if json.NewDecoder(request.Body).Decode(&params) != nil || params.Text != "hello" || !configured.Load() {
			out.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(out).Encode(map[string]bool{"spoken": true})
	})
	mux.HandleFunc("GET /transcription/{id}/info", func(out http.ResponseWriter, request *http.Request) {
		_ = json.NewEncoder(out).Encode(wire.TranscriptionInfo{Protocol: wire.TranscriptionProtocol, Setup: setup(), Features: []string{wire.TranscriptionLive}})
	})
	mux.HandleFunc("GET /transcription/{id}/ws", func(out http.ResponseWriter, request *http.Request) {
		conn, err := websocket.Accept(out, request, nil)
		if err == nil {
			defer conn.CloseNow()
			_ = conn.Write(request.Context(), websocket.MessageText, []byte(`{"type":"ready"}`))
			_, _, _ = conn.Read(request.Context())
		}
	})
	ext.Main(ext.Program{ID: env.ID, Version: "1.0.0", HTTP: mux,
		Init: func(ctx context.Context, init *ext.Init, hub *ext.Hub) (map[string]any, error) {
			if os.Getenv("HTTPS_PROXY") == "" || env.HubToken != "" || init.Hub.Token != "" || len(env.Secrets) != 0 || len(init.Secrets) > 1 ||
				strings.Contains(string(init.InitializeParams.Config), "meetings") || !slices.Equal(init.Granted.Hub, []string{"speech.provide"}) {
				return nil, errors.New("unexpected initialization authority")
			}
			if key := init.Secrets["key"]; key != "" {
				if key != env.ID+"-private-value" || strings.Contains(string(env.Config), key) {
					return nil, errors.New("wrong credential")
				}
				fmt.Fprintln(os.Stderr, key)
				configured.Store(true)
			}
			return nil, nil
		},
		Namespaces: map[string]ext.Handler{"settings": func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
			var check wire.SettingsCheckParams
			if err := json.Unmarshal(raw, &check); err != nil {
				return nil, err
			}
			key := check.Secrets["key"]
			if key != env.ID+"-private-value" || strings.Contains(string(check.Config), "meetings") {
				return wire.SettingsCheckResult{Error: "refused " + key}, nil
			}
			return wire.SettingsCheckResult{Ok: true}, nil
		}},
	})
	os.Exit(0)
}
