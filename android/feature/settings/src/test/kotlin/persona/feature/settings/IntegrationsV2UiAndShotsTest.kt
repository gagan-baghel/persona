package persona.feature.settings

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isSelectable
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.LarkFeatures
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.api.AppUpdate
import persona.core.contracts.api.AppUpdates
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.BindPrompt
import persona.core.contracts.api.ChannelChange
import persona.core.contracts.api.ChannelDetail
import persona.core.contracts.api.ChannelFeature
import persona.core.contracts.api.ChannelManagement
import persona.core.contracts.api.ChannelSettingsMoved
import persona.core.contracts.api.ChannelTarget
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionField
import persona.core.contracts.api.ExtensionSettingsMoved
import persona.core.contracts.api.HubChannel
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.IntegrationsProjectionApi
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.PairingRequest
import persona.core.contracts.api.PairingService
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.generated.IntegrationAvailability
import persona.core.contracts.generated.IntegrationCatalog
import persona.core.contracts.generated.IntegrationCatalogItem
import persona.core.contracts.generated.IntegrationCounts
import persona.core.contracts.generated.IntegrationDetail
import persona.core.contracts.generated.IntegrationFilterCapability
import persona.core.contracts.generated.IntegrationKind
import persona.core.contracts.generated.IntegrationManagerID
import persona.core.contracts.generated.IntegrationOrigin
import persona.core.contracts.generated.IntegrationReason
import persona.core.contracts.generated.IntegrationRef
import persona.core.contracts.generated.IntegrationResourceID
import persona.core.contracts.generated.IntegrationSource
import persona.core.contracts.generated.IntegrationSourceAvailability
import persona.core.contracts.generated.IntegrationState
import persona.core.contracts.generated.IntegrationSubscriptionAlert
import persona.core.contracts.generated.IntegrationSubscriptionAlertState
import persona.core.contracts.generated.TaskManagerID
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalLarkFeatures
import persona.core.designsystem.LocalMailAccess
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.MailAccess
import persona.core.designsystem.PersonaTheme
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class IntegrationsV2UiAndShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun outDir(): File = File(System.getProperty("persona.shots") ?: "build/integrations-v2-shots").also { it.mkdirs() }

    private fun saveShot(name: String) {
        val bitmap = rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap()
        val file = File(outDir(), "$name.png")
        file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        assertTrue("Screenshot $name must be non-empty", file.length() > 1024)
    }

    private fun assertButtonsFit360dpAndTouchTarget(vararg tags: String) {
        val rects = tags.map { tag ->
            val node = rule.onNodeWithTag(tag)
            node.assertExists()
            val bounds = node.getUnclippedBoundsInRoot()
            val width = bounds.right - bounds.left
            val height = bounds.bottom - bounds.top
            assertTrue("$tag left ${bounds.left} must be >= 0dp", bounds.left >= (-1).dp)
            assertTrue("$tag right ${bounds.right} must fit inside 360dp", bounds.right <= 361.dp)
            assertTrue("$tag width $width must be > 0dp", width > 0.dp)
            assertTrue("$tag height $height must be >= 48dp", height >= 48.dp)
            tag to bounds
        }
        for (i in 0 until rects.size - 1) {
            val (firstTag, first) = rects[i]
            val (secondTag, second) = rects[i + 1]
            assertTrue("$firstTag bottom ${first.bottom} must not overlap $secondTag top ${second.top}", first.bottom <= second.top + 1.dp)
        }
    }

    private fun assertNoTechnicalConflictJargon(node: SemanticsNodeInteraction) {
        val text = node.fetchSemanticsNode().config[SemanticsProperties.Text].joinToString(" ") { it.text }
        assertFalse("Conflict copy must not leak HTTP status 409: $text", text.contains("409"))
        assertFalse("Conflict copy must not leak wire code settings_moved: $text", text.contains("settings_moved", ignoreCase = true))
        assertFalse("Conflict copy must not leak internal revision jargon: $text", text.contains("revision", ignoreCase = true))
    }

    private fun conflictChannelsApi(): ChannelManagement {
        var detail = ChannelDetail(
            HubChannel(
                id = "feishu",
                name = "Feishu Bot",
                kind = "im",
                source = "builtin",
                installed = true,
                enabled = true,
                state = "connected",
                target = ChannelTarget.Main,
                revision = "rev-1",
                features = listOf(
                    ChannelFeature("asks", "Interactive approvals", "Approve requests directly in chat", on = true),
                    ChannelFeature("pushes", "Forward push alerts", "Send alerts to this channel", on = false),
                ),
            ),
        )
        var rejectFirst = true
        return object : ChannelManagement {
            override val available = flowOf(true)
            override suspend fun channels() = listOf(detail.channel)
            override suspend fun channel(id: String) = detail
            override suspend fun update(id: String, change: ChannelChange): ChannelDetail {
                if (rejectFirst) {
                    rejectFirst = false
                    detail = detail.copy(channel = detail.channel.copy(revision = "rev-2"))
                    throw ChannelSettingsMoved("Changed elsewhere")
                }
                detail = detail.copy(
                    channel = detail.channel.copy(
                        enabled = change.enabled ?: detail.channel.enabled,
                        target = change.target ?: detail.channel.target,
                        revision = "rev-3",
                    ),
                )
                return detail
            }
            override suspend fun bind(id: String, step: String?, values: Map<String, String>?) = BindPrompt(done = true)
            override suspend fun unbind(id: String) = detail
            override suspend fun test(id: String) = Unit
        }
    }

    private fun conflictExtensionApi(): ExtensionApiStub {
        var detail = ExtensionDetail(
            extension = HubExtension(
                id = "calendar-sync",
                name = "Calendar Sync",
                kind = "connectors",
                status = "running",
                version = "2.1.0",
                source = "installed",
                enabled = true,
                description = "Keep calendar events synced with your assistant.",
            ),
            form = listOf(
                ExtensionField(name = "endpoint", type = "string", title = "Server address", description = "Calendar API endpoint"),
                ExtensionField(name = "interval", type = "integer", title = "Sync interval (minutes)"),
            ),
            config = JsonObject(
                mapOf(
                    "endpoint" to JsonPrimitive("https://cal.example.com"),
                    "interval" to JsonPrimitive(15),
                ),
            ),
            revision = "ext-rev-1",
        )
        var rejectFirst = true
        return object : ExtensionApiStub() {
            override suspend fun extension(id: String) = detail
            override suspend fun setConfig(id: String, config: JsonObject, expectedRevision: String?): ExtensionDetail {
                if (rejectFirst) {
                    rejectFirst = false
                    detail = detail.copy(revision = "ext-rev-2")
                    throw ExtensionSettingsMoved("Changed elsewhere")
                }
                detail = detail.copy(config = config, revision = "ext-rev-3")
                return detail
            }
        }
    }

    private fun projectionServices(): Pair<SettingsServices, CurrentAssistant> {
        val roster = ManagerRoster(
            defaultId = "assistant",
            managers = listOf(
                HubManager("assistant", "Home", online = true, isDefault = true),
                HubManager("work", "Work Assistant", online = true, capabilitiesCatalogV1 = false, integrationsProjectionV1 = true),
            ),
        )
        val assistant = CurrentAssistant(
            roster = roster,
            choice = AssistantManagerChoice.Choice(manager = "work", defaultId = "assistant"),
        )
        val projApi = object : IntegrationsProjectionApi {
            override suspend fun catalog(manager: TaskManagerID): IntegrationCatalog = IntegrationCatalog(
                items = listOf(
                    IntegrationCatalogItem(
                        ref = IntegrationRef(IntegrationManagerID(manager.raw), IntegrationKind.Channel, IntegrationResourceID("feishu")),
                        name = "Feishu Bot",
                        origin = IntegrationOrigin.StandaloneChannel,
                        capabilities = listOf(IntegrationFilterCapability.Channels),
                        availability = IntegrationAvailability(IntegrationState.Available),
                    ),
                    IntegrationCatalogItem(
                        ref = IntegrationRef(IntegrationManagerID(manager.raw), IntegrationKind.Extension, IntegrationResourceID("calendar-sync")),
                        name = "Calendar Sync",
                        origin = IntegrationOrigin.InstalledExtension,
                        capabilities = listOf(IntegrationFilterCapability.Data),
                        availability = IntegrationAvailability(IntegrationState.Available),
                        subscriptionAlert = IntegrationSubscriptionAlert(
                            count = 2,
                            state = IntegrationSubscriptionAlertState.Failing,
                            label = "Work Calendar",
                            message = "Sign-in expired",
                        ),
                    ),
                    IntegrationCatalogItem(
                        ref = IntegrationRef(IntegrationManagerID(manager.raw), IntegrationKind.Connector, IntegrationResourceID("github")),
                        name = "GitHub",
                        origin = IntegrationOrigin.StandaloneConnector,
                        capabilities = listOf(IntegrationFilterCapability.Data, IntegrationFilterCapability.Tools),
                        availability = IntegrationAvailability(IntegrationState.NeedsSetup, IntegrationReason.NotConfigured),
                    ),
                ),
                counts = IntegrationCounts(all = 3, channels = 1, data = 2, tools = 1),
                availability = listOf(
                    IntegrationSourceAvailability(
                        source = IntegrationSource.Channels,
                        availability = IntegrationAvailability(IntegrationState.Available),
                    ),
                    IntegrationSourceAvailability(
                        source = IntegrationSource.Subscriptions,
                        availability = IntegrationAvailability(IntegrationState.Unavailable, IntegrationReason.ReadFailed),
                    ),
                ),
            )
            override suspend fun detail(manager: TaskManagerID, kind: IntegrationKind, id: String): IntegrationDetail = error("unused")
        }
        val services = SettingsServices(
            pairing = object : PairingService {
                override val isPaired = MutableStateFlow(true)
                override suspend fun pair(request: PairingRequest) = Unit
                override suspend fun unpair() = Unit
            },
            connection = object : HubConnection {
                override val state = MutableStateFlow(ConnectionState.Online)
                override val events = MutableSharedFlow<ServerEvent>()
                override fun reconnect() = Unit
                override fun send(message: JsonObject) = false
            },
            sessions = object : SessionsRepository {
                override val machines = MutableStateFlow(emptyList<Machine>())
                override val sessions = MutableStateFlow(emptyList<Session>())
                override suspend fun refresh() = Unit
            },
            updates = object : AppUpdates { override suspend fun check(): AppUpdate? = null },
            integrationsProjection = projApi,
        )
        return services to assistant
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h840dp-xhdpi")
    fun channelConflictEnLight360dp() {
        val api = conflictChannelsApi()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(
                    Modifier
                        .width(360.dp)
                        .height(820.dp)
                        .background(PersonaTheme.palette.background)
                        .testTag("shot-root"),
                ) {
                    ChannelPage(channels = api, channelId = "feishu", onBack = {})
                }
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Enabled").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("Enabled").performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("channel-conflict-card").fetchSemanticsNodes().isNotEmpty() }

        assertNoTechnicalConflictJargon(rule.onNodeWithTag("channel-conflict-body"))
        assertButtonsFit360dpAndTouchTarget("channel-conflict-apply", "channel-conflict-reload", "channel-conflict-discard")
        saveShot("channel-conflict-en-light")

        // Clicking Apply my changes resolves the conflict against the refreshed revision.
        rule.onNodeWithTag("channel-conflict-apply").performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("channel-conflict-card").fetchSemanticsNodes().isEmpty() }
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h840dp-xhdpi")
    fun channelTargetPickerMarksEffectiveDraftTargetInConflictSheet() {
        val api = conflictChannelsApi()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(
                    Modifier
                        .width(360.dp)
                        .height(820.dp)
                        .background(PersonaTheme.palette.background),
                ) {
                    ChannelPage(channels = api, channelId = "feishu", onBack = {})
                }
            }
        }
        val mainChat = "Main chat"
        val newChat = "New chat (starts with the next message)"

        rule.waitUntil(5_000) { rule.onAllNodesWithText("Send to").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("Send to").performClick()
        rule.waitUntil(5_000) { rule.onAllNodes(isSelectable() and hasText(newChat)).fetchSemanticsNodes().isNotEmpty() }
        rule.onNode(isSelectable() and hasText(mainChat)).assertIsSelected()
        rule.onNode(isSelectable() and hasText(newChat)).assertIsNotSelected()

        // Selecting New chat triggers 409 settings_moved and keeps New chat as the draft target.
        rule.onNode(isSelectable() and hasText(newChat)).performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("channel-conflict-card").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText(newChat).assertExists()

        // Reopening the target picker while in conflict MUST check the draft target (New chat),
        // not the stale server target (Main chat).
        rule.onNodeWithText("Send to").performClick()
        rule.waitUntil(5_000) { rule.onAllNodes(isSelectable() and hasText(newChat)).fetchSemanticsNodes().isNotEmpty() }
        rule.onNode(isSelectable() and hasText(newChat)).assertIsSelected()
        rule.onNode(isSelectable() and hasText(mainChat)).assertIsNotSelected()
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h840dp-xhdpi")
    fun channelConflictZhDark360dp() {
        val api = conflictChannelsApi()
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(
                    Modifier
                        .width(360.dp)
                        .height(820.dp)
                        .background(PersonaTheme.palette.background)
                        .testTag("shot-root"),
                ) {
                    ChannelPage(channels = api, channelId = "feishu", onBack = {})
                }
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("启用").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("启用").performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("channel-conflict-card").fetchSemanticsNodes().isNotEmpty() }

        assertNoTechnicalConflictJargon(rule.onNodeWithTag("channel-conflict-body"))
        assertButtonsFit360dpAndTouchTarget("channel-conflict-apply", "channel-conflict-reload", "channel-conflict-discard")
        saveShot("channel-conflict-zh-dark")
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h840dp-xhdpi")
    fun extensionConflictEnLight360dp() {
        val api = conflictExtensionApi()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(
                    Modifier
                        .width(360.dp)
                        .height(820.dp)
                        .background(PersonaTheme.palette.background)
                        .testTag("shot-root"),
                ) {
                    ExtensionPage(extensions = api, extensionId = "calendar-sync", onBack = {})
                }
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("https://cal.example.com").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("https://cal.example.com").performTextReplacement("https://my-draft.example.com")
        rule.onNodeWithText("Save").performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("extension-conflict-card").fetchSemanticsNodes().isNotEmpty() }

        // User draft text stays preserved inside the field!
        rule.onNodeWithText("https://my-draft.example.com").assertExists()
        assertNoTechnicalConflictJargon(rule.onNodeWithTag("extension-conflict-body"))
        assertButtonsFit360dpAndTouchTarget("extension-conflict-apply", "extension-conflict-reload", "extension-conflict-discard")
        saveShot("extension-conflict-en-light")
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h840dp-xhdpi")
    fun extensionConflictZhDark360dp() {
        val api = conflictExtensionApi()
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(
                    Modifier
                        .width(360.dp)
                        .height(820.dp)
                        .background(PersonaTheme.palette.background)
                        .testTag("shot-root"),
                ) {
                    ExtensionPage(extensions = api, extensionId = "calendar-sync", onBack = {})
                }
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("https://cal.example.com").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("https://cal.example.com").performTextReplacement("https://draft.example.com")
        rule.onNodeWithText("保存").performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("extension-conflict-card").fetchSemanticsNodes().isNotEmpty() }

        rule.onNodeWithText("https://draft.example.com").assertExists()
        assertNoTechnicalConflictJargon(rule.onNodeWithTag("extension-conflict-body"))
        assertButtonsFit360dpAndTouchTarget("extension-conflict-apply", "extension-conflict-reload", "extension-conflict-discard")
        saveShot("extension-conflict-zh-dark")
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h840dp-xhdpi")
    fun integrationsProjectionEnLight360dp() {
        val (services, assistant) = projectionServices()
        rule.setContent {
            CompositionLocalProvider(
                LocalManagerRoster provides assistant.roster,
                LocalMailAccess provides MailAccess.StoredOnly,
                LocalLarkFeatures provides LarkFeatures(chats = false, moments = false),
            ) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(
                        Modifier
                            .width(360.dp)
                            .height(820.dp)
                            .background(PersonaTheme.palette.background)
                            .testTag("shot-root"),
                    ) {
                        IntegrationsPage(
                            services = services,
                            mine = services,
                            assistant = assistant,
                            owner = "work",
                            channelService = null,
                            mailAccess = MailAccess.StoredOnly,
                            channelsAvailable = false,
                            extensionsAvailable = false,
                            inboxSources = false,
                            phonePermissionsOn = 0,
                            connection = ConnectionState.Online,
                            slots = null,
                            slotsState = ExtensionSlotsState(),
                            slotCards = emptyList(),
                            detailKey = null,
                            onBack = {},
                            onOpenDestination = {},
                            onNavigate = {},
                            onOpenPage = {},
                        )
                    }
                }
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Feishu Bot").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithTag("integrations-projection-degraded").assertExists()
        rule.onNodeWithText("Calendar Sync").assertExists()
        rule.onNodeWithText("GitHub").assertExists()
        saveShot("integrations-projection-en-light")
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h840dp-xhdpi")
    fun integrationsProjectionZhDark360dp() {
        val (services, assistant) = projectionServices()
        rule.setContent {
            CompositionLocalProvider(
                LocalManagerRoster provides assistant.roster,
                LocalMailAccess provides MailAccess.StoredOnly,
                LocalLarkFeatures provides LarkFeatures(chats = false, moments = false),
            ) {
                PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                    Box(
                        Modifier
                            .width(360.dp)
                            .height(820.dp)
                            .background(PersonaTheme.palette.background)
                            .testTag("shot-root"),
                    ) {
                        IntegrationsPage(
                            services = services,
                            mine = services,
                            assistant = assistant,
                            owner = "work",
                            channelService = null,
                            mailAccess = MailAccess.StoredOnly,
                            channelsAvailable = false,
                            extensionsAvailable = false,
                            inboxSources = false,
                            phonePermissionsOn = 0,
                            connection = ConnectionState.Online,
                            slots = null,
                            slotsState = ExtensionSlotsState(),
                            slotCards = emptyList(),
                            detailKey = null,
                            onBack = {},
                            onOpenDestination = {},
                            onNavigate = {},
                            onOpenPage = {},
                        )
                    }
                }
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Feishu Bot").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithTag("integrations-projection-degraded").assertExists()
        rule.onNodeWithText("Calendar Sync").assertExists()
        rule.onNodeWithText("GitHub").assertExists()
        saveShot("integrations-projection-zh-dark")
    }
}
