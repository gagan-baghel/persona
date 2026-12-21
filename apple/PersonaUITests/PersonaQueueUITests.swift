import XCTest

/// A Persona chat's queued messages (#4475): the user's own messages and the ones relayed from other conversations.
/// The mock (`MOCK_PERSONA_QUEUE=1`, `PERSONA_MOCK_HUB`) has two of the user's messages, one with a photo, and one relayed.
final class PersonaQueueUITests: XCTestCase {
    private var hub: String!
    private struct QueueEdits: Decodable { var edits: [[String: [Int]]] }

    private func queueEdits() throws -> [[String: [Int]]] {
        try JSONDecoder().decode(QueueEdits.self, from: Data(contentsOf: URL(string: hub + "/mock/queue_edits")!)).edits
    }

    /// The sessions the mock got a `…/queue/send-now` for, in order (`GET /mock/send_nows`).
    private func sendNows() throws -> [String] {
        struct Log: Decodable { var send_nows: [String] }
        return try JSONDecoder().decode(Log.self, from: Data(contentsOf: URL(string: hub + "/mock/send_nows")!)).send_nows
    }

    /// The conversations the mock got a `POST …/relays/deliver` for, in order (`GET /mock/relay_delivers`).
    private func relayDelivers() throws -> [String] {
        struct Log: Decodable { var relay_delivers: [String] }
        return try JSONDecoder().decode(Log.self, from: Data(contentsOf: URL(string: hub + "/mock/relay_delivers")!)).relay_delivers
    }

    /// Owner messages sent to `/messages` (`GET /mock/sent`).
    private func sentMessagesCount() throws -> Int {
        let list = try JSONSerialization.jsonObject(with: Data(contentsOf: URL(string: hub + "/mock/sent")!)) as? [Any]
        return list?.count ?? 0
    }

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_PERSONA_QUEUE=1 (PERSONA_MOCK_HUB)")
        }
        self.hub = hub
        resetQueue()
    }

    private func resetQueue(photos: Int = 1) {
        let done = expectation(description: "reset persona queue")
        URLSession.shared.dataTask(with: URL(string: hub + "/mock/reset?photos=\(photos)")!) { _, _, _ in done.fulfill() }.resume()
        wait(for: [done], timeout: 5)
    }

    @MainActor private func launch(_ extra: [String] = []) -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-app.tab", "assistant", "-tab", "assistant",
                               "-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001", "-openChatsFresh", "YES",
                               "-openDraftsFresh", "YES"] + extra
        app.launchPinned()
        return app
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String, appearance: String? = nil) throws {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let appearance = appearance ?? env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown"
        try app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/persona-queue-\(appearance)-\(name).png"))
    }

    /// PERSONA_SHOTS: this step in light and dark through the system's appearance (a `-ui.scheme` launch changes the app
    /// icon, and its notice covers the shot), then back to the run's appearance.
    @MainActor private func shotLightAndDark(_ app: XCUIApplication, _ name: String) throws {
        guard ProcessInfo.processInfo.environment["PERSONA_SHOTS"] != nil else { return }
        let look = XCUIDevice.shared.appearance
        for (each, word) in [(XCUIDevice.Appearance.light, "light"), (.dark, "dark")] {
            XCUIDevice.shared.appearance = each
            sleep(1)
            try shot(app, name, appearance: word)
        }
        XCUIDevice.shared.appearance = look
        sleep(1)
    }

    @MainActor func testPersonaChatShowsTheQueueStrip() throws {
        let app = launch()
        let strip = app.descendants(matching: .any)["queue-strip"].firstMatch
        XCTAssertTrue(strip.waitForExistence(timeout: 20), "no queue strip in the Persona chat:\n\(app.debugDescription)")
        try shot(app, "strip")
    }

    /// The composer-top queue strip shows the concise queued count without naming Claude, and Send Now sends at one tap
    /// (#7169, #16165): its Persona wording, which a confirmation used to show, stays in the button's VoiceOver hint
    /// (`QueueStripHintTests`), never drawn over the chat.
    @MainActor func testPersonaSendNowSendsAtOneTap() throws {
        let app = launch()
        let strip = app.descendants(matching: .any)["queue-strip"].firstMatch
        XCTAssertTrue(strip.waitForExistence(timeout: 20), app.debugDescription)
        let toggle = strip.buttons["queue-strip.toggle"]
        XCTAssertTrue(toggle.exists, "the queue has a separate disclosure control")
        XCTAssertTrue(toggle.label.contains("排队中"), "the queue strip does not show the queued count")
        XCTAssertFalse(toggle.label.contains("Claude"), "the queue names the assistant")
        let sendNow = app.buttons["queue-send-now"]
        XCTAssertTrue(sendNow.waitForExistence(timeout: 5), "no Send Now for the user's own queued messages:\n\(app.debugDescription)")
        for control in [toggle, sendNow] {
            XCTAssertTrue(control.isHittable, "\(control.identifier) must be reachable")
            XCTAssertGreaterThanOrEqual(control.frame.height, 44, "\(control.identifier) must have a full touch target")
            XCTAssertGreaterThanOrEqual(control.frame.width, 44, "\(control.identifier) must have a full touch target")
        }
        XCTAssertFalse(toggle.frame.intersects(sendNow.frame), "disclosing the queue and sending it use separate targets")
        let before = try sendNows().count
        sendNow.tap()
        XCTAssertTrue(sendNow.waitForNonExistence(timeout: 10), "one tap on Send Now did not send:\n\(app.debugDescription)")
        XCTAssertEqual(Array(try sendNows().dropFirst(before)), ["server/b2e4d6f8-0000-4000-8000-000000000001"], "one tap, one send-now")
        let wording = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "不用等到下一步")).firstMatch
        XCTAssertFalse(wording.exists, "a confirmation came up:\n\(app.debugDescription)")
        try shot(app, "sent")
    }

    @MainActor func testRelayedMessagesAreReadOnly() throws {
        let app = launch()
        let strip = app.descendants(matching: .any)["queue-strip"].firstMatch
        XCTAssertTrue(strip.waitForExistence(timeout: 20), app.debugDescription)
        if strip.elementType == .button { strip.tap() } else { strip.buttons.firstMatch.tap() }
        // Messages from other conversations fold into one line (#6394) that says how many, in words: never the catalog
        // key's context (#6703).
        let fold = app.buttons["queue-relayed-summary"]
        XCTAssertTrue(fold.waitForExistence(timeout: 5), "no fold row for the relayed message:\n\(app.debugDescription)")
        XCTAssertEqual(fold.label, "还有 1 条别的对话在排队", "the fold row's words")
        XCTAssertEqual(app.buttons.matching(identifier: "queue-item").count, 2, "the relayed message is folded away")
        try shotLightAndDark(app, "relayed-fold")
        fold.tap()
        let relayed = app.buttons.matching(identifier: "queue-item").element(boundBy: 2)
        XCTAssertTrue(relayed.waitForExistence(timeout: 5), "the fold row did not open:\n\(app.debugDescription)")
        XCTAssertTrue(relayed.label.contains("随下一轮消息送达"), relayed.debugDescription)
        XCTAssertTrue(relayed.label.contains("来自 早报 · 周三"), relayed.debugDescription)
        XCTAssertTrue(relayed.label.contains("会议纪要整理好了"), relayed.debugDescription)
        XCTAssertFalse(relayed.label.contains("不唤醒"), relayed.debugDescription)
        try shotLightAndDark(app, "relayed-open")
        relayed.tap()
        XCTAssertTrue(app.buttons["拷贝"].waitForExistence(timeout: 5), app.debugDescription)
        XCTAssertFalse(app.buttons["撤回编辑"].exists, "a relayed message cannot be taken back")
        XCTAssertFalse(app.buttons["删除"].exists, "a relayed message cannot be deleted")
        XCTAssertFalse(app.buttons["queue-move-up"].exists)
        XCTAssertFalse(app.buttons["queue-move-down"].exists)
        try shot(app, "relayed-menu")
    }

    @MainActor func testTakeBackRestoresWordsAndPhotos() throws {
        let app = launch()
        let strip = app.descendants(matching: .any)["queue-strip"].firstMatch
        XCTAssertTrue(strip.waitForExistence(timeout: 20), app.debugDescription)
        if strip.elementType == .button { strip.tap() } else { strip.buttons.firstMatch.tap() }
        let photoMessage = app.buttons.matching(identifier: "queue-item").element(boundBy: 1)
        XCTAssertTrue(photoMessage.waitForExistence(timeout: 5), app.debugDescription)
        photoMessage.tap()
        let takeBack = app.buttons["撤回编辑"]
        XCTAssertTrue(takeBack.waitForExistence(timeout: 5), app.debugDescription)
        takeBack.tap()

        let field = app.textViews.firstMatch.exists ? app.textViews.firstMatch : app.textFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertFalse((field.value as? String)?.contains("请看图片") == true,
                       "the photo-only stand-in is not restored as the user's words")
        XCTAssertTrue(app.buttons["移除图片 1"].waitForExistence(timeout: 10),
                      "the queued photo returns to the composer too:\n\(app.debugDescription)")
        let edits = try queueEdits()
        XCTAssertEqual(edits.last?["keep"], [0], "only the other own message is re-queued")
        try shot(app, "restored")
    }

    /// A take-back keeps the hub's photos even past the per-message cap (#13040: the hub's `image_limits`, 20 from a hub
    /// that publishes none, as this mock), so 20 restored beside the one picked are one too many: Send is refused and
    /// nothing in the box is lost.
    @MainActor func testOverflowTakeBackCannotBeSentAway() throws {
        let cap = 20
        resetQueue(photos: cap)
        let app = launch(["-showComposerPhoto", "YES"])
        let words = "撤回后保留 \(UUID().uuidString.prefix(8))"
        let field = app.textViews.firstMatch.exists ? app.textViews.firstMatch : app.textFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10), app.debugDescription)
        field.tap()
        field.typeText(words)
        let strip = app.descendants(matching: .any)["queue-strip"].firstMatch
        XCTAssertTrue(strip.waitForExistence(timeout: 20), app.debugDescription)
        if strip.elementType == .button { strip.tap() } else { strip.buttons.firstMatch.tap() }
        let photoMessage = app.buttons.matching(identifier: "queue-item").element(boundBy: 1)
        XCTAssertTrue(photoMessage.waitForExistence(timeout: 5), app.debugDescription)
        photoMessage.tap()
        let takeBack = app.buttons["撤回编辑"]
        XCTAssertTrue(takeBack.waitForExistence(timeout: 5), app.debugDescription)
        takeBack.tap()

        let last = app.buttons["移除图片 \(cap + 1)"]
        XCTAssertTrue(last.waitForExistence(timeout: 10), "one picked plus \(cap) restored photos stay in the composer:\n\(app.debugDescription)")
        let send = app.buttons["发送"]
        XCTAssertTrue(send.waitForExistence(timeout: 5), app.debugDescription)
        send.tap()
        XCTAssertTrue(app.staticTexts["一次最多 \(cap) 张"].waitForExistence(timeout: 5), app.debugDescription)
        XCTAssertTrue(last.exists, "a refused over-limit send must not clear the restored photos:\n\(app.debugDescription)")
        XCTAssertTrue((field.value as? String)?.contains(words) == true,
                      "a refused over-limit send must not clear the words either:\n\(app.debugDescription)")
        try shot(app, "overflow-send")
    }

    @MainActor func testOwnMessagesMoveDeleteAndSendNow() throws {
        let app = launch()
        let strip = app.descendants(matching: .any)["queue-strip"].firstMatch
        XCTAssertTrue(strip.waitForExistence(timeout: 20), app.debugDescription)
        if strip.elementType == .button { strip.tap() } else { strip.buttons.firstMatch.tap() }
        let items = app.buttons.matching(identifier: "queue-item")
        XCTAssertTrue(items.element(boundBy: 0).waitForExistence(timeout: 5), app.debugDescription)
        items.element(boundBy: 0).tap()
        let down = app.buttons["queue-move-down"]
        XCTAssertTrue(down.waitForExistence(timeout: 5), app.debugDescription)
        down.tap()
        XCTAssertTrue(items.element(boundBy: 1).label.contains("下周三"), "the first own message moved down")

        var edits = try queueEdits()
        XCTAssertEqual(edits.last?["keep"], [1, 0], "the move re-queues only the user's own messages")

        items.element(boundBy: 0).tap()
        let delete = app.buttons["删除"]
        XCTAssertTrue(delete.waitForExistence(timeout: 5), app.debugDescription)
        delete.tap()
        XCTAssertTrue(items.element(boundBy: 0).label.contains("下周三"), "the other own message remains")
        edits = try queueEdits()
        XCTAssertEqual(edits.last?["keep"], [1], "delete leaves the other own message in place")

        let sendNow = app.buttons["queue-send-now"]
        XCTAssertTrue(sendNow.waitForExistence(timeout: 5), app.debugDescription)
        sendNow.tap() // at one tap (#7169)
        XCTAssertTrue(sendNow.waitForNonExistence(timeout: 10), "one tap on Send Now did not send:\n\(app.debugDescription)")
        XCTAssertTrue(strip.exists, "the relayed message stays listed")
        let fold = app.buttons["queue-relayed-summary"]
        XCTAssertTrue(fold.waitForExistence(timeout: 5), "the relayed message stays, folded:\n\(app.debugDescription)")
        fold.tap()
        XCTAssertTrue(items.element(boundBy: 0).waitForExistence(timeout: 5), app.debugDescription)
        // The row names its source as the app reads the hub's relay prefix (`QueuedRelay`, #14667).
        XCTAssertTrue(items.element(boundBy: 0).label.contains("来自 早报 · 周三"), "only the relayed message remains")

        let assistant = try JSONSerialization.jsonObject(with: Data(contentsOf: URL(string: hub + "/api/v1/assistant")!)) as? [String: Any]
        let conversations = assistant?["conversations"] as? [[String: Any]]
        let main = conversations?.first { $0["session_id"] as? String == "b2e4d6f8-0000-4000-8000-000000000001" }
        XCTAssertEqual(main?["queued_relayed"] as? Int, 1)
        XCTAssertEqual((main?["queued"] as? [String])?.count, 1)
        XCTAssertTrue((main?["queued"] as? [String])?.first?.contains("来自「早报") == true)
        try shot(app, "relayed-only")
    }

    @MainActor func testPhotoMarkForMessageSentFromThisDevice() throws {
        let app = launch(["-showComposerPhoto", "YES"])
        let words = "本机刚发的照片 \(UUID().uuidString.prefix(8))"
        let field = app.textViews.firstMatch.exists ? app.textViews.firstMatch : app.textFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10), app.debugDescription)
        field.tap()
        field.typeText(words)
        let send = app.buttons["发送"]
        XCTAssertTrue(send.waitForExistence(timeout: 5), app.debugDescription)
        send.tap()

        let strip = app.descendants(matching: .any)["queue-strip"].firstMatch
        XCTAssertTrue(strip.waitForExistence(timeout: 10), app.debugDescription)
        if strip.elementType == .button { strip.tap() } else { strip.buttons.firstMatch.tap() }
        let row = app.buttons.matching(NSPredicate(format: "identifier == %@ AND label CONTAINS %@", "queue-item", words)).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "the new own message joined the queue:\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["1 张图片"].waitForExistence(timeout: 5),
                      "the message sent from here carries a photo mark:\n\(app.debugDescription)")
        try shot(app, "photo-mark")
    }

    @MainActor func testDeliverNowPromotesQuietRelayWithoutManufacturingOwnerMessage() throws {
        let app = launch()
        let strip = app.descendants(matching: .any)["queue-strip"].firstMatch
        XCTAssertTrue(strip.waitForExistence(timeout: 20), app.debugDescription)

        // When own messages are queued alongside a quiet relay, Send Now owns the collapsed header and Deliver now
        // appears beside the relayed summary once expanded.
        let toggle = strip.buttons["queue-strip.toggle"]
        XCTAssertTrue(toggle.waitForExistence(timeout: 5), app.debugDescription)
        toggle.tap()
        let expandedDeliver = app.buttons["queue-deliver-relays"]
        XCTAssertTrue(expandedDeliver.waitForExistence(timeout: 5), "Deliver now must appear beside relayed summary:\n\(app.debugDescription)")
        XCTAssertGreaterThanOrEqual(expandedDeliver.frame.height, 44)
        XCTAssertGreaterThanOrEqual(expandedDeliver.frame.width, 44)

        // Collapse and send own messages so only the quiet relay remains; Deliver now moves into the strip header.
        toggle.tap()
        let sendNow = app.buttons["queue-send-now"]
        XCTAssertTrue(sendNow.waitForExistence(timeout: 5), app.debugDescription)
        sendNow.tap()
        XCTAssertTrue(sendNow.waitForNonExistence(timeout: 10), app.debugDescription)

        let deliver = app.buttons["queue-deliver-relays"]
        XCTAssertTrue(deliver.waitForExistence(timeout: 10), "Deliver now must appear in the header for quiet relays:\n\(app.debugDescription)")
        XCTAssertTrue(deliver.isHittable)
        XCTAssertGreaterThanOrEqual(deliver.frame.height, 44)
        XCTAssertGreaterThanOrEqual(deliver.frame.width, 44)
        XCTAssertFalse(toggle.frame.intersects(deliver.frame), "toggle and Deliver now must not intersect")
        try shotLightAndDark(app, "deliver-now")

        let sentBefore = try sentMessagesCount()
        let deliversBefore = try relayDelivers().count
        deliver.tap()
        XCTAssertTrue(deliver.waitForNonExistence(timeout: 10), "quiet relay should clear after hub projection:\n\(app.debugDescription)")
        XCTAssertEqual(Array(try relayDelivers().dropFirst(deliversBefore)), ["b2e4d6f8-0000-4000-8000-000000000001"])
        XCTAssertEqual(try sentMessagesCount(), sentBefore, "Deliver now must not manufacture an owner message")
    }

    @MainActor func testDeliverNowFitsAtXXXLargeDynamicType() throws {
        let app = launch(["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"])
        let strip = app.descendants(matching: .any)["queue-strip"].firstMatch
        XCTAssertTrue(strip.waitForExistence(timeout: 20), app.debugDescription)
        let sendNow = app.buttons["queue-send-now"]
        XCTAssertTrue(sendNow.waitForExistence(timeout: 5), app.debugDescription)
        sendNow.tap()
        XCTAssertTrue(sendNow.waitForNonExistence(timeout: 10), app.debugDescription)

        let toggle = strip.buttons["queue-strip.toggle"]
        let deliver = app.buttons["queue-deliver-relays"]
        XCTAssertTrue(deliver.waitForExistence(timeout: 10), "Deliver now must appear at xxxLarge:\n\(app.debugDescription)")
        XCTAssertTrue(deliver.isHittable)
        XCTAssertGreaterThanOrEqual(deliver.frame.height, 44)
        XCTAssertGreaterThanOrEqual(deliver.frame.width, 44)
        XCTAssertLessThanOrEqual(deliver.frame.maxX, app.frame.maxX + 1, "Deliver now must not clip horizontally at xxxLarge")
        XCTAssertFalse(toggle.frame.intersects(deliver.frame), "toggle and Deliver now must not overlap at xxxLarge")
        try shot(app, "deliver-now-xxxlarge", appearance: "light")
    }
}
