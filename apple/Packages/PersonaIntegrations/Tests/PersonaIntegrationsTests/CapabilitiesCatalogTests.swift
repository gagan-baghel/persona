import Foundation
import PersonaIntegrations
import Testing

struct CapabilitiesCatalogTests {
    private static var repoRoot: URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent() // PersonaIntegrationsTests
            .deletingLastPathComponent() // Tests
            .deletingLastPathComponent() // PersonaIntegrations
            .deletingLastPathComponent() // Packages
            .deletingLastPathComponent() // apple
            .deletingLastPathComponent() // repo root
    }

    private struct FixtureDocument: Decodable {
        struct Case: Decodable {
            struct Expected: Decodable {
                let catalog: CapabilityCatalog?
                let detail: CapabilityDetail?
            }
            let name: String
            let expected: Expected
        }
        let cases: [Case]
    }

    @Test func decodesSharedCapabilitiesCatalogFixtures() throws {
        let url = Self.repoRoot.appending(path: "spec/fixtures/capabilities-catalog/views.json")
        let data = try Data(contentsOf: url)
        let doc = try JSONDecoder().decode(FixtureDocument.self, from: data)
        #expect(doc.cases.count == 4)

        let catalogCase = try #require(doc.cases.first?.expected.catalog)
        #expect(catalogCase.total == 2)
        #expect(catalogCase.categories.count == 10)
        #expect(catalogCase.categories.last?.id == IntegrationCategoryID("study-notes"))
        #expect(catalogCase.categories.last?.icon == nil)
        #expect(catalogCase.categories.last?.count == 1)

        let extItem = try #require(catalogCase.items.first)
        #expect(extItem.ref.kind == .`extension`)
        #expect(extItem.origin == .installedExtension)
        #expect(extItem.categories == [IntegrationCategoryID("study-notes"), IntegrationCategoryID("data")])
        #expect(extItem.contributions?.first?.point == CapabilityContributionPointID("connectors"))

        let builtinItem = try #require(catalogCase.items.last)
        #expect(builtinItem.ref.kind == .builtinModule)
        #expect(builtinItem.origin == .builtinModule)
        #expect(builtinItem.tier == .advanced)
        #expect(builtinItem.availability.state == .moduleOff)
        #expect(builtinItem.moduleLifecycle?.moduleId == CapabilityModuleID("execution-pools"))
        #expect(builtinItem.moduleLifecycle?.compiled == true)
        #expect(builtinItem.moduleLifecycle?.enabled == false)
        #expect(builtinItem.moduleLifecycle?.loaded == false)
        #expect(builtinItem.moduleLifecycle?.restartRequired == false)
        #expect(builtinItem.moduleLifecycle?.hotReload == false)

        let disabledDetail = try #require(doc.cases[1].expected.detail)
        #expect(disabledDetail.item.ref.kind == .builtinModule)
        #expect(disabledDetail.item.moduleLifecycle?.reason == CapabilityLifecycleReason("Execution pools are switched off."))
        #expect(disabledDetail.sections.isEmpty)

        let contribDetail = try #require(doc.cases[2].expected.detail)
        #expect(contribDetail.item.contributions?.first?.names == ["Notes library"])
        #expect(contribDetail.sections.count == 3)
        #expect(contribDetail.sections[0].kind == .connection)
        #expect(contribDetail.sections[0].edit == .settings)
        #expect(contribDetail.sections[0].credentialsEdit == .readOnly)
        #expect(contribDetail.sections[1].kind == .routing)
        #expect(contribDetail.sections[1].edit == .readOnly)
        #expect(contribDetail.sections[2].kind == .configuration)
        #expect(contribDetail.sections[2].edit == .settings)

        let unresolvedDetail = try #require(doc.cases[3].expected.detail)
        #expect(unresolvedDetail.item.origin == .standaloneConnector)
        #expect(unresolvedDetail.item.availability.state == .unavailable)
        #expect(unresolvedDetail.item.availability.reason == .readFailed)
        #expect(unresolvedDetail.item.relationshipIssue == .ownerUnavailable)
    }

    @Test func negotiatesCapabilitiesCatalogWithLangAndFallsBackForOlderManagers() async throws {
        let roster = """
        {"default":"assistant","managers":[
            {"id":"assistant","name":"Personal","online":true,"capabilities_catalog_v1":true,"integrations_projection_v1":true},
            {"id":"m-older","name":"Older","online":true,"integrations_projection_v1":true},
            {"id":"m-legacy","name":"Legacy","online":true}
        ]}
        """
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities?lang=zh-Hans", "assistant", body: Self.sampleCatalog(manager: "assistant")),
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/integrations", "m-older", body: Fixtures.emptyCatalog),
            .init("GET", "/api/v1/managers", nil, body: roster),
        ] + Fixtures.legacyCollections(manager: "m-legacy"))

        let client = IntegrationsClient(
            baseURL: URL(string: "https://example.com")!,
            usesExtensionRoutes: true,
            language: { "zh-Hans" }
        ) { request in
            try await hub.respond(request)
        }

        guard case .capabilities(let capCatalog) = try await client.catalog(for: IntegrationManagerID("assistant")) else {
            Issue.record("Expected capabilities_catalog_v1 response")
            return
        }
        #expect(capCatalog.total == 2)
        #expect(capCatalog.categories.count == 2)

        guard case .projection(let projCatalog) = try await client.catalog(for: IntegrationManagerID("m-older")) else {
            Issue.record("Expected older manager to fall back to integrations_projection_v1")
            return
        }
        #expect(projCatalog.counts.all == 0)

        guard case .legacy(let legacyCatalog) = try await client.catalog(for: IntegrationManagerID("m-legacy")) else {
            Issue.record("Expected legacy manager to fall back to domain collections")
            return
        }
        #expect(legacyCatalog.manager == IntegrationManagerID("m-legacy"))
        await hub.assertConsumed()
    }

    @Test(arguments: [403, 404, 503])
    func advertisedCapabilitiesErrorsDoNotFallBackToLegacyOrOtherManager(_ status: Int) async {
        let roster = """
        {"default":"assistant","managers":[
            {"id":"assistant","name":"Personal","online":true,"capabilities_catalog_v1":true,"integrations_projection_v1":true},
            {"id":"m-work","name":"Work","online":true,"capabilities_catalog_v1":true}
        ]}
        """
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities", "assistant", status: status, body: #"{"code":"denied","error":"Denied"}"#),
        ])
        await #expect(throws: IntegrationFailure.http(status: status, code: "denied", message: "Denied")) {
            try await hub.client.catalog(for: IntegrationManagerID("assistant"))
        }
        await hub.assertConsumed()
    }

    @Test func opensDetailForBuiltinModuleAndUnknownKindWithoutRejection() async throws {
        let builtinRef = CapabilityRef(
            manager: CapabilityManagerID("assistant"),
            kind: .builtinModule,
            id: CapabilityResourceID("execution-pools")
        )
        let unknownRef = CapabilityRef(
            manager: CapabilityManagerID("assistant"),
            kind: .unknown("future_widget"),
            id: CapabilityResourceID("custom-1")
        )
        let builtinDetailBody = """
        {
          "item": {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "execution-pools"},
            "name": "Execution Pools",
            "origin": "builtin_module",
            "categories": ["models_engines"],
            "tier": "advanced",
            "availability": {"state": "module_off"},
            "module_lifecycle": {
              "module_id": "execution-pools",
              "enabled": false,
              "loaded": false,
              "compiled": true,
              "restart_required": false,
              "hot_reload": false
            }
          },
          "sections": []
        }
        """
        let unknownDetailBody = """
        {
          "item": {
            "ref": {"manager": "assistant", "kind": "future_widget", "id": "custom-1"},
            "name": "Future Widget",
            "origin": "future_origin",
            "categories": ["custom-cat"],
            "tier": "future_tier",
            "availability": {"state": "available"},
            "contributions": [{"point": "future_point", "count": 2, "names": ["alpha", "beta"]}]
          },
          "sections": []
        }
        """
        let hub = ScriptedHub([
            .init("GET", "/api/v1/assistant/capabilities/builtin_module/execution-pools?lang=ja", "assistant", body: builtinDetailBody),
            .init("GET", "/api/v1/assistant/capabilities/future_widget/custom-1?lang=ja", "assistant", body: unknownDetailBody),
        ])
        let client = IntegrationsClient(
            baseURL: URL(string: "https://example.com")!,
            usesExtensionRoutes: true,
            language: { "ja" }
        ) { request in
            try await hub.respond(request)
        }

        let builtinDetail = try await client.capabilityDetail(for: builtinRef)
        #expect(builtinDetail.item.ref == builtinRef)
        #expect(builtinDetail.item.availability.state == .moduleOff)

        let unknownDetail = try await client.capabilityDetail(for: unknownRef)
        #expect(unknownDetail.item.ref.kind == .unknown("future_widget"))
        #expect(unknownDetail.item.origin == .unknown("future_origin"))
        #expect(unknownDetail.item.tier == .unknown("future_tier"))
        #expect(unknownDetail.item.categories == [IntegrationCategoryID("custom-cat")])
        #expect(unknownDetail.item.contributions?.first?.point == CapabilityContributionPointID("future_point"))
        await hub.assertConsumed()
    }

    @Test func rejectsForeignManagerScopeInCapabilitiesCatalogAndDetail() async {
        let roster = """
        {"default":"assistant","managers":[
            {"id":"assistant","name":"Personal","online":true,"capabilities_catalog_v1":true}
        ]}
        """
        let ref = CapabilityRef(
            manager: CapabilityManagerID("assistant"),
            kind: .builtinModule,
            id: CapabilityResourceID("second-opinion")
        )
        let wrongHeaderDetail = """
        {
          "item": {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "second-opinion"},
            "name": "Second Opinion",
            "origin": "builtin_module",
            "categories": ["skills_tools"],
            "tier": "advanced",
            "availability": {"state": "available"}
          },
          "sections": []
        }
        """
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities", "assistant", body: Self.sampleCatalog(manager: "m-work")),
            .init("GET", "/api/v1/assistant/capabilities/builtin_module/second-opinion", "assistant", body: wrongHeaderDetail, responseManager: "m-work"),
        ])
        await #expect(throws: IntegrationFailure.scopeMismatch) {
            try await hub.client.catalog(for: IntegrationManagerID("assistant"))
        }
        await #expect(throws: IntegrationFailure.scopeMismatch) {
            try await hub.client.capabilityDetail(for: ref)
        }
        await hub.assertConsumed()
    }

    @Test @MainActor func hotModuleToggleAppliesLiveWithoutRestartPrompt() async throws {
        let roster = """
        {"default":"assistant","managers":[
            {"id":"assistant","name":"Personal","online":true,"capabilities_catalog_v1":true}
        ]}
        """
        let ref = CapabilityRef(
            manager: CapabilityManagerID("assistant"),
            kind: .builtinModule,
            id: CapabilityResourceID("second-opinion")
        )
        let offDetail = Self.moduleDetail(id: "second-opinion", enabled: false, loaded: false, hotReload: true, restartRequired: false)
        let onDetail = Self.moduleDetail(id: "second-opinion", enabled: true, loaded: true, hotReload: true, restartRequired: false)
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities", "assistant", body: Self.allOffCatalog(manager: "assistant")),
            .init("GET", "/api/v1/assistant/capabilities/builtin_module/second-opinion", "assistant", body: offDetail),
            .init("PUT", "/api/v1/assistant/modules", "assistant", body: #"{"enabled":["second-opinion"],"disabled":[],"opt_in":[],"loaded":["second-opinion"],"restart_required":false}"#),
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities", "assistant", body: Self.sampleCatalog(manager: "assistant")),
            .init("GET", "/api/v1/assistant/capabilities/builtin_module/second-opinion", "assistant", body: onDetail),
        ])
        let store = IntegrationsStore(client: hub.client, restartPollInterval: .milliseconds(5), restartTimeout: .seconds(2))

        await store.send(.selectManager(IntegrationManagerID("assistant")))
        // All-off state loads cleanly as a valid catalog with visible disabled items, not an error.
        guard case .loaded(.capabilities(let initialCatalog)) = store.viewState.catalog else {
            Issue.record("Expected all-off capabilities catalog to load")
            return
        }
        #expect(initialCatalog.items.allSatisfy { $0.availability.state == .moduleOff })

        await store.send(.openCapabilityDetail(ref))
        await store.send(.toggleBuiltInModule(moduleID: CapabilityModuleID("second-opinion"), enabled: true, targetRef: ref))

        #expect(store.viewState.moduleAction?.phase == .savedLive(enabled: true))
        #expect(store.viewState.moduleAction?.failure == nil)
        guard case .loaded(let refreshedDetail) = store.viewState.capabilityDetail?.content else {
            Issue.record("Expected refreshed capability detail after live toggle")
            return
        }
        #expect(refreshedDetail.item.moduleLifecycle?.enabled == true)
        #expect(refreshedDetail.item.moduleLifecycle?.loaded == true)
        #expect(refreshedDetail.item.moduleLifecycle?.restartRequired == false)

        let writeBody = try #require(await hub.writeBodies().first)
        let payload = try #require(JSONSerialization.jsonObject(with: writeBody) as? [String: String])
        #expect(payload == ["module": "second-opinion", "state": "enabled"])
        await hub.assertConsumed()
    }

    @Test @MainActor func coldModuleToggleRequiresRestartAndRefreshesAfterManagerComesBack() async throws {
        let roster = """
        {"default":"assistant","managers":[
            {"id":"assistant","name":"Personal","online":true,"capabilities_catalog_v1":true}
        ]}
        """
        let offlineRoster = """
        {"default":"assistant","managers":[
            {"id":"assistant","name":"Personal","online":false,"capabilities_catalog_v1":true}
        ]}
        """
        let ref = CapabilityRef(
            manager: CapabilityManagerID("assistant"),
            kind: .builtinModule,
            id: CapabilityResourceID("execution-pools")
        )
        let offDetail = Self.moduleDetail(id: "execution-pools", enabled: false, loaded: false, hotReload: false, restartRequired: false)
        let pendingDetail = Self.moduleDetail(id: "execution-pools", enabled: true, loaded: false, hotReload: false, restartRequired: true)
        let activeDetail = Self.moduleDetail(id: "execution-pools", enabled: true, loaded: true, hotReload: false, restartRequired: false)

        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities", "assistant", body: Self.allOffCatalog(manager: "assistant")),
            .init("GET", "/api/v1/assistant/capabilities/builtin_module/execution-pools", "assistant", body: offDetail),
            .init("PUT", "/api/v1/assistant/modules", "assistant", body: #"{"enabled":["execution-pools"],"disabled":[],"opt_in":[],"loaded":[],"restart_required":true}"#),
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities", "assistant", body: Self.sampleCatalog(manager: "assistant")),
            .init("GET", "/api/v1/assistant/capabilities/builtin_module/execution-pools", "assistant", body: pendingDetail),
            .init("POST", "/api/v1/managers/assistant/restart", nil, body: #"{"ok":true,"manager":"assistant","mode":"child"}"#),
            .init("GET", "/api/v1/managers", nil, body: offlineRoster),
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities", "assistant", body: Self.sampleCatalog(manager: "assistant")),
            .init("GET", "/api/v1/assistant/capabilities/builtin_module/execution-pools", "assistant", body: activeDetail),
        ])
        let store = IntegrationsStore(client: hub.client, restartPollInterval: .milliseconds(5), restartTimeout: .seconds(2))

        await store.send(.selectManager(IntegrationManagerID("assistant")))
        await store.send(.openCapabilityDetail(ref))
        await store.send(.toggleBuiltInModule(moduleID: CapabilityModuleID("execution-pools"), enabled: true, targetRef: ref))

        #expect(store.viewState.moduleAction?.phase == .idle)
        #expect(store.viewState.moduleAction?.lastReceipt?.restartRequired == true)
        guard case .loaded(let pending) = store.viewState.capabilityDetail?.content else {
            Issue.record("Expected pending-restart detail")
            return
        }
        #expect(pending.item.moduleLifecycle?.restartRequired == true)

        await store.send(.restartSelectedManager(moduleID: CapabilityModuleID("execution-pools"), targetRef: ref))
        #expect(store.viewState.moduleAction?.phase == .restarted)
        guard case .loaded(let active) = store.viewState.capabilityDetail?.content else {
            Issue.record("Expected active detail after restart")
            return
        }
        #expect(active.item.moduleLifecycle?.loaded == true)
        #expect(active.item.moduleLifecycle?.restartRequired == false)
        await hub.assertConsumed()
    }

    @Test(.timeLimit(.minutes(1)))
    @MainActor func dualManagerIsolationPreventsLateCapabilityDetailAndToggleFromCrossingScopes() async {
        let gate = RequestGate()
        let roster = """
        {"default":"assistant","managers":[
            {"id":"assistant","name":"Personal","online":true,"capabilities_catalog_v1":true},
            {"id":"m-work","name":"Work","online":true,"capabilities_catalog_v1":true}
        ]}
        """
        let refA = CapabilityRef(manager: CapabilityManagerID("assistant"), kind: .builtinModule, id: CapabilityResourceID("second-opinion"))
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities", "assistant", body: Self.sampleCatalog(manager: "assistant")),
            .init("GET", "/api/v1/assistant/capabilities/builtin_module/second-opinion", "assistant",
                  body: Self.moduleDetail(id: "second-opinion", enabled: true, loaded: true, hotReload: true, restartRequired: false), gate: gate),
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/capabilities", "m-work", body: Self.sampleCatalog(manager: "m-work")),
        ])
        let store = IntegrationsStore(client: hub.client)

        await store.send(.selectManager(IntegrationManagerID("assistant")))
        let pendingDetail = Task { await store.send(.openCapabilityDetail(refA)) }
        await gate.waitUntilStarted()

        await store.send(.selectManager(IntegrationManagerID("m-work")))
        await gate.release()
        await pendingDetail.value

        #expect(store.viewState.manager == IntegrationManagerID("m-work"))
        #expect(store.viewState.capabilityDetail == nil)
        guard case .loaded(.capabilities(let workCatalog)) = store.viewState.catalog else {
            Issue.record("Expected Manager B catalog to remain active")
            return
        }
        #expect(workCatalog.items.allSatisfy { $0.ref.manager == CapabilityManagerID("m-work") })
        await hub.assertConsumed()
    }

    private static func sampleCatalog(manager: String) -> String {
        """
        {
          "categories": [
            {"id": "skills_tools", "label": "Skills & Tools", "order": 3, "count": 1, "icon": "skills"},
            {"id": "custom-notes", "label": "Custom Notes", "order": 9, "count": 1, "icon": "nonexistent_icon"}
          ],
          "items": [
            {
              "ref": {"manager": "\(manager)", "kind": "builtin_module", "id": "second-opinion"},
              "name": "Second Opinion",
              "origin": "builtin_module",
              "categories": ["skills_tools"],
              "tier": "advanced",
              "availability": {"state": "available"},
              "module_lifecycle": {
                "module_id": "second-opinion",
                "enabled": true,
                "loaded": true,
                "compiled": true,
                "restart_required": false,
                "hot_reload": true
              }
            },
            {
              "ref": {"manager": "\(manager)", "kind": "extension", "id": "notes-ext"},
              "name": "Notes Ext",
              "origin": "installed_extension",
              "categories": ["custom-notes"],
              "tier": "featured",
              "availability": {"state": "available"}
            }
          ],
          "total": 2
        }
        """
    }

    private static func allOffCatalog(manager: String) -> String {
        """
        {
          "categories": [
            {"id": "skills_tools", "label": "Skills & Tools", "order": 3, "count": 1, "icon": "skills"},
            {"id": "models_engines", "label": "Models & Engines", "order": 5, "count": 1, "icon": "model"}
          ],
          "items": [
            {
              "ref": {"manager": "\(manager)", "kind": "builtin_module", "id": "second-opinion"},
              "name": "Second Opinion",
              "origin": "builtin_module",
              "categories": ["skills_tools"],
              "tier": "advanced",
              "availability": {"state": "module_off"},
              "module_lifecycle": {
                "module_id": "second-opinion",
                "enabled": false,
                "loaded": false,
                "compiled": true,
                "restart_required": false,
                "hot_reload": true
              }
            },
            {
              "ref": {"manager": "\(manager)", "kind": "builtin_module", "id": "execution-pools"},
              "name": "Execution Pools",
              "origin": "builtin_module",
              "categories": ["models_engines"],
              "tier": "advanced",
              "availability": {"state": "module_off"},
              "module_lifecycle": {
                "module_id": "execution-pools",
                "enabled": false,
                "loaded": false,
                "compiled": true,
                "restart_required": false,
                "hot_reload": false
              }
            }
          ],
          "total": 2
        }
        """
    }

    private static func moduleDetail(
        id: String,
        enabled: Bool,
        loaded: Bool,
        hotReload: Bool,
        restartRequired: Bool
    ) -> String {
        let state = loaded ? "available" : "module_off"
        return """
        {
          "item": {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "\(id)"},
            "name": "\(id)",
            "origin": "builtin_module",
            "categories": ["skills_tools"],
            "tier": "advanced",
            "availability": {"state": "\(state)"},
            "module_lifecycle": {
              "module_id": "\(id)",
              "enabled": \(enabled),
              "loaded": \(loaded),
              "compiled": true,
              "restart_required": \(restartRequired),
              "hot_reload": \(hotReload)
            }
          },
          "sections": []
        }
        """
    }
}
