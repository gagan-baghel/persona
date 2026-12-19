import Foundation
import PersonaWire
#if os(iOS)
import Observation
import UIKit

/// Persona's part in a hub-hosted online meeting (a Feishu / Lark meeting-bot recording opened from Knowledge, #28480):
/// Participant or Listener, switched mid-meeting as the web meeting page and the Feishu DM meeting card switch it (#27632,
/// docs/assistant/meeting-minutes.md). The hub is the truth: `GET /api/v1/recordings/{id}/live?parts=room` says the role
/// (`attendance`) and whether the meeting bot can speak now (`can_speak`, true only while a live server-hosted capture
/// negotiated speaking support), and `PUT /api/v1/recordings/{id}/attendance` changes the role. The page shows the change
/// at once, takes it back with the hub's reason when the hub refuses it, and follows changes made elsewhere through
/// `meeting_live` (`room`), a reconnect and the app coming back to the front. One observable `Shelf` per recording, so a
/// change redraws only the page showing that meeting (docs/apple/performance.md P5).
@MainActor @Observable
final class HubMeetingAttendance {
    static let shared = HubMeetingAttendance(deps: .live)

    /// One recording's attendance as its page draws it: pages read this shelf, never the whole store (P5).
    @MainActor @Observable
    final class Shelf {
        fileprivate(set) var state = HubMeetingAttendanceState()
    }

    struct Deps {
        var api: () -> APIClient?
    }

    @ObservationIgnored var deps: Deps
    @ObservationIgnored private var shelves: [UUID: Shelf] = [:]
    /// Pages showing each recording, and the full-credential client each was opened with (the routes are not the
    /// assistant's: no manager header).
    @ObservationIgnored private var watched: [UUID: Set<UUID>] = [:]
    @ObservationIgnored private var watchAPIs: [UUID: APIClient] = [:]
    /// One `GET …/live?parts=room` per recording at a time; a read asked for meanwhile runs once it is back.
    @ObservationIgnored private var reading: Set<UUID> = []
    @ObservationIgnored private var readAgain: Set<UUID> = []
    /// A read a switch still on its way overtook: made again once the switch is settled.
    @ObservationIgnored private var readAfterSwitch: Set<UUID> = []
    #if DEBUG
    /// Recordings whose state is a screenshot sample: nothing is read, and a change is taken as the hub would.
    @ObservationIgnored private var samples: Set<UUID> = []
    #endif

    init(deps: Deps) {
        self.deps = deps
    }

    /// The page's view of one recording's attendance (created on first ask).
    func shelf(_ recording: UUID) -> Shelf {
        if let shelf = shelves[recording] { return shelf }
        let shelf = Shelf()
        shelves[recording] = shelf
        return shelf
    }

    func state(_ recording: UUID) -> HubMeetingAttendanceState { shelves[recording]?.state ?? HubMeetingAttendanceState() }

    // MARK: Following the hub

    /// A page shows `recording` (inserts `owner`, remembers its client) and reads the role and `can_speak`; returns the
    /// read's task, which the tests wait for.
    @discardableResult
    func watch(_ recording: UUID, by owner: UUID, api: APIClient?) -> Task<Void, Never> {
        watched[recording, default: []].insert(owner)
        if let api { watchAPIs[recording] = api }
        return Task { await refresh(recording) }
    }

    /// The page is gone: with no page left, the recording is no longer followed and a failure shown on it is dropped.
    func unwatch(_ recording: UUID, by owner: UUID) {
        guard var owners = watched[recording], owners.contains(owner) else { return }
        owners.remove(owner)
        guard owners.isEmpty else {
            watched[recording] = owners
            return
        }
        watched[recording] = nil
        watchAPIs[recording] = nil
        if let shelf = shelves[recording], shelf.state.problem != nil { shelf.state.problem = nil }
    }

    /// `meeting_live`: a newer `room` part of a watched recording (a switch on the web page or the Feishu card, the
    /// bot's speaking support coming or going, the meeting ending) reads it again. Returns the read's task (nil: none).
    @discardableResult
    func handleLiveEvent(recordingID: String, changed: [String], revs: [String: Int64]) -> Task<Void, Never>? {
        guard let id = UUID(uuidString: recordingID), watched[id]?.isEmpty == false,
              HubMeetingAttendanceState.wantsRead(changed: changed, revs: revs, known: state(id).roomRev) else { return nil }
        return Task { await refresh(id) }
    }

    /// The socket came back (`hello`) or the app came back to the front: events meanwhile are gone, so every watched
    /// recording is read again.
    func reconnected() {
        for (id, owners) in watched where !owners.isEmpty { Task { await refresh(id) } }
    }

    /// `GET /api/v1/recordings/{id}/live?parts=room`, coalesced per recording. A read that a switch overtook (it began
    /// before the switch, or one is still on its way) is left out and made again once the switch is settled, so an
    /// older answer never takes the new role back.
    func refresh(_ recording: UUID) async {
        #if DEBUG
        if samples.contains(recording) { return }
        #endif
        guard !reading.contains(recording) else {
            readAgain.insert(recording)
            return
        }
        reading.insert(recording)
        var again = true
        while again {
            await read(recording)
            again = readAgain.remove(recording) != nil
        }
        reading.remove(recording)
    }

    private func read(_ recording: UUID) async {
        guard let api = watchAPIs[recording] ?? deps.api() else { return }
        let epoch = shelf(recording).state.writes
        let data: Data
        do {
            data = try await api.request("GET", Self.path(recording, "live"), query: ["parts": "room"])
        } catch {
            return // offline, the hub away, 404 / 410: what was read before stands; an event or a reconnect reads again
        }
        guard let answer = HubMeetingAttendanceState.Answer(data) else { return }
        let shelf = shelf(recording)
        var next = shelf.state
        if next.applyRead(answer, epoch: epoch) {
            if shelf.state != next { shelf.state = next }
        } else if next.busy {
            readAfterSwitch.insert(recording) // the switch's own end reads it
        } else {
            readAgain.insert(recording) // the switch already ended: read once more now
        }
    }

    // MARK: Switching

    /// `PUT /api/v1/recordings/{id}/attendance`: `role` shows at once (`current` is what the row showed); the hub's answer
    /// settles it, a failure takes it back and says why under the row. Nothing while another switch of this recording is
    /// on its way. Returns the request's task (nil when nothing was sent), which the tests wait for.
    @discardableResult
    func set(_ recording: UUID, _ role: HubMeetingRole, from current: HubMeetingRole?) -> Task<Void, Never>? {
        let shelf = shelf(recording)
        var next = shelf.state
        guard next.begin(role, from: current) else { return nil }
        shelf.state = next
        Haptics.selection()
        #if DEBUG
        if samples.contains(recording) {
            shelf.state.succeeded(.init(attendance: role, canSpeak: true))
            return nil
        }
        #endif
        let api = watchAPIs[recording] ?? deps.api()
        return Task {
            do {
                guard let api else { throw HubMeetingAttendanceState.NoHub() }
                let data = try await api.request("PUT", Self.path(recording, "attendance"), body: ["attendance": role.rawValue])
                shelf.state.succeeded(HubMeetingAttendanceState.Answer(data) ?? .init(attendance: role, canSpeak: nil))
            } catch {
                let problem = Self.problem(error)
                shelf.state.failed(problem)
                Haptics.error()
                UIAccessibility.post(notification: .announcement, argument: problem)
            }
            if readAfterSwitch.remove(recording) != nil { await refresh(recording) }
        }
    }

    /// The line under the row when a switch failed: the hub's reason (or the system's, offline), never empty.
    nonisolated static func problem(_ error: Error) -> String {
        var reason = error is HubMeetingAttendanceState.NoHub ? "" : error.localizedDescription.trimmingCharacters(in: .whitespacesAndNewlines)
        if reason.isEmpty { reason = String(localized: "Not connected to the hub.") }
        return String(localized: "Couldn't change speaking mode: \(reason)")
    }

    private nonisolated static func path(_ id: UUID, _ route: String) -> String {
        "/api/v1/recordings/\(id.uuidString.lowercased())/\(route)"
    }

    // MARK: Screenshots

    #if DEBUG
    /// A made-up state for offline simulator screenshots (`-showMeetingAttendanceSample`): nothing is read for it.
    func installSample(_ recording: UUID, _ state: HubMeetingAttendanceState) {
        samples.insert(recording)
        shelf(recording).state = state
    }
    #endif
}

extension HubMeetingAttendance.Deps {
    static var live: Self {
        Self(api: { AppModel.shared.api })
    }
}
#endif

/// What the page knows about Persona's part in a hub-hosted meeting, and the rules for it (pure, for the tests).
nonisolated struct HubMeetingAttendanceState: Equatable, Sendable {
    /// The role the hub last said (`attendance` of a read or of a switch's answer); nil until it said one of the two
    /// (or when it says Persona is off), and the recording's own `attendance` stands in.
    var hubRole: HubMeetingRole?
    /// The meeting bot can speak now (`can_speak`): only then is the role switched here.
    var canSpeak = false
    /// The room's state from the last read (`ended` / `deleted`: the meeting is over whatever `can_speak` said).
    var roomEnded = false
    /// The role being switched to, shown until the hub answers.
    var pending: HubMeetingRole?
    /// Why the last switch failed, shown under the row until the next one.
    var problem: String?
    /// The `room` revision read so far (`meeting_live` reads only a newer one).
    var roomRev: Int64?
    /// Switches begun so far: a read that began before the latest one is left out.
    var writes = 0

    /// The role the row shows: the switch on its way, else the hub's word, else the recording's.
    func shown(fallback: HubMeetingRole?) -> HubMeetingRole? { pending ?? hubRole ?? fallback }

    /// The row offers the switch: the meeting runs (the recording says it hasn't ended, and its room isn't over) and the
    /// hub says the bot can speak. Ended, still being transcribed, or a bot that can't speak: the role only.
    func offersSwitch(recordingEnded: Bool) -> Bool { canSpeak && !roomEnded && !recordingEnded }

    /// A switch is on its way: the picker waits for it.
    var busy: Bool { pending != nil }

    /// A `meeting_live` event asks for a read: it names `room`, with a revision newer than the one read (or none).
    static func wantsRead(changed: [String], revs: [String: Int64], known: Int64?) -> Bool {
        guard changed.contains("room") else { return false }
        guard let rev = revs["room"], let known else { return true }
        return rev > known
    }

    /// A read's answer, taken unless a switch overtook it (`epoch`: the switches begun when it was asked for). Returns
    /// whether it was taken; a read left out is made again.
    mutating func applyRead(_ answer: Answer, epoch: Int) -> Bool {
        guard epoch == writes, pending == nil else { return false }
        hubRole = answer.attendance
        canSpeak = answer.canSpeak ?? false
        if let ended = answer.roomEnded { roomEnded = ended }
        if let rev = answer.roomRev { roomRev = max(rev, roomRev ?? rev) }
        return true
    }

    /// Starts switching to `role` from `current` (what the row showed); false when nothing is to be done (the same
    /// role, or another switch on its way).
    mutating func begin(_ role: HubMeetingRole, from current: HubMeetingRole?) -> Bool {
        guard pending == nil, role != current else { return false }
        problem = nil
        pending = role
        writes += 1
        return true
    }

    /// The hub took the switch: its word is the role now.
    mutating func succeeded(_ answer: Answer) {
        hubRole = answer.attendance ?? pending ?? hubRole
        if let canSpeak = answer.canSpeak { self.canSpeak = canSpeak }
        pending = nil
        problem = nil
    }

    /// The switch failed: the row goes back to what it showed, with why.
    mutating func failed(_ reason: String?) {
        pending = nil
        problem = reason
    }

    /// No client to ask with: the page lost its hub.
    struct NoHub: Error {}

    /// `attendance`, `can_speak`, the room's state and its revision, from a `…/live?parts=room` read or a switch's answer.
    struct Answer: Equatable, Sendable {
        var attendance: HubMeetingRole?
        var canSpeak: Bool?
        var roomEnded: Bool?
        var roomRev: Int64?

        init(attendance: HubMeetingRole?, canSpeak: Bool?, roomEnded: Bool? = nil, roomRev: Int64? = nil) {
            self.attendance = attendance
            self.canSpeak = canSpeak
            self.roomEnded = roomEnded
            self.roomRev = roomRev
        }

        /// Leniently: a field of another shape counts as absent (`can_speak` absent is false on a read).
        init?(_ data: Data) {
            guard case .object(let o)? = try? JSON.decoder.decode(JSONValue.self, from: data) else { return nil }
            attendance = o["attendance"]?.string.flatMap(HubMeetingRole.init(wire:))
            if case .bool(let b)? = o["can_speak"] { canSpeak = b } else { canSpeak = nil }
            if case .object(let room)? = o["room"], let state = room["state"]?.string {
                roomEnded = state == MeetingRoom.State.ended.rawValue || state == MeetingRoom.State.deleted.rawValue
            } else {
                roomEnded = nil
            }
            if case .object(let revs)? = o["revs"], case .number(let n)? = revs["room"], n.isFinite { roomRev = Int64(n) } else { roomRev = nil }
        }
    }
}

/// The two roles a hub-hosted meeting bot switches between mid-meeting (the hub's `participant` / `listener`).
nonisolated enum HubMeetingRole: String, CaseIterable, Identifiable, Sendable {
    case participant
    case listener

    var id: String { rawValue }

    /// The hub's word, case and spaces aside; `off` and `notes` are neither.
    init?(wire: String) {
        self.init(rawValue: wire.trimmingCharacters(in: .whitespacesAndNewlines).lowercased())
    }

    /// The row's value and the picker's choice.
    var title: String {
        switch self {
        case .participant: String(localized: "Participant [Meeting Bot Role]")
        case .listener: String(localized: "Listener [Meeting Bot Role]")
        }
    }

    /// What the role does, under the row while it can be switched.
    var hint: String {
        switch self {
        case .participant: String(localized: "Persona may answer by voice when addressed.")
        case .listener: String(localized: "Persona only listens and stays silent in the meeting.")
        }
    }
}
