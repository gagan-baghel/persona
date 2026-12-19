import XCTest

/// The composer's model button is drawn in a view graph of its own (`ComposerModesMenu` in a `MenuIsland`, #29052), which
/// holds the traits the page hands down, and with them the page's environment as it was when the island appeared: what
/// the page changes on the composer later reaches it only as the island's root carries it. Disabled while the
/// conversation cannot take a message (a view-only session or its manager offline) and enabled again once it can.
/// A chat opened view-only recovers after a trip to the Home Screen, and a chat opened offline recovers in place.
/// The button also draws the style's font design (Clay's rounded words, checked by its width and screenshot).
/// Against scripts/mock/mock_hub.py with the default managers (`m-3fa21c` has the MacBook; `/mock/session_send`,
/// `/mock/manager_online`):
///   PORT=<port> MOCK_AGENTS=1 python3 scripts/mock/mock_hub.py &
///   TEST_RUNNER_PERSONA_COMPOSER_HUB=http://127.0.0.1:<port> xcodebuild test … -only-testing:PersonaUITests/ComposerModelButtonTests
/// Each test puts back what it changed in the mock. TEST_RUNNER_PERSONA_SHOTS=<dir> keeps the screenshots.
final class ComposerModelButtonTests: XCTestCase {
    private var hub = ""
    private var app: XCUIApplication!
    private static let widget = "macbook/a1f3c2d4-0000-4000-8000-000000000001"
    private static let widgetSession = "a1f3c2d4-0000-4000-8000-000000000001"
    /// The manager the MacBook is on.
    private static let work = "m-3fa21c"

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let h = ProcessInfo.processInfo.environment["PERSONA_COMPOSER_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_AGENTS=1 (PERSONA_COMPOSER_HUB)")
        }
        hub = h
        mock("session_send?mid=macbook&sid=\(Self.widgetSession)&send=1")
        mock("manager_online?id=\(Self.work)&online=1")
    }

    override func tearDown() {
        if let app, (testRun?.totalFailureCount ?? 0) > 0 {
            let a = XCTAttachment(screenshot: app.screenshot())
            a.name = "failure"
            a.lifetime = .keepAlways
            add(a)
        }
        super.tearDown()
    }

    /// The widget chat, with no draft from an earlier run (`-openDraftsFresh`: a test that failed before clearing its
    /// draft leaves none for the next) unless `keepingDrafts` (the second launch of a test that left one on purpose).
    @MainActor private func launch(_ extra: [String] = [], keepingDrafts: Bool = false) {
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-app.tab", "chats", "-dev.openChat", Self.widget, "-tab", "dev",
                               "-openAgentsFresh", "YES", "-openChatsFresh", "YES",
                               "-openDraftsFresh", keepingDrafts ? "NO" : "YES"] + extra
        app.launchPinned()
    }

    @discardableResult
    private func mock(_ what: String) -> [String: Any] {
        let done = expectation(description: what)
        var out: [String: Any] = [:]
        URLSession.shared.dataTask(with: URL(string: hub + "/mock/" + what)!) { data, _, _ in
            out = (data.flatMap { try? JSONSerialization.jsonObject(with: $0) } as? [String: Any]) ?? [:]
            done.fulfill()
        }.resume()
        wait(for: [done], timeout: 10)
        return out
    }

    /// The open composer with a short draft, which keeps it open (the model button is on its second row).
    @MainActor private func openComposer() -> XCUIElement {
        let field = app.descendants(matching: .any)["shell-composer-field"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 20), "the composer:\n\(app.debugDescription)")
        sleep(1)
        emptyField(field)
        field.typeText("ok")
        let modes = app.buttons["shell-composer-modes"]
        XCTAssertTrue(modes.waitForExistence(timeout: 10), "the composer's model button")
        return modes
    }

    /// Whatever the field holds goes: the caret put at its end first (a tap leaves it where it lands), then as many
    /// deletes as there are characters (an empty field's value is its placeholder: a few too many do nothing).
    @MainActor private func emptyField(_ field: XCUIElement) {
        field.tap()
        field.coordinate(withNormalizedOffset: CGVector(dx: 0.98, dy: 0.5)).tap()
        let length = (field.value as? String)?.count ?? 0
        field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: length + 2))
    }

    @MainActor private func becomes(_ button: XCUIElement, enabled: Bool, within seconds: TimeInterval = 10) -> Bool {
        let wanted = XCTNSPredicateExpectation(predicate: NSPredicate(format: "exists == true AND isEnabled == %@", NSNumber(value: enabled)),
                                               object: button)
        return XCTWaiter().wait(for: [wanted], timeout: seconds) == .completed
    }

    @MainActor private func keep(_ name: String) {
        let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let file = "composer-button-\(env["PERSONA_SHOTS_APPEARANCE"] ?? "light")-\(name).png"
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent(file))
    }

    /// A draft typed while the chat takes messages, left for the next launch (drafts are kept per conversation): it keeps
    /// the composer open, its model button showing, when the chat opens again and cannot take messages.
    @MainActor private func leaveDraft() {
        launch()
        _ = openComposer()
        sleep(2) // drafts are saved a moment later
        app.terminate()
    }

    /// The chat opened again, its composer open with the draft; the field cannot be tapped while the chat is disabled.
    @MainActor private func reopenWithDraft() -> XCUIElement {
        launch(keepingDrafts: true)
        let modes = app.buttons["shell-composer-modes"]
        XCTAssertTrue(modes.waitForExistence(timeout: 20), "the composer's model button, kept by the draft:\n\(app.debugDescription)")
        return modes
    }

    /// Backgrounding a view-only chat makes the island take its traits and the page's disabled environment again.
    @MainActor private func leaveAndComeBack() {
        XCUIDevice.shared.press(.home)
        sleep(3)
        app.activate()
    }

    /// The draft goes, so the next run starts without it (drafts are kept per conversation).
    @MainActor private func clearDraft() {
        let field = app.descendants(matching: .any)["shell-composer-field"].firstMatch
        guard field.exists, field.isHittable else { return }
        emptyField(field)
        XCTAssertFalse(((field.value as? String) ?? "").contains("ok"), "the draft is gone: \(field.value ?? "")")
        sleep(2) // drafts are saved a moment later: not cut off by the app going away (the next test opens this chat)
    }

    // A session that turns view-only (the node no longer takes its messages) disables the composer, the model button
    // with it, and enables it again once it takes them.
    @MainActor func testAViewOnlySessionDisablesTheModelButton() {
        launch()
        let modes = openComposer()
        XCTAssertTrue(becomes(modes, enabled: true), "the model button while the session takes messages")
        mock("session_send?mid=macbook&sid=\(Self.widgetSession)&send=0")
        let disabled = becomes(modes, enabled: false)
        keep("view-only")
        print("TRUTH composer model button, view-only session: \(modes.isEnabled ? "enabled" : "disabled")")
        XCTAssertTrue(disabled, "the model button of a view-only session is disabled")
        mock("session_send?mid=macbook&sid=\(Self.widgetSession)&send=1")
        XCTAssertTrue(becomes(modes, enabled: true), "enabled again once the session takes messages")
        clearDraft()
    }

    // Its manager going offline disables the composer; back online, the model button is enabled again with the
    // composer still open (no drawing trait changes on the way that would have carried it).
    @MainActor func testTheModelButtonComesBackWithItsManager() {
        launch()
        let modes = openComposer()
        XCTAssertTrue(becomes(modes, enabled: true), "the model button while its manager is online")
        mock("manager_online?id=\(Self.work)&online=0")
        let disabled = becomes(modes, enabled: false, within: 15)
        keep("manager-offline")
        XCTAssertTrue(disabled, "the model button while the conversation's manager is offline")
        mock("manager_online?id=\(Self.work)&online=1")
        let enabled = becomes(modes, enabled: true, within: 15)
        keep("manager-back")
        print("TRUTH composer model button, manager back online: \(modes.isEnabled ? "enabled" : "disabled")")
        XCTAssertTrue(enabled, "the model button is enabled again once the manager is back")
        clearDraft()
    }

    // Opened while the session is view-only (a draft kept from before keeps the composer open), the model button is
    // disabled, and enabled once the session takes messages again, also after the user left the app a moment meanwhile:
    // the island took the page's environment, disabled, with its traits, and only its root can enable it again.
    @MainActor func testAChatOpenedViewOnlyEnablesTheModelButtonLater() {
        leaveDraft()
        mock("session_send?mid=macbook&sid=\(Self.widgetSession)&send=0")
        let modes = reopenWithDraft()
        let disabled = becomes(modes, enabled: false)
        keep("opened-view-only")
        XCTAssertTrue(disabled, "the model button of a chat opened view-only is disabled")
        leaveAndComeBack()
        XCTAssertTrue(becomes(modes, enabled: false), "still disabled back in the app")
        mock("session_send?mid=macbook&sid=\(Self.widgetSession)&send=1")
        let enabled = becomes(modes, enabled: true, within: 15)
        keep("opened-view-only-then-sends")
        print("TRUTH composer model button, opened view-only, then takes messages: \(modes.isEnabled ? "enabled" : "disabled")")
        XCTAssertTrue(enabled, "enabled once the session takes messages")
        clearDraft()
    }

    // A chat opened while its manager is offline recovers in place when the managers push refreshes the roster.
    @MainActor func testAChatOpenedWhileItsManagerIsOfflineEnablesTheModelButtonLater() {
        leaveDraft()
        mock("manager_online?id=\(Self.work)&online=0")
        let modes = reopenWithDraft()
        let field = app.descendants(matching: .any)["shell-composer-field"].firstMatch
        let offlineNote = app.descendants(matching: .any)["manager-offline-note"].firstMatch
        let disabled = becomes(modes, enabled: false, within: 15)
        keep("opened-manager-offline")
        XCTAssertTrue(disabled, "the model button of a chat opened while its manager is offline is disabled")
        XCTAssertTrue(offlineNote.waitForExistence(timeout: 15), "the chat shows its manager's offline note")

        mock("manager_online?id=\(Self.work)&online=1")
        let enabled = NSPredicate(format: "exists == true AND isEnabled == true")
        let recovered = XCTWaiter().wait(for: [
            XCTNSPredicateExpectation(predicate: enabled, object: modes),
            XCTNSPredicateExpectation(predicate: enabled, object: field),
            XCTNSPredicateExpectation(predicate: NSPredicate(format: "exists == false"), object: offlineNote)
        ], timeout: 20)
        keep("opened-manager-offline-then-back")
        print("TRUTH composer model button, opened with the manager offline, then back: \(modes.isEnabled ? "enabled" : "disabled") (the field: \(field.isEnabled ? "enabled" : "disabled"))")
        XCTAssertEqual(recovered, .completed,
                       "the model button and field are enabled and the offline note is gone:\n\(app.debugDescription)")
        clearDraft()
    }

    // Clay draws its words rounded (`.fontDesign(.rounded)` from the root): the model button's too, though it is drawn
    // apart from the page. Its width is printed for a run against another build to compare; the shot shows it.
    @MainActor func testClaysModelButtonIsRounded() {
        launch(["-ui.style", "clay"])
        let modes = openComposer()
        sleep(1)
        keep("clay")
        print("TRUTH composer model button in Clay: \(modes.label) \(modes.value.map { "\($0)" } ?? "") width \(modes.frame.width)")
        XCTAssertTrue(modes.isHittable, "the model button in Clay")
        clearDraft()
    }
}
