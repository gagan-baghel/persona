import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Settings › Advanced › Labs (#18803, #18885): reads/writes `agents_highlights` on `GET/PUT /api/v1/assistant`
/// with optimistic lock `expected_agents_highlights`, handles `409 configuration_conflict`, degrades cleanly on
/// older hubs, and registers Labs under Settings › Advanced.
@MainActor
struct LabsSettingsTests {
    #if os(iOS)
    @Test func terminalNativeVTDefaultsOffAndPersistsBothSwitchValues() throws {
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }

        let section = DeviceLabsSection(defaults: defaults)
        let terminal = StoredValue(wrappedValue: false, TerminalPrefs.nativeVT, store: defaults)
        let toggle = section.$terminalNativeVT
        #expect(defaults.object(forKey: "terminalNativeVT") == nil)
        #expect(!toggle.wrappedValue && !terminal.wrappedValue)

        toggle.wrappedValue = true
        #expect(terminal.wrappedValue)
        #expect(defaults.persistentDomain(forName: suite)?["terminalNativeVT"] as? Bool == true)
        #expect(DeviceLabsSection(defaults: defaults).terminalNativeVT)

        toggle.wrappedValue = false
        #expect(!terminal.wrappedValue)
        #expect(defaults.persistentDomain(forName: suite)?["terminalNativeVT"] as? Bool == false)
        #expect(!DeviceLabsSection(defaults: defaults).terminalNativeVT)
    }
    #endif

    private static let offState = #"""
    {"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant","agents_highlights":false,"worktree_build_cache":false,"settings_v2":true}
    """#
    private static let onState = #"""
    {"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant","agents_highlights":true,"worktree_build_cache":true,"settings_v2":true}
    """#
    private static let olderHubState = #"""
    {"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant"}
    """#
    private static func settingsV2State(_ enabled: Bool) -> String {
        """
        {"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"work","settings_v2":\(enabled)}
        """
    }

    private final class Seen {
        var toasts: [Toast] = []
        var saved: [APIClient.AssistantState] = []
    }

    private func makeModel(_ hub: FakeHub, shown: String? = nil, held: APIClient.AssistantState? = nil, seen: Seen = Seen()) -> LabsSettingsModel {
        LabsSettingsModel(deps: .init(api: { hub.client.showing(shown) }, held: { held },
                                      saved: { seen.saved.append($0) }, toast: { seen.toasts.append($0) }))
    }

    private static func jsonObject(_ data: Data?) -> [String: Any] {
        data.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] } ?? [:]
    }

    @Test func defaultsOffAndWritesWithOptimisticLockAndManagerHeader() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.offState)
        hub.on("PUT", "/api/v1/assistant", json: Self.onState)

        let seen = Seen()
        let page = makeModel(hub, seen: seen)
        await page.load()

        #expect(page.isSupported(.agentsHighlights))
        #expect(page.value(for: .agentsHighlights) == false)
        #expect(page.conflictMessage == nil && page.error == nil)
        seen.saved.removeAll()

        await page.set(.agentsHighlights, to: true)
        let puts = hub.sent("PUT", "/api/v1/assistant")
        #expect(puts.count == 1)
        #expect(puts[0].headers[APIClient.managerHeader] == "assistant")
        let body = Self.jsonObject(puts[0].body)
        #expect(body.count == 2)
        #expect(body["agents_highlights"] as? Bool == true)
        #expect(body["expected_agents_highlights"] as? Bool == false)
        #expect(body["settings_v2"] == nil)
        #expect(page.value(for: .agentsHighlights) == true)
        #expect(seen.saved.count == 1 && seen.saved[0].agentsHighlights == true)
        #expect(seen.toasts.isEmpty && page.saving.isEmpty)
    }

    @Test func conflict409ShowsNoticeRollsBackAndReloadsLatestValue() async throws {
        let hub = FakeHub()
        var reads = 0
        hub.on("GET", "/api/v1/assistant") { _ in
            reads += 1
            return Data((reads == 1 ? Self.offState : Self.onState).utf8)
        }
        hub.on("PUT", "/api/v1/assistant") { _ in
            throw APIError(status: 409, message: "agents_highlights was updated elsewhere",
                           fields: ["code": "configuration_conflict"])
        }

        let seen = Seen()
        let page = makeModel(hub, seen: seen)
        await page.load()
        #expect(page.value(for: .agentsHighlights) == false)
        seen.saved.removeAll()

        await page.set(.agentsHighlights, to: true)
        #expect(page.conflictMessage != nil && !(page.conflictMessage?.isEmpty ?? true), "409 conflict surfaces user notice")
        #expect(seen.toasts.map(\.style) == [.error])
        #expect(reads == 2, "409 reloads the latest state from the hub")
        #expect(page.value(for: .agentsHighlights) == true, "reloaded hub state wins after conflict")
        #expect(seen.saved.count == 1 && seen.saved[0].agentsHighlights == true, "synced reloaded value to AppModel")
        #expect(page.saving.isEmpty)

        page.clearConflict()
        #expect(page.conflictMessage == nil)
    }

    @Test func olderHubWithoutAgentsHighlightsIsReadOnly() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.olderHubState)
        let page = makeModel(hub)
        await page.load()

        #expect(page.state != nil)
        #expect(!page.isSupported(.agentsHighlights))
        #expect(page.value(for: .agentsHighlights) == false)
        await page.set(.agentsHighlights, to: true)
        #expect(hub.sent("PUT", "/api/v1/assistant").isEmpty)
    }

    @Test func unconfirmedOrMismatchedManagerEchoRollsBack() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.offState)
        // Hub returns off despite requesting on -> unconfirmed.
        hub.on("PUT", "/api/v1/assistant", json: Self.offState)

        let seen = Seen()
        let page = makeModel(hub, seen: seen)
        await page.load()
        seen.saved.removeAll()
        await page.set(.agentsHighlights, to: true)
        #expect(page.value(for: .agentsHighlights) == false)
        #expect(seen.toasts.map(\.style) == [.error] && seen.saved.isEmpty)

        // Hub returns wrong manager -> rollback.
        hub.on("PUT", "/api/v1/assistant", json: Self.onState.replacingOccurrences(of: #""manager":"assistant""#, with: #""manager":"other""#))
        await page.set(.agentsHighlights, to: true)
        #expect(page.value(for: .agentsHighlights) == false)
        #expect(seen.toasts.count == 2 && seen.saved.isEmpty)
    }

    @Test func routesToNamedNonDefaultAssistant() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.offState.replacingOccurrences(of: #""manager":"assistant""#, with: #""manager":"work""#))
        hub.on("PUT", "/api/v1/assistant", json: Self.onState.replacingOccurrences(of: #""manager":"assistant""#, with: #""manager":"work""#))
        let page = makeModel(hub, shown: "work")
        await page.load()
        await page.set(.agentsHighlights, to: true)
        #expect(hub.requests.map { $0.headers[APIClient.managerHeader] } == ["work", "work"])
        #expect(page.value(for: .agentsHighlights) == true)
    }

    @Test func worktreeBuildCacheDefaultsOffAndWritesWithOptimisticLockAndConflictReload() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.offState)
        hub.on("PUT", "/api/v1/assistant", json: Self.onState)

        let seen = Seen()
        let page = makeModel(hub, seen: seen)
        await page.load()

        #expect(page.isSupported(.worktreeBuildCache))
        #expect(page.value(for: .worktreeBuildCache) == false)
        seen.saved.removeAll()

        await page.set(.worktreeBuildCache, to: true)
        let puts = hub.sent("PUT", "/api/v1/assistant")
        #expect(puts.count == 1)
        let body = Self.jsonObject(puts[0].body)
        #expect(body.count == 2)
        #expect(body["worktree_build_cache"] as? Bool == true)
        #expect(body["expected_worktree_build_cache"] as? Bool == false)
        #expect(page.value(for: .worktreeBuildCache) == true)
        #expect(seen.saved.count == 1 && seen.saved[0].worktreeBuildCache == true)

        hub.on("GET", "/api/v1/assistant", json: Self.olderHubState)
        let oldPage = makeModel(hub)
        await oldPage.load()
        #expect(!oldPage.isSupported(.worktreeBuildCache))

        let conflictHub = FakeHub()
        var conflictReads = 0
        conflictHub.on("GET", "/api/v1/assistant") { _ in
            conflictReads += 1
            return Data((conflictReads == 1 ? Self.offState : Self.onState).utf8)
        }
        conflictHub.on("PUT", "/api/v1/assistant") { _ in
            throw APIError(status: 409, message: "worktree_build_cache was updated elsewhere",
                           fields: ["code": "configuration_conflict"])
        }
        let conflictSeen = Seen()
        let conflictPage = makeModel(conflictHub, seen: conflictSeen)
        await conflictPage.load()
        conflictSeen.saved.removeAll()

        await conflictPage.set(.worktreeBuildCache, to: true)
        #expect(conflictPage.conflictMessage != nil && !(conflictPage.conflictMessage?.isEmpty ?? true))
        #expect(conflictReads == 2)
        #expect(conflictPage.value(for: .worktreeBuildCache) == true)
        #expect(conflictSeen.saved.last?.worktreeBuildCache == true)
    }

    @Test func assistantStateIgnoresRetiredLayoutValues() throws {
        for enabled in [true, false] {
            let state = try JSONDecoder().decode(APIClient.AssistantState.self, from: Data(Self.settingsV2State(enabled).utf8))
            #expect(state.manager == "work")
            let encoded = try JSONEncoder().encode(state)
            let body = try #require(JSONSerialization.jsonObject(with: encoded) as? [String: Any])
            #expect(body["settings_v2"] == nil)
        }
    }

    @Test func labsWriteBodiesOmitSettingsV2() throws {
        let encoder = JSONEncoder()
        for experiment in LabExperiment.allCases {
            for value in [true, false] {
                let data = try encoder.encode(experiment.writeBody(value: value, expected: !value))
                let body = try #require(JSONSerialization.jsonObject(with: data) as? [String: Bool])
                #expect(body.count == 2)
                #expect(body["settings_v2"] == nil)
            }
        }
        let empty = try encoder.encode(APIClient.AssistantConfigBody())
        #expect(String(decoding: empty, as: UTF8.self) == "{}")
    }

    @Test func collaborationRolesWritesBothCASValuesAndOnlyToTheShownAssistant() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.collaborationState(false))
        let seen = Seen()
        let page = makeModel(hub, shown: "work", seen: seen)
        await page.load()
        #expect(page.isSupported(.collaborationRoles))
        #expect(!page.value(for: .collaborationRoles))

        for enabled in [true, false] {
            hub.on("PUT", "/api/v1/assistant", json: Self.collaborationState(enabled))
            await page.set(.collaborationRoles, to: enabled)
            #expect(page.value(for: .collaborationRoles) == enabled)
        }

        let puts = hub.sent("PUT", "/api/v1/assistant")
        #expect(puts.count == 2)
        for (request, enabled) in zip(puts, [true, false]) {
            #expect(request.headers[APIClient.managerHeader] == "work")
            let body = Self.jsonObject(request.body)
            #expect(body.count == 2)
            #expect(body["collaboration_roles"] as? Bool == enabled)
            #expect(body["expected_collaboration_roles"] as? Bool == !enabled)
        }
        #expect(seen.saved.compactMap(\.collaborationRoles) == [false, true, false])
        #expect(seen.toasts.isEmpty)
    }

    @Test func collaborationRolesStaysReadOnlyOnALegacyHubAndReloadsWhenSettingsChange() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.olderHubState)
        let page = makeModel(hub)
        await page.load()
        #expect(!page.isSupported(.collaborationRoles))
        await page.set(.collaborationRoles, to: true)
        #expect(!page.value(for: .collaborationRoles))
        #expect(hub.sent("PUT", "/api/v1/assistant").isEmpty)
        #expect(page.error == nil)

        let event = try #require(ServerEvent.decode(Data(#"{"type":"assistant_settings","manager":"work"}"#.utf8)))
        guard case .assistantSettings(let manager) = event else {
            Issue.record("Expected an assistant settings event")
            return
        }
        #expect(manager == "work")
        #expect(!AppModel.assistantSettingsConcerns(eventManager: manager, shownManager: "other",
                                                     defaultManager: "assistant", loadedManager: "other"))
        #expect(AppModel.assistantSettingsConcerns(eventManager: manager, shownManager: "work",
                                                    defaultManager: "assistant", loadedManager: "work"))
        hub.on("GET", "/api/v1/assistant", json: Self.collaborationState(true))
        await page.load()
        #expect(page.isSupported(.collaborationRoles))
        #expect(page.value(for: .collaborationRoles))
    }

    @Test func collaborationRolesCASConflictReconcilesWithTheHub() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.collaborationState(false))
        let page = makeModel(hub, shown: "work")
        await page.load()
        hub.on("PUT", "/api/v1/assistant") { _ in
            throw APIError(status: 409, message: "Changed on another device")
        }
        hub.on("GET", "/api/v1/assistant", json: Self.collaborationState(true))
        await page.set(.collaborationRoles, to: true)
        #expect(page.conflictMessage != nil)
        #expect(page.value(for: .collaborationRoles))
        #expect(hub.sent("GET", "/api/v1/assistant").count == 2)
    }

    @Test func staleAssistantReadCannotReenableRolesAfterANewerReadOrWrite() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let app = AppModel(stateFolder: folder)
        let enabled = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(Self.collaborationState(true).utf8))
        let disabled = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(Self.collaborationState(false).utf8))

        #expect(!app.collaborationRolesEnabled)
        let first = app.beginAssistantSettingsRead()
        let second = app.beginAssistantSettingsRead()
        #expect(app.assistantSettingsReadSaved(disabled, sequence: second))
        #expect(!app.assistantSettingsReadSaved(enabled, sequence: first))
        #expect(!app.collaborationRolesEnabled)

        let beforeWrite = app.beginAssistantSettingsRead()
        app.assistantSettingsSaved(enabled)
        #expect(app.collaborationRolesManager == "work")
        #expect(!app.assistantSettingsReadSaved(disabled, sequence: beforeWrite))
        #expect(app.collaborationRolesEnabled)
    }

    private static func collaborationState(_ enabled: Bool) -> String {
        """
        {"machine_id":"box","launcher":"runner","cwd":"/a","conversations":[],"manager":"work","collaboration_roles":\(enabled)}
        """
    }

    @Test func labsCatalogPlacementAndExperimentAreas() throws {
        #expect(LabExperiment.Area.allCases == [.agents, .assistant])
        #expect(LabExperiment.allCases == [.agentsHighlights, .worktreeBuildCache, .collaborationRoles])
        #expect(LabExperiment.experiments(in: .agents) == [.agentsHighlights, .worktreeBuildCache])
        #expect(LabExperiment.experiments(in: .assistant) == [.collaborationRoles])

        let entry = try #require(SettingsCatalog.entries.first { $0.id == "labs" })
        #expect(entry.tier == .advanced)
        #expect(entry.group == .assistant)
        #expect(entry.page == .labs)
        #expect(entry.rowID == "settings-labs")
        #expect(!SettingsCatalog.core.contains("labs"))
        #expect(SettingsCatalog.advanced.contains("labs"))
        #expect(SettingsCatalog.search("实验室").contains { $0.id == "labs" })
        #expect(SettingsCatalog.search("highlights").contains { $0.id == "labs" })

        let hub = FakeHub()
        let demoModel = AppModel(stateFolder: FileManager.default.temporaryDirectory.appending(path: "labs-demo-" + UUID().uuidString))
        demoModel.linkHooksForTests = (transport: try #require(hub.client.transport), socket: { SyncSocket() })
        demoModel.connectOnly(.demo)
        #expect(!entry.shows(in: demoModel), "Labs requires a paired hub")
        #expect(SettingsPage.labs.belongsToCurrentAssistant(in: demoModel))
    }
}
