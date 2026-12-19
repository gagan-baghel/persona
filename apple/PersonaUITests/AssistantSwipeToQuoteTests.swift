import XCTest

/// Swipe-to-quote on the Assistant root (#26355), against the synthetic morning brief in scripts/mock/mock_hub.py.
/// TEST_RUNNER_PERSONA_SHOTS saves the Tab Bar swipe result, with TEST_RUNNER_PERSONA_SHOTS_APPEARANCE=light or dark.
final class AssistantSwipeToQuoteTests: XCTestCase {
    private var app: XCUIApplication!
    private let session = "server/b2e4d6f8-0000-4000-8000-000000000002"
    private let answer = "早上好！今天 2 个会议，3 封邮件需要回复。"
    private let question = "⏰ 早报"

    @MainActor private func launch(layout: String? = nil, appearance: String = "light") throws {
        continueAfterFailure = false
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .phone, "iPhone navigation layouts")
        let hub = try UITestHub.url()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-openAssistant", session, "-dev.openChat", "",
                               "-shell.tabs.noticeSeen", "YES", "-probes", "YES", "-ui.scheme", appearance]
        if let layout { app.launchArguments += ["-app.navigation", layout] }
        app.launchPinned(navigation: false)
        XCTAssertTrue(element("shell-composer-field").waitForExistence(timeout: 20))
        if quotes.exists {
            quotes.buttons.firstMatch.tap()
            XCTAssertTrue(quotes.waitForNonExistence(timeout: 5))
        }
    }

    @MainActor private func element(_ id: String) -> XCUIElement { app.descendants(matching: .any)[id].firstMatch }
    @MainActor private var quotes: XCUIElement { element("composer.quotes") }
    @MainActor private var drawer: XCUIElement { element("assistant-sidebar") }
    @MainActor private var keyboard: XCUIElement { app.keyboards.firstMatch }

    @MainActor private func replyPoint() -> CGPoint {
        let reply = app.staticTexts[answer].firstMatch
        let user = app.staticTexts[question].firstMatch
        XCTAssertTrue(reply.waitForExistence(timeout: 15))
        XCTAssertTrue(user.waitForExistence(timeout: 5))
        let frame = reply.frame
        let window = app.windows.firstMatch.frame
        // Like the Agents quote test, account for the inverted transcript when XCTest reports inverted row frames.
        let inverted = user.frame.minY > frame.minY || !window.contains(CGPoint(x: frame.midX, y: frame.midY))
        return CGPoint(x: frame.midX, y: inverted ? window.height - frame.midY : frame.midY)
    }

    @MainActor private func drag(from point: CGPoint, dx: CGFloat) {
        let start = app.windows.firstMatch.coordinate(withNormalizedOffset: .zero)
            .withOffset(CGVector(dx: point.x, dy: point.y))
        start.press(forDuration: 0.05, thenDragTo: start.withOffset(CGVector(dx: dx, dy: 0)),
                    withVelocity: .default, thenHoldForDuration: 0.15)
    }

    @MainActor private func swipeReply() {
        drag(from: replyPoint(), dx: -110)
    }

    @MainActor private func checkQuoted(appearance: String? = nil) throws {
        let hasPreview = quotes.waitForExistence(timeout: 5)
        let isFocused = keyboard.waitForExistence(timeout: 5)
        if let appearance, let directory = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            let screenshot = XCUIScreen.main.screenshot()
            let url = URL(fileURLWithPath: directory).appendingPathComponent("assistant-swipe-quote-\(appearance).png")
            try screenshot.pngRepresentation.write(to: url)
        }
        XCTAssertTrue(hasPreview, "a left swipe on the Assistant reply should add its quote")
        XCTAssertTrue(isFocused, "quoting should focus the composer")
        XCTAssertTrue(quotes.staticTexts[answer].exists, "the preview should contain the quoted reply")
        XCTAssertFalse(drawer.exists, "quoting should keep the drawer closed")
    }

    @MainActor func testTabBarLeftSwipeQuotesAndFocusesComposer() throws {
        let appearance = ProcessInfo.processInfo.environment["PERSONA_SHOTS_APPEARANCE"] ?? "light"
        try launch(layout: "tabs", appearance: appearance)
        swipeReply()
        try checkQuoted(appearance: appearance)
        let snippet = quotes.staticTexts[answer].firstMatch
        let close = quotes.buttons.firstMatch
        XCTAssertTrue(close.isHittable)
        XCTAssertGreaterThan(close.frame.midX, snippet.frame.midX)
        XCTAssertEqual(close.frame.midY, snippet.frame.midY, accuracy: 4, "the reply preview spans more than one line")
        XCTAssertLessThanOrEqual(quotes.frame.maxY, element("shell-composer-field").frame.minY + 1)
        close.tap()
        XCTAssertTrue(quotes.waitForNonExistence(timeout: 5))
        XCTAssertTrue(keyboard.exists, "removing the preview should keep the composer focused")
    }

    @MainActor func testIdleCapsuleSwapsSpeechForSendAndBack() throws {
        try launch(layout: "tabs")
        let field = element("shell-composer-field")
        let add = element("shell-composer-add")
        let send = app.buttons["shell-composer-send"].firstMatch
        let speech = [element("shell-composer-mic"), element("shell-composer-voice")].filter(\.exists)
        XCTAssertEqual(speech.count, 1, "the empty capsule should offer one speech control")
        let trailing = try XCTUnwrap(speech.first)
        XCTAssertTrue(add.isHittable && trailing.isHittable)
        XCTAssertLessThan(add.frame.midX, field.frame.midX)
        XCTAssertLessThan(field.frame.midX, trailing.frame.midX)
        XCTAssertTrue(trailing.frame.minY...trailing.frame.maxY ~= field.frame.midY, "the speech control is outside the input line")
        XCTAssertFalse(send.exists)

        field.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        let draft = "Plan a picnic"
        field.typeText(draft)
        XCTAssertEqual(field.value as? String, draft)
        XCTAssertTrue(send.waitForExistence(timeout: 5) && send.isEnabled)
        XCTAssertGreaterThan(send.frame.midX, field.frame.midX)
        XCTAssertLessThanOrEqual(send.frame.maxY, keyboard.frame.minY + 1, "the keyboard covers Send")

        field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: draft.count))
        XCTAssertTrue(send.waitForNonExistence(timeout: 5))
        element("shell-composer-dismiss-keyboard").tapCenter()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5))
        XCTAssertTrue(trailing.waitForExistence(timeout: 5) && trailing.isHittable)

        field.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        field.typeText(draft)
        XCTAssertTrue(send.waitForExistence(timeout: 5) && send.isEnabled)
        // XCTest's default hit point can fall outside the circular control (see TapCenter).
        send.tapCenter()
        XCTAssertTrue(app.staticTexts[draft].firstMatch.waitForExistence(timeout: 5), "Send did not submit the draft")
    }

    @MainActor func testTabBarDrawerOwnsOnlyRightwardEdgeDrags() throws {
        try launch(layout: "tabs")
        let y = replyPoint().y
        drag(from: CGPoint(x: 43, y: y), dx: -38)
        XCTAssertFalse(drawer.exists)
        XCTAssertFalse(quotes.exists)
        drag(from: CGPoint(x: 45, y: y), dx: 180)
        XCTAssertFalse(drawer.exists, "a drag just outside the edge should stay in the chat")
        drag(from: CGPoint(x: 43, y: y), dx: 180)
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "a drag inside the 44-point edge should open the drawer")
        XCTAssertFalse(quotes.exists)
        XCTAssertFalse(keyboard.exists)
        element("assistant-drawer-close").tap()
        XCTAssertTrue(drawer.waitForNonExistence(timeout: 5))
        swipeReply()
        try checkQuoted()
    }

    @MainActor func testChangingNavigationUpdatesTheSameAssistantChat() throws {
        try launch()
        pickLayout("tabs")
        swipeReply()
        try checkQuoted()
        quotes.buttons.firstMatch.tap()
        XCTAssertTrue(quotes.waitForNonExistence(timeout: 5))
        app.buttons["shell-composer-dismiss-keyboard"].firstMatch.tap()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5))

        pickLayout("separate")
        swipeReply()
        XCTAssertTrue(app.waitAgentsDrawn(true), "Separate should page to Agents: \(app.shellTrace)")
        XCTAssertFalse(quotes.exists)
        XCTAssertFalse(keyboard.exists)
        ShellFinger(app).switchTo(agents: false, "return to the same Assistant chat")

        pickLayout("sidebar")
        drag(from: replyPoint(), dx: 180)
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "a right swipe on a reply should still open the Merged drawer")
        XCTAssertFalse(quotes.exists)
        element("assistant-drawer-close").tap()
        XCTAssertTrue(drawer.waitForNonExistence(timeout: 5))
        swipeReply()
        try checkQuoted()
    }

    @MainActor private func pickLayout(_ layout: String) {
        let menu = element("assistant-sidebar-button")
        XCTAssertTrue(menu.waitForExistence(timeout: 10))
        menu.tap()
        let settings = app.drawerSettingsButton
        XCTAssertTrue(settings.waitForExistence(timeout: 5))
        settings.tapCenter()
        let appearance = app.settingsEntry("settings-appearance")
        XCTAssertTrue(appearance.waitForExistence(timeout: 10))
        appearance.tap()
        let navigation = element("settings-navigation")
        XCTAssertTrue(navigation.waitForExistence(timeout: 5))
        for _ in 0..<6 where !navigation.isHittable { app.swipeUp(velocity: .slow) }
        navigation.tap()
        let choice = element("navigation-layout-\(layout)")
        XCTAssertTrue(choice.waitForExistence(timeout: 5))
        choice.tap()
        let selected = NSPredicate { _, _ in choice.exists && choice.isSelected }
        XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: selected, object: nil)], timeout: 5), .completed)
        let close = app.buttons["settings-close"].firstMatch
        let back = app.navigationBars.buttons["BackButton"].firstMatch
        for _ in 0..<4 where !close.exists && back.exists {
            back.tap()
            _ = close.waitForExistence(timeout: 2)
        }
        XCTAssertTrue(close.waitForExistence(timeout: 5))
        close.tap()
        XCTAssertTrue(close.waitForNonExistence(timeout: 5))
        let scrim = element("assistant-drawer-close")
        if scrim.exists { scrim.tap() }
        XCTAssertTrue(element("shell-composer-field").waitForExistence(timeout: 10))
    }
}
