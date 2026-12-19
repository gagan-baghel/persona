import Foundation
import Testing
@testable import Persona

/// Replays spec/fixtures/handoff-todo-sync/cases.json through the Apple card's missing-to-do decision.
struct HandoffTodoWatermarkTests {
    private static let repo = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()

    private struct Fixture: Decodable {
        struct Case: Decodable {
            struct Input: Decodable {
                var todoID: String
                var entryWriteSeq: UInt64?
                var placementWait: String?
                var loaded: Bool
                var syncedWriteSeq: UInt64
                var refreshPending: Bool
                var legacyRefetchDone: Bool
                var legacyElapsedMS: Int

                enum CodingKeys: String, CodingKey {
                    case todoID = "todo_id"
                    case entryWriteSeq = "entry_write_seq"
                    case placementWait = "placement_wait"
                    case loaded
                    case syncedWriteSeq = "synced_write_seq"
                    case refreshPending = "refresh_pending"
                    case legacyRefetchDone = "legacy_refetch_done"
                    case legacyElapsedMS = "legacy_elapsed_ms"
                }
            }
            struct Expected: Decodable { var state: String; var gone: Bool }
            var name: String
            var input: Input
            var expected: Expected
        }
        var graceMS: Int
        var cases: [Case]

        enum CodingKeys: String, CodingKey { case graceMS = "grace_ms", cases }
    }

    @Test func sharedCases() throws {
        let data = try Data(contentsOf: Self.repo.appending(path: "spec/fixtures/handoff-todo-sync/cases.json"))
        let fixture = try JSONDecoder().decode(Fixture.self, from: data)
        #expect(fixture.graceMS == Int(DispatchedTasks.todoLegacyGrace * 1000))
        for tc in fixture.cases {
            let input = tc.input
            let entry = DispatchedTasks.Entry(
                id: "plan:0:0", todoID: input.todoID, title: "Example task",
                placementWait: input.placementWait, todoWriteSeq: input.entryWriteSeq
            )
            let sync = DispatchHandoffCard.MissingTodoSync(
                loaded: input.loaded,
                syncedWriteSeq: input.syncedWriteSeq,
                refreshing: input.refreshPending,
                legacyRefetchDone: input.legacyRefetchDone,
                legacyElapsed: TimeInterval(input.legacyElapsedMS) / 1000
            )
            let meta = DispatchHandoffCard.resolveUnstartedMeta(
                entry: entry, todo: nil, superseded: nil, startFailureCard: nil,
                fallbackFailure: nil, sync: sync
            )
            switch tc.expected.state {
            case "gone":
                #expect(meta == .gone, "\(tc.name)")
            case "placement_wait":
                if case .placementWait = meta {} else { Issue.record("\(tc.name): \(meta)") }
            default:
                #expect(meta == .starting, "\(tc.name)")
            }
            #expect((meta == .gone) == tc.expected.gone, "\(tc.name)")
        }
    }
}
