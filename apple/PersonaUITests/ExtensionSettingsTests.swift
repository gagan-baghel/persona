import XCTest

/// Settings › Integrations › Extensions (docs/extensions/extensions.md): the list, a plugin's page with its form drawn from its schema, a secret filled in
/// (and never shown again), a setting the hub refuses shown beside its field. Against scripts/mock/mock_hub.py with
/// MOCK_EXTENSIONS=1: `TEST_RUNNER_PERSONA_EXTENSIONS_HUB=http://127.0.0.1:<port>`; `TEST_RUNNER_PERSONA_SHOTS=<dir>` keeps the
/// screenshots, named by `TEST_RUNNER_PERSONA_EXTENSIONS_APPEARANCE` (light / dark: set with `simctl ui … appearance`).
final class ExtensionSettingsTests: XCTestCase {
    @MainActor func testSetUpAnExtension() throws {
        let env = ProcessInfo.processInfo.environment
        guard let hub = env["PERSONA_EXTENSIONS_HUB"] else { throw XCTSkip("needs mock_hub.py with MOCK_EXTENSIONS=1 (PERSONA_EXTENSIONS_HUB)") }
        let look = env["PERSONA_EXTENSIONS_APPEARANCE"] ?? "light"
        func shot(_ app: XCUIApplication, _ name: String) {
            guard let dir = env["PERSONA_SHOTS"] else { return }
            try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appending(path: "plugins-\(name)-\(look).png"))
        }
        func save(_ app: XCUIApplication) {
            let action = app.buttons["plugin-save"]
            for _ in 0..<12 where !action.isHittable { app.swipeUp() }
            XCTAssertTrue(action.isHittable, "Save is at the end of Extension configuration")
            action.tap()
        }
        // The system's notification prompt, on a fresh simulator: answered so it covers nothing.
        addUIInterruptionMonitor(withDescription: "notifications") { alert in
            for label in ["允许", "Allow"] where alert.buttons[label].exists { alert.buttons[label].tap(); return true }
            return false
        }
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair, "-tab", "settings"]
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["允许", "Allow"] where springboard.buttons[label].waitForExistence(timeout: 3) { springboard.buttons[label].tap() }

        let entry = try app.settingsLegacyIntegrationRow("extensions")
        shot(app, "home")
        entry.tap()

        let notes = app.buttons["plugin-example-notes"]
        XCTAssertTrue(notes.waitForExistence(timeout: 15), "no plugin list:\n\(app.debugDescription)")
        let telegram = app.buttons["plugin-telegram"]
        let voice = app.buttons["plugin-voice"]
        // The loaded usage card can push these lazy rows below the viewport; waiting alone never creates them.
        for _ in 0..<8 where !(telegram.exists && voice.exists) { app.swipeUp() }
        XCTAssertTrue(telegram.exists && voice.exists)
        shot(app, "list")
        for _ in 0..<8 where !notes.isHittable { app.swipeDown() }
        notes.tap()

        XCTAssertTrue(app.staticTexts["还缺：密钥「API Key」"].waitForExistence(timeout: 10), "no 还缺:\n\(app.debugDescription)")
        shot(app, "detail")
        // A setting the hub refuses: said beside the field, the draft kept.
        let url = app.textFields.matching(NSPredicate(format: "placeholderValue CONTAINS %@", "notes.example.com")).firstMatch
        XCTAssertTrue(url.waitForExistence(timeout: 5), "no 服务地址 field")
        url.tap()
        url.typeText("nope\n") // Return dismisses the keyboard; it does not submit the form
        save(app)
        let refusal = app.staticTexts["要是一个网址"]
        for _ in 0..<12 where !refusal.exists { app.swipeDown() }
        XCTAssertTrue(refusal.waitForExistence(timeout: 5), "the refused field says nothing:\n\(app.debugDescription)")
        shot(app, "refused")
        for _ in 0..<12 where !url.isHittable { app.swipeDown() }
        url.tap()
        for _ in 0..<4 { url.typeText(XCUIKeyboardKey.delete.rawValue) }
        url.typeText("https://notes.example.org\n") // return: the keyboard goes, nothing is covered
        save(app)
        XCTAssertTrue(app.staticTexts["要是一个网址"].waitForNonExistence(timeout: 5))

        // The secret: typed in hidden, saved, then only Set.
        let secret = app.buttons["plugin-secret-api_key"]
        for _ in 0..<6 where !(secret.exists && secret.isHittable) { app.swipeUp() }
        secret.tap()
        let value = app.secureTextFields["plugin-secret-value"]
        XCTAssertTrue(value.waitForExistence(timeout: 5))
        value.tap()
        value.typeText("s3cret-value")
        shot(app, "secret")
        app.buttons["plugin-secret-save"].tap()
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "已设置")).firstMatch.waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "s3cret")).firstMatch.exists, "a secret is never shown")
        PasswordPrompt.assertNone(app, "a plugin's secret")
        for _ in 0..<6 { app.swipeDown() }
        XCTAssertTrue(app.staticTexts["正在运行"].waitForExistence(timeout: 5),
                      "set up, it runs:\n\(app.debugDescription)")
        shot(app, "running")
    }
}
