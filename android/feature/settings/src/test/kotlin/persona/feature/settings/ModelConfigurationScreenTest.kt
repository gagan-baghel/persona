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
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.width
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.ModelProfileChangedEvent
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.*
import persona.core.designsystem.*
import persona.core.navigation.LocalDetailKey
import persona.core.navigation.ModelPurposeRoute
import java.io.File
import java.nio.file.Files

/** Real model-page disclosure and owner routing; captures are Native JVM evidence, not device screenshots. */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h2200dp-xhdpi")
class ModelConfigurationScreenTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()
    @Before fun start() = AssistantManagerChoice.choose("example-hub", "work", "assistant")
    @After fun reset() = AssistantManagerChoice.reset()
    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/model-configuration-shots").also { it.mkdirs() }
    private val roleShots by lazy {
        val directory = System.getProperty("persona.shots")?.let(::File) ?: Files.createTempDirectory("persona-collaboration-roles-shots").toFile()
        directory.also { it.mkdirs() }
    }

    private fun captureRoleShot(tag: String, name: String) {
        val bitmap = rule.onNodeWithTag(tag).assertIsDisplayed().captureToImage().asAndroidBitmap()
        File(roleShots, "$name.png").outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    private val roster = ManagerRoster(listOf(
        HubManager("assistant", "Personal", online = true, isDefault = true),
        HubManager("work", "Work", online = true),
    ), "assistant")
    private val purposes = listOf(
        ModelPurpose("assistant", "Main chat", "Everyday uses", effective = ModelBinding(model = "Example chat model")),
        ModelPurpose("inbox.triage", "Information screening", "Everyday uses", kind = "api", effective = ModelBinding(model = "Example light model")),
        ModelPurpose("lark.agent", "Lark /agent", "Agents", parent = "agent.new",
            effective = ModelBinding(model = "Example agent model"), fields = listOf("provider", "model", "effort")),
    )
    private val reads = mutableListOf<String?>()
    private val models = object : ModelConfiguration {
        override suspend fun catalog(): ModelCatalog {
            reads += currentCoroutineContext()[RequestManager]?.id
            return ModelCatalog(purposes)
        }
        override suspend fun purpose(id: String): ModelPurposeDetail =
            purposes.firstOrNull { it.id == id }?.let { ModelPurposeDetail(it) } ?: throw ModelPurposeNotFound(id)
        override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): ModelPurposeSave =
            error("Disclosure must not save model configuration")
        override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
    }
    private val providers = object : ProviderSetup {
        override suspend fun presets(): List<ProviderPreset> = error("Disclosure must not start the provider wizard")
        override suspend fun add(provider: NewProvider) = error("Disclosure must not add a provider")
    }
    private fun label(id: Int) = rule.activity.getString(id)
    private fun advanced() = rule.onNodeWithText(label(R.string.settings_pedit_advanced))
    private fun advancedReads(open: Boolean) = advanced().assert(SemanticsMatcher.expectValue(
        SemanticsProperties.StateDescription, if (open) "Expanded" else "Collapsed",
    ))

    @Test fun purposesStayFirstAndAdvancedRemainsReversibleInEveryStyle() {
        var style by mutableStateOf(AppStyle.Glass)
        var selected: Pair<String, String>? = null
        var providerOpens = 0
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster,
                LocalDetailKey provides ModelPurposeRoute("lark.agent", "work")) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = style) {
                    ModelConfigurationPage(models, onBack = {}, onPurpose = { id, owner -> selected = id to owner },
                        providers = providers, onProviders = { providerOpens++ })
                }
            }
        }
        for (look in AppStyle.entries) {
            rule.runOnIdle { style = look }
            rule.waitForIdle()
            advancedReads(false)
            rule.onNodeWithText(label(R.string.settings_providers_title)).assertDoesNotExist()
            rule.onNodeWithText(label(R.string.settings_model_add_provider)).assertDoesNotExist()
            rule.onNodeWithText(label(R.string.settings_model_how_runs)).assertDoesNotExist()
            val main = rule.onNodeWithText("Main chat").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
            assertTrue("purposes precede Advanced in $look", main.bottom < advanced().fetchSemanticsNode().boundsInRoot.top)
            rule.onNodeWithText("Lark /agent").assertIsSelected().performClick()
            assertEquals("lark.agent" to "work", selected)
            advanced().performClick()
            advancedReads(true)
            assertTrue(advanced().fetchSemanticsNode().boundsInRoot.height / rule.activity.resources.displayMetrics.density >= 48f)
            rule.onNodeWithText(label(R.string.settings_model_add_provider)).assertHasClickAction().assertIsDisplayed()
            rule.onNodeWithText(label(R.string.settings_model_how_runs_detail)).assertIsDisplayed()
            rule.onNodeWithText(label(R.string.settings_src_model_caption)).assertIsDisplayed()
            rule.onNodeWithText(label(R.string.settings_providers_title)).performClick()
            assertEquals(AppStyle.entries.indexOf(look) + 1, providerOpens)
            advanced().performClick()
            advancedReads(false)
            rule.onNodeWithText("Main chat").assertIsDisplayed()
        }
        assertTrue(reads.isNotEmpty())
        assertTrue("catalog reads retain the current assistant", reads.all { it == "work" })
    }

    @Test fun anOmittedProviderCallbackAddsNoDeadEntry() {
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    ModelConfigurationPage(models, onBack = {}, onPurpose = { _, _ -> })
                }
            }
        }
        rule.waitForIdle()
        advanced().performClick()
        advancedReads(true)
        rule.onNodeWithText(label(R.string.settings_providers_title)).assertDoesNotExist()
        rule.onNodeWithText(label(R.string.settings_model_add_provider)).assertDoesNotExist()
        rule.onNodeWithText(label(R.string.settings_model_how_runs_detail)).assertIsDisplayed()
    }

    @Test fun collaborationRolesUseOnlyTheEnabledSelectedAssistantAndFollowTheDailyModels() {
        val config = object : ModelConfiguration by models {
            override fun forManager(manager: String): ModelConfiguration = super<ModelConfiguration>.forManager(manager)
            override suspend fun profiles() = ModelProfilesView(profiles = listOf(ModelProfile("default", "Everyday")))
        }
        val snapshot = MutableStateFlow(AssistantSnapshot(managerId = "work", collaborationRoles = false))
        val assistant = object : AssistantRepository {
            override val assistant = snapshot
            override suspend fun refresh() = Unit
        }
        val supervise = ModelRole(tier = ModelProfileTier(launcher = "local", description = "Review the work"), builtIn = true, inherit = true)
        val saved = ModelRolesView(9, mapOf(SUPERVISE_ROLE to supervise, "organize" to ModelRole(ModelProfileTier(launcher = "local"))))
        val roles = RoleCatalogFixture(saved)
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 2)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    ModelConfigurationPage(config, onBack = {}, onPurpose = { _, _ -> }, assistant = assistant,
                        assistantManagement = roles, events = events)
                }
            }
        }
        val card = rule.onNodeWithTag("collaboration-roles-card")
        card.assertDoesNotExist()
        assertEquals(0, roles.reads)
        rule.runOnIdle { snapshot.value = AssistantSnapshot(managerId = "work") }
        card.assertDoesNotExist()
        assertEquals(0, roles.reads)
        rule.runOnIdle { snapshot.value = AssistantSnapshot(managerId = "assistant", collaborationRoles = true) }
        card.assertDoesNotExist()
        assertEquals(0, roles.reads)

        rule.runOnIdle { snapshot.value = AssistantSnapshot(managerId = "work", collaborationRoles = true) }
        card.assertIsDisplayed()
        rule.onNodeWithTag("collaboration-dispatch-roles").assertIsDisplayed()
        rule.onNodeWithTag("collaboration-system-roles").assertIsDisplayed()
        val overview = rule.onNodeWithTag("model-effective-overview").fetchSemanticsNode().boundsInRoot
        val roleBounds = card.fetchSemanticsNode().boundsInRoot
        val profiles = rule.onNodeWithText(label(R.string.settings_model_profiles_title)).fetchSemanticsNode().boundsInRoot
        assertTrue(overview.bottom <= roleBounds.top)
        assertTrue(roleBounds.bottom <= profiles.top)
        assertEquals(listOf("work"), roles.scopedManagers)

        rule.runOnIdle { events.tryEmit(ModelProfileChangedEvent("assistant")) }
        rule.waitForIdle()
        assertEquals(1, roles.reads)
        rule.runOnIdle { events.tryEmit(ModelProfileChangedEvent("work")) }
        rule.waitUntil { roles.reads == 2 }

        rule.onNodeWithTag("collaboration-role-supervise").performClick()
        rule.onNodeWithTag("collaboration-role-editor").assertIsDisplayed()
        rule.onNodeWithText(label(R.string.settings_roles_system_notice)).assertIsDisplayed()
        rule.onNodeWithTag("collaboration-role-handle").assertHasNoClickAction()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("collaboration-role-handle"))).assertDoesNotExist()
        rule.onNodeWithTag("collaboration-role-delete").assertDoesNotExist()
        rule.runOnIdle { snapshot.value = snapshot.value.copy(collaborationRoles = false) }
        card.assertDoesNotExist()
        rule.onNodeWithTag("collaboration-role-editor").assertDoesNotExist()
        rule.runOnIdle { events.tryEmit(ModelProfileChangedEvent("work")) }
        rule.waitForIdle()
        assertEquals(2, roles.reads)
        assertEquals(saved, roles.view)
        assertTrue(roles.saves.isEmpty() && roles.deletes.isEmpty())

        rule.runOnIdle { snapshot.value = snapshot.value.copy(collaborationRoles = true) }
        rule.onNodeWithTag("collaboration-role-organize").assertIsDisplayed()
        assertEquals(3, roles.reads)
    }

    @Test fun configuredDefaultCanBeSetAndClearedWhileEffectiveDefaultComesFromTheHub() {
        val snapshot = MutableStateFlow(AssistantSnapshot(managerId = "work", collaborationRoles = true))
        val assistant = object : AssistantRepository {
            override val assistant = snapshot
            override suspend fun refresh() = Unit
        }
        val binding = ModelRole(ModelProfileTier(launcher = "local", model = "example-model"))
        val initial = ModelRolesView(18, mapOf("review" to binding, SUPERVISE_ROLE to binding))
        val roles = RoleCatalogFixture(initial)
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 2)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    ModelConfigurationPage(models, onBack = {}, onPurpose = { _, _ -> }, assistant = assistant,
                        assistantManagement = roles, events = events)
                }
            }
        }
        val legacyDispatch = rule.onNodeWithTag("overview-slot-new_agent")
        val review = rule.onNodeWithTag("collaboration-role-review")
        val toggle = rule.onNodeWithTag("collaboration-role-set-default")
        val badge = rule.onNodeWithTag("collaboration-role-effective-default", useUnmergedTree = true)

        legacyDispatch.assertIsDisplayed()
        badge.assertDoesNotExist()
        review.performClick()
        toggle.assertDoesNotExist()
        rule.onNodeWithTag("collaboration-role-cancel").performClick()

        rule.runOnIdle {
            roles.view = initial.copy(effectiveDefaultRole = "review")
            check(events.tryEmit(ModelProfileChangedEvent("work")))
        }
        legacyDispatch.assertDoesNotExist()
        badge.assertIsDisplayed().assertTextEquals(label(R.string.settings_roles_default_badge))

        rule.onNodeWithTag("collaboration-role-supervise").performClick()
        toggle.assertDoesNotExist()
        rule.onNodeWithTag("collaboration-role-cancel").performClick()

        review.performClick()
        val height = toggle.assertIsDisplayed().assertHasClickAction().fetchSemanticsNode().boundsInRoot.height
        assertTrue(height / rule.activity.resources.displayMetrics.density >= 48f)
        toggle.performClick()
        rule.onNodeWithTag("collaboration-role-save").performClick()
        assertEquals(true, roles.saves.single().second.default)
        assertEquals(18L, roles.saves.single().second.revision)
        assertEquals("review", roles.view.defaultRole)

        review.performClick()
        toggle.performClick()
        rule.onNodeWithTag("collaboration-role-save").performClick()
        assertEquals(false, roles.saves.last().second.default)
        assertEquals(19L, roles.saves.last().second.revision)
        assertNull(roles.view.defaultRole)
        assertEquals(binding.tier.firstCandidate(), roles.view.roles.getValue("review").tier.firstCandidate())
        badge.assertIsDisplayed()

        rule.runOnIdle { snapshot.value = snapshot.value.copy(collaborationRoles = false) }
        legacyDispatch.assertIsDisplayed()
        badge.assertDoesNotExist()
        assertEquals(binding.tier.firstCandidate(), roles.view.roles.getValue("review").tier.firstCandidate())
    }

    @Test fun collaborationRolesAndEditorRenderAcrossThemesAndTextSizes() {
        val launcher = ModelProvider("launcher.local", "Local runtime")
        val config = object : ModelConfiguration by models {
            override fun forManager(manager: String): ModelConfiguration = super<ModelConfiguration>.forManager(manager)
            override suspend fun catalog() = ModelCatalog(purposes, listOf(launcher))
            override suspend fun profiles() = ModelProfilesView(profiles = listOf(ModelProfile("default", "Everyday")))
        }
        val assistant = object : AssistantRepository {
            override val assistant = MutableStateFlow(AssistantSnapshot(managerId = "work", collaborationRoles = true))
            override suspend fun refresh() = Unit
        }
        val role = ModelRole(ModelProfileTier(launcher = "local", displayName = "Trip planner",
            description = "Compare routes and put the choices into a short itinerary.", model = "example-model", speed = "fast",
            candidates = listOf(
                ModelProfileTierCandidate(launcher = "local", model = "example-model"),
                ModelProfileTierCandidate(runtime = "codex", model = "gpt-5"),
                ModelProfileTierCandidate(runtime = "claude", model = "sonnet"),
            )), roleKind = "worker")
        val roles = RoleCatalogFixture(ModelRolesView(17, mapOf("travel" to role,
            SUPERVISE_ROLE to ModelRole(tier = ModelProfileTier(launcher = "local", description = "Check the result"), roleKind = "system"))))
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        var fontScale by mutableStateOf(1f)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster, LocalDensity provides Density(LocalDensity.current.density, fontScale)) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Box(Modifier.width(400.dp).height(900.dp).testTag("collaboration-models-shot")) {
                        ModelConfigurationPage(config, onBack = {}, onPurpose = { _, _ -> }, assistant = assistant,
                            assistantManagement = roles)
                    }
                }
            }
        }
        for (look in AppStyle.entries) for (night in listOf(false, true)) for (scale in listOf(1f, 2f)) {
            rule.runOnIdle { style = look; dark = night; fontScale = scale }
            val suffix = "${look.name.lowercase()}-${if (night) "dark" else "light"}-${if (scale == 1f) "default" else "large"}"
            rule.onNodeWithText("gpt-5 → Claude Code", substring = true).assertExists()
            captureRoleShot("collaboration-models-shot", "roles-$suffix")
            rule.onNodeWithTag("collaboration-role-travel").performClick()
            rule.onNodeWithText(label(R.string.settings_roles_primary_setup)).assertExists()
            captureRoleShot("collaboration-role-editor", "editor-$suffix")
            rule.onNodeWithTag("collaboration-role-cancel").performClick()
            rule.onNodeWithTag("collaboration-role-editor").assertDoesNotExist()
        }
    }

    @Test fun labsShowsTheOffAndUnsupportedRoleSwitchInBothThemes() {
        var dark by mutableStateOf(false)
        var supported by mutableStateOf(true)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                Box(Modifier.width(400.dp).height(900.dp).testTag("collaboration-labs-shot")) {
                    LabsPageContent(
                        assistantName = "Persona",
                        assistantOffline = false,
                        demo = false,
                        apiAvailable = true,
                        uiState = LabsUiState(config = AssistantConfig(
                            timelineHighlights = false,
                            agentsHighlights = false,
                            collaborationRoles = if (supported) false else null,
                        )),
                        styleStore = null,
                        onToggle = { _, _ -> },
                        onRetry = {},
                        onBack = {},
                    )
                }
            }
        }
        val flag = rule.onNodeWithTag("labs-toggle-collaboration_roles")
        for (night in listOf(false, true)) for (modern in listOf(true, false)) {
            rule.runOnIdle { dark = night; supported = modern }
            flag.assertIsDisplayed().assertIsOff()
            if (modern) flag.assertIsEnabled() else flag.assertIsNotEnabled()
            captureRoleShot("collaboration-labs-shot", "labs-${if (night) "dark" else "light"}-${if (modern) "off" else "legacy"}")
        }
    }

    @Test fun searchKeepsMatchingUsesReachableWithoutOpeningAdvanced() {
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    ModelConfigurationPage(models, onBack = {}, onPurpose = { _, _ -> }, onProviders = {})
                }
            }
        }
        rule.waitForIdle()
        rule.onNode(hasSetTextAction()).performTextInput("screening")
        rule.onNodeWithText("Information screening").assertIsDisplayed().assertHasClickAction()
        rule.onNodeWithText("Main chat").assertDoesNotExist()
        advancedReads(false)
    }

    /**
     * #5086 and #5806: the hub's sentence for a purpose is under its name in the list and on its own page; the listed
     * background supervisor is drawn once, after the last use of its group, and is not asked for by id.
     */
    @Test fun aPurposeSaysWhatItIsForInTheListAndOnItsPage() {
        val about = "Follows up the tasks no leader supervises, so the main chat stays free for you."
        val supervise = ModelPurpose(BackgroundSupervisor.PURPOSE, "Background supervisor", "Everyday uses", parent = "assistant",
            description = about, effective = ModelBinding(model = "Example chat model"), inheritedFrom = "assistant",
            fields = listOf("provider", "model", "effort"))
        val described = purposes.map { if (it.id == "assistant") it.copy(description = "Answers you in the Persona conversation.") else it } + supervise
        val asked = mutableListOf<String>()
        // not delegated to `models`: its forManager would hand the page the catalog without the descriptions
        val listing = object : ModelConfiguration {
            override suspend fun catalog() = ModelCatalog(described)
            override suspend fun purpose(id: String): ModelPurposeDetail {
                asked += id
                return described.firstOrNull { it.id == id }?.let { ModelPurposeDetail(it) } ?: throw ModelPurposeNotFound(id)
            }
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): ModelPurposeSave =
                error("Reading a description must not save model configuration")
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
        }
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var page by mutableStateOf<String?>(null)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Box(Modifier.testTag("model-shot").width(400.dp).height(1200.dp).background(PersonaTheme.palette.background)) {
                        val open = page
                        if (open == null) ModelConfigurationPage(listing, onBack = {}, onPurpose = { _, _ -> })
                        else ModelPurposePage(listing, open, onBack = {}, manager = "work")
                    }
                }
            }
        }
        // under the reports folder, which CI uploads
        val out = File(System.getProperty("persona.shots") ?: "build/reports/tests/model-described-shots").also { it.mkdirs() }
        for (look in AppStyle.entries) for (night in listOf(false, true)) {
            style = look; dark = night; page = null
            Snapshot.sendApplyNotifications(); rule.waitForIdle()
            rule.onNodeWithText("Answers you in the Persona conversation.", substring = true).assertIsDisplayed()
            rule.onNodeWithText(about, substring = true).assertIsDisplayed()
            // one row, last of its group; a purpose without the sentence reads as before
            rule.onAllNodesWithText("Background supervisor").assertCountEquals(1)
            val screening = rule.onNodeWithText("Information screening").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
            val supervisor = rule.onNodeWithText("Background supervisor").fetchSemanticsNode().boundsInRoot
            val agents = rule.onNodeWithText("Lark /agent").fetchSemanticsNode().boundsInRoot
            assertTrue("the background supervisor is last of its group in $look", screening.bottom <= supervisor.top && supervisor.bottom <= agents.top)
            val variant = "${look.name.lowercase()}-${if (night) "dark" else "light"}"
            File(out, "models-described-$variant.png").outputStream().use {
                assertTrue(rule.onNodeWithTag("model-shot").captureToImage().asAndroidBitmap().compress(Bitmap.CompressFormat.PNG, 100, it))
            }
            assertTrue("a listed background supervisor is not asked for by id", asked.isEmpty())
            page = BackgroundSupervisor.PURPOSE
            Snapshot.sendApplyNotifications(); rule.waitForIdle()
            rule.onNodeWithTag("model-purpose-about").assertIsDisplayed().assertTextEquals(about)
            File(out, "model-purpose-described-$variant.png").outputStream().use {
                assertTrue(rule.onNodeWithTag("model-shot").captureToImage().asAndroidBitmap().compress(Bitmap.CompressFormat.PNG, 100, it))
            }
            assertEquals(listOf(BackgroundSupervisor.PURPOSE), asked.distinct())
            asked.clear()
        }
        // a task's purpose, an extension's and an older hub's have no sentence: no line on the page
        page = "inbox.triage"
        Snapshot.sendApplyNotifications(); rule.waitForIdle()
        rule.onAllNodesWithTag("model-purpose-about").assertCountEquals(0)
    }

    /** Light/dark, default/200% text, closed/open; all captures use reduced motion. */
    @Test fun capturesEveryStyleAppearanceAndTextSize() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var scale by mutableStateOf(1f)
        rule.setContent {
            val density = LocalDensity.current.density
            CompositionLocalProvider(LocalManagerRoster provides roster, LocalDensity provides Density(density, scale)) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Box(Modifier.testTag("model-shot").width(400.dp).height(2100.dp).background(PersonaTheme.palette.background)) {
                        ModelConfigurationPage(models, onBack = {}, onPurpose = { _, _ -> }, providers = providers, onProviders = {})
                    }
                }
            }
        }
        val out = out()
        val defaultSizes = mutableMapOf<AppStyle, Bitmap>()
        for (look in AppStyle.entries) for (fontScale in listOf(1f, 2f)) {
            var light: Bitmap? = null
            for (night in listOf(false, true)) {
                style = look; dark = night; scale = fontScale
                Snapshot.sendApplyNotifications(); rule.waitForIdle()
                advancedReads(false)
                for (open in listOf(false, true)) {
                    if (open) advanced().performClick()
                    advancedReads(open)
                    val bitmap = rule.onNodeWithTag("model-shot").captureToImage().asAndroidBitmap()
                    val name = "models-${look.name.lowercase()}-${if (night) "dark" else "light"}-${if (fontScale == 1f) "default" else "large"}-${if (open) "open" else "closed"}-reduced.png"
                    File(out, name).outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
                    if (!open) {
                        if (night) assertFalse("light and dark images must differ", bitmap.sameAs(light!!))
                        else {
                            light = bitmap
                            if (fontScale == 1f) defaultSizes[look] = bitmap
                            else assertFalse("default and large text images must differ", bitmap.sameAs(defaultSizes.getValue(look)))
                        }
                    } else rule.onNodeWithText(label(R.string.settings_model_how_runs_detail)).assertIsDisplayed()
                }
                advanced().performClick()
            }
        }
    }

    @Test fun aPinnedOverviewRowKeepsItsTextReadableBesideALongFollowLabel() {
        val origin = "Claude Code local config (~/.claude/settings.json)"
        val pinned = listOf(
            ModelPurpose("chat.defaults", "Conversation defaults for every new chat and scheduled task", "Everyday uses",
                effective = ModelBinding(model = "Example chat model")),
            ModelPurpose("assistant.main", "Main chat", "Everyday uses", parent = "chat.defaults",
                override = ModelBinding(model = "Example pinned model"),
                effective = ModelBinding(provider = "launcher.claude", model = "Example pinned model", effort = "high"),
                fields = listOf("provider", "model", "effort"),
                effectiveResolved = ResolvedBinding(provider = "launcher.claude", providerName = "Claude Code",
                    model = "example-pinned-model", modelName = "Example pinned model", effort = "high", originLabel = origin)),
        )
        val api = object : ModelConfiguration {
            override suspend fun catalog() = ModelCatalog(pinned)
            override suspend fun purpose(id: String) = ModelPurposeDetail(pinned.first { it.id == id })
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
        }
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = dark, reduceMotion = true) {
                    Box(Modifier.testTag("model-shot").width(400.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                        ModelConfigurationPage(api, onBack = {}, onPurpose = { _, _ -> }, providers = providers, onProviders = {})
                    }
                }
            }
        }
        rule.waitForIdle()

        val row = rule.onNodeWithTag("overview-slot-main_chat").assertIsDisplayed().getUnclippedBoundsInRoot()
        val originText = rule.onNodeWithText(origin).assertIsDisplayed().getUnclippedBoundsInRoot()
        val reset = rule.onNodeWithTag("overview-reset-assistant.main").assertIsDisplayed().getUnclippedBoundsInRoot()
        // The text gets the row's width rather than what the never-wrapping reset label leaves over.
        assertTrue("origin text is ${originText.width} wide in a ${row.width} row", originText.width >= row.width * 0.6f)
        assertTrue("the reset button sits under the text", reset.top >= originText.bottom)
        assertTrue("the reset button stays inside the row", reset.right <= row.right)
        for (night in listOf(false, true)) {
            dark = night
            Snapshot.sendApplyNotifications(); rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("model-shot").captureToImage().asAndroidBitmap()
            File(out(), "models-overview-pinned-${if (night) "dark" else "light"}.png").outputStream().use {
                assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }
    }

    @Test fun purposePageShowsResolvedDefaultsOriginJumpWarningAndFilteredEfforts() {
        val codexProvider = ModelProvider("launcher.codex", "Codex", kind = "launcher")
        val resolvedPurpose = ModelPurpose(
            id = "assistant",
            name = "Main chat",
            group = "Everyday uses",
            kind = "launcher",
            machineId = "mac",
            override = ModelBinding(),
            effective = ModelBinding(provider = "launcher.codex", model = "gpt-6.2-sol", effort = "high"),
            fields = listOf("provider", "model", "effort"),
            effectiveResolved = ResolvedBinding(
                provider = "launcher.codex",
                providerName = "Codex",
                model = "gpt-6.2-sol",
                modelName = "GPT-6.2 Sol",
                effort = "high",
                originKind = "local_config",
                originLabel = "Local Codex config (~/.codex/config.toml)",
                originFile = "~/.codex/config.toml",
                jumpTarget = "agent:codex",
                warning = "Local Codex model \"GPT-6.2 Sol\" is invalid; using default fallback.",
                warningTarget = "agent:codex",
                ignoredModel = "GPT-6.2 Sol",
                suggestedModel = "gpt-6.2-sol",
                modelEfforts = listOf("medium", "high"),
            ),
        )
        val api = object : ModelConfiguration {
            override suspend fun catalog() = ModelCatalog(listOf(resolvedPurpose), listOf(codexProvider))
            override suspend fun purpose(id: String) = ModelPurposeDetail(resolvedPurpose, listOf(codexProvider))
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?) = ProviderModels(
                agent = "codex",
                machine = "mac",
                models = listOf(
                    AgentModel("gpt-6.2-sol", "GPT-6.2 Sol", isDefault = true, efforts = listOf("medium", "high"), defaultEffort = "high"),
                ),
                localDefault = LocalCLIDefault(
                    model = "gpt-6.2-sol",
                    modelName = "GPT-6.2 Sol",
                    effort = "high",
                    originFile = "~/.codex/config.toml",
                    settingsTarget = "agent:codex",
                    warning = "Local Codex model \"GPT-6.2 Sol\" is invalid; using default fallback.",
                    ignoredModel = "GPT-6.2 Sol",
                    suggestedModel = "gpt-6.2-sol",
                ),
            )
        }
        val openedOrigins = mutableListOf<String>()
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    ModelPurposePage(
                        models = api,
                        purposeId = "assistant",
                        onBack = {},
                        onOpenOrigin = { openedOrigins += it },
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onAllNodesWithText("GPT-6.2 Sol (gpt-6.2-sol)", substring = true).assertCountEquals(2)
        rule.onAllNodesWithText("GPT-6.2 Sol (gpt-6.2-sol)", substring = true).onFirst().assertIsDisplayed()
        rule.onNodeWithTag("model-purpose-origin").assertIsDisplayed().performClick()
        assertEquals(listOf("agent:codex"), openedOrigins)

        rule.onNodeWithTag("model-purpose-warning").assertIsDisplayed()
        rule.onNodeWithText(label(R.string.settings_src_model_open_origin)).assertIsDisplayed().performClick()
        assertEquals(listOf("agent:codex", "agent:codex"), openedOrigins)

        // Form effort row & sheet surface the resolved default label and filter efforts to the model's supported list.
        val resolvedDefaultLabel = rule.activity.getString(
            R.string.settings_src_model_follow_default_value,
            rule.activity.getString(R.string.settings_model_profiles_effort_high),
        )
        rule.onNodeWithText(resolvedDefaultLabel).assertIsDisplayed().performClick()
        rule.waitForIdle()

        rule.onAllNodesWithText(resolvedDefaultLabel).assertCountEquals(2)
        rule.onNodeWithText(label(R.string.settings_model_profiles_effort_medium)).assertIsDisplayed()
        rule.onAllNodesWithText(label(R.string.settings_model_profiles_effort_low)).assertCountEquals(0)
        rule.onAllNodesWithText(label(R.string.settings_model_profiles_effort_max)).assertCountEquals(0)
    }
}
