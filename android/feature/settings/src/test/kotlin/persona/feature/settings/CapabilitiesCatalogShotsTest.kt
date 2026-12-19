package persona.feature.settings

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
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
import persona.core.contracts.api.AssistantModuleSettings
import persona.core.contracts.api.AssistantModulesApi
import persona.core.contracts.api.CapabilitiesCatalogApi
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.HubManagers
import persona.core.contracts.api.ManagerCode
import persona.core.contracts.api.ManagerRestartResult
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.PairingRequest
import persona.core.contracts.api.PairingService
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.generated.CapabilityAvailability
import persona.core.contracts.generated.CapabilityCatalog
import persona.core.contracts.generated.CapabilityCatalogItem
import persona.core.contracts.generated.CapabilityContribution
import persona.core.contracts.generated.CapabilityContributionPointID
import persona.core.contracts.generated.CapabilityDetail
import persona.core.contracts.generated.CapabilityKind
import persona.core.contracts.generated.CapabilityLifecycleReason
import persona.core.contracts.generated.CapabilityManagerID
import persona.core.contracts.generated.CapabilityModuleID
import persona.core.contracts.generated.CapabilityModuleLifecycle
import persona.core.contracts.generated.CapabilityOrigin
import persona.core.contracts.generated.CapabilityRef
import persona.core.contracts.generated.CapabilityResourceID
import persona.core.contracts.generated.CapabilitySection
import persona.core.contracts.generated.CapabilitySectionEdit
import persona.core.contracts.generated.CapabilitySectionKind
import persona.core.contracts.generated.CapabilityState
import persona.core.contracts.generated.CapabilityTier
import persona.core.contracts.generated.IntegrationCategoryID
import persona.core.contracts.generated.IntegrationCategoryMeta
import persona.core.contracts.generated.TaskManagerID
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalLarkFeatures
import persona.core.designsystem.LocalMailAccess
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.MailAccess
import persona.core.designsystem.PersonaTheme
import java.io.File

/**
 * Robolectric light & dark screenshot capture for PR 5B (Integrations server capabilities catalog
 * and Capability Detail with pending restart + expanded declared Feature Contributions).
 * Writes PNGs to `build/capabilities-shots/` (or `-Dpersona.shots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h1200dp-xhdpi")
class CapabilitiesCatalogShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun outDir(): File = File(System.getProperty("persona.shots") ?: "build/capabilities-shots").also { it.mkdirs() }

    private fun fixtureCatalog(): CapabilityCatalog = CapabilityCatalog(
        categories = listOf(
            IntegrationCategoryMeta(IntegrationCategoryID("channels"), "Channels & Messaging", 0, 1, "channels"),
            IntegrationCategoryMeta(IntegrationCategoryID("data"), "Services & Data", 1, 2, "archive"),
            IntegrationCategoryMeta(IntegrationCategoryID("apps"), "Apps & Workspaces", 2, 2, "byApp"),
            IntegrationCategoryMeta(IntegrationCategoryID("models_engines"), "Models & Engines", 5, 1, "model"),
            IntegrationCategoryMeta(IntegrationCategoryID("governance_ops"), "Governance & Ops", 8, 1, "diagnostics"),
            IntegrationCategoryMeta(IntegrationCategoryID("study-notes"), "Study notes", 9, 1, "unknown_future_icon"),
        ),
        items = listOf(
            CapabilityCatalogItem(
                ref = CapabilityRef(CapabilityManagerID("assistant"), CapabilityKind.Service, CapabilityResourceID("feishu-bot")),
                name = "Feishu Bot",
                origin = CapabilityOrigin.BuiltinService,
                categories = listOf(IntegrationCategoryID("channels")),
                tier = CapabilityTier.Featured,
                availability = CapabilityAvailability(CapabilityState.Available),
                moduleLifecycle = CapabilityModuleLifecycle(
                    CapabilityModuleID("lark"),
                    enabled = true,
                    loaded = true,
                    compiled = true,
                    restartRequired = false,
                    hotReload = false,
                ),
            ),
            CapabilityCatalogItem(
                ref = CapabilityRef(CapabilityManagerID("assistant"), CapabilityKind.Extension, CapabilityResourceID("example-notes")),
                name = "Example Notes",
                description = "Bring study notes into Persona.",
                origin = CapabilityOrigin.InstalledExtension,
                categories = listOf(IntegrationCategoryID("study-notes"), IntegrationCategoryID("data")),
                tier = CapabilityTier.Featured,
                availability = CapabilityAvailability(CapabilityState.Available),
            ),
            CapabilityCatalogItem(
                ref = CapabilityRef(CapabilityManagerID("assistant"), CapabilityKind.BuiltinModule, CapabilityResourceID("briefing")),
                name = "Briefing",
                origin = CapabilityOrigin.BuiltinModule,
                categories = listOf(IntegrationCategoryID("apps")),
                tier = CapabilityTier.Featured,
                availability = CapabilityAvailability(CapabilityState.Available),
                moduleLifecycle = CapabilityModuleLifecycle(
                    CapabilityModuleID("briefing"),
                    enabled = true,
                    loaded = true,
                    compiled = true,
                    restartRequired = false,
                    hotReload = true,
                ),
            ),
            CapabilityCatalogItem(
                ref = CapabilityRef(CapabilityManagerID("assistant"), CapabilityKind.BuiltinModule, CapabilityResourceID("weekly-review")),
                name = "Weekly Review",
                origin = CapabilityOrigin.BuiltinModule,
                categories = listOf(IntegrationCategoryID("apps")),
                tier = CapabilityTier.Featured,
                availability = CapabilityAvailability(CapabilityState.ModuleOff),
                moduleLifecycle = CapabilityModuleLifecycle(
                    CapabilityModuleID("weekly-review"),
                    enabled = false,
                    loaded = false,
                    compiled = true,
                    restartRequired = false,
                    hotReload = true,
                ),
            ),
            CapabilityCatalogItem(
                ref = CapabilityRef(CapabilityManagerID("assistant"), CapabilityKind.BuiltinModule, CapabilityResourceID("execution-pools")),
                name = "Execution pools",
                origin = CapabilityOrigin.BuiltinModule,
                categories = listOf(IntegrationCategoryID("models_engines")),
                tier = CapabilityTier.Advanced,
                availability = CapabilityAvailability(CapabilityState.ModuleOff),
                moduleLifecycle = CapabilityModuleLifecycle(
                    CapabilityModuleID("execution-pools"),
                    enabled = false,
                    loaded = false,
                    compiled = true,
                    restartRequired = false,
                    hotReload = false,
                ),
            ),
            CapabilityCatalogItem(
                ref = CapabilityRef(CapabilityManagerID("assistant"), CapabilityKind.Extension, CapabilityResourceID("cache-monitor")),
                name = "Cache Diagnostics",
                origin = CapabilityOrigin.BuiltinExtension,
                categories = listOf(IntegrationCategoryID("governance_ops")),
                tier = CapabilityTier.Advanced,
                availability = CapabilityAvailability(CapabilityState.Available),
                moduleLifecycle = CapabilityModuleLifecycle(
                    CapabilityModuleID("cache-monitor"),
                    enabled = true,
                    loaded = true,
                    compiled = true,
                    restartRequired = false,
                    hotReload = false,
                ),
            ),
        ),
        total = 6,
    )

    private fun fixtureDetail(): CapabilityDetail = CapabilityDetail(
        item = CapabilityCatalogItem(
            ref = CapabilityRef(CapabilityManagerID("assistant"), CapabilityKind.BuiltinModule, CapabilityResourceID("execution-pools")),
            name = "Execution pools",
            origin = CapabilityOrigin.BuiltinModule,
            categories = listOf(IntegrationCategoryID("models_engines")),
            tier = CapabilityTier.Advanced,
            availability = CapabilityAvailability(CapabilityState.ModuleOff),
            moduleLifecycle = CapabilityModuleLifecycle(
                CapabilityModuleID("execution-pools"),
                enabled = true,
                loaded = false,
                compiled = true,
                restartRequired = true,
                hotReload = false,
                reason = CapabilityLifecycleReason("Restart assistant to enable Execution Pools."),
            ),
            contributions = listOf(
                CapabilityContribution(CapabilityContributionPointID("hub_routes"), 2, listOf("GET /api/v1/execution/pools", "PUT /api/v1/execution/pools")),
                CapabilityContribution(CapabilityContributionPointID("settings"), 1, listOf("execution-pools")),
            ),
        ),
        sections = listOf(
            CapabilitySection(
                kind = CapabilitySectionKind.Configuration,
                ref = CapabilityRef(CapabilityManagerID("assistant"), CapabilityKind.Service, CapabilityResourceID("mail")),
                availability = CapabilityAvailability(CapabilityState.Available),
                edit = CapabilitySectionEdit.Settings,
            ),
        ),
    )

    @Test
    fun capturesCatalogAndDetailLightAndDark() {
        val roster = ManagerRoster(
            managers = listOf(HubManager("assistant", "Home Assistant", online = true, isDefault = true, capabilitiesCatalogV1 = true)),
            defaultId = "assistant",
        )
        val assistant = CurrentAssistant(roster, AssistantManagerChoice.Choice("hub", null, "assistant"))
        val capApi = object : CapabilitiesCatalogApi {
            override suspend fun catalog(manager: TaskManagerID, lang: String) = fixtureCatalog()
            override suspend fun detail(manager: TaskManagerID, kind: String, id: String, lang: String) = fixtureDetail()
        }
        val modulesApi = object : AssistantModulesApi {
            override suspend fun modules(manager: TaskManagerID) = AssistantModuleSettings()
            override suspend fun setModuleEnabled(manager: TaskManagerID, moduleId: String, enabled: Boolean) =
                AssistantModuleSettings(enabled = setOf(moduleId), restartRequired = true)
        }
        val managersApi = object : HubManagers {
            override suspend fun roster() = roster
            override suspend fun create(name: String) = ManagerCode()
            override suspend fun newCode(id: String) = ManagerCode()
            override suspend fun rename(id: String, name: String) = roster.managers.first()
            override suspend fun makeDefault(id: String) = roster.managers.first()
            override suspend fun setHide(id: String, hide: Boolean) = Unit
            override suspend fun delete(id: String) = Unit
            override suspend fun restart(id: String) = ManagerRestartResult(ok = true, manager = id)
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
            managers = managersApi,
            capabilitiesCatalog = capApi,
            assistantModules = modulesApi,
        )

        var dark by mutableStateOf(false)
        var screen by mutableStateOf("catalog")

        rule.setContent {
            CompositionLocalProvider(
                LocalManagerRoster provides roster,
                LocalMailAccess provides MailAccess.StoredOnly,
                LocalLarkFeatures provides LarkFeatures(chats = false, moments = false),
            ) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(
                        Modifier
                            .width(390.dp)
                            .height(844.dp)
                            .background(PersonaTheme.palette.background)
                            .testTag("shot-root"),
                    ) {
                        if (screen == "catalog") {
                            IntegrationsPage(
                                services = services,
                                mine = services,
                                assistant = assistant,
                                owner = null,
                                channelService = null,
                                mailAccess = MailAccess.StoredOnly,
                                channelsAvailable = false,
                                extensionsAvailable = false,
                                inboxSources = false,
                                phonePermissionsOn = 2,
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
                        } else {
                            CapabilityDetailPage(
                                capabilitiesApi = capApi,
                                modulesApi = modulesApi,
                                managersApi = managersApi,
                                managerId = "assistant",
                                kind = "builtin_module",
                                id = "execution-pools",
                                onBack = {},
                                onNavigate = {},
                            )
                        }
                    }
                }
            }
        }

        val dir = outDir()
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Example Notes").fetchSemanticsNodes().isNotEmpty() }
        for (isDark in listOf(false, true)) {
            rule.runOnIdle { dark = isDark }
            rule.waitForIdle()
            val file = File(dir, "capabilities_catalog_${if (isDark) "dark" else "light"}.png")
            savePng(file)
            assertTrue(file.length() > 0)
        }

        rule.runOnIdle { screen = "detail"; dark = false }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Execution Pools").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithTag("capability-contributions-toggle").performClick()
        rule.waitForIdle()
        for (isDark in listOf(false, true)) {
            rule.runOnIdle { dark = isDark }
            rule.waitForIdle()
            val file = File(dir, "capabilities_detail_${if (isDark) "dark" else "light"}.png")
            savePng(file)
            assertTrue(file.length() > 0)
        }
    }

    private fun savePng(file: File) {
        val bitmap = rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap()
        file.outputStream().use { out -> bitmap.compress(Bitmap.CompressFormat.PNG, 100, out) }
    }
}
