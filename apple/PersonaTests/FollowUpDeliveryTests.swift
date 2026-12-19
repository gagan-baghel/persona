import Foundation
import PersonaWire
import Testing
@testable import Persona

@MainActor
struct FollowUpDeliveryTests {
    private let key = SessionKey(machineID: "m", sessionID: "follow-up")
    private let path = "/api/v1/sessions/m/follow-up/messages"

    private func settings(_ preference: Bool?) throws -> APIClient.AssistantState {
        let field = preference.map { #","interject_background":\#($0)"# } ?? ""
        let json = #"{"machine_id":"m","launcher":"claude","cwd":"/","conversations":[]\#(field)}"#
        return try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(json.utf8))
    }

    private func fixture(_ preference: Bool?, assistant: Bool = false, extra: String = "") throws -> (AppModel, FakeHub) {
        let hub = FakeHub()
        hub.on("POST", path, json: #"{"ok":true}"#)
        let app = AppModel(stateFolder: URL.temporaryDirectory.appending(path: UUID().uuidString))
        app.forgetRestoredForTests()
        app.apiForTests = hub.client
        app.assistantSettingsSaved(try settings(preference))
        let json = #"{"machine_id":"m","session_id":"follow-up","status":"working","assistant":\#(assistant)\#(extra)}"#
        let row = try JSON.decoder.decode(Session.self, from: Data(json.utf8))
        app.applySessions([key.machineRef: [row]])
        return (app, hub)
    }

    private func body(_ hub: FakeHub) throws -> [String: Any] {
        let posts = hub.requests.filter { $0.method == "POST" }
        #expect(posts.map(\.path) == [path])
        let data = try #require(posts.first?.body)
        return try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
    }

    @Test(arguments: [true, false], [true, false])
    func oneFollowUpKeepsItsChoiceAcrossOutboxRestore(assistant: Bool, steer: Bool) async throws {
        let (app, hub) = try fixture(steer, assistant: assistant)
        #expect(app.sendNow(key, text: "Use the shorter version", isOwnerComposer: true))
        let pending = try #require(app.chat(key).pending.last)
        #expect(QueuePlacement.inStrip(pending, working: true) == !steer)
        let restored = try JSON.decoder.decode(PendingMessage.self, from: JSON.encoder.encode(pending))
        app.assistantSettingsSaved(try settings(!steer))
        #expect(await app.sendPending(key, restored) == .sent)
        let request = try body(hub)
        #expect(request["client_msg_id"] as? String == pending.id.uuidString)
        #expect(request["steer"] as? Bool == steer)
        #expect(request["interject_background"] == nil)
    }

    @Test(arguments: [#","state":"needs_you""#, #","pending_interactions":1"#, #","compaction":{"state":"running"}"#,
                      #","pending_switch":{"launcher":"codex"}"#, #","switching":true"#, #","bypass_pending":true"#,
                      #","undelivered":[{"id":"held","text":"later","at":"2026-11-17T10:00:00Z","state":"waiting","blocker":"background_tasks"}]"#])
    func guardsForceAnExplicitQueue(_ extra: String) async throws {
        let (app, hub) = try fixture(true, extra: extra)
        #expect(await app.send(key, text: "Later"))
        #expect(try body(hub)["steer"] as? Bool == false)
    }

    @Test(arguments: [InteractionKind.question, .permission])
    func aCardArrivingWhileOfflinePreventsSteering(_ kind: InteractionKind) async throws {
        let (app, hub) = try fixture(true)
        #expect(app.sendNow(key, text: "Another thought"))
        let pending = try #require(app.chat(key).pending.last)
        #expect(pending.steer == true)
        app.replaceInteractions("", [Interaction(id: "decision", machineID: "m", sessionID: key.sessionID, kind: kind)])
        #expect(await app.sendPending(key, pending) == .sent)
        #expect(try body(hub)["steer"] as? Bool == false)
    }

    @Test func missingPreferenceOmitsTheKeyEvenWhenGuarded() async throws {
        let (app, hub) = try fixture(nil, extra: #","pending_interactions":1"#)
        #expect(app.sendNow(key, text: "Wait"))
        let pending = try #require(app.chat(key).pending.last)
        #expect(pending.queuedMode == true)
        #expect(await app.sendPending(key, pending) == .sent)
        #expect(try body(hub)["steer"] == nil)
    }

    @Test func aRestoredSteerIsOmittedIfTheHubNoLongerSupportsIt() async throws {
        let (app, hub) = try fixture(true)
        #expect(app.sendNow(key, text: "Another thought"))
        let pending = try #require(app.chat(key).pending.last)
        #expect(pending.steer == true)
        app.assistantSettingsSaved(try settings(nil))
        #expect(await app.sendPending(key, pending) == .sent)
        #expect(try body(hub)["steer"] == nil)
    }

    @Test(arguments: [#","state":"idle""#, #","background_working":true"#, #","queued":["earlier"]"#,
                      #","guest":true"#, #","origin":"inbox""#, #","manager":"other""#])
    func noActiveSteerableTurnOmitsTheField(_ extra: String) async throws {
        let (app, hub) = try fixture(true, assistant: true, extra: extra)
        #expect(await app.send(key, text: "Hello"))
        #expect(try body(hub)["steer"] == nil)
    }

    @Test func directSendCanSteerAndKeepsTheMessageID() async throws {
        let (app, hub) = try fixture(true, extra: #","queued":["relay"],"queued_relayed":1"#)
        let id = UUID()
        #expect(await app.send(key, text: "Update", clientMsgID: id))
        let request = try body(hub)
        #expect(request["steer"] as? Bool == true)
        #expect(request["client_msg_id"] as? String == id.uuidString)
    }

    private func checkReplay(_ hub: FakeHub, steer: Bool?, id: UUID? = nil) throws {
        let posts = hub.sent("POST", path)
        try #require(posts.count == 2)
        let bodies = try posts.map { post in
            let data = try #require(post.body)
            return try #require(JSONSerialization.jsonObject(with: data) as? NSDictionary)
        }
        let firstID = try #require(bodies[0]["client_msg_id"] as? String)
        if let id { #expect(firstID == id.uuidString) }
        #expect(posts.allSatisfy { $0.headers[OpRetry.header] == firstID.lowercased() })
        #expect(bodies[0]["steer"] as? Bool == steer)
        if steer == nil { #expect(bodies[0]["steer"] == nil) }
        #expect(bodies[0] == bodies[1])
    }

    @Test(arguments: [true, false, nil] as [Bool?])
    func lostReplyKeepsTheFirstDispatchAcrossRelaunch(_ steer: Bool?) async throws {
        let (app, hub) = try fixture(steer)
        // Selected while working. A card or an older hub can still veto it before the first POST.
        let pending = PendingMessage(text: "Update", images: [], steer: true)
        app.chat(key).pending = [pending]
        let card = Interaction(id: "decision", machineID: "m", sessionID: key.sessionID, kind: .question)
        if steer == false { app.replaceInteractions("", [card]) }
        hub.on("POST", path) { _ in throw URLError(.timedOut) }
        #expect(await app.sendPending(key, pending) == .waiting)

        let restored = AppModel(stateFolder: app.stateFolder)
        restored.apiForTests = hub.client
        restored.applySessions(app.sessionsByMachine)
        restored.assistantSettingsSaved(try settings(true))
        restored.replaceInteractions("", steer == true ? [card] : [])
        restored.restoreOutbox()
        let retry = try #require(restored.chat(key).pending.first)
        hub.on("POST", path, json: "{}")
        #expect(await restored.sendPending(key, retry) == .sent)
        try checkReplay(hub, steer: steer, id: pending.id)
    }

    @Test(arguments: [true, false, nil] as [Bool?], [true, false])
    func directRetryKeepsTheFirstDispatch(_ steer: Bool?, explicitID: Bool) async throws {
        let (app, hub) = try fixture(steer)
        let id = explicitID ? UUID() : nil
        hub.on("POST", path) { _ in throw URLError(.timedOut) }
        #expect(await !app.send(key, text: "Update", clientMsgID: id))
        app.assistantSettingsSaved(try settings(steer != true))
        if steer == true { app.patchListedSession(key) { $0.state = .idle } }
        app.assistantModels[key] = "next-model"
        hub.on("POST", path, json: "{}")
        #expect(await app.send(key, text: "Update", clientMsgID: id))
        try checkReplay(hub, steer: steer, id: id)
    }

    @Test func aRefusedSendRechecksGuardsOnlyAfterGettingANewID() async throws {
        let (app, hub) = try fixture(true)
        let pending = PendingMessage(text: "Update", images: [], steer: true)
        app.chat(key).pending = [pending]
        hub.on("POST", path) { _ in throw URLError(.timedOut) }
        #expect(await app.sendPending(key, pending) == .waiting)
        app.replaceInteractions("", [Interaction(id: "decision", machineID: "m", sessionID: key.sessionID, kind: .permission)])
        hub.on("POST", path) { _ in
            throw APIError(status: 409, message: "Draft", fields: ["code": "input_draft", "delivered": "none"])
        }
        #expect(await app.sendPending(key, pending) == .failed)
        try checkReplay(hub, steer: true, id: pending.id)

        app.retry(key, pending)
        let renewed = try #require(app.chat(key).pending.first)
        #expect(renewed.id != pending.id)
        hub.on("POST", path, json: "{}")
        #expect(await app.sendPending(key, renewed) == .sent)
        let last = try #require(hub.sent("POST", path).last)
        #expect(last.headers[OpRetry.header] == renewed.id.uuidString.lowercased())
        let data = try #require(last.body)
        #expect(try (JSONSerialization.jsonObject(with: data) as? [String: Any])?["steer"] as? Bool == false)
    }
}
