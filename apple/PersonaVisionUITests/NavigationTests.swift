import XCTest

final class NavigationTests: XCTestCase {
    override func setUp() {
        super.setUp()
        continueAfterFailure = false
    }

    @MainActor func testLightAssistantAndAgents() async throws {
        try await assistantAndAgents(appearance: "light")
    }

    @MainActor func testDarkAssistantAndAgents() async throws {
        try await assistantAndAgents(appearance: "dark")
    }

    @MainActor private func assistantAndAgents(appearance: String) async throws {
        let app = try VisionMockHub().launch(appearance: appearance, arguments: ["-dev.grouping", "recent"])
        defer { app.terminate() }

        let main = app.buttons["sidebar-main"].firstMatch
        let history = app.buttons["assistant-sidebar-button"].firstMatch
        XCTAssertTrue(history.waitForExistence(timeout: 30), "Expected the Assistant page after cold launch")
        if !main.wait(for: \.isHittable, toEqual: true, timeout: 3) { history.tap() }
        XCTAssertTrue(main.wait(for: \.isHittable, toEqual: true, timeout: 15))
        XCTAssertTrue(main.wait(for: \.isEnabled, toEqual: true, timeout: 15))
        main.tap()
        // A line from the configured main conversation's reply, absent from the sidebar preview.
        let mainReply = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "16:30 和李雷 1:1")).firstMatch
        XCTAssertTrue(mainReply.wait(for: \.isHittable, toEqual: true, timeout: 30), "Expected the Assistant main transcript")
        try await capture("assistant-main", appearance)

        let agents = app.buttons["Agents"].firstMatch
        XCTAssertTrue(agents.wait(for: \.isHittable, toEqual: true, timeout: 10))
        agents.tap()
        let photo = app.buttons.matching(NSPredicate(format: "identifier IN %@ AND label CONTAINS %@",
                                                      ["agents.row", "agents.compactRow"], "照片同步脚本支持 HEIC")).firstMatch
        // The Needs You cards can put the first session below the fold in the sidebar.
        let list = app.collectionViews.firstMatch
        for _ in 0..<4 where !photo.wait(for: \.isHittable, toEqual: true, timeout: 2) {
            XCTAssertTrue(list.waitForExistence(timeout: 10), "Expected the Agents list")
            list.swipeUp()
        }
        XCTAssertTrue(photo.isHittable, "Expected the photo session in Agents")
        try await capture("agents-list", appearance)
        photo.tap()
        let agentCard = app.descendants(matching: .any)["chat.card.ix_photos_check"].firstMatch
        XCTAssertTrue(agentCard.waitForExistence(timeout: 30), "Expected the photo Agent's permission card")
        try await capture("agent-chat", appearance)

        let assistant = app.buttons["Persona"].firstMatch
        XCTAssertTrue(assistant.wait(for: \.isHittable, toEqual: true, timeout: 10))
        assistant.tap()
        XCTAssertTrue(mainReply.wait(for: \.isHittable, toEqual: true, timeout: 20), "Return to the same Assistant main chat")
        XCTAssertFalse(agentCard.exists && agentCard.isHittable)
        try await capture("assistant-returned", appearance)
    }
}
