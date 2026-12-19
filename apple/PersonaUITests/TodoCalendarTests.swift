import XCTest

/// The to-dos' calendar (#2029) against the mock hub, whose to-dos are due today at 10:00, 16:00 and two at 18:00, on a
/// day in two days and yesterday, and one has no due date: the day, the week and the month show them; a to-do's line
/// opens it, the two at 18:00 each on a line of their own, and a band of empty hours opens on a tap (#27122); a day of
/// the week opens that day; the bar under the calendar goes back to the list; "+" makes a to-do due on the day shown; a
/// to-do's tick marks it done with Undo (#18857); a to-do dragged to another time, the All Day row, another day of the
/// week or the month is saved with Undo on its toast (#2045); the screen's left edge still goes back (#18857); a finger
/// held on an empty hour makes a new to-do there and two fingers pinch the hours (#18857); at the largest text size the
/// screens come up, the hours taller. TEST_RUNNER_PERSONA_SHOTS=<dir> also saves the screens (TEST_RUNNER_PERSONA_SHOTS_APPEARANCE names them
/// light / dark).
final class TodoCalendarTests: XCTestCase {
    private var app: XCUIApplication!

    @MainActor func testCalendarShowsOpensAndAdds() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        continueAfterFailure = false
        // An iPad on its side: the calendar beside the sidebar is wide enough for the full week (Theme.CalendarGrid.wide).
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        if pad { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { if pad { XCUIDevice.shared.orientation = .portrait } }
        // The view is switched here, not by a launch argument: a value in the argument domain could not be changed by
        // the taps below (the level's `-calendarStartsAt` is applied once, as if picked).
        start(hub, ["-calendarStartsAt", "day"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }

        // The day: today's to-dos on the axis, the two at 18:00 each on a line of its own, one under the other (#27122).
        let blog = entry("博客迁移到 Astro"), weather = entry("天气 App 发 1.3 版")
        XCTAssertTrue(blog.waitForExistence(timeout: 60))
        XCTAssertTrue(weather.exists && entry("检查 PR #42").exists)
        XCTAssertEqual(weather.identifier, "todo.calendar.entry")
        XCTAssertGreaterThan(weather.frame.minY, blog.frame.maxY - 1, "18:00's two lines: \(blog.frame) \(weather.frame)")
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.strip"].exists)
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.undated"].exists)
        shot("calendar-day")
        // the empty hours are bands; one tapped opens into its hours
        let bands = app.descendants(matching: .any).matching(identifier: "todo.calendar.band")
        let hours = app.descendants(matching: .any).matching(identifier: "todo.calendar.hour")
        XCTAssertGreaterThan(bands.count, 0, "no band of empty hours")
        let shut = hours.count
        bands.firstMatch.tap()
        XCTAssertTrue(wait { hours.count > shut }, "the band did not open: \(hours.count) hours")

        // The week (a phone's few days), then its month, whose day opens in the week again; its first day as a day.
        level(.week)
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.dayHeader"].firstMatch.waitForExistence(timeout: 10))
        shot("calendar-week")
        level(.month)
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.monthDay"].firstMatch.waitForExistence(timeout: 10))
        shot("calendar-month")
        openToday()
        let header = app.descendants(matching: .any)["todo.calendar.dayHeader"].firstMatch
        XCTAssertTrue(header.waitForExistence(timeout: 10))
        header.tap()
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.strip"].waitForExistence(timeout: 10))
        app.buttons["todo.calendar.today"].tap()

        // The second of 18:00's lines opens its to-do.
        XCTAssertTrue(weather.waitForExistence(timeout: 10))
        weather.tap()
        XCTAssertTrue(app.switches["todo.plan.due"].waitForExistence(timeout: 15))
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(weather.waitForExistence(timeout: 10))

        // The bar under the calendar goes back to the list; the switch brings the calendar back, still on the day.
        app.descendants(matching: .any)["todo.calendar.undated"].tap()
        XCTAssertTrue(app.textFields["搜索待办"].waitForExistence(timeout: 10))
        calendarSwitch.tap()
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.strip"].waitForExistence(timeout: 10))

        // "+" makes a to-do due on the day shown, all day. Last, and the app closed after it (#6100): on an iPad XCTest
        // can miss the end of the keyboard's animation here, and then waits a minute for an idle app before every later
        // tap, the turn back to portrait and the next test's first step. The steps here wait for what they need instead.
        app.buttons["新建待办"].tap()
        let title = app.textFields["todo.calendar.newTitle"]
        XCTAssertTrue(title.waitForExistence(timeout: 10))
        title.typeText("日历里记的事")
        // The words in the field and Add on before the tap: an iPad's keyboard can hold typed words a moment before the
        // field takes them, and a tap on Add while it is still off does nothing.
        let add = app.buttons["todo.calendar.newAdd"]
        let typed = [XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == %@", "日历里记的事"), object: title),
                     XCTNSPredicateExpectation(predicate: NSPredicate(format: "isEnabled == true"), object: add)]
        XCTAssertEqual(XCTWaiter.wait(for: typed, timeout: 10), .completed,
                       "title \(title.value as? String ?? "nil"), Add enabled \(add.isEnabled)")
        shot("calendar-add")
        add.tap()
        XCTAssertTrue(wait { try self.todos(hub).contains { $0["title"] as? String == "日历里记的事" && $0["due_date"] is String } })
        XCTAssertTrue(title.waitForNonExistence(timeout: 10), "the sheet stayed open")
        XCTAssertTrue(entry("日历里记的事").waitForExistence(timeout: 10))
        // the mock as it was, for the tests after this one (a to-do due today, all day, would be today's first line)
        for t in try todos(hub) where t["title"] as? String == "日历里记的事" {
            try send(hub, "DELETE", "/api/v1/todos/\(t["id"] as? String ?? "")")
        }
        // Closed before the turn back to portrait (the defer above), which waits for the app to be idle.
        app.terminate()
    }

    /// A to-do's tick (#18857): 「检查 PR #42」 ticked on the day is done on the hub, and Undo on the toast opens it again.
    @MainActor func testTickMarksDoneWithUndo() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #18857") }
        continueAfterFailure = false
        let ten = Calendar.current.date(bySettingHour: 10, minute: 0, second: 0, of: .now)!
        try resetReview(hub, to: ten)
        try send(hub, "PATCH", "/api/v1/todos/todo_review", ["done": false])
        start(hub, ["-calendarStartsAt", "day"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        let review = entry("检查 PR #42")
        XCTAssertTrue(review.waitForExistence(timeout: 60))
        bringIntoView(review)
        let tick = app.buttons.matching(NSPredicate(format: "identifier == 'todo.calendar.tick' AND label == %@", "检查 PR #42")).firstMatch
        XCTAssertTrue(tick.waitForExistence(timeout: 10))
        tick.tap()
        XCTAssertTrue(wait { try self.isDone(hub, "todo_review") }, "not done on the hub")
        let undo = app.buttons["toast-action"]
        XCTAssertTrue(undo.waitForExistence(timeout: 10))
        shot("tick-toast")
        undo.tap()
        XCTAssertTrue(wait { try !self.isDone(hub, "todo_review") }, "Undo didn't open it again")
    }

    /// The system's Back from the screen's left edge (#18857, the owner's rule): on the to-dos page pushed over the
    /// assistant, a swipe from the left edge goes back from the calendar's day, few days, month and year alike; the
    /// calendar's own sideways swipes (its pages follow the finger), a to-do's hold and its scrolling never take a touch
    /// that starts there.
    @MainActor func testLeftEdgeSwipeGoesBack() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("a phone's pushed page") }
        continueAfterFailure = true
        for mode in ["day", "week", "month", "year"] {
            start(hub, ["-calendarStartsAt", mode])
            let calendarSwitch = app.buttons["日历"]
            XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60), mode)
            if !calendarSwitch.isSelected { calendarSwitch.tap() }
            XCTAssertTrue(app.buttons["todo.calendar.today"].waitForExistence(timeout: 10), mode)
            sleep(1)
            let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.6))
            from.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.6)),
                       withVelocity: .slow, thenHoldForDuration: 0.05)
            XCTAssertTrue(calendarSwitch.waitForNonExistence(timeout: 10), "\(mode): the to-dos page is still up after the edge swipe")
            app.terminate()
        }
    }

    /// A day of a phone's month opens its card (#21698): today's to-dos listed whole, today marked, the months still
    /// tapped above it (another day lists that day instead); dragged up it fills the screen; a to-do's ring there ticks
    /// it with Undo; a to-do's line in a day opens the card with it marked; a row opens the to-do in the card, whose Back
    /// comes back to the day; Show Day opens the day level. Compact's days open it the same way.
    @MainActor func testMonthDayOpensItsCard() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("a phone's month") }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #21698") }
        continueAfterFailure = false
        let cal = Calendar.current
        try resetReview(hub, to: cal.date(bySettingHour: 10, minute: 0, second: 0, of: .now)!)
        try send(hub, "PATCH", "/api/v1/todos/todo_review", ["done": false])
        start(hub, ["-calendarStartsAt", "month"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        let today = monthDay(.now)
        XCTAssertTrue(today.waitForExistence(timeout: 15))

        // today's card from its date (its middle is a to-do's line): its four to-dos whole, none marked, today marked
        today.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)).tap()
        let review = cardEntry("检查 PR #42")
        XCTAssertTrue(review.waitForExistence(timeout: 10), "no card:\n\(app.debugDescription)")
        for title in ["排查 /orders 接口变慢", "天气 App 发 1.3 版", "博客迁移到 Astro"] {
            XCTAssertTrue(cardEntry(title).exists, "\(title) not in the card")
        }
        XCTAssertTrue(today.isSelected, "today not marked")
        XCTAssertFalse(review.isSelected, "a to-do marked though the day was tapped")
        let showDay = app.buttons["todo.calendar.showDay"]
        XCTAssertTrue(showDay.exists)
        XCTAssertGreaterThan(showDay.frame.minY, app.frame.height * 0.3, "the card is not half the screen: \(showDay.frame)")
        sleep(1)
        shot("card-stacked")

        // its ring ticks the to-do, with Undo in the toast over the card
        let tick = app.buttons.matching(NSPredicate(format: "identifier == 'todo.calendar.tick' AND label == %@", "检查 PR #42")).firstMatch
        XCTAssertTrue(tick.waitForExistence(timeout: 5))
        tick.tap()
        XCTAssertTrue(wait { try self.isDone(hub, "todo_review") }, "not done on the hub")
        let undo = app.buttons["toast-action"]
        XCTAssertTrue(undo.waitForExistence(timeout: 10))
        XCTAssertTrue(undo.isHittable, "Undo under the card")
        undo.tap()
        XCTAssertTrue(wait { try !self.isDone(hub, "todo_review") }, "Undo didn't open it again")

        // another day in sight above the card lists that day instead: the day after tomorrow's to-do, else yesterday's
        let candidates = [(cal.date(byAdding: .day, value: 2, to: .now)!, "给 NAS 配自动备份"),
                          (cal.date(byAdding: .day, value: -1, to: .now)!, "照片同步脚本支持 HEIC")]
        if let other = candidates.first(where: { monthDay($0.0).exists && monthDay($0.0).frame.maxY < showDay.frame.minY - 20 }) {
            let (day, title) = other
            monthDay(day).coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)).tap()
            XCTAssertTrue(cardEntry(title).waitForExistence(timeout: 10), "the card didn't change to \(title)'s day")
            XCTAssertFalse(review.exists, "today's to-dos still listed")
            XCTAssertTrue(monthDay(day).isSelected, "the day picked is not marked")
            XCTAssertFalse(today.isSelected, "today still marked")
            sleep(1)
            shot("card-other-day")
            today.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)).tap()
            XCTAssertTrue(review.waitForExistence(timeout: 10))
        } else {
            XCTFail("no other day with a to-do above the card")
        }

        // dragged up, the whole screen
        let grab = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: (showDay.frame.midY - app.frame.minY) / app.frame.height))
        grab.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.02)), withVelocity: .fast,
                   thenHoldForDuration: 0.1)
        XCTAssertTrue(wait { showDay.frame.minY < self.app.frame.height * 0.2 }, "not the whole screen: \(showDay.frame)")
        sleep(1)
        shot("card-full")

        // a row opens its to-do in the card; Back comes back to the day
        review.tap()
        XCTAssertTrue(app.switches["todo.plan.due"].waitForExistence(timeout: 15), "the to-do didn't open")
        shot("card-todo")
        let bar = try XCTUnwrap(app.navigationBars.allElementsBoundByIndex.last)
        bar.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(review.waitForExistence(timeout: 10), "Back didn't come back to the day")

        // closed, then a to-do's line in today: the card with that one marked (today's first line is 10:00's)
        app.buttons["sheet-close"].firstMatch.tap()
        XCTAssertTrue(review.waitForNonExistence(timeout: 10), "the card stayed")
        app.coordinate(withNormalizedOffset: .zero)
            .withOffset(CGVector(dx: today.frame.midX - app.frame.minX, dy: today.frame.minY + Self.monthFirstLine - app.frame.minY)).tap()
        XCTAssertTrue(review.waitForExistence(timeout: 10), "the line opened no card")
        XCTAssertTrue(review.isSelected, "the line tapped is not marked in the card")
        sleep(1)
        shot("card-line")

        // Show Day opens the day level (a day or a few, the one last used)
        showDay.tap()
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.strip"].waitForExistence(timeout: 10), "no day level")
        XCTAssertFalse(review.exists, "the card stayed")

        // Compact's days open it too
        app.terminate()
        start(hub, ["-calendarStartsAt", "month", "-calendarMonthStyle", "compact"])
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        XCTAssertTrue(today.waitForExistence(timeout: 15))
        today.tap()
        XCTAssertTrue(review.waitForExistence(timeout: 10), "Compact's day opened no card")
        sleep(1)
        shot("card-compact")
    }

    /// With a day's card up (#21698), a swipe from the screen's left edge above it still goes back: the card's own
    /// drag and the months under it never take that touch.
    @MainActor func testLeftEdgeSwipeGoesBackWithTheCardUp() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("a phone's pushed page") }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #21698") }
        continueAfterFailure = false
        start(hub, ["-calendarStartsAt", "month"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        let today = monthDay(.now)
        XCTAssertTrue(today.waitForExistence(timeout: 15))
        today.tap()
        XCTAssertTrue(app.buttons["todo.calendar.showDay"].waitForExistence(timeout: 10), "no card")
        sleep(1)
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.3))
        from.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.3)),
                   withVelocity: .slow, thenHoldForDuration: 0.05)
        XCTAssertTrue(calendarSwitch.waitForNonExistence(timeout: 10), "the to-dos page is still up after the edge swipe")
        XCTAssertFalse(app.buttons["todo.calendar.showDay"].exists, "the card stayed over the page it was opened from")
    }

    /// A day's card at the largest text size (#21698): the interface stops at xxxLarge, where the month draws dots; the
    /// card lists the day's to-dos, their titles whole.
    @MainActor func testTheCardAtTheLargestTextSize() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("a phone's month") }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #21698") }
        continueAfterFailure = false
        start(hub, ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityXXXL", "-calendarStartsAt", "month"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        let today = monthDay(.now)
        XCTAssertTrue(today.waitForExistence(timeout: 15))
        today.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)).tap()
        let review = cardEntry("检查 PR #42")
        XCTAssertTrue(review.waitForExistence(timeout: 10), "no card")
        XCTAssertTrue(app.buttons["todo.calendar.showDay"].exists)
        sleep(1)
        shot("card-large")
    }

    /// The page's "+" with a day's card up (#21698): New To-Do comes up, due on the card's day, and the card is back
    /// once it is closed.
    @MainActor func testNewToDoWithTheCardUp() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("a phone's month") }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #21698") }
        continueAfterFailure = false
        start(hub, ["-calendarStartsAt", "month"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        let today = monthDay(.now)
        XCTAssertTrue(today.waitForExistence(timeout: 15))
        today.tap()
        XCTAssertTrue(app.buttons["todo.calendar.showDay"].waitForExistence(timeout: 10), "no card")
        sleep(1)
        app.buttons["新建待办"].firstMatch.tap()
        let title = app.textFields["todo.calendar.newTitle"]
        XCTAssertTrue(title.waitForExistence(timeout: 10), "New To-Do didn't come up over the card")
        shot("card-new")
        // New To-Do's ✕, the last presented (the card's has the same identifier)
        try XCTUnwrap(app.buttons.matching(identifier: "sheet-close").allElementsBoundByIndex.last).tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 10))
        XCTAssertTrue(app.buttons["todo.calendar.showDay"].exists, "the card went with New To-Do")
    }

    /// Moving a to-do (#2045): held and dragged on the day's axis two hours later, onto the All Day row, to the next
    /// day's column of the week and to the next day of the month; each saved at once with a toast whose Undo puts it
    /// back. The mock hub's 「检查 PR #42」 is due today at 10:00. PERSONA_BEFORE (the app built from main, for the
    /// before / after recordings) makes the same gestures and checks nothing; PERSONA_APPEARANCE dark / light.
    @MainActor func testDragMovesAToDo() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        let before = ProcessInfo.processInfo.environment["PERSONA_BEFORE"] != nil
        // each move starts from 10:00 again: one that fails doesn't hide what the others do
        continueAfterFailure = true
        let cal = Calendar.current
        let ten = cal.date(bySettingHour: 10, minute: 0, second: 0, of: .now)!
        // before the app reads its to-dos, so the axis opens on the morning
        try resetReview(hub, to: ten)
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        if pad { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { if pad { XCUIDevice.shared.orientation = .portrait } }
        start(hub, ["-calendarStartsAt", "day"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        let review = entry("检查 PR #42")
        XCTAssertTrue(review.waitForExistence(timeout: 60))
        /// Ready for the next move: due at 10:00 today again (a failed move leaves it wherever it went), the to-do's
        /// page closed (the app before #2045 opens it on a press, a failed move after can), and the block in sight.
        func ready(_ block: Bool = true) {
            // the to-do's page: opened on a press before #2045, by a move that failed after
            let back = app.buttons.matching(identifier: "BackButton").matching(NSPredicate(format: "label == %@", "待办")).firstMatch
            if back.exists { back.tap() }
            if !before, (try? due(hub, "todo_review")) != Due(at: ten, day: nil) {
                try? resetReview(hub, to: ten)
            }
            guard block else { return }
            XCTAssertTrue(review.waitForExistence(timeout: 10))
            bringIntoView(review)
        }
        /// Checks the mock's to-do (not before), then Undo on the toast puts it back at 10:00 today.
        func expectSaved(_ what: String, at: Date? = nil, day: String? = nil) {
            guard !before else { return }
            let saved = wait { try self.due(hub, "todo_review") == Due(at: at, day: day) }
            XCTAssertTrue(saved, "\(what): \((try? self.due(hub, "todo_review")).map { "\($0)" } ?? "?"); trace: \(trace())")
            guard saved else { return }
            let undo = app.buttons["toast-action"]
            guard undo.waitForExistence(timeout: 10) else { return XCTFail("\(what): no Undo on the toast") }
            shot("drag-\(what)-toast")
            undo.tap()
            XCTAssertTrue(wait { try self.due(hub, "todo_review") == Due(at: ten, day: nil) }, "\(what): Undo didn't put it back")
            // the toast gone before the next step: while it fades it sits over the bar and takes a tap meant for it
            XCTAssertTrue(undo.waitForNonExistence(timeout: 10), "\(what): the toast stayed")
        }

        // The day: onto 16:00's line (the block's top edge moves with the finger, at the quarter hour the folded axis
        // has there, #27122).
        ready()
        let four = entry("排查 /orders 接口变慢")
        XCTAssertTrue(four.exists)
        drag(review, to: review.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .withOffset(CGVector(dx: 0, dy: four.frame.minY - review.frame.minY)))
        expectSaved("day", at: cal.date(byAdding: .hour, value: 6, to: ten))

        // The All Day row: due today, all day.
        ready()
        let allDay = app.staticTexts["全天"].firstMatch
        XCTAssertTrue(allDay.exists)
        let row = review.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .withOffset(CGVector(dx: 0, dy: allDay.frame.midY - review.frame.midY))
        drag(review, to: row)
        expectSaved("all-day", day: dayKey(ten))

        // Held near the axis's bottom edge it scrolls on: it lands well after the hour under the finger. The bands
        // opened first, so the axis is taller than the screen. Last on the day: the week opens scrolled to its morning
        // again.
        if !before {
            openBands()
            ready()
            let bar = app.descendants(matching: .any)["todo.calendar.undated"]
            XCTAssertTrue(bar.exists)
            let edge = bar.frame.minY - Self.hour / 3, y0 = review.frame.midY
            let from = review.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            from.press(forDuration: 0.6, thenDragTo: from.withOffset(CGVector(dx: 0, dy: edge - y0)), withVelocity: .slow, thenHoldForDuration: 1.5)
            let underFinger = ten.addingTimeInterval(Double((edge - y0) / Self.hour) * 3600)
            let scrolled = wait { (try self.due(hub, "todo_review").at ?? .distantPast) > underFinger.addingTimeInterval(3600) }
            XCTAssertTrue(scrolled, "autoscroll: \((try? self.due(hub, "todo_review")).map { "\($0)" } ?? "?"); trace: \(trace())")
            let undo = app.buttons["toast-action"]
            if scrolled, undo.waitForExistence(timeout: 10) {
                undo.tap()
                XCTAssertTrue(wait { try self.due(hub, "todo_review") == Due(at: ten, day: nil) })
                // the toast gone before the next step: while it fades it sits over the bar and takes a tap meant for it
                XCTAssertTrue(undo.waitForNonExistence(timeout: 10), "autoscroll: the toast stayed")
            }
        }

        // The week (a phone's few days): the next day's column, at the same time (the day before on the last day).
        level(.week)
        let headers = app.descendants(matching: .any).matching(identifier: "todo.calendar.dayHeader")
        XCTAssertTrue(headers.firstMatch.waitForExistence(timeout: 10))
        ready()
        let todayColumn = (0..<headers.count).first { abs(headers.element(boundBy: $0).frame.midX - review.frame.midX) < headers.element(boundBy: $0).frame.width / 2 } ?? 0
        let step = todayColumn + 1 < headers.count ? 1 : -1
        let next = headers.element(boundBy: todayColumn + step)
        drag(review, to: review.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).withOffset(CGVector(dx: next.frame.midX - review.frame.midX, dy: 0)))
        expectSaved("week", at: cal.date(byAdding: .day, value: step, to: ten))

        // The month: the day before (the next on a month's 1st), in sight above today, at the same time. Today's first
        // line is 10:00's (under its date). A phone's month day is one element, its lines not apart: they are found by
        // where they are.
        ready(false)
        level(.month)
        let days = app.descendants(matching: .any).matching(identifier: "todo.calendar.monthDay")
        XCTAssertTrue(days.firstMatch.waitForExistence(timeout: 10))
        let today = monthDay(.now)
        XCTAssertTrue(today.waitForExistence(timeout: 10))
        // the months come to this one once shown: read where today is when they have stopped
        func settle() {
            var last = today.frame
            for _ in 0..<10 {
                usleep(300_000)
                if today.frame == last { return }
                last = today.frame
            }
        }
        settle()
        // today's first line well inside the months (a row cut by the bar under them is scrolled up a little, by a
        // quick drag that picks nothing up), pressed where it is on the screen: a press on a coordinate of a row out of
        // sight would first have XCTest scroll it, and land while the months still move
        let months = app.scrollViews["todo.calendar.months"].firstMatch
        if today.frame.minY + Self.monthFirstLine > months.frame.maxY - Self.hour {
            let mid = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: months.frame.midX, dy: months.frame.midY))
            mid.press(forDuration: 0.05, thenDragTo: mid.withOffset(CGVector(dx: 0, dy: -2 * Self.hour)), withVelocity: .slow,
                      thenHoldForDuration: 0.3)
            settle()
        }
        let monthStep = cal.component(.day, from: .now) > 1 ? -1 : 1
        let target = monthDay(cal.date(byAdding: .day, value: monthStep, to: .now)!)
        XCTAssertTrue(target.waitForExistence(timeout: 10))
        let screen = app.coordinate(withNormalizedOffset: .zero)
        let chip = screen.withOffset(CGVector(dx: today.frame.midX, dy: today.frame.minY + Self.monthFirstLine))
        let onTarget = screen.withOffset(CGVector(dx: target.frame.midX, dy: target.frame.minY + Self.monthFirstLine))
        chip.press(forDuration: 0.6, thenDragTo: onTarget, withVelocity: .slow, thenHoldForDuration: 0.5)
        expectSaved("month", at: cal.date(byAdding: .day, value: monthStep, to: ten))
        shot("drag-month")
    }

    /// An iPad's trackpad or mouse drags once it moves, with no hold (#2045): an hour later, then Undo.
    @MainActor func testPointerDragsOnIPad() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("an iPad's pointer") }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #2045") }
        continueAfterFailure = false
        let ten = Calendar.current.date(bySettingHour: 10, minute: 0, second: 0, of: .now)!
        try resetReview(hub, to: ten)
        start(hub, ["-calendarStartsAt", "day"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        let review = entry("检查 PR #42")
        XCTAssertTrue(review.waitForExistence(timeout: 60))
        bringIntoView(review)
        let from = review.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        from.click(forDuration: 0.05, thenDragTo: from.withOffset(CGVector(dx: 0, dy: Self.hour)), withVelocity: .slow, thenHoldForDuration: 0.3)
        XCTAssertTrue(wait { try self.due(hub, "todo_review") == Due(at: ten.addingTimeInterval(3600), day: nil) },
                      "\((try? self.due(hub, "todo_review")).map { "\($0)" } ?? "?"); trace: \(trace())")
        let undo = app.buttons["toast-action"]
        XCTAssertTrue(undo.waitForExistence(timeout: 10))
        undo.tap()
        XCTAssertTrue(wait { try self.due(hub, "todo_review") == Due(at: ten, day: nil) })
    }

    /// The way without dragging (VoiceOver's "Change Due Date…", opened here by `-openRescheduleTitled`): All Day on,
    /// Save, and 「检查 PR #42」 is due today, all day; Undo puts it back.
    @MainActor func testChangeDueDateWithoutDragging() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #2045") }
        continueAfterFailure = false
        let ten = Calendar.current.date(bySettingHour: 10, minute: 0, second: 0, of: .now)!
        try resetReview(hub, to: ten)
        start(hub, ["-openRescheduleTitled", "检查 PR #42"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        XCTAssertTrue(waitForSheet(calendarSwitch), "no sheet; trace: \(trace())")
        let allDay = app.switches["todo.calendar.rescheduleAllDay"]
        XCTAssertTrue(allDay.waitForExistence(timeout: 5))
        shot("reschedule-sheet")
        allDay.switches.firstMatch.tap()
        app.buttons["todo.calendar.rescheduleSave"].tap()
        XCTAssertTrue(wait { try self.due(hub, "todo_review") == Due(at: nil, day: self.dayKey(ten)) })
        let undo = app.buttons["toast-action"]
        XCTAssertTrue(undo.waitForExistence(timeout: 10))
        undo.tap()
        XCTAssertTrue(wait { try self.due(hub, "todo_review") == Due(at: ten, day: nil) })
    }

    /// The largest accessibility text size (DESIGN_SYSTEM.md, "UI change self-check"): the "Change Due Date" sheet and
    /// the day, the week and the month, saved as screens to look at; it only checks that each comes up.
    @MainActor func testLargestTextSize() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #2045") }
        continueAfterFailure = true
        let ten = Calendar.current.date(bySettingHour: 10, minute: 0, second: 0, of: .now)!
        try resetReview(hub, to: ten)
        start(hub, ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityXXXL",
                    "-openRescheduleTitled", "检查 PR #42"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        XCTAssertTrue(waitForSheet(calendarSwitch), "no sheet; trace: \(trace())")
        // the due date and time whole, inside the sheet (the compact picker's ran past both its edges)
        let due = app.descendants(matching: .any)["todo.calendar.rescheduleDue"].firstMatch
        let bar = app.navigationBars["改截止时间"]
        XCTAssertTrue(due.waitForExistence(timeout: 5))
        XCTAssertGreaterThanOrEqual(due.frame.minX, bar.frame.minX - 1, "due picker \(due.frame), sheet \(bar.frame)")
        XCTAssertLessThanOrEqual(due.frame.maxX, bar.frame.maxX + 1, "due picker \(due.frame), sheet \(bar.frame)")
        shot("large-sheet")
        app.terminate()
        start(hub, ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityXXXL", "-calendarStartsAt", "day"])
        let calendar = app.buttons["日历"]
        XCTAssertTrue(calendar.waitForExistence(timeout: 60))
        if !calendar.isSelected { calendar.tap() }
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.strip"].firstMatch.waitForExistence(timeout: 15))
        // an hour taller with the text (#18857), so a to-do's line holds a line of it
        XCTAssertGreaterThan(shortestHour(), Self.hour * 1.2, "the hours at the largest text size")
        shot("large-day")
        for (step, id) in [(Level.week, "todo.calendar.dayHeader"), (.month, "todo.calendar.monthDay"), (.year, "todo.calendar.yearMonth")] {
            level(step)
            XCTAssertTrue(app.descendants(matching: .any)[id].firstMatch.waitForExistence(timeout: 15), "\(step)")
            shot("large-\(step)")
        }
    }

    /// A new to-do from the axis (#18857, the system Calendar's long press): a tap on an empty hour makes nothing; a
    /// finger held there places one, due at the quarter hour under it, and New To-Do opens due then once it is let go;
    /// held and carried an hour down, an hour later.
    @MainActor func testHoldMakesANewToDo() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #18857") }
        continueAfterFailure = false
        start(hub, ["-calendarStartsAt", "day"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        XCTAssertTrue(entry("检查 PR #42").waitForExistence(timeout: 60))
        // the empty hours open from their bands (#27122): a held finger means nothing on a band
        openBands()
        let (slot, next) = try emptyHour()
        let title = app.textFields["todo.calendar.newTitle"]
        slot.tap()
        XCTAssertFalse(title.waitForExistence(timeout: 2), "a tap made a new to-do")

        slot.press(forDuration: 0.8)
        XCTAssertTrue(title.waitForExistence(timeout: 10), "no New To-Do; trace: \(trace())")
        let first = try XCTUnwrap(made(), "trace: \(trace())")
        XCTAssertEqual(Calendar.current.component(.minute, from: first) % 15, 0, "\(first)")
        shot("hold-new")
        app.buttons["sheet-close"].firstMatch.tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 10))

        slot.press(forDuration: 0.8, thenDragTo: next, withVelocity: .slow, thenHoldForDuration: 0.5)
        XCTAssertTrue(title.waitForExistence(timeout: 10), "no New To-Do; trace: \(trace())")
        let second = try XCTUnwrap(made(), "trace: \(trace())")
        XCTAssertEqual(second.timeIntervalSince(first), 60 * 60, "trace: \(trace())")
        app.buttons["sheet-close"].firstMatch.tap()
    }

    /// A to-do due as late as 23:59 (#18857, the owner's report from a phone): its line is in the day's last hour
    /// (#27122), and the axis scrolled to its end shows it whole above the bar under it, with no pull past the end; on
    /// the day and a phone's few days.
    @MainActor func testALateToDoScrollsIntoSightWhole() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        continueAfterFailure = true
        let late = Calendar.current.date(bySettingHour: 23, minute: 59, second: 0, of: .now)!
        try resetReview(hub, to: late)
        for mode in ["day", "week"] {
            start(hub, ["-calendarStartsAt", mode])
            let calendarSwitch = app.buttons["日历"]
            XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60), mode)
            if !calendarSwitch.isSelected { calendarSwitch.tap() }
            let review = entry("检查 PR #42")
            XCTAssertTrue(review.waitForExistence(timeout: 60), mode)
            let axis = try XCTUnwrap(app.scrollViews.containing(.any, identifier: "todo.calendar.axis").allElementsBoundByIndex
                .min { $0.frame.height < $1.frame.height }, mode)
            for _ in 0..<4 { axis.swipeUp(velocity: .fast) }
            sleep(2)
            XCTAssertLessThanOrEqual(review.frame.maxY, axis.frame.maxY + 0.5, "\(mode): the line \(review.frame) past the axis \(axis.frame)")
            XCTAssertGreaterThanOrEqual(review.frame.minY, axis.frame.minY - 0.5, "\(mode): \(review.frame) in \(axis.frame)")
            shot("late-\(mode)")
            app.terminate()
        }
        try resetReview(hub, to: Calendar.current.date(bySettingHour: 10, minute: 0, second: 0, of: .now)!)
    }

    /// The phone's calendar events (#18857): off by default (Settings › Advanced › This iPhone); turned on there (made-up
    /// events, `-calendarSampleEvents`, so no system prompt), the day draws them as long as they last, side by side where
    /// they overlap, and the month's days count them; one tapped shows what it is, read only, with the way to the system
    /// Calendar; turned off, they are gone.
    @MainActor func testPhoneEventsWhenTurnedOn() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("a phone's Settings") }
        continueAfterFailure = false
        func settingsSwitch() -> XCUIElement {
            app = XCUIApplication()
            let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
            app.launchArguments = ["-pairURL", pair, "-tab", "settings", "-dev.openChat", "", "-calendarSampleEvents", "YES",
                                   "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            app.launchPinned()
            let row = app.settingsEntry("settings-phone-data")
            XCTAssertTrue(row.exists, "no phone data row under Devices & Hub:\n\(app.debugDescription)")
            row.tap()
            let toggle = app.switches["在待办日历里显示日程"]
            for _ in 0..<8 where !(toggle.exists && toggle.isHittable) { app.swipeUp() }
            XCTAssertTrue(toggle.waitForExistence(timeout: 10), "no switch:\n\(app.debugDescription)")
            return toggle
        }
        var toggle = settingsSwitch()
        if toggle.value as? String == "1" { toggle.switches.firstMatch.tap() } // left on by a run that failed
        XCTAssertEqual(toggle.value as? String, "0", "off by default")
        toggle.switches.firstMatch.tap()
        XCTAssertTrue(wait { toggle.value as? String == "1" }, "not on")
        shot("events-settings")
        app.terminate()

        start(hub, ["-calendarStartsAt", "day", "-calendarSampleEvents", "YES"], events: nil)
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        let review = app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier == 'todo.calendar.event' AND label BEGINSWITH '设计评审'")).firstMatch
        XCTAssertTrue(review.waitForExistence(timeout: 30), "no event:\n\(app.debugDescription)")
        XCTAssertTrue(review.label.contains("工作"), review.label)
        // the two in the evening side by side
        let dinner = app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier == 'todo.calendar.event' AND label BEGINSWITH '和小林吃饭'")).firstMatch
        let weekly = app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier == 'todo.calendar.event' AND label BEGINSWITH '周会'")).firstMatch
        XCTAssertTrue(dinner.exists && weekly.exists)
        XCTAssertLessThanOrEqual(dinner.frame.maxX, weekly.frame.minX + 1, "\(dinner.frame) \(weekly.frame)")
        bringIntoView(review)
        shot("events-day")
        review.tap()
        let open = app.buttons["todo.calendar.openInCalendar"]
        XCTAssertTrue(open.waitForExistence(timeout: 10), "no event card:\n\(app.debugDescription)")
        shot("events-card")
        app.buttons["sheet-close"].firstMatch.tap()
        XCTAssertTrue(open.waitForNonExistence(timeout: 10))
        level(.month)
        let today = monthDay(.now)
        XCTAssertTrue(today.waitForExistence(timeout: 10))
        XCTAssertTrue((today.value as? String ?? "").contains("个日程"), "the month's day counts its events: \(today.value ?? "nil")")
        shot("events-month")
        app.terminate()

        toggle = settingsSwitch()
        toggle.switches.firstMatch.tap()
        XCTAssertTrue(wait { toggle.value as? String == "0" }, "not off")
        app.terminate()
        start(hub, ["-calendarStartsAt", "day", "-calendarSampleEvents", "YES"], events: nil)
        XCTAssertTrue(app.buttons["日历"].waitForExistence(timeout: 60))
        if !app.buttons["日历"].isSelected { app.buttons["日历"].tap() }
        XCTAssertTrue(entry("检查 PR #42").waitForExistence(timeout: 30))
        XCTAssertFalse(app.descendants(matching: .any)["todo.calendar.event"].exists, "events shown while off")
    }

    /// Turned on, the calendar never asks for calendar access itself (the owner's rule): it reads only what was allowed
    /// in Settings, so opening it brings no system prompt, whatever this simulator was asked before.
    @MainActor func testTheCalendarNeverAsksForCalendarAccess() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        start(hub, ["-calendarStartsAt", "day"], events: true)
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        XCTAssertTrue(entry("检查 PR #42").waitForExistence(timeout: 30))
        level(.month)
        sleep(3)
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        XCTAssertEqual(springboard.alerts.count + app.alerts.count, 0, "a prompt came up:\n\(springboard.debugDescription)")
    }

    /// The axis pinched (#18857): together, the hours are at their shortest (40 pt, #27122: the least an hour takes);
    /// apart, taller, and kept on the device (the next launch opens with them). Launched without the zoom other tests
    /// start from.
    @MainActor func testPinchZoomsTheAxis() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard ProcessInfo.processInfo.environment["PERSONA_BEFORE"] == nil else { throw XCTSkip("not in the app before #18857") }
        continueAfterFailure = false
        func open() {
            start(hub, ["-calendarStartsAt", "day"], zoomed: true)
            let calendarSwitch = app.buttons["日历"]
            XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
            if !calendarSwitch.isSelected { calendarSwitch.tap() }
            XCTAssertTrue(hourRow.waitForExistence(timeout: 60))
        }
        var hourRow: XCUIElement { app.descendants(matching: .any).matching(identifier: "todo.calendar.hour").firstMatch }
        open()
        let axis = try XCTUnwrap(app.scrollViews.containing(.any, identifier: "todo.calendar.axis").allElementsBoundByIndex
            .min { $0.frame.height < $1.frame.height })
        axis.pinch(withScale: 0.2, velocity: -2)
        XCTAssertEqual(shortestHour(), 40, accuracy: 1, "together: the shortest hour")
        axis.pinch(withScale: 2.5, velocity: 2)
        let apart = shortestHour()
        XCTAssertGreaterThan(apart, 70, "apart: taller")
        shot("pinched")
        app.terminate()
        open()
        XCTAssertEqual(shortestHour(), apart, accuracy: 1, "kept on the device")
    }

    /// Up and down the levels (#18857, as the system Calendar): the day's Back goes to its month, the month's to its
    /// year; this month in the year opens it, and today in the month opens its day.
    @MainActor func testLevelsUpAndDown() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("a phone's levels") }
        continueAfterFailure = false
        start(hub, ["-calendarStartsAt", "day"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.strip"].waitForExistence(timeout: 15))
        level(.month)
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.monthDay"].firstMatch.waitForExistence(timeout: 10))
        level(.year)
        let months = app.descendants(matching: .any).matching(identifier: "todo.calendar.yearMonth")
        XCTAssertTrue(months.firstMatch.waitForExistence(timeout: 10))
        shot("calendar-year")
        XCTAssertFalse(app.buttons["todo.calendar.up"].exists, "nothing above the year")
        let name = DateFormatter()
        name.locale = Locale(identifier: "zh_CN")
        name.setLocalizedDateFormatFromTemplate("yMMMM")
        let thisMonth = months.matching(NSPredicate(format: "label == %@", name.string(from: .now))).firstMatch
        XCTAssertTrue(thisMonth.waitForExistence(timeout: 10), "no \(name.string(from: .now)) in the year")
        thisMonth.tap()
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.monthDay"].firstMatch.waitForExistence(timeout: 10))
        openToday()
        XCTAssertTrue(app.descendants(matching: .any)["todo.calendar.strip"].waitForExistence(timeout: 10))
    }

    /// The day's pages follow the finger (#18857): swiped to the left from mid-screen it is tomorrow; swiped back to the
    /// right from mid-screen it is today again, and the page is still up (that swipe is the calendar's, only the screen's
    /// edge is the system's Back); the strip swiped to the left is the same weekday a week on.
    @MainActor func testSwipesTurnPages() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("a phone's day") }
        continueAfterFailure = false
        start(hub, ["-calendarStartsAt", "day"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        let line = app.descendants(matching: .any)["todo.calendar.dateLine"]
        XCTAssertTrue(line.waitForExistence(timeout: 15))
        let today = line.label
        func swipe(from x0: CGFloat, to x1: CGFloat, at y: CGFloat) {
            app.coordinate(withNormalizedOffset: CGVector(dx: x0, dy: y))
                .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: x1, dy: y)))
        }
        swipe(from: 0.8, to: 0.15, at: 0.65)
        XCTAssertTrue(wait { line.label != today }, "the day did not turn")
        let tomorrow = line.label
        swipe(from: 0.25, to: 0.9, at: 0.65)
        XCTAssertTrue(wait { line.label == today }, "the day did not turn back: \(line.label)")
        XCTAssertTrue(calendarSwitch.exists, "a swipe from mid-screen left the page")
        let strip = app.descendants(matching: .any)["todo.calendar.strip"].firstMatch
        let y = strip.frame.midY / app.frame.height
        swipe(from: 0.8, to: 0.15, at: y)
        XCTAssertTrue(wait { line.label != today && line.label != tomorrow }, "the strip did not turn a week: \(line.label)")
    }

    /// The months (#18857): they scroll on, up and down, into the months after; the list style lists the picked day's
    /// to-dos under them, today's when Today is tapped; a listed to-do opens.
    @MainActor func testMonthsScrollAndList() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        continueAfterFailure = false
        start(hub, ["-calendarStartsAt", "month"])
        let calendarSwitch = app.buttons["日历"]
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        XCTAssertTrue(monthDay(.now).waitForExistence(timeout: 15))
        shot("month-stacked")
        let cal = Calendar.current
        let later = cal.date(byAdding: .month, value: 2, to: cal.date(bySetting: .day, value: 15, of: .now) ?? .now)!
        let months = app.scrollViews["todo.calendar.months"].firstMatch
        XCTAssertTrue(months.waitForExistence(timeout: 5))
        for _ in 0..<6 where !monthDay(later).exists { months.swipeUp() }
        XCTAssertTrue(monthDay(later).waitForExistence(timeout: 5), "the months did not scroll on")
        XCTAssertTrue(app.buttons["todo.calendar.monthStyle"].exists, "no month style menu")
        // the list style (its menu item shares List | Calendar's name, so set at launch): today picked, its to-dos under
        // the months
        app.terminate()
        start(hub, ["-calendarStartsAt", "month", "-calendarMonthStyle", "list"])
        XCTAssertTrue(calendarSwitch.waitForExistence(timeout: 60))
        if !calendarSwitch.isSelected { calendarSwitch.tap() }
        XCTAssertTrue(app.buttons["todo.calendar.today"].waitForExistence(timeout: 15))
        app.buttons["todo.calendar.today"].tap()
        let listed = app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier == 'todo.calendar.stackEntry' AND label BEGINSWITH %@", "检查 PR #42,")).firstMatch
        XCTAssertTrue(listed.waitForExistence(timeout: 10), "today's list")
        shot("month-list")
        listed.tap()
        XCTAssertTrue(app.switches["todo.plan.due"].waitForExistence(timeout: 15))
    }

    /// A calendar level (#18857).
    enum Level: CustomStringConvertible {
        case day, week, month, year
        /// An iPad's segment.
        var segment: String { switch self { case .day: "日"; case .week: "周"; case .month: "月"; case .year: "年" } }
        var description: String { switch self { case .day: "day"; case .week: "week"; case .month: "month"; case .year: "year" } }
    }

    /// Shows a level: an iPad's segmented control; on a phone the day level's menu (Single Day, Multi-Day), and the
    /// Back above for the month (from the day level) and the year (from the month).
    @MainActor private func level(_ level: Level) {
        if UIDevice.current.userInterfaceIdiom == .pad {
            app.buttons[level.segment].tap()
            return
        }
        switch level {
        case .day, .week:
            let menu = app.buttons["todo.calendar.dayLevel"]
            XCTAssertTrue(menu.waitForExistence(timeout: 10), "no day level's menu")
            menu.tap()
            let item = app.buttons[level == .day ? "单日" : "多日"]
            XCTAssertTrue(item.waitForExistence(timeout: 5), "no \(level) in the menu")
            item.tap()
        case .month, .year:
            let up = app.buttons["todo.calendar.up"]
            XCTAssertTrue(up.waitForExistence(timeout: 10), "no Back above")
            up.tap()
        }
    }

    /// Today in the month opens its day level: on an iPad at a tap, on a phone through its card's Show Day (#21698).
    @MainActor private func openToday() {
        let today = monthDay(.now)
        XCTAssertTrue(today.waitForExistence(timeout: 10), "no today in the month")
        today.tap()
        let showDay = app.buttons["todo.calendar.showDay"]
        if UIDevice.current.userInterfaceIdiom == .phone, showDay.waitForExistence(timeout: 5) { showDay.tap() }
    }

    /// A row of the day's card (#21698), by its title.
    @MainActor private func cardEntry(_ title: String) -> XCUIElement {
        app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier == 'todo.calendar.dayCardEntry' AND label BEGINSWITH %@", title + ",")).firstMatch
    }

    /// A day of the months, by its label (the app's Simplified Chinese date).
    @MainActor private func monthDay(_ date: Date) -> XCUIElement {
        let name = DateFormatter()
        name.locale = Locale(identifier: "zh_CN")
        name.dateStyle = .full
        return app.descendants(matching: .any).matching(identifier: "todo.calendar.monthDay")
            .matching(NSPredicate(format: "label == %@", name.string(from: date))).firstMatch
    }

    /// The `-openRescheduleTitled` sheet is up. It opens with the calendar, asked again for a few seconds when the
    /// page's push drops it; else once the calendar is switched to (from the list, or from the list and back). A tap
    /// on the switch while it is up would close it, so the switch waits until the asking is over. The sheet is known
    /// by its bar: at the largest text size an iPad's sheet has its All Day switch below the fold, not drawn.
    @MainActor private func waitForSheet(_ calendarSwitch: XCUIElement) -> Bool {
        let sheet = app.navigationBars["改截止时间"]
        if sheet.waitForExistence(timeout: 15) { return true }
        if calendarSwitch.isSelected { app.buttons["列表"].tap() }
        calendarSwitch.tap()
        return sheet.waitForExistence(timeout: 20)
    }

    /// The least an hour takes on the axis (`Theme.CalendarGrid.hour`, #27122), and where a month day's first line is
    /// from its top (its date and the Chinese calendar's day in `Theme.Size.wellS`, under `Theme.Space.xs`, then half a
    /// line).
    private static let hour: CGFloat = 40
    private static let monthFirstLine: CGFloat = 44

    /// Launches the app paired with the mock on the to-dos page, in Simplified Chinese and the run's appearance
    /// (PERSONA_APPEARANCE, set for every test: the first one in a configuration doesn't inherit it), the axis at its
    /// default zoom unless `zoomed` (the zoom a pinch keeps on the device). A first launch on a fresh simulator can pair
    /// after the page was asked for and stay on the assistant's home: then once more.
    @MainActor private func start(_ hub: String, _ extra: [String] = [], zoomed: Bool = false, events: Bool? = false) {
        switch ProcessInfo.processInfo.environment["PERSONA_APPEARANCE"] {
        case "dark": XCUIDevice.shared.appearance = .dark
        case "light": XCUIDevice.shared.appearance = .light
        default: break
        }
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // the month stacked unless a test says otherwise: the style is kept on the device from run to run
        let style = extra.contains("-calendarMonthStyle") ? [] : ["-calendarMonthStyle", "stacked"]
        let zoom = zoomed ? [] : ["-todos.calendar.hourZoom", "1"]
        // the phone's events off (a simulator's own calendar would add to the to-dos), unless a test says (nil: as stored)
        let phoneEvents = events.map { ["-todos.calendar.phoneEvents", $0 ? "YES" : "NO"] } ?? []
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-openAssistantPage", "todos",
                               "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"] + style + zoom + phoneEvents + extra
        app.launchPinned()
        if !app.buttons["日历"].waitForExistence(timeout: 45) {
            app.terminate()
            app.launchPinned()
        }
    }

    /// The block put two hours under the All Day row, whatever the time: the axis opens on the hour it is now, so a
    /// 10:00 block can be above or below the part in sight (and swipes fling on). Two, not one: held within a finger of
    /// the axis's top a carried block scrolls the axis up (#2045), which an hour under the row could be once it stopped
    /// half an hour short (after midnight the axis opens at 0:00 and the block comes a long way). The axis is dragged by
    /// its hours' column (under All Day's label) and held at the end, so it stops where it was let go; long ways take a
    /// few drags.
    @MainActor private func bringIntoView(_ element: XCUIElement) {
        let allDay = app.staticTexts["全天"].firstMatch
        let bar = app.descendants(matching: .any)["todo.calendar.undated"]
        guard allDay.waitForExistence(timeout: 10), bar.exists else { return }
        let top = allDay.frame.maxY, bottom = bar.frame.minY
        let target = top + 2 * Self.hour, room = bottom - top - 2 * Self.hour
        // frames are the screen's; an iPad's app can sit in a window away from its corner
        let origin = app.coordinate(withNormalizedOffset: .zero), window = app.frame
        var last = CGFloat.nan
        for _ in 0..<6 {
            let dy = target - element.frame.minY
            // close enough, or the axis is at its end (late in the day the 10:00 block can't get any higher)
            if abs(dy) < Self.hour / 2 || abs(element.frame.minY - last) < Self.hour / 8 { return }
            last = element.frame.minY
            let step = max(-room, min(room, dy))
            // from near the axis's bottom when it goes up, near its top when it goes down: the drag stays on it
            let y0 = step < 0 ? bottom - Self.hour / 2 : top + Self.hour / 2
            let start = origin.withOffset(CGVector(dx: allDay.frame.midX - window.minX, dy: y0 - window.minY))
            start.press(forDuration: 0.05, thenDragTo: start.withOffset(CGVector(dx: 0, dy: step)), withVelocity: .slow,
                        thenHoldForDuration: 0.3)
        }
    }

    /// What the app's last drags did (DEBUG builds, `CalendarDragTrace`).
    @MainActor private func trace() -> String {
        app.descendants(matching: .any)["todo.calendar.undated"].value as? String ?? "none"
    }

    /// When the last new to-do placed by a held finger is due (the trace's "make let go <date>").
    @MainActor private func made() -> Date? {
        guard let line = trace().split(separator: "|").last(where: { $0.hasPrefix("make let go ") }) else { return nil }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd HH:mm:ss Z"
        return f.date(from: String(line.dropFirst("make let go ".count)))
    }

    /// The middle of an hour wholly in sight with no to-do on it or the hour after, at least an hour under the All Day
    /// row and the hour after in sight too: held within a finger of the axis's top or bottom edge, the axis scrolls
    /// (as a carried to-do does), and the time under the finger moves with it. In the day's column; and the same place
    /// in the hour after (#27122: hours are not all as tall).
    @MainActor private func emptyHour() throws -> (XCUICoordinate, XCUICoordinate) {
        let allDay = app.staticTexts["全天"].firstMatch
        let bar = app.descendants(matching: .any)["todo.calendar.undated"]
        XCTAssertTrue(allDay.waitForExistence(timeout: 10) && bar.exists)
        let top = allDay.frame.maxY, bottom = bar.frame.minY - Self.hour
        let taken = app.descendants(matching: .any).matching(identifier: "todo.calendar.entry").allElementsBoundByIndex.map(\.frame)
        let hours = app.descendants(matching: .any).matching(identifier: "todo.calendar.hour").allElementsBoundByIndex.map(\.frame)
            .sorted { $0.minY < $1.minY }
        let i = try XCTUnwrap(hours.indices.dropLast().first { i in
            let h = hours[i], next = hours[i + 1]
            let both = CGRect(x: h.minX, y: h.minY, width: h.width, height: next.maxY - h.minY)
            return abs(next.minY - h.maxY) < 1 && h.minY >= top + Self.hour && both.maxY <= bottom
                && !taken.contains { $0.intersects(both) }
        }, "no empty hour in sight: \(hours) taken \(taken)")
        let origin = app.coordinate(withNormalizedOffset: .zero)
        func at(_ h: CGRect) -> XCUICoordinate { origin.withOffset(CGVector(dx: h.minX + h.width * 0.6, dy: h.minY + h.height * 0.6)) }
        return (at(hours[i]), at(hours[i + 1]))
    }

    /// Every band of empty hours opened (#27122), one tap each.
    @MainActor private func openBands() {
        let bands = app.descendants(matching: .any).matching(identifier: "todo.calendar.band")
        for _ in 0..<8 where bands.count > 0 {
            let n = bands.count
            bands.firstMatch.tap()
            XCTAssertTrue(wait { bands.count < n }, "a band did not open")
        }
        XCTAssertEqual(bands.count, 0, "bands left")
    }

    /// The shortest hour on the axis (#27122: an hour with a line or two, or one opened from a band, takes the least).
    @MainActor private func shortestHour() -> CGFloat {
        app.descendants(matching: .any).matching(identifier: "todo.calendar.hour").allElementsBoundByIndex
            .map(\.frame.height).filter { $0 > 0 }.min() ?? 0
    }

    /// Held still, then carried slowly to `target` and held there a moment before it is let go.
    @MainActor private func drag(_ element: XCUIElement, to target: XCUICoordinate) {
        element.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.6, thenDragTo: target, withVelocity: .slow, thenHoldForDuration: 0.5)
    }

    /// 「检查 PR #42」 due today at 10:00 again, whatever an earlier run left.
    private func resetReview(_ hub: String, to ten: Date) throws {
        try send(hub, "PATCH", "/api/v1/todos/todo_review", ["due_at": ISO8601DateFormatter().string(from: ten)])
    }

    /// A request to the mock hub, waited for; fails the test on an error status.
    private func send(_ hub: String, _ method: String, _ path: String, _ body: [String: Any]? = nil) throws {
        var req = URLRequest(url: URL(string: hub + path)!)
        req.httpMethod = method
        req.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        if let body {
            req.httpBody = try JSONSerialization.data(withJSONObject: body)
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        let done = expectation(description: "\(method) \(path)")
        let status = Status()
        URLSession.shared.dataTask(with: req) { _, response, _ in
            status.code = (response as? HTTPURLResponse)?.statusCode ?? 0
            done.fulfill()
        }.resume()
        wait(for: [done], timeout: 10)
        XCTAssertTrue((200..<300).contains(status.code), "\(method) \(path): \(status.code)")
    }

    /// A response's status, set on URLSession's queue and read once the request is done.
    private final class Status: @unchecked Sendable {
        var code = 0
    }

    private struct Due: Equatable {
        var at: Date?
        var day: String?
    }

    /// Whether the mock has the to-do closed.
    private func isDone(_ hub: String, _ id: String) throws -> Bool {
        let t = try XCTUnwrap(todos(hub).first { $0["id"] as? String == id })
        return t["done_at"] is String
    }

    /// The mock's due date of a to-do: its moment, or its day.
    private func due(_ hub: String, _ id: String) throws -> Due {
        let t = try XCTUnwrap(todos(hub).first { $0["id"] as? String == id })
        let at = (t["due_at"] as? String).flatMap { ISO8601DateFormatter().date(from: $0) }
        return Due(at: at, day: t["due_date"] as? String)
    }

    private func dayKey(_ date: Date) -> String {
        let c = Calendar.current.dateComponents([.year, .month, .day], from: date)
        return String(format: "%04d-%02d-%02d", c.year!, c.month!, c.day!)
    }

    /// An entry on the calendar, by its title (its label starts with it).
    @MainActor private func entry(_ title: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@", title + ",")).firstMatch
    }

    private func todos(_ hub: String) throws -> [[String: Any]] {
        let data = try Data(contentsOf: URL(string: hub + "/api/v1/todos")!)
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        return try XCTUnwrap(body["todos"] as? [[String: Any]])
    }

    /// Whether check holds within ten seconds.
    private func wait(_ check: () throws -> Bool) -> Bool {
        let deadline = Date.now.addingTimeInterval(10)
        while Date.now < deadline {
            if (try? check()) == true { return true }
            usleep(200_000)
        }
        return false
    }

    @MainActor private func shot(_ name: String) {
        // The screen's, not the app's: on an iPad on its side the app's comes back as the portrait frame buffer cut to
        // the screen's height. The screen's may also come back upright-portrait; it is turned to how it is held.
        let s = XCUIScreen.main.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            let look = ProcessInfo.processInfo.environment["PERSONA_SHOTS_APPEARANCE"].map { "-" + $0 } ?? ""
            let device = UIDevice.current.userInterfaceIdiom == .pad ? "-ipad" : ""
            let png = upright(s.image).pngData() ?? s.pngRepresentation
            try? png.write(to: URL(fileURLWithPath: dir).appendingPathComponent(name + device + look + ".png"))
        }
    }

    /// The image as the device is held: a portrait frame buffer of a device turned left (its top on the right) is
    /// turned a quarter counterclockwise.
    @MainActor private func upright(_ image: UIImage) -> UIImage {
        guard XCUIDevice.shared.orientation == .landscapeLeft, let cg = image.cgImage, cg.width < cg.height else { return image }
        let w = CGFloat(cg.width), h = CGFloat(cg.height)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        return UIGraphicsImageRenderer(size: CGSize(width: h, height: w), format: format).image { ctx in
            ctx.cgContext.translateBy(x: 0, y: w)
            ctx.cgContext.rotate(by: -.pi / 2)
            UIImage(cgImage: cg).draw(in: CGRect(x: 0, y: 0, width: w, height: h))
        }
    }
}
