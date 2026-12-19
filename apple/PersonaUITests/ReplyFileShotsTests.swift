import XCTest

/// Screenshots of the files an answer names (#25541, `ReplyFileRows`): pictures as thumbnails in a row that wraps, the
/// other files folded under one "N Files" chip. Against scripts/mock/mock_hub.py with MOCK_REPLY_FILES=1 (three
/// screenshots; a picture, a PDF and a CSV; four files with no picture) or =more (eight screenshots; a picture whose
/// thumbnail cannot be drawn), given as PERSONA_REPLY_FILES_HUB (TEST_RUNNER_PERSONA_REPLY_FILES_HUB=http://127.0.0.1:<port>).
/// PERSONA_SHOTS=<dir> keeps the shots, named with PERSONA_APPEARANCE. Mock data only.
final class ReplyFileShotsTests: XCTestCase {
    private let chat = "macbook/a1f3c2d4-0000-4000-8000-000000025541"

    override func setUpWithError() throws {
        continueAfterFailure = true
        guard ProcessInfo.processInfo.environment["PERSONA_REPLY_FILES_HUB"] != nil else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_REPLY_FILES (PERSONA_REPLY_FILES_HUB)")
        }
    }

    /// The chat's answers as they come, folded, then with each "N Files" chip opened.
    @MainActor func testReplyFiles() throws {
        let app = launch()
        // A thumbnail, or a chip where a build before #25541 draws one (its before shots).
        let file = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'reply-picture-' OR identifier BEGINSWITH 'file-chip-'")).firstMatch
        XCTAssertTrue(file.waitForExistence(timeout: 40), "no file under the answers:\n\(app.debugDescription)")
        sleep(16) // the thumbnails come; a picture the computer cannot draw gives up after Quick Look's 12 s
        shot(app, "1-end")
        app.swipeDown(velocity: .slow)
        sleep(1)
        shot(app, "2-up")
        app.swipeUp(velocity: .slow)
        sleep(1)
        let folds = app.buttons.matching(identifier: "reply-files-fold")
        for i in 0..<folds.count where folds.element(boundBy: i).isHittable {
            folds.element(boundBy: i).tap()
            sleep(1)
        }
        shot(app, "3-opened")
    }

    @MainActor private func launch() -> XCUIApplication {
        let env = ProcessInfo.processInfo.environment
        let hub = env["PERSONA_REPLY_FILES_HUB"] ?? ""
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-tab", "dev", "-openSession", chat, "-openChatsFresh", "YES"]
        app.launchPinned()
        return app
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) {
        let s = app.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let look = env["PERSONA_APPEARANCE"] ?? "light"
        let mode = env["PERSONA_REPLY_FILES_MODE"] ?? "1"
        try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appending(path: "reply-files-\(mode)-\(name)-\(look).png"))
    }
}
