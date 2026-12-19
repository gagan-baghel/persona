import Foundation
import Testing
import PersonaWire

struct TodoHandoffWireTests {
    @Test func readsCompactMetadataAndProvenance() throws {
        let data = Data("""
        {
          "id": "handoff-example",
          "summary": "Continue from the saved outline.",
          "source_model": "fast-model",
          "source_tier": "draft",
          "target_model": "careful-model",
          "target_tier": "review",
          "target_machine": "computer",
          "target_session": "later",
          "budget": {"limit_tokens": 1200, "reserved_tokens": 200, "kept_tokens": 800, "omitted_items": 13},
          "source_ranges": [
            {"machine_id": "computer", "session_id": "earlier", "from_seq": 9, "to_seq": 23,
             "item_count": 15, "history": "source-history", "omitted": true, "truncated": true}
          ],
          "delivery_status": "accepted",
          "delivered_at": "2026-12-09T08:01:30.1Z"
        }
        """.utf8)
        let record = try JSON.decoder.decode(TodoContextHandoff.self, from: data)
        #expect(record.id == "handoff-example")
        #expect(record.summary == "Continue from the saved outline.")
        #expect(record.metadata.sourceModel == "fast-model")
        #expect(record.metadata.sourceTier == "draft")
        #expect(record.metadata.targetModel == "careful-model")
        #expect(record.metadata.targetTier == "review")
        #expect(record.targetMachine == "computer")
        #expect(record.targetSession == "later")
        let budget = try #require(record.metadata.budget)
        #expect(budget.limitTokens == 1200)
        #expect(budget.reservedTokens == 200)
        #expect(budget.keptTokens == 800)
        #expect(budget.omittedItems == 13)
        let range = try #require(record.sourceRanges.first)
        #expect(range.machineID == "computer")
        #expect(range.sessionID == "earlier")
        #expect(range.fromSeq == 9)
        #expect(range.toSeq == 23)
        #expect(range.itemCount == 15)
        #expect(range.history == "source-history")
        #expect(range.omitted == true)
        #expect(range.truncated == true)
        #expect(record.deliveryStatus == .accepted)
        #expect(record.deliveredAt == JSON.parseDate("2026-12-09T08:01:30.1Z"))
    }

    @Test func readsLegacySummariesWithoutInventingAReceipt() throws {
        let data = Data(#"{"id":"legacy","summary":"The original bounded summary.","source_ranges":null}"#.utf8)
        let record = try JSON.decoder.decode(TodoContextHandoff.self, from: data)
        #expect(record.summary == "The original bounded summary.")
        #expect(record.sourceRanges.isEmpty)
        #expect(record.metadata.sourceModel == nil)
        #expect(record.metadata.sourceTier == nil)
        #expect(record.metadata.targetModel == nil)
        #expect(record.metadata.targetTier == nil)
        #expect(record.metadata.budget == nil)
        #expect(record.deliveryStatus == nil)
        #expect(record.deliveryError == nil)
        #expect(record.deliveredAt == nil)
    }

    @Test(arguments: ["pending", "rejected", "unknown", "future-status"])
    func readsReceiptsAndPreservesDeliveryError(status: String) throws {
        let data = Data("""
        {"id":"handoff","summary":"Continue the task.","delivery_status":"\(status)","delivery_error":"Start could not be confirmed."}
        """.utf8)
        let record = try JSON.decoder.decode(TodoContextHandoff.self, from: data)
        #expect(record.deliveryStatus == (TodoHandoffDeliveryStatus(rawValue: status) ?? .unknown))
        #expect(record.deliveryError == "Start could not be confirmed.")
    }

    @Test func encodesOnlyTheFieldsOfTheRequestedAction() throws {
        let operationID = UUID()
        func fields(_ target: TodoHandoffRequest.Target, preview: Bool) throws -> [String: JSONValue] {
            let input = TodoHandoffRequest(operationID: operationID, target: target, preview: preview)
            return try JSON.decoder.decode([String: JSONValue].self, from: JSON.encoder.encode(input))
        }

        #expect(try fields(.role("review", rerun: true), preview: true) == [
            "operation_id": .string(operationID.uuidString), "tier": .string("review"), "rerun": .bool(true), "preview": .bool(true),
        ])
        #expect(try fields(.role("review", rerun: false), preview: false) == [
            "operation_id": .string(operationID.uuidString), "tier": .string("review"),
        ])
        #expect(try fields(.engine("alternate-engine", machine: "computer"), preview: false) == [
            "operation_id": .string(operationID.uuidString), "launcher": .string("alternate-engine"), "machine": .string("computer"),
        ])
    }
}
