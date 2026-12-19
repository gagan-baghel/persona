package persona.feature.settings

import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.HubConnector
import persona.core.contracts.api.HubExtension

/** Extension-hosted connectors grouped by `extension_id`, and the exact phone settings link (#24954). */
class ExtensionHostedConnectorAndPhoneLinkTest {
    private val json = Json { ignoreUnknownKeys = true }

    @Test
    fun connectorDecodesItsHostingExtension() {
        val hosted = json.decodeFromString<HubConnector>(
            """{"id":"examplephone","name":"Example Phone","status":"connected","extension_id":"example-phone"}""",
        )
        assertEquals("example-phone", hosted.extensionId)
        // Built-in connectors and older hubs omit it.
        assertNull(json.decodeFromString<HubConnector>("""{"id":"github","name":"GitHub"}""").extensionId)
    }

    @Test
    fun extensionIdGroupsAConnectorWhoseIdDiffers() {
        val extension = HubExtension(id = "example-phone", name = "Example Phone")
        val hosted = HubConnector(id = "examplephone", name = "Example Phone", extensionId = "example-phone")
        assertTrue(connectorMatchesExtension(hosted, extension))
        // Surrounding blanks from the hub are not part of the id.
        assertTrue(connectorMatchesExtension(hosted.copy(extensionId = " example-phone "), extension))
        // Named for another extension: not this one's, even with the same id.
        val other = HubConnector(id = "example-phone", name = "Other", extensionId = "another-extension")
        assertFalse(connectorMatchesExtension(other, extension))
    }

    @Test
    fun withoutExtensionIdMatchingFallsBackToIdAndContributions() {
        val extension = HubExtension(id = "example-phone", contributes = mapOf("connectors" to listOf("examplephone")))
        assertTrue(connectorMatchesExtension(HubConnector(id = "example-phone", name = "Same id"), extension))
        assertTrue(connectorMatchesExtension(HubConnector(id = "examplephone", name = "Contributed"), extension))
        assertTrue(connectorMatchesExtension(HubConnector(id = "examplephone", name = "Blank", extensionId = " "), extension))
        assertFalse(connectorMatchesExtension(HubConnector(id = "unrelated", name = "Unrelated"), extension))
    }

    @Test
    fun onlyTheExactPhoneSettingsLinkIsAccepted() {
        assertTrue(ExtensionViewText.isPhoneSettings("persona://settings/connectors/phone"))
        assertTrue(ExtensionViewText.opens("example-phone", "persona://settings/connectors/phone"))
        listOf(
            "persona://settings/connectors/phone/",
            "persona://settings/connectors/phone?x=1",
            "persona://settings/connectors/phone#top",
            "persona://settings/connectors/phone/extra",
            "PERSONA://settings/connectors/phone",
            "persona://settings/connectors/Phone",
            "persona://settings/connectors",
            null,
        ).forEach { url ->
            assertFalse("$url", ExtensionViewText.isPhoneSettings(url))
            assertFalse("$url", ExtensionViewText.opens("example-phone", url))
        }
    }
}
