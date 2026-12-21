package persona.core.contracts

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ChannelDetail
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.IntegrationsScopeUnverifiedException
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.supportsIntegrationsProjection
import persona.core.contracts.api.verifyAndNormalizeIntegrationCatalog
import persona.core.contracts.api.verifyAndNormalizeIntegrationDetail
import persona.core.contracts.generated.IntegrationAvailability
import persona.core.contracts.generated.IntegrationCatalog
import persona.core.contracts.generated.IntegrationCatalogItem
import persona.core.contracts.generated.IntegrationCounts
import persona.core.contracts.generated.IntegrationDetail
import persona.core.contracts.generated.IntegrationFilterCapability
import persona.core.contracts.generated.IntegrationKind
import persona.core.contracts.generated.IntegrationManagerID
import persona.core.contracts.generated.IntegrationOrigin
import persona.core.contracts.generated.IntegrationRef
import persona.core.contracts.generated.IntegrationResourceID
import persona.core.contracts.generated.IntegrationSection
import persona.core.contracts.generated.IntegrationSectionEdit
import persona.core.contracts.generated.IntegrationSectionKind
import persona.core.contracts.generated.IntegrationSource
import persona.core.contracts.generated.IntegrationSourceAvailability
import persona.core.contracts.generated.IntegrationState
import persona.core.contracts.generated.IntegrationSubscriptionAlert
import persona.core.contracts.generated.IntegrationSubscriptionAlertState

class IntegrationsProjectionContractTest {
    @Test
    fun decodesIntegrationsProjectionWireAndPreservesUnknownEnums() {
        val raw = """
            {
              "items": [
                {
                  "ref": {"manager": "work", "kind": "extension", "id": "lark-suite"},
                  "name": "Lark Suite",
                  "origin": "installed_extension",
                  "capabilities": ["channels", "data", "future_cap"],
                  "availability": {"state": "available"},
                  "subscription_alert": {"count": 2, "state": "failing", "label": "Team feed", "message": "Token expired"}
                }
              ],
              "counts": {"all": 1, "channels": 1, "data": 1, "tools": 0},
              "availability": [
                {"source": "channels", "availability": {"state": "available"}},
                {"source": "subscriptions", "availability": {"state": "unavailable", "reason": "read_failed"}}
              ]
            }
        """.trimIndent()

        val decoded = JsonCodec.decodeFromString<IntegrationCatalog>(raw)
        val verified = verifyAndNormalizeIntegrationCatalog(decoded, "work")
        assertEquals(1, verified.counts.all)
        assertEquals(1, verified.counts.channels)
        assertEquals(1, verified.counts.data)
        assertEquals(0, verified.counts.tools)
        val item = verified.items.single()
        assertEquals("work", item.ref.manager.raw)
        assertEquals(IntegrationKind.Extension, item.ref.kind)
        assertEquals(IntegrationOrigin.InstalledExtension, item.origin)
        assertEquals(
            listOf(
                IntegrationFilterCapability.Channels,
                IntegrationFilterCapability.Data,
                IntegrationFilterCapability.Unknown("future_cap"),
            ),
            item.capabilities,
        )
        assertEquals(2, item.subscriptionAlert?.count)
        assertEquals(IntegrationSubscriptionAlertState.Failing, item.subscriptionAlert?.state)
    }

    @Test
    fun rejectsForeignManagerNegativeCountsAndMismatchedDetailTarget() {
        val item = IntegrationCatalogItem(
            ref = IntegrationRef(IntegrationManagerID("assistant"), IntegrationKind.Channel, IntegrationResourceID("feishu")),
            name = "Feishu",
            origin = IntegrationOrigin.StandaloneChannel,
            capabilities = listOf(IntegrationFilterCapability.Channels),
            availability = IntegrationAvailability(IntegrationState.Available),
        )
        val foreignCatalog = IntegrationCatalog(
            items = listOf(item),
            counts = IntegrationCounts(all = 1, channels = 1, data = 0, tools = 0),
            availability = emptyList(),
        )
        assertTrue(
            runCatching { verifyAndNormalizeIntegrationCatalog(foreignCatalog, "work") }.exceptionOrNull()
                is IntegrationsScopeUnverifiedException,
        )

        val negativeCatalog = IntegrationCatalog(
            items = emptyList(),
            counts = IntegrationCounts(all = -1, channels = 0, data = 0, tools = 0),
            availability = emptyList(),
        )
        assertTrue(
            runCatching { verifyAndNormalizeIntegrationCatalog(negativeCatalog, "work") }.exceptionOrNull()
                is IntegrationsScopeUnverifiedException,
        )

        val zeroAlertCatalog = IntegrationCatalog(
            items = listOf(
                item.copy(
                    ref = item.ref.copy(manager = IntegrationManagerID("work")),
                    subscriptionAlert = IntegrationSubscriptionAlert(count = 0, state = IntegrationSubscriptionAlertState.Failing),
                ),
            ),
            counts = IntegrationCounts(all = 1, channels = 1, data = 0, tools = 0),
            availability = listOf(
                IntegrationSourceAvailability(
                    source = IntegrationSource.Channels,
                    ref = IntegrationRef(IntegrationManagerID("work"), IntegrationKind.Channel, IntegrationResourceID("feishu")),
                    availability = IntegrationAvailability(IntegrationState.Available),
                ),
            ),
        )
        assertNull(verifyAndNormalizeIntegrationCatalog(zeroAlertCatalog, "work").items.single().subscriptionAlert)

        val detail = IntegrationDetail(
            item = item.copy(ref = IntegrationRef(IntegrationManagerID("work"), IntegrationKind.Extension, IntegrationResourceID("lark"))),
            sections = listOf(
                IntegrationSection(
                    kind = IntegrationSectionKind.ConversationAndPush,
                    ref = IntegrationRef(IntegrationManagerID("work"), IntegrationKind.Channel, IntegrationResourceID("feishu")),
                    availability = IntegrationAvailability(IntegrationState.Available),
                    edit = IntegrationSectionEdit.Settings,
                ),
            ),
            availability = emptyList(),
        )
        // Resolving legacy channel ref via owning extension section is accepted.
        val resolved = verifyAndNormalizeIntegrationDetail(detail, "work", IntegrationKind.Channel, "feishu")
        assertEquals("lark", resolved.item.ref.id.raw)

        // Unrelated target is rejected.
        assertTrue(
            runCatching { verifyAndNormalizeIntegrationDetail(detail, "work", IntegrationKind.Channel, "wechat") }.exceptionOrNull()
                is IntegrationsScopeUnverifiedException,
        )
    }

    @Test
    fun hubManagerDecodesIntegrationsProjectionV1Flag() {
        val roster = JsonCodec.decodeFromString<ManagerRoster>(
            """
            {
              "default": "assistant",
              "managers": [
                {"id": "assistant", "name": "Home", "online": true, "default": true, "integrations_projection_v1": true},
                {"id": "legacy", "name": "Legacy", "online": true}
              ]
            }
            """.trimIndent(),
        )
        assertTrue(roster.supportsIntegrationsProjection("assistant"))
        assertTrue(roster.manager("assistant").supportsIntegrationsProjection())
        assertFalse(roster.supportsIntegrationsProjection("legacy"))
        assertFalse(roster.manager("legacy").supportsIntegrationsProjection())
        assertFalse((null as HubManager?).supportsIntegrationsProjection())
    }

    @Test
    fun channelAndExtensionDetailsDecodeRevisionAndOmitCleanlyOnLegacyPayloads() {
        val channelWithRev = ChannelDetail.decode(
            JsonCodec.parseToJsonElement(
                """
                {
                  "id": "feishu",
                  "name": "Feishu",
                  "kind": "im",
                  "source": "builtin",
                  "installed": true,
                  "enabled": true,
                  "state": "connected",
                  "revision": "rev-ch-42",
                  "thread_mode": "per_topic",
                  "thread_idle_hours": 12,
                  "target_override": {"mode": "topics"}
                }
                """.trimIndent(),
            ),
        )
        assertEquals("rev-ch-42", channelWithRev.revision)
        assertEquals("per_topic", channelWithRev.channel.threadMode)
        assertEquals(12, channelWithRev.channel.threadIdleHours)
        assertEquals("topics", channelWithRev.targetOverride?.mode)

        val legacyChannel = ChannelDetail.decode(
            JsonCodec.parseToJsonElement("""{"id":"wechat","name":"WeChat","kind":"im","source":"plugin","state":"connected"}"""),
        )
        assertNull(legacyChannel.revision)
        assertNull(legacyChannel.channel.threadMode)
        assertNull(legacyChannel.targetOverride)

        val extWithRev = ExtensionDetail.decode(
            JsonCodec.parseToJsonElement(
                """
                {
                  "id": "demo-ext",
                  "name": "Demo Ext",
                  "kind": "api",
                  "status": "running",
                  "revision": "rev-ext-9",
                  "config": {"host": "api.example.com"}
                }
                """.trimIndent(),
            ),
        )
        assertEquals("rev-ext-9", extWithRev.revision)
        assertEquals(JsonObject(mapOf("host" to JsonPrimitive("api.example.com"))), extWithRev.config)

        val legacyExt = ExtensionDetail.decode(
            JsonCodec.parseToJsonElement("""{"id":"demo-ext","name":"Demo Ext","kind":"api","status":"running"}"""),
        )
        assertNull(legacyExt.revision)
    }
}
