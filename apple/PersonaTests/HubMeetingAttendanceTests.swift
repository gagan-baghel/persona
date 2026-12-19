import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Persona's Participant / Listener switch on a hub-hosted (Feishu meeting-bot) recording's detail (#28480, the iOS side
/// of #27632): when the switch shows, the optimistic change and its rollback, and changes made elsewhere arriving live.
@MainActor struct HubMeetingAttendanceTests {
    private let id = UUID(uuidString: "6f1c2b9e-0000-4000-8000-000000028480")!

    private func path(_ route: String) -> String { "/api/v1/recordings/\(id.uuidString.lowercased())/\(route)" }

    private func store(_ hub: FakeHub) -> HubMeetingAttendance {
        HubMeetingAttendance(deps: .init(api: { hub.client }))
    }

    private func live(_ attendance: String, canSpeak: Bool?, room: String = "ready", rev: Int = 1) -> String {
        let speak = canSpeak.map { ", \"can_speak\": \($0)" } ?? ""
        return """
        {"room": {"state": "\(room)", "machine_id": "m1", "session_id": "s1"}, "attendance": "\(attendance)"\(speak), "revs": {"room": \(rev)}}
        """
    }

    // MARK: When the switch shows

    @Test func switchShowsOnlyWhileTheMeetingRunsAndTheBotCanSpeak() {
        var s = HubMeetingAttendanceState()
        s.hubRole = .listener
        s.canSpeak = true
        #expect(s.offersSwitch(recordingEnded: false))
        // Ended (or still being transcribed after it ended): the role only.
        #expect(!s.offersSwitch(recordingEnded: true))
        s.roomEnded = true
        #expect(!s.offersSwitch(recordingEnded: false))
        // A bot that can't speak (protocol 1, or the capture went away): the role only.
        s.roomEnded = false
        s.canSpeak = false
        #expect(!s.offersSwitch(recordingEnded: false))
        // Nothing read yet: never offered on the recording's word alone.
        #expect(!HubMeetingAttendanceState().offersSwitch(recordingEnded: false))
    }

    @Test func shownRoleIsTheSwitchThenTheHubThenTheRecording() {
        var s = HubMeetingAttendanceState()
        #expect(s.shown(fallback: .listener) == .listener)
        #expect(s.shown(fallback: nil) == nil)
        s.hubRole = .participant
        #expect(s.shown(fallback: .listener) == .participant)
        s.pending = .listener
        #expect(s.shown(fallback: .participant) == .listener)
    }

    @Test func recordingMetaReadsTheRoleAndWhetherTheMeetingEnded() throws {
        let running = try #require(KBRecordingMeta(.object(["kind": .string("meeting"), "attendance": .string(" Listener ")])))
        #expect(running.attendance == "listener")
        #expect(!running.ended)
        #expect(running.attendance.flatMap(HubMeetingRole.init(wire:)) == .listener)
        let ended = try #require(KBRecordingMeta(.object(["attendance": .string("participant"), "ended_at": .string("2026-12-07T09:40:00Z")])))
        #expect(ended.ended)
        let complete = try #require(KBRecordingMeta(.object(["complete": .bool(true)])))
        #expect(complete.ended)
        #expect(complete.attendance == nil)
        // Off and notes are neither role: no row.
        #expect(HubMeetingRole(wire: "off") == nil)
        #expect(HubMeetingRole(wire: "notes") == nil)
    }

    @Test func liveAnswerDecodesLeniently() throws {
        let a = try #require(HubMeetingAttendanceState.Answer(Data(live("participant", canSpeak: true, rev: 7).utf8)))
        #expect(a == .init(attendance: .participant, canSpeak: true, roomEnded: false, roomRev: 7))
        let older = try #require(HubMeetingAttendanceState.Answer(Data(#"{"attendance": "off"}"#.utf8)))
        #expect(older == .init(attendance: nil, canSpeak: nil, roomEnded: nil, roomRev: nil))
        let ended = try #require(HubMeetingAttendanceState.Answer(Data(live("listener", canSpeak: false, room: "ended").utf8)))
        #expect(ended.roomEnded == true)
        #expect(HubMeetingAttendanceState.Answer(Data("[]".utf8)) == nil)
        // A read without `can_speak` (an older hub) can't switch.
        var s = HubMeetingAttendanceState()
        s.canSpeak = true
        let taken = s.applyRead(older, epoch: 0)
        #expect(taken)
        #expect(!s.canSpeak)
    }

    // MARK: Optimistic change and rollback

    @Test func beginShowsTheChoiceAtOnceAndOnlyOnce() {
        var s = HubMeetingAttendanceState()
        s.hubRole = .listener
        s.canSpeak = true
        s.problem = "earlier"
        let sameRole = s.begin(.listener, from: .listener)
        #expect(!sameRole) // the same role: nothing to do
        let started = s.begin(.participant, from: .listener)
        #expect(started)
        #expect(s.shown(fallback: nil) == .participant)
        #expect(s.busy)
        #expect(s.problem == nil)
        #expect(s.writes == 1)
        let secondSwitch = s.begin(.listener, from: .participant)
        #expect(!secondSwitch) // one switch at a time
        s.failed("no")
        #expect(s.shown(fallback: nil) == .listener) // rolled back
        #expect(s.problem == "no")
        #expect(!s.busy)
    }

    @Test func aReadOvertakenByASwitchIsLeftOut() {
        var s = HubMeetingAttendanceState()
        s.hubRole = .listener
        s.canSpeak = true
        let epoch = s.writes
        let started = s.begin(.participant, from: .listener)
        #expect(started)
        // Still on its way: left out.
        let whilePending = s.applyRead(.init(attendance: .listener, canSpeak: true), epoch: epoch)
        #expect(!whilePending)
        s.succeeded(.init(attendance: .participant, canSpeak: true))
        // Began before the switch: left out, so the older answer never takes the new role back.
        let staleRead = s.applyRead(.init(attendance: .listener, canSpeak: true), epoch: epoch)
        #expect(!staleRead)
        #expect(s.shown(fallback: nil) == .participant)
        let freshRead = s.applyRead(.init(attendance: .participant, canSpeak: true), epoch: s.writes)
        #expect(freshRead)
    }

    @Test func switchSendsThePutAndShowsItBeforeTheHubAnswers() async throws {
        let hub = FakeHub()
        hub.on("GET", path("live"), json: live("listener", canSpeak: true))
        var release: CheckedContinuation<Void, Never>?
        hub.onAsync("PUT", path("attendance")) { _ in
            await withCheckedContinuation { release = $0 }
            return Data(#"{"attendance": "participant", "can_speak": true}"#.utf8)
        }
        let store = store(hub)
        await store.watch(id, by: UUID(), api: hub.client).value
        #expect(store.state(id).hubRole == .listener)
        #expect(store.state(id).offersSwitch(recordingEnded: false))

        let task = try #require(store.set(id, .participant, from: .listener))
        // Shown at once, before the hub answers.
        #expect(store.state(id).shown(fallback: nil) == .participant)
        #expect(store.state(id).busy)
        for _ in 0..<500 where release == nil { try await Task.sleep(for: .milliseconds(5)) }
        let put = try #require(hub.sent("PUT", path("attendance")).first)
        let body = try JSONSerialization.jsonObject(with: try #require(put.body)) as? [String: String]
        #expect(body == ["attendance": "participant"])
        release?.resume()
        await task.value
        #expect(store.state(id).hubRole == .participant)
        #expect(!store.state(id).busy)
        #expect(store.state(id).problem == nil)
    }

    @Test func aRefusedSwitchRollsBackWithTheHubsReason() async throws {
        let hub = FakeHub()
        hub.on("GET", path("live"), json: live("listener", canSpeak: true))
        hub.on("PUT", path("attendance")) { _ in throw APIError(status: 409, message: "The meeting has ended.") }
        let store = store(hub)
        await store.watch(id, by: UUID(), api: hub.client).value

        let task = try #require(store.set(id, .participant, from: .listener))
        await task.value
        let s = store.state(id)
        #expect(s.shown(fallback: nil) == .listener)
        #expect(!s.busy)
        let problem = try #require(s.problem)
        #expect(problem.contains("The meeting has ended."))
        // The next switch clears it.
        hub.on("PUT", path("attendance"), json: #"{"attendance": "participant", "can_speak": true}"#)
        await store.set(id, .participant, from: .listener)?.value
        #expect(store.state(id).problem == nil)
        #expect(store.state(id).hubRole == .participant)
    }

    @Test func aPageThatLeavesDropsTheFailure() async throws {
        let hub = FakeHub()
        hub.on("GET", path("live"), json: live("listener", canSpeak: true))
        hub.on("PUT", path("attendance")) { _ in throw APIError(status: 500, message: "boom") }
        let store = store(hub)
        let owner = UUID()
        await store.watch(id, by: owner, api: hub.client).value
        await store.set(id, .participant, from: .listener)?.value
        #expect(store.state(id).problem != nil)
        store.unwatch(id, by: owner)
        #expect(store.state(id).problem == nil)
    }

    // MARK: Changes made elsewhere

    @Test func meetingLiveRoomBringsASwitchMadeElsewhere() async throws {
        let hub = FakeHub()
        hub.on("GET", path("live"), json: live("listener", canSpeak: true, rev: 3))
        let store = store(hub)
        await store.watch(id, by: UUID(), api: hub.client).value
        #expect(store.state(id).roomRev == 3)

        // The Feishu card switched it: the hub bumps `room` and says so.
        hub.on("GET", path("live"), json: live("participant", canSpeak: true, rev: 4))
        #expect(store.handleLiveEvent(recordingID: id.uuidString.lowercased(), changed: ["topics"], revs: ["topics": 9]) == nil)
        #expect(store.handleLiveEvent(recordingID: id.uuidString, changed: ["room"], revs: ["room": 3]) == nil) // not newer
        await store.handleLiveEvent(recordingID: id.uuidString, changed: ["room"], revs: ["room": 4])?.value
        #expect(store.state(id).hubRole == .participant)
        #expect(hub.sent("GET", path("live")).last?.query["parts"] == "room")

        // The meeting ends: the bot can't speak any more and the switch goes.
        hub.on("GET", path("live"), json: live("participant", canSpeak: false, room: "ended", rev: 5))
        await store.handleLiveEvent(recordingID: id.uuidString, changed: ["room"], revs: ["room": 5])?.value
        #expect(!store.state(id).offersSwitch(recordingEnded: false))
        #expect(store.state(id).shown(fallback: .listener) == .participant)
    }

    @Test func eventsForAnUnwatchedRecordingReadNothing() async {
        let hub = FakeHub()
        hub.on("GET", path("live"), json: live("listener", canSpeak: true))
        let store = store(hub)
        let owner = UUID()
        await store.watch(id, by: owner, api: hub.client).value
        store.unwatch(id, by: owner)
        #expect(store.handleLiveEvent(recordingID: id.uuidString, changed: ["room"], revs: ["room": 9]) == nil)
        #expect(HubMeetingAttendanceState.wantsRead(changed: ["room"], revs: [:], known: 4))
        #expect(HubMeetingAttendanceState.wantsRead(changed: ["room"], revs: ["room": 1], known: nil))
        #expect(!HubMeetingAttendanceState.wantsRead(changed: ["asks"], revs: ["room": 9], known: 1))
    }

    @Test func reconnectAndForegroundReadAgain() async throws {
        let hub = FakeHub()
        hub.on("GET", path("live"), json: live("listener", canSpeak: true, rev: 1))
        let store = store(hub)
        await store.watch(id, by: UUID(), api: hub.client).value
        hub.on("GET", path("live"), json: live("participant", canSpeak: true, rev: 2))
        await store.refresh(id) // what coming back to the front does
        #expect(store.state(id).hubRole == .participant)
        hub.on("GET", path("live"), json: live("listener", canSpeak: false, rev: 3))
        store.reconnected()
        for _ in 0..<500 where store.state(id).canSpeak { try await Task.sleep(for: .milliseconds(5)) }
        #expect(store.state(id).hubRole == .listener)
        #expect(!store.state(id).canSpeak)
    }
}
