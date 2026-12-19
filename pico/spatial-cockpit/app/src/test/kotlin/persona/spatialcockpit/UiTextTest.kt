package persona.spatialcockpit

import org.junit.Assert.assertEquals
import org.junit.Test
import persona.spatialcockpit.domain.model.SpatialSlot
import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.UiText
import persona.spatialcockpit.domain.text.render
import persona.spatialcockpit.domain.text.resourceName

class UiTextTest {
    private val lookup: (TextKey, Array<Any>) -> String = { key, args -> "${key.name}(${args.joinToString()})" }

    @Test
    fun rendersNestedTextAndRawValues() {
        val text = UiText.of(TextKey.MSG_NOTE, UiText.of(TextKey.MSG_APPROVED, UiText.of(TextKey.SOURCE_VOICE), "ls", "x"), "ok")
        assertEquals("MSG_NOTE(MSG_APPROVED(SOURCE_VOICE(), ls, x), ok)", text.render(lookup))
        assertEquals("verbatim", UiText.raw("verbatim").render(lookup))
    }

    @Test
    fun resourceNamesArePrefixedAndLowerCase() {
        assertEquals("cockpit_status_running", TextKey.STATUS_RUNNING.resourceName)
    }

    @Test
    fun directionsReadAsAheadLeftOrRight() {
        assertEquals(UiText.of(TextKey.DIRECTION_AHEAD), SpatialSlot.directionOf(0f))
        assertEquals(UiText.of(TextKey.DIRECTION_AHEAD), SpatialSlot.directionOf(-4.9f))
        assertEquals(UiText.of(TextKey.DIRECTION_LEFT, "-26"), SpatialSlot.directionOf(-26f))
        assertEquals(UiText.of(TextKey.DIRECTION_RIGHT, "+52"), SpatialSlot.directionOf(52f))
    }

    @Test
    fun slotPositionsSitOnTheArcInFrontOfThePerson() {
        val ahead = SpatialSlot(0, 0f, 0.2f, 1.4f)
        assertEquals(0f, ahead.xMeters, 1e-5f)
        assertEquals(-1.4f, ahead.zMeters, 1e-5f)
        val right = SpatialSlot(1, 90f, 0.2f, 1.4f)
        assertEquals(1.4f, right.xMeters, 1e-5f)
    }
}
