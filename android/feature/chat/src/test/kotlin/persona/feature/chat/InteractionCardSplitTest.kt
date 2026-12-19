package persona.feature.chat

import org.junit.Assert.assertEquals
import org.junit.Test

/** The pure height split behind a pending card's body and pinned action footer (no composition needed). */
class InteractionCardSplitTest {
    @Test fun footerSplitKeepsBodyRoomButNeverStarvesOneTouchRowOrInlineInput() {
        // Roomy card: the footer may take everything except the body's minimum.
        assertEquals(376, InteractionCardSplit.footerMax(maxHeight = 400, minBody = 24, floor = 64))
        // Tight card: the floor (one 48dp row under its divider, or #23179's 150dp for inline input) wins over the body minimum.
        assertEquals(64, InteractionCardSplit.footerMax(maxHeight = 80, minBody = 24, floor = 64))
        assertEquals(150, InteractionCardSplit.footerMax(maxHeight = 180, minBody = 48, floor = 150))
        // Shorter than the floor: the footer may take the whole height, never more.
        assertEquals(120, InteractionCardSplit.footerMax(maxHeight = 120, minBody = 48, floor = 150))
        assertEquals(0, InteractionCardSplit.footerMax(maxHeight = 0, minBody = 48, floor = 150))
        // No floor: plain body minimum.
        assertEquals(52, InteractionCardSplit.footerMax(maxHeight = 100, minBody = 48, floor = 0))
    }

    @Test fun focusedBodyFieldKeepsMostOfTheHeightAndTheFloorYields() {
        // A focused field in the body keeps 60% of a tight card; the footer scrolls in the rest.
        assertEquals(48, InteractionCardSplit.footerMax(maxHeight = 120, minBody = 24, floor = 64, bodyFirst = true))
        // The body minimum still holds when it is larger than the share.
        assertEquals(20, InteractionCardSplit.footerMax(maxHeight = 100, minBody = 80, floor = 64, bodyFirst = true))
        assertEquals(0, InteractionCardSplit.footerMax(maxHeight = 60, minBody = 80, floor = 64, bodyFirst = true))
        assertEquals(0, InteractionCardSplit.footerMax(maxHeight = 0, minBody = 24, floor = 64, bodyFirst = true))
    }

    @Test fun squeezedNonInputFooterLeavesTheBodyAVisibleLine() {
        // Room for the floor and the line: the floor holds (a 70dp form under a raised keyboard).
        assertEquals(52, InteractionCardSplit.footerMax(maxHeight = 70, minBody = 24, floor = 52, minVisibleBody = 16))
        // Too short for both: the body keeps its line and the buttons scroll in what is left.
        assertEquals(8, InteractionCardSplit.footerMax(maxHeight = 24, minBody = 24, floor = 52, minVisibleBody = 16))
        assertEquals(0, InteractionCardSplit.footerMax(maxHeight = 12, minBody = 24, floor = 52, minVisibleBody = 16))
        // Inline input passes no line, so #23179's floor still takes the whole short card.
        assertEquals(98, InteractionCardSplit.footerMax(maxHeight = 98, minBody = 24, floor = 150, minVisibleBody = 0))
    }
}
