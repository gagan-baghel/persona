import Foundation
import Testing
@testable import Persona
import PersonaWire

/// The Agents list's order synced with the hub (#21953, the hub's `sort` of #18750) and Fixed Order: the store reads and
/// saves the hub's word, an older hub leaves the device's own choice, and Fixed Order keeps rows and spaces in the
/// computers' and herdr's own layout.
@MainActor
struct AgentSortSyncTests {
    private static let path = "/api/v1/agents/display-settings"

    private func session(_ id: String, _ state: String, machine: String = "m", space: String? = "w1", spaceIndex: Int? = 1,
                         slot: Int? = nil, pane: Int? = nil, updated: TimeInterval = 0) throws -> Session {
        var fields: [String: Any] = ["machine_id": machine, "session_id": id, "title": id, "cwd": "/tmp/p", "status": "idle",
                                     "state": state, "space_kind": "herdr",
                                     "updated_at": ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: updated))]
        if let space { fields["space_id"] = space; fields["space_name"] = space; fields["workspace_id"] = space }
        if let spaceIndex { fields["space_index"] = spaceIndex }
        if let slot { fields["slot_id"] = "\(space ?? "-"):t\(slot)"; fields["slot_index"] = slot }
        if let pane { fields["pane_index"] = pane }
        return try JSON.decoder.decode(Session.self, from: JSONSerialization.data(withJSONObject: fields))
    }

    @Test func hubWordsNameTheThreeOrders() {
        #expect(AgentSort.allCases.map(\.hubWord) == ["priority", "updated", "structural"])
        for sort in AgentSort.allCases { #expect(AgentSort(hubWord: sort.hubWord) == sort) }
        #expect(AgentSort(hubWord: "") == nil, "nobody chose one")
        #expect(AgentSort(hubWord: "random") == nil, "a word this app does not know")
        #expect(AgentSort(hubWord: nil) == nil)
    }

    @Test func storeReadsTheHubsOrderAndKnowsAnOlderHub() async {
        let hub = FakeHub()
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }))
        hub.on("GET", Self.path, json: #"{"show_botmux":true,"configured":false,"sort":"structural"}"#)
        await store.refresh()
        #expect(store.sort == .structural)
        #expect(store.keepsSort)

        hub.on("GET", Self.path, json: #"{"show_botmux":true,"configured":false,"sort":""}"#)
        await store.refresh()
        #expect(store.sort == nil, "nobody chose one: the device's own shows")
        #expect(store.keepsSort, "a choice still goes to the hub")

        hub.on("GET", Self.path, json: #"{"show_botmux":true,"configured":false}"#)
        await store.refresh()
        #expect(store.sort == nil)
        #expect(!store.keepsSort, "an older hub keeps no order")

        hub.on("GET", Self.path, json: #"{"show_botmux":true,"configured":false,"sort":"updated"}"#)
        await store.refresh()
        hub.on("GET", Self.path) { _ in throw APIError(status: 404, message: "Not found") }
        await store.refresh()
        #expect(store.sort == nil && !store.keepsSort, "a hub without display settings keeps none")
    }

    @Test func choosingAnOrderSavesItOnTheHubOneFieldAndCachesIt() async throws {
        let hub = FakeHub()
        var persisted: AgentsDisplayStore.Cached?
        hub.on("GET", Self.path, json: #"{"show_botmux":true,"configured":false,"sort":"priority"}"#)
        hub.on("PUT", Self.path) { req in
            let body = try #require(req.body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] })
            #expect(body.count == 1 && (body["sort"] as? String) == "structural")
            return Data(#"{"show_botmux":true,"configured":false,"sort":"structural","sort_by_activity":false}"#.utf8)
        }
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }, loadCache: { persisted }, saveCache: { persisted = $0 }))
        await store.refresh()
        #expect(store.sort == .state)
        #expect(persisted?.sort == "priority")

        #expect(await store.setSort(.structural))
        #expect(store.sort == .structural)
        #expect(persisted?.sort == "structural")
        #expect(hub.sent("PUT", Self.path).count == 1)

        // the next launch shows it before the hub answers
        let next = AgentsDisplayStore(deps: .init(api: { nil }, loadCache: { persisted }))
        #expect(next.sort == .structural)
    }

    @Test func aRefusedChoiceGoesBackAndAnOlderHubIsNotAsked() async {
        let hub = FakeHub()
        hub.on("GET", Self.path, json: #"{"show_botmux":true,"configured":false,"sort":"updated"}"#)
        hub.on("PUT", Self.path) { _ in throw APIError(status: 403, message: "only full access may change Agents display settings") }
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }))
        await store.refresh()
        #expect(!(await store.setSort(.structural)))
        #expect(store.sort == .updated, "an answer-only device keeps the hub's order")

        hub.on("GET", Self.path, json: #"{"show_botmux":true,"configured":false}"#)
        await store.refresh()
        #expect(!(await store.setSort(.state)))
        #expect(hub.sent("PUT", Self.path).count == 1, "an older hub gets no PUT: the device keeps its own choice")
    }

    @Test func aReadStartedBeforeAChoiceDoesNotUndoIt() async {
        let hub = FakeHub()
        var resumeRead: CheckedContinuation<Data, Error>?
        var readStarted: CheckedContinuation<Void, Never>?
        hub.on("GET", Self.path, json: #"{"show_botmux":true,"configured":false,"sort":"priority"}"#)
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }))
        await store.refresh()

        hub.onAsync("GET", Self.path) { _ in
            try await withCheckedThrowingContinuation { cont in
                resumeRead = cont
                readStarted?.resume()
                readStarted = nil
            }
        }
        hub.on("PUT", Self.path, json: #"{"show_botmux":true,"configured":false,"sort":"structural"}"#)
        let read = Task { await store.refresh() }
        await withCheckedContinuation { cont in
            if resumeRead != nil { cont.resume() } else { readStarted = cont }
        }
        #expect(await store.setSort(.structural))
        resumeRead?.resume(returning: Data(#"{"show_botmux":true,"configured":false,"sort":"priority"}"#.utf8))
        await read.value
        #expect(store.sort == .structural)
    }

    @Test func fixedOrderKeepsRowsInTheLayoutWhateverTheirState() throws {
        let list = [
            try session("later-space", "needs_you", space: "w2", spaceIndex: 2, slot: 1, updated: 9),
            try session("tab3", "unread", slot: 3, updated: 8),
            try session("tab1-pane1", "idle", slot: 1, pane: 1, updated: 1),
            try session("tab1-pane0", "working", slot: 1, pane: 0, updated: 2),
            try session("no-space", "needs_you", space: nil, spaceIndex: nil, updated: 7),
            try session("tab2", "error", slot: 2, updated: 5),
        ]
        let fixed = AgentListOrder(isPinned: { _ in false }, isMuted: { _ in false }, byRank: true, inLayout: true)
        #expect(fixed.ordered(list).map(\.sessionID) == ["tab1-pane0", "tab1-pane1", "tab2", "tab3", "later-space", "no-space"])
        let byStatus = AgentListOrder(isPinned: { _ in false }, isMuted: { _ in false }, byRank: true)
        #expect(byStatus.ordered(list).first?.sessionID != "tab1-pane0", "By Status still lifts the urgent rows")
    }

    @Test func fixedOrderSettingsOrderRowsOnlyOverTheWholeList() {
        var settings = AgentListProjection.Settings()
        settings.sort = AgentSort.structural.rawValue
        #expect(settings.order.inLayout)
        settings.filter = .needsYou
        #expect(!settings.order.inLayout, "a quick filter reads latest first, as in the other orders")
    }

    @Test func fixedOrderSpacesGoByComputerThenSpaceIndex() throws {
        let rows = [
            try session("b-urgent", "needs_you", machine: "b", space: "w5", spaceIndex: 5, slot: 1),
            try session("a-second", "unread", machine: "a", space: "w2", spaceIndex: 2, slot: 1),
            try session("a-first", "idle", machine: "a", space: "w1", spaceIndex: 1, slot: 1),
            try session("b-first", "working", machine: "b", space: "w0", spaceIndex: 0, slot: 1),
        ]
        let machines = [Machine(id: "b", name: "b", kind: "ssh", online: true), Machine(id: "a", name: "a", kind: "ssh", online: true)]
        let spaces = AgentListProjection.inLayoutOrder(SpaceGroup.build(rows, byProject: true), machines: machines)
        #expect(spaces.map(\.spaceID) == ["w0", "w5", "w1", "w2"], "the hub's computer order, then each computer's spaces")
    }
}
