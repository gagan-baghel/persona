package persona.platform.phonetools.control

import org.junit.Assert.assertEquals
import org.junit.Test

class WirelessAdbDisablerTest {
    @Test
    fun alreadyOffReturnsImmediatelyWithoutWriting() {
        var writes = 0
        val disabler = WirelessAdbDisabler(
            readAdbWifiEnabled = { 0 },
            hasWriteSecureSettings = { true },
            writeAdbWifiDisabled = {
                writes += 1
                true
            },
        )
        assertEquals(WirelessAdbPauseOutcome.AlreadyOff, disabler.disableIfEnabled())
        assertEquals(0, writes)
    }

    @Test
    fun disablesViaSecureSettingsAndVerifiesReadback() {
        var adbWifi = 1
        val disabler = WirelessAdbDisabler(
            readAdbWifiEnabled = { adbWifi },
            hasWriteSecureSettings = { true },
            writeAdbWifiDisabled = {
                adbWifi = 0
                true
            },
        )
        assertEquals(WirelessAdbPauseOutcome.DisabledViaSecureSettings, disabler.disableIfEnabled())
        assertEquals(0, adbWifi)
    }

    @Test
    fun degradesToManualRequiredWhenPermissionMissingOrWriteRefused() {
        val noPerm = WirelessAdbDisabler(
            readAdbWifiEnabled = { 1 },
            hasWriteSecureSettings = { false },
            writeAdbWifiDisabled = { error("must not write without permission") },
        )
        assertEquals(WirelessAdbPauseOutcome.ManualRequired, noPerm.disableIfEnabled())

        val refused = WirelessAdbDisabler(
            readAdbWifiEnabled = { 1 },
            hasWriteSecureSettings = { true },
            writeAdbWifiDisabled = { true }, // system ignores write, readback stays 1
        )
        assertEquals(WirelessAdbPauseOutcome.ManualRequired, refused.disableIfEnabled())
    }
}
