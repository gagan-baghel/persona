import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Manual mark as read (#7356): each paired hub's switch reaches the app (its event, its GET answer, the value kept for
/// the next launch) and gates only that hub's sessions; reads, writes and pushes cannot undo a newer value; and the seen
/// outbox keeps which marks were the user's own, so turning the switch on lets go of looks the hub has not recorded and
/// keeps the user's marks and recorded reads.
@MainActor struct ManualReadTests {
    private let machine = MachineRef(group: "", id: "m")
    private let t0 = Date(timeIntervalSince1970: 1_000_000)

    private func key(_ id: String, group: String = "") -> SessionKey {
        SessionKey(group: group, machineID: "m", sessionID: id)
    }

    private func session(_ id: String, state: String, seen: TimeInterval = 0) -> Session {
        let f = ISO8601DateFormatter()
        let json = """
        {"machine_id":"m","session_id":"\(id)","status":"done","state":"\(state)",
         "seen_at":"\(f.string(from: Date(timeIntervalSince1970: seen)))","updated_at":"1970-01-01T00:01:40Z"}
        """
        do { return try JSON.decoder.decode(Session.self, from: Data(json.utf8)) }
        catch { fatalError("bad fixture: \(error)") }
    }

    @Test func theOutboxKeepsWhichMarksWereTheUsers() {
        var o = SeenOutbox()
        o.mark(key("looked"), session("looked", state: "unread"), at: t0)
        o.mark(key("pressed"), session("pressed", state: "unread"), at: t0, manual: true)
        #expect(!o.isManual(key("looked")))
        #expect(o.isManual(key("pressed")))
        // a resend keeps it: the route changes, the mark's owner does not
        o.sent(key("pressed"), .http, at: t0 + 6)
        #expect(o.isManual(key("pressed")))
    }

    @Test func turningTheSwitchOnLetsGoOfUnrecordedLooksOfThatHubOnly() {
        var o = SeenOutbox()
        o.mark(key("looked"), session("looked", state: "unread"), at: t0)
        o.mark(key("pressed"), session("pressed", state: "unread"), at: t0, manual: true)
        o.mark(key("other", group: "b"), session("other", state: "unread"), at: t0)
        #expect(o.dropLooks(group: "") == [key("looked")])
        #expect(Set(o.marks.keys) == [key("pressed"), key("other", group: "b")])
        #expect(o.dropLooks(group: "").isEmpty)
    }

    /// The review's case (#7517): an automatic seen the hub already recorded, then the switch turned on. The look is kept
    /// to settle like any recorded mark, and rows keep the hub's state, so the session does not turn Unread again.
    @Test func aRecordedLookSurvivesTurningTheSwitchOn() {
        var o = SeenOutbox()
        o.mark(key("looked"), session("looked", state: "unread"), at: t0)
        let landed = o.land([machine: [session("looked", state: "idle", seen: 200)]], at: t0 + 1)
        #expect(o.marks[key("looked")]?.recordedAt != nil)
        #expect(o.dropLooks(group: "").isEmpty)
        #expect(landed[machine]?.first?.state == .idle)
    }

    @Test func theEventSaysTheSwitchAndWhoSentIt() {
        guard case .readSettings(let on, let manager)? = ServerEvent.decode(Data(#"{"type":"read_settings","manual":true}"#.utf8)) else {
            Issue.record("read_settings not decoded")
            return
        }
        #expect(on && manager == nil)
        guard case .readSettings(let off, let from)? = ServerEvent.decode(Data(#"{"type":"read_settings","manual":false,"manager":"m2"}"#.utf8)) else {
            Issue.record("read_settings off not decoded")
            return
        }
        #expect(!off && from == "m2")
        // without a switch there is nothing to apply; another message's `manual` of another shape loses nothing
        #expect(ServerEvent.decode(Data(#"{"type":"read_settings"}"#.utf8)) == nil)
        guard case .inbox? = ServerEvent.decode(Data(#"{"type":"inbox","manual":{"x":1}}"#.utf8)) else {
            Issue.record("an inbox event with an object `manual` was lost")
            return
        }
    }

    @Test func theHubsAnswerDecodes() throws {
        let on = try JSON.decoder.decode(ReadSettings.self, from: Data(#"{"manual":true,"can_write":true}"#.utf8))
        #expect(on == ReadSettings(manual: true, canWrite: true))
        // an answer without the fields is off and read-only, not a failure
        #expect(try JSON.decoder.decode(ReadSettings.self, from: Data("{}".utf8)) == ReadSettings(manual: false, canWrite: false))
    }

    /// One hub on, another off: each group has its own value (the review's per-hub point).
    @Test func eachHubKeepsItsOwnSwitch() {
        var sync = ReadSwitchSync()
        sync.pushed("a", manual: true)
        #expect(sync.manual(in: "a"))
        #expect(!sync.manual(in: "b"))
        let read = sync.startRead("b")
        #expect(read != nil)
        sync.finishRead("b", token: read!, manual: false)
        #expect(sync.manual(in: "a") && !sync.manual(in: "b"))
    }

    /// The review's race: a read starts after a write and answers last with the old value; it must not undo the write.
    @Test func aReadDuringAWriteIsDroppedAndReadAgainAfterIt() {
        var sync = ReadSwitchSync()
        let write = sync.startWrite("a", manual: true)
        #expect(sync.startRead("a") == nil) // waits for the write
        let readAgain = sync.finishWrite("a", token: write, manual: true, before: false)
        #expect(readAgain) // read again now
        #expect(sync.manual(in: "a"))
        let again = sync.startRead("a")!
        sync.finishRead("a", token: again, manual: true)
        #expect(sync.manual(in: "a"))
    }

    @Test func aReadAlreadyOutWhenAWriteStartsCannotUndoIt() {
        var sync = ReadSwitchSync()
        let read = sync.startRead("a")!
        let write = sync.startWrite("a", manual: true)
        _ = sync.finishWrite("a", token: write, manual: true, before: false)
        let undid = sync.finishRead("a", token: read, manual: false)
        #expect(!undid) // read before the PUT landed, answering last
        #expect(sync.manual(in: "a"))
    }

    @Test func anOlderReadCannotUndoANewerPushOrRead() {
        var sync = ReadSwitchSync()
        let slow = sync.startRead("a")!
        sync.pushed("a", manual: true)
        let slowTook = sync.finishRead("a", token: slow, manual: false)
        #expect(!slowTook)
        let first = sync.startRead("a")!
        let second = sync.startRead("a")!
        let secondTook = sync.finishRead("a", token: second, manual: true)
        #expect(secondTook)
        let firstTook = sync.finishRead("a", token: first, manual: false)
        #expect(!firstTook)
        #expect(sync.manual(in: "a"))
    }

    @Test func aRefusedWriteIsPutBack() {
        var sync = ReadSwitchSync(values: ["a": false])
        let write = sync.startWrite("a", manual: true)
        #expect(sync.manual(in: "a")) // shown at once
        _ = sync.finishWrite("a", token: write, manual: nil, before: false)
        #expect(!sync.manual(in: "a"))
    }

    @Test func theLastKnownSwitchesSurviveARelaunch() {
        let saved = UserDefaults.standard.object(forKey: AppModel.manualReadKey)
        defer { UserDefaults.standard.set(saved, forKey: AppModel.manualReadKey) }
        UserDefaults.standard.set(["a": true, "b": false], forKey: AppModel.manualReadKey)
        let model = AppModel()
        #expect(model.manualRead(in: "a"))
        #expect(!model.manualRead(in: "b"))
        UserDefaults.standard.removeObject(forKey: AppModel.manualReadKey)
        #expect(!AppModel().manualRead(in: "a")) // off by default
    }
}
