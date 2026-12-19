import XCTest

/// Selecting several to-dos (#23288, the web's #21999 / #22000) against the mock hub (`MOCK_TODO_LIST=1`): a row's
/// long-press menu offers Select, which starts selecting with that row picked and puts the bar in place of the tabs; taps
/// pick more and the top bar counts them; Change Date › Pick a Date… opens one day sheet for all of them; Complete
/// closes them with Undo in the toast, and Undo opens them again; Delete asks first, then takes them off the list with
/// Undo, which brings them back.
/// `TEST_RUNNER_PERSONA_TODOS_HUB=<mock URL>`; `TEST_RUNNER_PERSONA_SHOTS=<dir>` also saves the screens, named after
/// `TEST_RUNNER_PERSONA_LOOK` (light or dark: the run sets the simulator's look and the app follows it, `-ui.scheme
/// system`, so no icon notice covers them).
final class TodosSelectUITests: XCTestCase {
    private var app: XCUIApplication!
    private let env = ProcessInfo.processInfo.environment

    @MainActor func testSelectSeveralThenChangeTheirDateCompleteAndDelete() throws {
        guard let hub = env["PERSONA_TODOS_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_TODO_LIST=1 (PERSONA_TODOS_HUB)")
        }
        continueAfterFailure = false
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-openShellPage", "todos", "-todos.view", "list",
                               "-todos.filter", "all", "-todos.sort", "recent", "-ui.scheme", "system",
                               "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchPinned()

        let first = row("tl_cache")
        XCTAssertTrue(first.waitForExistence(timeout: 60), "no to-dos:\n\(app.debugDescription)")
        sleep(2)
        shot("list")

        // The row's menu: Select starts selecting with this row picked.
        first.press(forDuration: 1.2)
        let select = button("todos.select", "Select", "选择")
        XCTAssertTrue(select.waitForExistence(timeout: 10), "no Select in the row's menu:\n\(app.debugDescription)")
        sleep(1)
        shot("menu")
        select.tap()
        let picked = pick("tl_cache")
        XCTAssertTrue(picked.waitForExistence(timeout: 10), "selecting did not start")
        XCTAssertTrue(picked.isSelected, "the row whose menu said Select is not picked")
        pick("tl_widget").tap()
        pick("tl_inbox").tap()
        XCTAssertTrue(pick("tl_widget").isSelected && pick("tl_inbox").isSelected, "a tap did not pick the row")
        let count = app.staticTexts["todos.selectedCount"]
        XCTAssertTrue(count.waitForExistence(timeout: 5))
        XCTAssertTrue(count.label.contains("3"), "the top bar says \(count.label)")
        XCTAssertFalse(row("tl_widget").exists, "a picked row still opens its to-do")
        sleep(1)
        shot("selecting")
        // The list's end: its last row scrolls up clear of the opaque bar, nothing showing through the bar.
        let list = app.collectionViews.firstMatch
        let bar = app.descendants(matching: .any)["todos.bulk.bar"].firstMatch
        XCTAssertTrue(bar.exists, "no selection bar:\n\(app.debugDescription)")
        for _ in 0..<5 { list.swipeUp(velocity: .fast) }
        sleep(2)
        let rows = app.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH 'todos.pick.'"))
        let last = rows.allElementsBoundByIndex.filter { $0.exists && !$0.frame.isEmpty }.max { $0.frame.maxY < $1.frame.maxY }
        if let last { XCTAssertLessThanOrEqual(last.frame.maxY, bar.frame.minY + 1, "the last row ends under the bar") }
        shot("selecting-bottom")
        for _ in 0..<6 { list.swipeDown(velocity: .fast) }
        sleep(1)
        XCTAssertTrue(pick("tl_cache").waitForExistence(timeout: 10), "the list did not come back to its top")

        // Change Date › Pick a Date…: one day for every picked to-do.
        app.buttons["todos.bulk.due"].tap()
        let pickDay = button("todos.bulk.pickDay", "Pick a Date…", "选择日期…")
        XCTAssertTrue(pickDay.waitForExistence(timeout: 10), "no Pick a Date… in Change Date:\n\(app.debugDescription)")
        sleep(1)
        shot("date-menu")
        pickDay.tap()
        XCTAssertTrue(app.descendants(matching: .any)["todos.bulk.day"].waitForExistence(timeout: 10), "no day sheet")
        sleep(1)
        shot("date")
        app.buttons["sheet-close"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["todos.bulk.day"].waitForNonExistence(timeout: 10))

        // Complete: closed at once, selecting ends, Undo in the toast.
        app.buttons["todos.bulk.complete"].tap()
        let undo = app.buttons["toast-action"]
        XCTAssertTrue(undo.waitForExistence(timeout: 10), "no Undo after Complete:\n\(app.debugDescription)")
        // closed, they went to Done, which starts folded; selecting ended with the bar
        XCTAssertTrue(app.buttons["todos.bulk.complete"].waitForNonExistence(timeout: 10), "selecting did not end after Complete")
        XCTAssertFalse(row("tl_cache").exists, "a completed to-do is still among the open ones")
        sleep(1)
        shot("undo")
        undo.tap()
        XCTAssertTrue(row("tl_cache").waitForExistence(timeout: 15), "Undo did not open the to-do again")
        XCTAssertTrue(row("tl_inbox").waitForExistence(timeout: 5), "Undo did not open every to-do again")

        // Delete: asks, then the rows leave with Undo, which brings them back.
        row("tl_widget").press(forDuration: 1.2)
        let selectAgain = button("todos.select", "Select", "选择")
        XCTAssertTrue(selectAgain.exists, "no Select in the row's menu the second time")
        selectAgain.tap()
        XCTAssertTrue(pick("tl_widget").waitForExistence(timeout: 10))
        pick("tl_inbox").tap()
        app.buttons["todos.bulk.delete"].tap()
        let confirm = button("todos.bulk.deleteConfirm", "Delete", "删除")
        XCTAssertTrue(confirm.waitForExistence(timeout: 10), "Delete did not ask first:\n\(app.debugDescription)")
        sleep(1)
        shot("delete-confirm")
        confirm.tap()
        XCTAssertTrue(row("tl_widget").waitForNonExistence(timeout: 10), "a deleted row is still listed")
        XCTAssertTrue(undo.waitForExistence(timeout: 10), "no Undo after Delete")
        sleep(1)
        shot("delete-undo")
        undo.tap()
        XCTAssertTrue(row("tl_widget").waitForExistence(timeout: 10), "Undo did not bring the row back")
        XCTAssertTrue(row("tl_inbox").exists, "Undo did not bring every row back")
    }

    /// The page's own Select (in the list's menu) starts selecting with nothing picked, and Done ends it.
    @MainActor func testThePageMenuStartsSelectingWithNothingPicked() throws {
        guard let hub = env["PERSONA_TODOS_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_TODO_LIST=1 (PERSONA_TODOS_HUB)")
        }
        continueAfterFailure = false
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-openShellPage", "todos", "-todos.view", "list",
                               "-todos.filter", "all", "-todos.sort", "recent", "-ui.scheme", "system",
                               "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchPinned()
        let filter = app.buttons["todos.filter"]
        XCTAssertTrue(filter.waitForExistence(timeout: 60), "no To-dos:\n\(app.debugDescription)")
        filter.tap()
        let select = button("todos.selectMenu", "Select", "选择")
        XCTAssertTrue(select.waitForExistence(timeout: 10), "no Select in the list's menu:\n\(app.debugDescription)")
        select.tap()
        XCTAssertTrue(pick("tl_inbox").waitForExistence(timeout: 10), "selecting did not start")
        XCTAssertFalse(pick("tl_inbox").isSelected, "a row was picked before any tap")
        XCTAssertFalse(app.buttons["todos.bulk.complete"].isEnabled, "Complete is on with nothing picked")
        app.buttons["todos.selectDone"].tap()
        XCTAssertTrue(row("tl_inbox").waitForExistence(timeout: 10), "Done did not end selecting")
    }

    /// A menu's or a dialog's button, once it is up: by its identifier, the one a finger reaches (a confirmation dialog
    /// lists its buttons twice), or by its words where the system leaves the identifier off; never one of the bar's.
    @MainActor private func button(_ id: String, _ words: String...) -> XCUIElement {
        let byID = app.buttons.matching(identifier: id)
        if byID.firstMatch.waitForExistence(timeout: 5) {
            return byID.allElementsBoundByIndex.first(where: \.isHittable) ?? byID.firstMatch
        }
        let byWords = app.buttons.matching(NSPredicate(format: "label IN %@ AND NOT (identifier BEGINSWITH 'todos.bulk.')", words))
        _ = byWords.firstMatch.waitForExistence(timeout: 5)
        return byWords.allElementsBoundByIndex.first(where: \.isHittable) ?? byWords.firstMatch
    }

    private func row(_ id: String) -> XCUIElement { app.descendants(matching: .any)["todos.row.\(id)"].firstMatch }
    private func pick(_ id: String) -> XCUIElement { app.descendants(matching: .any)["todos.pick.\(id)"].firstMatch }

    private func shot(_ name: String) {
        let s = app.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = env["PERSONA_SHOTS"] {
            let look = env["PERSONA_LOOK"].map { "-" + $0 } ?? ""
            try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("after-" + name + look + ".png"))
        }
    }
}
