import Foundation
import Testing
import UserNotifications
@testable import Persona

/// The hub's meeting stop and reminders on the iPhone (#22604, MeetingHubStop.swift): the frames, the rule for what a
/// stop ends, the reminder's words, the reminder push's End, and the meetings other devices record.
struct MeetingHubStopTests {
    @Test func theHubsStopAndReminderFramesRead() {
        #expect(MeetingAudioIn.decode(#"{"type":"stop"}"#) == .stop)
        #expect(MeetingAudioIn.decode(#"{"type":"reminder","reason":"quiet","minutes":20}"#) == .reminder(.init(reason: .quiet, minutes: 20)))
        #expect(MeetingAudioIn.decode(#"{"type":"reminder","reason":"long","minutes":180}"#) == .reminder(.init(reason: .long, minutes: 180)))
        // A reason the phone doesn't know, or minutes that aren't a count: nothing to show.
        for frame in [#"{"type":"reminder","reason":"loud","minutes":5}"#, #"{"type":"reminder","reason":"quiet"}"#,
                      #"{"type":"reminder","reason":"quiet","minutes":-1}"#, #"{"type":"reminder","reason":"quiet","minutes":"20"}"#] {
            #expect(MeetingAudioIn.decode(frame) == .other, "\(frame)")
        }
        #expect(MeetingTranscriptionRule.reaction(toError: "recording_stopped") == .ended, "the hub ended it: it ends here too")
    }

    @Test func onlyTheRecordingRunningHereEnds() {
        let id = UUID()
        #expect(MeetingHubStopRule.stops(id, recording: id, running: true))
        #expect(!MeetingHubStopRule.stops(id, recording: id, running: false), "it ended already")
        #expect(!MeetingHubStopRule.stops(id, recording: UUID(), running: true), "another recording runs")
        #expect(!MeetingHubStopRule.stops(id, recording: nil, running: false))
    }

    @Test func theReminderSaysItsMinutesAndHowLongInHours() {
        let english = Locale(identifier: "en_US")
        #expect(MeetingGuardReminder.duration(45, locale: english) == "45 minutes")
        #expect(MeetingGuardReminder.duration(180, locale: english) == "3 hours")
        #expect(MeetingGuardReminder.duration(150, locale: english) == "2 hours, 30 minutes")
        #expect(MeetingGuardReminder(reason: .quiet, minutes: 20).words.contains("20"))
        #expect(MeetingGuardReminder(reason: .long, minutes: 180).words.contains(MeetingGuardReminder.duration(180)))
    }

    @Test func theReminderPushsEndNamesItsMeeting() {
        let id = UUID()
        let info: [AnyHashable: Any] = ["recording_id": id.uuidString.lowercased()]
        #expect(MeetingGuardPush.endRequest(category: MeetingGuardPush.category, action: MeetingGuardPush.endAction, info: info) == id)
        #expect(MeetingGuardPush.endRequest(category: MeetingGuardPush.category, action: UNNotificationDefaultActionIdentifier, info: info) == nil,
                "a plain tap opens the app")
        #expect(MeetingGuardPush.endRequest(category: NotificationActions.doneCategory, action: MeetingGuardPush.endAction, info: info) == nil)
        #expect(MeetingGuardPush.endRequest(category: MeetingGuardPush.category, action: MeetingGuardPush.endAction, info: [:]) == nil)
        let actions = MeetingGuardPush.notificationCategory.actions
        #expect(actions.map(\.identifier) == [MeetingGuardPush.endAction])
        #expect(actions.first?.options.contains(.authenticationRequired) == true && actions.first?.options.contains(.destructive) == true)
        #expect(NotificationActions.categories.contains { $0.identifier == MeetingGuardPush.category })
    }

    @Test func theMeetingsRecordedElsewhereReadLeniently() throws {
        let a = UUID(), b = UUID()
        let data = Data("""
        {"now":[{"id":"\(a.uuidString.lowercased())","name":"Design Review","device":"computer","started_at":"2026-12-05T10:00:00Z"},
                {"id":"not-an-id","name":"x"},{"id":"\(b.uuidString)","device":"watch"},7]}
        """.utf8)
        let rows = MeetingElsewhere.rows(data)
        #expect(rows.map(\.id) == [a, b])
        #expect(rows.first?.name == "Design Review" && rows.first?.device == "computer" && rows.first?.startedAt != nil)
        #expect(rows.last?.name == "" && rows.last?.startedAt == nil)
        // An older hub ignores `now` and answers the reconciliation list.
        #expect(MeetingElsewhere.rows(Data(#"{"days":14,"recordings":[],"deleted":[]}"#.utf8)).isEmpty)
    }

    @Test func larkDeviceShowsAsFeishuMeetingBotNotADevice() {
        let botRow = MeetingElsewhere.Row(id: UUID(), name: "Weekly sync", device: "lark", startedAt: nil)
        let computerRow = MeetingElsewhere.Row(id: UUID(), name: "Design Review", device: "computer", startedAt: nil)
        #expect(botRow.isBot)
        #expect(!computerRow.isBot)
        #expect(MeetingElsewhere.device("lark") == RecordingDeviceLabel.title(for: "lark"))
        #expect(MeetingElsewhere.device("lark") != MeetingElsewhere.device("phone"))
        #expect(MeetingElsewhere.sectionTitle(for: [botRow]) != MeetingElsewhere.sectionTitle(for: [computerRow]))
        #expect(MeetingElsewhere.endMessage(for: botRow) != MeetingElsewhere.endMessage(for: computerRow))
    }

    @Test func endRefusalsSayWhy() {
        #expect(MeetingElsewhere.refusal(APIError(status: 403, message: "forbidden")) == .forbidden)
        #expect(MeetingElsewhere.refusal(APIError(status: 405, message: "")) == .olderHub)
        #expect(MeetingElsewhere.refusal(APIError(status: 404, message: "not found")) == .olderHub, "the hub's own 404: no route")
        #expect(MeetingElsewhere.refusal(APIError(status: 503, message: "")) == .failed)
        #expect(MeetingElsewhere.refusal(URLError(.notConnectedToInternet)) == .failed)
    }

    /// An upload's `200` with `"stop": true` (the hub ended the meeting: a device-mode one, or a socket that missed the
    /// frame) is heard once per such answer; one without it, or with another shape, is not.
    @MainActor @Test func anUploadAnsweredStopTellsTheRecorder() async throws {
        let lib = RecordingLibrary(root: FileManager.default.temporaryDirectory.appending(path: "meeting-hub-stop-\(UUID())"))
        var e = RecordingEntry(id: UUID(), createdAt: Date(timeIntervalSince1970: 1_800_000_000), source: .phone, title: "Weekly",
                               locale: "en-US", active: true)
        e.meeting = RecordingMeeting(title: "Weekly")
        e.segments = [RecordingSegment(index: 0, start: 0, duration: 60, sentences: [RecordingSentence(start: 1, end: 4, text: "line")])]
        try lib.save(e)
        let hub = FakeHub()
        var stop = #","stop":"yes""#
        hub.on("GET", "/api/v1/recordings", json: #"{"days":14,"recordings":[],"deleted":[]}"#)
        hub.on("PUT", "/api/v1/recordings/\(e.id.uuidString.lowercased())") { req in
            let body = (try? JSONSerialization.jsonObject(with: req.body ?? Data())) as? [String: Any] ?? [:]
            let revision = (body["revision"] as? NSNumber)?.int64Value ?? 0
            return Data(#"{"id":"x","revision":\#(revision),"status":"stored"\#(stop)}"#.utf8)
        }
        let client = hub.client
        let sync = RecordingSync(library: lib, api: { client })
        var stopped: [UUID] = []
        sync.onHubStopped = { stopped.append($0) }
        await sync.syncNow()
        #expect(stopped.isEmpty, "a stop of another shape is no stop")
        stop = #","stop":true"#
        lib.change(e.id) { $0.title = "Weekly, later" }
        await sync.syncNow()
        #expect(stopped == [e.id])
    }

    @MainActor @Test func endSaysEndingUntilTheHubNoLongerListsIt() async throws {
        let hub = FakeHub()
        let id = UUID(), own = UUID()
        let path = "/api/v1/recordings/\(id.uuidString.lowercased())/stop"
        var listed = true
        hub.on("GET", "/api/v1/recordings") { req in
            #expect(req.query["now"] == "1")
            let rows = [id, own].filter { $0 != id || listed }.map { #"{"id":"\#($0.uuidString.lowercased())","name":"Weekly","device":"phone"}"# }
            return Data(#"{"now":[\#(rows.joined(separator: ","))]}"#.utf8)
        }
        hub.on("POST", path, json: #"{"state":"ended"}"#)
        let elsewhere = MeetingElsewhere()
        await elsewhere.read(hub.client)
        #expect(elsewhere.shown(own: own).map(\.id) == [id], "the recording this phone makes is not one of them")
        listed = false
        #expect(await elsewhere.end(id, api: hub.client) == nil)
        #expect(hub.sent("POST", path).count == 1)
        #expect(elsewhere.shown(own: own).isEmpty && elsewhere.ending.isEmpty, "ended: gone once the hub no longer lists it")
        hub.on("POST", path) { _ in throw APIError(status: 403, message: "forbidden") }
        listed = true
        await elsewhere.read(hub.client)
        #expect(await elsewhere.end(id, api: hub.client) == .forbidden)
        #expect(elsewhere.ending[id] == nil && elsewhere.shown(own: own).map(\.id) == [id], "refused: the row shows again")
    }
}
