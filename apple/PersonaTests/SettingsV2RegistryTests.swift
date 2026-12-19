import Foundation
import SwiftUI
import Testing
@testable import Persona

@MainActor
struct SettingsV2RegistryTests {
    private typealias Registry = SettingsV2Registry

    private func makeModel(demo: Bool = false, hub: FakeHub = FakeHub()) throws -> AppModel {
        let folder = FileManager.default.temporaryDirectory.appending(path: "settings-v2-" + UUID().uuidString)
        let model = AppModel(stateFolder: folder)
        model.linkHooksForTests = (transport: try #require(hub.client.transport), socket: { SyncSocket() })
        model.connectOnly(demo ? .demo : ServerConfig(url: hub.url, token: "synthetic"))
        return model
    }

    @Test func layoutAndAssistantScope() throws {
        let model = try makeModel()
        let expected: [Registry.GroupSection] = [
            .init(group: .capabilities, categories: [.models, .assistant, .automation, .agents, .integrations]),
            .init(group: .preferences, categories: [.appearance, .general, .notifications]),
            .init(group: .system, categories: [.devices, .labs])
        ]
        #expect(Registry.sections() == expected)
        let categories = Registry.sections().flatMap(\.categories)
        #expect(Set(categories.map(\.id)).count == 10)

        #expect(categories.filter(\.assistantScoped) == [.models, .assistant, .automation, .agents, .integrations])

        let devicePages = Set(Registry.entries(in: .devices, for: model).map(\.page))
        #expect(devicePages.isSuperset(of: [.pairing, .phoneData, .computers, .hubs, .hub, .sharingLinks]))
        #expect(Set(Registry.entries(in: .labs, for: model).map(\.page)) == [.about, .labs])
        #expect(Set(Registry.links(to: [.persona, .managers, .knowledgeSelection, .skills], for: model).map(\.page)) ==
                [.persona, .managers, .knowledgeSelection, .skills])
        #expect(Set(Registry.links(to: [.templates, .repositories], for: model).map(\.page)) == [.templates, .repositories])
        #expect(Set(Registry.entries(in: .automation, for: model).map(\.page)) ==
                [.assistantProfile(.routines), .assistantProfile(.runs), .assistantProfile(.taskTrust), .assistantProfile(.watches),
                 .triage, .agentFollowUp, .standingAuthorizations, .sent, .defaultPermissions])
    }

    @Test(arguments: [false, true]) func categoryDestinationsAreUnique(demo: Bool) throws {
        let model = try makeModel(demo: demo)
        for category in Registry.Category.allCases {
            let entries = Registry.entries(in: category, for: model)
            #expect(Set(entries.map(\.id)).count == entries.count, "\(category.id)")
            #expect(Set(entries.map(\.page)).count == entries.count, "\(category.id)")
        }
        #expect(Registry.entries(in: .models, for: model).map(\.id) == ["models"])
        #expect(Registry.entries(in: .appearance, for: model).map(\.page) == [.appearance])
        #expect(Registry.entries(in: .agents, for: model).map(\.page) == [.agents])
        #expect(Registry.entries(in: .assistant, for: model).map(\.page) == [.assistant])
    }

    @Test func searchRecallsEveryVisibleCatalogEntryIncludingNestedPages() throws {
        let model = try makeModel()
        for entry in SettingsCatalog.entries where entry.shows(in: model) {
            #expect(Registry.search(entry.title, for: model).entries.contains { $0.id == entry.id && $0.entry.page == entry.page },
                    "\(entry.id) is searchable")
        }
        let nested: [(String, Registry.Category, SettingsPage)] = [
            (String(localized: "Theme Color"), .appearance, .themeColor),
            (String(localized: "Interface Style"), .appearance, .style),
            (String(localized: "Light & Dark"), .appearance, .colorScheme),
            ("Claude Code", .agents, .claude),
            ("Codex", .agents, .codex),
            ("AGY", .agents, .agy),
            (String(localized: "Memory [Assistant Profile View 7a6335]"), .assistant, .assistantProfile(.memory)),
            (String(localized: "About Me"), .assistant, .assistantProfile(.notes)),
            (String(localized: "Saved Prompts"), .assistant, .assistantProfile(.prompts)),
            (String(localized: "Repositories"), .agents, .repositories),
            ("CLI", .assistant, .skills)
        ]
        for (query, category, page) in nested {
            #expect(Registry.search(query, for: model).entries.contains { $0.category == category && $0.entry.page == page },
                    "\(query) opens \(page)")
            #expect(!Registry.entries(in: category, for: model).contains { $0.page == page }, "\(query) already has a parent page")
        }
        #expect(Registry.search("  ", for: model).entries.isEmpty)
    }

    @Test func modelsSearchAliasesFindOneNativeDestination() throws {
        let model = try makeModel()
        for query in [String(localized: "Models"), "Model Settings", "模型配置"] {
            let results = Registry.search(query, for: model)
            #expect(results.entries.filter { $0.category == .models }.map(\.id) == ["models"], "\(query)")
            #expect(!results.categories.contains(.models), "\(query) already matches the Models page")
        }
    }

    @Test func quotaSummaryUsesAnActualWindowAndHidesWhenNoneCanBeRead() throws {
        func summary(_ json: String) throws -> LauncherQuotaSummary? {
            LauncherQuotaSummary(try JSONDecoder().decode(LauncherQuotaAnswer.self, from: Data(json.utf8)))
        }

        let usage = try summary(#"""
        {"quota":{"gateway":"example","gateway_name":"Example Gateway",
          "budget":[{"label":"Weekly budget","used_ratio":0.64}],
          "pools":[{"name":"Example account","windows":[{"label":"Five hours","used_ratio":0.82}],
            "models":[{"model":"example","windows":[{"label":"Daily model usage","used_ratio":0.75}]}]}]}}
        """#)
        let card = try #require(usage)
        #expect(card.gateway == "Example Gateway")
        #expect(card.window.label == "Five hours")
        #expect(card.window.usedRatio == 0.82)
        #expect(try summary(#"{"quota":{"gateway":"example","budget":[{"label":"Today","used_ratio":0}]}}"#)?.window.usedRatio == 0)
        #expect(try summary(#"{"quota":{"gateway":"example","budget":[{"label":"Today"}]}}"#) == nil)
        #expect(try summary(#"{"unsupported":true}"#) == nil)
    }

    @Test func quotaReadFollowsTheCurrentLauncher() async throws {
        let hub = FakeHub()
        let path = "/api/v1/launchers/example/quota"
        hub.on("GET", path, json: #"{"quota":{"gateway":"example","budget":[{"label":"Weekly","used_ratio":0.64}]}}"#)
        let model = try makeModel(hub: hub)
        #expect(LauncherQuotaSummary.Request(model) == nil)

        var state = APIClient.AssistantState(machineID: "node", launcher: "example", cwd: "/work", conversations: [])
        model.assistantSettingsSaved(state)
        let request = try #require(LauncherQuotaSummary.Request(model))
        #expect(await request.load(in: model)?.window.usedRatio == 0.64)

        state.launcher = "replacement"
        model.assistantSettingsSaved(state)
        #expect(await request.load(in: model) == nil)
        #expect(hub.sent("GET", path).count == 1)
    }

    @Test func integrationsSearchUsesLegacyDomainAliases() throws {
        let model = try makeModel()
        for query in SettingsIntegrationSearchTerms.queries {
            let results = Registry.search(query, for: model).entries
            #expect(results.contains { $0.category == .integrations && $0.entry.page == .integrations }, "\(query)")
            #expect(SettingsIntegrationSearchTerms.legacyIDs.isDisjoint(with: results.map(\.id)), "\(query)")
        }
    }

    @Test func moduleVisibilityGatesSearchAndIntegrationsStaysAvailable() throws {
        let model = try makeModel()
        // Restore the shared Modules.registry and UserDefaults hub-module cache even on early failure.
        defer { model.handle(.hello(HubHello(features: ["file_upload"])), group: "") }
        let meetings = try #require(SettingsCatalog.entries.first { $0.id == "meetings" })
        let health = try #require(SettingsCatalog.entries.first { $0.id == "health" })
        for (features, showsModules) in [
            (["file_upload"], true),
            (["modules"], false),
            (["modules", "module.recording", "module.health", "inbox_sources", "extension_manager"], true)
        ] {
            model.handle(.hello(HubHello(features: features)), group: "")
            #expect(Registry.entries(in: .integrations, for: model).map(\.page) == [.integrations])
            for entry in [meetings, health] {
                #expect(Registry.entries(in: .general, for: model).contains { $0.id == entry.id } == showsModules)
                #expect(Registry.search(entry.title, for: model).entries.contains { $0.id == entry.id } == showsModules)
            }
        }
    }

    @Test func demoKeepsPairingAndOmitsPairedHubDestinations() throws {
        let model = try makeModel(demo: true)
        let devices = Registry.entries(in: .devices, for: model).map(\.page)
        #expect(devices.contains(.pairing))
        #expect(Set(devices).isDisjoint(with: [.hub, .hubs, .sharingLinks]))
        #expect(Registry.destination(for: .labs, model: model) == .about)
        #expect(Registry.links(to: [.managers, .repositories], for: model).isEmpty)
        #expect(!Registry.entries(in: .automation, for: model).contains { $0.page == .sent })
        #expect(Registry.search("hub", for: model).categories.isEmpty)
        #expect(Registry.search("labs", for: model).categories.isEmpty)
        #expect(Registry.search("repositories", for: model).categories.isEmpty)
    }

    @Test func modifiedCategoriesUseNativeDefaultsAndIgnoreMissingFields() {
        var state = APIClient.AssistantState(machineID: "node", launcher: "claude", cwd: "/work", conversations: [])
        #expect(Registry.modifiedCategories(state: nil).isEmpty)
        #expect(Registry.modifiedCategories(state: state).isEmpty)

        state.mainTasksQuiet = true
        state.kbTopics = true
        state.defaultPermissionMode = "default"
        state.meetingAttendanceDefault = "off"
        #expect(Registry.modifiedCategories(state: state).isEmpty)

        state.notes = "Keep replies brief."
        #expect(Registry.modifiedCategories(state: state) == [.assistant])
        state.kbTopics = false
        state.startRequestedTasks = false
        state.defaultPermissionMode = "plan"
        #expect(Registry.modifiedCategories(state: state, device: .init(language: .ja, colorScheme: .dark)) ==
                [.general, .appearance, .assistant, .automation])
    }

    /// Two tiers (#29028): only Full Autonomy counts as modified; Guided and an older hub's retired model_led do not.
    @Test func onlyFullAutonomyMarksTheOrchestrationTierModified() {
        var state = APIClient.AssistantState(machineID: "node", launcher: "claude", cwd: "/work", conversations: [])
        for policy in ["guided", "model_led"] {
            state.orchestrationPolicy = policy
            #expect(Registry.modifiedCategories(state: state).isEmpty, "\(policy)")
        }
        state.orchestrationPolicy = "autonomous"
        #expect(Registry.modifiedCategories(state: state) == [.automation])
    }

    @Test func labsModifiedFilterTracksAgentsHighlights() {
        var state = APIClient.AssistantState(machineID: "node", launcher: "claude", cwd: "/work", conversations: [])
        #expect(Registry.modifiedCategories(state: state).isEmpty)

        state.agentsHighlights = true
        #expect(Registry.modifiedCategories(state: state) == [.labs])
    }

    @Test func singleEntryCategoriesJumpDirectlyAndMultiEntryOpenCategoryPage() throws {
        let model = try makeModel()
        #expect(Registry.destination(for: .models, model: model) == .models)
        #expect(Registry.destination(for: .appearance, model: model) == .appearance)
        #expect(Registry.destination(for: .notifications, model: model) == .notifications)
        #expect(Registry.destination(for: .assistant, model: model) == .assistant)
        #expect(Registry.destination(for: .agents, model: model) == .agents)
        #expect(Registry.destination(for: .integrations, model: model) == .integrations)
        #expect(SettingsPage.repositories.belongsToCurrentAssistant(in: model))
        #expect(SettingsPage.skills.belongsToCurrentAssistant(in: model))

        for category: Registry.Category in [.general, .automation, .devices, .labs] {
            #expect(Registry.destination(for: category, model: model) == .v2Category(category), "\(category.rawValue)")
        }

        let demo = try makeModel(demo: true)
        #expect(Registry.destination(for: .labs, model: demo) == .about)
        #expect(Registry.destination(for: .devices, model: demo) == .v2Category(.devices))
    }

    @Test func v2CategoryRouteHashabilityAndNavigationPath() throws {
        let model = try makeModel()
        let hubRoute = SettingsPage.v2Category(.devices)
        let generalRoute = SettingsPage.v2Category(.general)
        #expect(hubRoute == .v2Category(.devices))
        #expect(hubRoute != generalRoute)
        #expect(Set([hubRoute, .v2Category(.devices), generalRoute]).count == 2)

        var path = NavigationPath()
        path.append(hubRoute)
        path.append(SettingsPage.hub)
        #expect(path.count == 2)

        // Category wrappers stay openable when an assistant is offline so sibling non-assistant entries remain reachable.
        #expect(!SettingsPage.v2Category(.automation).belongsToCurrentAssistant(in: model))
        #expect(!SettingsPage.v2Category(.devices).belongsToCurrentAssistant(in: model))
    }

    @Test func sectionsFilterByModifiedCategoriesAndDropEmptyGroups() throws {
        #expect(Registry.sections().map(\.group) == [.capabilities, .preferences, .system])
        let modified: Set<Registry.Category> = [.appearance, .labs]
        let filtered = Registry.sections(modifiedOnly: true, modified: modified)
        #expect(filtered == [
            .init(group: .preferences, categories: [.appearance]),
            .init(group: .system, categories: [.labs])
        ])

        let empty = Registry.sections(modifiedOnly: true, modified: [])
        #expect(empty.isEmpty)
    }

    @Test func hubBadgePrioritizesUpdatesThenConnectionStateThenVersion() throws {
        let available = try JSONDecoder().decode(HubUpdateStatus.self, from: Data(#"""
        {"version":"1.4.0","channel":"release","can_update":true,"state":"available","latest":{"version":"1.5.0","build":2,"newer":true,"bad":false}}
        """#.utf8))
        #expect(Registry.HubBadge.resolve(update: available, looksConnected: true, connectionLabel: "Connected") ==
                .update(String(localized: "Update Available")))

        let docker = try JSONDecoder().decode(HubUpdateStatus.self, from: Data(#"""
        {"version":"1.4.0","channel":"docker","can_update":true,"state":"available","latest":{"version":"1.5.0","build":2,"newer":true,"bad":false}}
        """#.utf8))
        #expect(Registry.HubBadge.resolve(update: docker, looksConnected: true, connectionLabel: "Connected") ==
                .update(String(localized: "New Image")))

        let downloading = try JSONDecoder().decode(HubUpdateStatus.self, from: Data(#"""
        {"version":"1.4.0","channel":"release","can_update":true,"state":"downloading"}
        """#.utf8))
        #expect(Registry.HubBadge.resolve(update: downloading, looksConnected: false, connectionLabel: "Reconnecting…") ==
                .update(downloading.stateTitle))

        let current = try JSONDecoder().decode(HubUpdateStatus.self, from: Data(#"""
        {"version":"1.4.0","channel":"release","can_update":true,"state":"idle"}
        """#.utf8))
        #expect(Registry.HubBadge.resolve(update: current, looksConnected: false, connectionLabel: "Not Connected") ==
                .disconnected("Not Connected"))
        #expect(Registry.HubBadge.resolve(update: current, looksConnected: true, connectionLabel: "Connected") ==
                .connected("1.4.0"))
        #expect(Registry.HubBadge.resolve(update: nil, looksConnected: true, connectionLabel: "Connected") ==
                .connected(String(localized: "Connected [Settings V2]")))
    }
}
