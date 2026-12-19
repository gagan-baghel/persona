import XCTest

/// The progress summary is a Summary entry in the capsule row, not a card pinned to the top of the chat (#25535, #24076).
/// The local mock serves the shared progress card, then pins it as the hub pins the summary: a status line, counts, the
/// hub's `entry_count` (3) and, for `pin-look`, `needs_look`. The app draws no card at the top; the capsule row ends with
/// Summary and its number; it opens a tray named by the card, with its status line and the card itself; the transcript
/// draws the card as one line that opens the same tray; New marks the entry while the hub says so, and opening it sends
/// `opened` once (the hub then draws it without New); an older hub's card has no number.
/// Against scripts/mock/assistant_views_hub.py (PERSONA_MOCK_HUB). PERSONA_SHOTS=<dir> keeps
/// `summary-<shot>-<look>.png`, PERSONA_LOOK naming the simulator's look (`xcrun simctl ui <udid> appearance` first).
final class AssistantSummaryEntryTests: XCTestCase {
    @MainActor private var app: XCUIApplication!
    private let look = ProcessInfo.processInfo.environment["PERSONA_LOOK"] ?? "light"

    override func setUpWithError() throws { continueAfterFailure = false }

    private func mock() throws -> URL {
        guard let raw = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"],
              let url = URL(string: raw), url.scheme == "http", url.host == "127.0.0.1" else {
            throw XCTSkip("needs the dedicated loopback assistant_views_hub.py fixture")
        }
        return url
    }

    private func post(_ path: String, at hub: URL) async throws {
        var request = URLRequest(url: hub.appendingPathComponent(path))
        request.httpMethod = "POST"
        let (_, response) = try await URLSession.shared.data(for: request)
        XCTAssertEqual((response as? HTTPURLResponse)?.statusCode, 200)
    }

    private func opened(at hub: URL) async throws -> Int {
        let (data, _) = try await URLSession.shared.data(from: hub.appendingPathComponent("mock/views/opened"))
        return (try JSONSerialization.jsonObject(with: data) as? [String: Int])?["opened"] ?? -1
    }

    private func waitForSocket(at hub: URL) async throws {
        for _ in 0..<50 {
            let (data, _) = try await URLSession.shared.data(from: hub.appendingPathComponent("mock/views/status"))
            if let response = try JSONSerialization.jsonObject(with: data) as? [String: Int], (response["connected"] ?? 0) > 0 { return }
            try await Task.sleep(for: .milliseconds(200))
        }
        throw NSError(domain: "AssistantSummaryEntryTests", code: 1, userInfo: [NSLocalizedDescriptionKey: "the local app never completed its WebSocket handshake"])
    }

    @MainActor private func shot(_ name: String) {
        let screenshot = app.screenshot()
        let attachment = XCTAttachment(screenshot: screenshot)
        attachment.name = "summary \(name) \(look)"
        attachment.lifetime = .keepAlways
        add(attachment)
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            try? screenshot.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("summary-\(name)-\(look).png"))
        }
    }

    @MainActor private func launch(_ hub: URL) async throws {
        try await post("mock/views/reset", at: hub)
        app = XCUIApplication()
        let paired = "persona://pair?url=" + hub.absoluteString.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", paired, "-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001", "-app.tab", "assistant",
                               "-ui.scheme", "system", "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let deny = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Don’t Allow", "Don't Allow", "不允许"])).firstMatch
        if deny.waitForExistence(timeout: 3) { deny.tap() }
        XCTAssertTrue(app.otherElements["assistant-view-card"].waitForExistence(timeout: 30), "the live card was not shown")
        try await waitForSocket(at: hub)
    }

    @MainActor private var entry: XCUIElement { app.buttons["action-bar.summary"] }
    @MainActor private var line: XCUIElement { app.buttons["summary-line"] }
    @MainActor private var tray: XCUIElement { app.otherElements["action-tray.summary"] }

    /// Pinned: no card at the top; the transcript's line and the capsule row's last entry, with the hub's number; the
    /// entry opens a tray named by the card, with its status line and the card, and no All Tasks; × closes it; the line
    /// opens the same tray. Nothing is new, so nothing is sent.
    @MainActor func testTheSummaryIsTheRowsLastEntry() async throws {
        let hub = try mock()
        try await launch(hub)
        defer { app.terminate() }
        XCTAssertFalse(entry.exists, "a Summary entry before anything is pinned")

        try await post("mock/views/pin", at: hub)
        XCTAssertTrue(entry.waitForExistence(timeout: 10), "no Summary entry once the card is pinned:\n\(app.debugDescription)")
        XCTAssertFalse(app.buttons["pinned-card-toggle"].exists, "a card pinned to the top")
        XCTAssertTrue(line.waitForExistence(timeout: 10), "the pinned card is not a line in the transcript")
        XCTAssertEqual(app.otherElements.matching(identifier: "assistant-view-card").count, 0, "the pinned card is still drawn whole in the transcript")
        XCTAssertTrue(line.label.contains("打开「发布进度」") && line.label.contains("1 已完成") && line.label.contains("2 剩余"), line.label)
        XCTAssertFalse(line.label.contains("有新情况"), line.label)
        XCTAssertTrue(entry.label.contains("汇总") && entry.label.contains("3"), "the entry's number is the hub's entry_count: \(entry.label)")
        let others = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'action-bar.' AND identifier != 'action-bar.summary'")).allElementsBoundByIndex
        XCTAssertFalse(others.isEmpty)
        for other in others { XCTAssertLessThan(other.frame.maxX, entry.frame.minX, "\(other.identifier) after Summary") }
        shot("chat")

        entry.tap()
        XCTAssertTrue(tray.waitForExistence(timeout: 5), "the entry did not open its tray:\n\(app.debugDescription)")
        XCTAssertTrue(tray.staticTexts["action-tray.title"].label.hasPrefix("发布进度"), tray.staticTexts["action-tray.title"].label)
        XCTAssertEqual(tray.staticTexts["action-tray.summary-status"].label, "18:38 更新")
        XCTAssertTrue(tray.descendants(matching: .any)["action-tray.summary-card"].exists, "no card in the tray")
        XCTAssertFalse(tray.buttons["action-tray.board"].exists, "All Tasks in the Summary tray")
        sleep(1)
        shot("tray")

        tray.buttons["action-tray.close"].tap()
        XCTAssertTrue(tray.waitForNonExistence(timeout: 5), "× did not close the tray")
        line.tap()
        XCTAssertTrue(tray.waitForExistence(timeout: 5), "the transcript's line did not open the same tray")
        let sent = try await opened(at: hub)
        XCTAssertEqual(sent, 0, "opened was sent for a summary that is not new")
    }

    /// New while the hub says it needs the owner's look: the entry says it (VoiceOver: 「有新情况」) and so does the line;
    /// opening it sends `opened` once, the hub draws it again without New, and opening it again sends nothing.
    @MainActor func testANewSummaryIsMarkedAndOpenedOnce() async throws {
        let hub = try mock()
        try await launch(hub)
        defer { app.terminate() }
        try await post("mock/views/pin-look", at: hub)
        XCTAssertTrue(entry.waitForExistence(timeout: 10), "no Summary entry:\n\(app.debugDescription)")
        XCTAssertEqual(entry.value as? String, "有新情况", "the entry does not say New")
        XCTAssertTrue(line.waitForExistence(timeout: 10) && line.label.contains("有新情况"), line.label)
        sleep(1)
        shot("new")

        entry.tap()
        XCTAssertTrue(tray.waitForExistence(timeout: 5))
        var sent = -1
        for _ in 0..<25 {
            sent = try await opened(at: hub)
            if sent >= 1 { break }
            try await Task.sleep(for: .milliseconds(200))
        }
        XCTAssertEqual(sent, 1, "opening a new summary did not send opened")
        tray.buttons["action-tray.close"].tap()
        XCTAssertTrue(tray.waitForNonExistence(timeout: 5))
        let seen = expectation(for: NSPredicate(format: "value != %@", "有新情况"), evaluatedWith: entry)
        await fulfillment(of: [seen], timeout: 10)
        entry.tap()
        XCTAssertTrue(tray.waitForExistence(timeout: 5))
        try await Task.sleep(for: .seconds(1))
        let again = try await opened(at: hub)
        XCTAssertEqual(again, 1, "opened was sent again for a summary that is no longer new")
    }

    /// A card from a hub before entry_count: the entry is there with no number and still opens its tray.
    @MainActor func testAnOlderHubsSummaryHasNoNumber() async throws {
        let hub = try mock()
        try await launch(hub)
        defer { app.terminate() }
        try await post("mock/views/pin-old", at: hub)
        XCTAssertTrue(entry.waitForExistence(timeout: 10), "no Summary entry:\n\(app.debugDescription)")
        XCTAssertNil(entry.label.rangeOfCharacter(from: .decimalDigits), "a number from a hub without entry_count: \(entry.label)")
        shot("old-hub")
        entry.tap()
        XCTAssertTrue(tray.waitForExistence(timeout: 5), "the entry without a number does not open its tray")
    }
}
