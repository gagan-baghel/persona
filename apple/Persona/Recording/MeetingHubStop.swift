import Foundation
import PersonaWire

/// A reminder the hub sent while this phone records a hub-transcribed meeting (#22603): nobody has spoken for `minutes`
/// (`quiet`), or the meeting has recorded `minutes` (`long`). The hub reminds once per reason; Keep Recording
/// (`MeetingTranscription.keep`) silences that reason for an hour. Outside `#if os(iOS)`: the audio socket's frames
/// (`MeetingAudioWire`) carry it, and every platform that builds the app's sources (visionOS too) compiles those.
nonisolated struct MeetingGuardReminder: Equatable, Sendable {
    nonisolated enum Reason: String, Equatable, Sendable { case quiet, long }
    var reason: Reason
    var minutes: Int

    /// What the page says: "No one has spoken for 20 minutes. Keep recording?", or "This meeting has been recording for
    /// 3 hours. Keep recording?"
    var words: String {
        switch reason {
        case .quiet: String(localized: "No one has spoken for \(minutes) minutes. Keep recording?")
        case .long: String(localized: "This meeting has been recording for \(Self.duration(minutes)). Keep recording?")
        }
    }

    /// How long it has recorded, in hours once it is an hour or more ("3 hours", "2 hours, 30 minutes"), in the interface
    /// language (Foundation's own words for the units: no strings of ours).
    static func duration(_ minutes: Int, locale: Locale = .interface) -> String {
        Duration.seconds(max(0, minutes) * 60).formatted(.units(allowed: [.hours, .minutes], width: .wide).locale(locale))
    }
}

#if os(iOS)
import Observation
import OSLog
import UserNotifications

// Stopping a meeting from anywhere and the reminders while it records, on the iPhone (#22604; the contract is
// docs/assistant/meeting-minutes.md「Stopping a meeting from anywhere」and「Reminders while a meeting records」, the
// phone's side docs/apple/recording.md「Stopping from the hub (#22604)」).
//
// - The hub stops the meeting this phone records in three ways: the audio socket's `stop` (the owner ended it on another
//   device), the socket's fatal `recording_stopped` (the hub ended it itself: its recorder was out of reach, or the
//   quiet reminder ended it) and an upload `200` with `"stop": true` (a device-mode meeting, or a socket that missed the
//   frame). Each ends it here as the page's End does (`MeetingRecorder.stopFromHub`), and the Live Activity goes with it.
// - The hub's reminder on the socket (`MeetingGuardReminder`) shows on the meeting page with End and Keep Recording; the
//   reminder's push carries End (`MeetingGuardPush`).
// - Meetings other devices record now (`MeetingElsewhere`) are listed on the Recordings page, each with End.

/// Whether the hub's stop of a meeting ends what this phone records (pure, for the tests).
nonisolated enum MeetingHubStopRule {
    /// The hub stopped `id`: only the recording running here now (recording or paused) ends; a stop that comes late, for
    /// a recording that already ended or for another one, changes nothing.
    static func stops(_ id: UUID, recording: UUID?, running: Bool) -> Bool { running && recording == id }
}

extension MeetingRecorder {
    /// The hub stopped the meeting `id` while this phone records it (`MeetingHubStopRule`): it ends here as after the
    /// page's End (the microphone off, the audio still held sent, `end`, the complete upload), and the Live Activity and
    /// the Dynamic Island end with the recording. In front, a toast says why it ended.
    func stopFromHub(_ id: UUID) {
        let capture = RecordingCapture.shared
        guard MeetingHubStopRule.stops(id, recording: capture.recordingID,
                                       running: capture.state == .recording || capture.state == .paused) else { return }
        Logger(subsystem: "persona", category: "meeting-recorder").notice("meeting: ended by the hub")
        stop(recordingID: id.uuidString)
        if Self.inForeground {
            AppModel.shared.toast = Toast(String(localized: "This meeting was ended from another device or by the hub."))
        }
    }
}

// MARK: The reminder's push

/// The reminder push's End (#22604): the hub names `MEETING_GUARD` as the reminder push's category
/// (server/internal/hub/notifyws.go), whose one button ends the meeting it is about: here, as the page's End, when this
/// phone records it; else through the hub (`POST /api/v1/recordings/{id}/stop`). Unlocked first: ending is for good.
nonisolated enum MeetingGuardPush {
    static let category = "MEETING_GUARD"
    static let endAction = "MEETING_GUARD_END"

    static var notificationCategory: UNNotificationCategory {
        UNNotificationCategory(
            identifier: category,
            actions: [
                UNNotificationAction(identifier: endAction, title: String(localized: "End Meeting [Meeting Reminder Push]"),
                                     options: [.destructive, .authenticationRequired],
                                     icon: UNNotificationActionIcon(systemImageName: Theme.Icon.interrupt)),
            ],
            intentIdentifiers: [], options: [])
    }

    /// The meeting End on this push ends: its `recording_id`, for End on the reminder's category only.
    static func endRequest(category: String, action: String, info: [AnyHashable: Any]) -> UUID? {
        guard category == Self.category, action == endAction else { return nil }
        return MeetingTalk.recordingID(info)
    }

    /// The push's string fields (its hub and sealed group among them), for `AppModel.pushGroup` on the main actor: the
    /// push's own payload isn't Sendable.
    static func routing(_ info: [AnyHashable: Any]) -> [String: String] {
        info.reduce(into: [:]) { out, field in
            if let key = field.key as? String, let value = field.value as? String { out[key] = value }
        }
    }

    /// End from the push: the meeting this phone records ends here; one another device records, through the hub of the
    /// push's `group`. A failure comes back as a local notification.
    @MainActor static func end(_ id: UUID, group: String?) async {
        let capture = RecordingCapture.shared
        if MeetingHubStopRule.stops(id, recording: capture.recordingID, running: capture.state == .recording || capture.state == .paused) {
            MeetingRecorder.shared.stop(recordingID: id.uuidString)
            return
        }
        do {
            _ = try await MeetingElsewhere.stop(id, api: HubStore.client(group: group))
        } catch {
            await NotificationActions.reportFailure(id: id.uuidString, title: String(localized: "Couldn't End the Meeting"), error: error)
        }
    }
}

// MARK: Meetings other devices record

/// Meetings other devices record now (#21156, `GET /api/v1/recordings?now=1`, as the hub decides), for the Recordings
/// page: read as the page shows and every `every` while it does. Each can be ended from here (#22551,
/// `POST /api/v1/recordings/{id}/stop`): the row says Ending at once and goes once the hub no longer lists it (or at
/// once when the hub answers that it ended it). An older hub answers without `now`: nothing shows.
@MainActor @Observable final class MeetingElsewhere {
    static let shared = MeetingElsewhere()

    nonisolated static let botDevice = "lark"

    nonisolated struct Row: Identifiable, Equatable, Sendable {
        var id: UUID
        var name: String
        /// `phone`, `watch`, `computer`, or `lark` (the Feishu meeting bot, not a device; anything else reads as a phone).
        var device: String
        var startedAt: Date?

        /// True when Persona's Feishu meeting bot is recording this meeting rather than one of the owner's devices.
        var isBot: Bool { device == MeetingElsewhere.botDevice }
    }

    /// What the hub answered an End: it told the recorder (`stopping`), or it ended the meeting itself (`ended`).
    nonisolated enum Ending: Equatable, Sendable { case stopping, ended }

    /// Why an End didn't go through, said in a toast.
    nonisolated enum Refusal: Equatable, Sendable {
        /// `403`: this device may only answer (or the token can't end meetings).
        case forbidden
        /// A hub from before #22551, which has no stop.
        case olderHub
        case failed
    }

    private(set) var rows: [Row] = []
    /// End's answer for each row, until the hub stops listing it.
    private(set) var ending: [UUID: Ending] = [:]

    nonisolated static let every: Duration = .seconds(30)
    /// After an End the hub answered `stopping` (the recorder was told), the list is read again this soon.
    nonisolated static let again: Duration = .seconds(3)

    /// The rows to show: not the recording this phone makes (`own`), not one the hub said it ended.
    func shown(own: UUID?) -> [Row] { rows.filter { $0.id != own && ending[$0.id] != .ended } }

    /// Reads the list again; a failed read keeps what was shown.
    func read(_ api: APIClient) async {
        guard let data = try? await api.request("GET", "/api/v1/recordings", query: ["now": "1"]) else { return }
        apply(Self.rows(data))
    }

    /// The hub's list now: an End whose meeting is no longer listed is done.
    func apply(_ fresh: [Row]) {
        rows = fresh
        let listed = Set(fresh.map(\.id))
        ending = ending.filter { listed.contains($0.key) }
    }

    /// The rows of a `?now=1` answer, read leniently: an entry without an id or of another shape is left out, and an
    /// answer without `now` (an older hub's reconciliation list) has none.
    nonisolated static func rows(_ data: Data) -> [Row] {
        guard let value = try? JSON.decoder.decode(JSONValue.self, from: data), case .object(let o) = value,
              case .array(let list)? = o["now"] else { return [] }
        return list.compactMap { item in
            guard case .object(let r) = item, let raw = r["id"]?.meetingText, let id = UUID(uuidString: raw) else { return nil }
            let started = r["started_at"]?.meetingText.flatMap { try? Date($0, strategy: .iso8601) }
            return Row(id: id, name: r["name"]?.meetingText ?? "", device: r["device"]?.meetingText ?? "phone", startedAt: started)
        }
    }

    /// End on `id`'s row: Ending at once; the list is read again after the hub's answer (soon after, when it told the
    /// recorder). Nil when it went through, else why not (the row shows again).
    func end(_ id: UUID, api: APIClient) async -> Refusal? {
        ending[id] = .stopping
        do {
            let state = try await Self.stop(id, api: api)
            ending[id] = state
            if state == .stopping { try? await Task.sleep(for: Self.again) }
            await read(api)
            return nil
        } catch {
            ending[id] = nil
            return Self.refusal(error)
        }
    }

    /// `POST /api/v1/recordings/{id}/stop` → `{"state": "stopping" | "ended"}` (anything else reads as ended).
    nonisolated static func stop(_ id: UUID, api: APIClient) async throws -> Ending {
        let data = try await api.request("POST", MeetingAudioEndpoint.path(id, "stop"))
        guard let value = try? JSON.decoder.decode(JSONValue.self, from: data), case .object(let o) = value,
              o["state"]?.meetingText == "stopping" else { return .ended }
        return .stopping
    }

    /// Why an End failed: `403 forbidden` (an answer-only device), a hub without the route (its own `404` / `405`, not
    /// the recording's `recording_not_found`), or anything else.
    nonisolated static func refusal(_ error: Error) -> Refusal {
        guard let e = error as? APIError else { return .failed }
        if e.status == 403, e.code != "kb_read_only" { return .forbidden }
        if e.status == 405 || e.status == 501 || (e.status == 404 && e.code != "recording_not_found") { return .olderHub }
        return .failed
    }

    nonisolated static func words(_ refusal: Refusal) -> String {
        switch refusal {
        case .forbidden: String(localized: "This iPhone isn't allowed to end meetings.")
        case .olderHub: String(localized: "The hub hasn't been updated yet, so it can't end this from here. End it on the device that's recording.")
        case .failed: String(localized: "Couldn't end the meeting. Try again.")
        }
    }

    /// The device's name on its row (`lark` reads as the Feishu meeting bot, never a phone).
    nonisolated static func device(_ device: String) -> String {
        RecordingDeviceLabel.title(for: device)
    }

    /// Section title: uses "Recording Elsewhere" when Persona's Feishu meeting bot is among the rows so the bot is
    /// never labeled as another device.
    nonisolated static func sectionTitle(for rows: [Row]) -> String {
        if rows.contains(where: \.isBot) {
            return String(localized: "Recording Elsewhere [Meeting Elsewhere]")
        }
        return String(localized: "Recording on Other Devices")
    }

    /// Confirmation message when ending a row from the Meetings page.
    nonisolated static func endMessage(for row: Row) -> String {
        if row.isBot {
            return String(localized: "Persona leaves the Feishu meeting, and the minutes are written.")
        }
        return String(localized: "It stops recording on that device, and the minutes are written.")
    }

    #if DEBUG
    /// `-showMeetingElsewhere YES`: a made-up meeting on a computer, for screenshots without a mock hub.
    func showSampleIfAsked() {
        guard UserDefaults.standard.bool(forKey: "showMeetingElsewhere") else { return }
        rows = [Row(id: UUID(uuidString: "00000000-0000-0000-0000-0000000022a4")!, name: "Design Review", device: "computer",
                    startedAt: .now.addingTimeInterval(-754))]
    }
    #endif
}
#endif
