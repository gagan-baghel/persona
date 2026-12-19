import Foundation
import Testing
@testable import Persona

@MainActor
struct ParkWatchAutoApproveTests {
    private static let state = #"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant","park_watch_auto_approve":false}"#

    private final class Seen {
        var toasts: [Toast] = []
        var saved: [APIClient.AssistantState] = []
    }

    private func model(_ hub: FakeHub, seen: Seen) -> ParkWatchAutoApproveModel {
        ParkWatchAutoApproveModel(on: false, deps: .init(api: { hub.client }, held: { nil },
                                                         saved: { seen.saved.append($0) },
                                                         toast: { seen.toasts.append($0) }))
    }

    private func state() throws -> APIClient.AssistantState {
        let data = Data(Self.state.utf8)
        return try JSONDecoder().decode(APIClient.AssistantState.self, from: data)
    }

    @Test func sendsOnlyTheWatchFieldAndKeepsTheConfirmedValue() async throws {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/assistant") { request in
            var object = try JSONSerialization.jsonObject(with: request.body ?? Data()) as? [String: Any] ?? [:]
            object["manager"] = "assistant"
            object["machine_id"] = "box"
            object["launcher"] = "claude"
            object["cwd"] = "/a"
            object["conversations"] = []
            return try JSONSerialization.data(withJSONObject: object)
        }
        let seen = Seen()
        let model = model(hub, seen: seen)
        try await model.toggle(to: true, state: state())
        #expect(model.value == true && model.saving == false)
        #expect(seen.saved.count == 1 && seen.toasts.isEmpty)
        let sent = hub.sent("PUT", "/api/v1/assistant")
        #expect(sent.count == 1 && sent.first?.headers[APIClient.managerHeader] == "assistant")
        let body = try #require(try JSONSerialization.jsonObject(with: sent.first?.body ?? Data()) as? [String: Any])
        #expect(body.count == 1 && body["park_watch_auto_approve"] as? Bool == true)
    }

    @Test func refusalPutsTheOldValueBack() async throws {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/assistant") { _ in throw APIError(status: 400, message: "refused") }
        let seen = Seen()
        let model = model(hub, seen: seen)
        try await model.toggle(to: true, state: state())
        #expect(model.value == false && model.saving == false)
        #expect(seen.saved.isEmpty && seen.toasts.count == 1)
    }
}
