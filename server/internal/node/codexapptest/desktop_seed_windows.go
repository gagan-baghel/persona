package codexapptest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const DesktopSeedThread = "aaaaaaaa-0000-4000-8000-000000000111"

type desktopSeedRecord struct {
	Args  []string          `json:"args"`
	Cwd   string            `json:"cwd"`
	Env   map[string]string `json:"env"`
	Calls []map[string]any  `json:"calls"`
}

// RunDesktopSeedChild runs the copied test executable as a CLI before the
// harness clears agent environment variables. It never reads credentials.
func RunDesktopSeedChild(claudeInitAnswer, codexAppClient string) {
	mode := os.Getenv("PERSONA_TEST_DESKTOP_CHILD")
	if mode == "" || (filepath.Base(os.Args[0]) != "desktop-seed-helper.exe" && !(mode == "claude-models" && filepath.Base(os.Args[0]) == "node.exe")) {
		return
	}
	record := desktopSeedRecord{Args: os.Args[1:], Env: map[string]string{}}
	record.Cwd, _ = os.Getwd()
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "PERSONA_SESSION_ID", "CODEX_HOME", "KEEP_DESKTOP_TEST"} {
		record.Env[name] = os.Getenv(name)
	}
	writeRecord := func() {
		body, _ := json.Marshal(record)
		if os.WriteFile(os.Getenv("PERSONA_TEST_DESKTOP_RECORD"), body, 0o600) != nil {
			os.Exit(3)
		}
	}
	if mode == "claude" {
		writeRecord()
		os.Exit(0)
	}
	if mode == "claude-models" {
		lines := bufio.NewScanner(os.Stdin)
		if !lines.Scan() {
			os.Exit(8)
		}
		var call map[string]any
		if json.Unmarshal(lines.Bytes(), &call) != nil {
			os.Exit(9)
		}
		record.Calls = append(record.Calls, call)
		writeRecord()
		fmt.Println(claudeInitAnswer)
		os.Exit(0)
	}
	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		var call map[string]any
		if json.Unmarshal(lines.Bytes(), &call) != nil {
			os.Exit(4)
		}
		record.Calls = append(record.Calls, call)
		writeRecord()
		id, request := call["id"]
		if !request {
			continue
		}
		if path := os.Getenv("PERSONA_TEST_SEED_TRACE"); path != "" {
			f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				os.Exit(10)
			}
			fmt.Fprintln(f, call["method"])
			f.Close()
		}
		result := any(map[string]any{})
		switch call["method"] {
		case "project/list":
			result = map[string]any{"data": []any{
				map[string]any{"id": "project-test", "name": "Example", "roots": []any{map[string]any{"path": record.Cwd}}},
				map[string]any{"id": "project-chosen", "name": "Chosen", "position": 10, "roots": []any{map[string]any{"path": record.Cwd}}},
			}, "nextCursor": nil}
		case "model/list":
			params, _ := call["params"].(map[string]any)
			if mode != "codex-models" || params["includeHidden"] != true {
				os.Exit(6)
			}
			switch params["cursor"] {
			case nil:
				result = map[string]any{"data": []any{map[string]any{
					"model": "gpt-x", "hidden": true, "defaultReasoningEffort": "low",
					"supportedReasoningEfforts": []any{map[string]any{"reasoningEffort": "low"}, map[string]any{"reasoningEffort": "ultra"}},
				}}, "nextCursor": "models-next"}
			case "models-next":
				result = map[string]any{"data": []any{map[string]any{
					"model": "gpt-plain", "supportedReasoningEfforts": []any{},
				}}, "nextCursor": nil}
			default:
				os.Exit(7)
			}
		case "thread/start":
			if mode == "codex-lost" {
				os.Exit(0)
			}
			result = map[string]any{"thread": map[string]any{"id": DesktopSeedThread}}
		case "thread/name/set":
			writeRecord()
			if os.Getenv("PERSONA_TEST_FAIL_NAME") != "" {
				fmt.Printf(`{"id":%v,"error":{"code":-32600,"message":"name unavailable"}}`+"\n", id)
				continue
			}
		case "thread/read", "thread/resume", "thread/settings/update", "thread/queue/list", "thread/queue/add":
			params := call["params"].(map[string]any)
			if mode != "codex-models" || params["threadId"] != DesktopSeedThread {
				os.Exit(11)
			}
			switch call["method"] {
			case "thread/read", "thread/resume":
				turns := []any{}
				if os.Getenv("PERSONA_TEST_HAS_TURN") != "" {
					turns = append(turns, map[string]any{"id": "existing"})
				}
				result = map[string]any{"thread": map[string]any{"id": DesktopSeedThread, "originator": codexAppClient, "turns": turns}}
			case "thread/settings/update":
				if params["model"] != "gpt-x" || params["effort"] != "low" {
					os.Exit(12)
				}
				if os.Getenv("PERSONA_TEST_FAIL_UPDATE") != "" {
					fmt.Printf(`{"id":%v,"error":{"code":-32600,"message":"settings unavailable"}}`+"\n", id)
					continue
				}
			case "thread/queue/list":
				result = map[string]any{"data": []any{}}
				if os.Getenv("PERSONA_TEST_HAS_QUEUE") != "" {
					result = map[string]any{"data": []any{map[string]any{"id": "pending"}}}
				}
			case "thread/queue/add":
				result = map[string]any{"queuedSubmission": map[string]any{"id": "queued", "clientUserMessageId": params["clientUserMessageId"]}}
			}
		case "initialize":
		default:
			os.Exit(5) // unexpected method, including any turn
		}
		b, _ := json.Marshal(map[string]any{"id": id, "result": result})
		fmt.Println(string(b))
	}
	os.Exit(0)
}

// WindowsDesktopSeedCLI returns an isolated CLI and the path to its call record.
func WindowsDesktopSeedCLI(t *testing.T, mode string) (string, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "desktop-seed-helper.exe")
	if err := os.WriteFile(program, body, 0o700); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "seen.json")
	t.Setenv("PERSONA_TEST_DESKTOP_CHILD", mode)
	t.Setenv("PERSONA_TEST_DESKTOP_RECORD", record)
	return program, record
}

// ReadWindowsDesktopSeed reads the latest child process record.
func ReadWindowsDesktopSeed(t *testing.T, file string) desktopSeedRecord {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var record desktopSeedRecord
	if err := json.Unmarshal(b, &record); err != nil {
		t.Fatal(err)
	}
	return record
}

// ClaudeSeedCLI provides the npm shim, JS entry point and native test recorder.
func ClaudeSeedCLI(t *testing.T) (string, string, string) {
	t.Helper()
	helper, seen := WindowsDesktopSeedCLI(t, "claude-models")
	root := t.TempDir()
	shim := filepath.Join(root, "claude.cmd")
	entry := filepath.Join(root, "node_modules", "@anthropic-ai", "claude-code", "cli.js")
	if err := os.MkdirAll(filepath.Dir(entry), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string][]byte{shim: []byte("@exit /b 86\r\n"), entry: []byte("test entry")} {
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "node.exe"), body, 0o700); err != nil {
		t.Fatal(err)
	}

	return shim, entry, seen
}

// TraceSeedCalls counts requests across fresh metadata processes.
func TraceSeedCalls(t *testing.T) func(string, int) {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PERSONA_TEST_SEED_TRACE", trace)
	count := func(method string, want int) {
		t.Helper()
		b, err := os.ReadFile(trace)
		if err != nil || strings.Count(string(b), method+"\n") != want {
			t.Fatalf("want %d %s, got %s (%v)", want, method, b, err)
		}
	}

	return count
}
