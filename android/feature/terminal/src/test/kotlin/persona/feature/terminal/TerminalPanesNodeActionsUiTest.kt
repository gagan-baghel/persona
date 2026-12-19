package persona.feature.terminal

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextReplacement
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import kotlinx.serialization.json.JsonElement
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.ClaudeSetting
import persona.core.contracts.api.HerdrState
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneAgentResult
import persona.core.contracts.api.PaneGitOp
import persona.core.contracts.api.PaneGitResult
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PaneSplitDirection
import persona.core.contracts.api.PaneSplitResult
import persona.core.contracts.api.PaneTab
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TerminalPanes
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.AppStyle
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.ChatRoute
import persona.core.navigation.Navigator
import java.io.File

/**
 * End-to-end 360dp Robolectric UI verification for Android terminal node actions:
 * HostAbilities + write-permission gating, tab rename/close, pane split, run agent here, Git fetch/pull/push,
 * standalone terminal overflow menu, and 360dp Glass Light/Dark/zh-CN visual captures.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class TerminalPanesNodeActionsUiTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class RecordingFeedback : AppFeedback {
        val notices = mutableListOf<String>()
        override fun failure(error: Throwable, operation: Boolean): Boolean = true
        override fun notice(message: String): Boolean { notices += message; return true }
        override fun notice(message: String, style: FeedbackStyle): Boolean { notices += message; return true }
        override fun notice(message: String, action: FeedbackAction): Boolean { notices += message; return true }
        override fun notice(message: String, action: FeedbackAction, style: FeedbackStyle): Boolean { notices += message; return true }
    }

    private class RecordingNavigator : Navigator {
        val routes = mutableListOf<NavKey>()
        override fun navigate(key: NavKey) { routes += key }
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private class FakePanes(
        var response: PanesResponse,
        var writable: Boolean = true,
    ) : TerminalPanes {
        override val available = MutableStateFlow(true)
        val calls = mutableListOf<String>()
        override fun canWrite(machineId: String): Boolean = writable
        override suspend fun panes(machineId: String): PanesResponse = response
        override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) = NewPaneTab("p", "pane:p")
        override suspend fun splitPane(machineId: String, pane: String, direction: PaneSplitDirection): PaneSplitResult {
            calls += "split:$pane:${direction.wire}"
            return PaneSplitResult("w1:p9", "pane:w1:p9")
        }
        override suspend fun runAgentInPane(machineId: String, pane: String, launcher: String): PaneAgentResult {
            calls += "agent:$pane:$launcher"
            return PaneAgentResult("sess-new")
        }
        override suspend fun gitPaneAction(
            machineId: String,
            op: PaneGitOp,
            pane: String?,
            workspaceId: String?,
            kind: String?,
        ): PaneGitResult {
            calls += "git:${op.wire}:$pane:$workspaceId:$kind"
            val outcome = when (op) {
                PaneGitOp.Fetch -> PaneGitResult.OUTCOME_FETCHED
                PaneGitOp.Pull -> PaneGitResult.OUTCOME_PULLED
                PaneGitOp.Push -> PaneGitResult.OUTCOME_PUSHED
            }
            return PaneGitResult(op.wire, outcome, "ok")
        }
        override suspend fun closeTab(machineId: String, tabId: String, kind: String?) {
            calls += "closeTab:$tabId:$kind"
        }
        override suspend fun renameTab(machineId: String, tabId: String, label: String, kind: String?) {
            calls += "renameTab:$tabId:$label:$kind"
        }
    }

    private class FakeSessions : SessionsRepository {
        override val machines = MutableStateFlow(listOf(Machine("desk", "Workstation", online = true, home = "/home/me")))
        override val sessions = MutableStateFlow(
            listOf(Session(machineId = "desk", sessionId = "s1", title = "Build fix", status = "working")),
        )
        override suspend fun refresh() = Unit
    }

    private class FakeMachines : MachineManagement {
        override suspend fun launchers(machineId: String) = listOf(
            AgentLauncher("claude", agentType = "claude", displayName = "Claude Code", model = "sonnet"),
            AgentLauncher("codex", agentType = "codex", displayName = "Codex", runHere = true),
            AgentLauncher("codex-old", agentType = "codex", displayName = "Codex Legacy", runHere = false),
            AgentLauncher("claude-desktop", agentType = "claude", displayName = "Claude Desktop", source = "claude_desktop", runHere = true),
        )
        override suspend fun launcherQuota(machineId: String, name: String, refresh: Boolean): LauncherQuotaAnswer = error("unused")
        override suspend fun reconnect(machineId: String) = Unit
        override suspend fun deploy(machineId: String) = Unit
        override suspend fun herdr(machineId: String): HerdrState = error("unused")
        override suspend fun startHerdr(machineId: String): HerdrState = error("unused")
        override suspend fun setEngine(machineId: String, engine: String): Machine = error("unused")
        override suspend fun claudeSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setClaudeSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()
        override suspend fun codexSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setCodexSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()
    }

    private fun fullResponse() = PanesResponse(
        listOf(
            PaneHost(
                kind = "herdr",
                stream = true,
                control = true,
                newTab = true,
                abilities = PaneAbilities(rename = true, closePane = true, split = true, closeTab = true, git = true, runHere = true),
                workspaces = listOf(PaneSpace("w1", "persona", branch = "main")),
                tabs = listOf(PaneTab("w1:t1", "w1", "dev")),
                panes = listOf(
                    PaneItem("w1:p1", "pane:w1:p1", "w1:t1", "w1", agent = "claude", status = "working", cwd = "/home/me/persona", sessionId = "s1"),
                    PaneItem("w1:p2", "pane:w1:p2", "w1:t1", "w1", foreground = "zsh", cwd = "/home/me/persona"),
                ),
            ),
        ),
    )

    private fun saveShot(name: String, node: SemanticsNodeInteraction) {
        val dir = System.getProperty("persona.shots") ?: System.getenv("PERSONA_TERMINAL_SHOTS") ?: return
        val out = File(dir).also { it.mkdirs() }
        File(out, "$name.png").outputStream().use {
            assertTrue(node.captureToImage().asAndroidBitmap().compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }

    @Test fun tabAndPaneNodeActionsFlowAnd360dpCaptures() {
        val panes = FakePanes(fullResponse())
        val feedback = RecordingFeedback()
        val navigator = RecordingNavigator()
        val model = TerminalPanesViewModel(panes, FakeSessions(), FakeMachines())
        var dark by mutableStateOf(false)

        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides feedback) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("shot")) {
                        TerminalPanesScreen(model, navigator)
                    }
                }
            }
        }
        model.refresh()
        rule.waitForIdle()

        // Capture Glass Light and Glass Dark main list at 360dp
        saveShot("en-glass-light-tree", rule.onNodeWithTag("shot"))
        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        saveShot("en-glass-dark-tree", rule.onNodeWithTag("shot"))
        rule.runOnIdle { dark = false }
        rule.waitForIdle()

        // 1. Tab actions -> Rename tab
        rule.onNodeWithContentDescription("Tab actions").performClick()
        rule.waitForIdle()
        saveShot("en-glass-light-tab-sheet", rule.onNode(isDialog()))
        rule.onNodeWithText("Rename tab…").performClick()
        rule.waitForIdle()
        // Save is disabled while unchanged
        rule.onNodeWithText("Save").assertIsNotEnabled()
        rule.onNodeWithText("dev").performTextReplacement("build logs")
        rule.waitForIdle()
        saveShot("en-glass-light-rename-tab", rule.onNode(isDialog()))
        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals("renameTab:w1:t1:build logs:herdr", panes.calls.last())
        assertEquals("Tab renamed", feedback.notices.last())

        // 2. Tab actions -> Close tab confirmation (destructive, shows tab name and pane count)
        rule.onNodeWithContentDescription("Tab actions").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Close tab").performClick()
        rule.waitForIdle()
        rule.onNode(hasText("Close tab “dev”?") and hasAnyAncestor(isDialog())).assertExists()
        rule.onNode(hasText("Closes all 2 panes in this tab. Whatever runs in them stops. This can't be undone.") and hasAnyAncestor(isDialog())).assertExists()
        saveShot("en-glass-light-close-tab-dialog", rule.onNode(isDialog()))
        rule.onNode(hasText("Close tab") and hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()
        assertEquals("closeTab:w1:t1:herdr", panes.calls.last())
        assertEquals("Tab closed", feedback.notices.last())

        // 3. Pane actions on plain shell (2nd pane): Split right, Git fetch, Git push confirm, Run agent here
        val paneButtons = rule.onAllNodesWithContentDescription("Pane actions")
        paneButtons.assertCountEquals(2)
        paneButtons[1].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Split right").assertExists()
        rule.onNodeWithText("Split down").assertExists()
        rule.onNodeWithText("Run agent here…").assertExists()
        rule.onNodeWithText("Fetch").assertExists()
        rule.onNodeWithText("Pull").assertExists()
        rule.onNodeWithText("Push").assertExists()
        saveShot("en-glass-light-pane-sheet", rule.onNode(isDialog()))

        // Split right
        rule.onNodeWithText("Split right").performClick()
        rule.waitForIdle()
        assertEquals("split:w1:p2:right", panes.calls.last())
        assertEquals("Terminal split", feedback.notices.last())

        // Git fetch runs immediately
        rule.onAllNodesWithContentDescription("Pane actions")[1].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Fetch").performClick()
        rule.waitForIdle()
        assertEquals("git:fetch:w1:p2:null:null", panes.calls.last())
        assertEquals("Fetch: Remote updates fetched", feedback.notices.last())

        // Git push asks confirmation first with branch name
        rule.onAllNodesWithContentDescription("Pane actions")[1].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Push").performClick()
        rule.waitForIdle()
        rule.onNode(hasText("Push now?") and hasAnyAncestor(isDialog())).assertExists()
        saveShot("en-glass-light-git-push-dialog", rule.onNode(isDialog()))
        rule.onNode(hasText("Push now") and hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()
        assertEquals("git:push:w1:p2:null:null", panes.calls.last())
        assertEquals("Push: Pushed", feedback.notices.last())

        // Run agent here lists only eligible launchers (excludes Codex Legacy & Claude Desktop)
        rule.onAllNodesWithContentDescription("Pane actions")[1].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Run agent here…").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Claude Code").assertExists()
        rule.onNodeWithText("Codex").assertExists()
        rule.onNodeWithText("Codex Legacy").assertDoesNotExist()
        rule.onNodeWithText("Claude Desktop").assertDoesNotExist()
        saveShot("en-glass-light-run-agent-sheet", rule.onNode(isDialog()))
        rule.onNodeWithText("Codex").performClick()
        rule.waitForIdle()
        assertEquals("agent:w1:p2:codex", panes.calls.last())
        assertEquals(ChatRoute("desk", "sess-new"), navigator.routes.last())

        // Agent pane (1st pane) must NOT show Run agent here
        rule.onAllNodesWithContentDescription("Pane actions")[0].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Split right").assertExists()
        rule.onNodeWithText("Run agent here…").assertDoesNotExist()
    }

    @Test fun hostAbilitiesAndReadOnlyDeviceGateActionEntries() {
        val restricted = PanesResponse(
            listOf(
                PaneHost(
                    kind = "tern",
                    newTab = false,
                    abilities = PaneAbilities(rename = true, closePane = false, split = false, closeTab = false, git = false, runHere = false),
                    workspaces = listOf(PaneSpace("w1", "repo")),
                    tabs = listOf(PaneTab("w1:t1", "w1", "main")),
                    panes = listOf(PaneItem("w1:p1", "pane:w1:p1", "w1:t1", "w1", foreground = "zsh")),
                ),
            ),
        )
        val panes = FakePanes(restricted, writable = true)
        val model = TerminalPanesViewModel(panes, FakeSessions())
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                TerminalPanesScreen(model, RecordingNavigator())
            }
        }
        model.refresh()
        rule.waitForIdle()

        // Rename-only host: Tab actions visible (only Rename), no Workspace/Pane/Close buttons
        rule.onAllNodesWithContentDescription("Workspace actions").assertCountEquals(0)
        rule.onAllNodesWithContentDescription("Pane actions").assertCountEquals(0)
        rule.onAllNodesWithContentDescription("Close terminal").assertCountEquals(0)
        rule.onNodeWithContentDescription("Tab actions").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Rename tab…").assertExists()
        rule.onNodeWithText("Close tab").assertDoesNotExist()

        // Read-only device hides every mutating action even on a full-ability herdr host
        panes.response = fullResponse()
        panes.writable = false
        model.refresh()
        rule.waitForIdle()
        rule.onAllNodesWithContentDescription("Workspace actions").assertCountEquals(0)
        rule.onAllNodesWithContentDescription("Tab actions").assertCountEquals(0)
        rule.onAllNodesWithContentDescription("Pane actions").assertCountEquals(0)
        rule.onAllNodesWithContentDescription("Close terminal").assertCountEquals(0)
        rule.onNodeWithText("New tab").assertDoesNotExist()
    }

    @Test fun standaloneTerminalOverflowOffersSplitGitAndClosePaneActions() {
        val transport = FakeTerminal()
        val vm = TerminalViewModel(SessionKey("desk", "pane:w1:p2"), transport, preferences = MemoryTerminalPreferences(drive = false))
        val triggered = mutableListOf<String>()
        val quickActions = TerminalPaneQuickActions(
            canSplit = true,
            canGit = true,
            canClose = true,
            branch = "main",
            onSplit = { triggered += "split:${it.wire}" },
            onGit = { triggered += "git:${it.wire}" },
            onClosePane = { triggered += "close" },
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("shot")) {
                    TerminalScreen(vm, onBack = {}, sessionTitle = "persona › dev › Shell", paneActions = quickActions)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithContentDescription("Pane actions").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Split right").assertExists()
        rule.onNodeWithText("Split down").assertExists()
        rule.onNodeWithText("Git").assertExists()
        rule.onNodeWithText("Close this terminal").assertExists()
        rule.onNodeWithText("Split down").performClick()
        rule.waitForIdle()
        assertEquals(listOf("split:down"), triggered)

        rule.onNodeWithContentDescription("Pane actions").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Git").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Pull").performClick()
        rule.waitForIdle()
        assertEquals(listOf("split:down", "git:pull"), triggered)
    }
}

/** 360dp Simplified Chinese (zh-CN) Glass Light and Dark captures for visual review. */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
class TerminalPanesNodeActionsZhShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Test fun zhCn360dpMenuAndDialogs() {
        val response = PanesResponse(
            listOf(
                PaneHost(
                    kind = "herdr",
                    stream = true,
                    control = true,
                    newTab = true,
                    abilities = PaneAbilities(rename = true, closePane = true, split = true, closeTab = true, git = true, runHere = true),
                    workspaces = listOf(PaneSpace("w1", "persona", branch = "main")),
                    tabs = listOf(PaneTab("w1:t1", "w1", "开发环境")),
                    panes = listOf(
                        PaneItem("w1:p1", "pane:w1:p1", "w1:t1", "w1", agent = "claude", status = "working", cwd = "/home/me/persona", sessionId = "s1"),
                        PaneItem("w1:p2", "pane:w1:p2", "w1:t1", "w1", foreground = "zsh", cwd = "/home/me/persona"),
                    ),
                ),
            ),
        )
        val panes = object : TerminalPanes {
            override val available = MutableStateFlow(true)
            override suspend fun panes(machineId: String) = response
            override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) = NewPaneTab("p", "pane:p")
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine("desk", "主力开发机", online = true, home = "/home/me")))
            override val sessions = MutableStateFlow(listOf(Session(machineId = "desk", sessionId = "s1", title = "构建修复", status = "working")))
            override suspend fun refresh() = Unit
        }
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) = Unit
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val model = TerminalPanesViewModel(panes, sessions)
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("shot")) {
                    TerminalPanesScreen(model, navigator)
                }
            }
        }
        model.refresh()
        rule.waitForIdle()

        val dir = System.getProperty("persona.shots") ?: System.getenv("PERSONA_TERMINAL_SHOTS") ?: return
        val out = File(dir).also { it.mkdirs() }
        fun save(name: String, node: SemanticsNodeInteraction) {
            File(out, "$name.png").outputStream().use {
                assertTrue(node.captureToImage().asAndroidBitmap().compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }
        save("zh-glass-light-tree", rule.onNodeWithTag("shot"))
        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        save("zh-glass-dark-tree", rule.onNodeWithTag("shot"))

        rule.onAllNodesWithContentDescription("窗格操作")[1].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("向右拆分").assertExists()
        rule.onNodeWithText("在此运行 Agent…").assertExists()
        rule.onNodeWithText("拉取").assertExists()
        save("zh-glass-dark-pane-sheet", rule.onNode(isDialog()))
    }
}
