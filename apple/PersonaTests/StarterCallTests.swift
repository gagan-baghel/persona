import Foundation
import PersonaWire
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// The new-conversation page's call (#31254, docs/assistant/voice.md 6.14). The phone icon shows on Persona's new
/// conversation wherever the hub's voice extension takes a call and nothing holds the page; its tap says "Calling…" at
/// once, asks the hub's side, the microphone and what is on before anything is opened, opens the conversation through
/// the page's own start with an empty first message (one start at a time, typed or a call's: `AssistantStarts`), moves
/// the page to it and calls it there. The iPhone's is a system call (`PersonaCalls.callOpening`), the iPad's the voice
/// chat in the app (`StarterDialer`). These drive the page's real start (`StarterCall.persona`, an `AppModel` on a
/// `FakeHub`), the real voice probe, and for the iPad a real `VoiceCalls` start on a fake socket.
@MainActor @Suite(.serialized, .timeLimit(.minutes(1)))
struct StarterCallTests {
    nonisolated static let voiceRunning = #"{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"running"}]}"#
    nonisolated static let voiceWaiting = #"{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"needs_setup","needs_setup":["The realtime service's address and key"]}]}"#
    nonisolated static let noVoice = #"{"extensions":[]}"#
    nonisolated static let protocol2 = #"{"protocol":2,"features":["target","runs"]}"#
    nonisolated static let opened = #"{"session":{"machine_id":"m1","session_id":"new-call-1","status":"idle","state":"idle","assistant":true}}"#
    static let conversations = "/api/v1/assistant/conversations"

    /// Lets a held request go, or keeps it until its task is cancelled.
    @MainActor final class Gate {
        var open = false
        var arrived = 0
        /// The call is still on (a hang-up sets it false).
        var live = true
    }

    /// Persona's page on a fake hub: an `AppModel` showing it (with or without a main conversation), the voice
    /// extension's answers, and the call-first start answered at once, held by `gate`, or refused.
    @MainActor final class Page {
        let hub = FakeHub()
        let model: AppModel
        let api: APIClient
        let gate = Gate()
        var onPage = true
        var group: String { api.group }

        init(main: Bool = false, extensions: String = StarterCallTests.voiceRunning, info: String? = StarterCallTests.protocol2,
             held: Bool = false, start: FakeHub.Route? = nil) throws {
            model = AppModel(stateFolder: FileManager.default.temporaryDirectory.appending(path: "starter-call-" + UUID().uuidString))
            model.forgetRestoredForTests()
            model.linkHooksForTests = (transport: try #require(hub.client.transport), socket: { SyncSocket() })
            model.connectOnly(.demo)
            var client = hub.client
            client.extensionsAPI = true
            api = client
            model.apiForTests = client
            let state = main ? #"{"machine_id":"m1","launcher":"claude","cwd":"/tmp","conversations":[],"main":"main-1"}"#
                             : #"{"machine_id":"m1","launcher":"claude","cwd":"/tmp","conversations":[]}"#
            model.assistantSettingsSaved(try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(state.utf8)))
            hub.on("GET", "/api/v1/assistant", json: state)
            hub.on("GET", "/api/v1/extensions", json: extensions)
            if let info { hub.on("GET", "/api/v1/extensions/voice/info", json: info) }
            if let start {
                hub.on("POST", StarterCallTests.conversations, start)
            } else if held {
                let gate = gate
                hub.onAsync("POST", StarterCallTests.conversations) { _ in
                    gate.arrived += 1
                    while !gate.open { try await Task.sleep(for: .milliseconds(5)) }
                    return Data(StarterCallTests.opened.utf8)
                }
            } else {
                hub.on("POST", StarterCallTests.conversations, json: StarterCallTests.opened)
            }
            VoiceSupport.shared.forget(group: client.group)
        }

        /// The page's call, as `AssistantView` makes it: the page's picks (a launcher here), its page check.
        func starter(limit: Duration = StarterCall.defaultLimit) -> StarterCall {
            var call = StarterCall.persona(model: model, group: group, page: UUID(),
                                           choice: { _, main in .init(launcher: "claude", model: nil, effort: nil, permissionMode: nil, main: main) },
                                           onPage: { [unowned self] in self.onPage })
            call.limit = limit
            return call
        }

        var posts: [[String: Any]] {
            hub.sent("POST", StarterCallTests.conversations).map {
                (try? JSONSerialization.jsonObject(with: $0.body ?? Data()) as? [String: Any]) ?? [:]
            }
        }

        var key: SessionKey { SessionKey(group: group, machineID: "m1", sessionID: "new-call-1") }

        func waitUntil(_ condition: () -> Bool) async throws {
            let deadline = ContinuousClock.now.advanced(by: .seconds(5))
            while !condition(), ContinuousClock.now < deadline { try? await Task.sleep(for: .milliseconds(5)) }
            try #require(condition())
        }

        func done() { VoiceSupport.shared.forget(group: group) }
    }

    // MARK: The phone icon

    /// The composer's rule: a call only from a page that passes one (Persona's new conversation), with nothing holding
    /// the page, no setup gate (Send would go to what is missing first), and a hub that takes a call.
    @Test func theIconsRule() {
        #expect(StarterComposer.offersCall(call: true, disabled: false, gated: false, hubTakesCall: true))
        #expect(!StarterComposer.offersCall(call: false, disabled: false, gated: false, hubTakesCall: true), "Health's, a space's")
        #expect(!StarterComposer.offersCall(call: true, disabled: true, gated: false, hubTakesCall: true), "a start under way, an offline assistant")
        #expect(!StarterComposer.offersCall(call: true, disabled: false, gated: true, hubTakesCall: true), "the setup gate")
        #expect(!StarterComposer.offersCall(call: true, disabled: false, gated: false, hubTakesCall: false), "no usable voice extension")
    }

    /// The hub's side: the icon only where the voice extension runs, speaks protocol 2 and is set up, and the device may
    /// call. A page with no conversation that opens none still offers no call.
    @Test func theIconShowsWhereTheHubTakesACall() async throws {
        let cases: [(String, String?, Bool, String)] = [
            (Self.voiceRunning, Self.protocol2, true, "usable"),
            (Self.noVoice, nil, false, "no voice extension"),
            (Self.voiceWaiting, nil, false, "not set up"),
            (Self.voiceRunning, #"{"protocol":1}"#, false, "protocol 1"),
        ]
        for (extensions, info, offered, why) in cases {
            let page = try Page(extensions: extensions, info: info)
            await VoiceSupport.shared.refresh(group: page.group, api: page.api, platform: .phone)
            #expect(ConversationVoiceState.shared.offersStarterCall(group: page.group) == offered, "\(why)")
            #expect(VoiceSupport.shared.availability(for: nil, group: page.group) == .noConversation, "without `opens` (\(why))")
            page.done()
        }
        let limited = try Page(start: nil)
        limited.hub.on("GET", "/api/v1/extensions/voice/info") { _ in throw APIError(status: 403, message: "forbidden") }
        await VoiceSupport.shared.refresh(group: limited.group, api: limited.api, platform: .phone)
        #expect(!ConversationVoiceState.shared.offersStarterCall(group: limited.group), "a device that may only answer")
        limited.done()
    }

    /// The new conversation's composer as drawn: the phone icon with a call from the page and a hub that takes one;
    /// none without a call (Health's, a space's), with a start under way, or behind the setup gate.
    @Test func theComposerDrawsTheIconOnlyWhereItShould() async throws {
        let page = try Page()
        defer { page.done() }
        await VoiceSupport.shared.refresh(group: page.group, api: page.api, platform: .phone)
        try #require(page.model.voice != nil, "the voice module is on in the test host")
        let gate = SendGate(title: "Finish setting up", action: {})
        let cases: [(StarterCall?, Bool, SendGate?, Bool, String)] = [
            (page.starter(), false, nil, true, "Persona's new conversation"),
            (nil, false, nil, false, "no call: Health's or a space's starter"),
            (page.starter(), true, nil, false, "a start under way"),
            (page.starter(), false, gate, false, "the setup gate"),
        ]
        for (call, disabled, sendGate, shows, why) in cases {
            let composer = StarterComposer(disabled: disabled,
                                           shell: .init(launcher: .constant(nil), launcherModel: .constant(nil), mode: .constant(""), effort: .constant("")),
                                           gate: sendGate, call: call, send: { _, _ in })
            let found = try await drawn(composer, model: page.model, id: "shell-composer-voice")
            #expect(found == shows, "\(why)")
        }
    }

    // MARK: The page's start

    /// The call-first start Persona's page makes: an empty first message and no images, the page's picks, `main` on the
    /// main page before there is a main conversation; the conversation listed at once and the assistant read again.
    @Test func theCallsStartOpensAndListsTheConversation() async throws {
        let page = try Page()
        defer { page.done() }
        let key = try await StarterCall.openPersona(api: page.api, model: page.model,
                                                    choice: { .init(launcher: "claude", model: nil, effort: nil, permissionMode: nil, main: $0) })
        #expect(key == page.key)
        let sent = try #require(page.posts.last)
        #expect(sent["prompt"] as? String == "" && sent["images"] == nil)
        #expect(sent["main"] as? Bool == true, "no main conversation yet")
        #expect(sent["launcher"] as? String == "claude")
        #expect(page.model.session(key) != nil, "listed at once")
        try await page.waitUntil { !page.hub.sent("GET", "/api/v1/assistant").isEmpty }
        #expect(!page.model.assistantStarts.busy(page.group))

        let beside = try Page(main: true)
        defer { beside.done() }
        _ = try await StarterCall.openPersona(api: beside.api, model: beside.model,
                                              choice: { .init(launcher: nil, model: nil, effort: nil, permissionMode: nil, main: $0) })
        #expect(beside.posts.last?["main"] == nil, "a new conversation beside the main one")
    }

    /// A coded refusal leaves the page's failure card, as a typed start's does; the error goes on to the call.
    @Test func aRefusedStartShowsThePagesCard() async throws {
        let refusal = APIError(status: 409, message: "No computer to run it on", fields: ["code": "no_machine"])
        let page = try Page(start: { _ in throw refusal })
        defer { page.done() }
        await #expect(throws: APIError.self) {
            _ = try await StarterCall.openPersona(api: page.api, model: page.model,
                                                  choice: { .init(launcher: nil, model: nil, effort: nil, permissionMode: nil, main: $0) })
        }
        #expect(page.model.readiness.failure?.code == "no_machine")
        #expect(!page.model.assistantStarts.busy(page.group))
    }

    /// The page moves to the conversation only while it still shows its new conversation on that assistant's page.
    @Test func thePageMovesOnlyIfItStillShowsTheStarter() throws {
        let page = try Page()
        defer { page.done() }
        #expect(StarterCall.showPersona(page.key, api: page.api, model: page.model, onPage: { true }))
        #expect(page.model.assistantCurrent == page.key)
        page.model.assistantCurrent = nil
        #expect(!StarterCall.showPersona(page.key, api: page.api, model: page.model, onPage: { false }), "pushed page, a typed start")
        #expect(page.model.assistantCurrent == nil)
        let other = SessionKey(group: page.group, machineID: "m1", sessionID: "another")
        page.model.assistantCurrent = other
        #expect(!StarterCall.showPersona(page.key, api: page.api, model: page.model, onPage: { true }), "another conversation open")
        #expect(page.model.assistantCurrent == other)
    }

    // MARK: One start at a time (review B1)

    /// While a call's start is under way, a typed first message (the composer, a suggestion, Resend: all through the
    /// page's start) and a second call are refused, also after the call was hung up: exactly one `main: true` start
    /// reaches the hub, and the page's start is free once that request settles.
    @Test func aCallsStartHoldsThePageUntilItSettles() async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let gate = page.gate
        let first = Task { try await StarterCall.openPersona(api: page.api, model: page.model, choice: {
            .init(launcher: nil, model: nil, effort: nil, permissionMode: nil, main: $0)
        }, keepTrying: { gate.live }) }
        try await page.waitUntil { page.gate.arrived == 1 }
        #expect(page.model.assistantStarts.busy(page.group))
        #expect(page.model.assistantStarts.inFlight[page.group]?.kind == .call)

        // The page's typed start (the composer, a suggestion) and Resend, through the start the page sends with.
        #expect(!page.model.assistantStarts.mayStart(space: nil, group: page.group), "the page's start() returns at once")
        let choice = FailedStart.Choice(launcher: nil, model: nil, effort: nil, permissionMode: nil, main: true)
        await #expect(throws: StarterCall.Refusal.startInFlight) {
            _ = try await page.model.assistantStarts.typed(api: page.api, receipts: true, text: "Hello", images: [], choice: choice,
                                                          space: nil, op: UUID())
        }
        let failed = UUID() // Resend sends the failed message's own op id and picks again
        await #expect(throws: StarterCall.Refusal.startInFlight) {
            _ = try await page.model.assistantStarts.typed(api: page.api, receipts: true, text: "Earlier", images: [], choice: choice,
                                                          space: nil, op: failed)
        }
        #expect(page.model.assistantStarts.mayStart(space: "health", group: page.group), "Health's start never waits")
        await #expect(throws: StarterCall.Refusal.startInFlight) {
            _ = try await StarterCall.openPersona(api: page.api, model: page.model,
                                                  choice: { .init(launcher: nil, model: nil, effort: nil, permissionMode: nil, main: $0) })
        }
        gate.live = false // hung up: the request already on its way still holds the page
        #expect(page.model.assistantStarts.busy(page.group))
        page.gate.open = true
        _ = try await first.value
        #expect(!page.model.assistantStarts.busy(page.group))
        #expect(page.posts.count == 1 && page.posts.first?["main"] as? Bool == true, "one main start")
        #expect(page.model.assistantStarts.mayStart(space: nil, group: page.group))
    }

    /// The Inbox's hand-off to the main conversation before there is one takes the page's start too.
    @Test func aTypedStartHoldsAndSendsItsMessage() async throws {
        let page = try Page()
        defer { page.done() }
        let s = try await page.model.assistantStarts.typed(api: page.api, receipts: false, text: "Plan my trip", images: [],
                                                           choice: .init(launcher: "claude", model: nil, effort: nil, permissionMode: nil, main: true),
                                                           space: nil, op: UUID())
        #expect(s.key == page.key)
        #expect(page.posts.last?["prompt"] as? String == "Plan my trip" && page.posts.last?["main"] as? Bool == true)
        #expect(!page.model.assistantStarts.busy(page.group))
        #expect(StarterCall.Refusal.startInFlight.errorDescription == String(localized: "A conversation is already starting here. Try again in a moment."))
    }

    /// The reverse: a typed start under way refuses a call's start.
    @Test func aTypedStartRefusesACall() async throws {
        let page = try Page()
        defer { page.done() }
        #expect(page.model.assistantStarts.begin(UUID(), kind: .typed, group: page.group))
        await #expect(throws: StarterCall.Refusal.startInFlight) {
            _ = try await StarterCall.openPersona(api: page.api, model: page.model,
                                                  choice: { .init(launcher: nil, model: nil, effort: nil, permissionMode: nil, main: $0) })
        }
        #expect(page.posts.isEmpty)
        #expect(StarterCall.note(StarterCall.Refusal.startInFlight) == .startInFlight)
    }

    // MARK: Hang-up and the time limit (review S2, S4)

    /// A hung-up call's start tries no more through a gap (the durable start would otherwise go on for a minute).
    @Test func aHangUpStopsTheRetries() async throws {
        let page = try Page(start: { _ in throw URLError(.notConnectedToInternet) })
        defer { page.done() }
        let gate = page.gate
        let began = ContinuousClock.now
        await #expect(throws: URLError.self) {
            _ = try await StarterCall.start(api: page.api, choice: .init(launcher: nil, model: nil, effort: nil, permissionMode: nil, main: true),
                                            receipts: true, keepTrying: {
                defer { gate.live = false } // the call ends after the first try
                return gate.live
            })
        }
        #expect(page.posts.count == 1, "no try after the hang-up")
        #expect(ContinuousClock.now - began < .seconds(5))
    }

    /// Past the call's limit the opening is given up (its request cancelled) with "didn't respond in time".
    @Test func theOpeningHasATimeLimit() async throws {
        let clock = FakeVoiceClock()
        let gate = Gate()
        let opening = Task {
            try await StarterCall.bounded(.seconds(120), clock: clock) {
                while !gate.open { try await Task.sleep(for: .milliseconds(5)) }
                return SessionKey(group: "g", machineID: "m", sessionID: "s")
            }
        }
        let deadline = ContinuousClock.now.advanced(by: .seconds(5))
        while clock.sleeping < 1, ContinuousClock.now < deadline { await Task.yield() }
        clock.advance(120)
        await #expect(throws: StarterCall.Refusal.timedOut) { _ = try await opening.value }
        #expect(StarterCall.note(StarterCall.Refusal.timedOut).message == String(localized: "The computer that runs the assistant didn't respond in time"))
    }

    // MARK: The iPhone: a system call that opens its conversation

    /// Places a call from `page`'s new conversation, the microphone allowed unless `microphone` says no.
    private func place(_ page: Page, rig: CallRig, starter: StarterCall? = nil, microphone: Bool = true) async {
        await rig.calls.call(nil, group: page.group, origin: .app, opening: starter ?? page.starter(), model: page.model,
                             routeTimeout: .seconds(5), micPermission: { microphone })
    }

    /// "Calling…" with "Opening the conversation…" under the name before the conversation opens, "Still opening the
    /// conversation…" after a while; then the conversation is opened through the page's start (`main` on the main
    /// page), the page moves to it, the call is placed to it, and the call shows the assistant's name alone.
    @Test func theIPhonesCallOpensItsConversationAndCallsIt() async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = CallRig()
        let placing = Task { await place(page, rig: rig) }
        try await page.waitUntil { page.gate.arrived == 1 }
        let call = try #require(rig.calls.ownerCall)
        #expect(rig.calls.presented && call.phase.isLive, "Calling… before the conversation opened")
        #expect(call.conversation?.detail == String(localized: "Opening the conversation…"))
        await rig.voice.advance(8, sleepers: 2)
        #expect(call.conversation?.detail == String(localized: "Still opening the conversation…"))
        page.gate.open = true
        await placing.value

        #expect(page.posts.count == 1 && page.posts.first?["main"] as? Bool == true && page.posts.first?["prompt"] as? String == "")
        #expect(page.model.assistantCurrent == page.key, "the page moved to it")
        #expect((call.engine as? OwnerCallEngine)?.key == page.key, "the call is the opened conversation's")
        #expect(call.conversation == nil, "the assistant's look and name, not the name twice")
        #expect(rig.system.starts.count == 1 && rig.calls.refusal == nil)
    }

    /// Nothing is opened for a call that cannot be placed: no voice extension, one not set up, the microphone refused.
    @Test(arguments: [StarterCallTests.noVoice, StarterCallTests.voiceWaiting])
    func theIPhoneOpensNothingWhenTheHubTakesNoCall(extensions: String) async throws {
        let page = try Page(extensions: extensions, info: nil)
        defer { page.done() }
        let rig = CallRig()
        await place(page, rig: rig)
        #expect(page.posts.isEmpty && rig.system.starts.isEmpty)
        #expect(rig.calls.refusal == VoiceSupport.shared.unavailableNote(VoiceSupport.shared.extensionAvailability(group: page.group), group: page.group))
    }

    @Test func theIPhoneOpensNothingWithoutTheMicrophone() async throws {
        let page = try Page()
        defer { page.done() }
        let rig = CallRig()
        await place(page, rig: rig, microphone: false)
        #expect(page.posts.isEmpty && rig.calls.refusal == PersonaCalls.microphoneNote)
    }

    /// A refused start ends the call with "Couldn't open the conversation" and the hub's words, and leaves the card.
    @Test func theIPhonesFailedStartEndsWithItsWords() async throws {
        let refusal = APIError(status: 409, message: "No computer to run it on", fields: ["code": "no_machine"])
        let page = try Page(start: { _ in throw refusal })
        defer { page.done() }
        let rig = CallRig()
        await place(page, rig: rig)
        #expect(rig.calls.ownerCall?.phase == .ended(.failed) && rig.system.starts.isEmpty)
        #expect(rig.calls.refusal == .notOpened(refusal.shown))
        #expect(page.model.readiness.failure?.code == "no_machine")
        #expect(page.model.assistantCurrent == nil)
    }

    /// Past the limit the call ends with why; the page's start is free once the given-up request settled.
    @Test func theIPhonesCallEndsAtTheTimeLimit() async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = CallRig()
        let placing = Task { await place(page, rig: rig) }
        try await page.waitUntil { page.gate.arrived == 1 }
        await rig.voice.advance(120, sleepers: 2)
        await placing.value
        #expect(rig.calls.refusal == StarterCall.note(StarterCall.Refusal.timedOut) && rig.system.starts.isEmpty)
        try await page.waitUntil { !page.model.assistantStarts.busy(page.group) }
        #expect(page.model.assistantCurrent == nil)
    }

    /// Hung up while the conversation opens: no further try, the page stays, nothing is called, and nothing else
    /// starts on the page until the request on its way settles.
    @Test func theIPhonesHangUpWhileItOpensCallsNothing() async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = CallRig()
        let placing = Task { await place(page, rig: rig) }
        try await page.waitUntil { page.gate.arrived == 1 }
        rig.calls.hangUp()
        #expect(page.model.assistantStarts.busy(page.group), "the typed start, a second call: refused meanwhile")
        page.gate.open = true
        await placing.value
        #expect(page.posts.count == 1 && rig.system.starts.isEmpty && rig.calls.refusal == nil)
        #expect(page.model.assistantCurrent == nil, "the page stays")
        #expect(!page.model.assistantStarts.busy(page.group))
    }

    // MARK: The iPad: "Calling…" in the composer's place, then the voice chat in the app

    /// The iPad's flow on its real checks and start: the shared probe, the page's start, a `VoiceCalls` voice chat on a
    /// fake socket; the microphone and what is on given by the test.
    private func dialer(_ rig: VoiceRig, calls: VoiceCalls, model: AppModel, microphone: Bool = true,
                        admission: VoiceUnavailableNote? = nil) -> StarterDialer {
        StarterDialer(deps: .live(calls: calls, model: model, microphone: { microphone }, admission: { admission },
                                  clock: rig.clock) { _ in rig.deps })
    }

    /// "Calling…" at once, "Still opening the conversation…" after a while, then the page moves to the conversation and
    /// the voice chat starts there, bound to it; the row goes.
    @Test func theIPadsCallStartsTheVoiceChatInTheOpenedConversation() async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = VoiceRig()
        let calls = VoiceCalls()
        let dialer = dialer(rig, calls: calls, model: page.model)
        let starter = page.starter()
        let dialing = Task { await dialer.call(starter) }
        try await page.waitUntil { page.gate.arrived == 1 }
        #expect(dialer.dialing[starter.page] == .opening)
        await rig.advance(8, sleepers: 2)
        #expect(dialer.dialing[starter.page] == .slow)
        page.gate.open = true
        await dialing.value
        #expect(dialer.dialing[starter.page] == nil && dialer.notes[starter.page] == nil)
        #expect(page.model.assistantCurrent == page.key)
        await rig.waitUntil { rig.socket != nil }
        #expect(rig.socket?.start?["target"] as? [String: String] == ["machine_id": "m1", "session_id": "new-call-1"])
        calls.current?.end(.user)
    }

    /// The page left while the conversation opened (another conversation picked): no voice chat starts where nobody
    /// looks; the conversation the hub opened stays listed.
    @Test func theIPadStartsNothingIfThePageWasLeft() async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = VoiceRig()
        let calls = VoiceCalls()
        let dialer = dialer(rig, calls: calls, model: page.model)
        let starter = page.starter()
        let dialing = Task { await dialer.call(starter) }
        try await page.waitUntil { page.gate.arrived == 1 }
        let other = SessionKey(group: page.group, machineID: "m1", sessionID: "another")
        page.model.assistantCurrent = other
        page.gate.open = true
        await dialing.value
        #expect(page.model.assistantCurrent == other && calls.current == nil && rig.sockets.isEmpty)
        #expect(dialer.dialing[starter.page] == nil)
        #expect(page.model.session(page.key) != nil, "the opened conversation is listed")
    }

    /// Hang Up, or the page no longer showing its new conversation (`leaveStarter`): the row goes at once and nothing
    /// is called; the page's start stays held until the request on its way settles.
    @Test func theIPadsHangUpOrLeavingCallsNothing() async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = VoiceRig()
        let calls = VoiceCalls()
        let dialer = dialer(rig, calls: calls, model: page.model)
        let starter = page.starter()
        let dialing = Task { await dialer.call(starter) }
        try await page.waitUntil { page.gate.arrived == 1 }
        dialer.cancel(page: starter.page)
        #expect(dialer.dialing[starter.page] == nil)
        #expect(page.model.assistantStarts.busy(page.group))
        page.gate.open = true
        await dialing.value
        #expect(page.model.assistantCurrent == nil && calls.current == nil && rig.sockets.isEmpty)
        #expect(!page.model.assistantStarts.busy(page.group))
    }

    /// Asked before anything is opened (review S1): the hub's side, the microphone, and what is on.
    @Test func theIPadOpensNothingItCannotCallIn() async throws {
        let noVoice = try Page(extensions: Self.noVoice, info: nil)
        let rig = VoiceRig()
        let calls = VoiceCalls()
        var starter = noVoice.starter()
        await dialer(rig, calls: calls, model: noVoice.model).call(starter)
        #expect(noVoice.posts.isEmpty)
        noVoice.done()

        let micOff = try Page()
        let refusedMic = dialer(rig, calls: calls, model: micOff.model, microphone: false)
        starter = micOff.starter()
        await refusedMic.call(starter)
        #expect(micOff.posts.isEmpty && refusedMic.notes[starter.page] == .microphoneNeeded)
        micOff.done()

        let busy = try Page()
        let onCall = dialer(rig, calls: calls, model: busy.model, admission: .liveCallFirst("Persona"))
        starter = busy.starter()
        await onCall.call(starter)
        #expect(busy.posts.isEmpty && onCall.notes[starter.page] == .liveCallFirst("Persona"))
        busy.done()
        #expect(calls.current == nil && rig.sockets.isEmpty)
    }

    /// A failed or timed-out start ends the row with why; the page stays.
    @Test func theIPadsFailedStartSaysWhy() async throws {
        let refusal = APIError(status: 502, message: "The assistant didn't answer")
        let page = try Page(start: { _ in throw refusal })
        defer { page.done() }
        let rig = VoiceRig()
        let dialer = dialer(rig, calls: VoiceCalls(), model: page.model)
        let starter = page.starter()
        await dialer.call(starter)
        #expect(dialer.notes[starter.page] == .notOpened(refusal.shown) && dialer.dialing[starter.page] == nil)
        #expect(page.model.assistantCurrent == nil)
    }

    // MARK: The page while a start holds it (review r2: S1, S2, S3)

    /// What a send from the new conversation's composer does: nothing while the page is held, so dictation's ↑ and the
    /// + panel's Send keep the draft instead of clearing it for a start that never goes.
    @Test func aSendWhileThePageIsHeldKeepsTheDraft() {
        #expect(StarterComposer.submitting(disabled: true, clearCommand: false, gated: false, busy: false, empty: false) == .wait)
        #expect(StarterComposer.submitting(disabled: true, clearCommand: true, gated: true, busy: false, empty: false) == .wait)
        #expect(StarterComposer.submitting(disabled: false, clearCommand: true, gated: false, busy: false, empty: false) == .clearCommand)
        #expect(StarterComposer.submitting(disabled: false, clearCommand: false, gated: true, busy: false, empty: false) == .gate)
        #expect(StarterComposer.submitting(disabled: false, clearCommand: false, gated: false, busy: true, empty: false) == .nothing)
        #expect(StarterComposer.submitting(disabled: false, clearCommand: false, gated: false, busy: false, empty: true) == .nothing)
        #expect(StarterComposer.submitting(disabled: false, clearCommand: false, gated: false, busy: false, empty: false) == .send)
        #expect(!DictationSend.sends(paused: true, gated: false, text: "Hi", attachments: false),
                "dictation's ↑ keeps the words while the page is held")
        #expect(DictationSend.sends(paused: false, gated: false, text: "Hi", attachments: false))
        #expect(!DictationSend.sends(paused: false, gated: true, text: "Hi", attachments: false))
    }

    /// The bar's own ↑ after dictation, as the new conversation's composer builds it: held, it sends nothing and the words
    /// stay in the draft; let go, it sends them.
    @Test func dictationsSendOnTheBarWaitsWhileThePageIsHeld() {
        var sent = 0
        func bar(paused: Bool) -> ShellComposerBar<EmptyView, NoModes, EmptyView> {
            ShellComposerBar(placeholder: "", text: .constant("Hi"), selection: .constant(nil),
                             focused: .constant(false), canSend: true, sendPaused: paused,
                             send: { sent += 1 }, attach: { EmptyView() }, modes: { NoModes() }, top: { EmptyView() })
        }
        #expect(!bar(paused: true).sendDictated() && sent == 0, "held: nothing goes, the words stay")
        #expect(bar(paused: false).sendDictated() && sent == 1)
    }

    private struct NoModes: View, Equatable {
        var body: some View { EmptyView() }
    }

    /// The iPhone's new conversation as drawn while a call's start holds the page: "Opening the conversation…" over the
    /// composer, no phone icon, the suggestions disabled; and as drawn once it settles.
    @Test func theIPhonesPageWaitsAndSaysWhy() async throws {
        let page = try Page()
        defer { page.done() }
        await VoiceSupport.shared.refresh(group: page.group, api: page.api, platform: .phone)
        let home = ShellHome(pending: nil, error: nil, launcher: .constant(nil), launcherModel: .constant(nil), mode: .constant(""),
                             effort: .constant(""), openInbox: { _ in }, call: page.starter()) { _, _ in }
        try await checkHeldPage(home, page: page)
    }

    /// When the page says "Opening the conversation…": only while a start holds it with no first message standing in.
    /// Not under the iPad's "Calling…" row, which says it already: `StarterCallUITests` checks that on the real dial.
    @Test func theOpeningLinesRule() {
        #expect(StarterOpeningLine.shows(starting: true, pending: false, call: nil, voice: nil))
        #expect(!StarterOpeningLine.shows(starting: false, pending: false, call: nil, voice: nil))
        #expect(!StarterOpeningLine.shows(starting: true, pending: true, call: nil, voice: nil), "the first message shows instead")
    }

    /// The iPad's new conversation, the same.
    @Test func theIPadsPageWaitsAndSaysWhy() async throws {
        let page = try Page()
        defer { page.done() }
        await VoiceSupport.shared.refresh(group: page.group, api: page.api, platform: .phone)
        let home = AssistantHome(pending: nil, error: nil, launcher: .constant(nil), launcherModel: .constant(nil), mode: .constant(""),
                                 effort: .constant(""), call: page.starter()) { _, _ in }
        try await checkHeldPage(home, page: page)
    }

    private func checkHeldPage(_ home: some View, page: Page) async throws {
        let op = UUID()
        #expect(page.model.assistantStarts.begin(op, kind: .call, group: page.group))
        let window = try host(home, model: page.model, size: CGSize(width: 390, height: 844))
        defer { window.isHidden = true }
        try await settle(window, until: { $0.contains { $0.id == "starter-opening" } })
        var shown = elements(window)
        #expect(shown.contains { $0.id == "starter-opening" }, "the line says why the page waits")
        #expect(!shown.contains { $0.id == "shell-composer-voice" }, "no phone icon while a start holds the page")
        let cards = shown.filter { $0.label.contains(String(localized: "Today's Schedule")) }
        #expect(!cards.isEmpty && cards.allSatisfy { $0.traits.contains(.notEnabled) }, "the suggestions wait")

        page.model.assistantStarts.settle(op, group: page.group)
        try await settle(window, until: { $0.contains { $0.id == "shell-composer-voice" } })
        shown = elements(window)
        #expect(!shown.contains { $0.id == "starter-opening" })
        #expect(shown.contains { $0.id == "shell-composer-voice" })
        let free = shown.filter { $0.label.contains(String(localized: "Today's Schedule")) }
        #expect(!free.isEmpty && free.allSatisfy { !$0.traits.contains(.notEnabled) })
    }

    /// A failed first message's Resend does nothing while a start holds the page, and goes once it settles.
    @Test func resendWaitsWhileThePageIsHeld() async throws {
        let page = try Page()
        defer { page.done() }
        let message = FailedStart.Message(text: "Earlier", images: [], space: nil, op: UUID(), mayHaveStarted: false, reason: "No network",
                                          refusal: nil, at: .now, manager: nil,
                                          choice: .init(launcher: nil, model: nil, effort: nil, permissionMode: nil, main: true))
        let pending = PendingStart(text: message.text, imageCount: 0, failed: message)
        final class Count { var resends = 0 }
        let count = Count()
        for (resendable, expected) in [(false, 0), (true, 1)] {
            let view = FirstMessagePending(pending: pending, name: "Persona", shell: true, resendable: resendable, resend: { count.resends += 1 })
            let window = try host(view, model: page.model, size: CGSize(width: 390, height: 400))
            defer { window.isHidden = true }
            let resend = String(localized: "Resend")
            try await settle(window, until: { $0.contains { ($0.object.accessibilityCustomActions ?? []).contains { $0.name == resend } } })
            let action = try #require(elements(window).lazy.compactMap { ($0.object.accessibilityCustomActions ?? []).first { $0.name == resend } }.first)
            _ = action.actionHandler?(action)
            #expect(count.resends == expected, "resendable \(resendable)")
            count.resends = 0
        }
    }

    // MARK: The iPad's dial and where the page is (review r2: B2)

    /// The starter out of sight while its call is on its way: another tab picked (its tab no longer active), or the
    /// page taken out of its window's view tree (as the Sidebar layout swaps the page beside the sidebar). Once the
    /// dialer's grace has passed the dial is given up, and no voice chat starts where nobody looks. A window closing or
    /// the app leaving goes through the background: `theIPadsDialAndTheWindowsPhase`.
    @Test(arguments: [false, true])
    func theIPadsDialEndsWhenThePageGoesOutOfSight(removed: Bool) async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = VoiceRig()
        let calls = VoiceCalls()
        let dialer = dialer(rig, calls: calls, model: page.model)
        let starter = page.starter()
        let front = Front()
        let support = FrontHost(front: front, content: VoiceStarterSupport(group: page.group, page: starter.page, active: true, dialer: dialer))
        let window = try host(support, model: page.model, size: CGSize(width: 390, height: 200))
        defer { window.isHidden = true }
        try await page.waitUntil { front.appeared }
        let dialing = Task { await dialer.call(starter) }
        try await page.waitUntil { page.gate.arrived == 1 }
        #expect(dialer.dialing[starter.page] == .opening)
        if removed {
            window.rootViewController = UIViewController() // out of the window
        } else {
            front.active = false // another tab picked
        }
        // The grace on the dialer's clock: the slow line's and the limit's sleeps, and now the grace's.
        await rig.advance(1, sleepers: 3)
        try await page.waitUntil { dialer.dialing[starter.page] == nil }
        page.gate.open = true
        await dialing.value
        #expect(calls.current == nil && rig.sockets.isEmpty, "no voice chat where nobody looks")
        #expect(page.model.assistantCurrent == nil)
    }

    /// What happens to the window mid-dial, the page's support view in place throughout.
    enum Mid: String, CaseIterable, Sendable {
        /// Nothing: the call connects.
        case nothing
        /// The scene inactive for a while, as the first call's microphone prompt makes it: the call goes on and connects.
        case inactive
        /// The scene in the background, as when the app leaves or (on the iPad) a window closes: given up at once.
        case background
    }

    /// The page's window while it calls (review r3, 1). In the background the dial is given up at once and no voice
    /// chat starts; inactive (the microphone prompt) or untouched, the call connects in the opened conversation.
    @Test(arguments: Mid.allCases)
    func theIPadsDialAndTheWindowsPhase(_ mid: Mid) async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = VoiceRig()
        let calls = VoiceCalls()
        let dialer = dialer(rig, calls: calls, model: page.model)
        let starter = page.starter()
        let front = Front()
        let support = FrontHost(front: front, content: VoiceStarterSupport(group: page.group, page: starter.page, active: true, dialer: dialer))
        let window = try host(support, model: page.model, size: CGSize(width: 390, height: 200))
        defer { window.isHidden = true }
        try await page.waitUntil { front.appeared }
        let dialing = Task { await dialer.call(starter) }
        try await page.waitUntil { page.gate.arrived == 1 }
        switch mid {
        case .nothing:
            break
        case .inactive:
            front.phase = .inactive
            try await Task.sleep(for: .milliseconds(300))
            #expect(dialer.dialing[starter.page] == .opening, "the prompt does not end the call")
            front.phase = .active
        case .background:
            front.phase = .background
            try await page.waitUntil { dialer.dialing[starter.page] == nil }
        }
        page.gate.open = true
        await dialing.value
        if mid == .background {
            #expect(calls.current == nil && rig.sockets.isEmpty, "no voice chat from a window in the background")
            #expect(page.model.assistantCurrent == nil)
        } else {
            #expect(page.model.assistantCurrent == page.key)
            await rig.waitUntil { rig.socket != nil }
            #expect(rig.socket?.start?["target"] as? [String: String] == ["machine_id": "m1", "session_id": "new-call-1"])
            calls.current?.end(.user)
        }
    }

    /// The composer rebuilt mid-dial for a new width (Stage Manager or Split View crossing compact and regular, the
    /// split becoming the drawer): the page's support view out and back in at once, for the same page, and the call
    /// goes on and connects (review r3, 2). Out without coming back: given up once the grace has passed, and the
    /// conversation that opened meanwhile gets no voice chat.
    @Test(arguments: [true, false])
    func theIPadsDialAndTheComposerRebuilt(comesBack: Bool) async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = VoiceRig()
        let calls = VoiceCalls()
        let dialer = dialer(rig, calls: calls, model: page.model)
        let starter = page.starter()
        let front = Front()
        let support = FrontHost(front: front, content: VoiceStarterSupport(group: page.group, page: starter.page, active: true, dialer: dialer))
        let window = try host(support, model: page.model, size: CGSize(width: 390, height: 200))
        defer { window.isHidden = true }
        try await page.waitUntil { front.appeared }
        let dialing = Task { await dialer.call(starter) }
        try await page.waitUntil { page.gate.arrived == 1 }
        if comesBack {
            front.wide.toggle() // the same page's support view drawn in another place
        } else {
            front.shown = false
        }
        try await page.waitUntil { dialer.timesInSight(starter.page) == (comesBack ? 1 : 0) }
        #expect(dialer.dialing[starter.page] == .opening, "nothing given up before the grace")
        page.gate.open = true // the conversation opens while the page's way is undecided
        if comesBack {
            // Connected with no time passing on the dialer's clock: nothing waits out a grace.
            try await page.waitUntil { page.model.assistantCurrent == page.key }
            await rig.waitUntil { rig.socket != nil }
            #expect(rig.socket?.start?["target"] as? [String: String] == ["machine_id": "m1", "session_id": "new-call-1"])
            calls.current?.end(.user)
        } else {
            try await page.waitUntil { page.model.session(page.key) != nil } // opened: the call waits for the page's way
            await rig.advance(1, sleepers: 2)
        }
        await dialing.value
        #expect(dialer.dialing[starter.page] == nil)
        if !comesBack {
            #expect(calls.current == nil && rig.sockets.isEmpty, "no voice chat where nobody looks")
            #expect(page.model.assistantCurrent == nil)
        }
    }

    /// The dialer's grace on its own clock, driven directly (review r4, 3): a page out of sight and back within the
    /// grace keeps its call and the grace's timer goes, so the call connects with no more time passing; out and not
    /// back, the call is given up once the grace has passed.
    @Test(arguments: [true, false])
    func theDialersGraceOnItsClock(comesBack: Bool) async throws {
        let page = try Page(held: true)
        defer { page.done() }
        let rig = VoiceRig()
        let calls = VoiceCalls()
        let dialer = dialer(rig, calls: calls, model: page.model)
        let starter = page.starter()
        dialer.pageAppeared(starter.page)
        let dialing = Task { await dialer.call(starter) }
        try await page.waitUntil { page.gate.arrived == 1 }
        dialer.pageDisappeared(starter.page)
        await rig.advance(0.5, sleepers: 3) // half the grace: the slow line's, the limit's and the grace's sleeps
        #expect(rig.clock.sleeping == 3, "the grace sleeps on the dialer's clock")
        #expect(dialer.dialing[starter.page] == .opening)
        if comesBack {
            dialer.pageAppeared(starter.page)
            page.gate.open = true
            try await page.waitUntil { page.model.assistantCurrent == page.key }
            await rig.waitUntil { rig.socket != nil }
            #expect(rig.socket?.start?["target"] as? [String: String] == ["machine_id": "m1", "session_id": "new-call-1"])
            calls.current?.end(.user)
        } else {
            await rig.advance(0.5, sleepers: 3) // the grace over
            for _ in 0..<20 { await Task.yield() }
            #expect(dialer.dialing[starter.page] == nil, "given up as the dialer's clock passes the grace")
            page.gate.open = true
        }
        await dialing.value
        #expect(dialer.dialing[starter.page] == nil)
        if !comesBack {
            #expect(calls.current == nil && rig.sockets.isEmpty, "given up: no voice chat")
            #expect(page.model.assistantCurrent == nil)
        }
    }

    /// The Sidebar layout across a width change (review r4, 1): `ChatsView` with the window's `UnifiedSidebar`, whose
    /// page beside the sidebar is `AssistantView` as the split's root (`SplitNavigation`'s `empty`), its new
    /// conversation in sight. The window's width class turned compact, the split becomes one stack and `AssistantView`
    /// is drawn anew there, yet the page in sight is still the window's (`UnifiedSidebar.starterPage`), so a call on
    /// its way finds its page back within the dialer's grace.
    @Test func theSidebarLayoutsPageKeepsItsIdAcrossAWidthChange() async throws {
        let page = try Page()
        defer { page.done() }
        let unified = UnifiedSidebar()
        let dialer = StarterDialer.shared // the app's: the page's support view reports to it
        let controller = UIHostingController(rootView: ChatsView().environment(\.unifiedSidebar, unified).environment(page.model))
        controller.traitOverrides.horizontalSizeClass = .regular
        let window = try host(controller, size: CGSize(width: 1180, height: 820))
        defer { window.isHidden = true }
        try await page.waitUntil { splits(in: controller) > 0 && dialer.timesInSight(unified.starterPage) > 0 }
        controller.traitOverrides.horizontalSizeClass = .compact // Stage Manager or Split View narrowing the window
        try await page.waitUntil { splits(in: controller) == 0 }
        try await page.waitUntil { dialer.timesInSight(unified.starterPage) > 0 }
        try await Task.sleep(for: .milliseconds(300))
        #expect(dialer.timesInSight(unified.starterPage) > 0, "the window's page in sight after the width change")
    }

    /// How many split view controllers `controller` holds (the regular width's split; none once it is one stack).
    private func splits(in controller: UIViewController) -> Int {
        (controller is UISplitViewController ? 1 : 0) + controller.children.reduce(0) { $0 + splits(in: $1) }
    }

    /// A failed first message's Resend on both pages while a start holds them: the page passes the hold to the bubble
    /// (`resendable`), so the action does nothing, and resends once the start settles.
    @Test(arguments: [false, true])
    func theHomesResendWaitsWhileThePageIsHeld(pad: Bool) async throws {
        let page = try Page()
        defer { page.done() }
        let message = FailedStart.Message(text: "Earlier", images: [], space: nil, op: UUID(), mayHaveStarted: false, reason: "No network",
                                          refusal: nil, at: .now, manager: nil,
                                          choice: .init(launcher: nil, model: nil, effort: nil, permissionMode: nil, main: true))
        let pending = PendingStart(text: message.text, imageCount: 0, failed: message)
        final class Count { var resends = 0 }
        let count = Count()
        let held = UUID()
        #expect(page.model.assistantStarts.begin(held, kind: .call, group: page.group))
        let window: UIWindow
        if pad {
            window = try host(AssistantHome(pending: pending, error: "No network", launcher: .constant(nil), launcherModel: .constant(nil),
                                            mode: .constant(""), effort: .constant(""), resend: { count.resends += 1 }) { _, _ in },
                              model: page.model, size: CGSize(width: 390, height: 844))
        } else {
            window = try host(ShellHome(pending: pending, error: "No network", launcher: .constant(nil), launcherModel: .constant(nil),
                                        mode: .constant(""), effort: .constant(""), openInbox: { _ in }, resend: { count.resends += 1 }) { _, _ in },
                              model: page.model, size: CGSize(width: 390, height: 844))
        }
        defer { window.isHidden = true }
        let resend = String(localized: "Resend")
        func resendAction() -> UIAccessibilityCustomAction? {
            elements(window).lazy.compactMap { ($0.object.accessibilityCustomActions ?? []).first { $0.name == resend } }.first
        }
        try await settle(window, until: { $0.contains { ($0.object.accessibilityCustomActions ?? []).contains { $0.name == resend } } })
        let whileHeld = try #require(resendAction())
        _ = whileHeld.actionHandler?(whileHeld)
        #expect(count.resends == 0, "held: Resend waits")
        page.model.assistantStarts.settle(held, group: page.group)
        try await Task.sleep(for: .milliseconds(200))
        let settled = try #require(resendAction())
        _ = settled.actionHandler?(settled)
        #expect(count.resends == 1)
    }

    /// Whether the hosted page's tab is in front (`tabIsActive`), as the shell's tabs set it, its scene's phase, and
    /// where the content is drawn.
    @MainActor @Observable final class Front {
        var active = true
        var appeared = false
        var phase: ScenePhase = .active
        /// One of two places: changing it takes the content out and draws it anew, as the composer is rebuilt when the
        /// window's width crosses compact and regular.
        var wide = true
        /// Drawn at all.
        var shown = true
    }

    private struct FrontHost<Content: View>: View {
        let front: Front
        let content: Content
        var body: some View {
            Group {
                if !front.shown {
                    Color.clear
                } else if front.wide {
                    VStack { content }
                } else {
                    HStack { content }
                }
            }
            .environment(\.tabIsActive, front.active)
            .environment(\.scenePhase, front.phase)
            .onAppear { front.appeared = true }
        }
    }

    /// The rule for the window's phase: given up in the background only.
    @Test func onlyTheBackgroundGivesTheDialUp() {
        #expect(StarterDialer.givesUp(at: .background))
        #expect(!StarterDialer.givesUp(at: .inactive), "the first call's microphone prompt")
        #expect(!StarterDialer.givesUp(at: .active))
    }

    // MARK: Drawing

    /// `view` in a window of `size` with `model`, its elements readable as XCUITest reads them.
    private func host(_ view: some View, model: AppModel, size: CGSize) throws -> UIWindow {
        let handle = try #require(dlopen("/usr/lib/libAccessibility.dylib", RTLD_NOW))
        let set = try #require(dlsym(handle, "_AXSSetAutomationEnabled"))
        typealias Enable = @convention(c) (Int32) -> Void
        unsafeBitCast(set, to: Enable.self)(1)
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.frame = CGRect(origin: CGPoint(x: 0, y: 0), size: size)
        window.rootViewController = UIHostingController(rootView: view.environment(model))
        window.isHidden = false
        window.layoutIfNeeded()
        return window
    }

    /// `controller` in a window of `size`.
    private func host(_ controller: UIViewController, size: CGSize) throws -> UIWindow {
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.frame = CGRect(origin: CGPoint(x: 0, y: 0), size: size)
        window.rootViewController = controller
        window.isHidden = false
        window.layoutIfNeeded()
        return window
    }

    private func elements(_ window: UIWindow) -> [RuntimeCLI.Element] {
        RuntimeCLI.elements(matching: [:]).filter { RuntimeCLI.view(of: $0.object)?.window === window }
    }

    /// Waits (at most 3 s) until the window's elements meet `condition`, then a moment for the page to settle.
    private func settle(_ window: UIWindow, until condition: ([RuntimeCLI.Element]) -> Bool) async throws {
        for _ in 0..<30 where !condition(elements(window)) { try? await Task.sleep(for: .milliseconds(100)) }
        try? await Task.sleep(for: .milliseconds(200))
    }

    /// Whether `view`, drawn in a window with `model`, has an element `id` that XCUITest would find.
    private func drawn(_ view: some View, model: AppModel, id: String) async throws -> Bool {
        let handle = try #require(dlopen("/usr/lib/libAccessibility.dylib", RTLD_NOW))
        let set = try #require(dlsym(handle, "_AXSSetAutomationEnabled"))
        typealias Enable = @convention(c) (Int32) -> Void
        unsafeBitCast(set, to: Enable.self)(1)
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.frame = CGRect(x: 0, y: 100, width: 390, height: 300)
        window.rootViewController = UIHostingController(rootView: view.environment(model))
        window.isHidden = false
        window.layoutIfNeeded()
        defer { window.isHidden = true }
        func found() -> Bool {
            RuntimeCLI.elements(matching: [:]).contains { $0.id == id && RuntimeCLI.view(of: $0.object)?.window === window }
        }
        for _ in 0..<20 where !found() { try? await Task.sleep(for: .milliseconds(100)) }
        return found()
    }
}
