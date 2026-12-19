package persona.feature.settings

import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextClearance
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingLookup
import persona.core.contracts.api.ExternalBindingMatch
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPolicyBatchReadResponse
import persona.core.contracts.api.ExternalPolicyOrigin
import persona.core.contracts.api.ExternalPolicyProvenance
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalScopedPolicy
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryPage
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import java.time.Instant
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.ExternalTodoView
import persona.core.contracts.api.LarkAccount
import persona.core.contracts.api.LarkAccounts
import persona.core.contracts.api.LarkStatus
import persona.core.designsystem.PersonaTheme
import persona.core.domain.externalsources.ExternalSourcesDraft
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1800dp-xhdpi")
class ExternalSourcesSettingsUiTest {
    @get:Rule val rule = createComposeRule()

    private fun textInput(tag: String) =
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag(tag)), useUnmergedTree = true)

    private class FakeExternalSourcesApi(
        val bindings: MutableList<ExternalBinding> = mutableListOf(),
        val policies: MutableMap<String, ExternalPolicy> = mutableMapOf(),
        var directionsList: List<ExternalDirectionInfo> = listOf(
            ExternalDirectionInfo(id = "dir-1", name = "Product launch"),
        ),
        var todosList: List<ExternalTodoInfo> = listOf(
            ExternalTodoInfo(id = "todo-1", title = "Review onboarding", directionId = "dir-1"),
        ),
        var activeSummaryBindings: List<ExternalBindingMatch> = emptyList(),
        var finishedSummaryBindings: List<ExternalBindingMatch> = emptyList(),
        var lookupMatches: List<ExternalBindingMatch> = emptyList(),
        var unsupported: Boolean = false,
        var failSummaryOnce: Boolean = false,
    ) : ExternalSourcesApi {
        val savedBindings = mutableListOf<Pair<String?, ExternalBindingInput>>()
        val deletedIds = mutableListOf<String>()
        val savedPolicies = mutableListOf<Pair<ExternalRef, ExternalPolicy>>()
        val readPolicyRefs = mutableListOf<ExternalRef>()
        val readBatchRefs = mutableListOf<List<ExternalRef>>()
        var summaryCalls = 0

        private fun checkUnsupported() {
            if (unsupported) throw HubFailure(HubError.Server, "not found", status = 404, code = "not_found")
        }

        override suspend fun listBindings(
            targetKind: String?,
            targetId: String?,
            provider: String?,
            externalRef: ExternalRef?,
        ): List<ExternalBinding> {
            checkUnsupported()
            return bindings.filter { b ->
                (targetKind == null || b.targetKind == targetKind) &&
                    (targetId == null || b.targetId == targetId) &&
                    (provider == null || b.externalRef.provider == provider)
            }
        }

        override suspend fun saveBinding(input: ExternalBindingInput, id: String?): ExternalBinding {
            checkUnsupported()
            savedBindings.add(id to input)
            val saved = ExternalBinding(
                id = id ?: "b-${bindings.size + 1}",
                externalRef = input.externalRef,
                targetKind = input.targetKind,
                targetId = input.targetId,
                policy = input.policy,
            )
            bindings.removeAll { it.id == saved.id }
            bindings.add(saved)
            return saved
        }

        override suspend fun deleteBinding(id: String) {
            checkUnsupported()
            deletedIds.add(id)
            bindings.removeAll { it.id == id }
        }

        override suspend fun lookupBindings(externalRef: ExternalRef): ExternalBindingLookup {
            checkUnsupported()
            return ExternalBindingLookup(path = listOf(externalRef), matches = lookupMatches)
        }

        override suspend fun bindingSummary(
            provider: String?,
            channel: String?,
            range: ExternalSummaryRange,
            window: ExternalSummaryWindow?,
        ): ExternalBindingSummary {
            summaryCalls++
            checkUnsupported()
            if (failSummaryOnce && summaryCalls == 1) {
                throw HubFailure(HubError.Timeout, "timeout")
            }
            val list = when (range) {
                ExternalSummaryRange.Finished -> finishedSummaryBindings
                ExternalSummaryRange.All -> activeSummaryBindings + finishedSummaryBindings
                ExternalSummaryRange.Active -> activeSummaryBindings
            }
            val limit = window?.limit ?: list.size.coerceAtLeast(1)
            val offset = window?.offset ?: 0
            val slice = list.drop(offset).take(limit)
            return ExternalBindingSummary(
                bindings = slice,
                omittedDoneCount = if (range == ExternalSummaryRange.Active) finishedSummaryBindings.size else 0,
                totalCount = list.size,
                doneOnlySupported = true,
                page = ExternalSummaryPage(limit = limit, offset = offset, total = list.size, hasMore = offset + slice.size < list.size),
            )
        }

        override suspend fun readPolicy(externalRef: ExternalRef): ExternalScopedPolicy {
            checkUnsupported()
            readPolicyRefs.add(externalRef)
            val policy = policies[ExternalSourcesDraft.refKey(externalRef)] ?: ExternalPolicy()
            return ExternalScopedPolicy(externalRef = externalRef, policy = policy)
        }

        override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>): ExternalPolicyBatchReadResponse {
            checkUnsupported()
            readBatchRefs.add(externalRefs)
            return ExternalPolicyBatchReadResponse(
                policies = externalRefs.map { ref ->
                    ExternalScopedPolicy(ref, policies[ExternalSourcesDraft.refKey(ref)] ?: ExternalPolicy())
                },
            )
        }

        override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy): ExternalScopedPolicy {
            checkUnsupported()
            savedPolicies.add(externalRef to policy)
            policies[ExternalSourcesDraft.refKey(externalRef)] = policy
            return ExternalScopedPolicy(externalRef, policy)
        }

        override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?): ExternalEffectivePolicy {
            checkUnsupported()
            return ExternalEffectivePolicy(
                externalRef = externalRef,
                policy = ExternalPolicy(mode = "digest", digestIntervalMinutes = 60, actionRole = "fyi", newItemPolicy = "ask_owner"),
                provenance = ExternalPolicyProvenance(
                    mode = ExternalPolicyOrigin("channel"),
                    digestIntervalMinutes = ExternalPolicyOrigin("channel"),
                    actionRole = ExternalPolicyOrigin("default"),
                    newItemPolicy = ExternalPolicyOrigin("default"),
                ),
            )
        }

        override suspend fun directions(): List<ExternalDirectionInfo> {
            checkUnsupported()
            return directionsList
        }

        override suspend fun todos(): List<ExternalTodoInfo> {
            checkUnsupported()
            return todosList
        }
    }

    @Test fun rendersChannelDefaultsConnectedWorkPaginationAndDrillsIntoDirectionDetail() {
        val chatRef = ExternalRef("lark", "2", ExternalNode("chat", "oc_work"))
        val active = (1..7).map { idx ->
            ExternalBindingMatch(
                externalRef = ExternalRef("lark", "2", ExternalNode("chat", "oc_$idx")),
                targetKind = if (idx == 1) "direction" else "todo",
                targetId = if (idx == 1) "dir-1" else "todo-$idx",
                source = "explicit",
                bindingId = "b-$idx",
                targetTitle = if (idx == 1) "Product launch" else "Task $idx",
                targetStatus = "open",
            )
        }
        val finished = listOf(
            ExternalBindingMatch(
                externalRef = ExternalRef("github", container = ExternalNode("repository", "example/web"), item = ExternalNode("pull_request", "7")),
                targetKind = "todo",
                targetId = "todo-done",
                source = "repository_link",
                repositoryRole = "delivery",
                targetTitle = "Merged PR",
                targetDone = true,
                targetStatus = "completed",
            ),
        )
        val api = FakeExternalSourcesApi(
            bindings = mutableListOf(ExternalBinding("b-1", chatRef, "direction", "dir-1", ExternalPolicy(mode = "realtime"))),
            policies = mutableMapOf(
                ExternalSourcesDraft.refKey(ExternalRef("github")) to ExternalPolicy(mode = "digest", digestIntervalMinutes = 60, actionRole = "fyi"),
            ),
            activeSummaryBindings = active,
            finishedSummaryBindings = finished,
        )

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ExternalSourcesSettingsPage(api = api, onBack = {})
            }
        }
        rule.waitForIdle()

        // Channel defaults summary displays formatted digest summary for GitHub
        rule.onNodeWithText("Send a digest (every 60 min) · For information only").assertExists()
        // Initially 5 active items visible; 6th item hidden until Show 2 more is tapped
        rule.onNodeWithText("Task 5").assertExists()
        assertEquals(0, rule.onAllNodesWithText("Task 6").fetchSemanticsNodes().size)
        rule.onNodeWithTag("connected-work-show-more").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Task 6").assertExists()
        rule.onNodeWithText("Task 7").assertExists()

        // Toggle finished work to inspect completed repository-link item
        rule.onNodeWithTag("connected-work-toggle-finished").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Merged PR").assertExists()
        rule.onNodeWithText("Completed").assertExists()
        rule.onNodeWithText("Repository link").assertExists()

        // Drill into DirectionDetailPage and disconnect binding
        rule.onAllNodesWithText("Product launch")[0].performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("direction-detail-page").assertExists()
        rule.onNodeWithText("Review onboarding").assertExists()
        rule.onNodeWithTag("ext-src-conn-row-b-1").assertExists()
        rule.onNodeWithText("Disconnect").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Disconnect this source?").assertExists()
        rule.onAllNodesWithText("Disconnect")[1].performClick()
        rule.waitForIdle()
        assertEquals(listOf("b-1"), api.deletedIds)
        rule.onNodeWithText("No source connections yet").assertExists()
    }

    @Test fun channelDefaultsDialogValidatesSavesAndRefreshesSummary() {
        val api = FakeExternalSourcesApi()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ExternalSourcesSettingsPage(api = api, onBack = {})
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("ext-policy-row-github").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("channel-defaults-dialog").assertExists()
        rule.onNodeWithTag("channel-defaults-save").assertIsNotEnabled()

        // Pick digest mode and enter an out-of-range interval -> error shown & Save stays disabled
        rule.onNodeWithText("Send a digest").performClick()
        rule.waitForIdle()
        textInput("ext-src-interval-input").performTextInput("525601")
        rule.waitForIdle()
        rule.onNodeWithTag("channel-defaults-error").assertExists()
        rule.onNodeWithTag("channel-defaults-save").assertIsNotEnabled()

        // Fix interval to 30 -> Save enables and persists policy
        textInput("ext-src-interval-input").performTextClearance()
        textInput("ext-src-interval-input").performTextInput("30")
        rule.waitForIdle()
        rule.onNodeWithTag("channel-defaults-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(1, api.savedPolicies.size)
        assertEquals("github", api.savedPolicies[0].first.provider)
        assertEquals(ExternalPolicy(mode = "digest", digestIntervalMinutes = 30), api.savedPolicies[0].second)
        rule.onNodeWithText("Send a digest (every 30 min)").assertExists()
    }

    @Test fun bindingDialogDetectsDuplicatesShowsInheritedProvenanceAndSavesNewBinding() {
        val dupRef = ExternalRef("lark", "2", ExternalNode("chat", "oc_dup"))
        val api = FakeExternalSourcesApi(
            lookupMatches = listOf(
                ExternalBindingMatch(dupRef, "direction", "dir-1", source = "explicit", bindingId = "b-existing"),
            ),
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ExternalSourcesSettingsPage(api = api, onBack = {})
            }
        }
        rule.waitForIdle()

        rule.onNodeWithContentDescription("Connect external source").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("binding-editor-dialog").assertExists()

        // Fill provider=lark, channel=2, scope=container, containerId=oc_dup
        textInput("ext-src-provider-input").performTextInput("lark")
        textInput("ext-src-channel-input").performTextInput("2")
        rule.onNodeWithText("Entire chat").performClick()
        rule.waitForIdle()
        textInput("ext-src-container-id").performTextInput("oc_dup")
        rule.waitForIdle()

        // Pick destination direction -> duplicate warning blocks Save
        rule.onNodeWithTag("binding-editor-target-picker").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Product launch")[1].performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("binding-editor-error").assertExists()
        rule.onNodeWithTag("binding-editor-save").assertIsNotEnabled()

        // Inherited provenance from effectivePolicy is visible
        rule.onNodeWithText("Send a digest · Channel default").assertExists()

        // Change container id to non-duplicate and save
        textInput("ext-src-container-id").performTextClearance()
        textInput("ext-src-container-id").performTextInput("oc_fresh")
        rule.waitForIdle()
        rule.onNodeWithText("Handle updates").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("binding-editor-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(1, api.savedBindings.size)
        val (_, saved) = api.savedBindings.single()
        assertEquals(ExternalRef("lark", "2", ExternalNode("chat", "oc_fresh")), saved.externalRef)
        assertEquals("direction", saved.targetKind)
        assertEquals("dir-1", saved.targetId)
        assertEquals("owner", saved.policy.actionRole)
    }

    @Test fun handlesUnsupportedHubAndErrorRetryGracefully() {
        val unsupportedApi = FakeExternalSourcesApi(unsupported = true)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ExternalSourcesSettingsPage(api = unsupportedApi, onBack = {})
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("External sources require a newer hub.").assertExists()
    }

    @Test fun retriesConnectedWorkAfterTransientError() {
        val api = FakeExternalSourcesApi(
            failSummaryOnce = true,
            activeSummaryBindings = listOf(
                ExternalBindingMatch(ExternalRef("github"), "direction", "dir-1", source = "explicit", bindingId = "b-1", targetTitle = "Recovered work"),
            ),
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ExternalSourcesSettingsPage(api = api, onBack = {})
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Retry").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Recovered work").assertExists()
        assertTrue(api.summaryCalls >= 2)
    }

    @Test fun settingsServicesForAssistantScopesExternalSourcesToSelectedManager() {
        val requestedManagers = mutableListOf<String?>()
        val fake = object : ExternalSourcesApi {
            override fun forManager(manager: String?): ExternalSourcesApi {
                requestedManagers += manager
                return this
            }
            override suspend fun listBindings(targetKind: String?, targetId: String?, provider: String?, externalRef: ExternalRef?) = emptyList<ExternalBinding>()
            override suspend fun saveBinding(input: ExternalBindingInput, id: String?) = error("unused")
            override suspend fun deleteBinding(id: String) = Unit
            override suspend fun lookupBindings(externalRef: ExternalRef) = ExternalBindingLookup()
            override suspend fun bindingSummary(provider: String?, channel: String?, range: ExternalSummaryRange, window: ExternalSummaryWindow?) = ExternalBindingSummary()
            override suspend fun readPolicy(externalRef: ExternalRef) = ExternalScopedPolicy(externalRef)
            override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>) = ExternalPolicyBatchReadResponse()
            override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy) = ExternalScopedPolicy(externalRef, policy)
            override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?) = ExternalEffectivePolicy(externalRef)
            override suspend fun directions() = emptyList<ExternalDirectionInfo>()
        }
        val base = SettingsServices(
            pairing = object : persona.core.contracts.api.PairingService {
                override val isPaired = kotlinx.coroutines.flow.MutableStateFlow(true)
                override suspend fun pair(request: persona.core.contracts.api.PairingRequest) = Unit
                override suspend fun unpair() = Unit
            },
            connection = object : persona.core.contracts.api.HubConnection {
                override val state = kotlinx.coroutines.flow.MutableStateFlow(persona.core.contracts.api.ConnectionState.Online)
                override val events = kotlinx.coroutines.flow.MutableSharedFlow<persona.core.contracts.ServerEvent>()
                override fun reconnect() = Unit
                override fun send(message: kotlinx.serialization.json.JsonObject) = false
            },
            sessions = object : persona.core.contracts.api.SessionsRepository {
                override val machines = kotlinx.coroutines.flow.MutableStateFlow(emptyList<persona.core.contracts.Machine>())
                override val sessions = kotlinx.coroutines.flow.MutableStateFlow(emptyList<persona.core.contracts.Session>())
                override suspend fun refresh() = Unit
            },
            updates = object : persona.core.contracts.api.AppUpdates {
                override suspend fun check(): persona.core.contracts.api.AppUpdate? = null
            },
            externalSources = fake,
        )
        val roster = persona.core.contracts.api.ManagerRoster(
            listOf(
                persona.core.contracts.api.HubManager("assistant", "Home", online = true, isDefault = true),
                persona.core.contracts.api.HubManager("m-2", "Work", online = true),
            ),
            "assistant",
        )
        val other = persona.core.contracts.api.CurrentAssistant(
            roster,
            persona.core.contracts.api.AssistantManagerChoice.Choice("hub", "m-2", "assistant"),
        )
        base.forAssistant(other)
        assertEquals(listOf("m-2"), requestedManagers)
    }

    @Test fun feishuConnectorMapsDefaultAccountToEmptyChannelAndReadsWritesDefaultPolicy() {
        val api = FakeExternalSourcesApi(
            policies = mutableMapOf(
                ExternalSourcesDraft.refKey(ExternalRef("lark")) to ExternalPolicy(mode = "digest", digestIntervalMinutes = 45),
            ),
        )
        val connectors = object : ConnectorsApiStub() {
            override suspend fun larkStatus() = LarkStatus(configured = true, connected = true, name = "Work Lark")
            override suspend fun larkAccounts() = LarkAccounts(
                accounts = listOf(LarkAccount(id = "1", title = "Work Lark")),
                default = "1",
            )
        }
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                FeishuConnectorPage(
                    connectors = connectors,
                    onBack = {},
                    onAgentModel = {},
                    externalSources = api,
                )
            }
        }
        rule.waitForIdle()

        // Default account (id="1") maps to channel "" (null on wire), never channel "1".
        rule.onNodeWithTag("ext-policy-row-lark").assertExists()
        assertEquals(0, rule.onAllNodesWithTag("ext-policy-row-lark-1").fetchSemanticsNodes().size)
        assertTrue(api.readPolicyRefs.any { it == ExternalRef("lark", null) })
        assertTrue(api.readPolicyRefs.none { it.channel == "1" })
        rule.onNodeWithText("Send a digest (every 45 min)").assertExists()

        // Editing and saving writes under ExternalRef("lark", null).
        rule.onNodeWithTag("ext-policy-row-lark").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("channel-defaults-dialog").assertExists()
        rule.onNodeWithText("Send immediately").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("channel-defaults-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(1, api.savedPolicies.size)
        assertEquals(ExternalRef("lark", null), api.savedPolicies[0].first)
        assertEquals("realtime", api.savedPolicies[0].second.mode)
    }

    @Test fun feishuConnectorSupportsMultiAccountChannelDefaults() {
        val api = FakeExternalSourcesApi(
            policies = mutableMapOf(
                ExternalSourcesDraft.refKey(ExternalRef("lark")) to ExternalPolicy(mode = "realtime"),
                ExternalSourcesDraft.refKey(ExternalRef("lark", "2")) to ExternalPolicy(mode = "digest", digestIntervalMinutes = 15),
            ),
        )
        val connectors = object : ConnectorsApiStub() {
            override suspend fun larkStatus() = LarkStatus(configured = true, connected = true, name = "Work Lark")
            override suspend fun larkAccounts() = LarkAccounts(
                accounts = listOf(
                    LarkAccount(id = "1", title = "Work Lark"),
                    LarkAccount(id = "2", title = "Ops Lark"),
                ),
                default = "1",
            )
        }
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                FeishuConnectorPage(
                    connectors = connectors,
                    onBack = {},
                    onAgentModel = {},
                    externalSources = api,
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("ext-policy-row-lark").assertExists()
        rule.onNodeWithTag("ext-policy-row-lark-2").assertExists()
        assertEquals(0, rule.onAllNodesWithTag("ext-policy-row-lark-1").fetchSemanticsNodes().size)
        assertTrue(api.readBatchRefs.any { it == listOf(ExternalRef("lark", null), ExternalRef("lark", "2")) })

        // Editing account 2 persists under channel="2".
        rule.onNodeWithTag("ext-policy-row-lark-2").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("channel-defaults-dialog").assertExists()
        rule.onNode(hasAnyAncestor(hasTestTag("channel-defaults-dialog")) and hasText("Send immediately")).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("channel-defaults-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(1, api.savedPolicies.size)
        assertEquals(ExternalRef("lark", "2"), api.savedPolicies[0].first)
        assertEquals("realtime", api.savedPolicies[0].second.mode)
    }

    @Test fun directionDetailExcludesSomedaySectionAndFutureSomedayUntilTodos() {
        val now = Instant.parse("2026-12-03T12:00:00Z").toEpochMilli()
        val api = FakeExternalSourcesApi(
            todosList = listOf(
                ExternalTodoInfo(id = "td-active", title = "Active task", directionId = "dir-1"),
                ExternalTodoInfo(id = "td-past", title = "Past someday task", directionId = "dir-1", somedayUntil = "2026-12-02T00:00:00Z"),
                ExternalTodoInfo(id = "td-future", title = "Future someday task", directionId = "dir-1", somedayUntil = "2026-12-10T00:00:00Z"),
                ExternalTodoInfo(id = "td-section", title = "Section someday task", directionId = "dir-1", view = ExternalTodoView(section = "someday")),
                ExternalTodoInfo(id = "td-done", title = "Done task", directionId = "dir-1", doneAt = "2026-12-01T00:00:00Z"),
            ),
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                DirectionDetailPage(
                    api = api,
                    directionId = "dir-1",
                    onBack = {},
                    nowMillis = { now },
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithText("Active task").assertExists()
        rule.onNodeWithText("Past someday task").assertExists()
        assertEquals(0, rule.onAllNodesWithText("Future someday task").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText("Section someday task").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText("Done task").fetchSemanticsNodes().size)
    }
}
