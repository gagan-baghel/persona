package persona.core.designsystem

import org.junit.Assert.assertEquals
import org.junit.Test

class SheetSettleTest {
    @Test fun keyboardFramesNeverResettleTheSheet() {
        val settle = SheetSettle()
        assertEquals(true, settle.grew(1600))
        // The keyboard slides in (the sheet's window shrinks frame by frame), then out again to the opened height.
        val frames = (1600 downTo 900 step 50) + (900..1600 step 50)
        assertEquals(emptyList<Int>(), frames.filter(settle::grew))
    }

    @Test fun contentThatLoadsMoreResettlesOncePerNewHeight() {
        val settle = SheetSettle()
        assertEquals(listOf(400, 900), listOf(400, 400, 380, 900, 900, 700, 900).filter(settle::grew))
    }

    @Test fun zeroHeightBeforeFirstLayoutDoesNotSettle() {
        assertEquals(false, SheetSettle().grew(0))
    }
}
