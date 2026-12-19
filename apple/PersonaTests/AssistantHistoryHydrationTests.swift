import Foundation
import Testing
@testable import Persona
import PersonaWire

@Suite(.serialized)
@MainActor
struct AssistantHistoryHydrationTests {
    private static let history = #"{"machine_id":"box","session_id":"history","title":"History","assistant":true}"#
    private static let legacy = #"{"machine_id":"box","session_id":"legacy","title":"Legacy","assistant":true}"#

    private func model(_ hub: FakeHub, demo: Bool = false) throws -> AppModel {
        let folder = FileManager.default.temporaryDirectory.appending(path: "assistant-history-" + UUID().uuidString)
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(HubRegistry()) })
        model.linkHooksForTests = (transport: try #require(hub.client.transport), socket: { SyncSocket() })
        model.saveRegistryForTests = { _ in }
        if demo {
            model.connectOnly(.demo)
        } else {
            model.registry = HubRegistry(hubs: [PairedHub(config: hub.client.config)])
            model.buildLinks()
        }
        return model
    }

    private func serveAssistantHistory(_ hub: FakeHub) {
        hub.on("GET", "/api/v1/assistant", json: #"""
        {"machine_id":"box","launcher":"claude","cwd":"/","timezone_picked":true,"conversations":[\#(Self.history)]}
        """#)
    }

    @Test(arguments: [false, true])
    func assistantHistoryLandsBeforeTheFirstSessionsPage(helloReceived: Bool) async throws {
        let saved = UserDefaults.standard.object(forKey: "assistant.current")
        defer { UserDefaults.standard.set(saved, forKey: "assistant.current") }
        let hub = FakeHub()
        serveAssistantHistory(hub)
        let model = try model(hub)
        let link = try #require(model.hub)
        if helloReceived { link.received(HubHello(features: ["sessions_list"])) }
        #expect(model.sessionLists.lists[link.group] == nil)
        #expect(model.assistantConversations.isEmpty)

        await model.refreshAssistant()

        #expect(model.assistantConversations.map(\.sessionID) == ["history"])
        #expect(model.sessionsByMachine[MachineRef(group: link.group, id: "box")]?.map(\.sessionID) == ["history"])
        #expect(model.sessionLists.lists[link.group] == nil)
        #expect(hub.sent("GET", "/api/v1/sessions").isEmpty)
    }

    @Test func completeLegacyListRemainsAuthoritative() async throws {
        let saved = UserDefaults.standard.object(forKey: "assistant.current")
        defer { UserDefaults.standard.set(saved, forKey: "assistant.current") }
        let hub = FakeHub()
        serveAssistantHistory(hub)
        hub.on("GET", "/api/v1/sessions", json: #"{"sessions":[\#(Self.legacy)]}"#)
        let model = try model(hub)
        let link = try #require(model.hub)
        await model.sessionLists.list(link, model: model).load()
        try #require(model.sessionLists.hasCompleteSessions(link.group))

        await model.refreshAssistant()

        #expect(model.assistantConfig?.conversations.map(\.sessionID) == ["history"])
        #expect(model.assistantConversations.map(\.sessionID) == ["legacy"])
    }

    @Test func firstPagedHelloHydratesTheGroupOnce() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/machines", json: #"{"machines":[{"id":"box","name":"Box","kind":"local","online":true}]}"#)
        hub.on("GET", "/api/v1/interactions", json: #"{"interactions":[]}"#)
        hub.on("GET", "/api/v1/sessions", json: #"""
        {"sessions":[\#(Self.history)],"has_more":false,"revision":"r1","total":1,
         "counts":{"total":1,"machine":{},"project":{},"group":{},"state":{},"revision":"r1"}}
        """#)
        let model = try model(hub)
        let group = try #require(model.hub?.group)
        #expect(model.sessionLists.lists[group] == nil)
        let hello = ServerEvent.hello(HubHello(features: ["sessions_list", "sessions_page_counts"]))

        model.handle(hello, group: group)
        model.handle(hello, group: group)

        try await waitForRefreshTest { model.sessionLists.isPaged(group) && model.hubMachines.map(\.id) == ["box"] }
        #expect(model.assistantConversations.map(\.sessionID) == ["history"])
        #expect(hub.sent("GET", "/api/v1/sessions").count == 1)
        #expect(hub.sent("GET", "/api/v1/machines").count == 1)
        #expect(hub.sent("GET", "/api/v1/interactions").count == 1)
    }

    @Test(arguments: [false, true])
    func legacyAndDemoHellosKeepUsingSocketSnapshots(demo: Bool) async throws {
        let saved = UserDefaults.standard.object(forKey: "assistant.current")
        defer { UserDefaults.standard.set(saved, forKey: "assistant.current") }
        let hub = FakeHub()
        serveAssistantHistory(hub)
        let model = try model(hub, demo: demo)
        defer { model.hub?.live.disconnect() }
        let group = try #require(model.hub?.group)
        let legacy = try JSON.decoder.decode(Session.self, from: Data(Self.legacy.utf8))

        model.handle(.hello(HubHello(features: demo ? ["sessions_list"] : [])), group: group)
        model.handle(.sessions(machineID: "box", [legacy]), group: group)
        model.landPendingSessions()
        await model.refreshAssistant()

        #expect(model.sessionLists.lists[group] == nil)
        #expect(model.assistantConversations.map(\.sessionID) == ["legacy"])
        #expect(hub.sent("GET", "/api/v1/sessions").isEmpty)
    }
}
