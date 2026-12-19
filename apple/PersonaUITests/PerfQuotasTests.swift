import XCTest

/// Resources → Subscription Quotas with MOCK_USAGE=pool. The quotas suite supplies 300 accounts (#32560).
final class PerfQuotasTests: PerfTestCase {
    @MainActor private func poolAccount() -> XCUIElement {
        app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "pool-claude-")).firstMatch
    }

    @MainActor private func openQuotas() {
        launch(["-tab", "settings", "-dev.openChat", "", "-openMachines", "YES", "-openResourcesSection", "quotas"])
        see(app.navigationBars["资源"], "the Resources page", timeout: 20)
        // The section's identifier covers its children, so wait for the fixture's account names.
        see(poolAccount(), "an account from the MOCK_USAGE=pool fixture", timeout: 20)
        let scroller = see(app.scrollViews.containing(.any, identifier: "resources.section.quotas").firstMatch,
                           "the quota scroller")
        XCTAssertTrue(scroller.isHittable, "the quota scroller must be on screen")
    }

    @MainActor func testQuotasIdle() throws {
        openQuotas()
        // Cover several countdown ticks without accessibility queries in the frame window.
        measureFrames(metrics(), assertMainThreadBudget: true) { sleep(6) }
        see(poolAccount(), "a pool account after idling")
    }

    @MainActor func testQuotasScroll() throws {
        openQuotas()
        measureVerifiedGlide()
        see(app.navigationBars["资源"], "Resources after scrolling")
    }
}
