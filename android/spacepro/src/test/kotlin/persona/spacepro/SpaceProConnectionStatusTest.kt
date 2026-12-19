package persona.spacepro

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.luminance
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubCompat
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.spacepro.state.SpatialAppController
import persona.spacepro.ui.SpatialConnectionTone
import persona.spacepro.ui.SpatialPalettes
import persona.spacepro.ui.coreOrHubErrorRes
import persona.spacepro.ui.dotColor
import persona.spacepro.ui.labelColor
import persona.spacepro.ui.spatialPresentation

class SpaceProConnectionStatusTest {
    @Test
    fun fiveConnectionStatesMapToDistinctTonesBadgesAndGuidance() {
        val online = ConnectionState.Online.spatialPresentation()
        assertEquals(SpatialConnectionTone.Online, online.tone)
        assertEquals(R.string.spacepro_hub_live_connected, online.badgeRes)
        assertEquals(R.string.spacepro_hub_live_connected, online.statusRes)
        assertNull(online.guidanceRes)
        assertFalse(online.isCompatibilityBlocked)

        val connecting = ConnectionState.Connecting.spatialPresentation()
        assertEquals(SpatialConnectionTone.Connecting, connecting.tone)
        assertEquals(R.string.spacepro_connecting_badge, connecting.badgeRes)
        assertEquals(R.string.spacepro_connecting_badge, connecting.statusRes)
        assertNull(connecting.guidanceRes)
        assertFalse(connecting.isCompatibilityBlocked)

        val offline = ConnectionState.WaitingForNetwork.spatialPresentation()
        assertEquals(SpatialConnectionTone.Offline, offline.tone)
        assertEquals(R.string.spacepro_offline_badge, offline.badgeRes)
        assertEquals(R.string.spacepro_sessions_offline, offline.statusRes)
        assertNull(offline.guidanceRes)
        assertFalse(offline.isCompatibilityBlocked)

        val appTooOld = ConnectionState.AppTooOld.spatialPresentation()
        assertEquals(SpatialConnectionTone.Warning, appTooOld.tone)
        assertEquals(R.string.spacepro_connection_app_too_old, appTooOld.badgeRes)
        assertEquals(R.string.spacepro_connection_app_too_old, appTooOld.statusRes)
        assertEquals(R.string.spacepro_connection_app_too_old_guidance, appTooOld.guidanceRes)
        assertTrue(appTooOld.isCompatibilityBlocked)

        val hubTooOld = ConnectionState.HubTooOld.spatialPresentation()
        assertEquals(SpatialConnectionTone.Warning, hubTooOld.tone)
        assertEquals(R.string.spacepro_connection_hub_too_old, hubTooOld.badgeRes)
        assertEquals(R.string.spacepro_connection_hub_too_old, hubTooOld.statusRes)
        assertEquals(R.string.spacepro_connection_hub_too_old_guidance, hubTooOld.guidanceRes)
        assertTrue(hubTooOld.isCompatibilityBlocked)

        assertNotEquals(appTooOld.badgeRes, offline.badgeRes)
        assertNotEquals(hubTooOld.badgeRes, offline.badgeRes)
        assertNotEquals(appTooOld.statusRes, offline.statusRes)
        assertNotEquals(hubTooOld.statusRes, offline.statusRes)
        assertNotEquals(appTooOld.badgeRes, hubTooOld.badgeRes)
        assertNotEquals(appTooOld.guidanceRes, hubTooOld.guidanceRes)
    }

    @Test
    fun otherNonOnlineStatesKeepExistingOfflinePresentation() {
        val offlineStates = listOf(
            ConnectionState.Updating,
            ConnectionState.WaitingForNetwork,
            ConnectionState.NeedsLocalNetworkPermission,
            ConnectionState.CertificateMismatch,
            ConnectionState.Revoked,
        )
        for (state in offlineStates) {
            val presentation = state.spatialPresentation()
            assertEquals("Expected Offline tone for $state", SpatialConnectionTone.Offline, presentation.tone)
            assertEquals(R.string.spacepro_offline_badge, presentation.badgeRes)
            assertEquals(R.string.spacepro_sessions_offline, presentation.statusRes)
            assertNull(presentation.guidanceRes)
            assertFalse(presentation.isCompatibilityBlocked)
        }
        assertEquals(
            ConnectionState.entries.toSet(),
            (offlineStates + listOf(
                ConnectionState.Online,
                ConnectionState.Connecting,
                ConnectionState.AppTooOld,
                ConnectionState.HubTooOld,
            )).toSet(),
        )
    }

    @Test
    fun warningColorsAreDistinctFromOnlineConnectingAndOfflineInLightAndDarkPalettes() {
        for (palette in listOf(SpatialPalettes.Light, SpatialPalettes.Dark)) {
            val onlineDot = SpatialConnectionTone.Online.dotColor(palette)
            val connectingDot = SpatialConnectionTone.Connecting.dotColor(palette)
            val warningDot = SpatialConnectionTone.Warning.dotColor(palette)
            val offlineDot = SpatialConnectionTone.Offline.dotColor(palette)

            assertEquals(palette.workingDot, warningDot)
            assertNotEquals(warningDot, onlineDot)
            assertNotEquals(warningDot, connectingDot)
            assertNotEquals(warningDot, offlineDot)

            val warningLabel = SpatialConnectionTone.Warning.labelColor(palette)
            assertEquals(palette.cautionText, warningLabel)
            assertNotEquals(warningLabel, SpatialConnectionTone.Online.labelColor(palette))
            assertNotEquals(warningLabel, SpatialConnectionTone.Offline.labelColor(palette))

            val backdrop = if (palette.isDark) Color.Black else Color.White
            val container = palette.cautionContainer.compositeOver(backdrop)
            assertTrue(
                "Expected readable caution text contrast on caution container (isDark=${palette.isDark})",
                contrastRatio(container, warningLabel) >= 4.5f,
            )
        }
    }

    @Test
    fun incompatibleErrorFormattingDistinguishesAppTooOldAndHubTooOldAcrossLocales() {
        val appTooOldErr = HubFailure(
            kind = HubError.Incompatible,
            status = 409,
            code = HubCompat.CodeAppTooOld,
            message = "HTTP 409",
        )
        val hubTooOldErr = HubFailure(
            kind = HubError.Incompatible,
            status = 409,
            code = HubCompat.CodeHubTooOld,
            message = "HTTP 409",
        )
        val genericIncompatible = HubFailure(
            kind = HubError.Incompatible,
            status = 409,
            code = "incompatible",
            message = "HTTP 409",
        )

        for (lang in listOf("en", "zh-Hans", "ja")) {
            assertEquals("hub_err_app_too_old", SpatialAppController.formatUserFacingError(appTooOldErr, lang))
            assertEquals("hub_err_hub_too_old", SpatialAppController.formatUserFacingError(hubTooOldErr, lang))
            assertEquals("hub_err_incompatible", SpatialAppController.formatUserFacingError(genericIncompatible, lang))
        }

        assertEquals(R.string.spacepro_connection_app_too_old_guidance, coreOrHubErrorRes("hub_err_app_too_old"))
        assertEquals(R.string.spacepro_connection_hub_too_old_guidance, coreOrHubErrorRes("hub_err_hub_too_old"))
        assertEquals(R.string.spacepro_err_hub_incompatible, coreOrHubErrorRes("hub_err_incompatible"))
    }

    private fun contrastRatio(a: Color, b: Color): Float {
        val l1 = maxOf(a.luminance(), b.luminance())
        val l2 = minOf(a.luminance(), b.luminance())
        return (l1 + 0.05f) / (l2 + 0.05f)
    }
}
