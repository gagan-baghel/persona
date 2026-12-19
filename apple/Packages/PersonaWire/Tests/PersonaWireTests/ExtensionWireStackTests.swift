import Foundation
import XCTest
import PersonaWire

/// Regression tests for the generated tagged-union decoders.
///
/// In Debug builds (`-Onone`) the compiler gives every switch temporary its own stack slot and does not reuse them.
/// A tagged enum with many/large variants therefore gets an `init(from:)` frame of hundreds of KiB, which overflows a
/// worker thread's stack (the iOS feed crash behind #23477). The generator now splits every variant into its own
/// `@inline(never)` helper and dispatches through one function value, so each decoder frame stays small. These tests
/// decode typical *and* deeply nested payloads for all five previously oversized decoders on a 512 KiB stack.
private struct StackCheckFailure: Error, CustomStringConvertible {
    let description: String
}

private func requireStack(_ condition: Bool, _ message: String) throws {
    if !condition { throw StackCheckFailure(description: message) }
}

private func decodeWire<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
    try JSON.decoder.decode(T.self, from: Data(json.utf8))
}

private func roundTripWire<T: Codable>(_ value: T) throws -> T {
    let data = try JSON.encoder.encode(value)
    return try JSON.decoder.decode(T.self, from: data)
}

final class ExtensionWireStackTests: XCTestCase {
    private static let stackSize = 512 * 1024

    private final class Box: @unchecked Sendable {
        var error: Error?
    }

    /// Runs `work` on a dedicated thread whose stack is capped at 512 KiB. A decoder frame that grew past the guard
    /// page would crash the process here; any thrown/asserted failure is re-reported on the test thread.
    private func runOn512KiBStack(_ work: @escaping @Sendable () throws -> Void) {
        let box = Box()
        let finished = expectation(description: "decoding finished on a 512 KiB stack")
        let thread = Thread {
            defer { finished.fulfill() }
            do {
                try work()
            } catch {
                box.error = error
            }
        }
        thread.stackSize = Self.stackSize
        XCTAssertEqual(thread.stackSize, Self.stackSize)
        thread.start()
        wait(for: [finished], timeout: 30)
        if let error = box.error {
            XCTFail("512 KiB stack decode failed: \(error)")
        }
    }

    // MARK: - ExtensionComponent (the original 487 KiB frame)

    func testComponentFeedWithNestedViewsOn512KiBStack() {
        // APIClient lives in the host app. Mirror its complete feed envelope here, with empty items and plans so the
        // test exercises the production views decoder without importing the host.
        struct FeedResponse: Codable, Sendable {
            let items: [JSONValue]
            let plans: [String: JSONValue]?
            let views: [String: ExtensionAssistantView]?
            let viewBlocks: [String]?
            let nextCursor: String?
            let clearFloorAt: Date?

            enum CodingKeys: String, CodingKey {
                case items, plans, views
                case nextCursor = "next_cursor", clearFloorAt = "clear_floor_at"
                case viewBlocks = "view_blocks"
            }
        }

        let data = Data(#"""
        {
          "items": [], "plans": {}, "view_actions": {}, "view_blocks": ["v"],
          "next_cursor": "more", "clear_floor_at": null,
          "views": {"v": {
            "id": "v", "conversation": "c", "version": 1,
            "created_at": "2026-12-15T00:00:00Z", "updated_at": "2026-12-15T00:00:00Z",
            "view": {
              "fallback": "Summary",
              "sections": [{"items": [
                {"type": "text", "text": "Hello"},
                {"type": "metric", "label": "Count", "value": "42"},
                {"type": "future_component"}
              ]}],
              "pages": {"detail": {"sections": [{"items": [
                {"type": "table", "columns": [{"title": "Count"}], "rows": [["42"]]},
                {"type": "divider"}
              ]}]}}
            }
          }}
        }
        """#.utf8)

        runOn512KiBStack {
            let feed = try JSON.decoder.decode(FeedResponse.self, from: data)
            let encoded = try JSON.encoder.encode(feed)
            let roundTripped = try JSON.decoder.decode(FeedResponse.self, from: encoded)
            try requireStack(roundTripped.nextCursor == "more", "nextCursor lost")
            try requireStack(roundTripped.viewBlocks == ["v"], "viewBlocks lost")
            let view = try XCTUnwrap(roundTripped.views?["v"]?.view)
            let items = try XCTUnwrap(view.sections.first?.items)
            try requireStack(items.map(\.type) == ["text", "metric", "future_component"],
                        "top-level component tags \(items.map(\.type))")
            guard case .text(let text) = items.first, case .unknown(let tag) = items.last else {
                throw StackCheckFailure(description: "Lost a known component or the unknown tag")
            }
            try requireStack(text.text == "Hello", "text payload lost")
            try requireStack(tag == "future_component", "unknown tag mismatch")
            let detail = try XCTUnwrap(view.pages?["detail"]?.sections.first?.items)
            try requireStack(detail.map(\.type) == ["table", "divider"], "nested page tags")
            guard case .table(let table) = detail.first else {
                throw StackCheckFailure(description: "Missing the nested table")
            }
            try requireStack(table.rows == [["42"]], "table rows lost")
        }
    }

    // MARK: - ExtensionMessagingPart (166,992 B baseline frame)

    func testMessagingPartTypicalAndNestedOn512KiBStack() {
        let nestedCard = #"""
        {"kind":"card","text":"Card","view":{"title":"Card","sections":[{"items":[
          {"type":"text","text":"Card body"},
          {"type":"table","columns":[{"title":"N"}],"rows":[["1"],["2"]]},
          {"type":"graph","nodes":[{"id":"a","title":"A"},{"id":"b","title":"B"}],
           "edges":[{"from":"a","to":"b"}]}
        ]}]}}
        """#
        let cases: [(String, String)] = [
            (#"{"kind":"text","text":"Hello"}"#, "text"),
            (#"{"kind":"mention","text":"@Alice","user_id":"u1"}"#, "mention"),
            (#"{"kind":"link","text":"Link","url":"https://example.com/a"}"#, "link"),
            (#"{"kind":"code","text":"print(1)","language":"swift"}"#, "code"),
            (#"{"kind":"system","text":"joined"}"#, "system"),
            (nestedCard, "card"),
            (#"{"kind":"mystery_part","x":1}"#, "mystery_part"),
        ]
        runOn512KiBStack {
            for (json, expectedTag) in cases {
                let part = try decodeWire(ExtensionMessagingPart.self, json)
                try requireStack(part.kind == expectedTag,
                             "MessagingPart tag \(part.kind) != \(expectedTag) for \(json)")
                let again = try roundTripWire(part)
                try requireStack(again.kind == expectedTag, "MessagingPart round-trip tag for \(expectedTag)")
            }
            let card = try decodeWire(ExtensionMessagingPart.self, nestedCard)
            guard case .card(let payload) = card else {
                throw StackCheckFailure(description: "expected .card, got \(card.kind)")
            }
            let items = payload.view.sections.first?.items ?? []
            try requireStack(items.map(\.type) == ["text", "table", "graph"],
                        "card nested components \(items.map(\.type))")
            guard case .table(let table) = items[1] else {
                throw StackCheckFailure(description: "card did not keep the nested table")
            }
            try requireStack(table.rows == [["1"], ["2"]], "card table rows lost")
        }
    }

    // MARK: - ExtensionUIStreamOperation (162,048 B baseline frame)

    func testUIStreamOperationTypicalAndNestedOn512KiBStack() {
        let replace = #"""
        {"op":"replace","key":"route","view":{"sections":[{"items":[
          {"type":"graph","nodes":[{"id":"a","title":"Start"},{"id":"b","title":"Finish"}],
           "edges":[{"from":"a","to":"b","label":"Walk","tone":"positive"}]},
          {"type":"table","columns":[{"title":"Minutes"}],"rows":[["20"],["3"]]}
        ]}]}}
        """#
        let cases: [(String, String)] = [
            (replace, "replace"),
            (#"{"op":"insert","parent":"root","before":"k2","item":{"type":"text","text":"new"}}"#, "insert"),
            (#"{"op":"remove","key":"old"}"#, "remove"),
            (#"{"op":"move","key":"k","parent":"p","before":"other"}"#, "move"),
            (#"{"op":"frobnicate"}"#, "frobnicate"),
        ]
        runOn512KiBStack {
            for (json, expectedOp) in cases {
                let op = try decodeWire(ExtensionUIStreamOperation.self, json)
                try requireStack(op.op == expectedOp, "UIStreamOperation op \(op.op) != \(expectedOp)")
                let again = try roundTripWire(op)
                try requireStack(again.op == expectedOp, "UIStreamOperation round-trip for \(expectedOp)")
            }
            let replaced = try decodeWire(ExtensionUIStreamOperation.self, replace)
            guard case .replace(let payload) = replaced else {
                throw StackCheckFailure(description: "expected .replace")
            }
            try requireStack(payload.key == "route", "replace key lost")
            let items = payload.view?.sections.first?.items ?? []
            try requireStack(items.map(\.type) == ["graph", "table"], "replace nested items")
            guard case .graph(let graph) = items.first else {
                throw StackCheckFailure(description: "missing nested graph")
            }
            try requireStack(graph.edges?.first?.label == "Walk", "graph edge label lost")
        }
    }

    // MARK: - ExtensionSurfaceStreamFrame (99,552 B baseline frame)

    func testSurfaceStreamFrameTypicalOn512KiBStack() {
        let frames = [
            #"{"op":"surface_begin","protocol":2,"surface_id":"sample","seq":1,"ui_version":15,"fallback":"Route.","model":{"show":false}}"#,
            #"{"op":"patch_item","protocol":2,"surface_id":"sample","seq":2,"section_key":"route","item_key":"graph","item":{"type":"graph","nodes":[{"id":"a","title":"Start"},{"id":"b","title":"Finish"}],"edges":[{"from":"a","to":"b"}]}}"#,
            #"{"op":"patch_item","protocol":2,"surface_id":"sample","seq":3,"section_key":"route","item_key":"table","item":{"type":"table","columns":[{"title":"Minutes"}],"rows":[["20"]]}}"#,
            #"{"op":"patch_model","protocol":2,"surface_id":"sample","seq":4,"patch":{"show":true}}"#,
            #"{"op":"surface_commit","protocol":2,"surface_id":"sample","seq":5}"#,
            #"{"op":"surface_abort","protocol":2,"surface_id":"sample","seq":6}"#,
            #"{"op":"unknown_future_op","protocol":2,"surface_id":"sample","seq":7}"#,
        ]
        let expected = ["surface_begin", "patch_item", "patch_item", "patch_model",
                        "surface_commit", "surface_abort", "unknown_future_op"]
        runOn512KiBStack {
            for (json, expectedOp) in zip(frames, expected) {
                let frame = try decodeWire(ExtensionSurfaceStreamFrame.self, json)
                try requireStack(frame.op == expectedOp, "SurfaceStreamFrame op \(frame.op) != \(expectedOp)")
                let again = try roundTripWire(frame)
                try requireStack(again.op == expectedOp, "SurfaceStreamFrame round-trip for \(expectedOp)")
            }
        }
    }

    // MARK: - ExtensionUIStreamServerEnvelope (82,016 B baseline frame)

    func testUIStreamServerEnvelopeTypicalAndNestedOn512KiBStack() {
        let snapshot = #"""
        {"type":"extension_ui_stream","kind":"snapshot","manager":"owner","request_id":"r1",
         "snapshot":{"protocol":1,"session":"session","epoch":"e1","version":1,"root_key":"page",
                     "view":{"title":"Nested","sections":[{"items":[
                       {"type":"text","text":"Snapshot body"},
                       {"type":"metric","label":"OK","value":"1"}
                     ]}]}}}
        """#
        let cases: [(String, String)] = [
            (#"{"type":"extension_ui_stream","kind":"closed","manager":"owner","session":"sess"}"#, "closed"),
            (#"{"type":"extension_ui_stream","kind":"error","manager":"owner","error":{"code":"offline","message":"down"}}"#, "error"),
            (snapshot, "snapshot"),
            (#"{"kind":"future_envelope"}"#, "future_envelope"),
        ]
        runOn512KiBStack {
            for (json, expectedKind) in cases {
                let envelope = try decodeWire(ExtensionUIStreamServerEnvelope.self, json)
                try requireStack(envelope.kind == expectedKind,
                            "ServerEnvelope kind \(envelope.kind) != \(expectedKind)")
                let again = try roundTripWire(envelope)
                try requireStack(again.kind == expectedKind, "ServerEnvelope round-trip for \(expectedKind)")
            }
            let closed = try decodeWire(ExtensionUIStreamServerEnvelope.self,
                                    #"{"type":"extension_ui_stream","kind":"closed","session":"sess"}"#)
            guard case .closed(let payload) = closed else {
                throw StackCheckFailure(description: "expected .closed")
            }
            try requireStack(payload.session == "sess", "closed session lost")

            let snap = try decodeWire(ExtensionUIStreamServerEnvelope.self, snapshot)
            guard case .snapshot(let payload) = snap else {
                throw StackCheckFailure(description: "expected .snapshot")
            }
            let items = payload.snapshot.view.sections.first?.items ?? []
            try requireStack(items.map(\.type) == ["text", "metric"], "snapshot nested components")
        }
    }
}
