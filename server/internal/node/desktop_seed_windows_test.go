package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/codexapptest"
	"github.com/nwverse/persona/server/internal/proto"
)

func init() {
	codexapptest.RunDesktopSeedChild(claudeInitAnswer, codexAppClient)
}

func TestWindowsDesktopSeedArguments(t *testing.T) {
	cli, seen := codexapptest.WindowsDesktopSeedCLI(t, "claude")
	dir := t.TempDir()
	t.Setenv("Claude_Config_Dir", `C:\other profile`)
	t.Setenv("ClaudeCode", "1")
	t.Setenv("Claude_Code_Entrypoint", "claude-desktop")
	t.Setenv("Persona_Session_Id", "a-parent-session")
	t.Setenv("KEEP_DESKTOP_TEST", "yes")
	title := `A "quoted" title & %PATH% 中文`
	if err := seedDesktopSession(context.Background(), cli, dir, codexapptest.DesktopSeedThread, title); err != nil {
		t.Fatal(err)
	}
	record := codexapptest.ReadWindowsDesktopSeed(t, seen)
	if !reflect.DeepEqual(record.Args, []string{"-p", "--session-id", codexapptest.DesktopSeedThread, "/rename " + title}) || !strings.EqualFold(record.Cwd, dir) {
		t.Fatalf("seed arguments or directory changed: %+v", record)
	}
	for _, key := range []string{"CLAUDE_CONFIG_DIR", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "PERSONA_SESSION_ID"} {
		if record.Env[key] != "" {
			t.Fatalf("inherited %s", key)
		}
	}
	if record.Env["KEEP_DESKTOP_TEST"] != "yes" {
		t.Fatal("unrelated environment was removed")
	}
}

func TestWindowsCodexMetadataSession(t *testing.T) {
	cli, seen := codexapptest.WindowsDesktopSeedCLI(t, "codex")
	dir, home := t.TempDir(), t.TempDir()
	t.Setenv("Codex_Home", `C:\old-profile`)
	title := `Fix "CSV" & export 中文`
	thread, err := startCodexAppChat(context.Background(), cli, home, dir, title)
	if err != nil || thread != codexapptest.DesktopSeedThread {
		t.Fatalf("seed = %s, %v", thread, err)
	}
	record := codexapptest.ReadWindowsDesktopSeed(t, seen)
	if !reflect.DeepEqual(record.Args, []string{"app-server"}) || record.Env["CODEX_HOME"] != home || !strings.EqualFold(record.Cwd, dir) {
		t.Fatalf("server environment or arguments changed: %+v", record)
	}
	var methods []string
	for _, call := range record.Calls {
		method := call["method"].(string)
		methods = append(methods, method)
		params, _ := call["params"].(map[string]any)
		switch method {
		case "initialize":
			if params["clientInfo"].(map[string]any)["name"] != codexAppClient {
				t.Fatal("seed did not identify the desktop client")
			}
			if capabilities, _ := params["capabilities"].(map[string]any); capabilities["experimentalApi"] != true {
				t.Fatal("native project APIs require the experimental capability")
			}
		case "thread/start":
			if params["cwd"] != dir || params["projectId"] != "project-test" {
				t.Fatalf("new chat is not in the picked native project: %v", params)
			}
		case "thread/name/set":
			if params["name"] != title || params["threadId"] != codexapptest.DesktopSeedThread {
				t.Fatalf("name params = %v", params)
			}
		}
	}
	if !reflect.DeepEqual(methods, []string{"initialize", "initialized", "project/list", "thread/start", "thread/name/set"}) {
		t.Fatalf("unexpected metadata requests: %v", methods)
	}
}

func TestWindowsDesktopSeedRejectsUnknownBatchFiles(t *testing.T) {
	batch := filepath.Join(t.TempDir(), "untrusted.cmd")
	if err := os.WriteFile(batch, []byte("exit 0\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := seedDesktopSession(context.Background(), batch, t.TempDir(), codexapptest.DesktopSeedThread, `a & echo no`); err == nil {
		t.Fatal("Claude seed accepted an unknown shell wrapper")
	}
	if err := withCodexAppServer(context.Background(), batch, t.TempDir(), t.TempDir(), func(codexAppCall) error { return nil }); err == nil {
		t.Fatal("Codex metadata client accepted an unknown shell wrapper")
	}
}

func TestWindowsCodexMetadataUsesExactSelectedProject(t *testing.T) {
	for _, chosen := range []string{"project-chosen", "project-missing"} {
		t.Run(chosen, func(t *testing.T) {
			cli, seen := codexapptest.WindowsDesktopSeedCLI(t, "codex")
			thread, err := startCodexAppChatInProject(context.Background(), cli, t.TempDir(), t.TempDir(), "title", chosen)
			record := codexapptest.ReadWindowsDesktopSeed(t, seen)
			if chosen == "project-missing" {
				if err == nil || thread != "" {
					t.Fatalf("missing project accepted: %s, %v", thread, err)
				}
				for _, call := range record.Calls {
					if call["method"] == "thread/start" {
						t.Fatal("created a thread before rejecting the selected project")
					}
				}
				return
			}
			if err != nil || thread != codexapptest.DesktopSeedThread {
				t.Fatalf("explicit project creation: %s, %v", thread, err)
			}
			for _, call := range record.Calls {
				if call["method"] == "thread/start" && call["params"].(map[string]any)["projectId"] != chosen {
					t.Fatal("a different project with the same root replaced the explicit selection")
				}
			}
		})
	}
}

func TestWindowsCodexCreationResponseLossIsUncertain(t *testing.T) {
	cli, _ := codexapptest.WindowsDesktopSeedCLI(t, "codex-lost")
	thread, err := startCodexAppChat(context.Background(), cli, t.TempDir(), t.TempDir(), "title")
	if thread != "" || !maybeDelivered(err) {
		t.Fatalf("lost creation response allowed an automatic retry: %s, %v", thread, err)
	}
}

// The native Windows child exercises the same real stdio client as the Unix shell fixture, including pagination.
func TestWindowsReadCodexAppModelsAsksTheAppsCodex(t *testing.T) {
	cli, seen := codexapptest.WindowsDesktopSeedCLI(t, "codex-models")
	oldCLI := codexAppCLI
	codexAppCLI = func() (string, error) { return cli, nil }
	t.Cleanup(func() { codexAppCLI = oldCLI })
	home := t.TempDir()
	t.Setenv("Codex_Home", `C:\old-profile`)
	models, err := readCodexAppModels(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	if m := models["gpt-x"]; !reflect.DeepEqual(m.levels, []string{"low", "ultra"}) || m.def != "low" {
		t.Fatalf("hidden model's efforts = %+v", models)
	}
	if m, found := models["gpt-plain"]; !found || len(m.levels) != 0 || m.def != "" || len(models) != 2 {
		t.Fatalf("the second model page was not read: %+v", models)
	}
	record := codexapptest.ReadWindowsDesktopSeed(t, seen)
	if !reflect.DeepEqual(record.Args, []string{"app-server"}) || record.Env["CODEX_HOME"] != home || !strings.EqualFold(record.Cwd, os.TempDir()) {
		t.Fatalf("model client environment or arguments changed: %+v", record)
	}
	var methods []string
	pages := 0
	for _, call := range record.Calls {
		method := call["method"].(string)
		methods = append(methods, method)
		params, _ := call["params"].(map[string]any)
		switch method {
		case "initialize":
			client, _ := params["clientInfo"].(map[string]any)
			capabilities, _ := params["capabilities"].(map[string]any)
			if client["name"] != codexAppClient || capabilities["experimentalApi"] != true {
				t.Fatalf("model client initialization changed: %v", params)
			}
		case "model/list":
			want := map[string]any{"includeHidden": true}
			if pages > 0 {
				want["cursor"] = "models-next"
			}
			if !reflect.DeepEqual(params, want) {
				t.Fatalf("model page %d params = %v, want %v", pages, params, want)
			}
			pages++
		}
	}
	if !reflect.DeepEqual(methods, []string{"initialize", "initialized", "model/list", "model/list"}) {
		t.Fatalf("unexpected model requests: %v", methods)
	}
}

// A desktop model query follows an npm shim's JavaScript entry with structured arguments; cmd.exe never runs.
func TestWindowsClaudeDesktopModelsUseTheSafeNpmEntry(t *testing.T) {
	shim, entry, seen := codexapptest.ClaudeSeedCLI(t)
	oldCLI := desktopClaudeCLI
	desktopClaudeCLI = func() (string, error) { return shim, nil }
	t.Cleanup(func() { desktopClaudeCLI = oldCLI })
	n, _ := testNode(t)
	models, err := n.listDesktopCLIModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 || models[0].ID != "default" || models[0].Resolved != "claude-opus-5-5[1m]" {
		t.Fatalf("models = %+v", models)
	}
	record := codexapptest.ReadWindowsDesktopSeed(t, seen)
	if len(record.Args) != 9 || record.Args[0] != entry || !reflect.DeepEqual(record.Args[1:8], []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--settings"}) {
		t.Fatalf("model command arguments = %v", record.Args)
	}
	if len(record.Calls) != 1 || record.Calls[0]["type"] != "control_request" {
		t.Fatalf("initialize calls = %+v", record.Calls)
	}
}

func TestWindowsSeedRejectsUnsupportedEffortBeforeStart(t *testing.T) {
	cli, seen := codexapptest.WindowsDesktopSeedCLI(t, "codex-models")
	for _, model := range []string{"gpt-x", "gpt-plain", "missing"} {
		thread, err := seedCodexAppWithSettings(t.Context(), cli, t.TempDir(), t.TempDir(), "test", "", model, "high")
		if err == nil || thread != "" {
			t.Fatalf("%s: created %q with unsupported effort: %v", model, thread, err)
		}
		var pages int
		for _, call := range codexapptest.ReadWindowsDesktopSeed(t, seen).Calls {
			switch call["method"] {
			case "model/list":
				pages++
			case "thread/start", "thread/settings/update", "thread/queue/add":
				t.Fatalf("%s: unexpected %v", model, call)
			}
		}
		if pages != 2 {
			t.Fatalf("%s: read %d model pages", model, pages)
		}
	}
}

func TestWindowsSeedRetryWithoutFollower(t *testing.T) {
	for _, failure := range []string{"name", "update", "readback"} {
		t.Run(failure, func(t *testing.T) {
			noFakeCodexBus(t)
			cli, _ := codexapptest.WindowsDesktopSeedCLI(t, "codex-models")
			count := codexapptest.TraceSeedCalls(t)
			n, _ := testNode(t)
			n.home, n.dir = t.TempDir(), t.TempDir()
			t.Setenv("USERPROFILE", n.home)
			t.Setenv("CODEX_HOME", filepath.Join(n.home, ".codex"))
			n.codices = newCodexRegistry()
			home, dir := n.codexHome(), t.TempDir()
			n.configureCodex(proto.CodexConfig{LegacyHome: home})
			oldCLI := codexDesktopQueueCLI
			t.Cleanup(func() { codexDesktopQueueCLI = oldCLI })
			codexDesktopQueueCLI = func(h string) string {
				if h != home {
					return ""
				}
				return cli
			}
			openCodexThread = func(thread string) error {
				if thread != codexapptest.DesktopSeedThread {
					t.Fatalf("opened %q", thread)
				}
				return nil
			}
			writeCodexApp(t, home, dir, codexAppSchema+codexAppRow(codexapptest.DesktopSeedThread, "", dir, "test", time.Now(), 0, codexAppClient)+
				"ALTER TABLE threads ADD COLUMN model TEXT; ALTER TABLE threads ADD COLUMN reasoning_effort TEXT;")
			if failure == "update" {
				t.Setenv("PERSONA_TEST_FAIL_UPDATE", "1")
			} else if failure == "name" {
				t.Setenv("PERSONA_TEST_FAIL_NAME", "1")
			}
			s, err := n.newCodexAppChat(t.Context(), runtimeStartParams{
				Launcher: codexAppLauncher, Cwd: dir, Prompt: "hello", Model: "gpt-x", Effort: "low",
			}, "")
			if s == nil || err == nil {
				t.Fatalf("expected a recoverable creation error: %v, %v", s, err)
			}
			checkDesktopCreationError(t, err, s.SessionID)
			count("thread/queue/add", 0)
			restart := func() {
				t.Helper()
				saved, _ := n.state.get(s.SessionID)
				data, err := json.Marshal(saved)
				if err != nil {
					t.Fatal(err)
				}
				var restored sessionState
				if err := json.Unmarshal(data, &restored); err != nil {
					t.Fatal(err)
				}
				n.state = newState()
				n.state.merge(map[string]sessionState{s.SessionID: restored})
			}
			restart()
			retry := func() error { return n.send(t.Context(), s.SessionID, "hello", nil, sendOpts{}) }
			if failure == "update" {
				t.Setenv("PERSONA_TEST_FAIL_UPDATE", "")
				t.Setenv("PERSONA_TEST_HAS_TURN", "1")
				if err := retry(); err == nil {
					t.Fatal("modified an existing chat")
				}
				count("thread/resume", 0)
				t.Setenv("PERSONA_TEST_HAS_TURN", "")
			} else if failure == "name" {
				count("thread/read", 1)
				t.Setenv("PERSONA_TEST_FAIL_NAME", "")
				t.Setenv("PERSONA_TEST_HAS_QUEUE", "1")
				if err := retry(); err == nil {
					t.Fatal("modified a queued chat")
				}
				count("thread/resume", 0)
				t.Setenv("PERSONA_TEST_HAS_QUEUE", "")
			}
			if err := retry(); err == nil {
				t.Fatal("sent before the database confirmed settings")
			}
			// The recovery write succeeded but SQLite is still behind. A second
			// restart must not turn this into another settings write.
			restart()
			if err := retry(); err == nil {
				t.Fatal("sent with unconfirmed settings after restart")
			}
			if got, _ := n.state.get(s.SessionID); got.DesktopSeedRetry == nil || *got.DesktopSeedRetry {
				t.Fatal("acknowledged write lost its verification-only state")
			}
			count("thread/queue/add", 0)
			if failure == "update" {
				count("thread/resume", 1)
				count("thread/settings/update", 2)
			} else if failure == "name" {
				count("thread/resume", 1)
				count("thread/settings/update", 1)
			} else {
				count("thread/resume", 0)
				count("thread/settings/update", 1)
			}
			sqliteWrite(t, codexAppDBPath(home), "UPDATE threads SET model='gpt-x', reasoning_effort='low';")
			if err := retry(); err != nil {
				t.Fatal(err)
			}
			count("thread/start", 1)
			count("thread/queue/add", 1)
			if got, _ := n.state.get(s.SessionID); got.DesktopSeedRetry != nil || got.DesktopPendingModel != "" || got.DesktopPendingEffort != "" {
				t.Fatal("verified settings still pending")
			}
		})
	}
}
