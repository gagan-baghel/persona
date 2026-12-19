import XCTest

/// The assistant conversation opens a native Feishu document on a hub that reads through lark-cli.
final class LarkDocsOnlyReaderTests: XCTestCase {
    @MainActor func testConversationLinkOpensNativeReader() async throws {
        let hub = try UITestHub.url("PERSONA_LARK_DOCS_HUB", flags: "MOCK_LARK_DOCS_ONLY=1")
        let encodedHub = try XCTUnwrap(hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics))
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", "persona://pair?url=\(encodedHub)&token=mock", "-app.tab", "assistant",
                               "-tab", "assistant", "-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001",
                               "-openChatsFresh", "YES"]
        continueAfterFailure = false
        app.launchPinned()

        let link = app.links["新版图标评审"].firstMatch
        XCTAssertTrue(link.waitForExistence(timeout: 30), app.debugDescription)
        let before = try await hits(hub)
        screenshot(app, named: "Conversation link")
        link.tap()

        let body = app.staticTexts["这一版统一了圆角和描边，深色模式单独调了对比度。"].firstMatch
        XCTAssertTrue(body.waitForExistence(timeout: 30), app.debugDescription)
        let caption = app.descendants(matching: .any).matching(NSPredicate(format: "label == %@", "新版图标预览")).firstMatch
        XCTAssertTrue(caption.exists)
        XCTAssertFalse(app.buttons["feishu.doc.comments"].exists)
        XCTAssertFalse(app.buttons["评论"].exists)
        XCTAssertFalse(app.buttons["link-reload"].exists)
        XCTAssertFalse(app.webViews.firstMatch.exists)
        screenshot(app, named: "Native reader")

        let after = try await hits(hub)
        let prefix = "GET /api/v1/lark/raw/documents/"
        XCTAssertEqual(after[prefix + "read", default: 0] - before[prefix + "read", default: 0], 1)
        for path in ["header", "reader/info", "ai-summary", "comments"] {
            XCTAssertEqual(after[prefix + path, default: 0], before[prefix + path, default: 0], "Unexpected request for \(path)")
        }
        for (request, count) in after where request.hasPrefix(prefix + "drive/files/") {
            XCTAssertEqual(count, before[request, default: 0], "Unexpected media request")
        }
    }

    private func hits(_ hub: String) async throws -> [String: Int] {
        struct Response: Decodable { var hits: [String: Int] }
        let url = try XCTUnwrap(URL(string: hub + "/mock/hits"))
        let (data, _) = try await URLSession.shared.data(from: url)
        return try JSONDecoder().decode(Response.self, from: data).hits
    }

    @MainActor private func screenshot(_ app: XCUIApplication, named name: String) {
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
