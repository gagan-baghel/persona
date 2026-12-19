import Foundation
import PersonaWire
import Testing
@testable import Persona

@MainActor
struct NavigationCountsTests {
    private let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
    private static let feature = CountsViewMessage.feature
    private static let offered = HubHello(features: [feature])

    @Test func theAppSocketAdvertisesAndDecodesCounts() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/managers", json: Self.roster(["assistant"]))
        let socket = SyncSocket()
        var clientFeatures: [String] = []
        socket.onReceive = { if $0["type"] as? String == "client_hello" { clientFeatures = $0["features"] as? [String] ?? [] } }
        let model = try await app([])
        model.linkHooksForTests = (transport: try #require(hub.client.transport), socket: { socket })
        model.connectOnly(.demo)

        // A socket cannot deliver a view until its own hello establishes the capability.
        let deliver = try #require(socket.deliver)
        deliver(Self.frame("assistant", agents: 9, rev: 2))
        #expect(model.agentsWaiting == nil)
        deliver(Data(#"{"type":"hello","features":["counts_view"]}"#.utf8))
        #expect(clientFeatures.contains(Self.feature))
        await model.refreshManagerRoster("")
        deliver(Self.frame("assistant", agents: 1))
        #expect(model.agentsWaiting == 1, "the view received before hello never took its revision")

        let full = LiveConnection.queryItems(EventCursor(), countsView: true).first?.value
        let other = LiveConnection.queryItems(EventCursor()).first?.value
        #expect(full?.split(separator: ",").contains(Substring(Self.feature)) == true)
        #expect(other?.split(separator: ",").contains(Substring(Self.feature)) == false)
        model.link("")?.live.disconnect()
        deliver(Self.frame("assistant", agents: 9, rev: 3))
        #expect(model.agentsWaiting == 1, "a superseded socket cannot deliver a count")
    }

    @Test func tabsIncludeOtherHubsAndTodosFollowTheCurrentAssistant() async throws {
        let primary = try paired("home")
        let other = try paired("other", group: "other")
        let model = try await app([primary, other])
        try await roster(["assistant", "work"], group: "", model: model)
        try await roster(["assistant", "work"], group: "other", model: model)
        try push(Self.frame("assistant", agents: 2, todos: 5, persona: 1), group: "", model: model)
        try push(Self.frame("work", agents: 7, todos: 9, persona: 3), group: "", model: model)
        try push(Self.frame("assistant", agents: 10, todos: 30, persona: 4), group: "other", model: model)
        #expect(model.badges == TabBadges(), "a missing manager makes the whole tab count unavailable")
        #expect(model.todoNavigationCount == 5)

        try push(Self.frame("work", agents: 20, todos: 40, persona: 6), group: "other", model: model)
        #expect(model.badges == TabBadges(assistant: 11, agents: 32))
        model.selectAssistantManager("work")
        #expect(model.badges == TabBadges(assistant: 13, agents: 37))
        #expect(model.todoNavigationCount == 9)
        #expect(model.assistantBadges.isEmpty && !model.othersWaiting, "the switcher must have Inbox's part")
        #expect(model.appIconCount { Issue.record("authoritative totals cannot read the legacy Inbox"); return 8 } == 0)
    }

    @Test func zeroIsAuthoritativeAndOnlyAnOldHelloEnablesFallback() async throws {
        let model = try await app([try paired("home")])
        let waiting = try JSON.decoder.decode(Session.self, from: Data(
            #"{"machine_id":"fixture","session_id":"agent","state":"needs_you"}"#.utf8))
        model.applySessions([waiting.machineRef: [waiting]])
        #expect(model.badges == TabBadges())
        model.countsHello(HubHello(), group: "")
        #expect(model.tabCount(.agentsNeedsYou) == .legacyHub)
        #expect(model.agentsWaiting == 1)
        #expect(model.appIconCount { 2 } == 3)

        try await roster(["assistant"], group: "", model: model)
        #expect(model.tabCount(.agentsNeedsYou) == .unavailable)
        #expect(model.agentsWaiting == nil)
        try push(Self.frame("assistant", agents: 0), group: "", model: model)
        #expect(model.tabCount(.agentsNeedsYou) == .authoritative(0))
        #expect(model.agentsWaiting == 0)
        #expect(model.todoNavigationCount == nil && model.badges.assistant == nil)
        try push(Self.frame("assistant", agents: 0, todos: 0, persona: 0, rev: 2), group: "", model: model)
        #expect(model.todoNavigationCount == 0 && model.badges.assistant == 0)

        // The same roster may explicitly report an online manager that lacks the capability.
        try await roster(["assistant"], group: "", model: model, capable: false)
        #expect(model.tabCount(.agentsNeedsYou) == .unavailable)
        #expect(model.agentsWaiting == nil)
    }

    @Test func aMixedHubScopeDoesNotUseTheLegacyTotal() async throws {
        let model = try await app([try paired("home"), try paired("old", group: "old")])
        model.countsHello(HubHello(), group: "old")
        #expect(model.tabCount(.agentsNeedsYou) == .unavailable)
        try await roster(["assistant"], group: "", model: model)
        try push(Self.frame("assistant", agents: 3, todos: 4), group: "", model: model)
        #expect(model.agentsWaiting == nil)
        #expect(model.todoNavigationCount == 4)
        model.countsHello(HubHello(), group: "")
        #expect(model.tabCount(.agentsNeedsYou) == .legacyHub)
    }

    @Test func relaunchKeepsTheLastViewThroughReconnect() async throws {
        let pairing = try paired("home")
        let first = try await app([pairing])
        try await roster(["assistant"], group: "", model: first)
        try push(Self.frame("assistant", agents: 4, todos: 2, persona: 3, rev: 2), group: "", model: first)

        // No explicit disk drain: restoration itself follows the preceding queued write.
        let reopened = try await app([pairing])
        #expect(reopened.todoNavigationCount == 2)
        #expect(reopened.badges == TabBadges(assistant: 3, agents: 4))
        reopened.countsHello(Self.offered, group: "")
        try push(Data(#"{"type":"counts","manager":"assistant","view":null}"#.utf8), group: "", model: reopened)
        try push(Self.frame("assistant", agents: 9, rev: 1), group: "", model: reopened)
        #expect(reopened.agentsWaiting == 4)
        try push(Self.frame("assistant", agents: 0, epoch: "restart"), group: "", model: reopened)
        #expect(reopened.agentsWaiting == 0)
    }

    @Test func rosterFromASupersededConnectionCannotPruneTheNewView() async throws {
        let model = try await app([try paired("home")])
        try await roster(["assistant"], group: "", model: model)
        try push(Self.frame("assistant", agents: 5), group: "", model: model)
        let link = try #require(model.link(""))
        let suspended = AsyncStream<Void>.makeStream()
        let answer = AsyncStream<Data>.makeStream()
        link.transportForTests = { _ in
            suspended.continuation.yield(())
            suspended.continuation.finish()
            for await data in answer.stream { return data }
            throw CancellationError()
        }
        let reading = Task { await model.refreshManagerRoster("") }
        for await _ in suspended.stream { break }
        link.live.disconnect()
        model.countsHello(Self.offered, group: "")
        answer.continuation.yield(Data(Self.roster([]).utf8))
        answer.continuation.finish()
        await reading.value
        #expect(model.agentsWaiting == 5 && model.managerRoster?.installed.map(\.id) == ["assistant"])
    }

    @Test func replacingACredentialAndSigningOutClearItsCache() async throws {
        let original = try paired("home")
        let other = try paired("other", group: "other")
        let model = try await app([original, other])
        try await roster(["assistant"], group: "", model: model)
        try await roster(["assistant"], group: "other", model: model)
        try push(Self.frame("assistant", agents: 4, todos: 2), group: "", model: model)
        try push(Self.frame("assistant", agents: 5), group: "other", model: model)
        var replacement = original
        replacement.config.token = "replacement-fixture"
        model.registry.hubs = [replacement, other]
        model.buildLinks()
        #expect(model.todoNavigationCount == nil && model.agentsWaiting == nil)
        try push(Self.frame("assistant", agents: 9, todos: 9, rev: 9), group: "", model: model)
        #expect(model.todoNavigationCount == nil, "the old hello cannot admit a frame for the new credential")
        await CacheWrites.drain()
        let kept = try #require(StateCache.load(NavigationCounts.cacheName, as: CountsViewStore.Snapshot.self, in: folder))
        #expect(Set(kept.keys) == [NavigationCounts.key(other)])

        // Queue another save before signing out so no earlier write can bring the cache back.
        try await roster(["assistant"], group: "", model: model)
        try push(Self.frame("assistant", agents: 1, todos: 1), group: "", model: model)
        model.unpair()
        #expect(model.badges == TabBadges() && model.todoNavigationCount == nil)
        await CacheWrites.drain()
        #expect(StateCache.load(NavigationCounts.cacheName, as: CountsViewStore.Snapshot.self, in: folder) == nil)
    }

    private func app(_ pairings: [PairedHub]) async throws -> AppModel {
        let registry = HubRegistry(hubs: pairings)
        let defaults = try #require(UserDefaults(suiteName: UUID().uuidString))
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(registry) }, hubSelectionDefaults: defaults)
        model.saveRegistryForTests = { _ in }
        await model.navigationCounts.restore()
        model.countBadges()
        return model
    }

    private func paired(_ id: String, group: String = "") throws -> PairedHub {
        let url = try #require(URL(string: "https://\(id).example.invalid"))
        return PairedHub(config: ServerConfig(url: url, token: "fixture-" + id), group: group)
    }

    private func roster(_ ids: [String], group: String, model: AppModel, capable: Bool = true) async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/managers", json: Self.roster(ids, capable: capable))
        let link = try #require(model.link(group))
        link.transportForTests = hub.client.transport
        model.countsHello(Self.offered, group: group)
        await model.refreshManagerRoster(group)
    }

    private static func roster(_ ids: [String], capable: Bool = true) -> String {
        let rows = ids.map { #"{"id":"\#($0)","online":true,"counts_view":\#(capable)}"# }
        return #"{"default":"assistant","managers":[\#(rows.joined(separator: ","))]}"#
    }

    private static func frame(_ manager: String, agents: Int, todos: Int? = nil, persona: Int? = nil,
                              epoch: String = "first", rev: Int = 1) -> Data {
        let todo = todos.map { #","todos_needs_you":{"n":\#($0)}"# } ?? ""
        let persona = persona.map { #","persona_cards":{"n":\#($0)}"# } ?? ""
        return Data(#"""
            {"type":"counts","manager":"\#(manager)","view":{"epoch":"\#(epoch)","rev":\#(rev),"as_of":1,"build":"fixture",
              "counts":{"agents_needs_you":{"n":\#(agents)}\#(todo)\#(persona)}}}
            """#.utf8)
    }

    private func push(_ data: Data, group: String, model: AppModel) throws {
        model.handle(try #require(ServerEvent.decode(data)), group: group)
    }
}
