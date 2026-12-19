import Foundation
import Testing

import PersonaWire

@Suite struct CountsViewStoreTests {
    private static let fixture = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        .appendingPathComponent("../../../../../spec/fixtures/counts")
    private static let hub = "hub-a"
    private static let manager = "assistant"
    private static let fixtureIDs: [String: CountsID] = [
        "agents_needs_you": .agentsNeedsYou,
        "todos_needs_you": .todosNeedsYou,
        "persona_cards": .personaCards,
        "inbox_unread": .inboxUnread,
        "inbox_action": .inboxAction,
    ]

    @Test func replaysSharedKeptViewsThroughSnapshotsAndSocketFrames() throws {
        let fixture = try read("views.json", as: KeepFixture.self)
        #expect(!fixture.cases.isEmpty)
        for test in fixture.cases {
            var store = CountsViewStore()
            for hub in Set((test.given.kept + test.then.kept).map(\.hub)).union([test.when.hub]) {
                store.applyHello(features: [CountsViewMessage.feature], for: hub)
            }
            for row in test.given.kept {
                store.receive(try message(manager: row.manager, view: row.view), from: row.hub)
            }
            store = CountsViewStore(snapshot: try diskRoundTrip(store.snapshot))
            let event = test.when
            switch event.event {
            case .arrived:
                let view: CountsView = try #require(event.view)
                store.receive(try message(manager: #require(event.manager), view: view), from: event.hub)
            case .arrivedEmpty:
                store.receive(try message(manager: #require(event.manager), view: nil), from: event.hub)
            case .restarted:
                store.applyHello(features: [CountsViewMessage.feature], for: event.hub)
            case .unsupported:
                store.applyHello(features: [], for: event.hub)
            case .wentOffline, .leftRoster, .unavailable:
                let remaining = test.given.kept.filter {
                    $0.hub == event.hub && (event.event != .leftRoster || $0.manager != event.manager)
                }
                let roster = remaining.map { row in
                    guard row.manager == event.manager else { return manager(row.manager) }
                    return CountsRosterEntry(id: row.manager, online: event.event == .unavailable)
                }
                store.applyRoster(roster, for: event.hub)
            case .signedOut:
                store.signOut(of: event.hub)
            }

            let actual = store.snapshot.flatMap { hub, snapshot in
                snapshot.views.map { Kept(hub: hub, manager: $0.key, view: $0.value) }
            }
            #expect(Set(actual) == Set(test.then.kept), "\(test.name)")

            // Kept totals in this fixture span every view that carries the ID. D10 surface coverage is tested separately.
            for (name, id) in Self.fixtureIDs {
                let scopes = Dictionary(grouping: actual.filter { id.count(in: $0.view) != nil }, by: \.hub)
                var scopedStore = store
                for (hub, kept) in scopes {
                    scopedStore.applyRoster(kept.map { manager($0.manager) }, for: hub)
                }
                let expected = test.then.totals[name].map(CountsResolution.authoritative) ?? .unavailable
                #expect(scopedStore.resolve([id], in: scopes.mapValues { _ in .allManagers }) == expected, "\(test.name), \(id)")
            }
        }
    }

    @Test func publishedViewSamplesDriveEveryAppleSurface() throws {
        let samples = try read("view_samples.json", as: ViewSamples.self)
        let table = try read("surfaces.json", as: SurfaceTable.self)
        let surfaces = table.surfaces.filter { $0.client == "ios" }
        #expect(!surfaces.isEmpty)
        #expect(Set(table.counts.keys) == Set(Self.fixtureIDs.keys))
        #expect(Set(CountsID.allCases) == Set(Self.fixtureIDs.values))
        #expect(!samples.cases.isEmpty)
        for test in samples.cases {
            let sample = test.expected.view
            var store = supportedStore()
            store.receive(try message(manager: Self.manager, view: sample.view), from: Self.hub)
            for surface in surfaces {
                let scope: CountsViewStore.Scope = switch try #require(SurfaceScope(rawValue: surface.scope)) {
                case .assistant, .eachAssistant: .manager(Self.manager)
                case .unscoped, .allHubs: .allManagers
                }
                let ids = try surface.count.map { try #require(Self.fixtureIDs[$0]) }
                let values = surface.count.compactMap { sample.counts[$0]?.n }
                let expected: CountsResolution = values.count == ids.count
                    ? .authoritative(values.reduce(0, +))
                    : .unavailable
                #expect(store.resolve(Set(ids), in: [Self.hub: scope]) == expected, "\(test.name), \(surface.surface)")
            }
        }
    }

    @Test func aFreshHelloIsRequiredToSelectLegacyFallback() throws {
        var store = CountsViewStore()
        let scope = [Self.hub: CountsViewStore.Scope.manager(Self.manager)]
        var fallbackCalls = 0
        func value(_ result: CountsResolution) -> Int? {
            result.number {
                fallbackCalls += 1
                return 12
            }
        }

        #expect(value(store.resolve([.agentsNeedsYou], in: scope)) == nil)
        store.applyHello(features: ["managers"], for: Self.hub)
        #expect(value(store.resolve([.agentsNeedsYou], in: scope)) == 12)
        let restored = CountsViewStore(snapshot: try diskRoundTrip(store.snapshot))
        #expect(value(restored.resolve([.agentsNeedsYou], in: scope)) == nil)
        store.applyHello(features: [CountsViewMessage.feature], for: Self.hub)
        #expect(value(store.resolve([.agentsNeedsYou], in: scope)) == nil)
        store.applyRoster([manager()], for: Self.hub)
        store.receive(try message(count: 0), from: Self.hub)
        #expect(value(store.resolve([.agentsNeedsYou], in: scope)) == 0)
        store.applyHello(features: [], for: Self.hub)
        #expect(store.snapshot[Self.hub] == nil)
        store.receive(try message(count: 4), from: Self.hub)
        #expect(store.snapshot[Self.hub] == nil)
        #expect(value(store.resolve([.agentsNeedsYou], in: scope)) == 12)
        store.signOut(of: Self.hub)
        #expect(value(store.resolve([.agentsNeedsYou], in: scope)) == nil)
        #expect(fallbackCalls == 2)
    }

    @Test func completeScopesRespectRosterAndNeverMixSources() throws {
        var store = supportedStore()
        let second = "second"
        let otherHub = "hub-b"
        let all = [Self.hub: CountsViewStore.Scope.allManagers]
        let selected = [Self.hub: CountsViewStore.Scope.manager(Self.manager)]
        let installing = CountsRosterEntry(id: "pending", online: false, installing: "2026-12-01T00:00:00Z")
        store.applyRoster([manager(), manager(second), installing], for: Self.hub)
        store.receive(try message(count: 2), from: Self.hub)
        #expect(store.resolve([.agentsNeedsYou], in: selected) == .authoritative(2))
        #expect(store.resolve([.agentsNeedsYou], in: all) == .unavailable)

        store.receive(try message(manager: second, count: 3), from: Self.hub)
        store.applyRoster([manager(), manager(second, online: false), installing], for: Self.hub)
        #expect(store.resolve([.agentsNeedsYou], in: all) == .authoritative(5))
        store.applyHello(features: [], for: otherHub)
        #expect(store.resolve([.agentsNeedsYou], in: [Self.hub: .allManagers, otherHub: .allManagers]) == .unavailable)

        store.applyRoster([manager(), .init(id: second, online: true)], for: Self.hub)
        #expect(store.snapshot[Self.hub]?.view(for: second) == nil)
        #expect(store.resolve([.agentsNeedsYou], in: all) == .unavailable)
        #expect(store.resolve([.agentsNeedsYou], in: selected) == .authoritative(2))
        store.applyRoster([manager()], for: Self.hub)
        #expect(store.resolve([.agentsNeedsYou], in: all) == .authoritative(2))
        store.applyHello(features: [CountsViewMessage.feature], for: otherHub)
        store.applyRoster([manager()], for: otherHub)
        store.receive(try message(count: 7), from: otherHub)
        #expect(store.resolve([.agentsNeedsYou], in: [Self.hub: .allManagers, otherHub: .allManagers]) == .authoritative(9))
    }

    @Test func reconnectTakesSocketOrderAndNeverUsesTimestampOrTotalsForCounts() throws {
        var store = supportedStore()
        let hub = Self.hub
        let all = [hub: CountsViewStore.Scope.allManagers]
        store.receive(try message(count: 5, epoch: "before", rev: 8), from: hub)
        store = CountsViewStore(snapshot: try diskRoundTrip(store.snapshot))
        #expect(store.resolve([.agentsNeedsYou], in: all) == .authoritative(5))

        #expect(try store.receive(message(count: 7, epoch: "before", rev: 8, asOf: 900), from: hub) == false)
        #expect(store.resolve([.agentsNeedsYou], in: all) == .authoritative(5))
        #expect(try store.receive(message(count: 2, epoch: "after", rev: 0, asOf: 1), from: hub))
        #expect(store.resolve([.agentsNeedsYou], in: all) == .authoritative(2))
        let view = CountsView(epoch: CountsEpoch("after"), rev: 1,
                              counts: .init(todosNeedsYou: .init(n: 3, more: 3), personaCards: .init(n: 1, more: 1)),
                              totals: .init(agentsNeedsYou: 99))
        store.receive(try message(manager: Self.manager, view: view), from: hub)
        #expect(store.resolve([.agentsNeedsYou], in: all) == .unavailable)
        #expect(store.resolve([.todosNeedsYou, .personaCards], in: all) == .authoritative(4))
    }

    @Test func aViewCanArriveBeforeTheRosterAndAggregationCannotOverflow() throws {
        var store = CountsViewStore()
        let all = [Self.hub: CountsViewStore.Scope.allManagers]
        store.applyHello(features: [CountsViewMessage.feature], for: Self.hub)
        store.receive(try message(count: 1), from: Self.hub)
        store.receive(try message(manager: "second", count: .max), from: Self.hub)
        #expect(store.resolve([.agentsNeedsYou], in: all) == .unavailable)
        store.applyRoster([manager()], for: Self.hub)
        #expect(store.resolve([.agentsNeedsYou], in: all) == .authoritative(1))
        store.applyRoster([manager(), manager("second")], for: Self.hub)
        store.receive(try message(manager: "second", count: .max), from: Self.hub)
        #expect(store.resolve([.agentsNeedsYou], in: all) == .unavailable)
        #expect(store.resolve([.agentsNeedsYou], in: [Self.hub: .manager("second")]) == .authoritative(.max))
    }

    private func read<T: Decodable>(_ name: String, as type: T.Type) throws -> T {
        try JSON.decoder.decode(type, from: Data(contentsOf: Self.fixture.appendingPathComponent(name)))
    }

    private func message(manager: String, view: CountsView?) throws -> CountsViewMessage {
        let data = try JSON.encoder.encode(view)
        return try JSON.decoder.decode(CountsViewMessage.self, from: Data(
            #"{"type":"counts","manager":"\#(manager)","view":\#(String(decoding: data, as: UTF8.self))}"#.utf8))
    }

    private func message(manager: String = Self.manager, count: Int, epoch: String = "e1", rev: Int = 1, asOf: Int64 = 100) throws -> CountsViewMessage {
        try message(manager: manager, view: CountsView(epoch: CountsEpoch(epoch), rev: rev, asOf: asOf,
                                                       counts: .init(agentsNeedsYou: .init(n: count, more: count))))
    }

    private func manager(_ id: String = Self.manager, online: Bool = true) -> CountsRosterEntry {
        .init(id: id, online: online, countsView: online ? true : nil)
    }

    private func supportedStore() -> CountsViewStore {
        var store = CountsViewStore()
        store.applyHello(features: [CountsViewMessage.feature], for: Self.hub)
        store.applyRoster([manager()], for: Self.hub)
        return store
    }

    private func diskRoundTrip(_ snapshot: CountsViewStore.Snapshot) throws -> CountsViewStore.Snapshot {
        try JSON.decoder.decode(CountsViewStore.Snapshot.self, from: JSON.encoder.encode(snapshot))
    }
}

private struct Kept: Decodable, Hashable {
    let hub: String
    let manager: String
    let view: CountsView
}

private struct KeepFixture: Decodable {
    struct Case: Decodable {
        struct Given: Decodable { let kept: [Kept] }
        struct Then: Decodable {
            let kept: [Kept]
            let totals: [String: Int]
        }
        struct Event: Decodable {
            enum Kind: String, Decodable {
                case arrived, arrivedEmpty, restarted, wentOffline, leftRoster, signedOut, unsupported, unavailable
            }
            let event: Kind
            let hub: String
            let manager: String?
            let view: CountsView?
        }
        let name: String
        let given: Given
        let `when`: Event
        let then: Then
    }
    let cases: [Case]
}

private struct ViewSamples: Decodable {
    struct Case: Decodable {
        struct View: Decodable { let view: Sample }
        let name: String
        let expected: View
    }

    struct Sample: Decodable {
        struct ExpectedCount: Decodable { let n: Int }
        let view: CountsView
        let counts: [String: ExpectedCount]

        init(from decoder: Decoder) throws {
            enum Keys: String, CodingKey { case counts }
            view = try CountsView(from: decoder)
            counts = try decoder.container(keyedBy: Keys.self).decode([String: ExpectedCount].self, forKey: .counts)
        }
    }
    let cases: [Case]
}

private enum SurfaceScope: String {
    case assistant, eachAssistant = "each_assistant", unscoped, allHubs = "all_hubs"
}

private struct SurfaceTable: Decodable {
    struct Surface: Decodable {
        let client: String
        let surface: String
        let count: [String]
        let scope: String
    }
    let counts: [String: JSONValue]
    let surfaces: [Surface]
}
