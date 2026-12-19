import Foundation
import Testing
@testable import Persona
import PersonaWire

/// The hub's `tool_call` (docs/protocol/protocol.md): only a JSON `true` in `autonomous` marks a full-autonomy write
/// (#26391); anything else is an ordinary call that shows its card as before. Made-up values.
@MainActor
struct PhoneToolCallDecodeTests {
    private func decoded(_ autonomous: String?) -> (id: String, name: String, args: JSONValue, autonomous: Bool)? {
        let field = autonomous.map { #","autonomous":\#($0)"# } ?? ""
        let json = #"{"type":"tool_call","call_id":"c1","name":"phone_calendar_create_event","args":{"title":"Team sync"}\#(field)}"#
        guard case .toolCall(let id, let name, let args, let flag)? = ServerEvent.decode(Data(json.utf8)) else { return nil }
        return (id, name, args, flag)
    }

    @Test func onlyAJSONTrueMarksTheCallAutonomous() throws {
        let marked = try #require(decoded("true"))
        #expect(marked.id == "c1" && marked.name == "phone_calendar_create_event" && marked.autonomous)
        #expect(marked.args["title"] == .string("Team sync"))
        for value in [nil, "false", #""true""#, "1", "0", "null", "{}", "[true]"] as [String?] {
            let call = try #require(decoded(value), "the call itself still decodes: \(value ?? "missing")")
            #expect(!call.autonomous, "\(value ?? "missing") is not a JSON true")
            #expect(call.id == "c1" && call.args["title"] == .string("Team sync"))
        }
    }

    @Test func aCallWithoutArgsStillDecodesUnmarked() throws {
        guard case .toolCall(let id, _, let args, let autonomous)? =
            ServerEvent.decode(Data(#"{"type":"tool_call","call_id":"c2","name":"phone_device_info"}"#.utf8)) else {
            Issue.record("tool_call without args did not decode")
            return
        }
        #expect(id == "c2" && args == .object([:]) && !autonomous)
    }
}
