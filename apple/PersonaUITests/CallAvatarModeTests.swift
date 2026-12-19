import XCTest

/// The call avatar's display modes (#30533, docs/apple/calls.md "The avatar's video"), on the call screen's sample with a
/// sample avatar of abstract shapes (`-showCallSample connected -showCallSampleAvatar portrait`: a 448 x 768 portrait
/// with its poster, no system, no audio, no hub behind the avatar), paired with scripts/mock/mock_hub.py:
///   MOCK_VOICE=1 PORT=<port> python3 scripts/mock/mock_hub.py
///   TEST_RUNNER_PERSONA_VOICE_HUB=http://127.0.0.1:<port>
///   TEST_RUNNER_PERSONA_SHOTS=<dir>     screenshots, one file per mode, for the PR
/// The three-way switch changes the page at once and the choice is kept for the next launch; Full Screen gives the page
/// back as a banner while a card waits for the owner.
final class CallAvatarModeTests: XCTestCase {
    private static let main = ["-app.tab", "assistant", "-tab", "assistant", "-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001"]
    private static let full = "全屏" // i18n-ignore: the zh-Hans labels the test runs in
    private static let side = "边看边聊" // i18n-ignore
    private static let voice = "只语音" // i18n-ignore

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

    @MainActor private func launch(_ sample: String = "connected", extra: [String] = []) throws -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + (try hub).addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-AppleLanguages", "(zh-Hans)", "-UIPreferredContentSizeCategoryName",
                               "UICTContentSizeCategoryL", "-showCallSample", sample, "-showCallSampleAvatar", "portrait"]
            + Self.main + extra
        app.launchPinned()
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

    /// The avatar's box: its one element, a picture while its poster or video shows (the sample has both).
    private func box(_ app: XCUIApplication) -> XCUIElement {
        element(app, "call-avatar")
    }

    /// Full Screen fills the page behind the words and the controls; Side by Side is a banner over them, about two fifths
    /// of the page, the name under it; Voice Only has no box at all; the controls never move. The choice is the one the
    /// next launch shows.
    @MainActor func testSwitchingTheDisplayMode() throws {
        let app = try launch()
        let modes = app.segmentedControls["call-avatar-mode"]
        XCTAssertTrue(modes.waitForExistence(timeout: 30), "no display mode\n\(app.debugDescription)")
        modes.buttons[Self.full].tap()
        let page = app.windows.firstMatch.frame
        let end = app.buttons["call-end"]
        XCTAssertTrue(end.waitForExistence(timeout: 5))
        sleep(1) // settled
        let controls = end.frame
        var frame = box(app).frame
        XCTAssertEqual(frame.height, page.height, accuracy: 2, "Full Screen: not the page's height \(frame) in \(page)")
        XCTAssertLessThan(element(app, "call-title").frame.maxY, page.height / 2, "Full Screen: the name is not at the top")
        shot("avatar-mode-full", app)

        modes.buttons[Self.side].tap()
        sleep(1)
        frame = box(app).frame
        XCTAssertLessThan(frame.height, page.height * 0.6, "Side by Side: not a banner \(frame)")
        XCTAssertGreaterThan(frame.height, page.height * 0.3, "Side by Side: too small a banner \(frame)")
        XCTAssertEqual(frame.minY, page.minY, accuracy: 1, "Side by Side: the banner is not at the top")
        XCTAssertGreaterThanOrEqual(element(app, "call-title").frame.minY, frame.maxY - 1, "Side by Side: the name is not under it")
        XCTAssertEqual(end.frame.minY, controls.minY, accuracy: 1, "the controls moved")
        shot("avatar-mode-side", app)

        modes.buttons[Self.voice].tap()
        sleep(1)
        XCTAssertFalse(element(app, "call-avatar").exists && element(app, "call-avatar").frame.height > 300, "Voice Only: still a box")
        XCTAssertEqual(end.frame.minY, controls.minY, accuracy: 1, "the controls moved")
        shot("avatar-mode-voice", app)
        app.terminate()

        // Kept on the device: the next launch is Voice Only too.
        let again = try launch()
        let kept = again.segmentedControls["call-avatar-mode"]
        XCTAssertTrue(kept.waitForExistence(timeout: 30), "no display mode after a relaunch")
        XCTAssertTrue(kept.buttons[Self.voice].isSelected, "the mode was not kept")
        kept.buttons[Self.full].tap()
        XCTAssertTrue(kept.buttons[Self.full].isSelected)
        again.terminate()
    }

    /// An iPad turned: Side by Side is a portrait column beside the words and the controls, as tall as the page.
    @MainActor func testTheColumnOnAnIPadTurned() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("an iPad's layout") }
        XCUIDevice.shared.orientation = .landscapeLeft
        defer { XCUIDevice.shared.orientation = .portrait }
        let app = try launch(extra: ["-callAvatarMode", "side"])
        let modes = app.segmentedControls["call-avatar-mode"]
        XCTAssertTrue(modes.waitForExistence(timeout: 30), "no display mode\n\(app.debugDescription)")
        sleep(2) // settled
        let page = app.windows.firstMatch.frame
        let frame = box(app).frame
        XCTAssertGreaterThan(page.width, page.height, "not turned")
        XCTAssertLessThanOrEqual(frame.width, page.width * 0.41, "the column is wider than its share: \(frame)")
        XCTAssertGreaterThan(frame.height, page.height * 0.7, "the portrait's column is not as tall as the page: \(frame)")
        XCTAssertLessThan(frame.maxX, element(app, "call-title").frame.minX, "the words are not beside the column")
        screenShot("avatar-ipad-side-landscape")
        app.terminate()
    }

    /// An iPad's voice chat in the app (its composer's phone icon) with the mock's avatar: the avatar's box in a column
    /// beside the conversation.
    @MainActor func testTheIPadVoiceChatShowsTheAvatarBesideTheConversation() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("an iPad's voice chat") }
        let hub = try hub
        _ = try Data(contentsOf: URL(string: hub + "/mock/voice2?avatar=on&avatar_video=on&avatar_reply=off")!)
        defer { _ = try? Data(contentsOf: URL(string: hub + "/mock/voice2?avatar=off")!) }
        XCUIDevice.shared.orientation = .landscapeLeft
        defer { XCUIDevice.shared.orientation = .portrait }
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-AppleLanguages", "(zh-Hans)", "-callAvatarMode", "side"] + Self.main
        app.launchPinned()
        let icon = element(app, "shell-composer-voice")
        XCTAssertTrue(icon.waitForExistence(timeout: 90), "no phone icon\n\(app.debugDescription)")
        sleep(2)
        icon.tap()
        let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let allow = board.buttons.matching(NSPredicate(format: "label IN %@", ["Allow", "允许"])).firstMatch // i18n-ignore: the system's own button
        if allow.waitForExistence(timeout: 5) { allow.tap() }
        // The box's one element: a picture once the mock's video shows.
        let picture = element(app, "voice-avatar")
        XCTAssertTrue(picture.waitForExistence(timeout: 30), "no avatar beside the conversation\n\(app.debugDescription)")
        sleep(2) // settled
        let page = app.windows.firstMatch.frame
        let frame = picture.frame
        XCTAssertLessThanOrEqual(frame.width, page.width * 0.41, "the column is wider than its share: \(frame)")
        // The mock's video is square: the box is a square (no bare blocks above or below it), under the top bar.
        XCTAssertEqual(frame.width, frame.height, accuracy: 2, "the box is not the video's shape: \(frame)")
        let share = element(app, "assistant-share")
        if share.exists { XCTAssertGreaterThan(frame.minY, share.frame.maxY, "the column starts under the top bar: \(frame) / \(share.frame)") }
        screenShot("avatar-ipad-voice-chat")
        app.terminate()
    }

    /// The whole screen, drawn the way it is turned: the app's own screenshot comes out garbled on an iPad turned.
    @MainActor private func screenShot(_ name: String) {
        var image = XCUIScreen.main.screenshot().image
        if image.imageOrientation != .up {
            let format = UIGraphicsImageRendererFormat()
            format.scale = image.scale
            let source = image
            image = UIGraphicsImageRenderer(size: source.size, format: format).image { _ in source.draw(at: .zero) }
        }
        let attachment = XCTAttachment(image: image)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"], let png = image.pngData() else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? png.write(to: URL(fileURLWithPath: dir + "/\(name).png"))
    }

    /// Full Screen gives a phone's page back as the banner while a card waits for the owner (`asking`), as Side by Side.
    @MainActor func testACardWaitingTurnsFullScreenIntoTheBanner() throws {
        let app = try launch("asking", extra: ["-callAvatarMode", "full"])
        let modes = app.segmentedControls["call-avatar-mode"]
        XCTAssertTrue(modes.waitForExistence(timeout: 30), "no display mode\n\(app.debugDescription)")
        XCTAssertTrue(modes.buttons[Self.full].isSelected)
        sleep(1)
        let page = app.windows.firstMatch.frame
        let frame = box(app).frame
        if UIDevice.current.userInterfaceIdiom == .phone {
            XCTAssertLessThan(frame.height, page.height * 0.6, "a card waits: not the banner \(frame)")
        }
        shot("avatar-mode-full-asking", app)
        app.terminate()
    }
}
