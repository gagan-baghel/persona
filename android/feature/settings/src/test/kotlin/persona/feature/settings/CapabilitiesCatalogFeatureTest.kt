package persona.feature.settings

import android.content.Context
import android.content.res.Configuration
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.navigation3.runtime.NavKey
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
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
import persona.core.contracts.api.CapabilityScopeUnverifiedException
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.ExtensionListing
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubExtension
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
import persona.core.designsystem.LocalLarkFeatures
import persona.core.designsystem.LocalMailAccess
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.MailAccess
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.ExtensionRoute
import persona.core.navigation.SettingsPage
import persona.core.navigation.SettingsPageRoute
import java.util.Locale

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h2400dp-xhdpi")
class CapabilitiesCatalogFeatureTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class TestCodedFailure(
        override val status: Int?,
        override val code: String? = null,
        message: String = "HTTP $status",
    ) : Exception(message), HubCodedFailure

    private class FakeCapabilitiesApi(
        private val onCatalog: suspend (TaskManagerID, String) -> CapabilityCatalog,
        private val onDetail: suspend (TaskManagerID, String, String, String) -> CapabilityDetail = { _, _, _, _ ->
            error("Unexpected detail read")
        },
    ) : CapabilitiesCatalogApi {
        val catalogRequests = mutableListOf<Pair<String, String>>()
        override suspend fun catalog(manager: TaskManagerID, lang: String): CapabilityCatalog {
            catalogRequests += manager.raw to lang
            return onCatalog(manager, lang)
        }

        override suspend fun detail(manager: TaskManagerID, kind: String, id: String, lang: String): CapabilityDetail =
            onDetail(manager, kind, id, lang)
    }

    private class FakeModulesApi(
        private val onSet: suspend (TaskManagerID, String, Boolean) -> AssistantModuleSettings,
    ) : AssistantModulesApi {
        val writes = mutableListOf<Triple<String, String, Boolean>>()
        override suspend fun modules(manager: TaskManagerID) = AssistantModuleSettings()
        override suspend fun setModuleEnabled(manager: TaskManagerID, moduleId: String, enabled: Boolean): AssistantModuleSettings {
            writes += Triple(manager.raw, moduleId, enabled)
            return onSet(manager, moduleId, enabled)
        }
    }

    private class FakeManagersApi(
        private var currentRoster: ManagerRoster,
        private val onRestart: (suspend (String) -> ManagerRestartResult)? = null,
    ) : HubManagers {
        val restarted = mutableListOf<String>()
        override suspend fun roster() = currentRoster
        override suspend fun create(name: String) = ManagerCode()
        override suspend fun newCode(id: String) = ManagerCode()
        override suspend fun rename(id: String, name: String) = currentRoster.managers.first()
        override suspend fun makeDefault(id: String) = currentRoster.managers.first()
        override suspend fun setHide(id: String, hide: Boolean) = Unit
        override suspend fun delete(id: String) = Unit
        override suspend fun restart(id: String): ManagerRestartResult {
            restarted += id
            onRestart?.let { return it(id) }
            currentRoster = currentRoster.copy(
                managers = currentRoster.managers.map { m ->
                    if (m.id == id) m.copy(online = true, since = "2026-12-10T23:59:59Z") else m
                },
            )
            return ManagerRestartResult(ok = true, manager = id, mode = "service")
        }
    }

    private fun sampleCatalog(manager: String = "assistant"): CapabilityCatalog = CapabilityCatalog(
        categories = listOf(
            IntegrationCategoryMeta(IntegrationCategoryID("channels"), "Channels & Messaging", 0, 0, "channels"),
            IntegrationCategoryMeta(IntegrationCategoryID("data"), "Services & Data", 1, 1, "archive"),
            IntegrationCategoryMeta(IntegrationCategoryID("apps"), "Apps & Workspaces", 2, 1, "byApp"),
            IntegrationCategoryMeta(IntegrationCategoryID("models_engines"), "Models & Engines", 5, 1, "model"),
            IntegrationCategoryMeta(IntegrationCategoryID("study-notes"), "Study notes", 9, 1, "totally_unknown_icon"),
        ),
        items = listOf(
            CapabilityCatalogItem(
                ref = CapabilityRef(CapabilityManagerID(manager), CapabilityKind.Extension, CapabilityResourceID("example-notes")),
                name = "Example Notes",
                description = "Bring study notes into Persona.",
                origin = CapabilityOrigin.InstalledExtension,
                categories = listOf(IntegrationCategoryID("study-notes"), IntegrationCategoryID("data")),
                tier = CapabilityTier.Featured,
                availability = CapabilityAvailability(CapabilityState.Available),
                contributions = listOf(
                    CapabilityContribution(CapabilityContributionPointID("connectors"), 1, listOf("Notes library")),
                ),
            ),
            CapabilityCatalogItem(
                ref = CapabilityRef(CapabilityManagerID(manager), CapabilityKind.BuiltinModule, CapabilityResourceID("briefing")),
                name = "Briefing",
                origin = CapabilityOrigin.BuiltinModule,
                categories = listOf(IntegrationCategoryID("apps")),
                tier = CapabilityTier.Featured,
                availability = CapabilityAvailability(CapabilityState.Available),
                moduleLifecycle = CapabilityModuleLifecycle(
                    moduleId = CapabilityModuleID("briefing"),
                    enabled = true,
                    loaded = true,
                    compiled = true,
                    restartRequired = false,
                    hotReload = true,
                ),
            ),
            CapabilityCatalogItem(
                ref = CapabilityRef(CapabilityManagerID(manager), CapabilityKind.BuiltinModule, CapabilityResourceID("execution-pools")),
                name = "Execution pools",
                origin = CapabilityOrigin.BuiltinModule,
                categories = listOf(IntegrationCategoryID("models_engines")),
                tier = CapabilityTier.Advanced,
                availability = CapabilityAvailability(CapabilityState.ModuleOff),
                moduleLifecycle = CapabilityModuleLifecycle(
                    moduleId = CapabilityModuleID("execution-pools"),
                    enabled = false,
                    loaded = false,
                    compiled = true,
                    restartRequired = false,
                    hotReload = false,
                ),
            ),
        ),
        total = 3,
    )

    private fun baseServices(
        capabilitiesApi: CapabilitiesCatalogApi? = null,
        modulesApi: AssistantModulesApi? = null,
        managersApi: HubManagers? = null,
        extensions: ExtensionApiStub? = null,
    ) = SettingsServices(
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
        extensions = extensions,
        managers = managersApi,
        capabilitiesCatalog = capabilitiesApi,
        assistantModules = modulesApi,
    )

    @Test
    fun serverCatalogHidesZeroCountCategoriesFoldsAdvancedBuiltinsAndExpandsOnFilterOrSearch() {
        val roster = ManagerRoster(
            managers = listOf(
                HubManager("assistant", "Home", online = true, isDefault = true, capabilitiesCatalogV1 = true),
            ),
            defaultId = "assistant",
        )
        val assistant = CurrentAssistant(roster, AssistantManagerChoice.Choice("hub", null, "assistant"))
        val capApi = FakeCapabilitiesApi(onCatalog = { _, _ -> sampleCatalog("assistant") })
        val opened = mutableListOf<IntegrationDestination>()
        val services = baseServices(capabilitiesApi = capApi)

        // Unknown category icon degrades gracefully to generic icon.
        assertEquals(PersonaIcons.plugins, resolveCategoryIcon("totally_unknown_icon"))
        assertEquals(PersonaIcons.plugins, resolveCategoryIcon(null))
        assertEquals(PersonaIcons.archive, resolveCategoryIcon("archive"))

        rule.setContent {
            CompositionLocalProvider(
                LocalManagerRoster provides roster,
                LocalMailAccess provides MailAccess.StoredOnly,
                LocalLarkFeatures provides LarkFeatures(chats = false, moments = false),
            ) {
                PersonaTheme(reduceMotion = true) {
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
                        phonePermissionsOn = 0,
                        connection = ConnectionState.Online,
                        slots = null,
                        slotsState = ExtensionSlotsState(),
                        slotCards = emptyList(),
                        detailKey = null,
                        onBack = {},
                        onOpenDestination = { opened += it },
                        onNavigate = {},
                        onOpenPage = {},
                    )
                }
            }
        }

        rule.waitUntil(5_000) { rule.onAllNodesWithText("Example Notes").fetchSemanticsNodes().isNotEmpty() }

        // Zero-count category ("Channels & Messaging") is hidden; custom category ("Study notes") is shown.
        assertEquals(0, rule.onAllNodesWithText("Channels & Messaging").fetchSemanticsNodes().size)
        rule.onNodeWithTag("capability-category-study-notes").assertExists()

        // Featured localized built-in ("Daily Briefing") and local device ("This phone") are visible inline,
        // while advanced built-in ("Execution Pools") is folded inside the bottom collapsible group.
        rule.onNodeWithText("Daily Briefing").assertExists()
        rule.onNodeWithText("This phone").assertExists()
        assertEquals(0, rule.onAllNodesWithText("Execution Pools").fetchSemanticsNodes().size)
        rule.onNodeWithTag("capabilities-advanced-toggle").assertExists().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Execution Pools").assertExists()

        // Collapse again, then verify searching reveals the advanced built-in inline!
        rule.onNodeWithTag("capabilities-advanced-toggle").performClick()
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithText("Execution Pools").fetchSemanticsNodes().size)
        rule.onNode(hasSetTextAction()).performTextInput("Execution")
        rule.waitForIdle()
        rule.onNodeWithText("Execution Pools").assertExists().performClick()
        assertEquals(
            listOf(IntegrationDestination.Capability("builtin_module", "execution-pools", "assistant")),
            opened,
        )
    }

    @Test
    fun allModulesOffRendersVisiblyWithoutErrorOrEmptyState() {
        val roster = ManagerRoster(
            managers = listOf(HubManager("assistant", "Home", online = true, isDefault = true, capabilitiesCatalogV1 = true)),
            defaultId = "assistant",
        )
        val assistant = CurrentAssistant(roster, AssistantManagerChoice.Choice("hub", null, "assistant"))
        val allOffCatalog = CapabilityCatalog(
            categories = listOf(
                IntegrationCategoryMeta(IntegrationCategoryID("apps"), "Apps & Workspaces", 2, 2, "byApp"),
            ),
            items = listOf(
                CapabilityCatalogItem(
                    ref = CapabilityRef(CapabilityManagerID("assistant"), CapabilityKind.BuiltinModule, CapabilityResourceID("briefing")),
                    name = "Briefing",
                    origin = CapabilityOrigin.BuiltinModule,
                    categories = listOf(IntegrationCategoryID("apps")),
                    tier = CapabilityTier.Featured,
                    availability = CapabilityAvailability(CapabilityState.ModuleOff),
                    moduleLifecycle = CapabilityModuleLifecycle(
                        CapabilityModuleID("briefing"),
                        enabled = false,
                        loaded = false,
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
            ),
            total = 2,
        )
        val res = ApplicationProvider.getApplicationContext<Context>().resources
        val snapshot = buildServerCapabilityCatalog(res, allOffCatalog, "assistant", includePhone = false)
        val partition = snapshot.partition(CapabilitySourceFilter.All, null, "")
        assertFalse(partition.isEmpty)
        assertEquals(2, partition.primarySections.single().items.size)
        assertTrue(partition.primarySections.single().items.all { it.statusText == "Turned off" })
        assertTrue(partition.primarySections.single().items.all { it.destination is IntegrationDestination.Capability })
        assertEquals("assistant", assistant.id)
    }

    @Test
    fun dualManagerIsolationOlderManagerFallbackAndExplicitErrorsNeverFallbackAcrossManagers() = runBlocking {
        val roster = ManagerRoster(
            managers = listOf(
                HubManager("new-mgr", "New", online = true, isDefault = true, capabilitiesCatalogV1 = true),
                HubManager("old-mgr", "Old", online = true, capabilitiesCatalogV1 = false),
            ),
            defaultId = "new-mgr",
        )
        val newAssistant = CurrentAssistant(roster, AssistantManagerChoice.Choice("hub", null, "new-mgr"))
        val oldAssistant = CurrentAssistant(roster, AssistantManagerChoice.Choice("hub", "old-mgr", "new-mgr"))

        var legacyExtReads = 0
        val legacyExtApi = object : ExtensionApiStub() {
            override suspend fun listing(): ExtensionListing {
                legacyExtReads++
                return ExtensionListing(
                    listOf(HubExtension(id = "legacy-ext", name = "Legacy Ext", status = "running", source = "installed", enabled = true, manager = "old-mgr")),
                )
            }
        }

        // 1. Older manager falls back cleanly to legacy local assembly without calling /capabilities.
        val capApi = FakeCapabilitiesApi(onCatalog = { mgr, _ -> sampleCatalog(mgr.raw) })
        val model = IntegrationsListModel(null, legacyExtApi, null, null, capApi)
        model.load(
            channelsAvailable = false,
            extensionsAvailable = true,
            mailAccess = MailAccess.StoredOnly,
            larkChats = false,
            assistant = oldAssistant,
            lang = "en",
        )
        assertFalse(model.state.value.usesServerCapabilities)
        assertEquals(0, capApi.catalogRequests.size)
        assertEquals(1, legacyExtReads)
        assertEquals("legacy-ext", model.state.value.extensions.single().id)

        // 2. Newer manager calls /capabilities scoped to new-mgr.
        model.load(
            channelsAvailable = false,
            extensionsAvailable = false,
            mailAccess = MailAccess.StoredOnly,
            larkChats = false,
            assistant = newAssistant,
            lang = "ja",
        )
        assertTrue(model.state.value.usesServerCapabilities)
        assertEquals(listOf("new-mgr" to "ja"), capApi.catalogRequests)
        assertNull(model.state.value.serverCatalogError)
        assertNotNull(model.state.value.serverCatalog)

        // 3. Explicit 403/404/503/foreign-manager errors stay explicit and NEVER fall back to legacy assembly.
        for (failure in listOf(
            TestCodedFailure(403, "forbidden"),
            TestCodedFailure(404, "not_found"),
            TestCodedFailure(503, "unavailable"),
            CapabilityScopeUnverifiedException("foreign"),
        )) {
            val errApi = FakeCapabilitiesApi(onCatalog = { _, _ -> throw failure })
            val errModel = IntegrationsListModel(null, legacyExtApi, null, null, errApi)
            errModel.load(
                channelsAvailable = false,
                extensionsAvailable = false,
                mailAccess = MailAccess.StoredOnly,
                larkChats = false,
                assistant = newAssistant,
                lang = "en",
            )
            assertTrue(errModel.state.value.usesServerCapabilities)
            assertNull(errModel.state.value.serverCatalog)
            assertEquals(failure, errModel.state.value.serverCatalogError)
        }
    }

    @Test
    fun detailLifecycleHandlesHotReloadColdRestartUncompiledAndCollapsedContributions() {
        val roster = ManagerRoster(
            managers = listOf(
                HubManager("work", "Work Assistant", online = true, since = "2026-12-10T20:00:00Z", capabilitiesCatalogV1 = true),
            ),
            defaultId = "work",
        )

        // Hot-reload toggle: applies live with NO restart banner.
        var hotEnabled = false
        val hotCapApi = FakeCapabilitiesApi(
            onCatalog = { _, _ -> sampleCatalog("work") },
            onDetail = { _, _, _, _ ->
                CapabilityDetail(
                    item = CapabilityCatalogItem(
                        ref = CapabilityRef(CapabilityManagerID("work"), CapabilityKind.BuiltinModule, CapabilityResourceID("briefing")),
                        name = "Briefing",
                        origin = CapabilityOrigin.BuiltinModule,
                        categories = listOf(IntegrationCategoryID("apps")),
                        tier = CapabilityTier.Featured,
                        availability = CapabilityAvailability(if (hotEnabled) CapabilityState.Available else CapabilityState.ModuleOff),
                        moduleLifecycle = CapabilityModuleLifecycle(
                            CapabilityModuleID("briefing"),
                            enabled = hotEnabled,
                            loaded = hotEnabled,
                            compiled = true,
                            restartRequired = false,
                            hotReload = true,
                        ),
                        contributions = listOf(
                            CapabilityContribution(CapabilityContributionPointID("background_jobs"), 1, listOf("daily-briefing")),
                            CapabilityContribution(CapabilityContributionPointID("custom_future_point"), 2, listOf("alpha")),
                        ),
                    ),
                    sections = emptyList(),
                )
            },
        )
        val hotModulesApi = FakeModulesApi { _, _, enabled ->
            hotEnabled = enabled
            AssistantModuleSettings(
                enabled = if (enabled) setOf("briefing") else emptySet(),
                disabled = if (enabled) emptySet() else setOf("briefing"),
                loaded = if (enabled) setOf("briefing") else emptySet(),
                restartRequired = false,
            )
        }

        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    CapabilityDetailPage(
                        capabilitiesApi = hotCapApi,
                        modulesApi = hotModulesApi,
                        managersApi = FakeManagersApi(roster),
                        managerId = "work",
                        kind = "builtin_module",
                        id = "briefing",
                        onBack = {},
                    )
                }
            }
        }

        rule.waitUntil(5_000) { rule.onAllNodesWithText("Daily Briefing").fetchSemanticsNodes().isNotEmpty() }

        // Contributions start collapsed by default and expand on tap.
        assertEquals(0, rule.onAllNodesWithText("daily-briefing").fetchSemanticsNodes().size)
        rule.onNodeWithTag("capability-contributions-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("daily-briefing").assertExists()
        rule.onNodeWithText("Custom future point").assertExists()

        // Toggle hot-reload module on: immediate live feedback, NO restart banner.
        rule.onNodeWithTag("capability-module-switch").performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("Enabled. Active immediately without restarting.").fetchSemanticsNodes().isNotEmpty()
        }
        assertEquals(0, rule.onAllNodesWithText("Restart assistant").fetchSemanticsNodes().size)
        assertEquals(listOf(Triple("work", "briefing", true)), hotModulesApi.writes)
    }

    @Test
    fun coldReloadShowsRestartAndUncompiledNeverPromptsRestart() = runBlocking {
        val roster = ManagerRoster(
            managers = listOf(
                HubManager("work", "Work Assistant", online = true, since = "2026-12-10T20:00:00Z", capabilitiesCatalogV1 = true),
            ),
            defaultId = "work",
        )

        // Cold module toggle sets restartRequired = true and restartManager calls POST /managers/work/restart.
        var coldEnabled = false
        var coldLoaded = false
        val coldCapApi = FakeCapabilitiesApi(
            onCatalog = { _, _ -> sampleCatalog("work") },
            onDetail = { _, _, _, _ ->
                CapabilityDetail(
                    item = CapabilityCatalogItem(
                        ref = CapabilityRef(CapabilityManagerID("work"), CapabilityKind.BuiltinModule, CapabilityResourceID("execution-pools")),
                        name = "Execution pools",
                        origin = CapabilityOrigin.BuiltinModule,
                        categories = listOf(IntegrationCategoryID("models_engines")),
                        tier = CapabilityTier.Advanced,
                        availability = CapabilityAvailability(if (coldLoaded) CapabilityState.Available else CapabilityState.ModuleOff),
                        moduleLifecycle = CapabilityModuleLifecycle(
                            CapabilityModuleID("execution-pools"),
                            enabled = coldEnabled,
                            loaded = coldLoaded,
                            compiled = true,
                            restartRequired = coldEnabled != coldLoaded,
                            hotReload = false,
                        ),
                    ),
                    sections = emptyList(),
                )
            },
        )
        val coldModulesApi = FakeModulesApi { _, _, enabled ->
            coldEnabled = enabled
            AssistantModuleSettings(
                enabled = if (enabled) setOf("execution-pools") else emptySet(),
                loaded = emptySet(),
                restartRequired = true,
            )
        }
        val managersApi = FakeManagersApi(roster) { id ->
            coldLoaded = coldEnabled
            ManagerRestartResult(ok = true, manager = id, mode = "service")
        }
        val coldModel = CapabilityDetailModel(
            coldCapApi,
            coldModulesApi,
            managersApi,
            managerId = "work",
            kind = "builtin_module",
            id = "execution-pools",
            restartPollDelayMs = 0L,
            restartMaxPolls = 2,
        )
        coldModel.load("en")
        coldModel.toggleModule(true, "en")
        assertTrue(coldModel.state.value.effectiveLifecycle!!.restartRequired)
        assertNull(coldModel.state.value.liveToggleNotice)

        coldModel.restartManager("en")
        assertEquals(listOf("work"), managersApi.restarted)
        assertEquals(ModuleRestartPhase.Restarted, coldModel.state.value.restartPhase)
        assertFalse(coldModel.state.value.effectiveLifecycle!!.restartRequired)

        // Uncompiled module MUST NEVER report restartRequired even if wire says restart_required = true.
        val uncompiledLifecycle = CapabilityModuleLifecycle(
            moduleId = CapabilityModuleID("execution-pools"),
            enabled = true,
            loaded = false,
            compiled = false,
            restartRequired = true,
            hotReload = false,
        ).toEffective()
        assertFalse(uncompiledLifecycle.compiled)
        assertFalse(uncompiledLifecycle.restartRequired)
    }

    @Test
    fun restartReturningOkFalseMapsToLocalizedUnsupportedMessage() {
        val roster = ManagerRoster(
            managers = listOf(
                HubManager("work", "Work Assistant", online = true, since = "2026-12-10T20:00:00Z", capabilitiesCatalogV1 = true),
            ),
            defaultId = "work",
        )
        val detailApi = FakeCapabilitiesApi(
            onCatalog = { _, _ -> sampleCatalog("work") },
            onDetail = { _, _, _, _ ->
                CapabilityDetail(
                    item = CapabilityCatalogItem(
                        ref = CapabilityRef(CapabilityManagerID("work"), CapabilityKind.BuiltinModule, CapabilityResourceID("execution-pools")),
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
                        ),
                    ),
                    sections = emptyList(),
                )
            },
        )
        val rejectingManagersApi = FakeManagersApi(roster) { id ->
            ManagerRestartResult(ok = false, manager = id)
        }

        // State-level verification across en / zh-CN / ja locales.
        val model = CapabilityDetailModel(
            detailApi,
            modulesApi = null,
            managersApi = rejectingManagersApi,
            managerId = "work",
            kind = "builtin_module",
            id = "execution-pools",
            restartPollDelayMs = 0L,
            restartMaxPolls = 1,
        )
        runBlocking {
            model.load("en")
            model.restartManager("en")
        }
        assertEquals(ModuleRestartPhase.Idle, model.state.value.restartPhase)
        val error = model.state.value.restartError
        assertNotNull(error)
        val coded = error as? HubCodedFailure
        assertNotNull("Expected ok=false to produce a HubCodedFailure, got $error", coded)
        assertEquals("restart_unsupported", coded!!.code)

        val context = ApplicationProvider.getApplicationContext<Context>()
        for (lang in listOf("en", "zh-CN", "ja")) {
            val config = Configuration(context.resources.configuration).apply { setLocale(Locale.forLanguageTag(lang)) }
            val res = context.createConfigurationContext(config).resources
            val expected = res.getString(R.string.settings_cap_restart_err_unsupported)
            val actual = managerRestartErrorMessage(res, error)
            assertEquals("Expected localized unsupported message for $lang", expected, actual)
            assertNotEquals("restart_unsupported", actual)
        }

        // UI-level verification: tapping Restart renders localized copy, not the raw token.
        val expectedEn = context.resources.getString(R.string.settings_cap_restart_err_unsupported)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    CapabilityDetailPage(
                        capabilitiesApi = detailApi,
                        modulesApi = null,
                        managersApi = rejectingManagersApi,
                        managerId = "work",
                        kind = "builtin_module",
                        id = "execution-pools",
                        onBack = {},
                    )
                }
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Restart assistant").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("Restart assistant").performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Confirm restart").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("Confirm restart").performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithText(expectedEn).fetchSemanticsNodes().isNotEmpty() }
        assertEquals(0, rule.onAllNodesWithText("restart_unsupported").fetchSemanticsNodes().size)
    }

    @Test
    fun officialExtensionPreservesOriginAndUninstallAndPhoneLinksDeviceWithoutConsent() {
        val roster = ManagerRoster(
            managers = listOf(HubManager("work", "Work", online = true, capabilitiesCatalogV1 = true)),
            defaultId = "assistant",
        )
        val navigated = mutableListOf<NavKey>()
        val detailApi = FakeCapabilitiesApi(
            onCatalog = { _, _ -> sampleCatalog("work") },
            onDetail = { _, _, _, _ ->
                CapabilityDetail(
                    item = CapabilityCatalogItem(
                        ref = CapabilityRef(CapabilityManagerID("work"), CapabilityKind.Extension, CapabilityResourceID("iphone")),
                        name = "Official iPhone Bridge",
                        description = "Official installed bridge extension.",
                        origin = CapabilityOrigin.InstalledExtension,
                        categories = listOf(IntegrationCategoryID("devices_infra")),
                        tier = CapabilityTier.Featured,
                        availability = CapabilityAvailability(CapabilityState.Available),
                    ),
                    sections = listOf(
                        CapabilitySection(
                            kind = CapabilitySectionKind.Configuration,
                            ref = CapabilityRef(CapabilityManagerID("work"), CapabilityKind.Extension, CapabilityResourceID("iphone")),
                            availability = CapabilityAvailability(CapabilityState.Available),
                            edit = CapabilitySectionEdit.Settings,
                        ),
                    ),
                )
            },
        )

        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    CapabilityDetailPage(
                        capabilitiesApi = detailApi,
                        modulesApi = null,
                        managersApi = null,
                        managerId = "work",
                        kind = "extension",
                        id = "iphone",
                        onBack = {},
                        onNavigate = { navigated += it },
                    )
                }
            }
        }

        rule.waitUntil(5_000) { rule.onAllNodesWithText("Official iPhone Bridge").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("Installed extension").assertExists()
        rule.onNodeWithText("Open extension settings & uninstall").performClick()
        rule.onNodeWithText("Configure on this device").performClick()
        assertEquals(
            listOf<NavKey>(
                ExtensionRoute("iphone", manager = "work"),
                SettingsPageRoute(SettingsPage.PhoneData),
            ),
            navigated,
        )
    }

    @Test
    fun all22BuiltinModulesHaveLocalizedCopyAcrossEnZhJa() {
        assertEquals(22, KNOWN_BUILTIN_MODULE_IDS.size)
        val context = ApplicationProvider.getApplicationContext<Context>()
        for (lang in listOf("en", "zh-CN", "ja")) {
            val config = Configuration(context.resources.configuration).apply { setLocale(Locale.forLanguageTag(lang)) }
            val res = context.createConfigurationContext(config).resources
            for (moduleId in KNOWN_BUILTIN_MODULE_IDS) {
                val copy = builtinModuleCopy(res, moduleId)
                assertNotNull("$lang missing copy for $moduleId", copy)
                assertTrue("$lang blank title for $moduleId", copy!!.title.isNotBlank())
                assertTrue("$lang blank description for $moduleId", copy.description.isNotBlank())
            }
        }
    }
}
