import XCTest

/// After an upstream refusal (#4489, #24333), against scripts/mock/mock_hub.py with MOCK_MODEL_FALLBACK=1
/// MOCK_MAIN_ACTIONS=1 (`TEST_RUNNER_PERSONA_MODEL_FALLBACK_HUB=http://127.0.0.1:<port>`). In every chat the refusal is
/// the model divider with its reason, and the card over the composer says one plain sentence, why and the way back, with
/// the plain facts under Details and the record under Details › Original. A terminal agent's way back is the /model step
/// in words, with no button, and its API error offers no Continue; the Persona main conversation's card offers Switch
/// Back to Opus 5.5 and New Main Chat, and going back leaves only that the next message goes back. Light and dark, and
/// the cards at the largest interface size (xxxLarge, the interface's cap) in zh-Hans, English and Japanese;
/// `TEST_RUNNER_PERSONA_SHOTS=<dir>` keeps the screenshots (`fallback-<step>-<scheme>.png`).
final class ModelFallbackUITests: XCTestCase {
    private var env: [String: String] { ProcessInfo.processInfo.environment }
    private let agent = "macbook/a1f3c2d4-0000-4000-8000-000000000006"
    private let main = "server/b2e4d6f8-0000-4000-8000-000000000001"

    @MainActor private func launch(_ hub: String, _ args: [String]) -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair] + args
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["允许", "Allow"] where springboard.buttons[label].waitForExistence(timeout: 3) { springboard.buttons[label].tap() }
        return app
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) {
        guard let dir = env["PERSONA_SHOTS"] else { return }
        // The app icon follows the color scheme, and the system says so in an alert over the page: closed first.
        let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        if board.alerts.firstMatch.waitForExistence(timeout: 2) {
            for label in ["OK", "好"] where board.alerts.buttons[label].exists { // i18n-ignore: the system's own button
                board.alerts.buttons[label].tap(); sleep(1); break
            }
        }
        try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appending(path: "fallback-\(name).png"))
    }

    @MainActor private func labeled(_ app: XCUIApplication, _ text: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", text)).firstMatch
    }

    @MainActor private func element(_ app: XCUIApplication, _ identifier: String) -> XCUIElement {
        app.descendants(matching: .any)[identifier].firstMatch
    }

    @MainActor func testRefusalDividerFallbackCardAndGoingBack() throws {
        guard let hub = env["PERSONA_MODEL_FALLBACK_HUB"] else {
            throw XCTSkip("needs mock_hub.py with MOCK_MODEL_FALLBACK=1 MOCK_MAIN_ACTIONS=1 (PERSONA_MODEL_FALLBACK_HUB)")
        }
        continueAfterFailure = false
        for scheme in ["light", "dark", "large", "large-en", "large-ja"] {
            _ = try? Data(contentsOf: URL(string: hub + "/mock/model-fallback/reset")!)

            let large = scheme.hasPrefix("large")
            let language: [String] = switch scheme {
            case "large-en": ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
            case "large-ja": ["-AppleLanguages", "(ja)", "-AppleLocale", "ja_JP"]
            default: []
            }
            let look = large
                ? ["-ui.scheme", "light", "-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] + language
                : ["-ui.scheme", scheme]

            // A terminal agent: the divider with its reason, the card with the /model step in words and no button,
            // nothing of the record before Details › Original, and no Continue.
            let agentApp = launch(hub, ["-dev.openChat", "", "-openSession", agent] + look)
            let card = element(agentApp, "model-fallback-card")
            XCTAssertTrue(card.waitForExistence(timeout: 20), agentApp.debugDescription)
            let step = element(agentApp, "model-fallback-step")
            XCTAssertTrue(step.exists && step.label.contains("/model"), step.label)
            XCTAssertFalse(agentApp.buttons["model-fallback-restore"].exists, "a terminal session can't go back from here")
            if !large {
                let line = element(agentApp, "refusal-notice")
                XCTAssertTrue(line.waitForExistence(timeout: 10), "the refusal's divider")
                XCTAssertTrue(line.label.contains("Opus 5.5") && line.label.contains("被拒绝"), line.label)
                XCTAssertFalse(labeled(agentApp, "The upstream provider declined").exists, "the record stays under Original")
                XCTAssertFalse(labeled(agentApp, "cyber").exists, "the category stays under Original")
                XCTAssertFalse(agentApp.buttons["继续"].exists, "Continue would go to the same model")
            }
            shot(agentApp, "agent-\(scheme)")
            if !large {
                agentApp.buttons["model-fallback-details"].firstMatch.tap()
                XCTAssertTrue(labeled(agentApp, "原来的模型").waitForExistence(timeout: 5), "Details opens to the plain facts")
                XCTAssertTrue(labeled(agentApp, "换回之前，回复会继续由 Sonnet 5.5 来写").exists, "what happens in a terminal")
                XCTAssertFalse(element(agentApp, "model-fallback-original-text").exists, "Original stays folded")
                agentApp.buttons["model-fallback-original"].firstMatch.tap()
                let raw = element(agentApp, "model-fallback-original-text")
                XCTAssertTrue(raw.waitForExistence(timeout: 5), "Original opens to the record")
                XCTAssertTrue(raw.label.contains("类别：cyber") && raw.label.contains("The upstream provider declined this request."), raw.label)
                XCTAssertTrue(agentApp.buttons["model-fallback-copy"].exists, "Copy beside the record")
                shot(agentApp, "agent-original-\(scheme)")
            }

            // The Persona main conversation: the same divider and card, with Switch Back to Opus 5.5 and New Main Chat.
            let app = launch(hub, ["-tab", "assistant", "-openAssistant", main] + look)
            let back = app.buttons["model-fallback-restore"].firstMatch
            XCTAssertTrue(back.waitForExistence(timeout: 20), app.debugDescription)
            XCTAssertFalse(element(app, "model-fallback-step").exists, "no /model step in a Persona conversation")
            if large {
                shot(app, "main-\(scheme)")
                continue
            }
            XCTAssertEqual(back.label, "换回 Opus 5.5")
            XCTAssertTrue(app.buttons["新建主对话"].firstMatch.exists, "New Main Chat on the main conversation")
            XCTAssertTrue(labeled(app, "这段对话暂时由 Sonnet 5.5 回复").exists, "the card's plain sentence")
            XCTAssertTrue(labeled(app, "Opus 5.5 拒绝了上一条请求，已自动换用 Sonnet 5.5。").exists, "why")
            XCTAssertTrue(element(app, "refusal-notice").waitForExistence(timeout: 10), "the refusal's divider")
            shot(app, "main-\(scheme)")
            back.tap()
            XCTAssertTrue(labeled(app, "下一条消息会换回 Opus 5.5").waitForExistence(timeout: 15), app.debugDescription)
            XCTAssertFalse(app.buttons["model-fallback-restore"].exists)
            shot(app, "main-pending-\(scheme)")
        }
    }
}
