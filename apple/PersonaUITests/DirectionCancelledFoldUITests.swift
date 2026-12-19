import XCTest

/// A cancelled to-do on the To-dos page grouped by Pinned direction (#6206): it stays out of every open direction section
/// and sits in a Cancelled fold of its own, which opens to show it. Against scripts/mock/mock_hub.py started with
/// MOCK_LEADERS=1 MOCK_TASKS=1 MOCK_INTERRUPTS=1 (PERSONA_CANCELLED_FOLD_HUB): the leaders give the page its direction
/// tree, and the interrupted tasks hold the mock's only cancelled to-do (`todo_cut_login`). The case has a file of its own
/// because DirectionRowsUITests' mock (MOCK_LEADERS=1 MOCK_DIRECTION_SESSIONS=1) has no cancelled to-do, and a run takes a
/// class's mock flags from its file's comments. SHOT_DIR keeps the screenshot.
final class DirectionCancelledFoldUITests: XCTestCase {
    private var hub = ""

    override func setUpWithError() throws {
        continueAfterFailure = false
        hub = try UITestHub.url("PERSONA_CANCELLED_FOLD_HUB", flags: "MOCK_LEADERS=1 MOCK_TASKS=1 MOCK_INTERRUPTS=1")
    }

    @MainActor func testCancelledTodoStaysOutOfPinnedRowsInItsOwnFold() {
        // A mock without the fixture reads as that, not as a page that lost its fold.
        XCTAssertNotNil(todo("todo_cut_login")["cancelled_at"] as? String,
                        "the mock has no cancelled to-do: start it with MOCK_TASKS=1 MOCK_INTERRUPTS=1")
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-dev.openChat", "", "-assistant.manager", "{}",
                               "-openAssistantPage", "todos", "-todos.grouping", "direction", "-todos.view", "list",
                               "-todos.filter", "all", "-todos.sort", "recent"]
        app.launchPinned()
        XCTAssertTrue(app.descendants(matching: .any)["todos.direction"].firstMatch.waitForExistence(timeout: 30),
                      "the To-dos page is not grouped by Pinned direction:\n\(app.debugDescription)")
        let fold = app.descendants(matching: .any)["todos.section.cancelled"]
        let row = app.buttons["todos.row.todo_cut_login"]
        let list = app.collectionViews.firstMatch
        for _ in 0..<24 where !fold.exists { list.swipeUp() }
        XCTAssertTrue(fold.exists, "no independent Cancelled fold in direction grouping:\n\(app.debugDescription)")
        XCTAssertFalse(row.exists, "a cancelled to-do stayed in an open direction row")
        for _ in 0..<8 where !fold.isHittable { list.swipeUp() }
        fold.tap()
        for _ in 0..<8 where !row.exists { list.swipeUp() }
        XCTAssertTrue(row.exists, "opening Cancelled did not reveal its to-do")
        shot(app, "todos-cancelled")
    }

    private func todo(_ id: String) -> [String: Any] {
        guard let data = try? Data(contentsOf: URL(string: hub + "/api/v1/todos")!),
              let all = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["todos"] as? [[String: Any]]
        else { return [:] }
        return all.first { $0["id"] as? String == id } ?? [:]
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = ProcessInfo.processInfo.environment["SHOT_DIR"] {
            try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/directions-\(name).png"))
        }
    }
}
