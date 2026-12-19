import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Siri and Shortcuts' Ask Persona opening the main conversation (`AskPersonaFlow`): before there is a main
/// conversation, its start holds the same one start at a time on the hub (`AssistantStarts`) as Persona's page, its
/// call-first start and the Inbox's hand-off, so it never opens the main conversation beside one of them. These drive
/// the real flow on a `FakeHub` with a fresh `AssistantStarts`.
@MainActor @Suite(.serialized, .timeLimit(.minutes(1)))
struct AskPersonaStartTests {
    static let assistant = "/api/v1/assistant"
    static let conversations = "/api/v1/assistant/conversations"
    static let noMain = #"{"machine_id":"m1","launcher":"claude","cwd":"/tmp","conversations":[]}"#
    static let withMain = #"{"machine_id":"m1","launcher":"claude","cwd":"/tmp","conversations":[],"main":"main-1"}"#
    static let opened = #"{"session":{"machine_id":"m1","session_id":"new-1","status":"idle","state":"idle","assistant":true}}"#

    @MainActor final class Counter {
        var count = 0
    }

    /// Keeps the start request out until `open`.
    @MainActor final class Gate {
        var open = false
        var arrived = 0
    }

    /// A hub that answers the flow: the assistant's state, its start, and a finished turn with one answer in any
    /// conversation, so the flow's wait for the answer ends at its first look.
    private func hub(_ state: String) -> FakeHub {
        let hub = FakeHub()
        hub.on("GET", Self.assistant, json: state)
        hub.on("POST", Self.conversations, json: Self.opened)
        let items = #"{"items":[{"id":"i2","seq":2,"role":"assistant","kind":"text","text":"Three o'clock."}],"has_more":false,"to_seq":2}"#
        let sessions = #"{"sessions":[{"machine_id":"m1","session_id":"new-1","status":"idle","state":"idle","assistant":true},"#
            + #"{"machine_id":"m1","session_id":"main-1","status":"idle","state":"idle","assistant":true}]}"#
        for session in ["new-1", "main-1"] {
            hub.on("GET", "/api/v1/sessions/m1/\(session)/items", json: items)
            hub.on("POST", "/api/v1/sessions/m1/\(session)/messages", json: "{}")
        }
        hub.on("GET", "/api/v1/sessions", json: sessions)
        return hub
    }

    private func settle(_ until: () -> Bool) async {
        for _ in 0..<100 where !until() { try? await Task.sleep(for: .milliseconds(10)) }
    }

    /// Another start (the page's call here) holds the hub's start: Ask Persona sends nothing, opens nothing, and
    /// says so in one sentence, the one the Inbox's hand-off shows for the same refusal.
    @Test func aHeldStartRefusesWithoutAStartRequest() async throws {
        let hub = hub(Self.noMain)
        let api = hub.client
        let starts = AssistantStarts()
        let call = UUID()
        #expect(starts.begin(call, kind: .call, group: api.group))
        let opened = Counter()

        await #expect(throws: StarterCall.Refusal.startInFlight) {
            _ = try await AskPersonaFlow.ask(api, text: "What's on today?", starts: starts, opened: { opened.count += 1 })
        }
        #expect(hub.sent("POST", Self.conversations).isEmpty, "no second main conversation is started")
        #expect(hub.sent("POST", "/api/v1/sessions/m1/new-1/messages").isEmpty)
        #expect(hub.sent("GET", Self.assistant).count == 1, "refused before the start is asked about again")
        #expect(starts.inFlight[api.group]?.op == call, "the holder keeps its start")
        #expect(opened.count == 0)
        let sentence = IntentFailure.sentence(for: StarterCall.Refusal.startInFlight)
        #expect(sentence == StarterCall.Refusal.startInFlight.errorDescription)
        #expect(!sentence.isEmpty)
    }

    /// Nothing holds the start: the main conversation opens once, with the question, marked as Siri's, and the
    /// start is free again afterwards; the app re-reads the main conversation.
    @Test func aFreeStartOpensTheMainConversationOnce() async throws {
        let hub = hub(Self.noMain)
        let api = hub.client
        let starts = AssistantStarts()
        let opened = Counter()

        let answer = try await AskPersonaFlow.ask(api, text: "What's on today?", starts: starts, opened: { opened.count += 1 })

        #expect(answer == "Three o'clock.")
        let requests = hub.sent("POST", Self.conversations)
        #expect(requests.count == 1)
        let body = try JSONSerialization.jsonObject(with: try #require(requests.first?.body)) as? [String: Any]
        #expect(body?["main"] as? Bool == true)
        #expect(body?["prompt"] as? String == "What's on today?")
        #expect(body?["via"] as? String == "intent")
        #expect(hub.sent("POST", "/api/v1/sessions/m1/new-1/messages").isEmpty, "the question rides with the start")
        #expect(!starts.busy(api.group), "the start is free once its request settled")
        await settle { opened.count > 0 }
        #expect(opened.count == 1)
    }

    /// While Siri's start is under way it holds the hub's start: Persona's page waits (`mayStart`), and a typed
    /// start from it is refused without a request, so only one main start ever reaches the hub.
    @Test func siriHoldsTheStartWhileItsRequestIsOut() async throws {
        let hub = hub(Self.noMain)
        let gate = Gate()
        hub.onAsync("POST", Self.conversations) { _ in
            gate.arrived += 1
            while !gate.open { try await Task.sleep(for: .milliseconds(5)) }
            return Data(Self.opened.utf8)
        }
        let api = hub.client
        let starts = AssistantStarts()
        let siri = Task { try await AskPersonaFlow.startMain(api, text: "What's on today?", starts: starts, opened: {}) }
        await settle { gate.arrived > 0 }
        #expect(gate.arrived == 1)
        #expect(starts.busy(api.group))
        #expect(starts.inFlight[api.group]?.kind == .typed)
        #expect(!starts.mayStart(space: nil, group: api.group), "the page's composer waits")
        let choice = FailedStart.Choice(launcher: "claude", model: nil, effort: nil, permissionMode: nil, main: true)
        await #expect(throws: StarterCall.Refusal.startInFlight) {
            _ = try await starts.typed(api: api, receipts: false, text: "Hello", images: [], choice: choice, space: nil, op: UUID())
        }
        gate.open = true
        let started = try await siri.value
        #expect(started == .opened(SessionKey(machineID: "m1", sessionID: "new-1")))
        #expect(hub.sent("POST", Self.conversations).count == 1)
        #expect(!starts.busy(api.group))
    }

    /// A start that settled after Ask Persona's first look opened the main conversation: holding the start, it asks
    /// again and goes to that conversation instead of opening another.
    @Test func aMainOpenedMeanwhileIsUsed() async throws {
        let hub = hub(Self.withMain)
        let api = hub.client
        let starts = AssistantStarts()
        let opened = Counter()

        let started = try await AskPersonaFlow.startMain(api, text: "What's on today?", starts: starts, opened: { opened.count += 1 })

        #expect(started == .existing(SessionKey(machineID: "m1", sessionID: "main-1")))
        #expect(hub.sent("POST", Self.conversations).isEmpty)
        #expect(!starts.busy(api.group))
        await Task.yield()
        #expect(opened.count == 0)
    }

    /// With a main conversation the question goes to it as before: no start is taken, so one held elsewhere does
    /// not stop it.
    @Test func anExistingMainIsAskedAsBefore() async throws {
        let hub = hub(Self.withMain)
        let api = hub.client
        let starts = AssistantStarts()
        #expect(starts.begin(UUID(), kind: .typed, group: api.group))

        let answer = try await AskPersonaFlow.ask(api, text: "What's on today?", starts: starts)

        #expect(answer == "Three o'clock.")
        #expect(hub.sent("POST", Self.conversations).isEmpty)
        let sent = hub.sent("POST", "/api/v1/sessions/m1/main-1/messages")
        #expect(sent.count == 1)
        let body = try JSONSerialization.jsonObject(with: try #require(sent.first?.body)) as? [String: Any]
        #expect(body?["text"] as? String == "What's on today?")
        #expect(body?["via"] as? String == "intent")
    }
}
