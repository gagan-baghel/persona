import XCTest

/// The progress card's sort (#25910; the hub's #25904): "Let Persona sort these N" in its "New tasks and unsure sorting"
/// section hands what waits to be sorted to the main chat. The hub takes it with no answer record (`{"ok": true}`) and
/// draws the card again with a loading line, so the card is never locked as answered; a hand-off that failed (503
/// `hand_off_failed`) says the hub's words and keeps the button. "Persona sorted N" opens the sort record, where each
/// row's menu has Undo (asked first for a task Persona created), sent with the page it is on; a 409 `task_started`
/// says the hub's words. Against scripts/mock/assistant_views_hub.py (PERSONA_MOCK_HUB, `/mock/views/pin-sort`).
/// `testShots` asserts nothing, so it also takes the "before" pictures on a build from before #25910: each look in
/// PERSONA_LOOKS (`light,dark`) at each size in PERSONA_SIZES (`L,XXXL`, the largest the app's UI goes to), kept as
/// `sort-<shot>-<look>-<size>.png` in PERSONA_SHOTS.
final class AssistantSortCardUITests: XCTestCase {
    @MainActor private var app: XCUIApplication!
    private let env = ProcessInfo.processInfo.environment

    override func setUpWithError() throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("iPhone only") }
    }

    override func tearDown() {
        XCUIDevice.shared.appearance = .light
        super.tearDown()
    }

    private func mock() throws -> URL {
        guard let raw = env["PERSONA_MOCK_HUB"], let url = URL(string: raw), url.scheme == "http", url.host == "127.0.0.1" else {
            throw XCTSkip("needs the dedicated loopback assistant_views_hub.py fixture (PERSONA_MOCK_HUB)")
        }
        return url
    }

    private func post(_ path: String, at hub: URL) async throws {
        var request = URLRequest(url: hub.appendingPathComponent(path))
        request.httpMethod = "POST"
        let (_, response) = try await URLSession.shared.data(for: request)
        XCTAssertEqual((response as? HTTPURLResponse)?.statusCode, 200, path)
    }

    /// The sort and Undo actions the mock took, in order, each with the page it named.
    private func sent(at hub: URL) async throws -> [(action: String, page: String?)] {
        let (data, _) = try await URLSession.shared.data(from: hub.appendingPathComponent("mock/views/sorted"))
        let body = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        return ((body?["sent"] as? [[String: Any]]) ?? []).map { ($0["action"] as? String ?? "", $0["page"] as? String) }
    }

    private func waitForSocket(at hub: URL) async throws {
        for _ in 0..<50 {
            let (data, _) = try await URLSession.shared.data(from: hub.appendingPathComponent("mock/views/status"))
            if let response = try JSONSerialization.jsonObject(with: data) as? [String: Int], (response["connected"] ?? 0) > 0 { return }
            try await Task.sleep(for: .milliseconds(200))
        }
        throw NSError(domain: "AssistantSortCardUITests", code: 1, userInfo: [NSLocalizedDescriptionKey: "the app never connected"])
    }

    @MainActor private func launch(_ hub: URL, look: String = "light", size: String = "L") async throws {
        app?.terminate()
        try await post("mock/views/reset", at: hub)
        XCUIDevice.shared.appearance = look == "dark" ? .dark : .light
        app = XCUIApplication()
        let paired = "persona://pair?url=" + hub.absoluteString.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // `-ui.scheme system`: the app follows the simulator's look and keeps its icon, so no icon notice comes over it.
        app.launchArguments = ["-pairURL", paired, "-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001", "-app.tab", "assistant",
                               "-ui.scheme", "system", "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            + (size == "L" ? [] : ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategory" + size])
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let deny = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Don’t Allow", "Don't Allow", "不允许"])).firstMatch
        if deny.waitForExistence(timeout: 3) { deny.tap() }
        XCTAssertTrue(app.otherElements["assistant-view-card"].waitForExistence(timeout: 30), "the live card was not shown")
        try await waitForSocket(at: hub)
        try await post("mock/views/pin-sort", at: hub)
        let entry = app.buttons["action-bar.summary"]
        XCTAssertTrue(entry.waitForExistence(timeout: 15), "no Summary entry:\n\(app.debugDescription)")
        entry.tap()
        XCTAssertTrue(tray.waitForExistence(timeout: 5), "the Summary tray did not open:\n\(app.debugDescription)")
    }

    @MainActor private var tray: XCUIElement { app.otherElements["action-tray.summary"] }
    @MainActor private var sortButton: XCUIElement { app.buttons["plugin-ui-action-sort"] }
    /// The loading line's words (its id is on its spinner too).
    @MainActor private var loading: XCUIElement { app.staticTexts.matching(identifier: "plugin-ui-loading").firstMatch }
    @MainActor private var recordRow: XCUIElement { app.buttons["plugin-ui-action-record"] }

    @MainActor private func text(_ words: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", words)).firstMatch
    }

    /// Up the tray's card until `element` is clear in it (the sort section is the card's last).
    @MainActor private func reveal(_ element: XCUIElement) {
        let window = app.windows.firstMatch.frame
        for _ in 0..<8 where !(element.exists && element.isHittable && element.frame.maxY < window.maxY - 120) {
            let from = tray.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.7))
            from.press(forDuration: 0.05, thenDragTo: from.withOffset(CGVector(dx: 0, dy: -160)), withVelocity: .slow,
                       thenHoldForDuration: 0.3)
        }
    }

    /// The menu of the record row titled `title` (a long press), and its Undo.
    @MainActor private func undo(_ title: String, id: String) -> XCUIElement {
        let row = text(title)
        reveal(row)
        row.press(forDuration: 1.0)
        return app.buttons["plugin-ui-row-action-" + id]
    }

    @MainActor private func shot(_ name: String) {
        let screenshot = app.screenshot()
        let attachment = XCTAttachment(screenshot: screenshot)
        attachment.name = "sort \(name)"
        attachment.lifetime = .keepAlways
        add(attachment)
        if let dir = env["PERSONA_SHOTS"] {
            try? screenshot.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("sort-\(name).png"))
        }
    }

    /// The section with its button, after the press, the record page and a row's menu, in each look and size.
    @MainActor func testShots() async throws {
        continueAfterFailure = true
        let hub = try mock()
        for look in (env["PERSONA_LOOKS"] ?? "light,dark").split(separator: ",").map(String.init) {
            for size in (env["PERSONA_SIZES"] ?? "L,XXXL").split(separator: ",").map(String.init) {
                try await launch(hub, look: look, size: size)
                let tag = "\(look)-\(size)"
                _ = sortButton.waitForExistence(timeout: 10)
                reveal(sortButton)
                sleep(1)
                shot("button-\(tag)")
                if sortButton.exists && sortButton.isHittable {
                    sortButton.tap()
                    _ = loading.waitForExistence(timeout: 10)
                    sleep(2)
                    shot("sorting-\(tag)")
                }
                reveal(recordRow)
                if recordRow.exists && recordRow.isHittable {
                    recordRow.tap()
                    sleep(2)
                    shot("record-\(tag)")
                    let menu = undo("问一下报销进度", id: "undo:e2")
                    _ = menu.waitForExistence(timeout: 5)
                    sleep(1)
                    shot("menu-\(tag)")
                }
                app.terminate()
            }
        }
    }

    /// The sort is sent and the card stays answerable: the loading line takes the button's place, no "isn't confirmed"
    /// lock; a failed hand-off says the hub's words and keeps the button, which works the next time.
    @MainActor func testTheSortIsSentAndTheCardStaysAnswerable() async throws {
        continueAfterFailure = false
        let hub = try mock()
        try await launch(hub)
        defer { app.terminate() }
        XCTAssertTrue(sortButton.waitForExistence(timeout: 10), "no sort button:\n\(app.debugDescription)")
        reveal(sortButton)
        try await post("mock/views/sort-fail", at: hub)
        sortButton.tap()
        XCTAssertTrue(text("没能交给主对话").waitForExistence(timeout: 10), "the hub's words on a failed hand-off:\n\(app.debugDescription)")
        XCTAssertTrue(sortButton.exists && sortButton.isEnabled, "the button stays after a failed hand-off")
        XCTAssertFalse(app.buttons["assistant-view-retry"].exists, "held as a submission whose result is unknown")
        sleep(3) // the toast goes
        sortButton.tap()
        XCTAssertTrue(loading.waitForExistence(timeout: 10), "no loading line while Persona sorts:\n\(app.debugDescription)")
        XCTAssertTrue(loading.label.contains("Persona 正在整理这 3 条"), loading.label)
        XCTAssertFalse(app.buttons["assistant-view-retry"].exists, "the card is locked as unconfirmed")
        XCTAssertFalse(app.buttons["assistant-view-answer"].exists, "the card says it was answered")
        let actions = try await sent(at: hub).map(\.action)
        XCTAssertEqual(actions, ["sort", "sort"])
    }

    /// The record's rows: Undo in a row's menu is sent with the record's page, asked first for a task Persona created,
    /// and the hub's words come back when that task has started.
    @MainActor func testUndoInARecordRowsMenuIsSentWithItsPage() async throws {
        continueAfterFailure = false
        let hub = try mock()
        try await launch(hub)
        defer { app.terminate() }
        XCTAssertTrue(recordRow.waitForExistence(timeout: 10), "no record row:\n\(app.debugDescription)")
        reveal(recordRow)
        recordRow.tap()
        let plain = undo("问一下报销进度", id: "undo:e2")
        XCTAssertTrue(plain.waitForExistence(timeout: 5), "no Undo in the row's menu:\n\(app.debugDescription)")
        plain.tap()
        XCTAssertTrue(text("问一下报销进度").waitForNonExistence(timeout: 10), "the undone row stays on the record")
        var actions = try await sent(at: hub)
        XCTAssertEqual(actions.map(\.action), ["undo:e2"])
        XCTAssertEqual(actions.first?.page, "sort_record", "Undo names the page it is on")

        try await post("mock/views/undo-started", at: hub)
        let created = undo("整理会议纪要", id: "undo:e1")
        XCTAssertTrue(created.waitForExistence(timeout: 5))
        created.tap()
        let confirm = app.alerts.firstMatch.buttons["assistant-view-confirm"].firstMatch // an alert's button is listed twice
        XCTAssertTrue(confirm.waitForExistence(timeout: 5), "Undo of a created task is not asked first:\n\(app.debugDescription)")
        actions = try await sent(at: hub)
        XCTAssertEqual(actions.count, 1, "sent before the owner confirmed")
        confirm.tap()
        XCTAssertTrue(text("已经有人在做了").waitForExistence(timeout: 10), "the hub's words on task_started:\n\(app.debugDescription)")
        actions = try await sent(at: hub)
        XCTAssertEqual(actions.map(\.action), ["undo:e2", "undo:e1"])
    }
}
