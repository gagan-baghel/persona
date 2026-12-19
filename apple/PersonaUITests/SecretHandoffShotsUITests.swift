import XCTest

/// The hand-off card (secret_handoff) as a browser fill or an app's fill (#20352) and as an Agent's hand-off through a
/// launcher script or a shell function (#20563), in each language and appearance, for review shots:
///   PORT=<port> MOCK_SECRET_HANDOFF=fill|app|script|function python3 scripts/mock/mock_hub.py &
///   TEST_RUNNER_PERSONA_SECRET_HANDOFF_HUB=http://127.0.0.1:<port> TEST_RUNNER_PERSONA_SHOTS=<dir> xcodebuild test …
///     -only-testing:PersonaUITests/SecretHandoffShotsUITests
/// It checks the card's words (a fill names the website and no directory, an app's fill the app and its bundle id; an
/// Agent's card names what starts) and writes
/// one image per language and appearance only when PERSONA_SHOTS is set. Without the mock it skips, as other mock suites do.
final class SecretHandoffShotsUITests: XCTestCase {
    /// The mock's main Persona conversation.
    private let main = "server/b2e4d6f8-0000-4000-8000-000000000001"

    @MainActor func testTheCardSaysWhatItFillsOrStarts() throws {
        let env = ProcessInfo.processInfo.environment
        guard let hub = env["PERSONA_SECRET_HANDOFF_HUB"] else {
            throw XCTSkip("needs MOCK_SECRET_HANDOFF=fill|app|script|function scripts/mock/mock_hub.py (PERSONA_SECRET_HANDOFF_HUB)")
        }
        let kind = try cardKind(hub)
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // PERSONA_SHOTS_LANGUAGES (a comma list) narrows the shots to some languages.
        let wanted = env["PERSONA_SHOTS_LANGUAGES"].map { Set($0.split(separator: ",").map(String.init)) }
        let languages = env["PERSONA_SHOTS"] == nil ? [("zh-Hans", "zh_CN")]
            : [("en", "en_US"), ("zh-Hans", "zh_CN"), ("ja", "ja_JP")].filter { wanted?.contains($0.0) ?? true }
        for (language, locale) in languages {
            for appearance in env["PERSONA_SHOTS"] == nil ? ["light"] : ["light", "dark"] {
                let app = XCUIApplication()
                app.launchArguments = ["-pairURL", pair, "-app.tab", "assistant", "-tab", "assistant", "-openAssistant", main,
                                       "-ui.scheme", appearance, "-AppleLanguages", "(\(language))", "-AppleLocale", locale]
                app.launchPinned()
                acceptIconAlert()
                let variable = app.descendants(matching: .any)["secret-handoff.variable"].firstMatch
                XCTAssertTrue(variable.waitForExistence(timeout: 20), app.debugDescription)
                let launcher = app.descendants(matching: .any)["secret-handoff.launcher"]
                switch kind {
                case "fill":
                    XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS 'login.example.com'")).firstMatch.exists,
                                  "the fill card does not name the website")
                    XCTAssertFalse(launcher.exists, "a fill card names a launcher")
                    XCTAssertFalse(app.staticTexts["https://login.example.com"].exists, "a fill card shows its directory")
                case "app":
                    let appID = app.descendants(matching: .any)["secret-handoff.app-id"]
                    XCTAssertTrue(appID.waitForExistence(timeout: 5) && appID.label == "com.example.signin", "the card does not name the bundle id")
                    XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS 'Example Sign In'")).firstMatch.exists,
                                  "the app fill card does not name the app")
                    XCTAssertFalse(launcher.exists, "an app fill card names a launcher")
                default:
                    XCTAssertTrue(launcher.waitForExistence(timeout: 5), "the card does not say what starts")
                    XCTAssertTrue(launcher.label.contains(kind == "script" ? "~/.local/bin/claude-work" : "cw"), launcher.label)
                }
                for _ in 0..<3 {
                    acceptIconAlert(timeout: 1)
                }
                shot(app, kind: kind, language: language, appearance: appearance)
                app.terminate()
            }
        }
    }

    /// Which card the mock serves: fill, app, script or function.
    private func cardKind(_ hub: String) throws -> String {
        guard let url = URL(string: hub + "/api/v1/interactions"),
              let data = try? Data(contentsOf: url),
              let response = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let rows = response["interactions"] as? [[String: Any]],
              let card = rows.first(where: { $0["id"] as? String == "ix_secret_handoff" }),
              let input = card["tool_input"] as? [String: Any] else {
            throw XCTSkip("the mock serves no hand-off card")
        }
        if input["site"] as? String != nil { return "fill" }
        if input["app"] as? String != nil { return "app" }
        if let kind = input["launcher_kind"] as? String { return kind }
        throw XCTSkip("the mock's hand-off card is neither a fill nor a launcher's (MOCK_SECRET_HANDOFF=fill|app|script|function)")
    }

    private func shot(_ app: XCUIApplication, kind: String, language: String, appearance: String) {
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let name = "secret-handoff-\(kind)-\(UITestStyle.name)-\(language)-\(appearance).png"
        try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appending(path: name))
    }
}
