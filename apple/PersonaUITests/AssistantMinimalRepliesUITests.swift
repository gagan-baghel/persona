import XCTest

/// Run against scripts/mock/mock_hub.py with MOCK_ASSISTANT_RUN=1, MOCK_ASSISTANT_RUN_STEPS=0 and MOCK_TOOL_TURN=1.
final class AssistantMinimalRepliesUITests: XCTestCase {
    private let runningChat = "server/b2e4d6f8-0000-4000-8000-000000000001"
    private let assistantChat = "server/b2e4d6f8-0000-4000-8000-000000000004"
    private let agentChat = "macbook/a1f3c2d4-0000-4000-8000-0000000000f5"
    private let narration = "Checking the sample records."
    private let finalReply = "The sample records match."
    private var hub = ""

    override func setUpWithError() throws {
        continueAfterFailure = false
        hub = try UITestHub.url(flags: "MOCK_ASSISTANT_RUN=1 MOCK_ASSISTANT_RUN_STEPS=0 MOCK_TOOL_TURN=1")
    }

    @MainActor private func launch(_ arguments: [String]) -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-openChatsFresh", "YES", "-showSameIcon", "YES",
                               "-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + arguments
        app.launchPinned()
        let allow = XCUIApplication(bundleIdentifier: "com.apple.springboard").buttons["Allow"]
        if allow.exists { allow.tap() }
        return app
    }

    @MainActor private func assistant(_ key: String, pinMinimal: Bool = false) -> XCUIApplication {
        let presentation = pinMinimal ? ["-assistant.minimalReplies", "YES"] : []
        return launch(["-tab", "assistant", "-openAssistant", key, "-showScrollState", "YES"] + presentation)
    }

    private func mock(_ path: String, _ parameters: [String: String] = [:]) async throws -> Data {
        var url = URLComponents(string: hub + "/mock/" + path)!
        url.queryItems = parameters.map { URLQueryItem(name: $0.key, value: $0.value) }
        let (data, response) = try await URLSession.shared.data(from: url.url!)
        XCTAssertEqual((response as? HTTPURLResponse)?.statusCode, 200)
        return data
    }

    private func narrate() async throws {
        _ = try await mock("narrate", ["step": "start", "words": narration, "steps": "1", "ms": "80"])
    }

    private func finish() async throws {
        let data = try await mock("narrate", ["step": "finish", "answer": finalReply])
        let result = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        XCTAssertGreaterThan(result?["finished"] as? Int ?? 0, 0, "the mock delivered the final transcript")
    }

    @MainActor private func work(_ app: XCUIApplication, value: String) -> XCUIElement {
        app.buttons.matching(identifier: "work-head").matching(NSPredicate(format: "value CONTAINS %@", value)).firstMatch
    }

    @MainActor private func scrollProbe(_ app: XCUIApplication, _ key: String, containing text: String) -> XCUIElement {
        let predicate = NSPredicate(format: "label ENDSWITH %@ AND label CONTAINS %@", "key=" + key, text)
        return app.staticTexts.matching(identifier: "chat.scrollState").matching(predicate).firstMatch
    }

    @MainActor func testOptInShowsOneQuietWorkLine() async throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("compact iPhone chat") }
        _ = try await mock("reset")
        let app = assistant(runningChat, pinMinimal: true)
        let progress = work(app, value: "Working")
        XCTAssertTrue(progress.waitForExistence(timeout: 20))
        XCTAssertEqual(progress.label, "Expand steps")
        XCTAssertEqual(progress.value as? String, "Working · 25 steps")
        XCTAssertTrue(progress.isHittable)
        XCTAssertFalse(app.buttons.matching(identifier: "chat.tool-call").firstMatch.exists)
        XCTAssertFalse(app.staticTexts["前几处看完了，接着看剩下的。"].exists)
        progress.tap()
        XCTAssertEqual(progress.label, "Collapse steps")
        XCTAssertTrue(app.buttons.matching(identifier: "chat.tool-call").firstMatch.waitForExistence(timeout: 5))
        progress.tap()
        XCTAssertEqual(progress.label, "Expand steps")
    }

    @MainActor func testStepsOnlyTurnSitsCloseToTheNextMessage() async throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("compact iPhone chat") }
        _ = try await mock("reset")
        let app = assistant(assistantChat, pinMinimal: true)
        XCTAssertTrue(scrollProbe(app, assistantChat, containing: "newestShown=1").waitForExistence(timeout: 20))
        _ = try await mock("say", ["user": "Check the sample draft.", "edit": "sample.txt"])
        let steps = work(app, value: "Completed 1 step")
        XCTAssertTrue(steps.waitForExistence(timeout: 10))
        let nextMessage = "Summarize a different sample."
        _ = try await mock("say", ["user": nextMessage, "text": "Checking a different sample.", "stream": "1",
                                   "steps": "1", "ms": "80", "upto": "10"])
        let progress = app.descendants(matching: .any)["assistant-reply-progress"].firstMatch
        XCTAssertTrue(progress.waitForExistence(timeout: 10))
        let next = app.staticTexts[nextMessage].firstMatch
        XCTAssertTrue(next.waitForExistence(timeout: 5))
        XCTAssertEqual(progress.label, "Working…")
        let gap = next.frame.minY - steps.frame.maxY
        XCTAssertGreaterThanOrEqual(steps.frame.height, 44)
        XCTAssertGreaterThanOrEqual(steps.frame.width, 44)
        XCTAssertGreaterThanOrEqual(gap, 0)
        XCTAssertLessThan(gap, 24, "space from the steps target to the next message text")
        // The lower part of the target remains tappable below the text and chevron.
        steps.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.93)).tap()
        XCTAssertEqual(steps.label, "Collapse steps")
    }

    @MainActor func testReplyAndCollapsedStepsCanBeInspected() async throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("compact iPhone chat") }
        _ = try await mock("reset")
        let app = assistant(assistantChat, pinMinimal: true)
        XCTAssertTrue(scrollProbe(app, assistantChat, containing: "newestShown=1").waitForExistence(timeout: 20))
        try await narrate()
        let progress = app.descendants(matching: .any)["assistant-reply-progress"].firstMatch
        XCTAssertTrue(progress.waitForExistence(timeout: 10))
        XCTAssertFalse(app.descendants(matching: .any)["chat.live"].firstMatch.exists)
        try await finish()

        let answer = app.staticTexts[finalReply].firstMatch
        XCTAssertTrue(answer.waitForExistence(timeout: 12))
        let steps = work(app, value: "Completed 2 steps")
        XCTAssertTrue(steps.waitForExistence(timeout: 8))
        XCTAssertEqual(steps.label, "Expand steps")
        XCTAssertFalse(app.buttons.matching(identifier: "chat.tool-call").firstMatch.exists)
        steps.tap()
        XCTAssertEqual(steps.label, "Collapse steps")
        let tool = app.buttons.matching(identifier: "chat.tool-call").firstMatch
        XCTAssertTrue(tool.waitForExistence(timeout: 5))
        tool.tap()
        XCTAssertTrue(app.staticTexts["找到了"].firstMatch.waitForExistence(timeout: 5))
        steps.tap()
        XCTAssertEqual(steps.label, "Expand steps")
    }

    @MainActor func testCodingAgentKeepsItsDetailedWorkLine() {
        let app = launch(["-tab", "dev", "-openSession", agentChat])
        let head = work(app, value: "Working ")
        XCTAssertTrue(head.waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertEqual(head.label, "Expand steps")
        head.tap()
        XCTAssertTrue(app.buttons.matching(identifier: "chat.tool-call").firstMatch.waitForExistence(timeout: 5))
    }

    @MainActor func testFinalReplyDoesNotMoveTheHistoryViewport() async throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("compact iPhone chat") }
        _ = try await mock("reset")
        let app = assistant(assistantChat, pinMinimal: true)
        XCTAssertTrue(scrollProbe(app, assistantChat, containing: "newestShown=1").waitForExistence(timeout: 20))
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.03, dy: 0.33))
        let to = app.coordinate(withNormalizedOffset: CGVector(dx: 0.03, dy: 0.72))
        for _ in 0..<3 {
            from.press(forDuration: 0.06, thenDragTo: to, withVelocity: .slow, thenHoldForDuration: 0.3)
        }
        let held = scrollProbe(app, assistantChat, containing: "frozen=1 arrow=1 newestShown=0")
        XCTAssertTrue(held.waitForExistence(timeout: 8), "history should be held before a reply arrives")
        let behind = held.label.split(separator: " ").first { $0.hasPrefix("behind=") }
        try await narrate()
        XCTAssertTrue(scrollProbe(app, assistantChat, containing: "withheld=1 key=").waitForExistence(timeout: 8))
        try await finish()

        let pending = scrollProbe(app, assistantChat, containing: "withheld=5 key=")
        XCTAssertTrue(pending.waitForExistence(timeout: 8), "the new transcript should be held off screen")
        XCTAssertTrue(held.exists)
        XCTAssertEqual(held.label.split(separator: " ").first { $0.hasPrefix("behind=") }, behind)
        XCTAssertFalse(app.staticTexts[finalReply].exists)
        let latest = app.buttons.matching(NSPredicate(format: "label CONTAINS[c] %@", "jump to latest")).firstMatch
        XCTAssertTrue(latest.waitForExistence(timeout: 5))
        latest.tap()
        XCTAssertTrue(app.staticTexts[finalReply].firstMatch.waitForExistence(timeout: 8))
    }

    @MainActor func testDefaultStreamsRepliesAndOptInSurvivesRelaunch() async throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("compact iPhone chat") }
        _ = try await mock("reset")
        let settings = openChatSettings()
        let toggle = settings.switches["assistant-minimal-replies"].firstMatch
        XCTAssertTrue(toggle.waitForExistence(timeout: 8))
        XCTAssertEqual(toggle.value as? String, "0")
        settings.terminate()

        let app = assistant(assistantChat)
        XCTAssertTrue(scrollProbe(app, assistantChat, containing: "newestShown=1").waitForExistence(timeout: 20))
        try await narrate()
        let live = app.descendants(matching: .any)["chat.live"].firstMatch
        let streamedText = live.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", narration)).firstMatch
        XCTAssertTrue(streamedText.waitForExistence(timeout: 10))
        XCTAssertFalse(app.descendants(matching: .any)["assistant-reply-progress"].firstMatch.exists)
        try await finish()
        XCTAssertTrue(app.staticTexts[finalReply].firstMatch.waitForExistence(timeout: 8))
        XCTAssertFalse(work(app, value: "Completed 2 steps").exists)
        XCTAssertFalse(app.buttons.matching(identifier: "chat.tool-call").firstMatch.exists)
        app.terminate()

        let optInSettings = openChatSettings()
        let optIn = optInSettings.switches["assistant-minimal-replies"].firstMatch
        XCTAssertTrue(optIn.waitForExistence(timeout: 8))
        tapSwitch(optIn)
        XCTAssertEqual(optIn.value as? String, "1")
        optInSettings.terminate()

        let reopened = openChatSettings().switches["assistant-minimal-replies"].firstMatch
        XCTAssertTrue(reopened.waitForExistence(timeout: 8))
        XCTAssertEqual(reopened.value as? String, "1")
        tapSwitch(reopened)
        XCTAssertEqual(reopened.value as? String, "0")
    }

    @MainActor private func openChatSettings() -> XCUIApplication {
        let app = launch(["-tab", "settings", "-openAssistantPage", "assistant", "-assistantProfileSection", "persona"])
        let entry = app.buttons["assistant-profile-preferences"].firstMatch
        XCTAssertTrue(app.navigationBars.firstMatch.waitForExistence(timeout: 12))
        for _ in 0..<6 where !entry.isHittable { app.swipeUp() }
        XCTAssertTrue(entry.isHittable)
        entry.tap()
        return app
    }

    @MainActor private func tapSwitch(_ toggle: XCUIElement) {
        toggle.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.5)).tap()
    }
}
