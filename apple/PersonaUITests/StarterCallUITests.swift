import XCTest

/// The new-conversation page's phone icon (#31254, docs/assistant/voice.md 6.14), against scripts/mock/mock_hub.py with
/// MOCK_VOICE=1, its start held so "Calling…" can be seen while the conversation opens:
///   MOCK_VOICE=1 MOCK_ASSISTANT_START_SECONDS=8 PORT=<port> python3 scripts/mock/mock_hub.py
///   TEST_RUNNER_PERSONA_VOICE_HUB=http://127.0.0.1:<port>
///   TEST_RUNNER_PERSONA_SHOTS=<dir>     screenshots (starter-call-button.png, starter-calling.png, …) for the PR
/// The appearance and orientation are the simulator's; grant the microphone first (`xcrun simctl privacy <udid> grant
/// microphone <bundle id>`), so its prompt does not cover "Calling…". On the iPhone the tap is a system call (the
/// Simulator's stand-in, `SimulatedCallSystem`), whose screen says "Calling…" at once; on the iPad it is the voice chat in
/// the app, and "Calling…" takes the composer's place.
final class StarterCallUITests: XCTestCase {
    private static let newConversation = ["-app.tab", "assistant", "-tab", "assistant", "-newAssistant", "YES"]

    override func setUpWithError() throws {
        continueAfterFailure = false
    }

    private var hub: String {
        get throws {
            guard let hub = ProcessInfo.processInfo.environment["PERSONA_VOICE_HUB"] else {
                throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_VOICE=1 (PERSONA_VOICE_HUB)")
            }
            return hub
        }
    }

    private func launch() throws -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + (try hub).addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-AppleLanguages", "(zh-Hans)", "-UIPreferredContentSizeCategoryName",
                               "UICTContentSizeCategoryL"] + Self.newConversation
        app.launchPinned()
        // A fresh install asks once to send notifications; the prompt would cover the page in the shots.
        let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["允许", "Allow"] where board.buttons[label].waitForExistence(timeout: 2) { // i18n-ignore: the system's own button
            board.buttons[label].tap()
        }
        return app
    }

    @MainActor private func shot(_ name: String, _ app: XCUIApplication) {
        let image = app.screenshot()
        let attachment = XCTAttachment(screenshot: image)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? image.pngRepresentation.write(to: URL(fileURLWithPath: dir + "/\(name).png"))
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any)[id].firstMatch
    }

    /// The new-conversation page has the composer's phone icon, saying what it does, and its tap enters "Calling…" at
    /// once, while the conversation opens (the mock holds its start): the call screen on the iPhone, the composer's
    /// row on the iPad.
    @MainActor func testTheNewConversationCallsFromItsPhoneIcon() throws {
        let app = try launch()
        // The iPad's page at its widest, landscape (the phone stays upright).
        if UIDevice.current.userInterfaceIdiom == .pad { XCUIDevice.shared.orientation = .landscapeLeft }
        let icon = element(app, "shell-composer-voice")
        // The first launch after an install can take a minute before the page answers.
        XCTAssertTrue(icon.waitForExistence(timeout: 90), "no phone icon on the new conversation\n\(app.debugDescription)")
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        if phone {
            XCTAssertTrue(icon.label.hasPrefix("给 ") && icon.label.hasSuffix(" 打电话"), "the icon says it calls the assistant: \(icon.label)") // i18n-ignore: the zh-Hans label
        } else {
            XCTAssertEqual(icon.label, "开始语音对话", "the iPad's icon is the voice chat in the app") // i18n-ignore: the zh-Hans label
        }
        sleep(2)
        shot("starter-call-button", app)

        icon.tap()
        if phone {
            XCTAssertTrue(element(app, "call-screen").waitForExistence(timeout: 3), "no call screen at once\n\(app.debugDescription)")
            let line = element(app, "call-state")
            XCTAssertTrue(line.waitForExistence(timeout: 3), "no call line\n\(app.debugDescription)")
            XCTAssertEqual(line.label, "正在呼叫…", "the call screen says Calling… while the conversation opens") // i18n-ignore: the zh-Hans line
            let opening = element(app, "call-detail")
            XCTAssertTrue(opening.waitForExistence(timeout: 3), "no line under the name while the conversation opens\n\(app.debugDescription)")
            XCTAssertTrue(opening.label.contains("打开对话"), "the line says the conversation is opening: \(opening.label)") // i18n-ignore: the zh-Hans line
        } else {
            XCTAssertTrue(element(app, "voice-dialing").waitForExistence(timeout: 3), "no Calling… row at once\n\(app.debugDescription)")
            XCTAssertTrue(element(app, "voice-dialing-hang-up").exists)
            XCTAssertFalse(icon.exists, "the row takes the composer's place")
            XCTAssertFalse(element(app, "starter-opening").exists, "the row says the conversation is opening; the page says it once")
        }
        sleep(1)
        shot("starter-calling", app)

        // The conversation opens (the mock holds its start), the page moves there and the call connects in it: on the
        // iPhone its running time, and under Minimize the conversation with the call's bar in the composer's place; on
        // the iPad the bar takes the place of "Calling…". The Simulator records through the Mac's microphone: a Mac
        // without one ends the call on the audio note instead (docs/operations/testing.md).
        if phone {
            XCTAssertTrue(element(app, "call-duration").waitForExistence(timeout: 60), "the call never connected\n\(app.debugDescription)")
            sleep(1)
            shot("starter-connected", app)
            element(app, "call-minimise").tap()
        }
        XCTAssertTrue(element(app, "voice-bar").waitForExistence(timeout: phone ? 10 : 60),
                      "the page is not on the called conversation\n\(app.debugDescription)")
        XCTAssertFalse(element(app, "voice-dialing").exists)
        sleep(1)
        shot("starter-in-conversation", app)
        element(app, "voice-end").tap()
    }

    /// Hung up while the conversation opens: the hub may still open it, so the page waits for the start to settle and
    /// says why ("Opening the conversation…", no phone icon), then has its icon again.
    @MainActor func testAHangUpWhileItOpensSaysWhyThePageWaits() throws {
        let app = try launch()
        if UIDevice.current.userInterfaceIdiom == .pad { XCUIDevice.shared.orientation = .landscapeLeft }
        let icon = element(app, "shell-composer-voice")
        XCTAssertTrue(icon.waitForExistence(timeout: 90), "no phone icon on the new conversation\n\(app.debugDescription)")
        icon.tap()
        let hangUp = element(app, UIDevice.current.userInterfaceIdiom == .phone ? "call-end" : "voice-dialing-hang-up")
        XCTAssertTrue(hangUp.waitForExistence(timeout: 3), "no hang-up while it calls\n\(app.debugDescription)")
        hangUp.tap()

        let opening = element(app, "starter-opening")
        XCTAssertTrue(opening.waitForExistence(timeout: 5), "the page does not say why it waits\n\(app.debugDescription)")
        XCTAssertTrue(opening.label.contains("正在打开对话"), "the line says the conversation is opening: \(opening.label)") // i18n-ignore: the zh-Hans line
        XCTAssertFalse(icon.exists, "no phone icon while the start holds the page")
        sleep(1)
        shot("starter-opening-after-hang-up", app)

        XCTAssertTrue(icon.waitForExistence(timeout: 60), "the page never has its icon again\n\(app.debugDescription)")
        XCTAssertFalse(opening.exists)
    }
}
