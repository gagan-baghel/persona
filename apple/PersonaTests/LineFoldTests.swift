import CoreGraphics
import Testing
@testable import Persona

/// First-frame height capping for `LineFold` (`LineFoldLayout`): overflowing folded messages cap to `cut` immediately
/// on layout pass 1 so `LazyVStack` recycling never flashes full height before collapsing, while short messages stay
/// at their exact natural height.
struct LineFoldTests {
    @Test func shortContentWithinCutPlusSlackKeepsNaturalHeight() {
        #expect(LineFoldLayout.height(natural: 22, cut: 66, open: false) == 22)
        #expect(LineFoldLayout.height(natural: 66, cut: 66, open: false) == 66)
        #expect(LineFoldLayout.height(natural: 67, cut: 66, open: false) == 67)
    }

    @Test func overflowingFoldedContentCapsToCutImmediately() {
        #expect(LineFoldLayout.height(natural: 67.5, cut: 66, open: false) == 66)
        #expect(LineFoldLayout.height(natural: 1400, cut: 66, open: false) == 66)
    }

    @Test func openOrUnboundedCutUsesFullNaturalHeight() {
        #expect(LineFoldLayout.height(natural: 1400, cut: 66, open: true) == 1400)
        #expect(LineFoldLayout.height(natural: 1400, cut: 0, open: false) == 1400)
        #expect(LineFoldLayout.height(natural: 1400, cut: -10, open: false) == 1400)
    }
}
