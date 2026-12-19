import XCTest

/// Runs with PERSONA_ASSISTANT_FEEDBACK_HUB pointing to the mock hub with MOCK_ASSISTANT_WORKING=1.
final class AssistantChatFeedbackUITests: XCTestCase {
    private let main = "server/b2e4d6f8-0000-4000-8000-000000000001"
    private let side = "server/b2e4d6f8-0000-4000-8000-000000000002"
    private let pending = "把今天的待办按优先级排一下，告诉我先做哪个。" // i18n-ignore: mock transcript

    @MainActor private func launch(_ session: String, extra: [String] = []) throws -> XCUIApplication {
        continueAfterFailure = false
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .phone, "The Tab Bar layout is for iPhone")
        let hub = try UITestHub.url("PERSONA_ASSISTANT_FEEDBACK_HUB", flags: "MOCK_ASSISTANT_WORKING=1")
        let encoded = try XCTUnwrap(hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics))
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", "persona://pair?url=\(encoded)&token=mock", "-tab", "assistant",
                               "-openAssistant", session, "-dev.openChat", "", "-openChatsFresh", "YES",
                               "-openDraftsFresh", "YES",
                               "-app.navigation", "tabs", "-shell.tabs.noticeSeen", "YES",
                               "-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + extra
        app.launchPinned()
        XCTAssertTrue(app.buttons["persona-avatar"].firstMatch.waitForExistence(timeout: 15))
        return app
    }

    @MainActor private func element(_ id: String, in app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any)[id].firstMatch
    }

    @MainActor func testWorkingSubtitleFollowsTheConversationAndYieldsToConnectionStatus() throws {
        let app = try launch(main)
        let working = element("assistant-working-subtitle", in: app)
        XCTAssertTrue(working.waitForExistence(timeout: 15))
        XCTAssertEqual(working.label, "Working…")
        let title = app.buttons["persona-avatar"].firstMatch
        let titleFrame = title.frame
        XCTAssertLessThanOrEqual(titleFrame.maxY, working.frame.minY)
        let sidebarFrame = app.buttons["assistant-sidebar-button"].firstMatch.frame
        app.terminate()

        let connecting = try launch(main, extra: ["-showConnection", "connecting"])
        let connectingTitle = connecting.buttons["persona-avatar"].firstMatch
        XCTAssertTrue(connectingTitle.label.contains("Connecting"))
        XCTAssertFalse(element("assistant-working-subtitle", in: connecting).exists)
        XCTAssertEqual(connectingTitle.frame.minY, titleFrame.minY, accuracy: 1)
        XCTAssertEqual(connectingTitle.frame.height, titleFrame.height, accuracy: 1)
        XCTAssertEqual(connecting.buttons["assistant-sidebar-button"].firstMatch.frame, sidebarFrame)
        connecting.terminate()

        let idle = try launch(side)
        XCTAssertTrue(idle.staticTexts["早上好！今天 2 个会议，3 封邮件需要回复。"].firstMatch.waitForExistence(timeout: 15)) // i18n-ignore: mock transcript
        XCTAssertFalse(element("assistant-working-subtitle", in: idle).exists)
        XCTAssertEqual(idle.buttons["assistant-sidebar-button"].firstMatch.frame, sidebarFrame)
    }

    @MainActor func testWholeMessageCopyShowsATimedToastAboveTheComposer() throws {
        let app = try launch(main)
        XCTAssertTrue(element("assistant-working-subtitle", in: app).waitForExistence(timeout: 15))
        let composer = element("shell-composer-field", in: app)
        XCTAssertTrue(composer.waitForExistence(timeout: 15))
        let composerFrame = composer.frame
        let title = app.buttons["persona-avatar"].firstMatch
        let titleText = title.label
        let message = app.staticTexts[pending].firstMatch
        XCTAssertTrue(message.waitForExistence(timeout: 15))
        let copy = app.buttons["Copy"].firstMatch
        let frame = message.frame
        let window = app.windows.firstMatch
        let origin = window.coordinate(withNormalizedOffset: .zero)
        for y in [frame.midY, window.frame.height - frame.midY] where !copy.exists {
            origin.withOffset(CGVector(dx: frame.midX, dy: y)).press(forDuration: 0.6)
            _ = copy.waitForExistence(timeout: 2)
        }
        XCTAssertTrue(copy.exists)
        copy.tap()

        let toast = element("message-copy-toast", in: app)
        let toastFrame = toast.frame
        XCTAssertFalse(toastFrame.isEmpty, "Copy did not show a toast")
        XCTAssertLessThanOrEqual(toastFrame.maxY, composerFrame.minY)
        XCTAssertEqual(title.label, titleText)
        XCTAssertTrue(toast.waitForNonExistence(timeout: 3))
        XCTAssertEqual(composer.frame, composerFrame)
    }
}
