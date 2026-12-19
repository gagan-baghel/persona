package persona.core.contracts

import persona.core.contracts.api.*
import persona.core.contracts.generated.HubUpgradeEpoch
import persona.core.contracts.generated.HubUpgradeRisk
import persona.core.contracts.generated.HubUpgradeStatus
import org.junit.Assert.*
import org.junit.Test

class HubNoticeTest {
    @Test
    fun compatResolvesCorrectly() {
        // Not connected without any hello/protocol facts: Ok (nothing to say)
        assertEquals(HubCompat.Ok, HubCompat.of(protocolVersion = null, minAppBuild = null, appBuild = 10, connected = false))

        // Connected and meets constraints: Ok
        assertEquals(HubCompat.Ok, HubCompat.of(protocolVersion = 1, minAppBuild = 0, appBuild = 10, connected = true))
        assertEquals(HubCompat.Ok, HubCompat.of(protocolVersion = 2, minAppBuild = 10, appBuild = 10, connected = true))
        assertEquals(HubCompat.Ok, HubCompat.of(protocolVersion = 1, minAppBuild = 0, appBuild = 10, connected = true, minClientProtocol = 1))
        assertEquals(HubCompat.Ok, HubCompat.of(protocolVersion = 1, minAppBuild = 0, appBuild = 10, connected = true, minClientProtocol = 2))

        // App too old takes precedence (both min_client_protocol and min_app_build), including after disconnect
        assertEquals(HubCompat.AppTooOld, HubCompat.of(protocolVersion = 0, minAppBuild = 20, appBuild = 10))
        assertEquals(HubCompat.AppTooOld, HubCompat.of(protocolVersion = 1, minAppBuild = 100, appBuild = 99))
        assertEquals(HubCompat.AppTooOld, HubCompat.of(protocolVersion = 1, minAppBuild = 0, appBuild = 10, connected = false, minClientProtocol = 3))
        assertEquals(HubCompat.AppTooOld, HubCompat.of(protocolVersion = 1, minAppBuild = 200, appBuild = 150, connected = false))

        // Hub too old when protocol is less than MinHubProtocol (1) or absent on a legacy connected hub
        assertEquals(HubCompat.HubTooOld, HubCompat.of(protocolVersion = 0, minAppBuild = 0, appBuild = 10))
        assertEquals(HubCompat.HubTooOld, HubCompat.of(protocolVersion = 0, minAppBuild = 0, appBuild = 10, connected = false))
        assertEquals(HubCompat.HubTooOld, HubCompat.of(protocolVersion = null, minAppBuild = 0, appBuild = 10, connected = true))

        // Admission error code mapping
        assertEquals(HubCompat.AppTooOld, HubCompat.fromErrorCode("app_too_old"))
        assertEquals(HubCompat.HubTooOld, HubCompat.fromErrorCode("hub_too_old"))
        assertNull(HubCompat.fromErrorCode("other"))
    }

    // A hub's hello decides; before any hello (it went by before the page was there) nothing is said (#2157).
    @Test
    fun compatFromTheHello() {
        assertEquals(HubCompat.Ok, HubCompat.of(hello = null, appBuild = 10, connected = true))
        assertEquals(HubCompat.Ok, HubCompat.of(Hello(protocol = 1, minClientProtocol = 0, minAppBuild = 0), appBuild = 10))
        assertEquals(HubCompat.HubTooOld, HubCompat.of(Hello(protocol = null), appBuild = 10))
        assertEquals(HubCompat.AppTooOld, HubCompat.of(Hello(protocol = 1, minAppBuild = 20), appBuild = 10))
        assertEquals(HubCompat.AppTooOld, HubCompat.of(Hello(protocol = 1, minClientProtocol = 3, minAppBuild = 0), appBuild = 10, connected = false))
    }

    @Test
    fun autoPausedNoticeAppearsWhenClientCompatWarningHoldsAutoUpdate() {
        val newer = HubRelease(version = "2.0.0", build = 200, newer = true)
        val paused = HubUpdateStatus(
            version = "1.0.0",
            build = 100,
            channel = "release",
            canUpdate = true,
            auto = true,
            state = "available",
            latest = newer,
            upgrade = HubUpgradeStatus(
                epoch = HubUpgradeEpoch("11111111111111111111111111111111"),
                revision = 1,
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
            ),
        )
        assertTrue(paused.isClientCompatWarning)
        assertTrue(paused.isAutoPausedForClientCompat)
        assertFalse(paused.isHardBlocked)
        val notice = HubNotice.of(paused)
        assertEquals(HubNotice.AutoPaused("2.0.0", 200), notice)
        assertEquals("autoPaused:200", notice?.dismissKey)
        assertNull(HubNotice.of(paused, dismissed = setOf("autoPaused:200")))
        assertFalse(HubNotice.text(HubNotice.AppTooOld).english().contains("TestFlight"))
    }

    @Test
    fun priorityAndCandidateOrder() {
        val base = HubUpdateStatus(version = "1.0.0", build = 100, canUpdate = true)
        val newer = HubRelease(version = "1.1.0", build = 110, newer = true)

        // 1. App too old: only AppTooOld is returned, cannot be dismissed
        val appOldCandidates = HubNotice.candidates(base.copy(state = "downloading", latest = newer), HubCompat.AppTooOld)
        assertEquals(listOf(HubNotice.AppTooOld), appOldCandidates)
        assertNull(HubNotice.AppTooOld.dismissKey)

        // 2. Hub too old: first candidate is HubTooOld
        val hubOldCandidates = HubNotice.candidates(base.copy(state = "downloading"), HubCompat.HubTooOld)
        assertEquals(HubNotice.HubTooOld, hubOldCandidates.first())
        assertEquals("hubTooOld", (HubNotice.HubTooOld.dismissKey).zhAny())

        // 3. Updating: stateTitle mapping
        val updating = base.copy(state = "waiting_idle", busy = listOf(HubUpdateBusy(), HubUpdateBusy()))
        val noticeUpdating = HubNotice.of(updating)
        assertEquals("等 2 个在忙的结束", ((noticeUpdating as HubNotice.Updating).what.zh()).zhAny())
        assertNull(noticeUpdating?.dismissKey)

        // 4. Rolled back: needs error and latest.build
        val rolledBack = base.copy(state = "rolled_back", error = "起不来", latest = newer)
        val noticeRolledBack = HubNotice.of(rolledBack)
        assertEquals(HubNotice.RolledBack("起不来", 110), noticeRolledBack)
        assertEquals("rolledBack:110", (noticeRolledBack?.dismissKey).zhAny())

        // 5. AutoOn notice
        val autoNotice = base.copy(autoNotice = true)
        val noticeAuto = HubNotice.of(autoNotice)
        assertEquals(HubNotice.AutoOn, noticeAuto)
        assertNull(noticeAuto?.dismissKey)

        // 6. Available vs Docker NewImage
        val releaseAvailable = base.copy(auto = false, latest = newer)
        val noticeAvailable = HubNotice.of(releaseAvailable)
        assertEquals(HubNotice.Available("1.1.0", 110), noticeAvailable)
        assertEquals("build:110", (noticeAvailable?.dismissKey).zhAny())

        val dockerAvailable = base.copy(channel = "docker", latest = newer)
        val noticeDocker = HubNotice.of(dockerAvailable)
        assertEquals(HubNotice.NewImage("1.1.0"), noticeDocker)
        assertEquals("image:1.1.0", (noticeDocker?.dismissKey).zhAny())
    }

    @Test
    fun dismissalSkipsDismissedAndShowsNextCandidate() {
        val base = HubUpdateStatus(
            version = "1.0.0",
            build = 100,
            canUpdate = true,
            autoNotice = true,
            latest = HubRelease(version = "1.1.0", build = 110, newer = true),
        )

        // Hub is too old, but user dismissed "hubTooOld"
        val notice = HubNotice.of(base, HubCompat.HubTooOld, dismissed = setOf("hubTooOld"))
        // Next candidate in priority is AutoOn!
        assertEquals(HubNotice.AutoOn, notice)

        // Available dismissed by build
        val availableStatus = base.copy(autoNotice = false, auto = false)
        val dismissedNotice = HubNotice.of(availableStatus, HubCompat.Ok, dismissed = setOf("build:110"))
        assertNull(dismissedNotice)
    }

    @Test
    fun hideUpdateNoticeSuppressesRoutineNoticesButPreservesBlockingAndActiveAlerts() {
        val newer = HubRelease(version = "1.1.0", build = 110, newer = true)
        val base = HubUpdateStatus(
            version = "1.0.0",
            build = 100,
            channel = "release",
            canUpdate = true,
            auto = false,
            autoNotice = true,
            hideUpdateNotice = true,
            latest = newer,
        )

        // Routine notices are hidden: AutoOn, Available, NewImage, AutoPaused
        assertNull(HubNotice.of(base))
        assertNull(HubNotice.of(base.copy(autoNotice = false)))
        assertNull(HubNotice.of(base.copy(channel = "docker", autoNotice = false)))
        assertNull(
            HubNotice.of(
                base.copy(
                    auto = true,
                    autoNotice = false,
                    upgrade = HubUpgradeStatus(
                        epoch = HubUpgradeEpoch("11111111111111111111111111111111"),
                        revision = 1,
                        risk = HubUpgradeRisk.ClientCompatWarning,
                        newlyIncompatibleCount = 1,
                    ),
                ),
            ),
        )

        // Blocking compat alerts, active updates, and rollback notices still show
        assertEquals(HubNotice.AppTooOld, HubNotice.of(base, HubCompat.AppTooOld))
        assertEquals(HubNotice.HubTooOld, HubNotice.of(base, HubCompat.HubTooOld))
        assertTrue(HubNotice.of(base.copy(state = "downloading")) is HubNotice.Updating)
        assertEquals(
            HubNotice.RolledBack("failed to boot", 110),
            HubNotice.of(base.copy(state = "rolled_back", error = "failed to boot")),
        )
    }

    @Test
    fun developmentWorkingStatesResolveToLocalizedCoreTextKeys() {
        val base = HubUpdateStatus(version = "1.50.0", build = 50, canUpdate = true)
        val expected = mapOf(
            "resolving" to CoreText.Key.HubChecking,
            "building" to CoreText.Key.HubBuilding,
            "backing_up" to CoreText.Key.HubBackingUp,
            "applying_backup" to CoreText.Key.HubApplyingBackup,
            "installing" to CoreText.Key.HubRestarting,
        )
        for ((state, key) in expected) {
            val notice = HubNotice.of(base.copy(state = state))
            assertEquals(
                "Expected localized CoreText.Key for state=$state",
                HubNotice.Updating(CoreText.of(key)),
                notice,
            )
        }
    }
}
