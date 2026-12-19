import XCTest

/// Settings › Extensions › the voice extension: the realtime service's Key and the TTS endpoint's TTS Key, each shown as set or not,
/// and each set, replaced and cleared on the phone as on the web. Against scripts/mock/mock_hub.py with
/// MOCK_EXTENSIONS=1 MOCK_VOICE_EXTENSION=1 (a hub that refuses a key before its address, 400 `needs_url`: its words
/// show in the key's sheet, which keeps the typed key, and Save goes through once the address is saved) or
/// MOCK_VOICE_EXTENSION=keys (a hub that takes a key without its address):
/// `TEST_RUNNER_PERSONA_VOICE_EXTENSION_HUB=http://127.0.0.1:<port>`. `TEST_RUNNER_PERSONA_SHOTS=<dir>` keeps the
/// screenshots, named by `TEST_RUNNER_PERSONA_VOICE_EXTENSION_APPEARANCE` (light / dark: set with `simctl ui … appearance`).
/// The header's "Still needs" line (#28972) goes where what is missing is set: the address field, then the Key's sheet.
final class VoiceExtensionKeysUITests: XCTestCase {
    /// Each key, the address it is only sent to, an address to save there, and the hub's words while that is empty.
    private static let keys: [(name: String, address: String, url: String, needsURL: String)] = [
        ("key", "url", "wss://voice.example.com/v1/live", "先填服务地址，再设置 Key：Key 只发给这个地址"), // i18n-ignore: hub output
        ("tts_key", "tts_url", "https://tts.example.com/v1/audio/speech", "先填 TTS 服务地址，再设置 TTS Key：Key 只发给这个地址"), // i18n-ignore: hub output
    ]

    @MainActor func testSetReplaceAndClearBothKeys() async throws {
        let env = ProcessInfo.processInfo.environment
        guard let hub = env["PERSONA_VOICE_EXTENSION_HUB"] else {
            throw XCTSkip("needs mock_hub.py with MOCK_EXTENSIONS=1 MOCK_VOICE_EXTENSION=1|keys (PERSONA_VOICE_EXTENSION_HUB)")
        }
        continueAfterFailure = false
        let look = env["PERSONA_VOICE_EXTENSION_APPEARANCE"] ?? "light"
        // Every run starts with no address and no key, whatever the last one left; whether this hub wants the address
        // first is what it answers to a key without one (a hub that takes it has the key cleared again).
        try await send(hub, "PUT", "config", ["config": [String: String]()])
        let probe = try await send(hub, "PUT", "secrets/key", ["value": "probe-0000"])
        let refusesBeforeAddress = probe == 400
        for key in Self.keys { try await send(hub, "DELETE", "secrets/\(key.name)") }

        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair, "-tab", "settings", "-openPlugin", "voice"]
        app.launchPinned()
        func shot(_ name: String) {
            guard let dir = env["PERSONA_SHOTS"] else { return }
            try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appending(path: "voice-keys-\(name)-\(look).png"))
        }
        let value = app.secureTextFields["plugin-secret-value"]
        let save = app.buttons["plugin-secret-save"]

        XCTAssertTrue(app.switches["plugin-enabled"].waitForExistence(timeout: 30), "no extension page:\n\(app.debugDescription)")
        for key in Self.keys {
            let row = app.buttons["plugin-secret-\(key.name)"]
            reveal(row, in: app)
            XCTAssertTrue(row.isHittable, "no row for \(key.name):\n\(app.debugDescription)")
            XCTAssertTrue(row.label.contains("未设置"), "\(key.name) is not shown as not set: \(row.label)")
            shot("\(key.name)-not-set")

            // Set: typed hidden, saved, then only shown as set.
            row.tap()
            XCTAssertTrue(value.waitForExistence(timeout: 5))
            value.tap()
            value.typeText("sk-voice-\(key.name)-first")
            save.tap()
            if refusesBeforeAddress {
                // The hub's words in the sheet, which keeps the typed key: not a Save that does nothing.
                let refused = app.staticTexts["plugin-secret-refused"]
                XCTAssertTrue(refused.waitForExistence(timeout: 10), "the hub's needs_url says nothing in the sheet:\n\(app.debugDescription)")
                XCTAssertEqual(refused.label, key.needsURL)
                XCTAssertTrue(value.exists && save.exists, "the sheet closed on a refusal")
                shot("\(key.name)-needs-address")
                // The address saved meanwhile (the form's own Save is ExtensionSettingsTests'): the same Save goes through.
                try await setAddress(hub, key.address, key.url)
                save.tap()
            }
            XCTAssertTrue(value.waitForNonExistence(timeout: 10), "the sheet did not close after Save:\n\(app.debugDescription)")
            XCTAssertTrue(waitUntil { row.label.contains("已设置") }, "\(key.name) is not shown as set: \(row.label)")
            XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "sk-voice")).firstMatch.exists,
                           "a key is never shown")
            shot("\(key.name)-set")

            // Replace: a new value over the one set.
            reveal(row, in: app)
            row.tap()
            XCTAssertTrue(value.waitForExistence(timeout: 5))
            XCTAssertEqual(value.placeholderValue, "输入新的值替换")
            value.tap()
            value.typeText("sk-voice-\(key.name)-second")
            save.tap()
            XCTAssertTrue(value.waitForNonExistence(timeout: 10), "the replacing Save did not go through:\n\(app.debugDescription)")
            XCTAssertTrue(waitUntil { row.label.contains("已设置") })

            // Clear.
            reveal(row, in: app)
            row.tap()
            let clear = app.buttons["清除"]
            XCTAssertTrue(clear.waitForExistence(timeout: 5), "no Clear for a set key:\n\(app.debugDescription)")
            clear.tap()
            XCTAssertTrue(value.waitForNonExistence(timeout: 10))
            reveal(row, in: app)
            XCTAssertTrue(waitUntil { row.label.contains("未设置") }, "\(key.name) is not shown as cleared: \(row.label)")
            let secrets = try await secretsSet(hub)
            XCTAssertEqual(secrets[key.name], false, "the hub still has \(key.name)")
        }
        PasswordPrompt.assertNone(app, "the voice extension's keys")
    }

    /// The built-in's "Still needs" line names its address and Key in words and marks no secret required: tapped, it takes
    /// the keyboard to the address field while both are missing (what the extension's `/info` says it lacks), and once the
    /// address is saved it opens the Key's sheet.
    @MainActor func testStillNeedsOpensTheAddressThenTheKey() async throws {
        let env = ProcessInfo.processInfo.environment
        guard let hub = env["PERSONA_VOICE_EXTENSION_HUB"] else {
            throw XCTSkip("needs mock_hub.py with MOCK_EXTENSIONS=1 MOCK_VOICE_EXTENSION=1|keys (PERSONA_VOICE_EXTENSION_HUB)")
        }
        continueAfterFailure = false
        let look = env["PERSONA_VOICE_EXTENSION_APPEARANCE"] ?? "light"
        try await send(hub, "PUT", "config", ["config": [String: String]()])
        for key in Self.keys { try await send(hub, "DELETE", "secrets/\(key.name)") }

        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair, "-tab", "settings", "-openPlugin", "voice"]
        app.launchPinned()
        func shot(_ name: String) {
            guard let dir = env["PERSONA_SHOTS"] else { return }
            try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appending(path: "voice-still-needs-\(name)-\(look).png"))
        }
        XCTAssertTrue(app.switches["plugin-enabled"].waitForExistence(timeout: 30), "no extension page:\n\(app.debugDescription)")
        let line = app.buttons["plugin-needs-setup"]
        XCTAssertTrue(line.waitForExistence(timeout: 10), "the Still needs line opens nothing:\n\(app.debugDescription)")
        XCTAssertTrue(line.label.contains("实时语音服务的地址和 Key"), line.label) // i18n-ignore: hub output
        shot("address-and-key")

        // Both missing: the address first, its field ready to type in.
        line.tap()
        let focused = app.textFields.matching(NSPredicate(format: "hasKeyboardFocus == true")).firstMatch
        XCTAssertTrue(focused.waitForExistence(timeout: 10), "no field took the keyboard:\n\(app.debugDescription)")
        XCTAssertTrue(app.descendants(matching: .any)["plugin-field-url"].firstMatch.isHittable, "the address field is not on screen")
        shot("address-field")
        focused.typeText(Self.keys[0].url + "\n")
        let saveForm = app.buttons["plugin-save"]
        reveal(saveForm, in: app)
        saveForm.tap()
        XCTAssertTrue(waitUntil { (try? self.configValue(hub, "url")) == Self.keys[0].url }, "the address was not saved")

        // The address saved: the Key is what is missing, and the line opens its sheet.
        reveal(line, in: app)
        XCTAssertTrue(waitUntil { line.label.contains("实时语音服务的 Key") }, line.label) // i18n-ignore: hub output
        line.tap()
        let value = app.secureTextFields["plugin-secret-value"]
        XCTAssertTrue(value.waitForExistence(timeout: 10), "the line did not open the Key's sheet:\n\(app.debugDescription)")
        XCTAssertTrue(app.navigationBars["API Key"].exists, "the sheet is not the Key's:\n\(app.debugDescription)")
        shot("key-sheet")
        value.tap()
        value.typeText("sk-voice-still-needs")
        app.buttons["plugin-secret-save"].tap()
        XCTAssertTrue(value.waitForNonExistence(timeout: 10), "the Key was not saved:\n\(app.debugDescription)")
        XCTAssertTrue(waitUntil { !line.exists }, "still needs something:\n\(app.debugDescription)")
        let secrets = try await secretsSet(hub)
        XCTAssertEqual(secrets["key"], true)
        shot("set-up")
    }

    /// A value of the voice extension's saved settings on the mock, read synchronously for `waitUntil`.
    private func configValue(_ hub: String, _ field: String) throws -> String? {
        var req = URLRequest(url: URL(string: hub + "/api/v1/plugins/voice/-/")!)
        req.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        let box = ConfigBox()
        let done = DispatchSemaphore(value: 0)
        URLSession.shared.dataTask(with: req) { data, _, _ in
            box.value = data.flatMap { (try? JSONSerialization.jsonObject(with: $0) as? [String: Any])?["config"] as? [String: Any] }?[field] as? String
            done.signal()
        }.resume()
        _ = done.wait(timeout: .now() + 5)
        return box.value
    }

    private final class ConfigBox: @unchecked Sendable { var value: String? }

    /// One request to the voice extension's page on the mock; its status.
    @discardableResult
    private func send(_ hub: String, _ method: String, _ rest: String, _ body: [String: Any]? = nil) async throws -> Int {
        var req = URLRequest(url: URL(string: hub + "/api/v1/plugins/voice/-/" + rest)!)
        req.httpMethod = method
        req.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        let (_, response) = try await URLSession.shared.data(for: req)
        return (response as? HTTPURLResponse)?.statusCode ?? 0
    }

    private func setAddress(_ hub: String, _ field: String, _ url: String) async throws {
        var req = URLRequest(url: URL(string: hub + "/api/v1/plugins/voice/-/")!)
        req.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        let (data, _) = try await URLSession.shared.data(for: req)
        var config = (try JSONSerialization.jsonObject(with: data) as? [String: Any])?["config"] as? [String: Any] ?? [:]
        config[field] = url
        let status = try await send(hub, "PUT", "config", ["config": config])
        XCTAssertEqual(status, 200)
    }

    private func secretsSet(_ hub: String) async throws -> [String: Bool] {
        var req = URLRequest(url: URL(string: hub + "/api/v1/plugins/voice/-/")!)
        req.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        let (data, _) = try await URLSession.shared.data(for: req)
        let secrets = (try JSONSerialization.jsonObject(with: data) as? [String: Any])?["secrets"] as? [[String: Any]] ?? []
        return Dictionary(uniqueKeysWithValues: secrets.compactMap { s in (s["name"] as? String).map { ($0, s["set"] as? Bool ?? false) } })
    }

    /// Scrolls the page until `element` is on screen. The list is lazy, and the page changes above the keys while they
    /// change (the extension starts running with a key and stops without one), so a row can end up either way off it.
    @MainActor private func reveal(_ element: XCUIElement, in app: XCUIApplication) {
        guard !(element.exists && element.isHittable) else { return }
        for _ in 0..<6 where !(element.exists && element.isHittable) { app.swipeDown() }
        for _ in 0..<12 where !(element.exists && element.isHittable) { app.swipeUp() }
    }

    private func waitUntil(_ ok: () -> Bool) -> Bool {
        let deadline = Date.now.addingTimeInterval(10)
        while Date.now < deadline { if ok() { return true }; usleep(200_000) }
        return false
    }
}
