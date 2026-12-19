//go:build persona_core_only || persona_without_web_publishing

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt"
	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt/integration"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/proto"
)

func (desktopDiscoveryHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{"tools":[]}`), nil
}

func (desktopDiscoveryHub) ArtifactsConversationList(context.Context, assistantwire.ArtifactConversationListParams) (assistantwire.ArtifactConversationListResult, error) {
	return assistantwire.ArtifactConversationListResult{}, nil
}

func TestPublishingPackageWithoutBuiltin(t *testing.T) {
	const id, native = webpublishadapt.ID, "webpublishing_publish"
	if _, ok := builtinext.LookupProgram(id); ok {
		t.Fatal("expected a build without publishing")
	}
	ctx := t.Context()
	store := integration.Database(t)
	ca := integration.SignedMarket(t, store, "../../../..", id)
	manager, _ := integration.Start(t, store, integration.ShortTempDir(t), ca)
	devs := &desktopDiscoveryDevices{machine: "server", sessions: []proto.Session{{MachineID: "server", SessionID: "agent", Status: proto.StatusWorking}}}
	service := assistant.New(assistant.Options{
		Hub:     desktopDiscoveryHub{cfg: assistantwire.ArtifactBusConfig{Enabled: true, PublicOrigin: "https://pages.example.com"}},
		Devices: devs, Store: func() assistant.Store { return store },
	})
	service.SetExtensions(manager)
	request := func(method, payload string) any {
		t.Helper()
		out, handled, err := service.NodeRequest(ctx, "server", method, json.RawMessage(payload))
		if err != nil || !handled {
			t.Fatalf("%s: %v, %v", method, handled, err)
		}
		return out
	}
	check := func(enabled bool) {
		t.Helper()
		data, err := json.Marshal(request(assistantwire.NodeMCPTools, `{"session_id":"agent"}`))
		integration.Check(t, err)
		var reply assistantwire.MCPToolsReply
		integration.Check(t, json.Unmarshal(data, &reply))
		for _, name := range []string{native, assistantwire.ArtifactToolName} {
			if reply.Error != "" || slices.ContainsFunc(reply.Tools, func(tool proto.Tool) bool { return tool.Name == name }) != enabled {
				t.Fatalf("%s, enabled=%t, discovery: %s (%d tools)", name, enabled, reply.Error, len(reply.Tools))
			}
			result := request("mcp.call", fmt.Sprintf(`{"name":%q,"session_id":"agent","args":{"action":"list"}}`, name)).(proto.ToolResult)
			if result.IsError == enabled || enabled && !strings.Contains(result.Content[0].Text, `"status":"listed"`) {
				t.Fatalf("%s, enabled=%t: %+v", name, enabled, result)
			}
		}
	}
	check(false)
	integration.Install(t, manager, id, "community")
	check(false)
	integration.Admin(t, manager, "DELETE", "/api/v1/extensions/"+id+"/-/?keep_data=false", "", 200)
	integration.Install(t, manager, id, "official")
	// Purging the first package also reset the sandbox choice for this test executable.
	integration.Admin(t, manager, "PUT", "/api/v1/extensions/"+id+"/-/sandbox", `{"enabled":false}`, 200)
	integration.Ready(t, manager)
	check(true)
	for _, state := range []assistantwire.ModuleSwitchState{"disabled", "enabled"} {
		integration.Check(t, manager.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: id, State: state}, "test"))
		check(state == "enabled")
	}
	integration.Admin(t, manager, "DELETE", "/api/v1/extensions/"+id+"/-/", "", 200)
	check(false)
}
