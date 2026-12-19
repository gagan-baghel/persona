import XCTest

/// The shell composer over the long main conversation (#2660's composer): the card opening and closing with the
/// keyboard, typing until it grows, send and the mic swapping, and the + panel with and without the keyboard.
/// Mock: the `assistant` suite's (`scripts/app/perf-test.sh composer`). With `-perfCounts YES` each run's
/// `frames.json` also lists the view bodies evaluated, which shows how far a keystroke redraws.
///
/// Inside a measured block the test only taps, drags and types at places found beforehand, and waits by sleeping:
/// an element query snapshots the whole accessibility tree of the long conversation on the app's main thread
/// (100 ms and more on a simulator), and those frames would be counted as the composer's.
final class PerfComposerTests: PerfTestCase {
    @MainActor private func openMain(_ extra: [String] = []) {
        launch(["-dev.openChat", "", "-app.tab", "assistant", "-tab", "assistant", "-openAssistant", PerfAssistantTests.main,
                "-holdChromeOpen", "YES", "-openDraftsFresh", "YES", "-perfCounts", "YES", "-composerBaseline", "YES", "-probes", "NO"] + extra)
        see(app.buttons["assistant-sidebar-button"], "the main conversation", timeout: 30)
        see(field, "the composer")
        sleep(2)
    }

    @MainActor private var field: XCUIElement { any("shell-composer-field") }

    /// A point on screen, resolved now; tapping it later needs no element query.
    @MainActor private func point(_ e: XCUIElement) -> XCUICoordinate {
        let f = e.frame
        return app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: f.midX, dy: f.midY))
    }

    @MainActor private func erase(_ n: Int) {
        app.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: n))
    }

    /// The photo-library prompt the panel's first open can raise, answered before anything is measured.
    @MainActor private func answerPhotoPrompt() {
        let alerts = XCUIApplication(bundleIdentifier: "com.apple.springboard").alerts
        for label in ["允许完全访问", "Allow Full Access", "允许", "Allow"] {
            let b = alerts.buttons[label]
            if b.waitForExistence(timeout: 1) { b.tap(); return }
        }
    }

    /// Opens the panel once from `plus` (answering the library prompt), and returns where its close button is.
    @MainActor private func warmPanel(_ plus: XCUICoordinate) -> XCUICoordinate {
        plus.tap()
        answerPhotoPrompt()
        see(any("attach-sheet"), "the + panel")
        sleep(2)
        let close = point(app.buttons["attach-close"].firstMatch)
        close.tap()
        _ = wait(any("attach-sheet"), shown: false)
        sleep(2)
        return close
    }

    /// Tapped into, the one line opens into the card with the keyboard; dragged away, it folds back.
    @MainActor func testComposerFocusAndBlur() throws {
        openMain()
        let tap = point(field)
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.3))
        let to = from.withOffset(CGVector(dx: 0, dy: 160))
        measureFrames(metrics()) {
            tap.tap()
            sleep(2)
            from.press(forDuration: 0.05, thenDragTo: to, withVelocity: .default, thenHoldForDuration: 0.1)
            sleep(2)
        }
        XCUIDevice.shared.press(.home)
        XCTAssertTrue(app.wait(for: .runningBackground, timeout: 5) || app.state == .runningBackgroundSuspended)
        app.activate()
        see(field, "the composer after returning")
    }

    /// A person's pace into the open card, over five lines (the box grows) and back to empty.
    @MainActor func testComposerTypingGrows() throws {
        openMain()
        field.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "no software keyboard")
        sleep(1)
        XCTAssertTrue((field.value as? String ?? "").isEmpty, "multiline measurement starts at an empty draft")
        let text = "看一下这个页面为什么会卡，顺便测一下输入的延迟\n第二行\n第三行比较长一点，会折到下一行去看看高度怎么变\n四行目の入力\n第五行"
        measureFrames(metrics()) {
            app.typeText(text)
            erase(text.count + 2)
        }
        let runs = mock("frames?name=" + testName)["runs"] as? [[String: Any]]
        let layout = try XCTUnwrap(runs?.last?["chat_layout"] as? [String: Int])
        for counter in ["proposal", "placement", "fieldFit", "textMeasurement", "heightPublication"] {
            XCTAssertGreaterThan(layout[counter, default: 0], 0, counter)
        }
    }

    /// The same, typed in plain letters: the keyboard's own work for Chinese text (its tokenizer) stays out of it.
    @MainActor func testComposerTypingLatin() throws {
        openMain()
        field.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "no software keyboard")
        sleep(1)
        let text = "why does this page stutter while typing, and how long does a key take to show up on screen\nsecond line\nthird"
        measureFrames(metrics()) {
            app.typeText(text)
            erase(text.count + 2)
        }
    }

    /// The same edit and unbroken draft, with and without a long transcript behind the bar.
    @MainActor func testLongDraftOnStarter() throws {
        launch(["-app.tab", "assistant", "-tab", "assistant", "-newAssistant", "YES", "-dev.openChat", "",
                "-composerBaseline", "YES", "-checkpointLongDraft", "YES", "-probes", "NO"])
        see(any("assistant-welcome"), "the starter")
        try measureLongDraft()
    }

    @MainActor func testLongDraftInAssistant() throws {
        openMain(["-checkpointLongDraft", "YES"])
        try measureLongDraft()
    }

    @MainActor private func measureLongDraft() throws {
        let length = 4096
        field.tap()
        XCTAssertEqual(try XCTUnwrap((field.value as? String)?.count), length)
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        measureFrames(metrics()) {
            app.typeText("字")
            erase(1)
        }
        XCTAssertEqual(try XCTUnwrap((field.value as? String)?.count), length)
        app.typeKey("a", modifierFlags: .command)
        erase(1)
    }

    /// A quoted Agent draft opens in the page editor. Measure a focused edit there, stop the
    /// foreground sample, then leave and return with the edited draft folded back into the bar.
    @MainActor func testQuotedAgentPageEditAndReturn() throws {
        launch(["-composerBaseline", "YES", "-probes", "NO", "-app.tab", "chats", "-tab", "dev", "-dev.openChat", "",
                "-openSession", PerfAgentsTests.weather, "-openDraftsFresh", "YES", "-showSampleQuotes", "YES", "-holdChromeOpen", "YES"])
        see(field, "the Agent composer")
        field.tap()
        let draft = "一行\n二行目"
        app.typeText(draft)
        any("shell-composer-expand").tap()
        let page = any("composer-page-field")
        see(page, "the page editor")
        see(any("composer-page-quotes"), "the quoted items")
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        measureFrames(metrics()) {
            app.typeText("字")
            erase(1)
        }
        XCTAssertTrue(page.value as? String == draft)
        any("composer-page-collapse").tap()
        XCUIDevice.shared.press(.home)
        XCTAssertTrue(app.wait(for: .runningBackground, timeout: 5) || app.state == .runningBackgroundSuspended)
        app.activate()
        XCTAssertTrue(field.value as? String == draft)
        field.tap()
        see(any("shell-composer-send"), "send the fixture and clear its quotes").tap()
    }

    /// One character in and out: send grows in over the mic's place and goes again.
    @MainActor func testComposerSendSwap() throws {
        openMain()
        field.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "no software keyboard")
        sleep(1)
        measureFrames(metrics()) {
            for _ in 0..<3 {
                app.typeText("a")
                usleep(800_000)
                erase(1)
                usleep(800_000)
            }
        }
    }

    /// The + panel opened from the one line and closed again (no keyboard).
    @MainActor func testComposerPlusPanel() throws {
        openMain()
        let plus = point(app.buttons["shell-composer-add"].firstMatch)
        let close = warmPanel(plus)
        measureFrames(metrics()) {
            plus.tap()
            sleep(2)
            close.tap()
            sleep(2)
        }
    }

    /// + with the keyboard up: the keyboard goes first, then the panel (Telegram's hand-off), and back.
    @MainActor func testComposerPlusOverKeyboard() throws {
        openMain()
        field.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "no software keyboard")
        sleep(1)
        let plus = point(app.buttons["shell-composer-add"].firstMatch) // the card's row, over the keyboard
        let close = warmPanel(plus) // closed, the keyboard stays down (Telegram's): the field is the one line again
        let tap = point(field)
        measureFrames(metrics()) {
            tap.tap()
            sleep(2)
            plus.tap()
            sleep(2)
            close.tap()
            sleep(2)
        }
    }
}
