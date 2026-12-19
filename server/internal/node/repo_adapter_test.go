//go:build !windows

package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

func TestRepoAdapterUnconfigured(t *testing.T) {
	home := repoAdapterTestHome(t)
	for _, emptyFile := range []bool{false, true} {
		if emptyFile {
			writeRepoAdapterTestFile(t, filepath.Join(home, repoAdapterConfigFile), repoAdapterConfig{Version: 1}, 0o600)
		}
		reg, err := loadRepoAdapterRegistry(home)
		if reg != nil || err != nil {
			t.Fatalf("empty registry = %v, %v", reg, err)
		}
		n := &Node{repoAdapters: reg}
		if slices.Contains(n.capabilities(), nodeproto.RepoAdapters) {
			t.Fatal("unconfigured node advertised an adapter")
		}
		out, err := n.handleMethod(t.Context(), "repo.adapter.inventory", nil)
		inventory, marshalErr := json.Marshal(out)
		if err != nil || marshalErr != nil || string(inventory) != `{"adapters":[]}` {
			t.Fatalf("unconfigured inventory = %s, %v, %v", inventory, err, marshalErr)
		}
	}
}

func TestRepoAdapterConfigRejectsUnsafeRegistration(t *testing.T) {
	home := repoAdapterTestHome(t)
	command := filepath.Join(home, "adapter")
	if err := os.WriteFile(command, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, repoAdapterConfigFile)
	wideDir := filepath.Join(home, "shared")
	if err := os.Mkdir(wideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(wideDir, 0o777); err != nil {
		t.Fatal(err)
	}
	wideCommand := filepath.Join(wideDir, "adapter")
	if err := os.WriteFile(wideCommand, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		change     func(*repoAdapterConfig)
	}{
		{"wrong version", "version", func(c *repoAdapterConfig) { c.Version++ }},
		{"relative command", "command", func(c *repoAdapterConfig) { c.Adapters[0].Command = []string{"adapter"} }},
		{"untrusted command directory", "command", func(c *repoAdapterConfig) { c.Adapters[0].Command = []string{wideCommand} }},
		{"illegal id", "id", func(c *repoAdapterConfig) { c.Adapters[0].ID = "Acme/Code" }},
		{"duplicate id", "id", func(c *repoAdapterConfig) { c.Adapters[1].ID = c.Adapters[0].ID }},
		{"multiline name", "name", func(c *repoAdapterConfig) { c.Adapters[0].Name += "\nExample" }},
		{"duplicate host", "hosts", func(c *repoAdapterConfig) { c.Adapters[1].Hosts = c.Adapters[0].Hosts }},
		{"unrecognized capability", "capabilities", func(c *repoAdapterConfig) { c.Adapters[0].Capabilities = []repositorywire.AdapterCapability{"merge"} }},
		{"unknown link kind", "link_kinds", func(c *repoAdapterConfig) { c.Adapters[0].LinkKinds[0].Kind = "tag" }},
		{"multiline link label", "link_kinds", func(c *repoAdapterConfig) { c.Adapters[0].LinkKinds[0].Label += "\nExample" }},
		{"excessive timeout", "timeout_seconds", func(c *repoAdapterConfig) { c.Adapters[0].TimeoutSeconds = 16 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := repoAdapterTestEntry(command)
			other.ID, other.Hosts = "acme-other", []string{"other.example.com"}
			config := repoAdapterConfig{Version: 1, Adapters: []repoAdapterEntry{repoAdapterTestEntry(command), other}}
			tc.change(&config)
			writeRepoAdapterTestFile(t, path, config, 0o600)
			assertRepoAdapterRejected(t, home, tc.want)
		})
	}
	for _, host := range []string{
		"Code.example.com", "*.example.com", "code.example.com:443", "code..example.com", "code.example.com.",
		"192.0.2.1", "0xc0000201", "[2001:db8::1]",
		"github.com", "www.github.com", "api.github.com", "ssh.github.com", "gitlab.com", "altssh.gitlab.com",
	} {
		t.Run(host, func(t *testing.T) {
			entry := repoAdapterTestEntry(command)
			entry.Hosts = []string{host}
			writeRepoAdapterTestFile(t, path, repoAdapterConfig{Version: 1, Adapters: []repoAdapterEntry{entry}}, 0o600)
			assertRepoAdapterRejected(t, home, "hosts")
		})
	}
	valid := repoAdapterConfig{Version: 1, Adapters: []repoAdapterEntry{repoAdapterTestEntry(command)}}
	for _, mode := range []os.FileMode{0o620, 0o602} {
		writeRepoAdapterTestFile(t, path, valid, mode)
		assertRepoAdapterRejected(t, home, "configuration file")
	}
	writeRepoAdapterTestFile(t, path, strings.Repeat("a", 64<<10), 0o600)
	assertRepoAdapterRejected(t, home, "configuration file")

	writeRepoAdapterTestFile(t, path, valid, 0o600)
	if reg, err := loadRepoAdapterRegistry(home); err != nil || !reg.Available() {
		t.Fatalf("valid default configuration: %v", err)
	}
	t.Setenv(repoAdapterConfigEnv, filepath.Join(home, "missing.json"))
	assertRepoAdapterRejected(t, home, "configuration file")
}

func TestRepoAdapterInventoryAndCalls(t *testing.T) {
	home := repoAdapterTestHome(t)
	exe := externalAdapterTestExecutable(t, home)
	statePath := filepath.Join(home, "exchange.json")
	started := filepath.Join(home, "started")
	configPath := filepath.Join(home, "adapters.json")
	entry := repoAdapterTestEntry(exe, repoAdapterHelperFlag, "--", "reply", statePath, started)
	writeRepoAdapterTestFile(t, configPath, repoAdapterConfig{Version: 1, Adapters: []repoAdapterEntry{entry}}, 0o600)
	t.Setenv(repoAdapterConfigEnv, configPath)
	t.Setenv(externalAdapterConfigEnv, "")
	t.Setenv("PERSONA_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", os.Getenv("PATH"))
	resetExtraPathForTest(t)
	n, err := New("test")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(n.capabilities(), "repo_adapters_v1") {
		t.Fatal("node did not advertise the loaded adapter")
	}
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	out, err := n.handleMethod(t.Context(), "repo.adapter.inventory", nil)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	wantInventory := `{"adapters":[{"id":"acme-code","name":"Acme Code","hosts":["code.example.com"],"capabilities":["pr_status","pr_read"],"link_kinds":[{"kind":"pull_request","label":"MR"}],"state":"available"}]}`
	if string(inventory) != wantInventory {
		t.Fatalf("inventory = %s", inventory)
	}
	if _, err := os.Stat(started); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inventory started the adapter: %v", err)
	}

	repoParams := repositorywire.AdapterPayload(`{"url":"https://code.example.com/team/app","check":true}`)
	const repo = `"repo":{"provider":"node:acme-code","instance_url":"https://code.example.com","path":"team/app","canonical_url":"https://code.example.com/team/app"}`
	linkParams := repositorywire.AdapterPayload(`{` + repo + `,"kind":"issue","number":"12"}`)
	prParams := repositorywire.AdapterPayload(`{` + repo + `,"head_ref":"fix/worker-timeout"}`)
	commentParams := repositorywire.AdapterPayload(`{` + repo + `,"number":"7","unresolved_only":true,"limit":30}`)

	for _, tc := range []struct {
		name string
		req  repositorywire.AdapterCallRequest
		code repositorywire.AdapterErrorCode
	}{
		{"unregistered adapter", repositorywire.AdapterCallRequest{AdapterID: "other", Op: "repo.get", Params: repoParams}, "not_found"},
		{"unregistered operation", repositorywire.AdapterCallRequest{AdapterID: entry.ID, Op: "pr.merge", Params: prParams}, "unsupported"},
		{"undeclared capability", repositorywire.AdapterCallRequest{AdapterID: entry.ID, Op: "branch.list", Params: prParams}, "unsupported"},
		{"params must be an object", repositorywire.AdapterCallRequest{AdapterID: entry.ID, Op: "repo.get", Params: repositorywire.AdapterPayload(`[]`)}, "invalid_params"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertRepoAdapterError(t, invokeRepoAdapter(t, n, t.Context(), tc.req), tc.code)
			if _, err := os.Stat(started); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refused call started the adapter: %v", err)
			}
		})
	}
	for _, tc := range []struct {
		op     repositorywire.AdapterOp
		params repositorywire.AdapterPayload
		reply  string
		want   string
	}{
		{"repo.get", repoParams, `{"ok":true,"data":{"instance_url":"https://code.example.com","path":"team/app","canonical_url":"https://code.example.com/team/app","clone_url":"ssh://git@code.example.com/team/app.git"}}`, `"path":"team/app"`},
		{"link.resolve", linkParams, `{"ok":true,"data":{"kind":"issue","number":"12","canonical_url":"https://code.example.com/team/app/issues/12","title":"Example issue","state":"open"}}`, `"number":"12"`},
		{"pr.get", prParams, `{"ok":true,"data":{"number":"7","canonical_url":"https://code.example.com/team/app/merge_requests/7","state":"open","head_ref":"fix/worker-timeout","ci_state":"success"}}`, `"ci_state":"success"`},
		{"pr.comments", commentParams, `{"ok":true,"data":{"items":[{"id":"1","kind":"review_inline","author":"alice","body":"Please add a test","resolved":"unresolved"}]}}`, `"resolved":"unresolved"`},
	} {
		t.Run(string(tc.op), func(t *testing.T) {
			writeRepoAdapterTestFile(t, statePath, repoAdapterTestExchange{tc.op, tc.params, tc.reply}, 0o600)
			reply := invokeRepoAdapter(t, n, t.Context(), repositorywire.AdapterCallRequest{AdapterID: entry.ID, Op: tc.op, Params: tc.params})
			if !reply.OK || reply.Error != nil || !bytes.Contains(reply.Data, []byte(tc.want)) {
				t.Fatalf("unexpected response: %+v, data %s", reply, reply.Data)
			}
		})
	}

	longMessage := "\nSign in locally\t" + exe + " " + statePath + " " + strings.Repeat("a", 400)
	for _, tc := range []struct {
		name, reply string
		code        repositorywire.AdapterErrorCode
	}{
		{"not signed in", fmt.Sprintf(`{"ok":false,"error":{"code":"not_signed_in","message":%q}}`, longMessage), "not_signed_in"},
		{"not found", `{"ok":false,"error":{"code":"not_found","message":"Repository absent"}}`, "not_found"},
		{"unknown error code", `{"ok":false,"error":{"code":"unexpected","message":"Details"}}`, "failed"},
		{"missing status", `{"error":{"code":"not_found","message":"Repository absent"}}`, "failed"},
		{"conflicting envelope", `{"ok":true,"data":{},"error":{"code":"not_found","message":"Repository absent"}}`, "failed"},
		{"invalid repository result", `{"ok":true,"data":{"instance_url":"https://other.example.com","path":"team/app","canonical_url":"https://other.example.com/team/app"}}`, "failed"},
		{"excess stdout", strings.Repeat("x", (512<<10)+1), "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeRepoAdapterTestFile(t, statePath, repoAdapterTestExchange{"repo.get", repoParams, tc.reply}, 0o600)
			reply := invokeRepoAdapter(t, n, t.Context(), repositorywire.AdapterCallRequest{AdapterID: entry.ID, Op: "repo.get", Params: repoParams})
			assertRepoAdapterError(t, reply, tc.code)
			msg := reply.Error.Message
			if strings.Contains(msg, exe) || strings.Contains(msg, statePath) || strings.ContainsAny(msg, "\r\n\t") || len([]rune(msg)) > 256 {
				t.Fatalf("unsafe message %q", msg)
			}
			if tc.name == "excess stdout" && !strings.Contains(msg, "output limit") {
				t.Fatalf("output overflow reported as %q", msg)
			}
		})
	}
}

func TestRepoAdapterRecoversProcessGroup(t *testing.T) {
	home := repoAdapterTestHome(t)
	exe := externalAdapterTestExecutable(t, home)
	for _, immediate := range []bool{false, true} {
		name := "timeout"
		if immediate {
			name = "cancellation"
		}
		t.Run(name, func(t *testing.T) {
			listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			_ = listener.SetDeadline(time.Now().Add(5 * time.Second))
			entry := repoAdapterTestEntry(exe, repoAdapterHelperFlag, "--", "hold", listener.Addr().String())
			entry.TimeoutSeconds = 2
			writeRepoAdapterTestFile(t, filepath.Join(home, repoAdapterConfigFile), repoAdapterConfig{Version: 1, Adapters: []repoAdapterEntry{entry}}, 0o600)
			reg, err := loadRepoAdapterRegistry(home)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			replies := make(chan repositorywire.AdapterCallResponse, 1)
			go func() {
				replies <- reg.call(ctx, repositorywire.AdapterCallRequest{AdapterID: entry.ID, Op: "repo.get", Params: repositorywire.AdapterPayload(`{}`)})
			}()
			conn, err := listener.Accept()
			if err != nil {
				t.Fatalf("adapter grandchild did not connect: %v", err)
			}
			defer conn.Close()
			if immediate {
				cancel()
			}
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var b [1]byte
			if _, err := conn.Read(b[:]); !errors.Is(err, io.EOF) {
				t.Fatalf("adapter grandchild kept its connection: %v", err)
			}
			select {
			case reply := <-replies:
				assertRepoAdapterError(t, reply, "failed")
				want := "timed out"
				if immediate {
					want = "canceled"
				}
				if !strings.Contains(reply.Error.Message, want) {
					t.Fatalf("adapter returned %q, want %s", reply.Error.Message, want)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("adapter call did not return after group cleanup")
			}
		})
	}
}

const repoAdapterHelperFlag = "-test.run=^TestRepoAdapterHelperProcess$"

type repoAdapterTestExchange struct {
	Op     repositorywire.AdapterOp
	Params repositorywire.AdapterPayload
	Reply  string
}

// The helper checks the exact stdin protocol and uses only its locally configured arguments.
func TestRepoAdapterHelperProcess(t *testing.T) {
	if len(os.Args) < 5 || os.Args[1] != repoAdapterHelperFlag || os.Args[2] != "--" {
		return
	}
	mode, arg := os.Args[3], os.Args[4]
	if mode == "hold-child" {
		conn, err := net.Dial("tcp", arg)
		if err != nil {
			os.Exit(2)
		}
		_, _ = io.Copy(io.Discard, conn)
		_ = conn.Close()
		os.Exit(0)
	}
	if mode == "reply" && (len(os.Args) != 6 || os.WriteFile(os.Args[5], nil, 0o600) != nil) {
		os.Exit(2)
	}
	var request repositorywire.AdapterCommandRequest
	d := json.NewDecoder(os.Stdin)
	d.DisallowUnknownFields()
	if d.Decode(&request) != nil || request.Version != 1 {
		os.Exit(2)
	}
	switch mode {
	case "hold":
		_ = exec.Command(os.Args[0], repoAdapterHelperFlag, "--", "hold-child", arg).Run()
	case "reply":
		raw, err := os.ReadFile(arg)
		var exchange repoAdapterTestExchange
		if err != nil || json.Unmarshal(raw, &exchange) != nil || exchange.Op != request.Op || !bytes.Equal(exchange.Params, request.Params) {
			os.Exit(2)
		}
		// Stderr is diagnostics, including when it exceeds the retained limit.
		_, _ = io.WriteString(os.Stderr, strings.Repeat("x", 9<<10))
		_, _ = io.WriteString(os.Stdout, exchange.Reply)
	default:
		os.Exit(2)
	}
	os.Exit(0)
}

func repoAdapterTestHome(t *testing.T) string {
	t.Helper()
	// The node runs an adapter by its resolved path; name everything the way it does (/var is /private/var on macOS),
	// so a path in an adapter's message is spelled as the node redacts it.
	home := resolved(t, t.TempDir())
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	previous := externalAdapterTrustRoot
	externalAdapterTrustRoot = home
	t.Cleanup(func() { externalAdapterTrustRoot = previous })
	t.Setenv(repoAdapterConfigEnv, "")
	return home
}

func repoAdapterTestEntry(command ...string) repoAdapterEntry {
	return repoAdapterEntry{
		ID: "acme-code", Name: "Acme Code", Hosts: []string{"code.example.com"}, Command: command,
		Capabilities: []repositorywire.AdapterCapability{"pr_status", "pr_read"},
		LinkKinds:    []repositorywire.LinkLabel{{Kind: "pull_request", Label: "MR"}},
	}
}

func writeRepoAdapterTestFile(t *testing.T, path string, value any, mode os.FileMode) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func assertRepoAdapterRejected(t *testing.T, home, want string) {
	t.Helper()
	reg, err := loadRepoAdapterRegistry(home)
	if reg != nil || err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("registry returned %v, %v, want error about %s", reg, err, want)
	}
}

func invokeRepoAdapter(t *testing.T, n *Node, ctx context.Context, req repositorywire.AdapterCallRequest) repositorywire.AdapterCallResponse {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := n.handleMethod(ctx, "repo.adapter.call", raw)
	if err != nil {
		t.Fatal(err)
	}
	return out.(repositorywire.AdapterCallResponse)
}

func assertRepoAdapterError(t *testing.T, reply repositorywire.AdapterCallResponse, code repositorywire.AdapterErrorCode) {
	t.Helper()
	if reply.OK || len(reply.Data) != 0 || reply.Error == nil || reply.Error.Code != code {
		t.Fatalf("adapter response = %+v, error %+v, want %q", reply, reply.Error, code)
	}
}
