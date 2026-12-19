import XCTest

/// A reply already in the interface language (#21695) against scripts/mock/mock_hub.py, whose replies carry `text_lang`
/// as the hub sets it: the Chinese reply has no Translate under it, its long-press bar has Translate, and translating
/// from there brings the button back; the English reply keeps the button and its bar has no Translate.
///   PORT=18950 MOCK_REPLY_TRANSLATE=1 python3 scripts/mock/mock_hub.py &
///   TEST_RUNNER_PERSONA_MOCK_HUB=http://127.0.0.1:18950 xcodebuild test … -only-testing:PersonaUITests/ReplyLanguageUITests
final class ReplyLanguageUITests: XCTestCase {
    private var app: XCUIApplication!
    private var hub: String { ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] ?? "" }

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] != nil else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_REPLY_TRANSLATE=1 (PERSONA_MOCK_HUB)")
        }
    }

    @MainActor private func open(_ session: String, showing prefix: String) -> XCUIElement {
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-tab", "dev", "-openSession", "macbook/" + session, "-openChatsFresh", "YES"]
        app.launchPinned()
        let reply = words(prefix)
        XCTAssertTrue(reply.waitForExistence(timeout: 20), "the reply did not show:\n\(app.debugDescription)")
        return reply
    }

    private func words(_ prefix: String) -> XCUIElement {
        app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", prefix)).firstMatch
    }

    private var translate: XCUIElement { app.buttons.matching(identifier: "chat.translate").firstMatch }
    /// The long-press bar's Translate (the footer's button has its own identifier).
    private var barTranslate: XCUIElement {
        app.buttons.matching(NSPredicate(format: "label == %@ AND identifier != %@", "翻译", "chat.translate")).firstMatch
    }

    @MainActor private func longPress(_ words: XCUIElement) {
        words.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: 60, dy: 20)).press(forDuration: 0.8)
        XCTAssertTrue(app.staticTexts["复制"].firstMatch.waitForExistence(timeout: 5), "no action bar:\n\(app.debugDescription)")
    }

    @MainActor func testAChineseReplyHasTranslateInItsMenuOnly() {
        let reply = open("a1f3c2d4-0000-4000-8000-000000021695", showing: "发布前先在分支上")
        XCTAssertFalse(translate.waitForExistence(timeout: 3), "a Chinese reply offers Translate under it:\n\(app.debugDescription)")
        longPress(reply)
        XCTAssertTrue(barTranslate.waitForExistence(timeout: 5), "no Translate in the bar:\n\(app.debugDescription)")
        barTranslate.tap()
        // Translating: the footer's button is back, to stop it or go back to the original.
        XCTAssertTrue(translate.waitForExistence(timeout: 10), "the button did not come back:\n\(app.debugDescription)")
        XCTAssertTrue(words("【译】").waitForExistence(timeout: 10), "no translation under the reply:\n\(app.debugDescription)")
        XCTAssertTrue(translate.waitForLabel("显示原文", timeout: 10))
        translate.tap()
        XCTAssertTrue(translate.waitForNonExistence(timeout: 5), "the button stayed after going back to the original")
    }

    @MainActor func testAnEnglishReplyKeepsTheButton() {
        let reply = open("a1f3c2d4-0000-4000-8000-000000020662", showing: "Set up the release checklist")
        XCTAssertTrue(translate.waitForExistence(timeout: 10), "no Translate under the English reply:\n\(app.debugDescription)")
        longPress(reply)
        XCTAssertFalse(barTranslate.exists, "Translate twice: in the bar and under the reply")
    }
}

private extension XCUIElement {
    /// Waits for the element's label to read `label`.
    func waitForLabel(_ label: String, timeout: TimeInterval) -> Bool {
        let wait = XCTNSPredicateExpectation(predicate: NSPredicate(format: "label == %@", label), object: self)
        return XCTWaiter().wait(for: [wait], timeout: timeout) == .completed
    }
}
