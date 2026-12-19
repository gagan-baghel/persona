package persona.android.platform

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.HubCompat

class PlatformRootTest {
    @Test
    fun appUpdateHostStaysEnabledDuringOnboardingWhenAppIsTooOld() {
        assertTrue(
            appUpdateHostEnabled(
                hasHub = true,
                isDemo = false,
                checklist = true,
                openTest = false,
                compat = HubCompat.AppTooOld,
            ),
        )
        assertFalse(
            appUpdateHostEnabled(
                hasHub = true,
                isDemo = false,
                checklist = true,
                openTest = false,
                compat = HubCompat.Ok,
            ),
        )
        assertFalse(
            appUpdateHostEnabled(
                hasHub = true,
                isDemo = false,
                checklist = true,
                openTest = false,
                compat = HubCompat.HubTooOld,
            ),
        )
    }

    @Test
    fun appUpdateHostRespectsHubDemoAndLockTestGates() {
        assertTrue(
            appUpdateHostEnabled(
                hasHub = true,
                isDemo = false,
                checklist = false,
                openTest = false,
                compat = HubCompat.Ok,
            ),
        )
        assertFalse(
            appUpdateHostEnabled(
                hasHub = false,
                isDemo = false,
                checklist = false,
                openTest = false,
                compat = HubCompat.AppTooOld,
            ),
        )
        assertFalse(
            appUpdateHostEnabled(
                hasHub = true,
                isDemo = true,
                checklist = false,
                openTest = false,
                compat = HubCompat.AppTooOld,
            ),
        )
        assertFalse(
            appUpdateHostEnabled(
                hasHub = true,
                isDemo = false,
                checklist = false,
                openTest = true,
                compat = HubCompat.AppTooOld,
            ),
        )
    }
}
