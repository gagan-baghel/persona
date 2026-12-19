package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestCLICapabilitiesReadsRedactedLocalConfig(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	n := &Node{home: home}
	put := func(file, data string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	claudeFile := put(filepath.Join(home, ".claude.json"), `{"mcpServers":{"shell":{"command":"/example/bin/npx","args":["private-arg"],"env":{"API_TOKEN":"private-env"}}},"projects":{`+
		string(mustJSON(project))+`:{"disabledMcpServers":["project-http"]}}}`)
	projectFile := put(filepath.Join(project, ".mcp.json"), `{"mcpServers":{"project-http":{"type":"http","url":"https://private-user:private-password@example.com/private-path?token=private-query","headers":{"Authorization":"private-header"}}}}`)
	codexFile := put(filepath.Join(home, ".codex", "config.toml"), `
[mcp_servers.lookup]
command = 'C:\Program Files\example\lookup.exe'
args = ['private-arg']
env_vars = ['EXTRA_KEY', 'EXTRA_KEY', { name = 'REMOTE_KEY', source = 'remote' }]
enabled = false
[mcp_servers.lookup.env]
API_TOKEN = 'private-env'
[mcp_servers.remote]
url = 'https://example.com/private-path?token=private-query'
[mcp_servers.remote.http_headers]
Authorization = 'private-header'
`)
	agyFile := put(filepath.Join(home, ".gemini", "config", "mcp_config.json"), `{"mcpServers":{"remote":{"serverUrl":"https://example.com/private-path?token=private-query","headers":{"Authorization":"private-header"},"disabled":true}}}`)
	for _, tc := range []struct {
		launcher, nativeTool string
		servers              []assistantwire.LocalMCPServer
	}{
		{"claude", "Bash", []assistantwire.LocalMCPServer{
			{Name: "shell", Transport: assistantwire.MCPStdio, Command: "npx", SourcePath: claudeFile, EnvKeys: []string{"API_TOKEN"}, Enabled: true},
			{Name: "project-http", Transport: assistantwire.MCPHTTP, URLHost: "example.com", SourcePath: projectFile, EnvKeys: []string{}, Enabled: false},
		}},
		{"codex", "exec_command", []assistantwire.LocalMCPServer{
			{Name: "lookup", Transport: assistantwire.MCPStdio, Command: "lookup.exe", SourcePath: codexFile, EnvKeys: []string{"API_TOKEN", "EXTRA_KEY", "REMOTE_KEY"}},
			{Name: "remote", Transport: assistantwire.MCPHTTP, URLHost: "example.com", SourcePath: codexFile, EnvKeys: []string{}, Enabled: true},
		}},
		{"agy", "run_command", []assistantwire.LocalMCPServer{
			{Name: "remote", Transport: assistantwire.MCPHTTP, URLHost: "example.com", SourcePath: agyFile, EnvKeys: []string{}},
		}},
	} {
		t.Run(tc.launcher, func(t *testing.T) {
			out, err := n.handle(t.Context(), assistantwire.DeviceCLICapabilities,
				mustJSON(assistantwire.CLICapabilitiesRequest{Launcher: tc.launcher, Cwd: project}))
			if err != nil {
				t.Fatal(err)
			}
			response := out.(assistantwire.CLICapabilities)
			if response.Status != assistantwire.CLICapabilitiesReady || !slices.ContainsFunc(response.Tools, func(tool assistantwire.CLIBuiltinTool) bool {
				return tool.Name == tc.nativeTool && tool.Category == assistantwire.CLIToolExecution
			}) {
				t.Fatalf("unexpected inventory: %+v", response)
			}
			got, _ := json.Marshal(response.Servers)
			want, _ := json.Marshal(tc.servers)
			if string(got) != string(want) || strings.Contains(string(got), "private-") || strings.Contains(string(got), "Authorization") {
				t.Fatalf("incorrect redaction or inventory for %s", tc.launcher)
			}
		})
	}
	put(projectFile, `{"mcpServers":`)
	broken := n.cliCapabilities(assistantwire.CLICapabilitiesRequest{Launcher: "claude", Cwd: project})
	if broken.Status != assistantwire.CLICapabilitiesPartial || len(broken.Servers) != 1 || broken.Files[1].Status != assistantwire.CLIConfigInvalid {
		t.Fatalf("malformed project file should leave the valid user inventory intact: %+v", broken)
	}
	if err := os.Remove(agyFile); err != nil {
		t.Fatal(err)
	}
	missing := n.cliCapabilities(assistantwire.CLICapabilitiesRequest{Launcher: "agy"})
	if missing.Status != assistantwire.CLICapabilitiesNoConfig || missing.Files[0].Status != assistantwire.CLIConfigMissing || len(missing.Tools) == 0 {
		t.Fatalf("missing file must still return the CLI tools: %+v", missing)
	}
}
