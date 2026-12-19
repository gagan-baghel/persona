import XCTest

/// The hub's meeting stop and reminders on the iPhone (#22604; docs/apple/recording.md「Stopping from the hub (#22604)」),
/// end to end against the mock hub (PERSONA_MOCK_HUB; `scripts/mock/recording_stop_mock.py`). A made-up hub-mode meeting
/// stands in for the microphone (`-showMeetingSample room-hub`, as in `MeetingHubTranscriptionUITests`): once its audio
/// socket is up, the mock's reminder frame (`POST /mock/meeting_reminder`) shows above the page's bar, Keep Recording
/// takes it away, its End asks the bar's question, and `POST /api/v1/recordings/{id}/stop` (another device's End) ends
/// the meeting here. A meeting a computer uploads (`PUT /api/v1/recordings/{id}`, as another device would) is listed atop
/// the Recordings page under Recording on Other Devices, and its End (asked first) ends it through the hub. The app runs in zh-Hans: elements are found by
/// their identifiers. The Lock Screen shows the meeting's Live Activity before the hub's stop and none after it (a build with
/// the widgets: `ios-build.sh --full`). PERSONA_SHOTS=<dir> saves meeting-stop-<appearance>-<name>.png
/// (PERSONA_SHOTS_APPEARANCE names the appearance).
final class MeetingHubStopUITests: XCTestCase {
    private let live = "00000000-0000-0000-0000-000000000002"

    override func setUpWithError() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else { return }
        try post(hub, "/mock/recording_minutes", ["mode": "pending"])
        try post(hub, "/mock/meeting_conversation", ["on": true, "room": "ok", "end_seconds": 180])
        try post(hub, "/mock/meeting_attendance", ["on": true, "default": "off", "answer": "ok", "kb_read_only": false])
        try post(hub, "/mock/meeting_transcription", ["on": true, "ready": true, "upstream": "ok", "fatal": "", "line_seconds": 4, "final_seconds": 2])
    }

    /// The reminder above the bar, Keep Recording, End asking the bar's question, then another device's End through the
    /// hub: the socket's `stop` ends the meeting here as the page's End does, and its Live Activity with it.
    @MainActor func testTheHubsReminderThenItsStopEndTheMeetingHere() throws {
        let hub = try mockHub()
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair(hub), "-tab", "assistant", "-openShellPage", "recordings", "-openChatsFresh", "YES",
                               "-showMeetingSample", "room-hub"]
        app.launchPinned()
        XCTAssertTrue(element(app, "meeting-live").waitForExistence(timeout: 20), "no meeting page:\n\(app.debugDescription)")
        XCTAssertTrue(waitFor(60) { (try? self.transcription(hub, self.live))?["socket"] as? Bool == true },
                      "the audio socket never came up: \(String(describing: try? transcription(hub, live)))")

        // The meeting's Live Activity on the Lock Screen while it records.
        XCTAssertTrue(try lockScreen(app, "lock-recording", shows: true), "no Live Activity while the meeting records")

        // The quiet reminder: above the bar, with End and Keep Recording.
        try post(hub, "/mock/meeting_reminder", ["id": live, "reason": "quiet", "minutes": 20])
        let banner = element(app, "meeting-reminder")
        XCTAssertTrue(banner.waitForExistence(timeout: 15), "no reminder:\n\(app.debugDescription)")
        let quiet = banner.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "20")).firstMatch
        XCTAssertTrue(quiet.exists, "the reminder doesn't say its minutes:\n\(banner.debugDescription)")
        sleep(1)
        try shot(app, "reminder-quiet")
        app.buttons["meeting-reminder-keep"].firstMatch.tap()
        XCTAssertTrue(waitFor(5) { !banner.exists }, "Keep Recording left the reminder")

        // The long one; its End asks the bar's question, and Keep Going leaves the meeting recording.
        try post(hub, "/mock/meeting_reminder", ["id": live, "reason": "long", "minutes": 180])
        XCTAssertTrue(banner.waitForExistence(timeout: 15), "no long reminder:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "reminder-long")
        app.buttons["meeting-reminder-end"].firstMatch.tap()
        let confirm = app.buttons.matching(NSPredicate(format: "label == %@", "结束并生成纪要")).firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 5), "End didn't ask the bar's question:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "reminder-end-asked")
        let keep = app.buttons.matching(NSPredicate(format: "label == %@", "继续开会")).firstMatch
        if keep.exists { keep.tap() } else { app.swipeDown() }
        XCTAssertTrue(app.buttons["recording-stop"].firstMatch.waitForExistence(timeout: 5), "the meeting stopped without End")

        // Another device's End: the hub tells this phone (`stopping`), which ends the meeting as its own End does.
        let answer = try send(hub, "POST", "/api/v1/recordings/\(live)/stop")
        XCTAssertEqual(answer["state"] as? String, "stopping", "the mock didn't tell the recorder: \(answer)")
        XCTAssertTrue(waitFor(20) { !app.buttons["recording-stop"].firstMatch.exists },
                      "the hub's stop didn't end the meeting:\n\(app.debugDescription)")
        XCTAssertFalse(banner.exists, "a reminder after the end")
        // In front, a toast says why the meeting ended.
        let why = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "由 Persona 服务器结束")).firstMatch // i18n-ignore
        XCTAssertTrue(why.waitForExistence(timeout: 5), "no toast saying the hub ended it:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "stopped-by-hub")
        // The Live Activity ended with the recording.
        XCTAssertTrue(try lockScreen(app, "lock-ended", shows: false), "the Live Activity outlived the hub's stop")
        // The phone's own end, not the hub's grace: its upload is complete.
        XCTAssertTrue(waitFor(30) { (try? self.upload(hub, self.live))?["complete"] as? Bool == true },
                      "no complete upload after the stop: \(String(describing: try? upload(hub, live)))")
    }

    /// A meeting a computer records (its upload, as another device's): its row atop the Recordings page, End asked first
    /// as the page's own End is, then gone once the hub ended it.
    @MainActor func testEndAMeetingRecordedOnAnotherDevice() throws {
        let hub = try mockHub()
        let other = UUID().uuidString.lowercased()
        let started = Date.now.addingTimeInterval(-754).ISO8601Format()
        let stored = try send(hub, "PUT", "/api/v1/recordings/\(other)",
                              ["revision": 1, "started_at": started, "device": "computer", "kind": "meeting",
                               "title": "Design Review", "language": "en-US", "segments": [] as [Any], "complete": false])
        XCTAssertEqual(stored["status"] as? String, "stored", "the mock didn't take the other device's upload: \(stored)")
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair(hub), "-tab", "assistant", "-openShellPage", "recordings"]
        app.launchPinned()
        let row = element(app, "meeting-elsewhere")
        XCTAssertTrue(row.waitForExistence(timeout: 20), "no meeting recorded elsewhere:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "elsewhere")
        app.buttons["meeting-elsewhere-end"].firstMatch.tap()
        let confirm = app.buttons.matching(NSPredicate(format: "label == %@", "结束并生成纪要")).firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 5), "End didn't ask first:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "elsewhere-end-asked")
        confirm.tap()
        XCTAssertTrue(waitFor(15) { !row.exists }, "the ended meeting is still listed:\n\(app.debugDescription)")
        try shot(app, "elsewhere-ended")
    }

    // MARK: Helpers

    @MainActor private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// The Lock Screen, shot as `name`: whether the meeting's Live Activity (its name, 「产品周会」) is on it as `shows` says,
    /// waiting up to 10 s for it to come or go. Unlocked again after (a locked simulator hangs the next test), back in the
    /// app.
    @MainActor private func lockScreen(_ app: XCUIApplication, _ name: String, shows: Bool) throws -> Bool {
        XCUIDevice.shared.press(.home)
        sleep(1)
        XCUIDevice.shared.perform(NSSelectorFromString("pressLockButton"))
        sleep(2)
        XCUIDevice.shared.perform(NSSelectorFromString("pressLockButton"))
        sleep(3)
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["Allow", "允许", "Always Allow", "始终允许"] {
            let b = springboard.buttons[label].firstMatch
            if b.exists { b.tap(); sleep(2) }
        }
        let activity = springboard.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "产品周会")).firstMatch // i18n-ignore
        let found = waitFor(10) { activity.exists == shows }
        // The Lock Screen draws the activity's words a moment after it shows (blurred until then).
        sleep(2)
        let env = ProcessInfo.processInfo.environment
        if let dir = env["PERSONA_SHOTS"] {
            let appearance = env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown"
            try XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/meeting-stop-\(appearance)-\(name).png"))
        }
        let bottom = springboard.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.99))
        bottom.press(forDuration: 0.1, thenDragTo: springboard.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.3)))
        sleep(1)
        app.activate()
        sleep(1)
        if !found { print(springboard.debugDescription) }
        return found
    }

    private func waitFor(_ seconds: TimeInterval = 10, _ ok: () -> Bool) -> Bool {
        let deadline = Date.now.addingTimeInterval(seconds)
        while Date.now < deadline {
            if ok() { return true }
            usleep(250_000)
        }
        return ok()
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) throws {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let appearance = env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown"
        try XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/meeting-stop-\(appearance)-\(name).png"))
    }

    private func mockHub() throws -> String {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else { throw XCTSkip("需要独立 mock hub") } // i18n-ignore
        return hub
    }

    private func pair(_ hub: String) -> String {
        "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
    }

    /// One of the mock's switches.
    private func post(_ hub: String, _ path: String, _ body: [String: Any]) throws {
        _ = try send(hub, "POST", path, body)
    }

    /// A request as the app would make it (the mock takes any full-credentials device); its JSON answer.
    @discardableResult
    private func send(_ hub: String, _ method: String, _ path: String, _ body: [String: Any] = [:]) throws -> [String: Any] {
        var request = URLRequest(url: URL(string: hub + path)!)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        request.httpBody = try JSONSerialization.data(withJSONObject: body)
        let done = expectation(description: path)
        nonisolated(unsafe) var answer = Data()
        URLSession.shared.dataTask(with: request) { data, _, _ in
            answer = data ?? Data()
            done.fulfill()
        }.resume()
        wait(for: [done], timeout: 5)
        return (try? JSONSerialization.jsonObject(with: answer)) as? [String: Any] ?? [:]
    }

    private func json(_ hub: String, _ path: String) throws -> [String: Any] {
        let data = try Data(contentsOf: URL(string: hub + path)!)
        return try JSONSerialization.jsonObject(with: data) as? [String: Any] ?? [:]
    }

    /// The recording's last upload as the mock stored it.
    private func upload(_ hub: String, _ id: String) throws -> [String: Any]? {
        (try json(hub, "/mock/recordings")["recordings"] as? [String: Any])?[id] as? [String: Any]
    }

    /// The mock's hub mode for the recording: whether a socket is up, its frames and transcription.
    private func transcription(_ hub: String, _ id: String) throws -> [String: Any]? {
        (try json(hub, "/mock/meeting_transcription")["recordings"] as? [String: Any])?[id] as? [String: Any]
    }
}
