package persona.platform.phonetools.control

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SafePauseSwitchesTest {
    private val ownA = "com.example.persona/persona.platform.phonetools.control.PhoneControlAccessibilityService"
    private val ownB = "com.example.persona/persona.android.capsule.CapsuleKeeperService"
    private val thirdParty = "com.other.app/.HelperService"

    @Test
    fun pauseTurnsOffAllFourInOrderAndRestorePutsThemBackInReverseOrder() {
        val settings = FakeSafePauseSystemSettings(writable = true).apply {
            secureStrings[SafePauseSwitches.ENABLED_ACCESSIBILITY_SERVICES] = "$ownA:$thirdParty"
            secureInts[SafePauseSwitches.ACCESSIBILITY_ENABLED] = 1
            globalInts[SafePauseSwitches.ADB_WIFI_ENABLED] = 1
            globalInts[SafePauseSwitches.ADB_ENABLED] = 1
            globalInts[SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED] = 1
        }
        val switches = SafePauseSwitches(settings) { setOf(ownA, ownB) }

        assertEquals(SafePauseSwitch.entries.toSet(), switches.switchesOn())
        val snapshot = switches.snapshot(tcpAdbPort = 5555)
        val paused = switches.pause(snapshot, SafePauseSwitch.entries.toSet())

        assertEquals(SafePauseSwitch.entries.toSet(), paused.paused)
        assertTrue(switches.switchesOn().isEmpty())
        assertEquals(
            listOf(
                "secure:enabled_accessibility_services=",
                "secure:accessibility_enabled=0",
                "global:adb_wifi_enabled=0",
                "global:adb_enabled=0",
                "global:development_settings_enabled=0",
            ),
            settings.writeLog,
        )

        settings.writeLog.clear()
        val restored = switches.restore(paused)
        assertEquals(SafePauseSwitch.entries.toSet(), restored)
        assertEquals(SafePauseSwitch.entries.toSet(), switches.switchesOn())
        assertEquals(
            listOf(
                "global:development_settings_enabled=1",
                "global:adb_enabled=1",
                "global:adb_wifi_enabled=1",
                "secure:enabled_accessibility_services=$ownA:$thirdParty",
                "secure:accessibility_enabled=1",
            ),
            settings.writeLog,
        )
    }

    @Test
    fun restoreNeverTurnsOnSwitchesThatWereOffBeforePause() {
        val settings = FakeSafePauseSystemSettings(writable = true).apply {
            secureStrings[SafePauseSwitches.ENABLED_ACCESSIBILITY_SERVICES] = ownA
            secureInts[SafePauseSwitches.ACCESSIBILITY_ENABLED] = 1
            globalInts[SafePauseSwitches.ADB_WIFI_ENABLED] = 0
            globalInts[SafePauseSwitches.ADB_ENABLED] = 0
            globalInts[SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED] = 1
        }
        val switches = SafePauseSwitches(settings) { setOf(ownA, ownB) }

        val paused = switches.pause(switches.snapshot(0), SafePauseSwitch.entries.toSet())
        assertEquals(setOf(SafePauseSwitch.Accessibility, SafePauseSwitch.DeveloperOptions), paused.paused)

        val restored = switches.restore(paused)
        assertEquals(setOf(SafePauseSwitch.Accessibility, SafePauseSwitch.DeveloperOptions), restored)
        assertEquals(0, settings.globalInt(SafePauseSwitches.ADB_WIFI_ENABLED))
        assertEquals(0, settings.globalInt(SafePauseSwitches.ADB_ENABLED))
        assertEquals(1, settings.globalInt(SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED))
    }

    @Test
    fun restorePreservesThirdPartyAccessibilityServicesEnabledDuringPause() {
        val settings = FakeSafePauseSystemSettings(writable = true).apply {
            secureStrings[SafePauseSwitches.ENABLED_ACCESSIBILITY_SERVICES] = ownA
            secureInts[SafePauseSwitches.ACCESSIBILITY_ENABLED] = 1
        }
        val switches = SafePauseSwitches(settings) { setOf(ownA, ownB) }
        val paused = switches.pause(switches.snapshot(0), SafePauseSwitch.entries.toSet())

        // User enables a third-party service while paused.
        settings.secureStrings[SafePauseSwitches.ENABLED_ACCESSIBILITY_SERVICES] = thirdParty
        settings.secureInts[SafePauseSwitches.ACCESSIBILITY_ENABLED] = 1

        val _ = switches.restore(paused)
        val finalServices = SafePauseSwitches.services(
            settings.secureString(SafePauseSwitches.ENABLED_ACCESSIBILITY_SERVICES).orEmpty(),
        )
        assertEquals(listOf(ownA, thirdParty), finalServices)
    }

    @Test
    fun restoreWirelessAdbRequiresDeveloperOptionsOn() {
        val settings = FakeSafePauseSystemSettings(writable = true).apply {
            globalInts[SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED] = 0
            globalInts[SafePauseSwitches.ADB_WIFI_ENABLED] = 0
        }
        val switches = SafePauseSwitches(settings) { emptySet() }
        assertFalse(switches.restoreWirelessAdb())

        settings.globalInts[SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED] = 1
        assertTrue(switches.restoreWirelessAdb())
        assertEquals(1, settings.globalInt(SafePauseSwitches.ADB_WIFI_ENABLED))
    }
}
