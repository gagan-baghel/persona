import XCTest

/// Run against MOCK_LEADERS=1 and MOCK_DIRECTION_CLEAR=busy or blocked, one mode per simulator run.
final class DirectionClearPresentationUITests: XCTestCase {
    private let environment = ProcessInfo.processInfo.environment

    @MainActor func testBusyConfirmationHasLocalizedActionsAndCancels() throws {
        let app = try launch(mode: "busy")
        let title = word("Interrupt this turn?", "要中断当前轮次吗？") // i18n-ignore: expected localized UI
        let alert = app.alerts[title]
        XCTAssertTrue(alert.waitForExistence(timeout: 15))
        let explanation = word("Only the current turn (turn-104) will stop.", "只会停止当前轮次（turn-104）。") // i18n-ignore: expected localized UI
        let message = alert.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", explanation)).firstMatch
        XCTAssertTrue(message.exists)
        let confirmLabel = word("Interrupt and Start Fresh", "中断并重新开始") // i18n-ignore: expected localized UI
        let cancelLabel = word("Cancel", "取消") // i18n-ignore: expected localized UI
        let confirm = alert.buttons.matching(NSPredicate(format: "label == %@", confirmLabel)).firstMatch
        let cancel = alert.buttons.matching(NSPredicate(format: "label == %@", cancelLabel)).firstMatch
        XCTAssertTrue(confirm.isHittable)
        XCTAssertTrue(cancel.isHittable)
        capture(app, name: "direction-clear-confirmation")
        cancel.tap()
        XCTAssertTrue(alert.waitForNonExistence(timeout: 5))
    }

    @MainActor func testBlockedNoticeIsBelowTheHeaderAndCanBeDismissed() throws {
        let app = try launch(mode: "blocked")
        let notice = app.staticTexts["direction.clear.notice"]
        XCTAssertTrue(notice.waitForExistence(timeout: 15))
        XCTAssertEqual(notice.label, word("Answer the waiting question or approval before starting fresh.",
                                          "请先回答待处理的问题或处理待审批请求，再重新开始。")) // i18n-ignore: expected localized UI
        let header = app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier IN %@", ["assistant-sidebar-button", "persona-avatar"]))
            .firstMatch
        guard header.waitForExistence(timeout: 5) else {
            XCTFail("The assistant header control is missing.")
            return
        }
        let dismiss = app.buttons["direction.clear.dismiss"]
        XCTAssertTrue(dismiss.isHittable)
        XCTAssertEqual(dismiss.label, word("Dismiss", "关闭提示")) // i18n-ignore: expected localized UI
        XCTAssertGreaterThan(notice.frame.minY, header.frame.maxY)
        XCTAssertGreaterThanOrEqual(dismiss.frame.minY, notice.frame.maxY)
        XCTAssertTrue(app.frame.contains(notice.frame))
        XCTAssertTrue(app.frame.contains(dismiss.frame))
        capture(app, name: "direction-clear-blocked")
        dismiss.tap()
        XCTAssertTrue(notice.waitForNonExistence(timeout: 5))
    }

    @MainActor private func launch(mode: String) throws -> XCUIApplication {
        guard environment["PERSONA_DIRECTION_CLEAR_MODE"] == mode,
              let hub = environment["PERSONA_MOCK_HUB"],
              let url = URL(string: hub), url.host() == "127.0.0.1" else {
            throw XCTSkip("Set the matching direction clear mode and loopback mock hub for this test.")
        }
        let encoded = try XCTUnwrap(hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics))
        let app = XCUIApplication()
        let language = environment["PERSONA_SHOT_LANG"] == "zh-Hans" ? "zh-Hans" : "en"
        let locale = language == "zh-Hans" ? "zh_CN" : "en_US"
        let size = environment["PERSONA_UI_TEXT_SIZE"] ?? "UICTContentSizeCategoryL"
        app.launchArguments = ["-pairURL", "persona://pair?url=\(encoded)&token=mock", "-tab", "assistant"]
        app.launchArguments += ["-openAssistant", "server/lead0000-0000-4000-8000-000000000000", "-showDirectionClearConfirm", "YES"]
        app.launchArguments += ["-AppleLanguages", "(\(language))", "-AppleLocale", locale, "-UIPreferredContentSizeCategoryName", size]
        app.launchPinned()
        return app
    }

    private func word(_ english: String, _ chinese: String) -> String {
        environment["PERSONA_SHOT_LANG"] == "zh-Hans" ? chinese : english
    }

    @MainActor private func capture(_ app: XCUIApplication, name: String) {
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
