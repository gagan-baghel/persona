import Foundation
import Testing

import PersonaWire

/// Every fixture in `spec/fixtures/lark-meeting-join/values.json` decodes into the generated
/// `LarkMeetingJoinWire` types and writes back byte-for-byte identically. Unknown closed-enum values
/// decode to `.unknown` and round-trip without throwing.
@Suite struct LarkMeetingJoinWireTests {
    private static let fixture = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        .appendingPathComponent("../../../../../spec/fixtures/lark-meeting-join/values.json")

    @Test func generatedTypesRoundTripEveryFixtureCase() throws {
        let root = try #require(JSONSerialization.jsonObject(with: Data(contentsOf: Self.fixture)) as? [String: Any])
        let cases = try #require(root["cases"] as? [[String: Any]])
        #expect(!cases.isEmpty)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        let decoder = JSONDecoder()

        for entry in cases {
            let name = try #require(entry["name"] as? String)
            let expected = try #require(entry["expected"] as? [String: Any])
            let definition = try #require(expected["definition"] as? String)
            let value = try #require(expected["value"])
            let data = try JSONSerialization.data(withJSONObject: value, options: [.sortedKeys, .withoutEscapingSlashes])

            let written: Data
            switch definition {
            case "LarkMeetingJoinRequest":
                written = try encoder.encode(decoder.decode(LarkMeetingJoinRequest.self, from: data))
            case "LarkMeetingJoin":
                written = try encoder.encode(decoder.decode(LarkMeetingJoin.self, from: data))
            case "LarkUpcomingMeetings":
                written = try encoder.encode(decoder.decode(LarkUpcomingMeetings.self, from: data))
            case "LarkCalendarGrant":
                written = try encoder.encode(decoder.decode(LarkCalendarGrant.self, from: data))
            case "LarkMeetingJoinError":
                written = try encoder.encode(decoder.decode(LarkMeetingJoinError.self, from: data))
            default:
                Issue.record("Unhandled fixture definition \(definition) in case \(name)")
                continue
            }
            #expect(written == data, "Fixture \(name) (\(definition)) did not round-trip")
        }
    }

    @Test func unknownClosedEnumValuesPreserveRawValue() throws {
        let join = try JSONDecoder().decode(
            LarkMeetingJoin.self,
            from: Data(#"{"state":"future_state","reason":"future_reason","action":"future_action"}"#.utf8)
        )
        #expect(join.state == .unknown("future_state"))
        #expect(join.reason == .unknown("future_reason"))
        #expect(join.action == .unknown("future_action"))

        let upcoming = try JSONDecoder().decode(
            LarkUpcomingMeetings.self,
            from: Data(#"{"calendar":"future_access","events":[]}"#.utf8)
        )
        #expect(upcoming.calendar == .unknown("future_access"))

        let refusal = try JSONDecoder().decode(
            LarkMeetingJoinError.self,
            from: Data(#"{"error":"nope","code":"future_code"}"#.utf8)
        )
        #expect(refusal.code == .unknown("future_code"))
    }
}
