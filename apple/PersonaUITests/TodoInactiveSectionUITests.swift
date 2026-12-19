import XCTest

/// The To-dos section for to-dos with no activity for 48 hours and nothing running takes the web's name (#21668):
/// Inactive / 「暂无进展」 / 「動きなし」, never 「搁置」, which the web uses for Parked. Against the mock hub (`MOCK_TODO_LIST=1`, whose
/// list has to-dos idle for days): the To-dos page's folded section, and the line under In Progress in the assistant's
/// tray. The app runs in zh-Hans. `TEST_RUNNER_PERSONA_TODOS_HUB=<mock URL>`; `TEST_RUNNER_PERSONA_SHOTS=<dir>` also
/// saves the screens as `todo-inactive-<name>-<appearance>.png` (`TEST_RUNNER_PERSONA_SHOTS_APPEARANCE` names it).
final class TodoInactiveSectionUITests: XCTestCase {
    private var app: XCUIApplication!

    /// The folded section on the To-dos list, named as on the web, opening to its to-dos.
    @MainActor func testTheToDosPageNamesTheSectionInactive() throws {
        let hub = try mockHub()
        continueAfterFailure = false
        app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair(hub), "-tab", "assistant", "-openShellPage", "todos", "-todos.view", "list",
                               "-todos.filter", "all", "-todos.sort", "recent"]
        app.launchPinned()
        XCTAssertTrue(app.buttons["todos.filter"].waitForExistence(timeout: 60), "no To-dos list:\n\(app.debugDescription)")

        let section = app.buttons["todos.section.shelved"]
        for _ in 0..<10 where !(section.exists && section.isHittable) { app.swipeUp() }
        XCTAssertTrue(section.waitForExistence(timeout: 10), "no section for the idle to-dos:\n\(app.debugDescription)")
        XCTAssertTrue(section.label.contains("暂无进展"), "the section is not named Inactive: \(section.label)") // i18n-ignore
        XCTAssertFalse(section.label.contains("搁置"), "the section still says 搁置: \(section.label)") // i18n-ignore
        shot("list")
        section.tap()
        // Its rows come in under the header, below the screen's edge: scroll to the first of the mock's idle to-dos.
        let idle = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "排查 node 内存上涨")).firstMatch // i18n-ignore: the mock's to-do
        for _ in 0..<6 where !(idle.exists && idle.isHittable) { app.swipeUp() }
        XCTAssertTrue(idle.waitForExistence(timeout: 5), "the section didn't open to its to-dos:\n\(app.debugDescription)")
        shot("list-open")
    }

    /// The tray under In Progress: its quiet line for the idle to-dos says the same.
    @MainActor func testTheTrayLineSaysInactive() throws {
        let hub = try mockHub()
        continueAfterFailure = false
        app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair(hub), "-tab", "assistant"]
        app.launchPinned()
        app.openActionTray("running", timeout: 60)
        let line = app.descendants(matching: .any)["action-tray.shelved"]
        XCTAssertTrue(line.waitForExistence(timeout: 20), "no line for the idle to-dos in the tray:\n\(app.debugDescription)")
        let words = line.label + " " + line.descendants(matching: .staticText).allElementsBoundByIndex.map(\.label).joined(separator: " ")
        XCTAssertTrue(words.contains("暂无进展"), "the tray's line is not named Inactive: \(words)") // i18n-ignore
        // The line sits under the tray's rows: scrolled into view for the screenshot.
        let tray = app.descendants(matching: .any)["action-tray.running"]
        for _ in 0..<6 where !line.isHittable { (tray.exists ? tray : app).swipeUp() }
        shot("tray")
    }

    // MARK: Helpers

    private func mockHub() throws -> String {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_TODOS_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_TODO_LIST=1 (PERSONA_TODOS_HUB)")
        }
        return hub
    }

    private func pair(_ hub: String) -> String {
        "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
    }

    @MainActor private func shot(_ name: String) {
        let s = app.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            let look = ProcessInfo.processInfo.environment["PERSONA_SHOTS_APPEARANCE"].map { "-" + $0 } ?? ""
            try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("todo-inactive-" + name + look + ".png"))
        }
    }
}
