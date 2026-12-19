import XCTest

/// A message Claude Code held on the computer, as its own card (#25971; the web's `HeldMessageCard`, #25941), on the
/// review agent's chat against scripts/mock/mock_hub.py's `MOCK_SCREEN_HELD` (scripts/mock/screen_held_mock.py), one
/// hub per state: `after` (PERSONA_HELD_HUB), `unknown` (PERSONA_HELD_UNKNOWN_HUB), `nokeys`
/// (PERSONA_HELD_NOKEYS_HUB) and `before` (PERSONA_HELD_BEFORE_HUB, shots only). `/mock/reset` puts the card back,
/// unanswered, so each test starts from it. Deliver and Don't Deliver send the dialog's own keys; with no keys only hand
/// back is left. `testShots` asserts nothing, so it also takes the "before" pictures on a build from before #25971: each
/// state there is in each look of PERSONA_LOOKS (`light,dark`) at each size of PERSONA_SIZES (`L,XXXL`, the largest the
/// app's UI goes to), kept as `held-<state>-<look>-<size>.png` in PERSONA_SHOTS.
final class HeldMessageCardTests: XCTestCase {
    @MainActor private var app: XCUIApplication!
    private let env = ProcessInfo.processInfo.environment
    private let review = "a1f3c2d4-0000-4000-8000-000000000006"
    private let cardID = "scr_macbook_review_5d1e0c7b2a90"

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("iPhone only") }
    }

    override func tearDown() {
        XCUIDevice.shared.appearance = .light
        super.tearDown()
    }

    /// Deliver sends the deliver key, after the whole message was read in its sheet.
    @MainActor func testDeliverSendsItsKey() async throws {
        let hub = try UITestHub.url("PERSONA_HELD_HUB", flags: "MOCK_SCREEN_HELD=after")
        try await launch(hub)
        defer { app.terminate() }
        XCTAssertEqual(title.label, "发布指挥 发来一条消息，电脑上的 Claude 先扣下了")
        XCTAssertTrue(app.descendants(matching: .any)["held-from"].exists, "no sender line:\n\(app.debugDescription)")
        XCTAssertTrue(app.descendants(matching: .any)["held-why"].exists, "no reason line")
        XCTAssertFalse(app.staticTexts["其他回答…"].exists, "a typed answer on a held message")
        let more = app.buttons["held-text.expand"]
        XCTAssertTrue(more.waitForExistence(timeout: 5), "the message did not fold:\n\(app.debugDescription)")
        more.tap()
        XCTAssertTrue(app.navigationBars["消息"].waitForExistence(timeout: 5), "no sheet with the whole message:\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "我们下午一起过一遍")).firstMatch.exists,
                      "the sheet lacks the message's end")
        app.buttons["sheet-close"].tap()
        let deliver = app.buttons["held-deliver"]
        XCTAssertTrue(deliver.waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["held-deny"].exists)
        deliver.tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 10), "the card stayed after Deliver")
        let answers = try await resolved(at: hub)
        XCTAssertEqual(answers.count, 1)
        XCTAssertEqual(answers.first?["option"] as? String, "2", "Deliver sends the dialog's deliver key")
    }

    /// No sender kept: the title and the reason without a name, no sender line; Don't Deliver sends the deny key.
    @MainActor func testDontDeliverWithTheSenderUnknown() async throws {
        let hub = try UITestHub.url("PERSONA_HELD_UNKNOWN_HUB", flags: "MOCK_SCREEN_HELD=unknown")
        try await launch(hub)
        defer { app.terminate() }
        XCTAssertEqual(title.label, "电脑上的 Claude 扣下了一条消息")
        XCTAssertFalse(app.descendants(matching: .any)["held-from"].exists, "a sender line with no sender")
        let why = app.descendants(matching: .any)["held-why"]
        XCTAssertTrue(why.exists && why.label.contains("发件方"), "the reason names no one:\n\(app.debugDescription)")
        let deny = app.buttons["held-deny"]
        XCTAssertTrue(deny.waitForExistence(timeout: 5), "no Don't Deliver:\n\(app.debugDescription)")
        deny.tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 10), "the card stayed after Don't Deliver")
        let answers = try await resolved(at: hub)
        XCTAssertEqual(answers.first?["option"] as? String, "1", "Don't Deliver sends the dialog's deny key")
    }

    /// No keys worked out: no Deliver or Don't Deliver, a line sending the owner to the computer, and hand back.
    @MainActor func testNoKeysLeavesItToTheComputer() async throws {
        let hub = try UITestHub.url("PERSONA_HELD_NOKEYS_HUB", flags: "MOCK_SCREEN_HELD=nokeys")
        try await launch(hub)
        defer { app.terminate() }
        XCTAssertTrue(app.staticTexts["held-no-keys"].exists, "no line pointing to the computer:\n\(app.debugDescription)")
        XCTAssertFalse(app.buttons["held-deliver"].exists || app.buttons["held-deny"].exists, "choices without keys")
        let back = app.buttons["interaction-handback"]
        XCTAssertTrue(back.waitForExistence(timeout: 5), "no hand back:\n\(app.debugDescription)")
        back.tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 10), "the card stayed after hand back")
        let answers = try await resolved(at: hub)
        XCTAssertEqual(answers.first?["dismiss"] as? Bool, true)
    }

    /// Every state, in each look and size; also the card in Beautiful UI and the whole message's sheet.
    @MainActor func testShots() async throws {
        let states = try [("before", UITestHub.url("PERSONA_HELD_BEFORE_HUB", flags: "MOCK_SCREEN_HELD=before")),
                          ("after", UITestHub.url("PERSONA_HELD_HUB", flags: "MOCK_SCREEN_HELD=after")),
                          ("unknown", UITestHub.url("PERSONA_HELD_UNKNOWN_HUB", flags: "MOCK_SCREEN_HELD=unknown")),
                          ("nokeys", UITestHub.url("PERSONA_HELD_NOKEYS_HUB", flags: "MOCK_SCREEN_HELD=nokeys"))]
        for (state, hub) in states {
            for look in (env["PERSONA_LOOKS"] ?? "light,dark").split(separator: ",").map(String.init) {
                for size in (env["PERSONA_SIZES"] ?? "L,XXXL").split(separator: ",").map(String.init) {
                    try await launch(hub, look: look, size: size, strict: false)
                    sleep(1)
                    shot("\(state)-\(look)-\(size)")
                    let more = app.buttons["held-text.expand"]
                    if state == "after", size == "L", more.exists, more.isHittable {
                        more.tap()
                        sleep(1)
                        shot("sheet-\(look)-\(size)")
                    }
                }
            }
            if state == "after" {
                try await launch(hub, style: "beautiful", strict: false)
                sleep(1)
                shot("after-beautiful-light-L")
            }
        }
        app?.terminate()
    }

    @MainActor private var title: XCUIElement { app.staticTexts["held-title"] }

    /// The review agent's chat with the held card over its composer, from a reset hub. `strict`: the card must be the
    /// held one (false: any card, for the "before" pictures).
    @MainActor private func launch(_ hub: String, look: String = "light", size: String = "L", style: String? = nil, strict: Bool = true) async throws {
        app?.terminate()
        _ = try await URLSession.shared.data(from: URL(string: hub + "/mock/reset")!)
        XCUIDevice.shared.appearance = look == "dark" ? .dark : .light
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // `-ui.scheme system`: the app follows the simulator's look and keeps its icon, so no icon notice comes over it.
        app.launchArguments = ["-pairURL", pair, "-openSession", "macbook/" + review, "-ui.scheme", "system",
                               "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            + (style.map { ["-ui.style", $0] } ?? [])
            + (size == "L" ? [] : ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategory" + size])
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let deny = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Don’t Allow", "Don't Allow", "不允许"])).firstMatch
        if deny.waitForExistence(timeout: 3) { deny.tap() }
        if strict {
            XCTAssertTrue(title.waitForExistence(timeout: 30), "no held card:\n\(app.debugDescription)")
        } else {
            _ = title.waitForExistence(timeout: 20) || app.buttons["interaction-handback"].waitForExistence(timeout: 10)
        }
    }

    /// The answers the hub took for the held card, oldest first.
    private func resolved(at hub: String) async throws -> [[String: Any]] {
        let (data, _) = try await URLSession.shared.data(from: URL(string: hub + "/mock/resolved")!)
        let body = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        return ((body?["resolved"] as? [[String: Any]]) ?? []).filter { $0["id"] as? String == cardID }
            .compactMap { $0["resolution"] as? [String: Any] }
    }

    @MainActor private func shot(_ name: String) {
        let s = app.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = env["PERSONA_SHOTS"] {
            try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("held-\(name).png"))
        }
    }
}
