package persona.feature.settings

import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.AgentShareFailure
import persona.core.contracts.api.SharingSite
import persona.core.contracts.api.SharingSiteApi
import persona.core.designsystem.UiText

internal class FakeSharingSiteApi(
    var hubUrl: String? = null,
    var current: SharingSite = SharingSite(
        origin = "https://persona.example.com",
        defaultOrigin = "https://persona.example.com",
        source = SharingSite.SOURCE_DEFAULT,
        ready = true,
        http = false,
        privateNetwork = false,
        canEdit = true,
    ),
) : SharingSiteApi {
    var loadError: Exception? = null
    var saveError: Exception? = null
    val savedOrigins = mutableListOf<String>()

    override val connectedHubUrl: String? get() = hubUrl

    override suspend fun site(): SharingSite {
        loadError?.let { throw it }
        return current
    }

    override suspend fun setSite(origin: String): SharingSite {
        savedOrigins += origin
        saveError?.let { throw it }
        current = if (origin.isEmpty()) {
            val def = current.defaultOrigin
            SharingSite(
                origin = def,
                defaultOrigin = def,
                source = if (def.isNotEmpty()) SharingSite.SOURCE_DEFAULT else "",
                ready = def.isNotEmpty(),
                http = def.startsWith("http://"),
                privateNetwork = def.isEmpty(),
                canEdit = true,
            )
        } else {
            SharingSite(
                origin = origin,
                defaultOrigin = current.defaultOrigin,
                source = SharingSite.SOURCE_SETTINGS,
                ready = true,
                http = origin.startsWith("http://"),
                privateNetwork = false,
                canEdit = true,
            )
        }
        return current
    }
}

class SharingSiteSettingsTest {
    @Test fun defaultHubAddressAllowsOptionalCustomOverrideAndOneClickRevertToHubAddress() = runTest {
        val api = FakeSharingSiteApi(hubUrl = "https://persona.example.com")
        val model = SharingSiteSettingsModel(api)
        model.load()

        assertEquals("https://persona.example.com", model.state.value.site?.origin)
        assertEquals(SharingSite.SOURCE_DEFAULT, model.state.value.site?.source)
        assertEquals("", model.state.value.draftOrigin)
        assertFalse(model.state.value.isCustomOrigin)
        assertFalse(model.state.value.canSaveDraft)
        assertEquals(SharingSiteSaveDisabledReason.EmptyOptional, model.state.value.saveDisabledReason)
        assertFalse(model.state.value.canRevertToHubAddress)

        // Save an optional separate sharing domain.
        model.updateDraft("https://share.example.com")
        assertTrue(model.state.value.canSaveDraft)
        assertNull(model.state.value.saveDisabledReason)
        model.saveDraft()

        assertEquals(listOf("https://share.example.com"), api.savedOrigins)
        assertEquals(SharingSite.SOURCE_SETTINGS, model.state.value.site?.source)
        assertTrue(model.state.value.isCustomOrigin)
        assertEquals(SharingSiteSavedNotice.Saved, model.state.value.savedNotice)
        assertFalse(model.state.value.canSaveDraft)
        assertEquals(SharingSiteSaveDisabledReason.Unchanged, model.state.value.saveDisabledReason)
        assertTrue(model.state.value.canRevertToHubAddress)

        // One-click "Use hub address" sends PUT {"origin": ""} and restores default.
        model.useHubAddress()
        assertEquals(listOf("https://share.example.com", ""), api.savedOrigins)
        assertEquals(SharingSite.SOURCE_DEFAULT, model.state.value.site?.source)
        assertEquals("https://persona.example.com", model.state.value.site?.origin)
        assertEquals("", model.state.value.draftOrigin)
        assertEquals(SharingSiteSavedNotice.RestoredDefault, model.state.value.savedNotice)
        assertFalse(model.state.value.isCustomOrigin)
    }

    @Test fun privateNetworkHubSuggestsPublicConnectedUrlAndMapsPrivateAddressError() = runTest {
        val api = FakeSharingSiteApi(
            hubUrl = "https://proxy.example.com:8443/app",
            current = SharingSite(
                origin = "",
                defaultOrigin = "",
                source = "",
                ready = false,
                http = false,
                privateNetwork = true,
                canEdit = true,
            ),
        )
        val model = SharingSiteSettingsModel(api)
        model.load()

        assertEquals("https://proxy.example.com:8443", model.state.value.suggestedPublicOrigin)
        assertEquals(SharingSiteSaveDisabledReason.EmptyPrivate, model.state.value.saveDisabledReason)

        // Private IP rejected with site_private_address.
        val lanHost = listOf(10, 0, 0, 2).joinToString(".")
        api.saveError = AgentShareFailure("site_private_address", 400)
        model.updateDraft("http://$lanHost")
        model.saveDraft()
        assertEquals("site_private_address", model.state.value.errorCode)
        assertEquals(UiText.Res(R.string.settings_sharing_site_private_address), sharingSiteErrorText("site_private_address"))
        assertEquals(UiText.Res(R.string.settings_sharing_site_same_as_app), sharingSiteErrorText("site_same_as_app"))

        // One-click "Use this address" succeeds.
        api.saveError = null
        model.useSuggestedOrigin()
        assertEquals("https://proxy.example.com:8443", api.savedOrigins.last())
        assertTrue(model.state.value.site!!.ready)
        assertEquals(SharingSiteSavedNotice.Saved, model.state.value.savedNotice)
    }

    @Test fun privateLanUrlIsNotSuggestedAndOlderHubReportsOlderHubState() = runTest {
        val lanHost = listOf(192, 168, 1, 5).joinToString(".")
        val api = FakeSharingSiteApi(
            hubUrl = "http://$lanHost:8080",
            current = SharingSite(origin = "", ready = false, privateNetwork = true, canEdit = true),
        )
        val model = SharingSiteSettingsModel(api)
        model.load()
        assertNull(model.state.value.suggestedPublicOrigin)

        api.loadError = AgentShareFailure("route_not_found", 404)
        model.load()
        assertTrue(model.state.value.olderHub)
        assertNull(model.state.value.site)
    }
}
