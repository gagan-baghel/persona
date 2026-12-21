import XCTest

/// Switch all models (`model-switch-all`) and conversation / direction model pins (`model-pick-pin`, #31884),
/// driven by `scripts/mock/mock_hub.py` with `MOCK_SWITCH_ALL=1 MOCK_MODEL_PICK=picked`:
///   PORT=<port> MOCK_SWITCH_ALL=1 MOCK_MODEL_PICK=picked python3 scripts/mock/mock_hub.py &
///   TEST_RUNNER_PERSONA_SWITCH_ALL_HUB=http://127.0.0.1:<port> TEST_RUNNER_PERSONA_SHOTS=<dir> \
///     xcodebuild test ... -only-testing:PersonaUITests/ModelSwitchAllUITests
final class ModelSwitchAllUITests: XCTestCase {
    private var env: [String: String] { ProcessInfo.processInfo.environment }
    private let pickedConversation = "server/b2e4d6f8-0000-4000-8000-000000000002"

    @MainActor private func hub() throws -> String {
        guard let hub = env["PERSONA_SWITCH_ALL_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_SWITCH_ALL=1 MOCK_MODEL_PICK=picked (PERSONA_SWITCH_ALL_HUB)")
        }
        return hub
    }

    private func mockJSON(_ hub: String, path: String) throws -> [String: Any] {
        let url = URL(string: hub + path)!
        let sema = DispatchSemaphore(value: 0)
        var outData: Data?
        var failed: Error?
        URLSession.shared.dataTask(with: url) { data, _, err in
            outData = data
            failed = err
            sema.signal()
        }.resume()
        sema.wait()
        if let failed { throw failed }
        return (try? JSONSerialization.jsonObject(with: outData ?? Data()) as? [String: Any]) ?? [:]
    }

    private func resetMock(_ hub: String) throws {
        _ = try mockJSON(hub, path: "/mock/switch_all?reset=1")
        _ = try mockJSON(hub, path: "/mock/model_pick?reset=1")
    }

    private func pairURL(_ hub: String) -> String {
        "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
    }

    @MainActor private func dismissSystemAlerts() {
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["允许", "Allow", "好", "OK"] where springboard.buttons[label].waitForExistence(timeout: 1) { // i18n-ignore: system alerts
            springboard.buttons[label].tap()
        }
        acceptIconAlert(timeout: 2)
    }

    @MainActor private func launchPaired(_ hub: String, args: [String]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pairURL(hub)] + args
        app.launchPinned()
        dismissSystemAlerts()
        return app
    }

    /// Opens Settings › Model configuration through the unified sidebar (`assistant-sidebar-button` → `sidebar-settings` → Models).
    @MainActor private func launchModelConfiguration(_ hub: String, appearance: String) -> XCUIApplication {
        let app = launchPaired(hub, args: ["-dev.openChat", ""] + appearanceArgs(appearance))
        let sidebar = app.buttons["assistant-sidebar-button"].firstMatch
        XCTAssertTrue(sidebar.waitForExistence(timeout: 25), "Sidebar button missing (\(appearance)):\n\(app.debugDescription)")
        sidebar.tap()

        let settingsBtn = element(app, "sidebar-settings")
        XCTAssertTrue(settingsBtn.waitForExistence(timeout: 15), "Sidebar Settings button missing (\(appearance)):\n\(app.debugDescription)")
        settingsBtn.tap()

        XCTAssertTrue(app.openSettingsCategory("models", timeout: 20), "Settings › Models row missing (\(appearance)):\n\(app.debugDescription)")
        return app
    }

    @MainActor private func appearanceArgs(_ appearance: String) -> [String] {
        switch appearance {
        case "xxxl":
            ["-ui.scheme", "light", "-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"]
        default:
            ["-ui.scheme", appearance]
        }
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) throws {
        guard let dir = env["PERSONA_SHOTS"] else { return }
        acceptIconAlert(timeout: 1)
        try XCUIScreen.main.screenshot().pngRepresentation.write(
            to: URL(fileURLWithPath: dir).appending(path: "switch-all-\(name).png"))
    }

    @MainActor private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    @MainActor private func reveal(_ target: XCUIElement, in app: XCUIApplication, maxSwipes: Int = 10) {
        for _ in 0..<maxSwipes where !target.isHittable {
            app.swipeUp()
        }
    }

    /// Tapping the trailing knob of a SwiftUI `Toggle` inside a `List` reliably flips `UISwitch` even with multi-line `.xxxLarge` labels.
    @MainActor private func flipToggle(_ sw: XCUIElement, in app: XCUIApplication? = nil, to expected: String? = nil) {
        for attempt in 0..<3 {
            if let expected, (sw.value as? String) == expected { return }
            let inner = sw.switches.firstMatch
            if inner.exists && inner.isHittable {
                inner.tap()
            } else {
                if attempt > 0 { app?.swipeUp() }
                let refreshed = sw.switches.firstMatch
                if refreshed.exists && refreshed.isHittable {
                    refreshed.tap()
                } else {
                    sw.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.5)).tap()
                }
            }
            if let expected {
                if (sw.value as? String) == expected { return }
                sw.tap()
                if (sw.value as? String) == expected { return }
            } else {
                return
            }
        }
    }

    @MainActor private func modelButton(_ app: XCUIApplication, appearance: String) -> XCUIElement {
        let field = app.descendants(matching: .any)["shell-composer-field"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 30), "Composer field missing (\(appearance)):\n\(app.debugDescription)")
        sleep(1)
        for _ in 0..<3 where !app.keyboards.firstMatch.exists {
            field.tap()
            _ = app.keyboards.firstMatch.waitForExistence(timeout: 4)
        }
        field.typeText("Hi")
        let hide = app.buttons["shell-composer-dismiss-keyboard"].firstMatch
        if hide.waitForExistence(timeout: 5) {
            hide.coordinate(withNormalizedOffset: CGVector(dx: 0.1, dy: 0.5)).tap()
        }
        _ = app.keyboards.firstMatch.waitForNonExistence(timeout: 5)
        let modes = app.buttons["shell-composer-modes"].firstMatch
        XCTAssertTrue(modes.waitForExistence(timeout: 10), "Composer model button missing (\(appearance)):\n\(app.debugDescription)")
        return modes
    }

    @MainActor private func changeModelMenuItem(_ app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(
            format: "identifier == %@ OR label BEGINSWITH %@ OR label BEGINSWITH %@",
            "sessionModes.assistantModel", "Change Model", "更改模型" // i18n-ignore: en/zh-Hans menu titles
        )).firstMatch
    }

    @MainActor func testSwitchAllPreviewApplyUndoAndDirectionPinsAcrossAppearances() throws {
        let hub = try hub()
        continueAfterFailure = false

        for appearance in ["light", "dark", "xxxl"] {
            try resetMock(hub)
            let app = launchModelConfiguration(hub, appearance: appearance)

            let entry = element(app, "switch-all-open")
            XCTAssertTrue(entry.waitForExistence(timeout: 25), "Switch all models entry missing (\(appearance)):\n\(app.debugDescription)")
            XCTAssertTrue(element(app, "switch-all-pinned-count").waitForExistence(timeout: 10), "Pinned counts missing on entry (\(appearance))")
            try shot(app, "entry-\(appearance)")

            reveal(entry, in: app)
            entry.tap()

            let codexSource = element(app, "switch-all-source-launcher.codex")
            XCTAssertTrue(codexSource.waitForExistence(timeout: 15), "Switch sources did not load (\(appearance)):\n\(app.debugDescription)")
            XCTAssertTrue(element(app, "switch-all-mode").exists, "Balanced mode segmented control missing (\(appearance))")
            try shot(app, "page-\(appearance)")

            // Pick Codex, turn on follow_defaults, preview, verify separated pinned skips & folded conversations, apply, and undo.
            reveal(codexSource, in: app)
            codexSource.tap()

            let followToggle = app.switches["switch-all-followDefaults"].firstMatch
            reveal(followToggle, in: app)
            XCTAssertTrue(followToggle.waitForExistence(timeout: 10), "follow_defaults toggle missing (\(appearance))")
            flipToggle(followToggle, in: app, to: "1")
            XCTAssertEqual(followToggle.value as? String, "1", "follow_defaults toggle should turn on (\(appearance))")

            let previewBtn = element(app, "switch-all-preview")
            reveal(previewBtn, in: app)
            XCTAssertTrue(previewBtn.waitForExistence(timeout: 10), "Preview button missing (\(appearance))")
            previewBtn.tap()

            let pinnedSkip = element(app, "switch-all-pinned-skip-dir-lead-alpha")
            reveal(pinnedSkip, in: app)
            XCTAssertTrue(pinnedSkip.waitForExistence(timeout: 15), "Pinned direction skip missing in preview (\(appearance)):\n\(app.debugDescription)")
            let convSkip = element(app, "switch-all-pinned-skip-conv-pinned-1")
            reveal(convSkip, in: app)
            XCTAssertTrue(convSkip.waitForExistence(timeout: 10), "Pinned conversation skip missing in preview (\(appearance)):\n\(app.debugDescription)")
            try shot(app, "preview-\(appearance)")

            let applyBtn = element(app, "switch-all-apply")
            reveal(applyBtn, in: app)
            XCTAssertTrue(applyBtn.waitForExistence(timeout: 10), "Apply button missing (\(appearance))")
            applyBtn.tap()

            let undoBtn = element(app, "switch-all-undo")
            XCTAssertTrue(undoBtn.waitForExistence(timeout: 15), "Applied banner with Undo missing after apply (\(appearance)):\n\(app.debugDescription)")
            try shot(app, "applied-\(appearance)")

            reveal(undoBtn, in: app)
            undoBtn.tap()
            XCTAssertTrue(element(app, "switch-all-undone").waitForExistence(timeout: 15), "Undone notice missing after Undo (\(appearance))")
            app.terminate()
        }
    }

    @MainActor func testConversationModelPinToggleAcrossAppearances() throws {
        let hub = try hub()
        continueAfterFailure = false

        for appearance in ["light", "dark", "xxxl"] {
            try resetMock(hub)
            let app = launchPaired(hub, args: ["-tab", "assistant", "-openAssistant", pickedConversation, "-openDraftsFresh", "YES"] + appearanceArgs(appearance))
            let modes = modelButton(app, appearance: appearance)

            let change = changeModelMenuItem(app)
            var listed = false
            for attempt in 0..<2 where !listed {
                if attempt > 0 {
                    app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)).tap()
                    sleep(1)
                }
                modes.tap()
                listed = change.waitForExistence(timeout: 5)
            }
            XCTAssertTrue(listed, "Change Model menu item missing (\(appearance)):\n\(app.debugDescription)")
            change.tap()

            let pinToggle = app.switches["assistantModel.pin"].firstMatch
            XCTAssertTrue(pinToggle.waitForExistence(timeout: 15), "Conversation model pin toggle missing (\(appearance)):\n\(app.debugDescription)")
            XCTAssertEqual(pinToggle.value as? String, "0", "Pin toggle should start off (\(appearance))")
            flipToggle(pinToggle)
            sleep(1)
            XCTAssertEqual(pinToggle.value as? String, "1", "Pin toggle should stay on (\(appearance))")
            try shot(app, "conv-pin-\(appearance)")

            // Verify mock received PUT with {"pinned": true} and no launcher/model/effort keys.
            let log = try mockJSON(hub, path: "/mock/model_pick")
            let reqs = (log["requests"] as? [[String: Any]]) ?? []
            let pinReq = reqs.last { $0["method"] as? String == "PUT" && $0["pinned"] as? Bool == true }
            XCTAssertNotNil(pinReq, "Expected PUT {pinned: true} request (\(appearance)): \(reqs)")
            XCTAssertNil(pinReq?["launcher"], "Pin write must not re-send launcher")
            XCTAssertNil(pinReq?["model"], "Pin write must not re-send model")
            app.terminate()
        }
    }
}
