import XCTest

/// Reply Animation (#26224): its switch in Settings › Appearance, and a reply streamed into the Persona conversation, a
/// picture every 0.3 s while it arrives (each ends between words with the switch on). Pictures only: against
/// scripts/mock/mock_hub.py (TEST_RUNNER_PERSONA_MOCK_HUB=…) with TEST_RUNNER_PERSONA_SHOTS=<folder>, in
/// TEST_RUNNER_PERSONA_SHOTS_APPEARANCE (light or dark); TEST_RUNNER_PERSONA_REPLY_MOTION=0 turns the switch off.
/// Each case prints `STREAM <case> start|end <epoch>` around the stream, for cutting a screen recording to it.
final class ReplyMotionUITests: XCTestCase {
    private var app: XCUIApplication!
    private var hub = ""
    private var folder = ""
    /// The Persona conversation the mock has by default.
    private let persona = "server/b2e4d6f8-0000-4000-8000-000000000001"
    /// English and Chinese, so both kinds of word show.
    private let reply = """
    Here is the plan for Saturday. Leave at 8:30 to beat the traffic, then stop for breakfast in the old town.

    周六的安排：上午去湖边散步，中午在老街吃饭，下午三点前回来。Bring a light jacket; it gets windy by the water.
    """

    override func setUpWithError() throws {
        continueAfterFailure = false
        let env = ProcessInfo.processInfo.environment
        guard let folder = env["PERSONA_SHOTS"] else { throw XCTSkip("needs TEST_RUNNER_PERSONA_SHOTS") }
        guard let hub = env["PERSONA_MOCK_HUB"] else { throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)") }
        self.folder = folder
        self.hub = hub
        _ = try? Data(contentsOf: URL(string: hub + "/mock/reset")!)
    }

    @MainActor func testSettingsShot() {
        launch(["-tab", "settings"])
        let row = app.settingsEntry("settings-appearance")
        XCTAssertTrue(row.waitForExistence(timeout: 20), "no Appearance & Navigation on the Settings home:\n\(app.debugDescription)")
        row.tap()
        let toggle = app.descendants(matching: .any).matching(identifier: "settings-reply-motion").firstMatch
        // The page starts with the sidebar's section now, the switch further down: scroll to it once the page is there.
        _ = app.descendants(matching: .any)["settings-color"].firstMatch.waitForExistence(timeout: 10)
        for _ in 0..<6 where !(toggle.exists && toggle.isHittable) { app.swipeUp() }
        let found = toggle.waitForExistence(timeout: 10)
        sleep(1)
        shot("settings") // also without the switch: the same page of an app from before it
        XCTAssertTrue(found, "no Reply Animation switch:\n\(app.debugDescription)")
    }

    @MainActor func testStreamingShots() {
        launch(["-dev.openChat", "", "-tab", "assistant", "-openAssistant", persona])
        sleep(4) // loaded, landed at the newest
        print(String(format: "STREAM streaming start %.3f", Date.now.timeIntervalSince1970))
        var c = URLComponents(string: hub + "/mock/say")!
        // the hub's pace: a delta every 80 ms, each about 3 characters on (a cut lands inside a word most of the time)
        c.queryItems = [URLQueryItem(name: "text", value: reply), URLQueryItem(name: "user", value: "What's the plan for Saturday?"),
                        URLQueryItem(name: "stream", value: "1"), URLQueryItem(name: "steps", value: "60"),
                        URLQueryItem(name: "ms", value: "80")]
        _ = try? Data(contentsOf: c.url!)
        for i in 0..<24 {
            shot(String(format: "stream-%02d", i))
            usleep(300_000)
        }
        print(String(format: "STREAM streaming end %.3f", Date.now.timeIntervalSince1970))
        let end = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "windy by the water")).firstMatch
        XCTAssertTrue(end.waitForExistence(timeout: 10), "the reply's end shows")
    }

    private var motion: String { ProcessInfo.processInfo.environment["PERSONA_REPLY_MOTION"] == "0" ? "NO" : "YES" }
    private var appearance: String { ProcessInfo.processInfo.environment["PERSONA_SHOTS_APPEARANCE"] ?? "light" }

    @MainActor private func launch(_ route: [String]) {
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair, "-ui.scheme", appearance, "-ui.replyMotion", motion] + route
        app.launchPinned()
        // The notification prompt of a fresh install and the icon's alert after a change of look would sit over the pictures.
        for _ in 0..<2 { acceptIconAlert(timeout: 3) }
    }

    @MainActor private func shot(_ name: String) {
        let url = URL(fileURLWithPath: folder).appendingPathComponent("reply-motion-\(name)-\(appearance)-\(motion == "YES" ? "on" : "off").png")
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: url)
    }
}
