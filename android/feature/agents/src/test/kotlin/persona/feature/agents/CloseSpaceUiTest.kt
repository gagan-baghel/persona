package persona.feature.agents

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentOperationPreferences
import persona.core.contracts.api.AgentOperations
import persona.core.contracts.api.SpaceCloseAgent
import persona.core.contracts.api.SpaceClosePreview
import persona.core.contracts.api.SpaceClosePreviewRequest
import persona.core.contracts.api.SpaceCloseResult
import persona.core.contracts.api.SpaceCloseUndoResult
import persona.core.contracts.api.SpaceCloseWorkspace
import persona.core.designsystem.AppStyle
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.UiText
import persona.core.designsystem.rememberToastState
import persona.core.domain.sort.AgentSession
import persona.core.domain.sort.AgentSpace
import java.io.File

/**
 * 360dp Robolectric UI verification and Light/Dark visual captures for Close Space (#19208).
 * Writes PNGs to `-Dpersona.shots=<dir>` (or `build/close-space-shots` by default, outside git).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class CloseSpaceUiTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun shotsDir(): File = File(System.getProperty("persona.shots") ?: "build/close-space-shots").also { it.mkdirs() }

    private fun saveRoot(name: String) {
        val bitmap = rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap()
        File(shotsDir(), "$name.png").outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    private fun fakeOps(fullAccess: Boolean = true): AgentOperations = object : AgentOperations {
        override val scope = "ui-test/${System.nanoTime()}"
        override suspend fun pins() = AgentOperationPreferences()
        override suspend fun mutes() = AgentOperationPreferences()
        override suspend fun savePins(value: AgentOperationPreferences) {}
        override suspend fun saveMutes(value: AgentOperationPreferences) {}
        override suspend fun renameSession(key: SessionKey, title: String?, tabName: String?) {}
        override suspend fun renameSpace(machineId: String, workspaceId: String, name: String) {}
        override suspend fun closeSession(key: SessionKey) {}
        override suspend fun fullDeviceAccess(machineId: String) = fullAccess
        override suspend fun previewSpaceClose(machineId: String, request: SpaceClosePreviewRequest) = SpaceClosePreview(
            ready = true,
            token = "tok-ui",
            agents = listOf(SpaceCloseAgent("s1", "Backend refactor", "close")),
            workspace = SpaceCloseWorkspace("ws-1", "herdr", "close", dirty = 2),
        )
        override suspend fun confirmSpaceClose(machineId: String, token: String) = SpaceCloseResult(
            agents = listOf(SpaceCloseAgent("s1", "Backend refactor", "closed", archived = true)),
            workspace = SpaceCloseWorkspace("ws-1", "herdr", "closed"),
            undoToken = "undo-ui",
        )
        override suspend fun undoSpaceClose(machineId: String, undoToken: String) = SpaceCloseUndoResult(restored = listOf("s1"))
    }

    @Test fun closeSpaceActionAppearsOnlyOnFullAccessDevices() {
        val session = Session(
            machineId = "mac",
            sessionId = "s1",
            title = "Backend",
            cwd = "/code/app",
            status = "idle",
            workspaceId = "ws-1",
            spaceId = "ws-1",
            spaceName = "app",
            spaceKind = "herdr",
        )
        val space = AgentSpace("mac/ws-1", "app", listOf(AgentSession(session)))
        var full by mutableStateOf(false)
        var openedTarget: CloseSpaceTarget? = null

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                val toast = rememberToastState()
                val actions = rememberCloseSpaceActions(
                    api = fakeOps(fullAccess = full),
                    sessions = listOf(session),
                    onRefresh = {},
                    onRestored = {},
                    toast = toast,
                )
                actions?.ensureAccess("mac")
                val closeTarget = actions?.targetFor(space)
                val items = agentSpaceActions(
                    session = session,
                    pinned = false,
                    muted = false,
                    busy = false,
                    onPin = {},
                    onMute = {},
                    onRename = {},
                    onCloseSpace = closeTarget?.let { target -> { openedTarget = target } },
                )
                JActionSheet(items, onDismiss = {}, title = space.name)
            }
        }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Close Space…", useUnmergedTree = true).fetchSemanticsNodes().isEmpty())

        rule.runOnIdle { full = true }
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("Close Space…", useUnmergedTree = true).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("Close Space…").performClick()
        rule.waitForIdle()
        assertEquals(listOf("s1"), openedTarget?.sessions)
        assertEquals("ws-1", openedTarget?.workspaceId)
        assertEquals("herdr", openedTarget?.kind)
    }

    @Test fun previewBlockedAndConflictStatesRenderAndCapture360dpShots() {
        val readyPreview = SpaceClosePreview(
            ready = true,
            token = "tok-ready",
            agents = listOf(
                SpaceCloseAgent("s1", "Backend API migration", "close"),
                SpaceCloseAgent("s2", "Docs cleanup", "archive"),
                SpaceCloseAgent("s3", "Old scratchpad", "gone"),
            ),
            workspace = SpaceCloseWorkspace(
                workspaceId = "ws-herdr",
                kind = "herdr",
                action = "close",
                branch = "feat/close-space",
                dirty = 3,
            ),
        )
        val blockedPreview = SpaceClosePreview(
            ready = false,
            token = null,
            agents = listOf(
                SpaceCloseAgent("s1", "Release pipeline", "blocked", reason = "Working on a turn"),
                SpaceCloseAgent("s2", "Unit tests", "close"),
            ),
            workspace = SpaceCloseWorkspace(
                workspaceId = "ws-orca",
                kind = "orca",
                action = "keep",
                reason = "Only herdr terminal workspaces close automatically.",
            ),
        )
        val conflictError = CloseSpacePhase.Error(
            message = UiText.Res(R.string.agents_close_space_error_changed),
            needsFreshPreview = true,
            canRetry = true,
        )

        var dark by mutableStateOf(false)
        var phase by mutableStateOf<CloseSpacePhase>(CloseSpacePhase.Preview(readyPreview))
        var confirmed = 0
        var refreshed = 0

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                Box(
                    Modifier.fillMaxSize().background(PersonaTheme.palette.surfaceOpaque)
                        .padding(Tokens.Space.l).testTag("shot-root"),
                ) {
                    CloseSpaceSheetBody(
                        phase = phase,
                        onDismiss = {},
                        onConfirm = { confirmed++ },
                        onRefreshPreview = { refreshed++ },
                    )
                }
            }
        }

        // 1. Ready preview with herdr workspace + dirty files (Light + Dark)
        for (isDark in listOf(false, true)) {
            rule.runOnIdle { dark = isDark; phase = CloseSpacePhase.Preview(readyPreview) }
            rule.waitForIdle()
            rule.onNodeWithTag("close-space-confirm").assertIsEnabled()
            rule.onNodeWithTag("close-space-dirty").assertIsDisplayed()
            saveRoot("close-space-ready-${if (isDark) "dark" else "light"}")
        }
        rule.onNodeWithTag("close-space-confirm").performClick()
        assertEquals(1, confirmed)

        // 2. Blocked preview + workspace keep reason (Light + Dark)
        for (isDark in listOf(false, true)) {
            rule.runOnIdle { dark = isDark; phase = CloseSpacePhase.Preview(blockedPreview) }
            rule.waitForIdle()
            rule.onNodeWithTag("close-space-blocked").assertIsDisplayed()
            rule.onNodeWithTag("close-space-confirm").assertIsNotEnabled()
            rule.onNodeWithText("Working on a turn").assertIsDisplayed()
            rule.onNodeWithText("Only herdr terminal workspaces close automatically.").assertIsDisplayed()
            saveRoot("close-space-blocked-${if (isDark) "dark" else "light"}")
        }

        // 3. Conflict 409 space_changed recoverable error (Light + Dark)
        for (isDark in listOf(false, true)) {
            rule.runOnIdle { dark = isDark; phase = conflictError }
            rule.waitForIdle()
            rule.onNodeWithTag("close-space-error").assertIsDisplayed()
            rule.onNodeWithTag("close-space-retry").assertIsEnabled()
            saveRoot("close-space-conflict-${if (isDark) "dark" else "light"}")
        }
        rule.onNodeWithTag("close-space-retry").performClick()
        assertEquals(1, refreshed)
    }

    @Test fun undoBannerCaptures360dpShotsAndTriggersUndo() {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        val registry = CloseSpaceRegistry(scope)
        var undone = 0
        val ops = object : AgentOperations by fakeOps(fullAccess = true) {
            override suspend fun undoSpaceClose(machineId: String, undoToken: String): SpaceCloseUndoResult {
                undone++
                return SpaceCloseUndoResult(restored = listOf("s1"))
            }
        }
        registry.recordUndo(
            PendingSpaceCloseUndo(
                machineId = "mac",
                spaceName = "persona",
                undoToken = "undo-banner",
                expiresAtMillis = System.currentTimeMillis() + 600_000L,
                message = UiText.Res(R.string.agents_close_space_done),
                partial = false,
            ),
        )
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                val actions = CloseSpaceActions(ops, registry).apply {
                    pendingUndo = registry.pendingUndo.value
                }
                Column(
                    Modifier.fillMaxWidth().background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l).testTag("shot-root"),
                ) {
                    CloseSpaceUndoBanner(actions)
                }
            }
        }
        try {
            for (isDark in listOf(false, true)) {
                rule.runOnIdle { dark = isDark }
                rule.waitForIdle()
                rule.onNodeWithTag("close-space-undo-banner").assertIsDisplayed()
                saveRoot("close-space-undo-banner-${if (isDark) "dark" else "light"}")
            }
            rule.onNodeWithTag("close-space-undo-action").performClick()
            rule.waitUntil(5_000) { undone == 1 }
            assertEquals(1, undone)
        } finally {
            scope.cancel()
        }
    }
}
