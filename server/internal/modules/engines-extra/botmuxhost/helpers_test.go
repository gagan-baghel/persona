package botmuxhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Shared fixtures and fakes for the host-pure BotMux tests. These mirror the node root's former hostbotmux test
// harness; the Node-coupled integration tests live with the node bridge instead.

const (
	bmxCwd = "/tmp/bmxproj"
	bmxApp = "cli_test_app"
)

// Session ids match the node root's fixtures so the same raw rows exercise the same valid-id paths.
const (
	bmxSIDa = "0d000000-0000-4000-8000-00000000000a"
	bmxSIDb = "0d000000-0000-4000-8000-00000000000b"
	bmxSIDc = "0d000000-0000-4000-8000-00000000000c"
	bmxSIDd = "0d000000-0000-4000-8000-00000000000d"
	bmxSIDe = "0d000000-0000-4000-8000-00000000000e"
	bmxSIDf = "0d000000-0000-4000-8000-00000000000f"
	bmxSIDg = "0d000000-0000-4000-8000-000000000010"
)

// bmxOwner is the BotMux Owner Union ID the hosts of the turns/owner tests have (Settings › Agents).
const bmxOwner proto.BotmuxOwnerUnionID = "on_testowner0000000000000000000000"

func bmxMustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func sha256Of(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// bmxRow is one session as botmux observe reports it.
func bmxRow(id, cli, liveness, turn string, prompt bool, title string) map[string]any {
	return map[string]any{
		"identity":         map[string]any{"sessionId": id, "larkAppId": bmxApp},
		"cli":              map[string]any{"id": cli},
		"backend":          map[string]any{"type": "tmux", "sessionName": "bmx-" + id[:8]},
		"liveness":         liveness,
		"turn":             turn,
		"closed":           liveness == "closed",
		"tuiPromptActive":  prompt,
		"lastActivityAt":   time.Now().Add(-time.Hour).UnixMilli(),
		"workingDirectory": bmxCwd,
		"raw":              map[string]any{"title": title},
	}
}

// fakeBotmux is the botmux CLI (observe, dashboard current) and its dashboard's /api/trigger.
type fakeBotmux struct {
	mu       sync.Mutex
	rows     []map[string]any
	offline  bool             // no daemon answers
	fail     error            // observe fails
	more     []map[string]any // daemons listed after bmxApp's
	exit     error            // returned with the snapshot: botmux exits 1 when a daemon's probe failed
	observes int
	block    chan struct{} // observe waits on it (nil: answers at once)
	token    string        // the dashboard's current token
	told     string        // the token `dashboard current` prints
	hides    bool          // botmux 3.58+: the loopback link only with showLink (else: a botmux without the flag)
	status   int           // the trigger's reply status (0: 200)
	triggers []map[string]any
	srv      *httptest.Server
}

func newFakeBotmux(t *testing.T) *fakeBotmux {
	t.Helper()
	f := &fakeBotmux{token: "tok1", told: "tok1"}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path != "/api/trigger" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if c, err := r.Cookie("botmux_dashboard_token"); err != nil || c.Value != f.token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		f.triggers = append(f.triggers, body)
		if f.status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(f.status)
			fmt.Fprint(w, `{"ok":false,"error":"session_not_found"}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"action":"delivered"}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeBotmux) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch strings.Join(args, " ") {
	case "observe --include-raw":
		f.observes++
		if b := f.block; b != nil { // an observe in flight until the test lets it answer
			f.mu.Unlock()
			<-b
			f.mu.Lock()
		}
		if f.fail != nil {
			return nil, f.fail
		}
		status := "ok"
		if f.offline {
			status = "daemon_offline"
		}
		daemons := []any{map[string]any{"larkAppId": bmxApp, "probe": map[string]any{"status": status}, "sessions": f.rows}}
		for _, d := range f.more {
			daemons = append(daemons, d)
		}
		out, err := json.Marshal(map[string]any{"schemaVersion": 1, "observedAt": time.Now().UnixMilli(), "daemons": daemons})
		if err != nil {
			return nil, err
		}
		return out, f.exit
	case "dashboard current":
		port := f.srv.URL[strings.LastIndex(f.srv.URL, ":")+1:]
		if f.hides {
			return []byte(bmxHidden), nil
		}
		return []byte(bmxOldDashboard(port, f.told)), nil
	case "dashboard current " + showLink:
		port := f.srv.URL[strings.LastIndex(f.srv.URL, ":")+1:]
		if f.hides {
			return []byte(bmxShown(port, f.told)), nil
		}
		return []byte(bmxUsage), errors.New("exit status 1")
	}
	return nil, fmt.Errorf("unexpected botmux %v", args)
}

func (f *fakeBotmux) sent() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.triggers
}

// The output of `botmux dashboard current` as botmux prints it (with fake hosts and tokens): before 3.58 the loopback
// link comes first; 3.58 prints https workbench links and hides the loopback one unless asked with showLink.
func bmxOldDashboard(port, token string) string {
	return "http://192.0.2.1:" + port + "/?t=" + token + "\n工作台: http://192.0.2.1:" + port + "/workbench?t=" + token +
		"\n⚠️ 安全提示\n"
}

const bmxHidden = "https://dash.example.com/\n工作台: https://dash.example.com/workbench\n" +
	"本地直连(平台异常时可用): 已隐藏——它带 token，等同管理员密码。需要时加 --i-am-the-owner-show-token-link\n⚠️ 安全提示\n"

func bmxShown(port, token string) string {
	return "https://dash.example.com/\n工作台: https://dash.example.com/workbench\n" +
		"本地直连(平台异常时可用): http://localhost:" + port + "/?t=" + token + "\n  ⚠️ 上面这条带 token\n⚠️ 安全提示\n"
}

const bmxUsage = "用法:\n  botmux dashboard current   获取当前 Dashboard 登录 URL\n"

// fakeBotmuxTurnsServer serves the read-only structured-turns endpoint and /api/trigger.
type fakeBotmuxTurnsServer struct {
	mu           sync.Mutex
	token        string
	turnsStatus  int
	turnsErrCode string
	schema       string
	caps         []string
	turns        []transcript.BotmuxTurn
	echoActor    bool
	turnsGets    int
	turnsSince   []string
	triggers     []map[string]any
	onTurnsGet   func() // runs while a turns GET is answered (a concurrent dashboard refresh)
	// triggerStatus / triggerErr: a refusal /api/trigger answers with instead (botmux's 403 owner_unresolved, …).
	triggerStatus int
	triggerErr    string
	srv           *httptest.Server
}

func newFakeBotmuxTurnsServer(t *testing.T) *fakeBotmuxTurnsServer {
	t.Helper()
	fs := &fakeBotmuxTurnsServer{token: "tok1", turnsStatus: http.StatusOK, schema: transcript.BotmuxTurnsSchema, echoActor: true}
	fs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		if c, err := r.Cookie("botmux_dashboard_token"); err != nil || c.Value != fs.token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/sessions/") && strings.HasSuffix(r.URL.Path, "/turns") {
			fs.turnsGets++
			if fs.onTurnsGet != nil {
				fs.onTurnsGet()
			}
			fs.turnsSince = append(fs.turnsSince, r.URL.Query().Get("since"))
			w.Header().Set("Content-Type", "application/json")
			if fs.turnsStatus != http.StatusOK {
				w.WriteHeader(fs.turnsStatus)
				if fs.turnsErrCode != "" {
					fmt.Fprintf(w, `{"ok":false,"error":%q}`, fs.turnsErrCode)
				} else {
					fmt.Fprint(w, `{"ok":false,"error":"not_found"}`)
				}
				return
			}
			since := int64(0)
			fmt.Sscanf(r.URL.Query().Get("since"), "%d", &since)
			var page []transcript.BotmuxTurn
			lastSeq := since
			for _, turn := range fs.turns {
				if turn.Seq > since {
					page = append(page, turn)
					if turn.Seq > lastSeq {
						lastSeq = turn.Seq
					}
				}
			}
			_ = json.NewEncoder(w).Encode(transcript.BotmuxTurnsResponse{
				OK:           true,
				Schema:       fs.schema,
				Capabilities: fs.caps,
				Next:         fmt.Sprintf("%d", lastSeq),
				Turns:        page,
			})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/trigger" {
			b, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(b, &body)
			fs.triggers = append(fs.triggers, body)
			if fs.triggerStatus != 0 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(fs.triggerStatus)
				// botmux's shape (dashboard-ipc-server.ts): the code in errorCode, its words in error.
				fmt.Fprintf(w, `{"ok":false,"errorCode":%q,"error":"refused by the fake"}`, fs.triggerErr)
				return
			}
			resp := map[string]any{"ok": true, "action": "delivered"}
			if fs.echoActor && body["actor"] == "owner" {
				resp["actor"] = "owner"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(fs.srv.Close)
	return fs
}

func (fs *fakeBotmuxTurnsServer) makeHost(bin string) *Host {
	port := fs.srv.URL[strings.LastIndex(fs.srv.URL, ":")+1:]
	return &Host{
		bin:    bin,
		owner:  bmxOwner, // a BotMux Owner Union ID is set; the owner-unset tests clear it
		client: fs.srv.Client(),
		run: func(_ context.Context, args ...string) ([]byte, error) {
			fs.mu.Lock()
			tok := fs.token
			fs.mu.Unlock()
			switch strings.Join(args, " ") {
			case "observe --include-raw":
				return json.Marshal(map[string]any{
					"schemaVersion": 1,
					"daemons": []any{map[string]any{
						"larkAppId": bmxApp,
						"probe":     map[string]any{"status": "ok"},
						"sessions":  []any{bmxRow(bmxSIDa, "claude-code", "alive", "idle", false, "topic")},
					}},
				})
			case "dashboard current", "dashboard current " + showLink:
				return []byte(bmxOldDashboard(port, tok)), nil
			default:
				return nil, fmt.Errorf("unexpected args: %v", args)
			}
		},
	}
}
