import XCTest

/// A task decision's Other… unfolds a field in the card (#24485, the web's #23364): focused as it opens, put away again
/// empty, and Send records the answer in its place. Against the task decision mock hub:
///   MOCK_TASKS=1 MOCK_TASK_DECISION=1 MOCK_DECISIONS=1 MOCK_TODO_ASKS=1 PORT=… python3 scripts/mock/mock_hub.py
///   TEST_RUNNER_PERSONA_DECISION_HUB=http://127.0.0.1:… xcodebuild test-without-building … -only-testing:PersonaUITests/DecisionReplyUITests
/// With PERSONA_SHOTS set it writes its screens there (PERSONA_SHOTS_APPEARANCE names the appearance).
final class DecisionReplyUITests: XCTestCase {
    private var app: XCUIApplication!
    private static let main = "server/b2e4d6f8-0000-4000-8000-000000000001"
    private static let todo = "todo_task_tests"

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard ProcessInfo.processInfo.environment["PERSONA_DECISION_HUB"] != nil else {
            throw XCTSkip("needs PERSONA_DECISION_HUB (see the class comment)")
        }
    }

    private var hub: String { ProcessInfo.processInfo.environment["PERSONA_DECISION_HUB"]! }

    @MainActor private func launch() -> XCUIElement {
        _ = try? Data(contentsOf: URL(string: hub + "/mock/reset")!)
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-ui.scheme", "system", "-app.tab", "assistant", "-tab", "assistant",
                               "-dev.openChat", "", "-openAssistant", Self.main]
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let allow = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Allow", "允许"])).firstMatch
        if allow.waitForExistence(timeout: 3) { allow.tap() }
        let needs = app.buttons["action-bar.needs-you"]
        XCTAssertTrue(needs.waitForExistence(timeout: 30), app.debugDescription)
        needs.tap()
        let tray = app.otherElements["action-tray.needs-you"].firstMatch
        XCTAssertTrue(tray.waitForExistence(timeout: 5), app.debugDescription)
        app.expandTrayRows()
        return tray
    }

    @MainActor private func settle(_ seconds: TimeInterval = 1) { RunLoop.current.run(until: Date().addingTimeInterval(seconds)) }

    /// Scrolls the tray until `element` can be pressed: down the list first, then back up.
    @MainActor private func reveal(_ element: XCUIElement, in tray: XCUIElement) {
        for _ in 0..<8 where !element.isHittable { tray.swipeUp(velocity: .slow); settle(0.4) }
        for _ in 0..<12 where !element.isHittable { tray.swipeDown(velocity: .slow); settle(0.4) }
    }

    @MainActor private func shot(_ name: String) {
        let env = ProcessInfo.processInfo.environment
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        guard let dir = env["PERSONA_SHOTS"] else { return }
        try? app.screenshot().pngRepresentation.write(
            to: URL(fileURLWithPath: dir).appending(path: "\(name)-\(env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown").png"))
    }

    @MainActor func testOtherOpensAFieldThatSendsInTheCard() {
        let tray = launch()
        let other = tray.buttons["decision.other.\(Self.todo)"].firstMatch
        XCTAssertTrue(other.waitForExistence(timeout: 15), app.debugDescription)
        reveal(other, in: tray)
        settle()
        shot("reply-folded")
        other.tap()
        let field = app.descendants(matching: .any)["decision.reply.field.\(Self.todo)"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 5), "Other… did not open the field:\n\(app.debugDescription)")
        XCTAssertFalse(other.exists, "Other… stays beside its open field")
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "the field did not take the focus")
        XCTAssertFalse(app.navigationBars.staticTexts["补齐网络层的单元测试"].exists, "Other… opened the task")
        field.typeText("先合入，review 的意见下个 PR 再改")
        settle()
        shot("reply-typed")
        let send = app.buttons["decision.reply.send.\(Self.todo)"].firstMatch
        XCTAssertTrue(send.isEnabled)
        send.tap()
        let done = app.descendants(matching: .any)["decision.reply.done.\(Self.todo)"].firstMatch
        XCTAssertTrue(done.waitForExistence(timeout: 10), "no receipt:\n\(app.debugDescription)")
        XCTAssertEqual(done.label, "已记录回复。")
        settle()
        shot("reply-sent")
    }

    /// A hardware keyboard's Escape (the web's, #23364): an empty field goes away again, Other… comes back; with words
    /// typed it only lets go of the focus, and the words stay. Only with a hardware keyboard (PERSONA_HARDWARE_KEYBOARD=1,
    /// an iPad with one, or a simulator with Connect Hardware Keyboard on): while the software keyboard is up the
    /// simulator delivers no Escape to the app (the field stayed focused, #24485). `DecisionReplyTests` holds what
    /// Escape and a lost focus do to the field either way.
    @MainActor func testEscapePutsAnEmptyFieldAwayAndKeepsTypedWords() throws {
        guard ProcessInfo.processInfo.environment["PERSONA_HARDWARE_KEYBOARD"] == "1" else {
            throw XCTSkip("the simulator's software keyboard does not deliver Escape to the app; set PERSONA_HARDWARE_KEYBOARD=1 with a hardware keyboard connected")
        }
        let tray = launch()
        let other = tray.buttons["decision.other.\(Self.todo)"].firstMatch
        XCTAssertTrue(other.waitForExistence(timeout: 15), app.debugDescription)
        reveal(other, in: tray)
        other.tap()
        let field = app.descendants(matching: .any)["decision.reply.field.\(Self.todo)"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 5), app.debugDescription)
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        app.typeKey(XCUIKeyboardKey.escape.rawValue, modifierFlags: [])
        XCTAssertTrue(field.waitForNonExistence(timeout: 5), "Escape left the empty field open")
        XCTAssertTrue(other.waitForExistence(timeout: 5), "Other… did not come back")
        other.tap()
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.typeText("等 review")
        app.typeKey(XCUIKeyboardKey.escape.rawValue, modifierFlags: [])
        settle()
        XCTAssertTrue(field.exists, "Escape put away typed words")
        XCTAssertEqual(field.value as? String, "等 review")
        XCTAssertFalse(other.exists, "Other… is back beside a field with words in it")
    }
}
