import Foundation
import PersonaWire
import Testing
@testable import Persona

/// The assistant and New Agent launcher requests replay the same candidates as the hub, web and Android (#4663).
@MainActor
struct LauncherPickerFixtureTests {
    private let box = MachineRef(id: "box")
    private let path = "/api/v1/machines/box/launchers"

    @Test func agyProductKeepsItsPositionAndDoesNotCollapseOtherRuntimes() {
        let launchers = ["claude", "agy@work", "codex", "agy", "agy@other", "agy-wrapper"].map { Launcher(name: $0) }
        #expect(AgyAccountChoice.products(launchers).map(\.name) == ["claude", "agy@work", "codex", "agy-wrapper"])
        #expect(AgyAccountChoice.products(LauncherChoices.shown(launchers, query: "other")).map(\.name) == ["agy@other"])
        #expect(!AgyAccountChoice.matches("agy@"))
        let choice = AgyAccountChoice(machine: box, launcher: "agy@work")
        #expect(choice.selected(on: box, in: launchers)?.name == "agy@work")
        #expect(choice.selected(on: MachineRef(id: "other"), in: launchers) == nil)
        #expect(choice.selected(on: MachineRef(group: "other", id: box.id), in: launchers) == nil)
        #expect(choice.selected(on: box, in: []) == nil)
    }

    @Test func agyDuplicateOwnerAndEverySiblingShareOneIdentity() throws {
        let launchers = ["agy", "agy@one", "agy@two", "agy@work", "agy@out", "agy@off"].map { Launcher(name: $0) }
        let accounts = AgyAccounts(launchers: launchers, profiles: [
            .init(launcher: "agy", enabled: true, signedIn: true, activeSessions: 0, gemini5h: 0),
            .init(launcher: "agy@one", enabled: true, signedIn: true, duplicateOf: "agy"),
            .init(launcher: "agy@two", enabled: true, signedIn: true, duplicateOf: "agy"),
            .init(launcher: "agy@work", enabled: true, signedIn: true, claudeGPT5h: 100),
            .init(launcher: "agy@out", enabled: true, signedIn: false),
            .init(launcher: "agy@off", enabled: false, signedIn: true)
        ])
        #expect(accounts.availableCount == 2 && accounts.rows.count == 6)
        let first = try #require(accounts.rows.first)
        #expect(first.related == ["agy@one", "agy@two"])
        let unknown = String(localized: "Unknown [State Names]")
        #expect(first.usage == "Gemini 0% · Claude/GPT \(unknown)" && first.selectable)
        #expect(accounts.rows[1].related == ["agy", "agy@two"])
        #expect(accounts.rows[2].related == ["agy", "agy@one"])
        #expect(accounts.identity(of: "agy@two") == accounts.identity(of: "agy@one"))
        #expect(!accounts.canSelect("agy", excluding: "agy@two"))
        #expect(!accounts.canSelect("agy@one", excluding: "agy@two"))
        #expect(accounts.canSelect("agy@work", excluding: "agy@two"))
        #expect(accounts.rows[3].usage == "Gemini \(unknown) · Claude/GPT 100%")
        #expect(!accounts.rows[4].selectable && !accounts.rows[5].selectable)
        #expect(accounts.rows[4].usage == "Gemini \(unknown) · Claude/GPT \(unknown)")
    }

    @Test func agyAccountsKeepProfileOrderThenLauncherOnlyRows() {
        let launchers = ["agy", "agy@work", "agy@one", "agy@work"].map { Launcher(name: $0) }
        let accounts = AgyAccounts(launchers: launchers, profiles: [
            .init(displayName: "Earlier", launcher: "agy@work", signedIn: true),
            .init(launcher: "agy@one", signedIn: true),
            .init(displayName: "Latest", launcher: "agy@work", signedIn: true),
            .init(launcher: "claude", signedIn: true),
        ])
        #expect(accounts.rows.map { $0.id } == ["agy@work", "agy@one", "agy"])
        #expect(accounts.rows.first?.profile?.displayName == "Latest")
        #expect(accounts.rows.last?.launcher?.name == "agy")
    }

    @Test func agyRequiresExplicitPickAfterMachineChangeEvenForSavedOrInheritedNames() {
        let target = MachineRef(id: "other")
        let accounts = AgyAccounts(launchers: [Launcher(name: "agy"), Launcher(name: "agy@work")],
                                   profiles: [.init(launcher: "agy@work", duplicateOf: "agy")])
        let old = AgyAccountChoice(machine: box, launcher: "agy@work")
        let current = AgyAccountChoice(machine: target, launcher: "agy@work")
        func requiresPick(_ choice: AgyAccountChoice?, name: String = "agy@work", resolved: String = "agy@work",
                          exhausted: AgyAccountChoice? = nil) -> Bool {
            AgyAccountChoice.requiresPick(on: target, changedComputer: true, launcher: name, resolved: resolved,
                                          choice: choice, exhausted: exhausted, accounts: accounts)
        }
        #expect(requiresPick(old))
        #expect(requiresPick(nil))
        #expect(requiresPick(current, name: ""))
        #expect(requiresPick(current, name: "agy", resolved: "agy"))
        #expect(requiresPick(current, resolved: "agy"))
        #expect(requiresPick(nil, resolved: "claude"))
        #expect(requiresPick(nil, name: "", resolved: "agy"))
        #expect(!requiresPick(nil, name: "claude", resolved: "claude"))
        #expect(!requiresPick(current))
        #expect(requiresPick(current, exhausted: .init(machine: target, launcher: "agy")))
        #expect(!requiresPick(current, exhausted: old))
    }

    @Test func agyHealthAndOlderCatalogsStayDistinct() {
        let accounts = AgyAccounts(launchers: [
            Launcher(name: "agy", health: LauncherHealth(state: "blocked", kind: "auth")),
            Launcher(name: "agy@out", health: LauncherHealth(state: "not_logged_in")),
            Launcher(name: "agy@old")
        ], profiles: [
            .init(launcher: "agy", enabled: true, signedIn: true),
            .init(launcher: "agy@out", enabled: true, signedIn: true),
            .init(launcher: "agy@missing", enabled: true, signedIn: true)
        ])
        #expect(accounts.availableCount == 0)
        #expect(accounts.rows.map(\.selectable) == [false, false, false, true])
        #expect(accounts.rows.last?.signedIn == nil)
        #expect(AgyProfileWizard.valid(id: "work_1-a", name: "Work"))
        for invalid in ["default", "native", "-work", "WORK", "a/b", String(repeating: "a", count: 33)] {
            #expect(!AgyProfileWizard.valid(id: invalid, name: ""))
        }
        #expect(!AgyProfileWizard.valid(id: "work", name: "bad@name"))
        #expect(!AgyProfileWizard.valid(id: "work", name: String(repeating: "é", count: 65)))
    }

    @Test func agyCountRequiresConfirmedProfilesAndHidesStaleResultsUntilRetry() async throws {
        let route = "/api/v1/machines/box/agy-profiles"
        let hub = FakeHub()
        let app = AppModel()
        app.apiForTests = hub.client
        let computer = try JSON.decoder.decode(Machine.self, from: Data(
            #"{"id":"box","name":"Box","kind":"local","online":true}"#.utf8))
        app.replaceMachines("", [computer])
        let profiles = AgyProfilesModel(machine: box)
        profiles.setLaunchers(["agy", "agy@work", "agy@unknown", "agy@old", "agy@missing"].map { Launcher(name: $0) })
        #expect(profiles.hasLaunchers && profiles.availableCount == nil)
        let response = """
        {"profiles":[{"launcher":"agy","enabled":true,"signed_in":true},
          {"launcher":"agy@work","enabled":true,"signed_in":true},
          {"launcher":"agy@unknown","enabled":true},{"launcher":"agy@old","signed_in":true}]}
        """
        hub.on("GET", route, json: response)
        await profiles.load(app)
        #expect(profiles.availableCount == 2)
        hub.on("GET", route) { _ in throw APIError(status: 503, message: "unavailable") }
        await profiles.load(app)
        #expect(profiles.failure != nil && profiles.availableCount == nil)
        #expect(profiles.accounts.rows.count == 5)
        hub.on("GET", route, json: response)
        await profiles.load(app)
        #expect(profiles.failure == nil && profiles.availableCount == 2)
    }

    @Test func agyProfileOperationsRetainOfflineRowsAndRefreshOnReconnect() async throws {
        let route = "/api/v1/machines/box/agy-profiles"
        let hub = FakeHub()
        let initial = #"{"profiles":[{"launcher":"agy","signed_in":true}],"pool_mode":"explicit"}"#
        let added = #"{"profiles":[{"launcher":"agy"},{"launcher":"agy@work","id":"work"}]}"#
        hub.on("GET", route, json: initial)
        hub.on("POST", route, json: added)
        hub.on("PATCH", route, json: added)
        hub.on("DELETE", route, json: initial)
        let app = AppModel()
        app.apiForTests = hub.client
        var computer = try JSON.decoder.decode(Machine.self, from: Data(
            #"{"id":"box","name":"Box","kind":"local","online":true}"#.utf8))
        app.replaceMachines("", [computer])
        let profiles = AgyProfilesModel(machine: box)
        await profiles.load(app)
        #expect(profiles.list?.poolMode == .explicit)
        let created = await profiles.add(.init(id: "work"), app: app)
        #expect(created && profiles.list?.profiles.last?.id == "work")
        await profiles.patch(.init(poolMode: .pooled), app: app)
        #expect(hub.sent("PATCH", route).isEmpty)
        await profiles.patch(.init(id: "work", enabled: false), app: app)
        #expect(hub.sent("PATCH", route).count == 1)
        computer.online = false
        app.replaceMachines("", [computer])
        await profiles.load(app)
        await profiles.remove("work", app: app)
        #expect(!profiles.canWrite(app) && profiles.list?.profiles.count == 2)
        #expect(hub.sent("DELETE", route).isEmpty && hub.sent("GET", route).count == 1)
        computer.online = true
        app.replaceMachines("", [computer])
        hub.on("GET", route, json: added)
        await profiles.load(app)
        #expect(profiles.canWrite(app) && hub.sent("GET", route).count == 2)
        await profiles.remove("work", app: app)
        let deletion = try #require(hub.sent("DELETE", route).first)
        #expect(deletion.query["id"] == "work" && deletion.body == nil)
        #expect(profiles.list?.profiles.count == 1)
    }

    private struct Fixture: Decodable {
        var version: Int
        var cases: [Case]
    }
    private struct Case: Decodable {
        var name: String
        var candidates: [Launcher]
        var assistant: [String]
        var agentNew: [String]
        enum CodingKeys: String, CodingKey {
            case name, candidates, assistant
            case agentNew = "agent_new"
        }
    }
    private struct Wire: Encodable { var launchers: [Launcher] }

    private func shared() throws -> Case {
        let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        let data = try Data(contentsOf: repo.appending(path: "spec/fixtures/assistant-launchers/cases.json"))
        let fixture = try JSONDecoder().decode(Fixture.self, from: data)
        #expect(fixture.version == 1 && fixture.cases.count == 1)
        return try #require(fixture.cases.first)
    }

    private func wire(_ launchers: [Launcher]) throws -> String {
        String(decoding: try JSONEncoder().encode(Wire(launchers: launchers)), as: UTF8.self)
    }

    @Test func sharedCandidatesHaveTheSameEligibleChoicesAndNoLegacyConcreteModel() throws {
        let shared = try shared()
        #expect(shared.candidates.map(\.name) == ["runtime", "codex-gw", "team-api"])
        #expect(shared.candidates.filter(\.runsAssistant).map(\.name) == shared.assistant)

        let response = APIClient.LaunchersResponse(launchers: shared.candidates, default: nil, unavailable: nil)
        let effective = AssistantModelChoice.Effective(launcher: "runtime", model: nil, effort: nil, source: .defaultValue)
        let shown = AssistantModelChoice.displayName(effective, response: response)
        #expect(shown == "runtime")
        #expect(shown?.contains("默认") == false)

        // With Main chat running on native Claude behind the fixture's runtime default, runtime exposes a selectable
        // Default row and is directly reachable from the missing-launcher recovery card (#31512).
        let runtime = try #require(shared.candidates.first { $0.name == "runtime" })
        let teamAPI = try #require(shared.candidates.first { $0.name == "team-api" })
        let codex = try #require(shared.candidates.first { $0.name == "codex-gw" })
        let claudeMain = try JSON.decoder.decode(Session.self, from: Data(
            #"{"machine_id":"box","session_id":"main","launcher":"claude","agent":"claude","model":"opus","effort":"high"}"#.utf8))
        let withRuntimeDefault = APIClient.LaunchersResponse(
            launchers: shared.candidates,
            default: LauncherDefault(provider: "launcher.runtime", model: nil, effort: nil, runtime: nil),
            unavailable: nil
        )
        let own = AssistantModelChoice.effective(session: claudeMain, response: withRuntimeDefault, rule: .main)
        #expect(own.launcher == "claude" && own.source == .own && !own.picked)
        #expect(AssistantModelChoice.showsDefaultRow(
            runtime, models: [],
            configured: AssistantModelChoice.configuredFallback(runtime, models: [], locked: nil),
            listLoaded: true, selected: nil
        ))
        #expect(!AssistantModelChoice.showsDefaultRow(
            teamAPI, models: [],
            configured: AssistantModelChoice.configuredFallback(teamAPI, models: [], locked: nil),
            listLoaded: true, selected: nil
        ))
        #expect(!AssistantModelChoice.showsDefaultRow(
            codex, models: [],
            configured: AssistantModelChoice.configuredFallback(codex, models: [], locked: nil),
            listLoaded: true, selected: nil
        ))
        #expect(AssistantModelChoice.reachableDefaultLauncher(
            session: claudeMain, effective: own, response: withRuntimeDefault, rule: .main,
            canSwitch: true, supervisionRequired: false
        ) == runtime)
    }

    @Test func mainAndStarterAskForAssistantWhileNewAgentKeepsTheGenericRequest() async throws {
        let shared = try shared()
        let hub = FakeHub()
        hub.on("GET", path) { req in
            let eligible = req.query["purpose"] == "assistant"
            let names = eligible ? shared.candidates.map(\.name) : shared.agentNew
            return try Data(self.wire(shared.candidates.filter { names.contains($0.name) }).utf8)
        }
        hub.on("GET", path + "/runtime/models", json: #"{"agent":"claude","models":[]}"#)
        let app = AppModel()
        app.apiForTests = hub.client

        let main = try await app.assistantLaunchers(box)
        #expect(main.launchers.filter(\.runsAssistant).map(\.name) == shared.assistant)
        #expect(hub.sent("GET", path).last?.query == ["purpose": "assistant"])

        let starter = AssistantStarterModels(deps: .init(launchers: { machine, manager, _ in
            try await hub.client.manager(manager).launcherList(machine: machine.id, purpose: "assistant")
        }, api: { _ in hub.client }, cache: AssistantStarterCache()))
        #expect(await starter.load(box, launcher: nil, fallback: "runtime"))
        #expect(starter.launchers.map(\.name) == shared.assistant)
        #expect(hub.sent("GET", path).last?.query == ["purpose": "assistant"])

        let agents = try await app.launchersForStart(box)
        #expect(agents.map(\.name) == shared.agentNew)
        #expect(hub.sent("GET", path).last?.query.isEmpty == true)
    }
}
