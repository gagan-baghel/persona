import Foundation
import PersonaWire
import Testing
@testable import Persona

@Suite struct WorkspaceSDUITests {
    @Test func validatesNotificationPathsLikeTheHub() {
        #expect(WorkspaceRoute.notification(["route": "/w/home"])?.destination == .tab("home"))
        #expect(WorkspaceRoute("/w/pools")?.destination == .tab("pools"))
        #expect(WorkspaceRoute("/w/tree/node-1")?.destination == .node("node-1"))
        #expect(WorkspaceRoute("/w/tree/session%3Acomputer%2Fnode-1?view=details")?.destination == .node("session:computer/node-1"))
        #expect(WorkspaceRoute.notification(["route": 2]) == nil)

        let tooLong = "/w/" + String(repeating: "a", count: 254)
        let multiByte = "/w/" + String(repeating: "é", count: 127)
        for invalid in ["https://evil", "//evil", "/w/../secret", "/w/a//b", "/w/a b", "/w/a\t", "/w/a\u{0085}",
                        "/w/a\u{2003}", "/w/a\\b", "/w/%2E%2e/secret", "/w/%2Fbad", "/w/a%20b", "/w/a%5Cb",
                        "/w/%00", "/w/%FF", "/w/%", tooLong, multiByte] {
            #expect(!WorkspaceRoute.isValid(invalid), "Accepted \(invalid.debugDescription)")
            #expect(WorkspaceRoute(invalid) == nil)
        }
        #expect(WorkspaceRoute.isValid("/w/" + String(repeating: "a", count: 253)))
        #expect(WorkspaceRoute.isValid("/notes"))
        #expect(WorkspaceRoute("/notes") == nil)
        #expect(WorkspaceRoute.isValid("/w/a\u{200D}b")) // Unicode format characters are outside Go's control category.
    }

    @Test func decodesCapbridgeManifestAndEncodesRevisionedLayout() throws {
        let json = """
        {
          "version": 1, "revision": 12, "default_tab": "home",
          "tabs": [
            {"key":"exec_pools","title":"Pools","path":"/w/exec_pools","enabled":false,"order":30},
            {"key":"home","title":"Home","path":"/w/home","enabled":true,"order":10}
          ],
          "routes": {
            "home": [{"key":"pools-strip","title":"Pools","source":"/api/v1/cap-workspace/ui/pools-strip",
                      "topics":["cap.pools.changed"],"enabled":true,"order":10}],
            "exec_pools": []
          }
        }
        """
        let manifest = try JSONDecoder().decode(WorkspaceManifest.self, from: Data(json.utf8))
        #expect(manifest.version == 1)
        #expect(manifest.revision == 12)
        #expect(manifest.defaultTab == "home")
        #expect(manifest.orderedTabs.map(\.key) == ["home", "exec_pools"])
        #expect(manifest.orderedTabs.first?.path == "/w/home")
        #expect(manifest.routes["home"]?.first?.topics == ["cap.pools.changed"])

        var update = WorkspaceLayoutUpdate(manifest)
        update.tabs.reverse()
        update.tabs[0].enabled = true
        update.updateOrder()
        let body = try JSONEncoder().encode(update)
        let wire = try #require(try JSONSerialization.jsonObject(with: body) as? [String: Any])
        #expect(wire["revision"] as? Int == 12)
        let tabs = try #require(wire["tabs"] as? [[String: Any]])
        #expect(tabs.first?["key"] as? String == "exec_pools")
        #expect(tabs.first?["order"] as? Int == 0)
        #expect(tabs.first?["enabled"] as? Bool == true)
        #expect(tabs.first?["title"] == nil)
        #expect((wire["routes"] as? [String: [[String: Any]]])?["home"]?.first?["key"] as? String == "pools-strip")
    }

    @Test func normalizesBothBlockEnvelopes() throws {
        let bridge = """
        {"key":"tree-page","title":"Sessions","status":"ready","primitives":[
          {"type":"progress","title":"Usage","value":4,"max":10},
          {"type":"disclosureList","items":[
            {"id":"session:computer/root","parent_id":"","title":"Root","actions":[
              {"type":"open_sheet","label":"Details","path":"/api/v1/cap-workspace/ui/tree-node/session:computer%2Froot"}]},
            {"id":"child","parent_id":"session:computer/root","title":"Child","status_label":"Needs you"}
          ]},
          {"type":"picker","key":"slot","title":"Pool","value":"","options":[{"value":"","label":"Default"}],
           "value_key":"pool_id","action":{"type":"post","label":"Choose Pool","path":"/api/v1/cap-workspace/actions/pools/slot",
                                           "payload":{"slot_id":"slot"}}}
        ]}
        """
        let view = try JSONDecoder().decode(WorkspaceBlockView.self, from: Data(bridge.utf8))
        let rows = try #require(view.sections.first?.items)
        try #require(rows.count == 3)
        #expect(rows[0].fields.value?.double == 4)
        #expect(rows[1].disclosure?.last?.parentID == "session:computer/root")
        #expect(rows[1].disclosure?.first?.actions?.first?.destination == .openSheet)
        #expect(rows[2].fields.action?.payload?["slot_id"]?.string == "slot")
        #expect(rows[2].fields.valueKey == "pool_id")

        let sectioned = """
        {"version":1,"title":"Workspace","subtitle":"Overview","sections":[
          {"key":"details","items":[
            {"type":"row","title":"Review","swipe_actions":[{"label":"Approve","action":{"kind":"http",
               "url":"/api/v1/cap-workspace/actions/tree/approve","confirm":"Approve this request?"}}]},
            {"type":"breadcrumb","parts":[{"label":"Parent"}]},
            {"type":"fileTree","nodes":[{"path":"README.md","status":"modified"}]},
            {"type":"diff","text":"+Heading"}
          ]}
        ]}
        """
        let other = try JSONDecoder().decode(WorkspaceBlockView.self, from: Data(sectioned.utf8))
        let items = try #require(other.sections.first?.items)
        try #require(items.count == 4)
        #expect(items[0].fields.swipeActions?.first?.action.confirm == "Approve this request?")
        #expect(items[1].crumbs?.first?.label == "Parent")
        #expect(items[2].files?.first?.path == "README.md")
        #expect(items[3].fields.text == "+Heading")
        #expect(try JSONDecoder().decode(WorkspaceBlockView.self, from: JSONEncoder().encode(other)) == other)
    }

    @Test func buildsDisclosureRowsAndHidesCollapsedDescendants() {
        let nodes = [
            DisclosureNode(key: "leaf", parentID: "child", title: "Leaf"),
            DisclosureNode(key: "root", title: "Root"),
            DisclosureNode(key: "child", parentID: "root", title: "Child"),
            DisclosureNode(key: "orphan", parentID: "missing", title: "Orphan")
        ]
        let tree = WorkspaceTreeBuilder.Tree(nodes)
        #expect(tree.rows().map(\.id) == ["root", "child", "leaf", "orphan"])
        #expect(tree.rows().map(\.depth) == [0, 1, 2, 0])
        #expect(tree.rows(expansion: ["root": false]).map(\.id) == ["root", "orphan"])
        #expect(tree.rows(expansion: ["child": false]).map(\.id) == ["root", "child", "orphan"])
    }

    @Test func cutsCyclesAndKeepsEveryUniqueNode() {
        let nodes = [
            DisclosureNode(key: "a", parentID: "b", title: "A"),
            DisclosureNode(key: "b", parentID: "a", title: "B"),
            DisclosureNode(key: "c", parentID: "b", title: "C"),
            DisclosureNode(key: "self", parentID: "self", title: "Self"),
            DisclosureNode(key: "a", title: "Duplicate")
        ]
        let rows = WorkspaceTreeBuilder.Tree(nodes).rows()
        #expect(rows.map(\.id) == ["a", "b", "c", "self"])
        #expect(rows.map(\.depth) == [0, 1, 2, 0])
    }

    @Test func restrictsWorkspaceSourcesAndPreservesEncodedNodeIDs() throws {
        let source = "/api/v1/cap-workspace/ui/pools-strip"
        #expect(WorkspaceStore.safeSource(source) == source)
        for invalid in ["/api/v1/auth/tokens", "/api/v1/cap-workspace/ui/../manifest", "/api/v1/cap-workspace/ui/%2e%2e/manifest",
                        "/api/v1/cap-workspace/ui/%252e%252e/manifest", "/api/v1/cap-workspace/./manifest",
                        "//example.com/api/v1/cap-workspace/ui/pools-strip", "/api/v1/cap-workspace-other/ui/item"] {
            #expect(WorkspaceStore.safeSource(invalid) == nil)
        }
        let node = try #require(WorkspaceEndpoint.nodeSource("session:computer/root"))
        #expect(WorkspaceEndpoint(node)?.path == "/api/v1/cap-workspace/ui/tree-node/session%3Acomputer%2Froot")
        let filtered = try #require(WorkspaceEndpoint("/api/v1/cap-workspace/ui/tree-page?filter=in_review"))
        #expect(filtered.path == "/api/v1/cap-workspace/ui/tree-page")
        #expect(filtered.query.first?.name == "filter")
        #expect(filtered.query.first?.value == "in_review")
    }

    @Test func decodesUnifiedExtensionViewAndLegacyWorkspacePayloads() throws {
        let directWire = """
        {
          "title": "Execution Pools",
          "sections": [
            {
              "title": "Summary",
              "items": [
                {"type": "stat", "label": "Active Pools", "value": "3"}
              ]
            }
          ]
        }
        """
        switch try WorkspaceBlockPayload.decode(from: Data(directWire.utf8)) {
        case .extensionView(let view):
            #expect(view.title == "Execution Pools")
            #expect(view.sections.count == 1)
            #expect(view.sections.first?.title == "Summary")
        case .legacy:
            Issue.record("Expected direct wire JSON to decode as .extensionView")
        }

        let envelopedWire = """
        {
          "version": 1,
          "format": "extension_view",
          "view": {
            "title": "Session Trees",
            "sections": [{"title": "Active", "items": []}]
          }
        }
        """
        switch try WorkspaceBlockPayload.decode(from: Data(envelopedWire.utf8)) {
        case .extensionView(let view):
            #expect(view.title == "Session Trees")
            #expect(view.sections.count == 1)
        case .legacy:
            Issue.record("Expected enveloped extension_view JSON to decode as .extensionView")
        }

        let legacyPayload = """
        {
          "version": 1,
          "key": "pools-strip",
          "title": "Pools",
          "primitives": [{"type": "statGrid", "stats": [{"label": "Ready", "value": 2}]}]
        }
        """
        switch try WorkspaceBlockPayload.decode(from: Data(legacyPayload.utf8)) {
        case .legacy(let block):
            #expect(block.title == "Pools")
            #expect(block.sections.count == 1)
        case .extensionView:
            Issue.record("Expected legacy primitives JSON to decode as .legacy")
        }
    }

    @Test @MainActor func extensionControllerRoutesPrefixesAndOpenActions() async throws {
        #expect(WorkspaceExtensionBlockController.componentPrefix(of: "/api/v1/cap-workspace/ui/pools-page?ui=wire") == "cap-workspace")
        #expect(WorkspaceExtensionBlockController.actionPath(for: "/api/v1/custom_comp/ui/overview") == "/api/v1/custom_comp/ui-action")
        #expect(WorkspaceExtensionBlockController.actionPath(for: "/not-api/foo") == nil)

        let controller = WorkspaceExtensionBlockController(
            baseSource: "/api/v1/cap-workspace/ui/pools-page",
            activeSource: "/api/v1/cap-workspace/ui/pools-page",
            store: nil
        )
        let sessionOutcome = await controller.perform(ExtensionAction(id: "open", open: "persona://session/mac-1/sess-9"))
        #expect(sessionOutcome.openTarget == .session(machine: "mac-1", session: "sess-9"))

        let webOutcome = await controller.perform(ExtensionAction(id: "docs", open: "https://example.com/pools"))
        #expect(webOutcome.url == URL(string: "https://example.com/pools"))

        let opaqueState = #"{"q":"a&b=1+2#frag","path":"../nested"}"#
        let push = ExtensionPush(ui: "tree-node/node-1?tab=logs", state: opaqueState)
        let detail = try #require(WorkspaceExtensionBlockController.detailSource(for: push, prefix: "cap-workspace"))
        let endpoint = try #require(WorkspaceEndpoint(detail))
        #expect(endpoint.path == "/api/v1/cap-workspace/ui/tree-node/node-1")
        #expect(endpoint.query.first(where: { $0.name == "tab" })?.value == "logs")
        #expect(endpoint.query.first(where: { $0.name == "state" })?.value == opaqueState)
    }
}
