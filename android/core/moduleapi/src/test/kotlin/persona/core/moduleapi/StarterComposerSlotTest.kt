package persona.core.moduleapi

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.designsystem.icons.PersonaIcons

class StarterComposerSlotTest {
    @Test fun contributionDefaultsAreEmptyAndNonHolding() {
        val contribution = ComposerStarterContribution()
        assertNull(contribution.action)
        assertNull(contribution.banner)
        assertFalse(contribution.holdComposer)
    }

    @Test fun starterActionCarriesFieldsCleanly() {
        var clicked = 0
        val action = ComposerStarterAction(
            id = "starter.action",
            label = "Call",
            icon = PersonaIcons.voiceChannel,
            onClick = { clicked++ },
            testTag = "starter-btn",
            primary = true,
        )
        action.onClick()
        assertEquals("starter.action", action.id)
        assertEquals("Call", action.label)
        assertEquals("starter-btn", action.testTag)
        assertEquals(true, action.primary)
        assertEquals(1, clicked)
    }
}
