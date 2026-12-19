import XCTest

/// Verifies orthogonal conversation pins, 2-section sidebar, All Chats Directions filter,
/// consolidated row menu, and the unified 3-state Direction membership sheet (#32533).
/// When `TEST_RUNNER_PERSONA_SHOTS_DIR` is set, also captures Light/Dark review screenshots.
final class OrthogonalPinsUITests: XCTestCase {
    private var app: XCUIApplication!

    override func setUp() {
        continueAfterFailure = false
    }

    @MainActor
    private func launchDemoOrthogonalAndOpenSidebar() {
        app = XCUIApplication()
        app.launchArguments = [
            "-demo.on", "YES",
            "-showSampleOrthogonalPins", "YES",
            "-newAssistant", "YES",
            "-assistant.sidebar.recent.folded", "NO",
            "-assistant.direction.open.b2e4d6f8-0000-4000-8000-000000000004", "NO",
            "-assistant.direction.open.b2e4d6f8-0000-4000-8000-000000000005", "NO",
            "-app.tab", "assistant",
            "-dev.openChat", "",
            "-AppleLanguages", "(zh-Hans)",
            "-AppleLocale", "zh_Hans_CN",
        ]
        app.launchPinned()
        let menu = app.buttons["assistant-sidebar-button"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 15), "sidebar button missing:\n\(app.debugDescription)")
        sleep(1)
        menu.tapCenter()
    }

    @MainActor
    private func conversation(_ prefix: String) -> XCUIElement {
        app.buttons.matching(identifier: "sidebar-conversation")
            .matching(NSPredicate(format: "label BEGINSWITH %@", prefix)).firstMatch
    }

    @MainActor
    private func saveShot(_ name: String) {
        let shot = app.screenshot()
        let attachment = XCTAttachment(screenshot: shot)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS_DIR"], !dir.isEmpty else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let suffix = ProcessInfo.processInfo.environment["PERSONA_SHOTS_SUFFIX"] ?? ""
        try? shot.pngRepresentation.write(
            to: URL(fileURLWithPath: "\(dir)/\(name)\(suffix).png")
        )
    }

    @MainActor
    func testTwoSectionSidebarDirectionsFilterAndUnifiedDirectionSheet() {
        launchDemoOrthogonalAndOpenSidebar()

        // 1. Sidebar opens with 2 sections (Pinned + Recent) and NO standalone Directions heading.
        // Scroll the sidebar list up so Pinned, Recent (including ordinary recent chat), and All Chats are all in view.
        let sidebarList = app.collectionViews["assistant-sidebar"].firstMatch
        XCTAssertTrue(sidebarList.waitForExistence(timeout: 10), "sidebar list missing:\n\(app.debugDescription)")
        sidebarList.swipeUp()

        let pinnedDirection = conversation("整理这个季度的读书笔记") // i18n-ignore
        XCTAssertTrue(pinnedDirection.waitForExistence(timeout: 10), "pinned direction missing:\n\(app.debugDescription)")
        let pinnedOrdinary = conversation("帮我约周五") // i18n-ignore
        XCTAssertTrue(pinnedOrdinary.exists, "pinned ordinary chat missing:\n\(app.debugDescription)")
        let unpinnedDirection = conversation("发布节奏规划") // i18n-ignore
        XCTAssertTrue(unpinnedDirection.exists, "unpinned direction missing in Recent:\n\(app.debugDescription)")
        let recentOrdinary = conversation("周末旅行准备清单") // i18n-ignore
        XCTAssertTrue(recentOrdinary.exists, "ordinary recent chat missing:\n\(app.debugDescription)")

        // Standalone Directions header must NOT exist in orthogonal mode.
        XCTAssertFalse(app.staticTexts["方向"].exists, "legacy standalone Directions header should be hidden in orthogonal mode") // i18n-ignore
        XCTAssertTrue(app.staticTexts["置顶"].exists, "Pinned header should be visible") // i18n-ignore

        // Expand the pinned direction's disclosure chevron to confirm its task tree expands inside Pinned.
        let directionToggles = app.buttons.matching(identifier: "sidebar-direction-toggle")
        XCTAssertGreaterThanOrEqual(directionToggles.count, 2, "both pinned and unpinned directions should expose disclosure chevrons")
        let taskRow = app.buttons["sidebar-direction-task"].firstMatch
        if !taskRow.exists {
            directionToggles.element(boundBy: 0).tap()
        }
        XCTAssertTrue(taskRow.waitForExistence(timeout: 5), "direction task row should expand under Pinned")
        saveShot("orthogonal-sidebar")

        // 2. Consolidated row menu on ordinary pinned chat -> Pin/Unpin + Direction… (no Convert to Pinned / Move To).
        pinnedOrdinary.press(forDuration: 1.2)
        let directionMenuItem = app.buttons.matching(
            NSPredicate(format: "label IN %@ OR identifier == %@", ["方向归属…", "Direction…", "方向設定…"], "conversation-menu-direction")
        ).firstMatch // i18n-ignore
        XCTAssertTrue(directionMenuItem.waitForExistence(timeout: 5), "Direction… menu item missing:\n\(app.debugDescription)")
        let unpinMenuItem = app.buttons.matching(
            NSPredicate(format: "label IN %@ OR identifier == %@", ["取消置顶", "Unpin", "ピン留めを外す"], "conversation-menu-unpin")
        ).firstMatch // i18n-ignore
        XCTAssertTrue(unpinMenuItem.exists, "Unpin menu item should be present on pinned chat")
        XCTAssertFalse(app.buttons["move-to"].exists, "legacy Move To… submenu should be retired in orthogonal mode")
        XCTAssertFalse(app.buttons["移到…"].exists, "legacy Move To… label should be retired in orthogonal mode") // i18n-ignore
        XCTAssertFalse(app.buttons["转为普通置顶…"].exists, "Convert to Pinned should be retired in orthogonal mode") // i18n-ignore

        // Open the unified 3-state Direction membership sheet for an ordinary chat.
        directionMenuItem.tap()
        XCTAssertTrue(app.buttons["direction-mode-standalone"].waitForExistence(timeout: 5), "Standalone chat mode missing")
        XCTAssertTrue(app.buttons["direction-mode-filed"].exists, "File under a direction mode missing")
        XCTAssertTrue(app.buttons["direction-mode-direction"].exists, "Standalone direction mode missing")

        // Select "File under a direction" to inspect the active direction list, then "Standalone direction" for confirmation copy.
        app.buttons["direction-mode-filed"].tap()
        XCTAssertTrue(app.buttons["direction-choice-b2e4d6f8-0000-4000-8000-000000000004"].waitForExistence(timeout: 3))
        saveShot("orthogonal-direction-sheet-filed")

        app.buttons["direction-mode-direction"].tap()
        XCTAssertTrue(app.staticTexts["direction-mode-confirm-detail"].waitForExistence(timeout: 3))
        saveShot("orthogonal-direction-sheet-promote")

        // Close sheet.
        app.navigationBars.buttons.element(boundBy: 0).tap()

        // 3. Open Direction membership sheet for an active direction (shows active status + End Direction inline confirmation).
        XCTAssertTrue(pinnedDirection.waitForExistence(timeout: 5))
        pinnedDirection.press(forDuration: 1.2)
        XCTAssertTrue(unpinMenuItem.waitForExistence(timeout: 5), "pinned direction must support instant Unpin")
        XCTAssertTrue(directionMenuItem.exists, "pinned direction must offer Direction…")
        directionMenuItem.tap()
        let endButton = app.buttons["direction-membership-end-button"].firstMatch
        XCTAssertTrue(endButton.waitForExistence(timeout: 5), "End direction button missing:\n\(app.debugDescription)")
        endButton.tap()
        let endConfirm = app.buttons.matching(
            NSPredicate(format: "label IN %@ OR identifier == %@", ["结束方向", "End Direction", "方向を終了"], "direction-membership-end-confirm")
        ).firstMatch // i18n-ignore
        if !endConfirm.waitForExistence(timeout: 3) {
            app.scrollViews.firstMatch.swipeUp()
        }
        XCTAssertTrue(endConfirm.waitForExistence(timeout: 5), "End direction inline confirm missing:\n\(app.debugDescription)")
        saveShot("orthogonal-direction-sheet-active")
        app.navigationBars.buttons.element(boundBy: 0).tap()

        // 4. Open All Chats and tap the Directions filter chip.
        let allChats = app.buttons["sidebar-all-chats"].firstMatch
        if !allChats.waitForExistence(timeout: 3) {
            sidebarList.swipeUp()
        }
        XCTAssertTrue(allChats.waitForExistence(timeout: 5), "All Chats row missing:\n\(app.debugDescription)")
        allChats.tap()
        let directionsChip = app.buttons["auto-filter-directions"].firstMatch
        XCTAssertTrue(directionsChip.waitForExistence(timeout: 5), "Directions filter chip missing in All Chats:\n\(app.debugDescription)")
        directionsChip.tap()
        sleep(1)
        saveShot("orthogonal-all-chats-directions")
    }
}
