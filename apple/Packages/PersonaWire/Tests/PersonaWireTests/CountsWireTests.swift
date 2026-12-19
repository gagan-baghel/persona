import Foundation
import Testing

import PersonaWire

/// The counts views of spec/fixtures/counts/view_samples.json (schema/wire/counts.schema.json, #15512) read into the
/// generated CountsView and write back the same bytes: every field, no other. A reason this app does not know is kept
/// as it came, and a count a manager did not send stays absent rather than 0.
@Suite struct CountsWireTests {
    private static let fixture = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        .appendingPathComponent("../../../../../spec/fixtures/counts/view_samples.json")

    @Test func generatedTypesWriteTheSampleBytesBack() throws {
        let root = try #require(JSONSerialization.jsonObject(with: Data(contentsOf: Self.fixture)) as? [String: Any])
        let cases = try #require(root["cases"] as? [[String: Any]])
        #expect(!cases.isEmpty)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        for c in cases {
            let view = try #require((c["expected"] as? [String: Any])?["view"] as? [String: Any])
            let data = try JSONSerialization.data(withJSONObject: view, options: [.sortedKeys, .withoutEscapingSlashes])
            let written = try encoder.encode(JSONDecoder().decode(CountsView.self, from: data))
            #expect(written == data, "\(c["name"] ?? "")")
        }
    }

    @Test func anUnknownReasonIsKeptAsItCame() throws {
        let row = try JSONDecoder().decode(CountsHeldRow.self, from: Data(#"{"id":"agent:studio/q","why":"quiet"}"#.utf8))
        #expect(row.why == .unknown("quiet"))
        #expect(String(decoding: try JSONEncoder().encode(row.why), as: UTF8.self) == #""quiet""#)
        #expect(CountsHeldReason(rawValue: "muted") == .muted)
    }

    @Test func aCountNotSentIsAbsent() throws {
        let view = try JSONDecoder().decode(CountsView.self, from: Data(
            #"{"epoch":"e1","rev":1,"as_of":1795593600000,"build":"1.0.0","counts":{}}"#.utf8))
        #expect(view.counts.agentsNeedsYou == nil)
        #expect(view.totals == nil)
        #expect(view.asOf == 1_795_593_600_000)
    }

    @Test func countsFrameKeepsUnknownRowsAndExplicitNull() throws {
        let frame = try decodeFrame("""
            {"type":"counts","manager":"assistant","view":{
              "epoch":"e","rev":0,"as_of":10,"build":"test","counts":{
                "agents_needs_you":{"n":0,"held":[{"id":"agent:studio/q","why":"quiet"}]},
                "todos_needs_you":{"n":2,"more":2},
                "future_count":{"n":8}
              }
            }}
            """)
        #expect(frame.manager == "assistant")
        #expect(frame.view?.counts.agentsNeedsYou?.n == 0)
        #expect(frame.view?.counts.agentsNeedsYou?.held?.first?.why == .unknown("quiet"))
        #expect(frame.view?.counts.todosNeedsYou?.more == 2)
        #expect(frame.view?.counts.personaCards == nil)
        let ended = try decodeFrame(#"{"type":"counts","manager":"assistant","view":null}"#)
        #expect(ended.view == nil)
    }

    @Test(arguments: [
        #"{"type":"counts","view":null}"#,
        #"{"type":"counts","manager":"","view":null}"#,
        #"{"type":"counts","manager":"assistant"}"#,
        #"{"type":"machines","manager":"assistant","view":null}"#,
        #"{"type":"counts","manager":"assistant","view":[]}"#,
    ])
    func rejectsMalformedCountsFrames(_ raw: String) {
        #expect(throws: DecodingError.self) { try decodeFrame(raw) }
    }

    @Test(arguments: [
        #"{"epoch":"","rev":0,"as_of":1,"build":"test","counts":{}}"#,
        #"{"epoch":"e","as_of":1,"build":"test","counts":{}}"#,
        #"{"epoch":"e","rev":-1,"as_of":1,"build":"test","counts":{}}"#,
        #"{"epoch":"e","rev":1.5,"as_of":1,"build":"test","counts":{}}"#,
        #"{"epoch":"e","rev":0,"as_of":1,"build":"test","counts":[]}"#,
        #"{"epoch":"e","rev":0,"as_of":1,"build":"test","counts":{"agents_needs_you":{}}}"#,
        #"{"epoch":"e","rev":0,"as_of":1,"build":"test","counts":{"todos_needs_you":{"n":"0"}}}"#,
        #"{"epoch":"e","rev":0,"as_of":1,"build":"test","counts":{"persona_cards":{"n":-1}}}"#,
    ])
    func invalidOrderingOrCountFieldsDoNotDecodeAsZero(_ view: String) {
        #expect(throws: DecodingError.self) {
            try decodeFrame(#"{"type":"counts","manager":"assistant","view":\#(view)}"#)
        }
    }

    @Test func readsTheOptionalRosterCapabilityAndInstallationMarker() throws {
        let roster = try JSON.decoder.decode([CountsRosterEntry].self, from: Data("""
            [
              {"id":"assistant","name":"Assistant","online":true,"counts_view":true},
              {"id":"offline","online":false},
              {"id":"legacy","online":true,"counts_view":false},
              {"id":"pending","online":false,"installing":"2026-12-01T00:00:00Z"}
            ]
            """.utf8))
        #expect(roster.map(\.countsView) == [true, nil, false, nil])
        #expect(roster.map(\.online) == [true, false, true, false])
        #expect(roster.filter { $0.installing != nil }.map(\.id) == ["pending"])
    }

    private func decodeFrame(_ raw: String) throws -> CountsViewMessage {
        try JSON.decoder.decode(CountsViewMessage.self, from: Data(raw.utf8))
    }
}
