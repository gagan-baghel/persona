import Foundation
import Testing
import PersonaWire

@Test func kbStatsDecodesHubCountsDiskAndIndex() throws {
    let json = """
    {
      "entries":{"projects":2,"topics":1,"chats":3,"people":4,"docs":4,"meetings":1,"events":0,"recordings":1,"total":16},
      "disk":{"bytes":4294967296,"index_bytes":1024,"measured_at":"2026-12-05T10:00:00.123456789Z"},
      "search_index":{"ready":true,"updated_at":"2026-12-05T09:55:00+00:00"}
    }
    """
    let stats = try JSONDecoder().decode(KBStats.self, from: Data(json.utf8))
    let entries = try #require(stats.entries)
    #expect(entries.total == 16)
    #expect(entries.countsByKind == [
        .known(.projects): 2, .known(.topics): 1, .known(.chats): 3, .known(.people): 4,
        .known(.docs): 4, .known(.meetings): 1, .known(.events): 0, .known(.recordings): 1
    ])
    #expect(entries.segments.map(\.kind) == [
        .known(.projects), .known(.topics), .known(.chats), .known(.people),
        .known(.docs), .known(.meetings), .known(.recordings)
    ])
    #expect(entries.segments.first?.fraction == 0.125)
    #expect(entries.segments.reduce(0) { $0 + $1.fraction } == 1)
    #expect(stats.disk?.bytes == 4_294_967_296)
    #expect(stats.disk?.indexBytes == 1024)
    #expect(stats.disk?.measuredAt == JSON.parseDate("2026-12-05T10:00:00.123Z"))
    #expect(stats.searchIndex?.ready == true)
    #expect(stats.searchIndex?.updatedAt == JSON.parseDate("2026-12-05T09:55:00Z"))
}

@Test func kbStatsKeepsFutureKindsAndAccountsForMissingCounts() throws {
    let json = """
    {"entries":{"total":10,"docs":4,"notes":2,"future_metadata":{"version":1},"projects":null},
     "disk":{"bytes":0},"search_index":{"ready":false}}
    """
    let stats = try JSONDecoder().decode(KBStats.self, from: Data(json.utf8))
    let entries = try #require(stats.entries)
    #expect(entries.segments.map(\.kind) == [.known(.docs), .unknown("notes"), nil])
    #expect(entries.segments.map(\.count) == [4, 2, 4])
    #expect(entries.segments.map(\.fraction) == [0.4, 0.2, 0.4])
    #expect(entries.countsByKind[.known(.projects)] == nil)
    #expect(stats.disk?.bytes == 0)
    #expect(stats.disk?.indexBytes == nil)
    #expect(stats.disk?.measuredAt == nil)
    #expect(stats.searchIndex?.ready == false)
    #expect(stats.searchIndex?.updatedAt == nil)
}

@Test func kbStatsDistinguishesMissingTotalsAndConfirmedEmpty() throws {
    let incomplete = try JSONDecoder().decode(KBStats.self, from: Data(#"{"entries":{"docs":1}}"#.utf8))
    let available = OverviewSummary.KnowledgeBase.compute(stats: incomplete, activity: nil, now: .distantPast)
    #expect(available.totalEntries == nil)
    #expect(available.segments.first?.fraction == 1)

    let missing = try JSONDecoder().decode(KBStats.self, from: Data("{}".utf8))
    #expect(missing.entries == nil)
    #expect(missing.disk == nil)
    #expect(missing.searchIndex == nil)

    let empty = try JSONDecoder().decode(KBStats.self, from: Data(#"{"entries":{"total":0,"docs":0}}"#.utf8))
    let loaded = OverviewSummary.KnowledgeBase.compute(stats: empty, activity: [], now: .distantPast)
    #expect(loaded.totalEntries == 0)
    #expect(loaded.segments.isEmpty)
    #expect(loaded.recent?.newOrChanged == 0)
    #expect(loaded.recent?.added == 0)
}

@Test func kbStats404LeavesTheIndependentActivityAvailable() throws {
    let now = try #require(JSON.parseDate("2026-12-05T12:00:00Z"))
    let json = """
    {"items":[
        {"kind":"docs","id":"d1","updated":"2026-11-30T12:00:00Z","modified_at":"2026-12-04T12:00:00Z"},
        {"kind":"recordings","id":"r1","updated":"2026-12-05T10:30:00Z"},
        {"kind":"events","id":"e1","updated":"2026-12-05T12:00:01Z"},
        {"kind":"people","id":"p1","updated":"0001-01-01T00:00:00Z"}
    ]}
    """
    let activity = try JSONDecoder().decode(KBStats.ActivityList.self, from: Data(json.utf8))
    #expect(KBStats.isUnsupported(statusCode: 404))
    #expect(!KBStats.isUnsupported(statusCode: 403))
    #expect(!KBStats.isUnsupported(statusCode: 503))
    let tile = OverviewSummary.KnowledgeBase.compute(stats: nil, activity: activity.items, now: now)
    #expect(tile.totalEntries == nil)
    #expect(tile.segments.isEmpty)
    #expect(tile.recent?.newOrChanged == 2)
    #expect(tile.recent?.added == nil)
}

@Test func kbActivityCountsAnAddedAndEditedEntryOnce() throws {
    let now = try #require(JSON.parseDate("2026-12-05T12:00:00Z"))
    let then = now.addingTimeInterval(-86_400)
    let summary = KBStats.RecentActivity.compute([
        .init(createdAt: then, changedAt: now),
        .init(createdAt: then.addingTimeInterval(-1), changedAt: then),
        .init(createdAt: then.addingTimeInterval(-1), changedAt: then.addingTimeInterval(-1)),
        .init(createdAt: now.addingTimeInterval(1), changedAt: nil)
    ], now: now)
    #expect(summary.added == 1)
    #expect(summary.newOrChanged == 2)
}
