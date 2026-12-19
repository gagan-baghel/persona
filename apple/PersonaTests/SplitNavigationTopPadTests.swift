import SwiftUI
import Testing
@testable import Persona

/// Stability tests for `SplitNavigation` top safe-area padding under vertical side bars (#12777), Settings search
/// placement under vertical side bars, and `ToastWindowLayout` clearance (#22225).
@MainActor struct SplitNavigationTopPadTests {
    @Test func disabledSideBarsAlwaysProduceZeroTopPadding() {
        var state = SplitTopPadState()
        #expect(state.listPad(sideBars: false, minimum: Theme.Space.l) == 0)
        #expect(state.pagePad(sideBars: false, minimum: Theme.Space.l) == 0)
        let changed = state.updateList(24, transitioning: false, now: 1.0)
        #expect(changed)
        #expect(state.listPad(sideBars: false, minimum: Theme.Space.l) == 0)
        #expect(state.pagePad(sideBars: false, minimum: Theme.Space.l) == 0)
    }

    @Test func subPixelJitterAndNonFiniteValuesAreIgnored() {
        var state = SplitTopPadState()
        for raw: CGFloat in [.nan, .infinity, -4, 0.2, 0.49] {
            let changed = state.updatePage(raw, transitioning: false, now: 1.0)
            #expect(!changed)
        }
        #expect(state.pageSafeTop == 0)

        let first = state.updatePage(24.2, transitioning: false, now: 1.0)
        #expect(first)
        #expect(state.pageSafeTop == 24)
        let jitterUp = state.updatePage(24.4, transitioning: false, now: 1.01)
        let jitterDown = state.updatePage(23.6, transitioning: false, now: 1.02)
        #expect(!jitterUp)
        #expect(!jitterDown)
        #expect(state.pageSafeTop == 24)
    }

    @Test func rapidEchoBounceCannotOscillateBetweenZeroAndSafeAreaTop() {
        var state = SplitTopPadState()
        // Initial padding on bar-free conversation: Theme.Space.l (16 pt).
        #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == Theme.Space.l)

        // First real update to 16 settles pagePad to 0.
        let initial = state.updatePage(16, transitioning: false, now: 1.00)
        #expect(initial)
        #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == 0)

        // Immediate echo back to 0 within LayoutEchoGuard.window is rejected on the first bounce.
        let bounce1 = state.updatePage(0, transitioning: false, now: 1.02)
        let bounce2 = state.updatePage(16, transitioning: false, now: 1.04)
        let bounce3 = state.updatePage(0, transitioning: false, now: 1.06)
        #expect(!bounce1 && !bounce2 && !bounce3)
        #expect(state.pageSafeTop == 16)
        #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == 0)

        // A real return to 0 after the echo window expires is accepted.
        let settled = state.updatePage(0, transitioning: false, now: 2.00)
        #expect(settled)
        #expect(state.pageSafeTop == 0)
        #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == Theme.Space.l)
    }

    @Test func interactiveBackSwipeLatchesTopPadUntilTransitionSettles() {
        var state = SplitTopPadState()
        // Start on a pushed page with a system navigation bar (e.g. Machines / Settings: safeTop = 82, pad = 0).
        let started = state.updatePage(82, transitioning: false, now: 1.0)
        #expect(started)
        #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == 0)

        // During interactive back-swipe parallax, UIKit reports fluctuating safe areas (0, 24, 54, 0).
        // None of them may mutate the settled safe top or padding mid-transition.
        for (i, sample) in [0.0, 24.0, 54.0, 0.0, 16.0, 0.0].enumerated() {
            let changed = state.updatePage(sample, transitioning: true, now: 2.0 + Double(i) * 0.01)
            #expect(!changed)
            #expect(state.pageSafeTop == 82)
            #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == 0)
        }
        #expect(state.pendingPage == 0)

        // Once the transition finishes, flushing applies the settled value cleanly.
        let flushed = state.flushPending(now: 2.6)
        #expect(flushed)
        #expect(state.pageSafeTop == 0)
        #expect(state.pendingPage == nil)
        #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == Theme.Space.l)
    }

    @Test func pagePadStaysZeroAcrossNavigationBarHeightsAndResetsCleanly() {
        var state = SplitTopPadState()
        // Switching between Agent chat (24), Machines (62), Inbox (82) keeps pagePad identically 0.
        let chat = state.updatePage(24, transitioning: false, now: 1.0)
        #expect(chat)
        #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == 0)
        let inbox = state.updatePage(82, transitioning: false, now: 2.0)
        #expect(inbox)
        #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == 0)

        state.reset()
        #expect(state.listSafeTop == 0 && state.pageSafeTop == 0)
        #expect(state.listPad(sideBars: true, minimum: Theme.Space.l) == Theme.Space.l)
        #expect(state.pagePad(sideBars: true, minimum: Theme.Space.l) == Theme.Space.l)
    }

    @Test func settingsSearchUsesAutomaticPlacementUnderVerticalSideBars() {
        // Vertical side bars (iPhone Duo): nil lets PageSearchable use .automatic on iOS 26+/27+.
        #expect(SettingsView.searchPlacement(verticalBars: true) == nil)
        // Horizontal bars (standard iPhone / iPad): explicit .navigationBarDrawer(displayMode: .always).
        #expect(SettingsView.searchPlacement(verticalBars: false) != nil)
    }

    @Test func toastWindowUsesSmallTopPaddingUnderVerticalSideBars() {
        for size in [DynamicTypeSize.large, .xxxLarge] {
            #expect(ToastWindowLayout.topPadding(size: size, verticalBars: true) == Theme.Space.s)
            #expect(ToastWindowLayout.topPadding(size: size, verticalBars: false) == ShellNavigationClearance.needed(at: size))
            #expect(ToastWindowLayout.topPadding(size: size, verticalBars: true) < ToastWindowLayout.topPadding(size: size, verticalBars: false))
        }
    }
}
