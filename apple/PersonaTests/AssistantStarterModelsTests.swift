import Foundation
import Testing
@testable import Persona

@MainActor
struct AssistantStarterModelsTests {
    private let box = MachineRef(id: "box")
    private let launchersPath = "/api/v1/machines/box/launchers"
    private let modelsPath = "/api/v1/machines/box/launchers/team/models"

    private func catalog(_ model: String = "chosen", levels: [String] = ["low", "high"]) -> String {
        let levels = levels.map { "\"\($0)\"" }.joined(separator: ",")
        return "{\"agent\":\"claude\",\"models\":[{\"id\":\"\(model)\",\"default\":true,\"efforts\":[\(levels)]}]}"
    }

    private func launcherJSON(_ model: String = "chosen") -> String {
        "{\"launchers\":[{\"name\":\"team\",\"model\":\"\(model)\"}],\"default\":{\"provider\":\"launcher.team\",\"model\":\"\(model)\"}}"
    }

    private func starter(_ hub: FakeHub, cache: AssistantStarterCache) -> AssistantStarterModels {
        AssistantStarterModels(deps: .init(launchers: { machine, manager, _ in
            try await hub.client.manager(manager).launcherList(machine: machine.id, purpose: "assistant")
        }, api: { _ in hub.client.showing("unrelated") }, cache: cache))
    }

    /// A starter whose launcher reads go through `app`'s cache as the live one's do (the read behind a cached entry with
    /// the menu's `maxAge`), noting each read: `load`, `refresh` or `reread`.
    private func starter(_ hub: FakeHub, cache: AssistantStarterCache, app: AppModel, refreshes: StarterReads) -> AssistantStarterModels {
        AssistantStarterModels(deps: .init(launchers: { machine, manager, refresh in
            refreshes.flags.append(refresh ? "refresh" : "load")
            return try await app.assistantLaunchers(machine, refresh: refresh, using: hub.client.manager(manager))
        }, api: { _ in hub.client.showing("unrelated") }, cache: cache, reread: { machine, manager in
            refreshes.flags.append("reread")
            return try await app.assistantLaunchers(machine, using: hub.client.manager(manager), maxAge: AppModel.assistantLaunchersFresh)
        }))
    }

    @Test func assistantCatalogRequestsNameTheShownManagerAndAgentRequestsDoNot() async throws {
        let hub = FakeHub()
        hub.on("GET", launchersPath, json: launcherJSON())
        hub.on("GET", modelsPath, json: catalog())
        let client = hub.client.showing("work")
        let _ = try await client.launcherList(machine: "box", purpose: "assistant")
        let _: LauncherModels = try await client.launcherModels(machine: "box", launcher: "team", purpose: "assistant")
        let _: [AgentModelOption] = try await client.launcherModels(machine: "box", launcher: "team", purpose: "assistant")
        let _ = try await client.launcherList(machine: "box")
        let _: LauncherModels = try await client.launcherModels(machine: "box", launcher: "team")
        #expect(hub.requests.map { $0.headers[APIClient.managerHeader] } == ["work", "work", "work", nil, nil])
    }

    @Test func assistantLauncherCacheSeparatesManagersAndReusesEachManagersAnswer() async throws {
        let hub = FakeHub()
        hub.on("GET", launchersPath) { req in
            Data(launcherJSON(req.headers[APIClient.managerHeader] ?? "default").utf8)
        }
        let app = AppModel()
        for manager in ["work", "home", "work"] {
            app.apiForTests = hub.client.showing(manager)
            #expect(try await app.assistantLaunchers(box).default?.model == manager)
            #expect(app.cachedAssistantLaunchers(box)?.default?.model == manager)
        }
        #expect(hub.sent("GET", launchersPath).count == 2)
    }

    @Test(arguments: [false, true]) func anOldReplyCannotRefillTheNewCache(invalidateSettings: Bool) async throws {
        let hub = FakeHub()
        let gate = StarterReadGate()
        defer { gate.finish() }
        var calls = 0
        hub.onAsync("GET", launchersPath) { _ in
            calls += 1
            if calls == 1 {
                await gate.wait()
                return Data(launcherJSON("old").utf8)
            }
            return Data(launcherJSON("new").utf8)
        }
        let app = AppModel()
        app.apiForTests = hub.client.showing("work")
        let first = Task { try await app.assistantLaunchers(box) }
        try await waitForRefreshTest { gate.started }
        if invalidateSettings { app.launcherDefaultsChanged() }
        #expect(try await app.assistantLaunchers(box, refresh: true).default?.model == "new")
        gate.finish()
        _ = try await first.value
        #expect(try await app.assistantLaunchers(box).default?.model == "new")
        #expect(calls == 2)
    }

    @Test func sendingAndReopeningUseKnownCapabilitiesWithoutARequest() async throws {
        let hub = FakeHub()
        hub.on("GET", launchersPath, json: launcherJSON())
        hub.on("GET", modelsPath, json: catalog())
        let cache = AssistantStarterCache()
        let app = AppModel()
        app.apiForTests = hub.client
        let reads = StarterReads()
        let source = AssistantStarterModels.source(box, launcher: "team", fallback: nil, manager: "work", revision: 3)
        let model = starter(hub, cache: cache, app: app, refreshes: reads)
        #expect(await model.load(box, launcher: "team", fallback: nil, manager: "work", revision: 3))
        let count = hub.requests.count
        #expect(cache.retained("high", source: source) == "high")
        #expect(cache.retained("ultra", source: source) == "")
        let reopened = starter(hub, cache: cache, app: app, refreshes: reads)
        #expect(await reopened.load(box, launcher: "team", fallback: nil, manager: "work", revision: 3))
        #expect(reopened.options(for: source).map(\.id) == ["low", "high"])
        try await waitForRefreshTest { reads.flags.count == 2 } // the read behind the cached entry, answered by the app's cache
        #expect(hub.requests.count == count)
    }

    /// With `maxAge` the app's launcher cache answers while fresh and asks the hub once it has aged; a failed read then
    /// keeps the aged answer, and an explicit refresh still asks at once. Without it (every other reader) the cached
    /// answer stays until settings change, however old.
    @Test func theAssistantLauncherCacheIsReadAgainOnceItHasAged() async throws {
        let hub = FakeHub()
        hub.on("GET", launchersPath, json: launcherJSON("old"))
        let app = AppModel()
        app.apiForTests = hub.client
        var now = Date(timeIntervalSince1970: 1_000_000)
        app.assistantLauncherClock = { now }
        let age = AppModel.assistantLaunchersFresh
        #expect(try await app.assistantLaunchers(box).default?.model == "old")
        hub.on("GET", launchersPath, json: launcherJSON("new"))
        now += age / 2
        #expect(try await app.assistantLaunchers(box, maxAge: age).default?.model == "old")
        #expect(hub.sent("GET", launchersPath).count == 1)
        now += age
        #expect(try await app.assistantLaunchers(box).default?.model == "old")
        #expect(hub.sent("GET", launchersPath).count == 1)
        #expect(try await app.assistantLaunchers(box, maxAge: age).default?.model == "new")
        #expect(hub.sent("GET", launchersPath).count == 2)
        now += age
        hub.on("GET", launchersPath) { _ in throw APIError(status: 502, message: "Temporarily unavailable") }
        #expect(try await app.assistantLaunchers(box, maxAge: age).default?.model == "new")
        await #expect(throws: APIError.self) { try await app.assistantLaunchers(box, refresh: true) }
    }

    /// Main chat's own catalog is a second read (`assistant.main`): when either read fails, the aged answer stays, and an
    /// older hub without that catalog (404) still answers with the shared one.
    @Test func anAgedMainCatalogStaysWhenEitherReadFails() async throws {
        let hub = FakeHub()
        var failing: String?
        var mainModel = "own"
        hub.on("GET", launchersPath) { req in
            let purpose = req.query["purpose"] ?? ""
            if purpose == failing { throw APIError(status: 502, message: "Temporarily unavailable") }
            if purpose == "assistant.main" {
                if mainModel.isEmpty { throw APIError(status: 404, message: "Not found") }
                return Data(#"{"launchers":[],"default":{"provider":"launcher.team","model":"\#(mainModel)"}}"#.utf8)
            }
            return Data(launcherJSON("shared").utf8)
        }
        let app = AppModel()
        app.apiForTests = hub.client
        var now = Date(timeIntervalSince1970: 1_000_000)
        app.assistantLauncherClock = { now }
        let age = AppModel.assistantLaunchersFresh
        #expect(try await app.assistantLaunchers(box, main: true, maxAge: age).default?.model == "own")
        mainModel = "newer"
        for purpose in ["assistant.main", "assistant"] {
            failing = purpose
            now += age * 2
            #expect(try await app.assistantLaunchers(box, main: true, maxAge: age).default?.model == "own", "\(purpose) failed")
        }
        failing = nil
        mainModel = ""
        now += age * 2
        #expect(try await app.assistantLaunchers(box, main: true, maxAge: age).default?.model == "shared")
        await #expect(throws: Never.self) { try await app.assistantLaunchers(box, refresh: true, main: true) }
    }

    /// A list read while the computer was slow can leave out a runtime it runs (agy). The menu shows its cached list at
    /// once; behind it the list is read again through the app's cache without forcing a rescan (`refresh` false), which
    /// asks the hub only once the cached answer has aged. The new list brings the runtime and the providers the hub says
    /// cannot run here (less one the list has as a launcher), and the verified efforts stay.
    @Test func aCachedListIsShownAtOnceAndReadAgainBehindIt() async throws {
        let hub = FakeHub()
        hub.on("GET", launchersPath, json: launcherJSON())
        hub.on("GET", modelsPath, json: catalog())
        let cache = AssistantStarterCache()
        let app = AppModel()
        app.apiForTests = hub.client
        var now = Date(timeIntervalSince1970: 1_000_000)
        app.assistantLauncherClock = { now }
        let reads = StarterReads()
        let source = AssistantStarterModels.source(box, launcher: "team", fallback: nil)
        #expect(await starter(hub, cache: cache, app: app, refreshes: reads).load(box, launcher: "team", fallback: nil))
        hub.on("GET", launchersPath, json: #"""
            {"launchers":[{"name":"team","model":"chosen"},{"name":"agy","agent":"agy","source":"agy","assistant":true}],
             "default":{"provider":"launcher.team","model":"chosen"},
             "unavailable":[{"name":"gw","kind":"launcher","code":"launcher_own_service","reason":"Skips this computer's own service"},
                            {"name":"team","reason":"listed already"}]}
            """#)

        now += AppModel.assistantLaunchersFresh / 2
        hub.on("GET", "/api/v1/machines/box/launchers/agy/models", json: catalog("agy-model"))
        let fresh = starter(hub, cache: cache, app: app, refreshes: reads)
        #expect(await fresh.load(box, launcher: "team", fallback: nil))
        #expect(fresh.launchers.map(\.name) == ["team"])
        try await waitForRefreshTest { reads.flags.count == 2 }
        #expect(fresh.launchers.map(\.name) == ["team"])
        #expect(hub.sent("GET", launchersPath).count == 1)

        now += AppModel.assistantLaunchersFresh
        let stale = starter(hub, cache: cache, app: app, refreshes: reads)
        #expect(await stale.load(box, launcher: "team", fallback: nil))
        #expect(stale.launchers.map(\.name) == ["team"]) // the cached list first
        try await waitForRefreshTest { stale.launchers.count == 2 }
        #expect(stale.launchers.map(\.name) == ["team", "agy"])
        #expect(stale.unavailable.map(\.name) == ["gw"])
        #expect(stale.unavailable.first?.reason == "Skips this computer's own service")
        #expect(stale.options(for: source).map(\.id) == ["low", "high"])
        #expect(hub.sent("GET", launchersPath).count == 2)
        #expect(hub.sent("GET", modelsPath).count == 1)
        // The runtime the new list brings has its models read once, for its row's menu.
        try await waitForRefreshTest { stale.lists["agy"] != nil }
        #expect(stale.lists["agy"]?.models.map(\.id) == ["agy-model"])
        #expect(hub.sent("GET", "/api/v1/machines/box/launchers/agy/models").count == 1)
        #expect(reads.flags == ["load", "reread", "reread"])

        let reopened = starter(hub, cache: cache, app: app, refreshes: reads)
        #expect(await reopened.load(box, launcher: "team", fallback: nil))
        #expect(reopened.launchers.map(\.name) == ["team", "agy"])
        #expect(reopened.unavailable.map(\.name) == ["gw"])
    }

    /// A newer load supersedes the read behind a cached entry: its late answer changes nothing shown.
    @Test func aSupersededReadBehindACachedEntryChangesNothing() async throws {
        let hub = FakeHub()
        hub.on("GET", launchersPath, json: launcherJSON())
        hub.on("GET", modelsPath, json: catalog())
        let cache = AssistantStarterCache()
        let gate = StarterReadGate()
        defer { gate.finish() }
        var calls = 0
        let model = AssistantStarterModels(deps: .init(launchers: { machine, manager, _ in
            calls += 1
            let call = calls
            let answer = try await hub.client.manager(manager).launcherList(machine: machine.id, purpose: "assistant")
            if call == 2 { await gate.wait() } // the read behind the cached entry answers late, with the old list
            return answer
        }, api: { _ in hub.client.showing("unrelated") }, cache: cache))
        #expect(await model.load(box, launcher: "team", fallback: nil))
        #expect(await model.load(box, launcher: "team", fallback: nil))
        try await waitForRefreshTest { gate.started }
        hub.on("GET", launchersPath, json: #"{"launchers":[{"name":"other"}]}"#)
        #expect(await model.load(box, launcher: "team", fallback: nil, revision: 1))
        let shown = model.launchers.map(\.name)
        gate.finish()
        for _ in 0..<100 { await Task.yield() }
        #expect(model.launchers.map(\.name) == shown)
    }

    @Test func aFailedRefreshKeepsTheVerifiedChoiceAndUnknownSourcesKeepTheSavedChoice() async {
        let hub = FakeHub()
        hub.on("GET", launchersPath, json: launcherJSON())
        hub.on("GET", modelsPath, json: catalog())
        let cache = AssistantStarterCache()
        let model = starter(hub, cache: cache)
        let source = AssistantStarterModels.source(box, launcher: "team", fallback: nil)
        #expect(await model.load(box, launcher: "team", fallback: nil))
        hub.on("GET", modelsPath) { _ in throw APIError(status: 502, message: "Temporarily unavailable") }
        #expect(!(await model.load(box, launcher: "team", fallback: nil, refresh: true)))
        #expect(model.retained("high", source: source) == "high")
        let changed = AssistantStarterModels.source(box, launcher: "team", fallback: nil, revision: 1)
        #expect(!(await model.load(box, launcher: "team", fallback: nil, revision: 1)))
        #expect(model.retained("high", source: changed) == "high")
        #expect(model.options(for: changed).isEmpty)
    }

    @Test func aMissingFirstModelCatalogKeepsLaunchersSelectableAndAllowsRetry() async {
        let hub = FakeHub()
        hub.on("GET", launchersPath, json: #"{"launchers":[{"name":"team","model":"chosen"},{"name":"other"}]}"#)
        hub.on("GET", modelsPath) { _ in throw APIError(status: 404, message: "Model catalog unavailable") }
        let model = starter(hub, cache: AssistantStarterCache())
        let source = AssistantStarterModels.source(box, launcher: "team", fallback: nil)
        #expect(!(await model.load(box, launcher: "team", fallback: nil)))
        #expect(model.launchers.map(\.name) == ["team", "other"])
        #expect(model.retained("high", source: source) == "high")
        hub.on("GET", modelsPath, json: catalog())
        #expect(await model.load(box, launcher: "team", fallback: nil))
        #expect(model.options(for: source).map(\.id) == ["low", "high"])
        #expect(hub.sent("GET", modelsPath).count == 2)
    }

    @Test func onlyExplicitlyKnownEmptyCapabilitiesClearEffort() async {
        let hub = FakeHub()
        hub.on("GET", launchersPath, json: launcherJSON())
        hub.on("GET", modelsPath, json: #"{"agent":"runtime","models":[{"id":"other","efforts":[] }]}"#)
        let cache = AssistantStarterCache()
        let model = starter(hub, cache: cache)
        let source = AssistantStarterModels.source(box, launcher: "team", fallback: nil)
        #expect(await model.load(box, launcher: "team", fallback: nil))
        #expect(model.retained("high", source: source) == "high")
        hub.on("GET", modelsPath, json: catalog(levels: []))
        #expect(await model.load(box, launcher: "team", fallback: nil, refresh: true))
        #expect(model.retained("high", source: source) == "")
    }

    @Test func managerAndRevisionArePartOfCapabilityIdentityAndHealthUsesTheDefault() async {
        let hub = FakeHub()
        hub.on("GET", launchersPath) { req in
            Data(launcherJSON(req.headers[APIClient.managerHeader] ?? "default").utf8)
        }
        hub.on("GET", modelsPath) { req in
            let manager = req.headers[APIClient.managerHeader] ?? "default"
            return Data(catalog(manager, levels: manager == "work" ? ["high"] : ["low"]).utf8)
        }
        let cache = AssistantStarterCache()
        let model = starter(hub, cache: cache)
        let work = AssistantStarterModels.source(box, launcher: "team", fallback: nil, manager: "work")
        let home = AssistantStarterModels.source(box, launcher: "team", fallback: nil, manager: "home")
        #expect(await model.load(box, launcher: "team", fallback: nil, manager: "work"))
        #expect(await model.load(box, launcher: "team", fallback: nil, manager: "home"))
        #expect(cache.retained("high", source: work) == "high")
        #expect(cache.retained("high", source: home) == "")
        #expect(cache.retained("high", source: AssistantStarterModels.source(box, launcher: "team", fallback: nil, manager: "home", revision: 1)) == "high")
        #expect(await model.load(box, launcher: "team", fallback: nil))
        #expect(hub.sent("GET", launchersPath).last?.headers[APIClient.managerHeader] == nil)
        #expect(hub.sent("GET", modelsPath).last?.headers[APIClient.managerHeader] == nil)
    }

    @Test func aLateReplyFromThePreviousManagerCannotReplaceCurrentChoices() async throws {
        let hub = FakeHub()
        hub.on("GET", launchersPath, json: launcherJSON())
        let gate = StarterReadGate()
        defer { gate.finish() }
        hub.onAsync("GET", modelsPath) { req in
            if req.headers[APIClient.managerHeader] == "work" {
                await gate.wait()
                return Data(catalog(levels: ["high"]).utf8)
            }
            return Data(catalog(levels: ["low"]).utf8)
        }
        let cache = AssistantStarterCache()
        let model = starter(hub, cache: cache)
        let first = Task { await model.load(box, launcher: "team", fallback: nil, manager: "work") }
        try await waitForRefreshTest { gate.started }
        #expect(await model.load(box, launcher: "team", fallback: nil, manager: "home"))
        gate.finish()
        #expect(!(await first.value))
        let source = AssistantStarterModels.source(box, launcher: "team", fallback: nil, manager: "home")
        #expect(model.options(for: source).map(\.id) == ["low"])
    }
}

@MainActor private final class StarterReads {
    var flags: [String] = []
}

@MainActor private final class StarterReadGate {
    private var continuation: CheckedContinuation<Void, Never>?
    private(set) var started = false
    func wait() async {
        started = true
        await withCheckedContinuation { continuation = $0 }
    }
    func finish() {
        continuation?.resume()
        continuation = nil
    }
}
