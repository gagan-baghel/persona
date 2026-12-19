import Foundation
import Testing
@testable import Persona
import PersonaWire

@MainActor
struct DiscoveredToolsModelTests {
    private static let discoveredJSON = #"""
    {
      "version": 1,
      "tools": [],
      "machines": [
        {
          "machine": "mac-1",
          "name": "Studio Mac",
          "online": true,
          "tools": [
            {
              "key": "shell:zshrc:cursor",
              "machine": "mac-1",
              "machine_name": "Studio Mac",
              "online": true,
              "launcher": "cursor",
              "display_name": "Cursor",
              "agent": "cursor",
              "source": "zshrc",
              "source_kind": "shell_path",
              "enabled": false
            },
            {
              "key": "shell:zshrc:pi",
              "machine": "mac-1",
              "machine_name": "Studio Mac",
              "online": true,
              "launcher": "pi",
              "display_name": "pi",
              "agent": "pi",
              "source": "zshrc",
              "source_kind": "shell_path",
              "enabled": false
            },
            {
              "key": "shell:zshrc:hidden-tool",
              "machine": "mac-1",
              "online": true,
              "launcher": "hidden-tool",
              "source": "zshrc",
              "source_kind": "shell_path",
              "enabled": false,
              "hidden": true
            }
          ]
        },
        {
          "machine": "mac-empty",
          "name": "Empty Mac",
          "online": true,
          "tools": []
        }
      ],
      "entries": []
    }
    """#

    @Test func loadsDiscoveredToolsHidesCoreCursorAndFiltersEmptyMachines() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/execution/discovered", json: Self.discoveredJSON)
        let model = DiscoveredToolsModel(deps: .init(api: { hub.client }))
        await model.load()

        #expect(model.loaded && !model.unsupported && model.error == nil)
        #expect(model.machinesWithTools.count == 1)
        let launchers = model.machinesWithTools.first?.tools.map(\.launcher) ?? []
        #expect(!launchers.contains("cursor"))
        #expect(launchers == ["pi", "hidden-tool"])
    }

    @Test func olderHub404MarksUnsupportedWithoutError() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/execution/discovered") { _ in
            throw APIError(status: 404, message: "not found")
        }
        let model = DiscoveredToolsModel(deps: .init(api: { hub.client }))
        await model.load()

        #expect(model.loaded && model.unsupported && model.error == nil)
        #expect(model.machinesWithTools.isEmpty)
    }

    @Test func toggleEnablesExternalToolAndRefusesHiddenTool() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/execution/discovered", json: Self.discoveredJSON)
        let enabledJSON = Self.discoveredJSON.replacingOccurrences(of: #""enabled": false"#, with: #""enabled": true"#)
        hub.on("PUT", "/api/v1/execution/discovered", json: enabledJSON)

        var refreshed = 0
        let model = DiscoveredToolsModel(deps: .init(api: { hub.client }, updated: { refreshed += 1 }))
        await model.load()

        let tools = try #require(model.machinesWithTools.first?.tools)
        let pi = tools[0]
        let hidden = tools[1]

        #expect(!(await model.toggle(hidden, enabled: true)))
        #expect(hub.sent("PUT", "/api/v1/execution/discovered").isEmpty)

        #expect(await model.toggle(pi, enabled: true))
        #expect(refreshed == 1)
        #expect(model.machinesWithTools.first?.tools.first?.enabled == true)
        #expect(hub.sent("PUT", "/api/v1/execution/discovered").count == 1)
    }

    @Test func setLauncherDefaultPermissionModeUpdatesCursorLauncher() async throws {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/launchers/cursor", json: #"{"launcher":{"name":"cursor","display_name":"Cursor","source":"zshrc","agent":"cursor","default_permission_mode":"plan"}}"#)
        let updated = try await hub.client.setLauncherDefaultPermissionMode("cursor", mode: "plan")
        #expect(updated.name == "cursor")
        #expect(updated.defaultPermissionMode == "plan")
        #expect(hub.sent("PUT", "/api/v1/launchers/cursor").count == 1)
    }

    @Test func modelConfigurationOffersPermissionModesForCursor() async {
        let hub = FakeHub()
        let detail = #"""
        {
          "purpose": {
            "id": "agent.new",
            "category_id": "agent.new",
            "name": "Agents",
            "group": "Default",
            "kind": "launcher",
            "override": {},
            "effective": {"provider": "launcher.cursor"},
            "revision": 1,
            "fields": ["provider", "model", "permission_mode"],
            "provider_ids": ["launcher.cursor"]
          },
          "providers": [
            {"id": "launcher.cursor", "name": "Cursor", "kind": "launcher", "agent": "cursor"}
          ]
        }
        """#
        hub.on("GET", "/api/v1/model-config/purposes/agent.new", json: detail)
        let page = ModelConfigurationModel(deps: .init(api: { hub.client }))
        await page.load(purposeID: "agent.new")

        #expect(page.permissionModes.map(\.id) == ["default", "acceptEdits", "plan", "bypassPermissions"])
    }
}
