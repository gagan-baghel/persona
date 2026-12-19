import XCTest

/// Review shots of the cards whose secondary actions moved (#24224): a task decision and a reply draft in the Needs You
/// tray, the write-back card, and an Agent's cards (a question, the tool-loop check, a card its supervisor holds, a
/// permission, a command waiting for input), each closed and with its ⋯ open where it has one. The same file runs against the build before the
/// change, so it finds every control by an identifier both builds have and shoots what is there.
///
///   MOCK_AGENTS=1 MOCK_TASKS=1 MOCK_TASK_DECISION=1 MOCK_DECISIONS=1 MOCK_TODO_ASKS=1 MOCK_HANDOFF_CARD=1
///   MOCK_QUESTION_CANCEL=1 MOCK_COMMAND_INPUT=1 MOCK_AGENT_REVIEW=1 MOCK_CARD_ACTIONS=1 PORT=… python3 scripts/mock/mock_hub.py
///   TEST_RUNNER_PERSONA_CARD_SHOTS_HUB=http://127.0.0.1:… TEST_RUNNER_PERSONA_SHOTS=<dir>
///   TEST_RUNNER_PERSONA_SHOTS_APPEARANCE=light|dark xcodebuild test-without-building … -only-testing:PersonaUITests/CardActionsShots
///
/// The appearance is the simulator's (`simctl ui <udid> appearance`); the app follows the system.
final class CardActionsShots: XCTestCase {
    private var app: XCUIApplication!
    private static let main = "server/b2e4d6f8-0000-4000-8000-000000000001"
    private static let agent = "macbook/a1f3c2d4-0000-4000-8000-000000000002"

    override func setUpWithError() throws {
        continueAfterFailure = true
        guard ProcessInfo.processInfo.environment["PERSONA_CARD_SHOTS_HUB"] != nil,
              ProcessInfo.processInfo.environment["PERSONA_SHOTS"] != nil else {
            throw XCTSkip("needs PERSONA_CARD_SHOTS_HUB and PERSONA_SHOTS (see the class comment)")
        }
    }

    private var hub: String { ProcessInfo.processInfo.environment["PERSONA_CARD_SHOTS_HUB"]! }

    /// `prepare`: mock switches to set after the reset and before the app starts (`/mock/…` paths).
    @MainActor private func launch(_ args: [String], prepare: [String] = []) {
        _ = try? Data(contentsOf: URL(string: hub + "/mock/reset")!)
        for path in prepare { _ = try? Data(contentsOf: URL(string: hub + path)!) }
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-ui.scheme", "system", "-openChatsFresh", "YES", "-ui.questionCardHeight", ""] + args
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let allow = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Allow", "允许"])).firstMatch
        if allow.waitForExistence(timeout: 3) { allow.tap() }
        let ok = springboard.alerts.buttons.matching(NSPredicate(format: "label IN %@", ["OK", "好"])).firstMatch
        if ok.waitForExistence(timeout: 1) { ok.tap() }
    }

    @MainActor private func settle(_ seconds: TimeInterval = 1.2) { RunLoop.current.run(until: Date().addingTimeInterval(seconds)) }

    @MainActor private func shot(_ name: String) {
        let env = ProcessInfo.processInfo.environment
        let look = env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown"
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: env["PERSONA_SHOTS"]!).appending(path: "\(name)-\(look).png"))
    }

    /// Opens the ⋯ `id` when the build has it, shoots it, and closes it again.
    @MainActor private func menuShot(_ menu: XCUIElement, _ name: String) {
        guard menu.exists, menu.isHittable else { return }
        menu.tap()
        settle()
        shot(name)
        // Away from the menu: its dimmed backdrop takes the tap.
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.08)).tap()
        settle(0.6)
    }

    /// Scrolls `area` until `element` can be pressed: down the list first, then back up.
    @MainActor private func reveal(_ element: XCUIElement, in area: XCUIElement) {
        for _ in 0..<8 where !element.isHittable { area.swipeUp(velocity: .slow); settle(0.4) }
        for _ in 0..<12 where !element.isHittable { area.swipeDown(velocity: .slow); settle(0.4) }
    }

    @MainActor private func openTray() -> XCUIElement {
        launch(["-app.tab", "assistant", "-tab", "assistant", "-dev.openChat", "", "-openAssistant", Self.main])
        let needs = app.buttons["action-bar.needs-you"]
        XCTAssertTrue(needs.waitForExistence(timeout: 30), app.debugDescription)
        needs.tap()
        let tray = app.otherElements["action-tray.needs-you"].firstMatch
        XCTAssertTrue(tray.waitForExistence(timeout: 5), app.debugDescription)
        app.expandTrayRows()
        return tray
    }

    /// A task decision in the Needs You tray: Later and Don't handle beside it before, in its ⋯ after.
    @MainActor func testDecisionInTheTray() {
        let tray = openTray()
        let more = tray.buttons["decision.more.todo_task_tests"].firstMatch
        XCTAssertTrue(more.waitForExistence(timeout: 15), app.debugDescription)
        reveal(more, in: tray)
        XCTAssertTrue(more.isHittable, "the decision's ⋯ is out of reach:\n\(app.debugDescription)")
        settle()
        shot("decision")
        menuShot(more, "decision-menu")
    }

    /// A reply draft in the Needs You tray.
    @MainActor func testReplyDraftInTheTray() {
        let tray = openTray()
        let send = tray.buttons["messageCard.send"].firstMatch
        XCTAssertTrue(send.waitForExistence(timeout: 15), app.debugDescription)
        reveal(send, in: tray)
        for _ in 0..<2 { tray.swipeUp(velocity: .slow) } // the card's end, under Send
        settle()
        shot("draft")
        menuShot(tray.buttons["messageCard.more"].firstMatch, "draft-menu")
    }

    /// The write-back card in the main chat.
    @MainActor func testWriteBack() {
        launch(["-app.tab", "assistant", "-tab", "assistant", "-dev.openChat", "", "-openAssistant", Self.main])
        let confirm = app.buttons["handoffCard.confirm"].firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 30), app.debugDescription)
        let collapse = app.buttons["question-dock.collapse"].firstMatch
        if collapse.exists { collapse.tap(); settle() } // the pager steps aside for the chat
        settle()
        shot("writeback")
        menuShot(app.buttons["handoffCard.more"].firstMatch, "writeback-menu")
    }

    /// An independent session review's report past its first lines (MOCK_AGENT_REVIEW): its fold, closed and open.
    @MainActor func testSessionReviewFold() {
        launch(["-app.tab", "chats", "-dev.openChat", "macbook/a1f3c2d4-0000-4000-8000-000000000006", "-tab", "dev",
                "-openAgentsFresh", "YES"], prepare: ["/mock/agent-review?reset=1", "/mock/agent-review?state=card"])
        let report = app.descendants(matching: .any)["session-review-card.report"].firstMatch
        XCTAssertTrue(report.waitForExistence(timeout: 30), app.debugDescription)
        settle(2)
        shot("session-review")
        let toggle = app.buttons["session-review-card.toggle"].firstMatch
        guard toggle.exists, toggle.isHittable else { return }
        toggle.tap()
        settle()
        shot("session-review-open")
    }

    /// A command waiting for typed input (MOCK_COMMAND_INPUT): handed back from the ⋯ before, under the body after.
    @MainActor func testCommandInput() {
        launch(["-app.tab", "chats", "-dev.openChat", "macbook/c0de0000-0000-4000-8000-000000014527", "-tab", "dev",
                "-openAgentsFresh", "YES"])
        let prompt = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "authorization code")).firstMatch
        XCTAssertTrue(prompt.waitForExistence(timeout: 30), app.debugDescription)
        settle(2)
        shot("command-input")
        let cards = app.scrollViews["pending-cards"].firstMatch
        for n in 1...2 where cards.exists {
            let from = cards.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.2))
            from.press(forDuration: 0.05, thenDragTo: from.withOffset(CGVector(dx: 0, dy: -120)))
            settle()
            shot("command-input-\(n)")
        }
        let menus = app.buttons.matching(identifier: "interaction-menu").allElementsBoundByIndex
        if let menu = menus.first(where: { $0.isHittable }) { menuShot(menu, "command-input-menu") }
    }

    /// The network tests' Agent: its question (hand back, Skip), the tool-loop check, the card its supervisor holds and a
    /// build approval, as its chat stacks them.
    @MainActor func testAgentCards() {
        launch(["-app.tab", "chats", "-dev.openChat", Self.agent, "-tab", "dev", "-openAgentsFresh", "YES"])
        let question = app.staticTexts["网络层的测试用哪个框架？"].firstMatch
        XCTAssertTrue(question.waitForExistence(timeout: 30), app.debugDescription)
        settle(2)
        shot("agent-question")
        let cards = app.scrollViews["pending-cards"].firstMatch
        for n in 1...6 where cards.exists {
            // Dragged from the stack's upper part, a little at a time: a swipe over a card's own form scrolls that form.
            // The same steps on both builds, so each shot has its counterpart.
            let from = cards.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.2))
            from.press(forDuration: 0.05, thenDragTo: from.withOffset(CGVector(dx: 0, dy: -90)))
            settle()
            shot("agent-cards-\(n)")
        }
        let menus = app.buttons.matching(identifier: "interaction-menu").allElementsBoundByIndex
        if let menu = menus.first(where: { $0.isHittable }) { menuShot(menu, "agent-question-menu") }
    }
}
