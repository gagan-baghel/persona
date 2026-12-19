package persona.feature.chat

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.ModelPick as WireModelPick
import persona.core.contracts.Session
import persona.core.contracts.SessionInfo
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.ChannelModel
import persona.core.contracts.api.ChannelSupply
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.CombinationVerdict
import persona.core.contracts.api.ConversationSwitchRequest
import persona.core.contracts.api.ConversationSwitchState
import persona.core.contracts.api.ExecutionCatalog
import persona.core.contracts.api.ExecutionSpec
import persona.core.contracts.api.LauncherDefault
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.Run
import persona.core.contracts.api.RuntimeCapability
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.JModelPanel
import persona.core.designsystem.JModelPill
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.ModelPillWidth
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.lines.ReplyModel
import persona.core.domain.models.AgentModelPanel
import persona.core.domain.models.ExecutionRules
import persona.core.domain.models.ModelList
import persona.core.domain.models.PanelPrefs
import persona.core.domain.models.PersonaModelPanel
import java.io.File

/**
 * 360dp UI interaction and visual verification suite for #26575 (`model-names-and-reply-model`):
 * - Composer model pill showing requested model (not gateway echo) and friendly names
 * - Unified model panel & SimpleModelSheet rows (friendly name, single-line description without "From gateway",
 *   monospace real ID, checkmarks on current model & effort including Default, plain "Default model" & "Advanced")
 * - Per-reply answering model labels (quiet, "Switched to …", mismatch warning) and detail sheet with copyable raw ID
 * - Effort-not-kept localized notice when switching models in a running chat
 * - Session info sheet with Picked model, Launcher · channel, Answered by, Context window, and unified context meter
 *
 * Writes PNGs only when `-Dpersona.shots=<dir>` is provided (kept outside the repository).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class ModelNamesAndReplyModelShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun saveShot(name: String, dialog: Boolean = false) {
        val dir = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
            ?.takeIf(String::isNotBlank) ?: return
        val out = File(dir).apply { mkdirs() }
        val node = if (dialog) rule.onNode(isDialog()) else rule.onNodeWithTag("shot-root")
        val bmp = node.captureToImage().asAndroidBitmap()
        File(out, "$name.png").outputStream().use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun sampleLaunchers() = listOf(
        AgentLauncher("gw", displayName = "Team Gateway"),
        AgentLauncher("claude", displayName = "Claude Code"),
    )

    private fun sampleLists() = mapOf(
        "gw" to LauncherModels(
            agent = "claude",
            models = listOf(
                AgentModel("default", "Default (recommended)", resolved = "seed-ultrafast[1m]", isDefault = true),
                AgentModel("seed-ultrafast[1m]", "seed-ultrafast[1m]", description = "From gateway", efforts = listOf("low", "high", "max")),
                AgentModel("seed-lite", "seed-lite", description = "From gateway", efforts = listOf("low", "medium")),
                AgentModel("glm-5.3", "glm-5.3", description = "From gateway", efforts = emptyList()),
            ),
        ),
        "claude" to LauncherModels(
            agent = "claude",
            models = listOf(
                AgentModel("default", "Default (recommended)", resolved = "claude-opus-5-5", isDefault = true),
                AgentModel("opus", "Opus 5.5 (1M context)", resolved = "claude-opus-5-5[1m]", description = "Best for everyday, complex tasks", efforts = listOf("low", "medium", "high", "xhigh", "max")),
            ),
        ),
    )

    @Test fun replyLabelsDetailSheetAndMismatchWarningWorkAcrossStylesAndThemes() {
        val scenarios = listOf(
            Triple("glass-light", AppStyle.Glass, false),
            Triple("glass-dark", AppStyle.Glass, true),
            Triple("brief-light", AppStyle.Brief, false),
            Triple("board-dark", AppStyle.Board, true),
        )
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var detailOpen by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Column(
                    modifier = Modifier
                        .fillMaxSize()
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l)
                        .testTag("shot-root"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.l),
                ) {
                    val res = LocalResources.current
                    val session = Session(
                        machineId = "m1",
                        sessionId = "s1",
                        agent = "claude",
                        launcher = "gw",
                        model = "passthrough/internal/weird-echo-20261128",
                        requestedModel = "seed-ultrafast[1m]",
                        effort = "high",
                        status = "idle",
                        state = "idle",
                    )
                    val pillView = AgentModelPanel.pill(session, ModelList(read = true, list = sampleLists().getValue("gw")), sampleLaunchers())
                    val (pillContent, spoken) = pillContent(pillView, null, false, res, runtime = true)
                    JModelPill(pillContent, spoken, onClick = {}, width = ModelPillWidth.Compact)

                    Column(Modifier.fillMaxWidth()) {
                        Text("Here is the updated release checklist for this week.", style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
                        ReplyModelLabel(ReplyModel(answered = "claude-opus-5-5[1m]"), anchorId = "r1")
                    }

                    Column(Modifier.fillMaxWidth()) {
                        Text("Done. The retry backoff now caps at 30 seconds.", style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
                        ReplyModelLabel(
                            ReplyModel(
                                answered = "model_api/seed-lite-20261124-1",
                                picked = "seed-lite",
                                switched = "seed-lite",
                                off = false,
                            ),
                            anchorId = "r2",
                        )
                    }

                    Column(Modifier.fillMaxWidth()) {
                        Text("I checked the logs and summarized the two timeout spikes.", style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
                        ReplyModelLabel(
                            ReplyModel(
                                answered = "passthrough/gw/claude-haiku-4-5-20251001",
                                picked = "seed-ultrafast[1m]",
                                off = true,
                            ),
                            anchorId = "r3",
                        )
                    }
                }
                if (detailOpen) {
                    ReplyModelDetailSheet(
                        model = ReplyModel(
                            answered = "passthrough/gw/claude-haiku-4-5-20251001",
                            picked = "seed-ultrafast[1m]",
                            off = true,
                        ),
                        onDismiss = { detailOpen = false },
                    )
                }
            }
        }

        for ((slug, nextStyle, nextDark) in scenarios) {
            style = nextStyle
            dark = nextDark
            detailOpen = false
            rule.waitForIdle()
            rule.onNodeWithText("Opus 5.5").assertIsDisplayed()
            rule.onNodeWithText("Switched to Seed Lite").assertIsDisplayed()
            rule.onNodeWithText("Answered by Haiku 4.5 (you picked Seed Ultrafast)").assertIsDisplayed()
            saveShot("reply-labels-$slug")

            if (slug == "glass-light" || slug == "glass-dark") {
                detailOpen = true
                rule.waitForIdle()
                rule.onNodeWithTag("reply-model-detail-sheet").assertIsDisplayed()
                rule.onNodeWithText("passthrough/gw/claude-haiku-4-5-20251001").assertIsDisplayed()
                rule.onAllNodesWithText("seed-ultrafast[1m]").onFirst().assertIsDisplayed()
                rule.onNodeWithTag("reply-model-detail-off-note").assertIsDisplayed()
                rule.onNodeWithTag("reply-model-copy").assertIsDisplayed()
                saveShot("reply-detail-$slug", dialog = true)
                detailOpen = false
                rule.waitForIdle()
            }
        }

        // Verify tapping the mismatch warning label opens the detail sheet directly.
        rule.onNodeWithTag("reply-model-off-r3").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("reply-model-detail-sheet").assertIsDisplayed()
    }

    @Test fun modelPanelShowsFriendlyRowsCheckmarksAndEffortNotKeptNotice() {
        val session = Session(
            machineId = "m1",
            sessionId = "s1",
            agent = "claude",
            launcher = "gw",
            model = "passthrough/internal/weird-echo",
            requestedModel = "seed-ultrafast[1m]",
            effort = "max",
            status = "idle",
            state = "idle",
            paneId = "w1:p1",
        )
        val lists = sampleLists()
        val data = AgentModelPanel.panel(session, sampleLaunchers(), { ModelList(read = true, list = lists[it]) }, emptySet())
        val picked = mutableListOf<String>()
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                val res = LocalResources.current
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("shot-root")) {
                    JModelPanel(
                        providers = data.providers,
                        state = data.state,
                        prefs = PanelPrefs(),
                        onPrefs = {},
                        words = panelWords(res),
                        onPick = { picked += it.model },
                        onDismiss = {},
                    )
                }
            }
        }

        for ((slug, nextDark) in listOf("light" to false, "dark" to true)) {
            dark = nextDark
            rule.waitForIdle()
            rule.onAllNodesWithText("Default model").onFirst().assertIsDisplayed()
            rule.onNodeWithText("Seed Ultrafast").assertIsDisplayed()
            rule.onAllNodesWithText("1M context", substring = true).onFirst().assertIsDisplayed()
            rule.onAllNodesWithText("seed-ultrafast[1m]").onFirst().assertIsDisplayed()
            rule.onNodeWithText("Thinking effort: Low to Medium", substring = true).assertIsDisplayed()
            rule.onNodeWithText("No thinking effort setting", substring = true).assertIsDisplayed()
            saveShot("model-panel-$slug", dialog = true)
        }

        rule.onNodeWithText("Seed Lite").performClick()
        rule.waitForIdle()
        assertEquals(listOf("seed-lite"), picked)
    }

    @Test fun simpleModelSheetUsesPlainAdvancedCopyAndDefaultEffort() {
        val catalog = ExecutionCatalog(
            runtimes = listOf(RuntimeCapability("claude", efforts = listOf("low", "high"))),
            channels = listOf(
                ChannelSupply(
                    name = "team-gw",
                    runtimes = listOf("claude"),
                    models = listOf(
                        ChannelModel(canonical = "seed-ultrafast[1m]", name = "seed-ultrafast[1m]", efforts = listOf("low", "high")),
                        ChannelModel(canonical = "seed-lite", name = "seed-lite", efforts = listOf("low")),
                    ),
                ),
            ),
            combinations = listOf(
                CombinationVerdict(
                    spec = ExecutionSpec("claude", "team-gw", "seed-ultrafast[1m]", "high"),
                    launcher = "gw",
                    tier = CombinationVerdict.TIER_NATIVE,
                    recommended = true,
                ),
                CombinationVerdict(
                    spec = ExecutionSpec("claude", "team-gw", "seed-lite", "low"),
                    launcher = "gw",
                    tier = CombinationVerdict.TIER_NATIVE,
                    recommended = true,
                ),
            ),
        )
        val picks = ExecutionRules.recommendedPicks(catalog)
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("shot-root")) {
                    SimpleModelSheet(
                        catalog = catalog,
                        picks = picks,
                        machine = "m1",
                        current = WireModelPick(launcher = "gw", model = "seed-ultrafast[1m]", effort = "auto"),
                        keptSession = Session(machineId = "m1", sessionId = "p1", assistant = true),
                        onApply = { true },
                        onNotice = {},
                        onMore = {},
                        onDismiss = {},
                    )
                }
            }
        }
        for ((slug, nextDark) in listOf("light" to false, "dark" to true)) {
            dark = nextDark
            rule.waitForIdle()
            rule.onNodeWithText("Seed Ultrafast").assertIsDisplayed()
            rule.onNodeWithText("Default").assertIsDisplayed()
            rule.onNodeWithText("Advanced").assertIsDisplayed()
            saveShot("simple-model-sheet-$slug", dialog = true)
        }
    }

    @Test fun sessionInfoSheetShowsFullModelChainAndContextMeter() {
        val session = Session(
            machineId = "box",
            sessionId = "s1",
            title = "Release verification",
            launcher = "work",
            model = "passthrough/gw/claude-haiku-4-5-20251001",
            requestedModel = "seed-ultrafast[1m]",
            modelPick = WireModelPick(launcher = "work", model = "seed-ultrafast[1m]", channel = "team-gw"),
            effort = "high",
            contextTokens = 31_800,
            contextWindow = 500_000,
            status = "idle",
            state = "idle",
        )
        val info = SessionInfo(
            sessionId = "s1",
            launcher = "work",
            model = "passthrough/gw/claude-haiku-4-5-20251001",
            version = "2.1.320",
            effort = "high",
            contextTokens = 31_800,
            outputTokens = 4_200,
            turns = 3,
            cwd = "/srv/persona",
            gitBranch = "main",
        )
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun info(session: Session) = info
        }
        val res = ApplicationProvider.getApplicationContext<Context>().resources
        var dark by mutableStateOf(false)

        rule.setContent {
            val scope = rememberCoroutineScope()
            val state = ChatChromeState(res, actions, scope, refresh = {}, onClosed = {})
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("shot-root")) {
                    ChatSessionInfoSheet(
                        session = session,
                        machine = null,
                        state = state,
                        onDismiss = {},
                    )
                }
            }
        }

        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithText("Picked model").assertIsDisplayed(); true }.getOrDefault(false)
        }
        for ((slug, nextDark) in listOf("light" to false, "dark" to true)) {
            dark = nextDark
            rule.waitForIdle()
            rule.onNodeWithText("Seed Ultrafast (seed-ultrafast[1m])").assertIsDisplayed()
            rule.onNodeWithText("work · team-gw").assertIsDisplayed()
            rule.onNodeWithText("Answered by").assertIsDisplayed()
            rule.onNodeWithText("passthrough/gw/claude-haiku-4-5-20251001").assertIsDisplayed()
            rule.onNodeWithText("Context window").performScrollTo().assertIsDisplayed()
            rule.onNodeWithText("500K tokens").assertIsDisplayed()
            rule.onNodeWithText("Context 31.8K · 6%", useUnmergedTree = true).performScrollTo().assertIsDisplayed()
            saveShot("session-info-$slug", dialog = true)
        }
    }

    private open class FakeAssistantHub(
        private val launchersList: List<AgentLauncher> = listOf(
            AgentLauncher("gw", agentType = "claude", displayName = "Team Gateway"),
            AgentLauncher("codex", agentType = "codex", displayName = "Codex"),
        ),
    ) : AssistantManagement {
        override suspend fun config() = AssistantConfig(machineId = "m1", launcher = "gw", main = "p1")
        override suspend fun assistantLauncherList(machineId: String) = AssistantLaunchers(
            launchers = launchersList,
            default = LauncherDefault("gw", "seed-ultrafast[1m]", "max"),
        )
        override suspend fun assistantLauncherList(machineId: String, refresh: Boolean) = assistantLauncherList(machineId)
        override suspend fun mainAssistantLauncherList(machineId: String, refresh: Boolean) = assistantLauncherList(machineId)
        override suspend fun launcherModels(machineId: String, launcher: String) = when (launcher) {
            "codex" -> LauncherModels("codex", listOf(AgentModel("gpt-5.5", "GPT-5.5", efforts = listOf("low", "medium"))))
            else -> LauncherModels(
                "claude",
                listOf(
                    AgentModel("seed-ultrafast[1m]", "Seed Ultrafast", efforts = listOf("low", "high", "max")),
                    AgentModel("seed-lite", "Seed Lite", efforts = listOf("low", "medium")),
                ),
            )
        }
        override suspend fun setModelPick(session: SessionKey, pick: WireModelPick) = pick
        override suspend fun clearModelPick(session: SessionKey) = Unit
        override suspend fun conversationSwitchState(session: SessionKey) = ConversationSwitchState(enabled = true, epoch = 2)
        override suspend fun submitConversationSwitch(session: SessionKey, request: ConversationSwitchRequest) = Unit
        override suspend fun warm() = Unit
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun tasks() = emptyList<ScheduledTask>()
        override suspend fun saveTask(task: ScheduledTask) = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String) = SessionKey("m1", "p1")
        override suspend fun freshTask(id: String) = ScheduledTask(id)
        override suspend fun runs() = emptyList<Run>()
        override suspend fun notes() = AssistantNotes()
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory() = emptyList<MemoryFile>()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
    }

    @Test fun personaModelPillClearsEffortBackToDefaultOnUnkeptChat() {
        val hub = FakeAssistantHub()
        val effortCalls = mutableListOf<String>()
        val pagePicks = mutableListOf<WireModelPick?>()
        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides emptySet()) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    PersonaModelPill(
                        session = null,
                        machineId = "m1",
                        management = hub,
                        width = ModelPillWidth.Wide,
                        pagePick = WireModelPick(launcher = "gw", model = "seed-ultrafast[1m]", effort = "high"),
                        onPagePick = { pagePicks += it },
                        onNotice = {},
                        onEffort = { effortCalls += it },
                    )
                }
            }
        }
        rule.onNodeWithTag("model-pill").performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasText("Seed Ultrafast") and hasAnyAncestor(isDialog()), useUnmergedTree = true)
                .fetchSemanticsNodes().isNotEmpty()
        }
        rule.onAllNodes(hasContentDescription("Customize") and hasAnyAncestor(isDialog()), useUnmergedTree = true)
            .onFirst()
            .performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasText("Default") and hasAnyAncestor(isDialog()), useUnmergedTree = true)
                .fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNode(hasText("Default") and hasAnyAncestor(isDialog()), useUnmergedTree = true).performClick()
        rule.waitUntil(5_000) { effortCalls.isNotEmpty() }
        assertEquals(listOf(""), effortCalls)
        assertEquals(null, pagePicks.last()?.effort)
    }

    @Test fun personaModelPillEffortNotKeptFiresOnlyForAppliedRunningSwitchNeverOnCancelOrStopped() {
        val hub = FakeAssistantHub()
        val notices = mutableListOf<String>()
        val runningSession = Session(
            machineId = "m1",
            sessionId = "p1",
            assistant = true,
            agent = "claude",
            launcher = "gw",
            requestedModel = "seed-ultrafast[1m]",
            effort = "max",
            status = "idle",
            state = "idle",
            rev = 1,
        )
        var currentSession by mutableStateOf<Session?>(runningSession.copy(status = "offline"))
        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.SEGMENTS)) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    PersonaModelPill(
                        session = currentSession,
                        machineId = "m1",
                        management = hub,
                        width = ModelPillWidth.Wide,
                        pagePick = null,
                        onPagePick = {},
                        onNotice = { notices += it },
                    )
                }
            }
        }

        // 1) Stopped/offline session: switching to Seed Lite (no "max") must NOT emit effort_not_kept.
        rule.onNodeWithTag("model-pill").performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasText("Seed Lite") and hasAnyAncestor(isDialog()), useUnmergedTree = true)
                .fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNode(hasText("Seed Lite") and hasAnyAncestor(isDialog()), useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertTrue("Offline session must not emit effort_not_kept: $notices", notices.isEmpty())

        // 2) Running session: picking cross-engine GPT-5.5 and cancelling confirmation must NOT emit effort_not_kept.
        rule.runOnIdle { currentSession = runningSession.copy(rev = 2) }
        rule.waitForIdle()
        rule.onNodeWithTag("model-pill").performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasText("GPT-5.5") and hasAnyAncestor(isDialog()), useUnmergedTree = true)
                .fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNode(hasText("GPT-5.5") and hasAnyAncestor(isDialog()), useUnmergedTree = true).performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasText("Cancel") and hasAnyAncestor(isDialog()), useUnmergedTree = true)
                .fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNode(hasText("Cancel") and hasAnyAncestor(isDialog()), useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertTrue("Cancelled confirmation must not emit effort_not_kept: $notices", notices.isEmpty())

        // 3) Running session: applying Seed Lite directly (no "max") emits localized effort_not_kept.
        rule.onNode(hasText("Seed Lite") and hasAnyAncestor(isDialog()), useUnmergedTree = true).performClick()
        rule.waitUntil(5_000) { notices.isNotEmpty() }
        assertEquals(listOf("Seed Lite has no Max thinking effort, so it uses its own default"), notices)
    }

    @Test fun simpleModelSheetEffortNotKeptFiresOnlyOnApplyForRunningSession() {
        val catalog = ExecutionCatalog(
            runtimes = listOf(RuntimeCapability("claude", efforts = listOf("low", "high"))),
            channels = listOf(
                ChannelSupply(
                    name = "team-gw",
                    runtimes = listOf("claude"),
                    models = listOf(
                        ChannelModel(canonical = "seed-ultrafast[1m]", name = "seed-ultrafast[1m]", efforts = listOf("low", "high")),
                        ChannelModel(canonical = "seed-lite", name = "seed-lite", efforts = listOf("low")),
                    ),
                ),
            ),
            combinations = listOf(
                CombinationVerdict(
                    spec = ExecutionSpec("claude", "team-gw", "seed-ultrafast[1m]", "high"),
                    launcher = "gw",
                    tier = CombinationVerdict.TIER_NATIVE,
                    recommended = true,
                ),
                CombinationVerdict(
                    spec = ExecutionSpec("claude", "team-gw", "seed-lite", "low"),
                    launcher = "gw",
                    tier = CombinationVerdict.TIER_NATIVE,
                    recommended = true,
                ),
            ),
        )
        val picks = ExecutionRules.recommendedPicks(catalog)
        val notices = mutableListOf<String>()
        var applyAccepted by mutableStateOf(false)
        var kept by mutableStateOf<Session?>(
            Session(machineId = "m1", sessionId = "p1", assistant = true, agent = "claude", status = "idle"),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                SimpleModelSheet(
                    catalog = catalog,
                    picks = picks,
                    machine = "m1",
                    current = WireModelPick(launcher = "gw", model = "seed-ultrafast[1m]", effort = "high"),
                    keptSession = kept,
                    onApply = { applyAccepted },
                    onNotice = { notices += it },
                    onMore = {},
                    onDismiss = {},
                )
            }
        }

        // Selecting Seed Lite in the sub-sheet does NOT fire notice before Save.
        rule.onNodeWithTag("sheet-model").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Seed Lite").performClick()
        rule.waitForIdle()
        assertTrue("Picking inside sub-sheet must not notify before applying: $notices", notices.isEmpty())

        // If Save is rejected / escalated to confirmation (onApply returns false), still no notice.
        rule.onNodeWithTag("model-sheet-apply").performClick()
        rule.waitForIdle()
        assertTrue("Rejected/unconfirmed apply must not notify: $notices", notices.isEmpty())

        // Once Save succeeds on a running session, localized effort_not_kept fires.
        applyAccepted = true
        rule.onNodeWithTag("model-sheet-apply").performClick()
        rule.waitUntil(5_000) { notices.isNotEmpty() }
        assertEquals(listOf("Seed Lite has no High thinking effort, so it uses its own default"), notices)
    }
}
