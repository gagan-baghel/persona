import XCTest

/// The voice avatar's video on the call screen (#29298, docs/apple/calls.md "The avatar's video"), against
/// scripts/mock/mock_hub.py with MOCK_VOICE=1, whose voice extension has a made-up talking face when asked
/// (`/mock/voice2?avatar=on`: an abstract teal picture between replies, an orange one while it speaks, scripts/mock/avatar):
///   MOCK_VOICE=1 PORT=<port> python3 scripts/mock/mock_hub.py
///   TEST_RUNNER_PERSONA_VOICE_HUB=http://127.0.0.1:<port>
///   TEST_RUNNER_PERSONA_SHOTS=<dir>     screenshots and avatar-flow.json, for the PR
/// A real call on the Simulator's stand-in for the system's calls, as `CallScreenTests`' real path (the Simulator
/// records through the Mac's microphone). What shows is read off the screen's pixels where the avatar is: the face's
/// colours are the mock's, the assistant's own picture has neither.
final class CallAvatarVideoTests: XCTestCase {
    private static let main = ["-app.tab", "assistant", "-tab", "assistant", "-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001"]

    /// An iPad has no phone icon for a system call (its phone icon is the voice chat in the app): the call is placed as
    /// Siri, Shortcuts, Recents and urgent calls place it (`-openOwnerCall`), on the same call screen.
    @MainActor private static var pad: Bool { UIDevice.current.userInterfaceIdiom == .pad }

    override func setUpWithError() throws {
        continueAfterFailure = false
        // `PERSONA_ORIENTATION=landscape` (TEST_RUNNER_ in xcodebuild's environment): the call screen turned, on an iPad.
        if ProcessInfo.processInfo.environment["PERSONA_ORIENTATION"] == "landscape" { XCUIDevice.shared.orientation = .landscapeLeft }
    }

    override func tearDownWithError() throws {
        if let hub = try? hub { _ = try? get(hub, "/mock/voice2?avatar=off&avatar_video=on&avatar_reply=off&avatar_answer=200&avatar_pause=500") }
        if XCUIDevice.shared.orientation != .portrait { XCUIDevice.shared.orientation = .portrait }
    }

    private var hub: String {
        get throws {
            guard let hub = ProcessInfo.processInfo.environment["PERSONA_VOICE_HUB"] else {
                throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_VOICE=1 (PERSONA_VOICE_HUB)")
            }
            return hub
        }
    }

    @discardableResult private func get(_ hub: String, _ path: String) throws -> [String: Any] {
        let data = try Data(contentsOf: URL(string: hub + path)!)
        return try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
    }

    @MainActor private func launch(largest: Bool = false) throws -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + (try hub).addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // Side by Side (#30533): the avatar's box at the top of the page on a phone, where the pixels are read.
        app.launchArguments = ["-pairURL", pair, "-AppleLanguages", "(zh-Hans)", "-UIPreferredContentSizeCategoryName",
                               largest ? "UICTContentSizeCategoryAccessibilityXXXL" : "UICTContentSizeCategoryL",
                               "-callAvatarMode", "side"] + Self.main
            + (Self.pad ? ["-openOwnerCall", "YES"] : [])
        app.launchPinned()
        let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["允许", "Allow"] where board.buttons[label].waitForExistence(timeout: 2) { // i18n-ignore: the system's own button
            board.buttons[label].tap()
        }
        return app
    }

    /// The whole screen: the app's own screenshot comes out garbled on an iPad turned to landscape, and holds only part
    /// of the screen for a window that is not the screen's.
    @MainActor private func shot(_ name: String, _ app: XCUIApplication) {
        let image = Self.upright(XCUIScreen.main.screenshot().image)
        let attachment = XCTAttachment(image: image)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"], let png = image.pngData() else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? png.write(to: URL(fileURLWithPath: dir + "/\(name).png"))
    }

    /// A screenshot drawn the way the screen is turned: turned to landscape, its pixels come in the device's own
    /// orientation, and the app's frames would not find what they name in them.
    @MainActor private static func upright(_ image: UIImage) -> UIImage {
        guard image.imageOrientation != .up else { return image }
        let format = UIGraphicsImageRendererFormat()
        format.scale = image.scale
        return UIGraphicsImageRenderer(size: image.size, format: format).image { _ in image.draw(at: .zero) }
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any)[id].firstMatch
    }

    /// A call to the main conversation from its phone icon (on an iPad, placed at launch: `pad`), on the call screen and
    /// connected.
    @MainActor private func call(_ app: XCUIApplication) {
        if !Self.pad {
            let icon = element(app, "shell-composer-voice")
            XCTAssertTrue(icon.waitForExistence(timeout: 90), "no phone icon:\n\(app.debugDescription)")
            sleep(2)
            icon.tap()
        }
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let allow = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Allow", "允许"])).firstMatch // i18n-ignore: the system's own button
        if allow.waitForExistence(timeout: 5) { allow.tap() }
        XCTAssertTrue(element(app, "call-screen").waitForExistence(timeout: Self.pad ? 90 : 15), "no call screen\n\(app.debugDescription)")
        topFrame = .zero
        XCTAssertTrue(element(app, "call-duration").waitForExistence(timeout: 30),
                      "the call never connected (the Simulator must be allowed to record, docs/operations/testing.md)\n\(app.debugDescription)")
    }

    /// What the avatar's box shows: the mock's idle picture (teal), its speaking picture (orange), or neither (the
    /// assistant's own picture, or the poster). Read off the pixels at the left of the picture's middle, beside its disc:
    /// the box is the mock's square picture's shape, fitted (Side by Side, `-callAvatarMode side`, #30533).
    enum Face: String {
        case idle, speaking, own
    }

    /// The box's frame and the screen's width, read once a call is up: every query takes a snapshot of the app's
    /// accessibility tree on its main thread, which would hold up the very pictures being looked at.
    private var topFrame = CGRect.zero
    private var screenWidth: CGFloat = 0

    /// The screenshot's pixels in `box` (points), and the screen's scale.
    @MainActor private func pixels(_ app: XCUIApplication, _ box: (CGRect, CGFloat) -> CGRect) -> (pixels: [UInt8], width: Int, scale: CGFloat)? {
        if topFrame.width == 0 {
            // The box's one element (a picture, or Interrupt Voice): absent only while the own picture shows silently.
            let box = element(app, "call-avatar")
            topFrame = box.exists && box.frame.width > 200 ? box.frame : .zero
            screenWidth = app.frame.width
        }
        let image = Self.upright(XCUIScreen.main.screenshot().image)
        guard let cg = image.cgImage, topFrame.width > 0, screenWidth > 0 else { return nil }
        let scale = CGFloat(cg.width) / screenWidth
        let area = box(topFrame, screenWidth)
        let crop = CGRect(x: area.minX * scale, y: area.minY * scale, width: area.width * scale, height: area.height * scale).integral
        guard let part = cg.cropping(to: crop) else { return nil }
        let w = part.width, h = part.height
        var pixels = [UInt8](repeating: 0, count: w * h * 4)
        let ctx = CGContext(data: &pixels, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4,
                            space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
        ctx?.draw(part, in: CGRect(x: 0, y: 0, width: w, height: h))
        return (pixels, w, scale)
    }

    private static func isTeal(_ p: ArraySlice<UInt8>) -> Bool {
        let r = Int(p[p.startIndex]), g = Int(p[p.startIndex + 1]), b = Int(p[p.startIndex + 2])
        return r < 60 && (120...185).contains(g) && (125...195).contains(b)
    }

    private static func isOrange(_ p: ArraySlice<UInt8>) -> Bool {
        let r = Int(p[p.startIndex]), g = Int(p[p.startIndex + 1]), b = Int(p[p.startIndex + 2])
        return r > 200 && (80...160).contains(g) && b < 70
    }

    @MainActor private func face(_ app: XCUIApplication) -> Face {
        guard let read = pixels(app, { box, _ in
            // The square picture fitted in the box, centred; its left tenth beside the disc, halfway down.
            let side = min(box.width, box.height)
            return CGRect(x: box.midX - side / 2 + side * 0.04, y: box.midY - 20, width: side * 0.1, height: 40)
        }) else { return .own }
        let pixels = read.pixels, w = read.width, h = pixels.count / 4 / max(w, 1)
        var teal = 0, orange = 0
        for i in stride(from: 0, to: pixels.count, by: 4) {
            if Self.isTeal(pixels[i..<i + 3]) { teal += 1 }
            if Self.isOrange(pixels[i..<i + 3]) { orange += 1 }
        }
        // The mock's pictures are that colour there; the assistant's own picture and the box's backdrop have none of it.
        let enough = w * h / 4
        if orange > enough, orange > teal { return .speaking }
        if teal > enough { return .idle }
        return .own
    }

    /// Waits up to `timeout` for the avatar's place to show `want`.
    @MainActor private func wait(for want: Face, _ app: XCUIApplication, timeout: TimeInterval = 15) -> Bool {
        let deadline = Date.now.addingTimeInterval(timeout)
        while Date.now < deadline {
            if face(app) == want { return true }
            Thread.sleep(forTimeInterval: 0.25)
        }
        shot("avatar-no-\(want.rawValue)-face", app)
        return false
    }

    /// The avatar on a call: negotiated (the display mode on the call screen, Side by Side), its idle face as it comes,
    /// its speaking face while the voice speaks, Interrupt Voice in a pause between its words, its last idle face at once
    /// after it and nothing of the cut reply (the mock sends its pictures on until 300 ms after the avatar's answer to the
    /// clear), the assistant's own picture when the pictures stop and again with Voice Only, and the video asked for only
    /// while the call screen shows (minimised: `avatar_view` off).
    @MainActor func testTheAvatarsVideoOnACall() throws {
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=on&avatar_video=on&avatar_reply=off")
        let app = try launch()
        call(app)
        let start = try XCTUnwrap((try get(hub, "/mock/voice2")["starts"] as? [[String: Any]])?.last)
        XCTAssertEqual(start["avatar"] as? [String: [String]], ["video": ["h264"], "audio": ["opus"]])
        let modes = app.segmentedControls["call-avatar-mode"]
        XCTAssertTrue(modes.waitForExistence(timeout: 10), "no display mode\n\(app.debugDescription)")
        XCTAssertTrue(modes.buttons["边看边聊"].isSelected, "Side by Side, as launched") // i18n-ignore: the zh-Hans label the test runs in
        XCTAssertTrue(wait(for: .idle, app), "no idle face")
        shot("avatar-idle", app)

        // The reply pauses 4 s between its words 1 s into its voice (Opus sends nothing then, 5.13).
        try get(hub, "/mock/voice2?avatar_pause=4000&avatar_reply=on")
        XCTAssertTrue(wait(for: .speaking, app, timeout: 8), "no speaking face")
        shot("avatar-speaking", app)
        // Interrupt Voice: the avatar is a button while the reply speaks, in a pause between its words too, though the
        // player ran dry. One tap there cuts it off. The avatar answers the clear 1.5 s later, and its cut reply's
        // pictures come until 300 ms after that (5.13): hidden, while its last idle picture shows.
        try get(hub, "/mock/voice2?avatar_answer=1500")
        let paused = Date.now
        while try get(hub, "/mock/voice2")["avatar_pausing"] as? Bool != true {
            XCTAssertLessThan(Date.now.timeIntervalSince(paused), 8, "the reply never paused")
            Thread.sleep(forTimeInterval: 0.05)
        }
        // Well past the player's lead: nothing left to play.
        Thread.sleep(forTimeInterval: 1)
        XCTAssertEqual(try get(hub, "/mock/voice2")["avatar_pausing"] as? Bool, true, "the pause ended before the tap")
        XCTAssertTrue(app.buttons["call-avatar"].exists, "no Interrupt Voice in a pause between the avatar's words\n\(app.debugDescription)")
        let interrupts = try get(hub, "/mock/voice2")["interrupts"] as? Int ?? 0
        app.buttons["call-avatar"].tap()
        let cut = Date.now
        while try get(hub, "/mock/voice2")["interrupts"] as? Int ?? 0 == interrupts, Date.now.timeIntervalSince(cut) < 2 {
            Thread.sleep(forTimeInterval: 0.05)
        }
        XCTAssertEqual(try get(hub, "/mock/voice2")["interrupts"] as? Int ?? 0, interrupts + 1, "one tap in the pause did not interrupt")
        try get(hub, "/mock/voice2?avatar_pause=500")
        var after: [String] = []
        while Date.now.timeIntervalSince(cut) < 2 {
            let seen = face(app)
            after.append(seen.rawValue)
            if Date.now.timeIntervalSince(cut) > 0.6 {
                XCTAssertEqual(seen, .idle, "not the idle face \(Int(Date.now.timeIntervalSince(cut) * 1000)) ms after the clear, its cut reply's pictures still coming: \(after)")
            }
            Thread.sleep(forTimeInterval: 0.1)
        }
        try get(hub, "/mock/voice2?avatar_answer=200")
        XCTAssertTrue(wait(for: .idle, app, timeout: 5), "the idle face did not come back after the clear")
        shot("avatar-after-clear", app)
        var log = try get(hub, "/mock/voice2")
        XCTAssertFalse((log["avatar_clears"] as? [Int] ?? []).isEmpty, "no clear")
        XCTAssertGreaterThanOrEqual((log["avatar_sent"] as? [String: Int])?["stale"] ?? 0, 1, "no late pictures to drop")

        // The pictures stop: the assistant's own picture after a second; back, the face again.
        try get(hub, "/mock/voice2?avatar_video=stop")
        XCTAssertTrue(wait(for: .own, app, timeout: 5), "the video did not give way when its pictures stopped")
        sleep(1) // settled
        shot("avatar-stalled", app)
        try get(hub, "/mock/voice2?avatar_video=on")
        XCTAssertTrue(wait(for: .idle, app), "the face did not come back")

        // Voice Only: the assistant's own picture, and the hub is told nobody views it.
        modes.buttons["只语音"].tap() // i18n-ignore: the zh-Hans label the test runs in
        XCTAssertTrue(wait(for: .own, app, timeout: 5), "the video stayed with Voice Only")
        sleep(1) // settled
        shot("avatar-switch-off", app)
        log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["avatar_views"] as? [Bool])?.last, false)
        modes.buttons["边看边聊"].tap() // i18n-ignore: the zh-Hans label the test runs in
        XCTAssertTrue(wait(for: .idle, app), "the face did not come back with Side by Side")

        // Minimised: nobody sees it, the hub stops the video; back, it comes again.
        app.buttons["call-minimise"].tap()
        XCTAssertTrue(app.buttons["call-return-bar"].waitForExistence(timeout: 10), "no bar back to the call")
        sleep(1)
        log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["avatar_views"] as? [Bool])?.last, false, "the video was still asked for while minimised")
        let sockets = log["avatar_sockets"] as? Int ?? 0
        app.buttons["call-return-bar"].tap()
        XCTAssertTrue(wait(for: .idle, app), "the face did not come back on the call screen")
        log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["avatar_views"] as? [Bool])?.last, true)
        XCTAssertGreaterThan(log["avatar_sockets"] as? Int ?? 0, sockets, "a new video socket on the way back")
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            let record: [String: Any] = ["after_clear": after, "views": log["avatar_views"] ?? [], "sockets": log["avatar_sockets"] ?? 0,
                                         "sent": log["avatar_sent"] ?? [:], "clears": log["avatar_clears"] ?? []]
            let data = try JSONSerialization.data(withJSONObject: record, options: [.prettyPrinted, .sortedKeys])
            try data.write(to: URL(fileURLWithPath: dir + "/avatar-flow.json"))
        }
        app.buttons["call-end"].tap()
        XCTAssertTrue(element(app, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()
    }

    /// The assistant's own picture stands in whenever the avatar does not speak (5.13): a reply the avatar did not answer
    /// in time comes as the extension's PCM, with the avatar still live (also one whose start came first, going on as PCM
    /// inside that reply); a packet lost on its way ends a run and the
    /// pictures come back from the next keyframe; the avatar leaving the room turns it off (lost). A session that failed
    /// before `ready` (off, create_failed) shows the display mode and the assistant's own picture.
    @MainActor func testTheAssistantsOwnPictureStandsIn() throws {
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=on&avatar_video=on&avatar_reply=off")
        let app = try launch()
        call(app)
        XCTAssertTrue(wait(for: .idle, app), "no idle face")
        try get(hub, "/mock/voice2?avatar_reply=pcm")
        XCTAssertTrue(wait(for: .own, app, timeout: 5), "the video stayed while a reply came as PCM")
        sleep(1) // settled
        shot("avatar-pcm-reply", app)
        XCTAssertGreaterThan((try get(hub, "/mock/voice2")["avatar_sent"] as? [String: Int])?["pcm"] ?? 0, 0)
        try get(hub, "/mock/voice2?avatar_reply=off")
        XCTAssertTrue(wait(for: .idle, app, timeout: 10), "the video did not come back after the PCM reply")
        // A reply whose start came and whose avatar audio does not: 1.5 s on it goes on as PCM inside that same reply.
        try get(hub, "/mock/voice2?avatar_reply=late")
        XCTAssertTrue(wait(for: .own, app, timeout: 6), "the video stayed while the late reply came as PCM")
        try get(hub, "/mock/voice2?avatar_reply=off")
        XCTAssertTrue(wait(for: .idle, app, timeout: 10), "the video did not come back after the late reply")
        try get(hub, "/mock/voice2?avatar_loss=1")
        XCTAssertTrue(wait(for: .idle, app, timeout: 5), "the pictures did not come back from the next keyframe")
        try get(hub, "/mock/voice2?avatar_state=lost")
        XCTAssertTrue(wait(for: .own, app, timeout: 5), "the video stayed with the avatar gone")
        sleep(1) // settled
        shot("avatar-lost", app)
        app.buttons["call-end"].tap()
        XCTAssertTrue(element(app, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()

        try get(hub, "/mock/voice2?avatar=failed")
        let again = try launch()
        call(again)
        XCTAssertTrue(element(again, "call-avatar-mode").waitForExistence(timeout: 10), "no display mode with the avatar negotiated")
        sleep(2)
        XCTAssertEqual(face(again), .own)
        let log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["starts"] as? [[String: Any]])?.last?["avatar"] as? [String: [String]], ["video": ["h264"], "audio": ["opus"]])
        again.buttons["call-end"].tap()
        XCTAssertTrue(element(again, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        again.terminate()
    }

    /// At the largest text size the avatar's box still shows, the words under it, and the display mode keeps its place
    /// beside Minimize (a round button with the three in a menu where the segments do not fit).
    @MainActor func testTheAvatarAtTheLargestTextSize() throws {
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=on&avatar_video=on&avatar_reply=off")
        let app = try launch(largest: true)
        call(app)
        let segments = element(app, "call-avatar-mode"), menu = element(app, "call-avatar-mode-menu")
        XCTAssertTrue(segments.waitForExistence(timeout: 10) || menu.exists, "no display mode\n\(app.debugDescription)")
        let toggle = segments.exists ? segments : menu
        XCTAssertTrue(toggle.isHittable)
        XCTAssertGreaterThanOrEqual(toggle.frame.height, 28)
        // A short page (an iPhone SE's) at this size has no room for any avatar, the round head included: the words say
        // where the call is (as before the video). Nothing to see there; on a taller page a missing avatar fails.
        sleep(3)
        if app.frame.height < 700, element(app, "call-title").frame.minY - element(app, "call-minimise").frame.maxY < 60 {
            app.buttons["call-end"].tap()
            throw XCTSkip("no room for any avatar on this page at the largest text size")
        }
        XCTAssertTrue(wait(for: .idle, app), "no idle face at the largest text size")
        shot("avatar-ax", app)
        app.buttons["call-end"].tap()
        XCTAssertTrue(element(app, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()
    }

    /// An extension without an avatar (an older hub): the start still offers it, nothing new happens: no display mode, the
    /// assistant's own picture, no video asked for, and the voice's audio goes as before.
    @MainActor func testAnOlderHubIsUnchanged() throws {
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=off")
        let before = try get(hub, "/mock/voice2")
        let app = try launch()
        call(app)
        sleep(3)
        XCTAssertFalse(element(app, "call-avatar-mode").exists, "a display mode without an avatar")
        XCTAssertEqual(face(app), .own)
        shot("avatar-older-hub", app)
        let log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["avatar_views"] as? [Bool])?.count, (before["avatar_views"] as? [Bool])?.count, "avatar_view sent to an older hub")
        XCTAssertEqual(log["avatar_sockets"] as? Int, before["avatar_sockets"] as? Int, "a video socket to an older hub")
        XCTAssertGreaterThan(log["audio"] as? Int ?? 0, before["audio"] as? Int ?? 0, "no audio up")
        app.buttons["call-end"].tap()
        XCTAssertTrue(element(app, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()
    }
}
