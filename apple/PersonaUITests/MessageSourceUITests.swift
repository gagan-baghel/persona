import XCTest

/// Runs only against the dedicated loopback fixture in scripts/mock/message_sources_hub.py.
final class MessageSourceUITests: XCTestCase {
    @MainActor func testSourcesAreNotUserBubblesAndLongUpdatesExpand() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"],
              let url = URL(string: hub), url.host == "127.0.0.1" else {
            throw XCTSkip("needs the loopback message_sources_hub.py fixture")
        }
        continueAfterFailure = false
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair, "-app.tab", "assistant", "-tab", "assistant",
                               "-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001",
                               "-dev.openChat", "", "-openChatsFresh", "YES", "-ui.newChatLayout", "YES", "-AppleLanguages", "(zh-Hans)"]
        app.launchPinned()
        let any = app.descendants(matching: .any)
        // The relayed review message is a source row (its `chat.user.<id>` mark names it); supervision rounds fold into the
        // supervision record instead (#2112), so they show no source label.
        let cross = any["chat.user.cross"].firstMatch
        XCTAssertTrue(cross.waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertEqual(any.matching(identifier: "supervision-record").count, 2, app.debugDescription)
        let labels = any.matching(identifier: "message-source-label")
        XCTAssertEqual(labels.count, 1, app.debugDescription)
        XCTAssertTrue(labels.matching(NSPredicate(format: "label == %@", "开源巡检")).firstMatch.exists)
        XCTAssertFalse(any.matching(NSPredicate(format: "label CONTAINS %@", "这条消息不是用户本人发的")).firstMatch.exists)
        let toggle = any["message-source-toggle-cross"].firstMatch
        XCTAssertTrue(toggle.exists)
        XCTAssertEqual(toggle.label, "展开全文")
        let folded = XCTAttachment(screenshot: app.screenshot())
        folded.name = "message-sources-folded"
        folded.lifetime = .keepAlways
        add(folded)
        toggle.tap()
        XCTAssertTrue(cross.descendants(matching: .any)["message-source-body"].firstMatch.waitForExistence(timeout: 5))
        XCTAssertEqual(toggle.label, "收起")
        let opened = XCTAttachment(screenshot: app.screenshot())
        opened.name = "message-sources-open"
        opened.lifetime = .keepAlways
        add(opened)
        toggle.tap()
        XCTAssertTrue(cross.descendants(matching: .any)["message-source-preview"].firstMatch.waitForExistence(timeout: 5))
        XCTAssertEqual(toggle.label, "展开全文")
    }
}
