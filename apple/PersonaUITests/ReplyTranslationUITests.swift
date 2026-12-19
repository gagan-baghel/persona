import XCTest

/// Translate under a reply (#20662) against scripts/mock/mock_hub.py, whose translation comes block by block as a model
/// writes it: the button turns into Stop at once, the translation shows under each block, the menu beside it switches to
/// Translation Only without asking again, Show Original brings the reply back, and Stop cancels on the hub. Select Text
/// on the translated reply selects the words that show (#21598).
///   PORT=18950 MOCK_REPLY_TRANSLATE=1 python3 scripts/mock/mock_hub.py &
///   TEST_RUNNER_PERSONA_MOCK_HUB=http://127.0.0.1:18950 xcodebuild test … -only-testing:PersonaUITests/ReplyTranslationUITests
/// `TEST_RUNNER_PERSONA_SHOTS=<dir>` saves Select Text's screens, named by the simulator's appearance;
/// `TEST_RUNNER_PERSONA_KEEP_GOING=1` goes on past a failure (to record a build without the fix to its end).
final class ReplyTranslationUITests: XCTestCase {
    private var app: XCUIApplication!
    private var hub: String { ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] ?? "" }

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] != nil else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_REPLY_TRANSLATE=1 (PERSONA_MOCK_HUB)")
        }
    }

    /// The Agents chat whose last reply is the English one, as it loads (`showing`: words of it that show then). No
    /// draft kept from an earlier run: Select Text's test pastes into the box. Shown first as Original and Translation:
    /// a test that picks Translation Only from the menu makes it the default, which the simulator keeps.
    @MainActor private func open(_ extra: [String] = [], showing: String = "Set up the release checklist") {
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-tab", "dev", "-openSession", "macbook/a1f3c2d4-0000-4000-8000-000000020662",
                               "-openChatsFresh", "YES", "-openDraftsFresh", "YES", "-translate.replyMode", "bilingual"] + extra
        app.launchPinned()
        XCTAssertTrue(words(showing).waitForExistence(timeout: 20), "the reply did not show:\n\(app.debugDescription)")
    }

    private func words(_ prefix: String) -> XCUIElement {
        app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", prefix)).firstMatch
    }

    private var translate: XCUIElement { app.buttons.matching(identifier: "chat.translate").firstMatch }

    private func menuItem(_ label: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "(elementType == %d OR elementType == %d) AND label == %@",
            XCUIElement.ElementType.menuItem.rawValue, XCUIElement.ElementType.button.rawValue, label)).firstMatch
    }

    /// What the mock was asked: starts, polls and cancels.
    private func asked() async throws -> [String: Int] {
        var r = URLRequest(url: try XCTUnwrap(URL(string: hub + "/mock/reply_translate")))
        r.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        let data = try await URLSession.shared.data(for: r).0
        return try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Int])
    }

    @MainActor func testTheTranslationComesUnderEachBlockThenInItsPlace() async throws {
        open()
        XCTAssertTrue(translate.waitForExistence(timeout: 10), "no Translate under the reply:\n\(app.debugDescription)")
        XCTAssertEqual(translate.label, "翻译")
        let before = try await asked()["starts"] ?? 0
        translate.tap()
        // Under each block, the original still there; the table's cells too.
        XCTAssertTrue(words("设置发布检查清单").waitForExistence(timeout: 10), "no translation under the heading:\n\(app.debugDescription)")
        XCTAssertTrue(words("发布小组").waitForExistence(timeout: 10), "no translation in the table:\n\(app.debugDescription)")
        XCTAssertTrue(words("Set up the release checklist").exists)
        XCTAssertTrue(translate.waitForLabel("显示原文", timeout: 10), "the button did not turn into Show Original once done")
        XCTAssertFalse(app.descendants(matching: .any)["chat.translation.waiting"].exists, "a placeholder stayed after it finished")
        // Translation Only, from the menu beside it: the original's words go, no new request.
        let mode = app.buttons.matching(identifier: "chat.translation.mode").firstMatch
        XCTAssertTrue(mode.waitForExistence(timeout: 5), "no menu beside Translate:\n\(app.debugDescription)")
        mode.tap()
        let only = menuItem("只看译文")
        XCTAssertTrue(only.waitForExistence(timeout: 5), "no Translation Only in the menu:\n\(app.debugDescription)")
        only.tap()
        XCTAssertTrue(words("Set up the release checklist").waitForNonExistence(timeout: 5), "the original stayed in Translation Only")
        XCTAssertTrue(words("设置发布检查清单").exists)
        let after = try await asked()["starts"] ?? 0
        XCTAssertEqual(after, before + 1, "switching asked the hub again")
        // Show Original: the reply as it was.
        translate.tap()
        XCTAssertTrue(words("Set up the release checklist").waitForExistence(timeout: 5))
        XCTAssertFalse(words("设置发布检查清单").exists)
    }

    @MainActor func testStopCancelsTheTranslationOnTheHub() async throws {
        open()
        XCTAssertTrue(translate.waitForExistence(timeout: 10), "no Translate under the reply:\n\(app.debugDescription)")
        let before = try await asked()["cancels"] ?? 0
        translate.tap()
        // Stop at once: the model's first words take a while, the button does not wait for them.
        XCTAssertTrue(translate.waitForLabel("停止翻译", timeout: 2), "the button did not turn into Stop at once: \(translate.label)")
        translate.tap()
        XCTAssertTrue(translate.waitForLabel("翻译", timeout: 5), "Stop did not bring Translate back: \(translate.label)")
        var cancels = try await asked()["cancels"] ?? 0
        for _ in 0..<20 where cancels == before {
            try await Task.sleep(for: .milliseconds(250))
            cancels = try await asked()["cancels"] ?? 0
        }
        XCTAssertEqual(cancels, before + 1, "Stop did not cancel the translation on the hub")
        XCTAssertTrue(words("Set up the release checklist").exists, "the original went away")
    }
}

// MARK: - Select Text (#21598)

extension ReplyTranslationUITests {
    /// Select Text on a reply whose translation shows: the words selected are those that show. Original and
    /// Translation: the original and each block's translation, every line of the text view over them on the lifted
    /// reply's (`-showLiftLines`); Translation Only: the translated words, none of the original's. A double tap on the
    /// translated item picks a word of it, and Copy copies that word (what Copy makes of all of it: `ReplyTranslationTests`).
    @MainActor func testSelectTextSelectsTheWordsThatShow() throws {
        continueAfterFailure = ProcessInfo.processInfo.environment["PERSONA_KEEP_GOING"] == "1"
        for mode in ["bilingual", "translation"] {
            open(["-showReplyTranslation", mode, "-showLiftLines", "YES"], showing: "设置发布检查清单")
            acceptIconAlert(timeout: 3) // the scheme's icon
            XCTAssertTrue(translate.waitForLabel("显示原文", timeout: 20), "\(mode): the translation did not finish: \(translate.label)")
            let page = selectAll(at: "确认分支上", mode)
            let all = page.value as? String ?? ""
            if mode == "bilingual" {
                XCTAssertTrue(all.hasPrefix("Set up the release checklist"), "\(mode): \(all)")
                for shown in ["设置发布检查清单", "先运行 npm run build，然后打开部署指南并按步骤操作。", "确认分支上所有测试都通过。",
                              "小改动只需要一位评审。", "除非构建失败，否则周四发布。"] {
                    XCTAssertTrue(all.contains(shown), "\(mode): \(shown) cannot be selected: \(all)")
                }
            } else {
                XCTAssertTrue(all.hasPrefix("设置发布检查清单"), "\(mode): \(all)")
                XCTAssertTrue(all.contains("确认分支上所有测试都通过。"), "\(mode): \(all)")
                XCTAssertFalse(all.contains("Set up the release checklist") || all.contains("Check that"), "\(mode): the original's words: \(all)")
            }
            linesAreTheReplys(mode)
            // A word of the item's translation, where it shows: its paragraph is the text view's element at its words.
            let item = "确认分支上所有测试都通过。"
            let line = try XCTUnwrap(page.textViews.matching(NSPredicate(format: "label CONTAINS %@", item)).allElementsBoundByIndex.first,
                                     "\(mode): no \(item) in the text view:\n\(page.debugDescription)").frame
            app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: line.maxX - 40, dy: line.midY)).doubleTap()
            XCTAssertTrue(menuItem("拷贝").waitForExistence(timeout: 3), "\(mode): no edit menu after a double tap:\n\(app.debugDescription)")
            sleep(1)
            shot("word-\(mode)")
            menuItem("拷贝").tap()
            XCTAssertTrue(page.waitForNonExistence(timeout: 3), "\(mode): 拷贝 did not put the reply back")
            let word = pasted()
            XCTAssertTrue(!word.isEmpty && item.contains(word), "\(mode): the double tap picked \(word), not a word of \(item)")
        }
    }

    /// Long-presses the reply on the words starting with `words` (in the part of them on screen, clear of the bars: a
    /// press under the top bar goes to its Back), then Select Text: all of the reply selected where it is.
    @MainActor private func selectAll(at words: String, _ mode: String) -> XCUIElement {
        let text = self.words(words)
        XCTAssertTrue(text.waitForExistence(timeout: 10), "\(mode): no \(words):\n\(app.debugDescription)")
        sleep(2) // the chat settles at its newest
        // Rows of the flipped chat list may report flipped frames: press in the window.
        let window = app.windows.firstMatch.frame
        var f = text.frame
        if !window.contains(CGPoint(x: f.midX, y: f.midY)) { f.origin.y = window.height - f.maxY }
        let shown = f.intersection(window.insetBy(dx: 0, dy: window.height * 0.15))
        let at = shown.isNull ? CGPoint(x: f.midX, y: f.midY) : CGPoint(x: shown.midX, y: shown.midY)
        app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: at.x, dy: at.y)).press(forDuration: 0.8)
        let select = app.buttons["选择文本"]
        XCTAssertTrue(select.waitForExistence(timeout: 3), "\(mode): no 选择文本 in the bar:\n\(app.debugDescription)")
        select.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.85)).tap()
        let page = app.textViews["lift-text"]
        XCTAssertTrue(page.waitForExistence(timeout: 5), "\(mode): 选择文本 did not select in place:\n\(app.debugDescription)")
        XCTAssertTrue(menuItem("拷贝").waitForExistence(timeout: 3), "\(mode): no edit menu over the words")
        sleep(1)
        shot("select-\(mode)")
        return page
    }

    /// The lines of the text view over the words (`-showLiftLines`' select) are the lifted reply's (its lift): as many,
    /// each on its line, holding its glyphs (a space more at a block's end), from its first glyph's left edge to its last
    /// one's right (or its last word's, the space after it hanging; at most the text view's right edge), within half a
    /// point. Read once it holds still.
    @MainActor private func linesAreTheReplys(_ mode: String) {
        let e = app.descendants(matching: .any)["lift-lines"].firstMatch
        guard e.waitForExistence(timeout: 3) else { return XCTFail("no lift-lines (-showLiftLines)") }
        var now = "", last = ""
        for _ in 0..<10 {
            now = e.value as? String ?? ""
            if !now.contains("lift=|"), !now.contains("select=|"), now == last { break }
            last = now
            usleep(500_000)
        }
        var parts: [String: Substring] = [:]
        for p in now.split(separator: "|") {
            if let eq = p.firstIndex(of: "=") { parts[String(p[..<eq])] = p[p.index(after: eq)...] }
        }
        func lines(_ s: Substring?) -> [[Double]] {
            (s ?? "").split(separator: ";").map { $0.split(separator: ",").compactMap { Double($0) } }.filter { $0.count >= 5 }
        }
        let lift = lines(parts["lift"]), select = lines(parts["select"]), edge = Double(parts["edge"] ?? "") ?? 0
        XCTAssertFalse(lift.isEmpty, "\(mode): no lines in the lifted reply: \(now)")
        XCTAssertEqual(lift.count, select.count, "\(mode): the text view has \(select.count) lines over the reply's \(lift.count):\n lift \(lift)\n select \(select)")
        let off = zip(lift, select).enumerated().compactMap { n, pair -> String? in
            let (a, b) = pair, end = edge > 0 ? min(a[3], edge) : a[3]
            let most = [abs(a[1] - b[1]), abs(a[2] - b[2]), min(abs(end - b[3]), abs(end - b[4]))].max()!
            return most <= 0.5 && abs(a[0] - b[0]) <= 1 ? nil : "line \(n + 1): \(a) in the reply, \(b) in the text view"
        }
        XCTAssertTrue(off.isEmpty, "\(mode): the text view's lines are off the reply's:\n" + off.joined(separator: "\n"))
    }

    /// What the app put on the pasteboard, pasted into the box from its edit menu (the runner reading the app's copy
    /// itself is not allowed, as in SelectTextTests). The next launch starts with no draft. A press as the keyboard
    /// comes up now and then shows no menu: pressed once more.
    @MainActor private func pasted() -> String {
        let field = app.descendants(matching: .any)["shell-composer-field"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 5), "no box:\n\(app.debugDescription)")
        field.tap()
        let paste = menuItem("粘贴")
        for _ in 0..<2 where !paste.exists {
            sleep(1)
            field.press(forDuration: 1.0)
            _ = paste.waitForExistence(timeout: 3)
        }
        XCTAssertTrue(paste.exists, "no 粘贴 in the box's edit menu:\n\(app.debugDescription)")
        paste.tap()
        sleep(1)
        return field.value as? String ?? ""
    }

    @MainActor private func shot(_ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = "reply-translation \(name)"
        a.lifetime = .keepAlways
        add(a)
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] else { return }
        let look = XCUIDevice.shared.appearance == .dark ? "dark" : "light"
        let device = UIDevice.current.userInterfaceIdiom == .pad ? "ipad" : "iphone"
        try? app.screenshot().pngRepresentation
            .write(to: URL(fileURLWithPath: dir).appending(path: "reply-translation-\(name)-\(device)-\(look).png"))
    }
}

private extension XCUIElement {
    /// Waits for the element's label to read `label`.
    func waitForLabel(_ label: String, timeout: TimeInterval) -> Bool {
        let wait = XCTNSPredicateExpectation(predicate: NSPredicate(format: "label == %@", label), object: self)
        return XCTWaiter().wait(for: [wait], timeout: timeout) == .completed
    }
}
