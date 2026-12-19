import Foundation
import PersonaWire
import Testing
@testable import Persona

/// Ending a call before it connects (#28350), at every stage, from every place (the app's Hang Up, the system's End from
/// the Dynamic Island, the Lock Screen or its call screen), and what the system still holds afterwards: nothing of a call
/// that is over may stay on the system's call UI, not even past the app's process.
@MainActor
struct CallPreConnectEndTests {
    // MARK: A call to Persona being placed

    /// Hang Up before the system was asked for the Start (the hub's route, the main conversation, the voice probe, the
    /// microphone prompt, the audio category): it ends at once, and no Start follows.
    @Test func hangUpBeforeTheStartEndsAtOnceAndNoStartFollows() async {
        let rig = CallRig()
        let call = rig.calls.add(kind: .owner(group: rig.voice.key.group), direction: .outgoing)
        rig.attachEngine(call)
        rig.calls.hangUp()
        #expect(call.phase == .ended(.hungUp))
        await rig.settle()
        #expect(rig.system.requests.isEmpty && rig.system.reports.isEmpty, "the system has nothing to hear")
        await rig.calls.place(call, origin: .app)
        #expect(rig.system.starts.isEmpty)
        #expect(rig.calls.ledger.ids.isEmpty && !rig.calls.guardsLive)
    }

    /// Hang Up once the Start was asked for, before the system handed it back: the system is asked to end it. Refused
    /// (it does not list the conversation yet), the call ends here, its late Start is failed, and the system hears the end
    /// once it lists the conversation.
    @Test func hangUpWhileTheStartIsOnItsWay() async {
        let rig = CallRig()
        rig.system.knowsAtOnce = false
        rig.system.refuses = [.end]
        let call = await rig.dial()
        #expect(rig.system.starts == [call.id] && rig.calls.ledger.ids == [call.id])
        rig.calls.hangUp()
        await rig.voice.waitUntil { call.phase.isEnded }
        #expect(call.phase == .ended(.hungUp) && !rig.calls.guardsLive)
        #expect(rig.system.requests == [.end])
        rig.system.act(.start, call.id)
        #expect(rig.system.failed == [.start] && rig.system.fulfilled.isEmpty)
        #expect(call.voice == nil && rig.voice.sockets.isEmpty, "no voice for a call that is over")
        rig.calls.system(changed: call.id, state: .idle)
        #expect(rig.system.ended == [.remoteEnded], "told once it lists the conversation")
        rig.calls.system(changed: call.id, state: .left)
        #expect(rig.calls.ledger.ids.isEmpty, "the system let it go")
    }

    /// Hang Up while the system started the call and the voice is still connecting: through the system, whose End stops
    /// the voice before it is fulfilled, and the system's list lets it go.
    @Test func hangUpWhileConnecting() async {
        let rig = CallRig()
        let call = await rig.dial()
        rig.system.act(.start, call.id)
        await rig.voice.waitUntil { rig.voice.socket != nil }
        let socket = rig.voice.socket!
        #expect(call.phase == .connecting)
        rig.calls.hangUp()
        await rig.settle()
        #expect(rig.system.requests == [.end] && call.phase == .connecting)
        rig.system.act(.end, call.id)
        #expect(call.phase == .ended(.hungUp) && rig.system.fulfilled.last == .end)
        #expect(socket.closed && call.voice?.phase == .ended(.user))
        rig.calls.system(changed: call.id, state: .left)
        #expect(rig.calls.ledger.ids.isEmpty)
    }

    /// The system's End (the Dynamic Island, the Lock Screen, its call screen) while still connecting: the voice stops,
    /// the End is fulfilled.
    @Test func theSystemsEndWhileConnecting() async {
        let rig = CallRig()
        let call = await rig.dial()
        rig.system.act(.start, call.id)
        await rig.voice.waitUntil { rig.voice.socket != nil }
        rig.system.act(.end, call.id)
        #expect(call.phase == .ended(.hungUp) && rig.system.fulfilled == [.start, .end])
        #expect(rig.voice.socket?.closed == true && rig.system.ended.isEmpty)
    }

    /// A hang-up the system never answers still ends the call two seconds later, and the system hears it: the button
    /// always works.
    @Test func aHangUpTheSystemNeverAnswersEndsHere() async {
        let rig = CallRig()
        let call = await rig.dial()
        rig.system.act(.start, call.id)
        await rig.voice.waitUntil { rig.voice.socket != nil }
        await rig.settle()
        let sleeping = rig.voice.clock.sleeping
        rig.calls.hangUp()
        await rig.voice.advance(2, sleepers: sleeping + 1)
        await rig.voice.waitUntil { call.phase.isEnded }
        #expect(call.phase == .ended(.hungUp))
        #expect(rig.system.ended == [.remoteEnded] && rig.voice.socket?.closed == true)
    }

    // MARK: An urgent call ringing

    /// Declined from the system before it is answered, or hung up on its page and the system never answering: it ends.
    @Test func anUrgentCallEndedBeforeItIsAnswered() async throws {
        let declined = CallRig()
        let id = UUID()
        try await declined.calls.ring(id, callID: "call_1", name: "Urgent")
        #expect(declined.calls.ledger.ids == [id])
        declined.system.act(.end, id)
        #expect(declined.calls.call(id)?.phase == .ended(.declined) && declined.system.fulfilled == [.end])
        declined.calls.system(changed: id, state: .left)
        #expect(declined.calls.ledger.ids.isEmpty)

        let unanswered = CallRig()
        let other = UUID()
        try await unanswered.calls.ring(other, callID: "call_2", name: "Urgent")
        unanswered.calls.hangUp(other)
        await unanswered.voice.advance(2)
        await unanswered.voice.waitUntil { unanswered.calls.call(other)?.phase.isEnded == true }
        #expect(unanswered.calls.call(other)?.phase == .ended(.declined) && unanswered.system.ended == [.remoteEnded])

        let refused = CallRig()
        refused.system.ringError = CallSystemStandIn.refused
        await #expect(throws: CallSystemStandIn.self) { try await refused.calls.ring(UUID(), callID: "call_3", name: "Urgent") }
        #expect(refused.calls.ledger.ids.isEmpty, "a ring the system would not show holds nothing")
    }

    // MARK: What the system still holds

    /// A call over in the app whose conversation the system still lists (it listed it only after the call was gone, or
    /// never let it go) is ended once the system had a moment: it hears it ended and an End is asked for.
    @Test func aConversationTheSystemStillHoldsAfterTheCallIsEnded() async {
        let rig = CallRig()
        rig.sweepsAtOnce()
        rig.system.refuses = [.end]
        let call = await rig.dial()
        rig.calls.hangUp()
        await rig.voice.waitUntil { !rig.system.leftoversEnded.isEmpty }
        #expect(rig.system.leftoversEnded.map(\.id) == [call.id])
        #expect(rig.system.leftoversEnded.first?.reason == .remoteEnded, "it was hung up")
        #expect(rig.calls.ledger.ids.isEmpty && rig.system.invalidations == 0, "it let it go")
    }

    /// The system says something of a conversation no call of ours holds any more: it is ended.
    @Test func theSystemSpeakingOfAConversationNoCallHoldsEndsIt() async {
        let rig = CallRig()
        rig.sweepsAtOnce()
        _ = rig.calls.system
        let stray = UUID()
        rig.system.known.insert(stray)
        rig.calls.system(changed: stray, state: .idle)
        await rig.voice.waitUntil { !rig.system.leftoversEnded.isEmpty }
        #expect(rig.system.leftoversEnded.map(\.id) == [stray] && rig.system.leftoversEnded.first?.reason == .failed)

        let tapped = CallRig()
        tapped.sweepsAtOnce()
        _ = tapped.calls.system
        let left = UUID()
        tapped.system.known.insert(left)
        tapped.system.act(.end, left)
        #expect(tapped.system.fulfilled == [.end], "an End from its call UI is acknowledged")
        await tapped.voice.waitUntil { !tapped.system.leftoversEnded.isEmpty }
        #expect(tapped.system.leftoversEnded.map(\.id) == [left])
    }

    /// A conversation the system will not let go (stuck on its call UI) ends with the whole system side, once no call of
    /// ours is on; the next call makes a new one and goes through.
    @Test func aConversationTheSystemWillNotLetGoRetiresItsSideAndTheNextCallWorks() async {
        let rig = CallRig()
        rig.sweepsAtOnce()
        let first = await rig.dial()
        rig.system.stuck = [first.id]
        rig.system.refuses = [.end]
        rig.calls.hangUp()
        await rig.voice.waitUntil { rig.system.invalidations == 1 }
        #expect(rig.system.invalidations == 1 && !rig.calls.systemMade && rig.calls.ledger.ids.isEmpty)

        rig.system.refuses = []
        let second = await rig.dial()
        #expect(rig.calls.systemMade && rig.systemSteps.filter { $0 == "made" }.count == 2, "a new system side")
        #expect(rig.system.starts.last == second.id && second.phase == .dialing)
        rig.system.act(.start, second.id)
        #expect(second.phase == .connecting)
    }

    /// While a call of ours is on, a stuck leftover is ended as far as it can be, but the system side stays.
    @Test func aStuckLeftoverNeverEndsACallThatIsOn() async {
        let rig = CallRig()
        let (call, socket) = await rig.connected()
        rig.sweepsAtOnce()
        let stuck = UUID()
        rig.system.known.insert(stuck)
        rig.system.stuck = [stuck]
        await rig.calls.sweepLeftovers(why: "test")
        #expect(rig.system.leftoversEnded.map(\.id) == [stuck], "only the leftover")
        #expect(rig.system.invalidations == 0 && call.phase.isLive && !socket.closed)
    }

    // MARK: After the app was ended

    /// A conversation an earlier process left (a force-quit, a crash): the next launch, or the app coming to the front,
    /// makes the system side and ends it; a launch with nothing left over makes no manager (#9264).
    @Test func aLeftoverFromAnEarlierProcessIsEndedOnLaunch() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: "call-leftovers-" + UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let left = UUID()
        let earlier = CallLedger(persists: true, folder: folder)
        await earlier.load()
        earlier.insert(left)
        await CacheWrites.drain()

        let system = FakeCallSystem()
        system.known.insert(left)
        var made = 0
        let calls = PersonaCalls(system: { made += 1; return system }, voiceCalls: VoiceCalls(), prepareSystem: {},
                                 ledger: CallLedger(persists: true, folder: folder))
        calls.leftoverWait = { _ in }
        calls.recoverLeftovers()
        let deadline = Date.now.addingTimeInterval(2)
        while system.leftoversEnded.isEmpty, Date.now < deadline { try await Task.sleep(for: .milliseconds(5)) }
        #expect(made == 1 && system.leftoversEnded.map(\.id) == [left] && system.leftoversEnded.first?.reason == .failed)
        #expect(calls.ledger.ids.isEmpty && system.invalidations == 0)
        await CacheWrites.drain()
        let after = CallLedger(persists: true, folder: folder)
        await after.load()
        #expect(after.ids.isEmpty, "nothing left on disk")

        var none = 0
        let empty = FileManager.default.temporaryDirectory.appending(path: "call-leftovers-" + UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: empty) }
        let quiet = PersonaCalls(system: { none += 1; return FakeCallSystem() }, voiceCalls: VoiceCalls(), prepareSystem: {},
                                 ledger: CallLedger(persists: true, folder: empty))
        quiet.recoverLeftovers()
        try await Task.sleep(for: .milliseconds(100))
        #expect(none == 0 && !quiet.systemMade)
    }

    /// One the system will not let go even then (no manager lists it, or it stays listed): the system side is
    /// invalidated, which ends every conversation of the app, and the ledger is cleared.
    @Test func aStuckLeftoverFromAnEarlierProcessInvalidatesTheSystemSide() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: "call-leftovers-" + UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let earlier = CallLedger(persists: true, folder: folder)
        await earlier.load()
        earlier.insert(UUID())
        await CacheWrites.drain()

        let system = FakeCallSystem()
        let calls = PersonaCalls(system: { system }, voiceCalls: VoiceCalls(), prepareSystem: {},
                                 ledger: CallLedger(persists: true, folder: folder))
        calls.leftoverWait = { _ in }
        await calls.sweepLeftovers(why: "test")
        #expect(system.invalidations == 1 && !calls.systemMade && calls.ledger.ids.isEmpty)
    }

    /// The ledger: what is asked of the system before an earlier process's leftovers were read is kept with them, and
    /// what the system let go meanwhile is not read back.
    @Test func theLedgerKeepsWhatAnEarlierProcessLeft() async {
        let folder = FileManager.default.temporaryDirectory.appending(path: "call-leftovers-" + UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let old = UUID(), gone = UUID(), new = UUID()
        let earlier = CallLedger(persists: true, folder: folder)
        await earlier.load()
        earlier.insert(old)
        earlier.insert(gone)
        await CacheWrites.drain()

        let ledger = CallLedger(persists: true, folder: folder)
        ledger.remove(gone)
        ledger.insert(new)
        await ledger.load()
        #expect(ledger.ids == [old, new])
        await CacheWrites.drain()
        let again = CallLedger(persists: true, folder: folder)
        await again.load()
        #expect(again.ids == [old, new])
    }
}
