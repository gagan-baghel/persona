package persona.core.contracts.api

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.JsonCodec

class ExtensionClientPlatformsContractTest {
    @Test
    fun catalogDecodesClientsWhenPresentEmptyOmittedOrMixedWithUnknowns() {
        val raw = """
            {
              "markets": [],
              "extensions": [
                {"market":"official","id":"web-only","name":"Web Calendar","version":"1.0.0","clients":["web"],"future_flag":true},
                {"market":"official","id":"empty-clients","name":"Empty","version":"1.0.0","clients":[]},
                {"market":"official","id":"undeclared","name":"Classic Notes","version":"1.0.0"},
                {"market":"official","id":"mixed","name":"Mixed","version":"1.0.0","clients":["web","","future-os","android"]}
              ]
            }
        """.trimIndent()

        val catalog = JsonCodec.decodeFromString<ExtensionCatalog>(raw)
        val byId = catalog.extensions.associateBy { it.id }

        assertEquals(listOf("web"), byId.getValue("web-only").clients)
        assertEquals(emptyList<String>(), byId.getValue("empty-clients").clients)
        assertNull(byId.getValue("undeclared").clients)
        assertEquals(listOf("web", "", "future-os", "android"), byId.getValue("mixed").clients)
    }

    @Test
    fun previewManifestDecodesOptionalClientsAndIgnoresUnknownFields() {
        val withClients = """
            {
              "preview_id": "pv-1",
              "manifest": {"id":"example-web","name":"Web Tool","version":"2.0.0","clients":["web","android"],"extra_meta":"ignored"},
              "permissions": [],
              "permissions_digest": "sha256:abc"
            }
        """.trimIndent()
        val preview = JsonCodec.decodeFromString<ExtensionPreview>(withClients)
        assertEquals(listOf("web", "android"), preview.manifest?.clients)

        val withoutClients = """
            {
              "preview_id": "pv-2",
              "manifest": {"id":"example-all","name":"Classic","version":"1.0.0"},
              "permissions": [],
              "permissions_digest": "sha256:def"
            }
        """.trimIndent()
        val legacy = JsonCodec.decodeFromString<ExtensionPreview>(withoutClients)
        assertNull(legacy.manifest?.clients)
    }

    @Test
    fun installedExtensionAndDetailDecodeOptionalClients() {
        val withClients = JsonCodec.decodeFromString<HubExtension>(
            """{"id":"web-ext","name":"Web Ext","kind":"ui","status":"running","clients":["web","ios"]}"""
        )
        assertEquals(listOf("web", "ios"), withClients.clients)

        val legacy = JsonCodec.decodeFromString<HubExtension>(
            """{"id":"classic","name":"Classic","kind":"ui","status":"running"}"""
        )
        assertNull(legacy.clients)

        val detail = ExtensionDetail.decode(
            JsonCodec.parseToJsonElement(
                """{"id":"multi","name":"Multi","kind":"ui","status":"running","clients":["web","mac","ios"],"permissions":[]}"""
            )
        )
        assertEquals(listOf("web", "mac", "ios"), detail.extension.clients)

        val legacyDetail = ExtensionDetail.decode(
            JsonCodec.parseToJsonElement(
                """{"id":"legacy","name":"Legacy","kind":"ui","status":"running","permissions":[]}"""
            )
        )
        assertNull(legacyDetail.extension.clients)
    }

    @Test
    fun unsupportedExceptionDistinguishesGatewaySkipFromUnsupportedClientNotice() {
        val gateway = ExtensionUiUnsupported()
        assertEquals("unsupported", gateway.message)
        assertNull(gateway.clientMessage)

        val client = ExtensionUiUnsupported(
            message = "This extension view isn’t available on this device.",
            clientMessage = "This extension view isn’t available on this device.",
        )
        assertEquals("This extension view isn’t available on this device.", client.clientMessage)
    }
}
