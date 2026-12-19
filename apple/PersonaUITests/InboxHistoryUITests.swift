import XCTest

/// The Inbox History tab's compact rows (#23228, the History redesign) against scripts/mock/mock_hub.py with
/// MOCK_NOTIFICATIONS=1 (PERSONA_MOCK_HUB): a row's VoiceOver label carries the exact time, its long-press starts with
/// the exact time and opens the record, tapping it shows its details in a sheet, and a scheduled task's successes in a
/// row fold into one line that opens in place. With PERSONA_SHOTS set it keeps each screen (PERSONA_SHOTS_APPEARANCE
/// names the appearance).
final class InboxHistoryUITests: XCTestCase {
    private var hub: String!

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let value = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_NOTIFICATIONS=1 (PERSONA_MOCK_HUB)")
        }
        hub = value
    }

    /// The record as the mock lists it; skips when this mock has no notification log.
    @MainActor private func record(_ id: String) async throws -> [String: Any] {
        var r = URLRequest(url: try XCTUnwrap(URL(string: hub + "/api/v1/assistant/notifications")))
        r.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        let (data, response) = try await URLSession.shared.data(for: r)
        guard (response as? HTTPURLResponse)?.statusCode == 200,
              let list = (try JSONSerialization.jsonObject(with: data) as? [String: Any])?["notifications"] as? [[String: Any]],
              let found = list.first(where: { $0["id"] as? String == id })
        else { throw XCTSkip("this mock hub has no notification log (MOCK_NOTIFICATIONS=1)") }
        return found
    }

    @MainActor private func launch() -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-openChatsFresh", "YES", "-ui.scheme", "system", "-openShellPage", "inbox",
                               "-showInboxHistory", "YES"]
        app.launchPinned(navigation: false)
        return app
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement { app.descendants(matching: .any)[id].firstMatch }

    /// The minute a record's exact time shows (":41"), and the next one: the mock dates its records hours before each
    /// request, so the app's read a moment after the test's may land a minute later.
    private func minutes(_ at: Date) -> [String] {
        [at, at.addingTimeInterval(60)].map { String(format: ":%02d", Calendar.current.component(.minute, from: $0)) }
    }

    /// Elements whose label carries one of `minutes`.
    private func labelled(_ app: XCUIApplication, _ minutes: [String], in query: XCUIElementQuery? = nil) -> XCUIElementQuery {
        (query ?? app.descendants(matching: .any))
            .matching(NSPredicate(format: "label CONTAINS %@ OR label CONTAINS %@", minutes[0], minutes[1]))
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) throws {
        let env = ProcessInfo.processInfo.environment
        let image = app.screenshot()
        let a = XCTAttachment(screenshot: image)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let appearance = env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown"
        try image.pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/history-\(appearance)-\(name).png"))
    }

    /// The row shows a short time ("3 hr. ago"), or none under an earlier day's heading; VoiceOver and the long-press
    /// say the exact one, to the minute.
    @MainActor func testTheExactTimeIsInTheLabelAndTheLongPress() async throws {
        let flight = try await record("ntf_mock_flight")
        let at = try XCTUnwrap(ISO8601DateFormatter().date(from: try XCTUnwrap(flight["at"] as? String)))
        let minute = minutes(at)
        let app = launch()
        let row = element(app, "notifications.row.ntf_mock_flight")
        XCTAssertTrue(row.waitForExistence(timeout: 30), "no flight row:\n\(app.debugDescription)")
        XCTAssertTrue(minute.contains { row.label.contains($0) }, "the row's label has no exact time: \(row.label)")
        try shot(app, "list")

        row.press(forDuration: 1.2)
        let open = app.buttons["notifications.row.source.ntf_mock_flight"].firstMatch
        XCTAssertTrue(open.waitForExistence(timeout: 5), "no long-press menu:\n\(app.debugDescription)")
        let exact = labelled(app, minute)
        XCTAssertGreaterThan(exact.count, 0, "the long-press shows no exact time:\n\(app.debugDescription)")
        try shot(app, "long-press")
    }

    /// Tapping a row shows its details: the exact time, its whole text and the way to where it came from.
    @MainActor func testTappingARowShowsItsDetails() async throws {
        let flight = try await record("ntf_mock_flight")
        let at = try XCTUnwrap(ISO8601DateFormatter().date(from: try XCTUnwrap(flight["at"] as? String)))
        let minute = minutes(at)
        let app = launch()
        let row = element(app, "notifications.row.ntf_mock_flight")
        XCTAssertTrue(row.waitForExistence(timeout: 30), "no flight row:\n\(app.debugDescription)")
        row.tap()
        XCTAssertTrue(element(app, "notifications.details").waitForExistence(timeout: 5), "no details:\n\(app.debugDescription)")
        let exact = labelled(app, minute, in: app.staticTexts)
        XCTAssertGreaterThan(exact.count, 0, "the details show no exact time:\n\(app.debugDescription)")
        if flight["session_id"] != nil || flight["todo_id"] != nil {
            XCTAssertTrue(app.buttons["notifications.details.open"].exists, "no way to where it came from")
        }
        try shot(app, "details")
        app.buttons["sheet-close"].firstMatch.tap()
        XCTAssertTrue(row.waitForExistence(timeout: 5))
    }

    /// An answered card (#23025, MOCK_ANSWERED_VIA=1) is among the records; its details keep the call under Original; the
    /// "All ⌄" menu (the redesign's P4) shows cards alone.
    @MainActor func testAnAnsweredCardAndTheKindMenu() async throws {
        var r = URLRequest(url: try XCTUnwrap(URL(string: hub + "/api/v1/interactions/history?limit=5")))
        r.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        let (data, _) = try await URLSession.shared.data(for: r)
        guard String(decoding: data, as: UTF8.self).contains("ix_via_web") else {
            throw XCTSkip("this mock hub lists no answered cards (MOCK_ANSWERED_VIA=1)")
        }
        let app = launch()
        let card = element(app, "notifications.answer.ix_via_web")
        XCTAssertTrue(card.waitForExistence(timeout: 30), "no answered card:\n\(app.debugDescription)")
        card.tap()
        let raw = element(app, "notifications.details.raw")
        XCTAssertTrue(raw.waitForExistence(timeout: 5), "no Original in the card's details:\n\(app.debugDescription)")
        try shot(app, "card-details")
        app.buttons["sheet-close"].firstMatch.tap()

        let menu = app.buttons["inbox.history.kind"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 5), "no kind menu:\n\(app.debugDescription)")
        menu.tap()
        let cards = app.buttons.matching(NSPredicate(format: "label == %@ OR label == %@ OR label == %@", "Cards", "卡片", "カード")).firstMatch
        XCTAssertTrue(cards.waitForExistence(timeout: 5), "no Cards in the menu:\n\(app.debugDescription)")
        cards.tap()
        XCTAssertTrue(card.waitForExistence(timeout: 5))
        XCTAssertFalse(element(app, "notifications.row.ntf_mock_flight").exists, "a notification shows under Cards")
        try shot(app, "kind-cards")
    }

    /// The pushed result and the run of one task, next to each other, are one line until it is opened.
    @MainActor func testSuccessesInARowFoldAndOpenInPlace() async throws {
        // The mock dates its records hours before now: in the hour after 2 a.m. the two runs fall on two days, and a
        // fold never reaches across midnight.
        var days: Set<Date> = []
        for id in ["ntf_mock_result", "run:r104"] {
            let found = try await record(id)
            let at = try XCTUnwrap(found["at"] as? String)
            days.insert(Calendar.current.startOfDay(for: try XCTUnwrap(ISO8601DateFormatter().date(from: at))))
        }
        guard days.count == 1 else { throw XCTSkip("the mock's two runs fall on two days at this hour") }
        let app = launch()
        let fold = element(app, "notifications.runs.task-r104")
        XCTAssertTrue(fold.waitForExistence(timeout: 30), "no folded line:\n\(app.debugDescription)")
        XCTAssertFalse(element(app, "notifications.row.run:r104").exists)
        try shot(app, "folded")

        fold.tap()
        XCTAssertTrue(element(app, "notifications.row.run:r104").waitForExistence(timeout: 5))
        XCTAssertTrue(element(app, "notifications.row.ntf_mock_result").exists)
        try shot(app, "fold-open")
    }
}
