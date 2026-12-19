import UIKit
import XCTest

/// A long press on a link shows its real address with the link's actions (#26211), against scripts/mock/mock_hub.py
/// with MOCK_LINK_PRESS=1 (`TEST_RUNNER_PERSONA_MOCK_HUB=<its address>`): Persona's main conversation ends with a
/// message of yours with a bare domain (not a link) and a www. link, then a reply whose link words are not its address,
/// a long bare address, and words that read as one site while the link opens another. A press beside the links still
/// lifts the message with its bar. `TEST_RUNNER_PERSONA_SHOTS=<dir>` writes a picture of each step
/// (`TEST_RUNNER_PERSONA_SHOTS_APPEARANCE` names the simulator's appearance in the file); the run script sets the
/// appearance with `simctl ui`, so the app follows the system (no icon alert).
final class LinkPressUITests: XCTestCase {
    private var app: XCUIApplication!
    private var hub = ""
    private let main = "server/b2e4d6f8-0000-4000-8000-000000000001"

    override func setUpWithError() throws {
        guard let h = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_LINK_PRESS=1 (PERSONA_MOCK_HUB)")
        }
        hub = h
        continueAfterFailure = true
        app = XCUIApplication()
    }

    @MainActor private func shot(_ name: String) throws {
        let env = ProcessInfo.processInfo.environment
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let appearance = env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown"
        try app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/link-press-\(appearance)-\(name).png"))
    }

    @MainActor private func launch() {
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-app.tab", "assistant", "-tab", "assistant", "-openAssistant", main,
                               "-openChatsFresh", "YES", "-ui.scheme", "system"]
        app.launchPinned()
    }

    @MainActor private func link(_ words: String) -> XCUIElement {
        app.links.matching(NSPredicate(format: "label CONTAINS %@", words)).firstMatch
    }

    @MainActor private var address: XCUIElement { app.descendants(matching: .any)["link-press-address"].firstMatch }

    /// The layer's address, as VoiceOver reads it (the caution line and the address are one element).
    @MainActor private func addressSays(_ words: String) -> Bool {
        address.waitForExistence(timeout: 5) && address.label.contains(words)
    }

    @MainActor private func close() {
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.12)).tap()
        sleep(1)
    }

    @MainActor func testALongPressOnALinkShowsWhereItGoes() throws {
        launch()
        let docs = link("官方文档")
        XCTAssertTrue(docs.waitForExistence(timeout: 30), "no link in the reply:\n\(app.debugDescription)")
        sleep(2) // the chat settles at its newest
        try shot("0-chat")

        // Words that are not the address: the real one, host first, and the link's actions.
        docs.press(forDuration: 0.8)
        XCTAssertTrue(addressSays("docs.example.com/guide/install"), "no address over the chat:\n\(app.debugDescription)")
        for id in ["link-press-open", "link-press-safari", "link-press-copy", "link-press-share"] {
            XCTAssertTrue(app.buttons[id].exists, "no \(id)")
        }
        XCTAssertFalse(address.label.contains("实际会打开"), "ordinary words warned")
        XCTAssertFalse(app.staticTexts["复制"].exists, "the message's bar came up too")
        sleep(1)
        try shot("1-reply-link")
        close()
        XCTAssertFalse(address.exists, "the layer did not close")

        // Words that name another site: the caution line.
        let account = link("example.com/account")
        XCTAssertTrue(account.exists)
        account.press(forDuration: 0.8)
        XCTAssertTrue(addressSays("account-example.example.net"), "no address for the lookalike")
        XCTAssertTrue(address.label.contains("实际会打开 example.net"), "no caution for words naming another site: \(address.label)")
        sleep(1)
        try shot("2-lookalike-link")
        close()

        // A long bare address.
        let bare = link("data.example.org")
        XCTAssertTrue(bare.exists)
        bare.press(forDuration: 0.8)
        XCTAssertTrue(addressSays("data.example.org"), "no address for the bare link")
        sleep(1)
        try shot("3-bare-link")
        close()

        // Your own message: its www. address is a link now, the bare domain beside it is not.
        let own = link("www.example.org")
        XCTAssertTrue(own.exists, "your message's address is not a link:\n\(app.debugDescription)")
        own.press(forDuration: 0.8)
        XCTAssertTrue(addressSays("www.example.org/team"), "no address for your message's link")
        sleep(1)
        try shot("4-own-message-link")
        close()

        // Beside the links, the message lifts with its bar as before.
        let words = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "看过了，整理在这里")).firstMatch
        XCTAssertTrue(words.exists)
        words.press(forDuration: 0.8)
        XCTAssertTrue(app.staticTexts["复制"].waitForExistence(timeout: 5), "no message bar beside the links")
        XCTAssertFalse(address.exists, "a press beside the links showed an address")
        sleep(1)
        try shot("5-beside-links")
        close()
    }

    /// Copy Link puts a URL on the pasteboard (asked without reading it: a read would bring up the system's paste
    /// prompt), and the layer goes.
    @MainActor func testCopyLinkCopiesTheWholeAddress() throws {
        launch()
        let docs = link("官方文档")
        XCTAssertTrue(docs.waitForExistence(timeout: 30))
        sleep(2)
        docs.press(forDuration: 0.8)
        let copy = app.buttons["link-press-copy"]
        XCTAssertTrue(copy.waitForExistence(timeout: 5))
        copy.tap()
        sleep(1)
        XCTAssertFalse(address.exists, "the layer stayed after Copy Link")
        XCTAssertTrue(UIPasteboard.general.hasURLs, "Copy Link put no URL on the pasteboard")
    }
}
