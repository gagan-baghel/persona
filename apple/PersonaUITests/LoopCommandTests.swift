import XCTest

/// /loop in an agent's composer (#2601, as on the web): the quick commands offer it to a Claude agent and picking it
/// only puts `/loop ` in the box, with a line over it saying what is still missing; a Codex agent's have no /loop.
/// Typing a slash word offers matching commands.
/// Demo Mode (Demo.json): a Claude agent at rest and the Codex one at work.
final class LoopCommandUITests: XCTestCase {
    private let claude = "macbook/a1f3c2d4-0000-4000-8000-000000000006"
    private let codex = "server/a1f3c2d4-0000-4000-8000-000000000004"
    private var app: XCUIApplication!

    override func setUp() {
        continueAfterFailure = false
    }

    @MainActor private func open(_ session: String) {
        app = XCUIApplication()
        app.launchArguments = ["-demo.on", "YES", "-openSession", session]
        app.launchPinned()
    }

    private var field: XCUIElement { app.textViews.firstMatch.exists ? app.textViews.firstMatch : app.textFields.firstMatch }

    @MainActor private func typeSlash(_ input: String) {
        XCTAssertTrue(field.waitForExistence(timeout: 20))
        clearDraft()
        field.typeText(input)
    }

    /// Empties the box, focused, at the end of what is there.
    @MainActor private func clearDraft() {
        field.coordinate(withNormalizedOffset: CGVector(dx: 0.95, dy: 0.9)).tap()
        let value = field.value as? String ?? ""
        let typed = value == field.placeholderValue ? 0 : value.count
        if typed > 0 { field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: typed + 2)) }
    }

    @MainActor private func shot(_ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = "\(name) \(UITestStyle.name)"
        a.lifetime = .keepAlways
        add(a)
    }

    @MainActor func testAClaudeAgentsMenuStartsALoopDraft() {
        open(claude)
        typeSlash("/lo")
        let loop = app.buttons["slash-menu./loop"]
        XCTAssertTrue(loop.waitForExistence(timeout: 5), "no /loop in the quick commands")
        shot("quick commands")
        loop.tap()
        let hint = app.descendants(matching: .any)["chat.loopHint"]
        XCTAssertTrue(hint.waitForExistence(timeout: 5), "no line over the box for the /loop draft")
        XCTAssertTrue(hint.label.contains("格式：/loop"), "the line does not say what is missing: \(hint.label)")
        XCTAssertEqual((field.value as? String)?.trimmingCharacters(in: .whitespaces), "/loop", "the box does not hold the command")
        field.typeText("10m 看下 CI")
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label == %@", "每 10 分钟重复：看下 CI"))
                          .firstMatch.waitForExistence(timeout: 5), "the line does not follow the draft: \(field.value ?? "")")
        shot("/loop draft")
        clearDraft()
        sleep(2) // drafts are saved a moment after the last change
    }

    @MainActor func testALoopTaskCanBeTypedInTheComposer() {
        open(claude)
        typeSlash("/loop 10m 看下 CI")
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label == %@", "每 10 分钟重复：看下 CI"))
                          .firstMatch.waitForExistence(timeout: 5), "the line does not follow the draft: \(field.value ?? "")")
        clearDraft()
        sleep(2) // drafts are saved a moment after the last change
    }

    @MainActor func testACodexAgentsMenuHasNoLoop() {
        open(codex)
        typeSlash("/汇")
        XCTAssertTrue(app.buttons["slash-menu./汇报"].waitForExistence(timeout: 5))
        typeSlash("/lo")
        XCTAssertFalse(app.buttons["slash-menu./loop"].exists, "/loop offered to a Codex agent")
        clearDraft()
        sleep(2)
    }
}
