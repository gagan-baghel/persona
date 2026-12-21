package persona.feature.settings

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.BindPrompt
import persona.core.contracts.api.CapabilitiesCatalogApi
import persona.core.contracts.api.ChannelChange
import persona.core.contracts.api.ChannelDetail
import persona.core.contracts.api.ChannelFeature
import persona.core.contracts.api.ChannelManagement
import persona.core.contracts.api.ChannelSettingsMoved
import persona.core.contracts.api.ChannelTarget
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionField
import persona.core.contracts.api.ExtensionItems
import persona.core.contracts.api.ExtensionListing
import persona.core.contracts.api.ExtensionSettingsMoved
import persona.core.contracts.api.HubChannel
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.IntegrationsProjectionApi
import persona.core.contracts.api.IntegrationsScopeUnverifiedException
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.generated.CapabilityCatalog
import persona.core.contracts.generated.CapabilityDetail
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
import persona.core.contracts.generated.TaskManagerID
import persona.core.designsystem.MailAccess
import persona.core.navigation.ExtensionRoute

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en")
class IntegrationsV2StateTest {
    private val res get() = ApplicationProvider.getApplicationContext<Context>().resources

    @Test
    fun integrationsListModelPrioritizesCapabilitiesThenProjectionThenLegacy() = runBlocking {
        var capCalls = 0
        var projCalls = 0
        var legacyChannelCalls = 0

        val capApi = object : CapabilitiesCatalogApi {
            override suspend fun catalog(manager: TaskManagerID, lang: String): CapabilityCatalog {
                capCalls++
                return CapabilityCatalog(emptyList(), emptyList(), 0)
            }
            override suspend fun detail(manager: TaskManagerID, kind: String, id: String, lang: String): CapabilityDetail =
                error("unused")
        }
        val projApi = object : IntegrationsProjectionApi {
            override suspend fun catalog(manager: TaskManagerID): IntegrationCatalog {
                projCalls++
                return IntegrationCatalog(
                    items = listOf(
                        IntegrationCatalogItem(
                            ref = IntegrationRef(IntegrationManagerID(manager.raw), IntegrationKind.Channel, IntegrationResourceID("feishu")),
                            name = "Feishu",
                            origin = IntegrationOrigin.StandaloneChannel,
                            capabilities = listOf(IntegrationFilterCapability.Channels),
                            availability = IntegrationAvailability(IntegrationState.Available),
                        ),
                        IntegrationCatalogItem(
                            ref = IntegrationRef(IntegrationManagerID(manager.raw), IntegrationKind.Extension, IntegrationResourceID("notion")),
                            name = "Notion",
                            origin = IntegrationOrigin.InstalledExtension,
                            capabilities = listOf(IntegrationFilterCapability.Data, IntegrationFilterCapability.Tools),
                            availability = IntegrationAvailability(IntegrationState.Unavailable, IntegrationReason.RuntimeError),
                        ),
                    ),
                    counts = IntegrationCounts(all = 2, channels = 1, data = 1, tools = 1),
                    availability = listOf(
                        IntegrationSourceAvailability(
                            source = IntegrationSource.Subscriptions,
                            availability = IntegrationAvailability(IntegrationState.Unavailable, IntegrationReason.ReadFailed),
                        ),
                    ),
                )
            }
            override suspend fun detail(manager: TaskManagerID, kind: IntegrationKind, id: String): IntegrationDetail = error("unused")
        }
        val channelsApi = object : ChannelManagement {
            override val available = MutableStateFlow(true)
            override suspend fun channels(): List<HubChannel> {
                legacyChannelCalls++
                return listOf(HubChannel("wechat", "WeChat", "im", "plugin", installed = true, enabled = true, state = "connected"))
            }
            override suspend fun channel(id: String) = error("unused")
            override suspend fun update(id: String, change: ChannelChange) = error("unused")
            override suspend fun bind(id: String, step: String?, values: Map<String, String>?) = BindPrompt(done = true)
            override suspend fun unbind(id: String) = error("unused")
            override suspend fun test(id: String) = Unit
        }

        val model = IntegrationsListModel(
            channelsApi = channelsApi,
            extensionsApi = null,
            connectorsApi = null,
            assistantRepo = null,
            capabilitiesApi = capApi,
            projectionApi = projApi,
        )

        val roster = ManagerRoster(
            defaultId = "assistant",
            managers = listOf(
                HubManager("cap-mgr", "Cap", online = true, capabilitiesCatalogV1 = true, integrationsProjectionV1 = true),
                HubManager("proj-mgr", "Proj", online = true, capabilitiesCatalogV1 = false, integrationsProjectionV1 = true),
                HubManager("old-mgr", "Old", online = true, capabilitiesCatalogV1 = false, integrationsProjectionV1 = false),
            ),
        )

        // 1. capabilities_catalog_v1 wins over integrations_projection_v1.
        model.load(
            channelsAvailable = true,
            extensionsAvailable = false,
            mailAccess = MailAccess.StoredOnly,
            larkChats = false,
            assistant = CurrentAssistant(roster, AssistantManagerChoice.Choice(manager = "cap-mgr", defaultId = "assistant")),
        )
        assertEquals(1, capCalls)
        assertEquals(0, projCalls)
        assertTrue(model.state.value.usesServerCapabilities)
        assertFalse(model.state.value.usesIntegrationsProjection)

        // 2. integrations_projection_v1 is consumed when capabilities_catalog_v1 is absent.
        model.load(
            channelsAvailable = true,
            extensionsAvailable = false,
            mailAccess = MailAccess.StoredOnly,
            larkChats = false,
            assistant = CurrentAssistant(roster, AssistantManagerChoice.Choice(manager = "proj-mgr", defaultId = "assistant")),
        )
        assertEquals(1, projCalls)
        assertEquals(0, legacyChannelCalls)
        assertTrue(model.state.value.usesIntegrationsProjection)
        assertFalse(model.state.value.usesServerCapabilities)
        val snapshot = buildIntegrationProjectionCatalog(res, model.state.value.projectionCatalog!!, "proj-mgr", "assistant")
        assertEquals(2, snapshot.count(IntegrationFilter.All))
        assertEquals(1, snapshot.count(IntegrationFilter.Channels))
        assertEquals(1, snapshot.count(IntegrationFilter.Data))
        assertEquals(1, snapshot.count(IntegrationFilter.Tools))
        assertEquals(1, snapshot.attentionCount)
        assertEquals(1, snapshot.degradedSources.size)
        val notionEntry = snapshot.items.first { it.title == "Notion" }
        assertEquals(IntegrationGroup.Attention, notionEntry.group)
        assertEquals(IntegrationDestination.Extension("notion", "proj-mgr"), notionEntry.destination)

        // 3. Legacy hub falls back cleanly without projection or capabilities flags.
        model.load(
            channelsAvailable = true,
            extensionsAvailable = false,
            mailAccess = MailAccess.StoredOnly,
            larkChats = false,
            assistant = CurrentAssistant(roster, AssistantManagerChoice.Choice(manager = "old-mgr", defaultId = "assistant")),
        )
        assertEquals(1, legacyChannelCalls)
        assertFalse(model.state.value.usesIntegrationsProjection)
        assertEquals("wechat", model.state.value.channels.single().id)
    }

    @Test
    fun integrationsProjectionErrorDoesNotFallBackToLegacy() = runBlocking {
        var legacyCalls = 0
        val failingProjApi = object : IntegrationsProjectionApi {
            override suspend fun catalog(manager: TaskManagerID): IntegrationCatalog =
                throw IntegrationsScopeUnverifiedException("foreign owner")
            override suspend fun detail(manager: TaskManagerID, kind: IntegrationKind, id: String): IntegrationDetail = error("unused")
        }
        val channelsApi = object : ChannelManagement {
            override val available = MutableStateFlow(true)
            override suspend fun channels(): List<HubChannel> {
                legacyCalls++
                return emptyList()
            }
            override suspend fun channel(id: String) = error("unused")
            override suspend fun update(id: String, change: ChannelChange) = error("unused")
            override suspend fun bind(id: String, step: String?, values: Map<String, String>?) = BindPrompt(done = true)
            override suspend fun unbind(id: String) = error("unused")
            override suspend fun test(id: String) = Unit
        }
        val model = IntegrationsListModel(channelsApi, null, null, null, null, failingProjApi)
        val roster = ManagerRoster(
            defaultId = "assistant",
            managers = listOf(HubManager("work", "Work", online = true, integrationsProjectionV1 = true)),
        )
        model.load(
            channelsAvailable = true,
            extensionsAvailable = false,
            mailAccess = MailAccess.StoredOnly,
            larkChats = false,
            assistant = CurrentAssistant(roster, AssistantManagerChoice.Choice(manager = "work", defaultId = "assistant")),
        )
        assertEquals(0, legacyCalls)
        assertTrue(model.state.value.usesIntegrationsProjection)
        assertTrue(model.state.value.projectionError is IntegrationsScopeUnverifiedException)
        assertNull(model.state.value.projectionCatalog)
    }

    @Test
    fun channelModelPreservesDraftOn409SettingsMovedAndRecoversCleanly() = runBlocking {
        val updates = mutableListOf<ChannelChange>()
        var serverDetail = ChannelDetail(
            HubChannel(
                id = "feishu",
                name = "Feishu",
                kind = "im",
                source = "builtin",
                installed = true,
                enabled = true,
                state = "connected",
                target = ChannelTarget.Main,
                revision = "rev-1",
                features = listOf(ChannelFeature("pushes", "Forward pushes", on = false)),
            ),
        )
        var rejectNextWithConflict = true
        val api = object : ChannelManagement {
            override val available = flowOf(true)
            override suspend fun channels() = listOf(serverDetail.channel)
            override suspend fun channel(id: String) = serverDetail
            override suspend fun update(id: String, change: ChannelChange): ChannelDetail {
                updates += change
                if (rejectNextWithConflict) {
                    rejectNextWithConflict = false
                    // Simulate another client updating the channel meanwhile.
                    serverDetail = serverDetail.copy(
                        channel = serverDetail.channel.copy(
                            revision = "rev-2",
                            features = listOf(ChannelFeature("pushes", "Forward pushes", on = true)),
                        ),
                    )
                    throw ChannelSettingsMoved("Changed elsewhere")
                }
                assertEquals("rev-2", change.expectedRevision)
                serverDetail = serverDetail.copy(
                    channel = serverDetail.channel.copy(
                        enabled = change.enabled ?: serverDetail.channel.enabled,
                        target = change.target ?: serverDetail.channel.target,
                        revision = "rev-3",
                    ),
                )
                return serverDetail
            }
            override suspend fun bind(id: String, step: String?, values: Map<String, String>?) = BindPrompt(done = true)
            override suspend fun unbind(id: String) = serverDetail
            override suspend fun test(id: String) = Unit
        }

        val model = ChannelModel(api, "feishu")
        model.load()
        assertEquals("rev-1", model.state.value.detail?.revision)

        // User changes target to New -> server returns 409 settings_moved.
        assertFalse(model.setTarget(ChannelTarget.New))
        assertEquals("rev-1", updates.single().expectedRevision)
        assertNotNull(model.state.value.conflict)
        assertEquals(ChannelTarget.New, model.state.value.effectiveTarget)
        assertNull(model.state.value.error)

        // Reload keeping draft fetches rev-2 while keeping user's draft target = New!
        assertTrue(model.reloadKeepingDraft())
        assertEquals("rev-2", model.state.value.detail?.revision)
        assertTrue(model.state.value.conflict!!.latestLoaded)
        assertEquals(ChannelTarget.New, model.state.value.effectiveTarget)

        // Apply draft to latest sends expected_revision = rev-2 and clears conflict!
        assertTrue(model.applyDraftToLatest())
        assertEquals("rev-2", updates.last().expectedRevision)
        assertEquals(ChannelTarget.New, updates.last().target)
        assertNull(model.state.value.conflict)
        assertEquals("rev-3", model.state.value.detail?.revision)

        // Also test discardDraftAndReload path.
        rejectNextWithConflict = true
        assertFalse(model.setEnabled(false))
        assertEquals(false, model.state.value.effectiveEnabled)
        assertNotNull(model.state.value.conflict)
        assertTrue(model.discardDraftAndReload())
        assertNull(model.state.value.conflict)
        assertEquals(true, model.state.value.effectiveEnabled)

        // Verify both settings/extensions/<id> and settings/plugins/<id> resolve with manager.
        assertEquals(ExtensionRoute("wechat", manager = "work"), ChannelText.settingsDestination("settings/extensions/wechat", "work"))
        assertEquals(ExtensionRoute("wechat", manager = "work"), ChannelText.settingsDestination("settings/plugins/wechat", "work"))
    }

    @Test
    fun extensionModelPreservesDraftRebasesAndRecoversAfter409SettingsMoved() = runBlocking {
        val sentRevisions = mutableListOf<String?>()
        val sentConfigs = mutableListOf<JsonObject>()
        var serverDetail = ExtensionDetail(
            extension = HubExtension(id = "sync", name = "Sync", kind = "api", status = "running", source = "installed", enabled = true),
            form = listOf(
                ExtensionField(name = "endpoint", type = "string", title = "Endpoint"),
                ExtensionField(name = "interval", type = "integer", title = "Interval"),
                ExtensionField(name = "machines", type = "array", title = "Machines", items = ExtensionItems(format = "machine")),
            ),
            config = JsonObject(
                mapOf(
                    "endpoint" to JsonPrimitive("https://old.example.com"),
                    "interval" to JsonPrimitive(10),
                ),
            ),
            revision = "ext-rev-1",
        )
        var failNextSave = true
        val api = object : ExtensionApiStub() {
            override suspend fun extension(id: String) = serverDetail
            override suspend fun setConfig(id: String, config: JsonObject, expectedRevision: String?): ExtensionDetail {
                sentRevisions += expectedRevision
                sentConfigs += config
                if (failNextSave) {
                    failNextSave = false
                    val remoteConfig = JsonObject(
                        mapOf(
                            "endpoint" to JsonPrimitive("https://other.example.com"),
                            "interval" to JsonPrimitive(30),
                        ),
                    )
                    serverDetail = serverDetail.copy(config = remoteConfig, revision = "ext-rev-2")
                    throw ExtensionSettingsMoved("Settings moved", currentRevision = "ext-rev-2", currentConfig = remoteConfig)
                }
                assertEquals("ext-rev-2", expectedRevision)
                serverDetail = serverDetail.copy(config = config, revision = "ext-rev-3")
                return serverDetail
            }
            override suspend fun setConfigPreservingEntries(id: String, config: JsonObject, expectedRevision: String?): ExtensionDetail {
                sentRevisions += expectedRevision
                if (failNextSave) {
                    failNextSave = false
                    throw ExtensionSettingsMoved("Settings moved", currentRevision = null, currentConfig = null)
                }
                serverDetail = serverDetail.copy(config = config, revision = "ext-rev-4")
                return serverDetail
            }
        }

        val model = ExtensionModel(api, "sync", res)
        model.load()
        assertEquals("ext-rev-1", model.state.value.detail?.revision)

        // User edits endpoint only -> server concurrently updates interval=30 & endpoint=other.
        model.edit(listOf("endpoint"), JsonPrimitive("https://mine.example.com"))
        assertFalse(model.save())
        assertEquals("ext-rev-1", sentRevisions.single())
        assertNotNull(model.state.value.configConflict)
        assertTrue(model.state.value.configConflict!!.latestLoaded)
        // User's edited endpoint is 100% preserved, while untouched interval picked up remote 30!
        assertEquals(JsonPrimitive("https://mine.example.com"), model.state.value.value(listOf("endpoint")))
        assertEquals(JsonPrimitive(30), model.state.value.value(listOf("interval")))
        assertNull(model.state.value.error)

        // Apply draft to latest submits with expected_revision = ext-rev-2 and clears conflict.
        assertTrue(model.applyDraftToLatest())
        assertEquals("ext-rev-2", sentRevisions.last())
        assertEquals(JsonPrimitive("https://mine.example.com"), sentConfigs.last()["endpoint"])
        assertEquals(JsonPrimitive(30), sentConfigs.last()["interval"])
        assertNull(model.state.value.configConflict)
        assertEquals("ext-rev-3", model.state.value.detail?.revision)

        // Immediate machine toggle encountering bare 409 (no current snapshot) keeps toggle and recovers via reload+apply.
        failNextSave = true
        assertFalse(model.saveNow(listOf("machines"), JsonArray(listOf(JsonPrimitive("mac-1")))))
        assertNotNull(model.state.value.configConflict)
        assertFalse(model.state.value.configConflict!!.latestLoaded)
        assertEquals(JsonArray(listOf(JsonPrimitive("mac-1"))), model.state.value.value(listOf("machines")))

        // Discard draft adopts latest server config and clears conflict.
        assertTrue(model.discardDraftAndUseLatest())
        assertNull(model.state.value.configConflict)
        assertNull(model.state.value.value(listOf("machines")))
    }

    @Test
    fun extensionModelRevisionOnly409FetchesAndRebasesBeforeApplySaveAndSaveNow() = runBlocking {
        var fetchCalls = 0
        val sentRevisions = mutableListOf<String?>()
        val sentConfigs = mutableListOf<JsonObject>()
        val sentPreservingConfigs = mutableListOf<JsonObject>()
        var serverDetail = ExtensionDetail(
            extension = HubExtension(id = "sync", name = "Sync", kind = "api", status = "running", source = "installed", enabled = true),
            form = listOf(
                ExtensionField(name = "endpoint", type = "string", title = "Endpoint"),
                ExtensionField(name = "interval", type = "integer", title = "Interval"),
                ExtensionField(name = "machines", type = "array", title = "Machines", items = ExtensionItems(format = "machine")),
            ),
            config = JsonObject(
                mapOf(
                    "endpoint" to JsonPrimitive("https://old.example.com"),
                    "interval" to JsonPrimitive(10),
                ),
            ),
            revision = "ext-rev-1",
        )
        var nextConflictRemoteInterval: Int? = null
        var nextConflictRevision: String? = null
        val api = object : ExtensionApiStub() {
            override suspend fun extension(id: String): ExtensionDetail {
                fetchCalls++
                return serverDetail
            }
            override suspend fun setConfig(id: String, config: JsonObject, expectedRevision: String?): ExtensionDetail {
                sentRevisions += expectedRevision
                sentConfigs += config
                val conflictRev = nextConflictRevision
                val remoteInterval = nextConflictRemoteInterval
                if (conflictRev != null && remoteInterval != null) {
                    nextConflictRevision = null
                    nextConflictRemoteInterval = null
                    serverDetail = serverDetail.copy(
                        config = JsonObject(serverDetail.config + ("interval" to JsonPrimitive(remoteInterval))),
                        revision = conflictRev,
                    )
                    // Revision-only 409: currentConfig is intentionally null.
                    throw ExtensionSettingsMoved("Settings moved", currentRevision = conflictRev, currentConfig = null)
                }
                assertEquals(serverDetail.revision, expectedRevision)
                serverDetail = serverDetail.copy(config = config, revision = "${expectedRevision}-saved")
                return serverDetail
            }
            override suspend fun setConfigPreservingEntries(id: String, config: JsonObject, expectedRevision: String?): ExtensionDetail {
                sentRevisions += expectedRevision
                sentPreservingConfigs += config
                assertEquals(serverDetail.revision, expectedRevision)
                serverDetail = serverDetail.copy(config = config, revision = "${expectedRevision}-saved")
                return serverDetail
            }
        }

        val model = ExtensionModel(api, "sync", res)
        model.load()
        assertEquals(1, fetchCalls)

        // (a) Revision-only 409 -> latestLoaded MUST be false; applyDraftToLatest() fetches & rebases first.
        nextConflictRevision = "ext-rev-2"
        nextConflictRemoteInterval = 45
        model.edit(listOf("endpoint"), JsonPrimitive("https://mine.example.com"))
        assertFalse(model.save())
        val conflictA = model.state.value.configConflict
        assertNotNull(conflictA)
        assertFalse(conflictA!!.latestLoaded)
        assertEquals("ext-rev-2", conflictA.latestRevision)
        assertNull(conflictA.latestConfig)
        assertEquals("ext-rev-1", model.state.value.detail?.revision)

        assertTrue(model.applyDraftToLatest())
        assertEquals(2, fetchCalls)
        assertEquals("ext-rev-2", sentRevisions.last())
        assertEquals(JsonPrimitive("https://mine.example.com"), sentConfigs.last()["endpoint"])
        assertEquals(JsonPrimitive(45), sentConfigs.last()["interval"])
        assertNull(model.state.value.configConflict)

        // (b) Revision-only 409 -> explicit save() ALSO fetches & rebases before submitting full draft.
        nextConflictRevision = "ext-rev-4"
        nextConflictRemoteInterval = 90
        model.edit(listOf("endpoint"), JsonPrimitive("https://mine-v2.example.com"))
        assertFalse(model.save())
        val conflictB = model.state.value.configConflict
        assertNotNull(conflictB)
        assertFalse(conflictB!!.latestLoaded)

        assertTrue(model.save())
        assertEquals(3, fetchCalls)
        assertEquals("ext-rev-4", sentRevisions.last())
        assertEquals(JsonPrimitive("https://mine-v2.example.com"), sentConfigs.last()["endpoint"])
        assertEquals(JsonPrimitive(90), sentConfigs.last()["interval"])
        assertNull(model.state.value.configConflict)

        // (c) Revision-only 409 -> saveNow() fetches & rebases first so remote interval=120 is not clobbered.
        nextConflictRevision = "ext-rev-6"
        nextConflictRemoteInterval = 120
        model.edit(listOf("endpoint"), JsonPrimitive("https://mine-v3.example.com"))
        assertFalse(model.save())
        assertFalse(model.state.value.configConflict!!.latestLoaded)

        val macList = JsonArray(listOf(JsonPrimitive("mac-2")))
        assertTrue(model.saveNow(listOf("machines"), macList))
        assertEquals(4, fetchCalls)
        assertEquals("ext-rev-6", sentRevisions.last())
        assertEquals(JsonPrimitive(120), sentPreservingConfigs.last()["interval"])
        assertEquals(macList, sentPreservingConfigs.last()["machines"])
        assertEquals(JsonPrimitive("https://mine-v3.example.com"), model.state.value.value(listOf("endpoint")))
        assertNull(model.state.value.configConflict)
    }

    @Test
    fun channelModelDoesNotBlindWriteFurtherEditsWhileConflictIsUnresolved() = runBlocking {
        val updates = mutableListOf<ChannelChange>()
        var serverDetail = ChannelDetail(
            HubChannel(
                id = "feishu",
                name = "Feishu",
                kind = "im",
                source = "builtin",
                installed = true,
                enabled = true,
                state = "connected",
                target = ChannelTarget.Main,
                revision = "rev-1",
                features = listOf(ChannelFeature("pushes", "Forward pushes", on = false)),
            ),
        )
        var rejectFirst = true
        val api = object : ChannelManagement {
            override val available = flowOf(true)
            override suspend fun channels() = listOf(serverDetail.channel)
            override suspend fun channel(id: String) = serverDetail
            override suspend fun update(id: String, change: ChannelChange): ChannelDetail {
                updates += change
                if (rejectFirst) {
                    rejectFirst = false
                    serverDetail = serverDetail.copy(channel = serverDetail.channel.copy(revision = "rev-2"))
                    // Server supplies currentRevision on 409, but client has not loaded latestDetail yet.
                    throw ChannelSettingsMoved("Changed elsewhere", currentRevision = "rev-2")
                }
                assertEquals("rev-2", change.expectedRevision)
                serverDetail = serverDetail.copy(
                    channel = serverDetail.channel.copy(
                        enabled = change.enabled ?: serverDetail.channel.enabled,
                        target = change.target ?: serverDetail.channel.target,
                        revision = "rev-3",
                    ),
                )
                return serverDetail
            }
            override suspend fun bind(id: String, step: String?, values: Map<String, String>?) = BindPrompt(done = true)
            override suspend fun unbind(id: String) = serverDetail
            override suspend fun test(id: String) = Unit
        }

        val model = ChannelModel(api, "feishu")
        model.load()

        // First edit hits 409 with currentRevision="rev-2" and latestDetail=null.
        assertFalse(model.setTarget(ChannelTarget.New))
        assertEquals(1, updates.size)
        val initialConflict = model.state.value.conflict
        assertNotNull(initialConflict)
        assertEquals("rev-2", initialConflict!!.currentRevision)
        assertNull(initialConflict.latestDetail)

        // Further edits while in conflict MUST accumulate locally without sending api.update().
        assertFalse(model.setEnabled(false))
        assertFalse(model.setFeature("pushes", true))
        assertEquals(1, updates.size)
        val mergedConflict = model.state.value.conflict
        assertNotNull(mergedConflict)
        assertEquals(ChannelTarget.New, mergedConflict!!.pendingChange.target)
        assertEquals(false, mergedConflict.pendingChange.enabled)
        assertEquals(true, mergedConflict.pendingChange.features["pushes"])
        assertEquals(false, model.state.value.effectiveEnabled)
        assertEquals(ChannelTarget.New, model.state.value.effectiveTarget)
        assertTrue(model.state.value.effectiveFeatureOn(ChannelFeature("pushes", "Forward pushes", on = false)))

        // Only explicit recovery action submits the combined draft against rev-2.
        assertTrue(model.applyDraftToLatest())
        assertEquals(2, updates.size)
        assertEquals("rev-2", updates.last().expectedRevision)
        assertEquals(ChannelTarget.New, updates.last().target)
        assertEquals(false, updates.last().enabled)
        assertEquals(mapOf("pushes" to true), updates.last().features)
        assertNull(model.state.value.conflict)
        assertEquals("rev-3", model.state.value.detail?.revision)
    }

    @Test
    fun targetOptionsSelectsEffectiveDraftTargetAndKeepsUnlistedDraftConversation() {
        val baseChannel = HubChannel(
            id = "feishu",
            name = "Feishu",
            kind = "im",
            source = "builtin",
            installed = true,
            enabled = true,
            state = "connected",
            target = ChannelTarget.Main,
            revision = "rev-1",
        )
        val detailMain = ChannelDetail(baseChannel)

        // When a draft changes target to New while detail still says Main, New must be selected.
        val newOptions = targetOptions(detailMain, emptyList(), selectedTarget = ChannelTarget.New)
        assertFalse(newOptions.first { it.target == ChannelTarget.Main }.selected)
        assertTrue(newOptions.first { it.target == ChannelTarget.New }.selected)

        // When a draft picks an unlisted conversation different from the server's conversation,
        // both remain present and only the draft conversation is marked selected.
        val serverConv = ChannelTarget.conversation("m-server", "s-server").copy(title = "Server Chat")
        val draftConv = ChannelTarget.conversation("m-draft", "s-draft").copy(title = "Draft Chat")
        val convOptions = targetOptions(
            detail = ChannelDetail(baseChannel.copy(target = serverConv)),
            assistant = emptyList(),
            selectedTarget = draftConv,
        )
        val draftOption = convOptions.firstOrNull { it.target == ChannelTarget.conversation("m-draft", "s-draft") }
        val serverOption = convOptions.firstOrNull { it.target == ChannelTarget.conversation("m-server", "s-server") }
        assertNotNull(draftOption)
        assertNotNull(serverOption)
        assertEquals("Draft Chat", draftOption!!.label)
        assertTrue(draftOption.selected)
        assertEquals("Server Chat", serverOption!!.label)
        assertFalse(serverOption.selected)
        assertFalse(convOptions.first { it.target == ChannelTarget.Main }.selected)
        assertFalse(convOptions.first { it.target == ChannelTarget.New }.selected)
    }
}
