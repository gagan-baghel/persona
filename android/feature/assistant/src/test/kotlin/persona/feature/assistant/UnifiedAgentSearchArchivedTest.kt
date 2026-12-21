package persona.feature.assistant

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.ArchiveSource
import persona.core.contracts.GroupKeys
import persona.core.contracts.Session
import persona.core.contracts.api.AgentSearchResult
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class UnifiedAgentSearchArchivedTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Test fun mergeUnifiedAgentSearchPreservesHubOrderAndIncludesArchivedAndUncoveredHubs() {
        val localPrimary = Session("mac-1", "live-1", title = "Quarterly deploy", updatedAt = "2026-12-01T10:00:00Z")
        val secondaryMachine = GroupKeys.machine("mac-2", "g1a2b3c4d")
        val localSecondary = Session(secondaryMachine, "work-1", title = "Quarterly metrics", updatedAt = "2026-12-01T09:00:00Z")
        val archivedRemote = Session(
            "mac-1",
            "arch-1",
            title = "Quarterly retro",
            archived = true,
            archiveSource = ArchiveSource(kind = "task_retired"),
            updatedAt = "2026-11-30T08:00:00Z",
        )
        // Blank query returns active local rows only.
        val blank = mergeUnifiedAgentSearchRows(
            query = "",
            localAgents = listOf(localPrimary, localSecondary, archivedRemote),
            remote = AgentSearchResult(listOf(archivedRemote), setOf(null)),
            agentMachines = mapOf("mac-1" to "Studio", secondaryMachine to "Work Mac"),
            pinnedAgents = emptySet(),
        )
        assertEquals(listOf(localPrimary.key, localSecondary.key), blank.map { it.key })

        // Non-blank query uses primary hub's ranked results (including archived) + uncovered secondary hub's local fallback.
        val merged = mergeUnifiedAgentSearchRows(
            query = "Quarterly",
            localAgents = listOf(localPrimary, localSecondary),
            remote = AgentSearchResult(listOf(archivedRemote, localPrimary), setOf(null)),
            agentMachines = mapOf("mac-1" to "Studio", secondaryMachine to "Work Mac"),
            pinnedAgents = emptySet(),
        )
        assertEquals(listOf(archivedRemote.key, localPrimary.key, localSecondary.key), merged.map { it.key })
    }

    @Test fun unifiedAgentSearchDisplaysArchivedChipAndOriginAndOpensArchivedSession() {
        val active = Session("mac-1", "live-1", title = "Quarterly rollout", cwd = "/code/persona", updatedAt = "2026-12-01T10:00:00Z")
        val archived = Session(
            machineId = "mac-1",
            sessionId = "arch-1",
            title = "Quarterly release retro",
            cwd = "/code/persona",
            archived = true,
            archiveSource = ArchiveSource(kind = "space_close", client = "macos-app", device = "MacBook"),
            updatedAt = "2026-11-28T09:00:00Z",
        )
        var openedSession: Session? = null
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(640.dp).testTag("unified-search-shot")) {
                    AssistantFullSearch(
                        chats = emptyList(),
                        known = emptyList(),
                        searchOn = false,
                        management = null,
                        hubKey = "test-hub",
                        words = ConversationWords("Chat", "Hand to Persona", "Hand to Persona: %1\$s"),
                        onOpen = {},
                        onDismiss = {},
                        initialQuery = "Quarterly",
                        overlay = false,
                        agents = listOf(active),
                        agentMachines = mapOf("mac-1" to "MacBook Pro"),
                        agentsFirst = true,
                        agentSearch = { _, _ -> AgentSearchResult(listOf(active, archived), setOf(null)) },
                        onOpenAgentSession = { openedSession = it },
                    )
                }
            }
        }
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()
        rule.onNodeWithText("Quarterly rollout").assertIsDisplayed()
        rule.onNodeWithText("Quarterly release retro").assertIsDisplayed()
        rule.onNodeWithText("Archived").assertIsDisplayed()
        rule.onNodeWithText("Archived when the space closed · Mac · MacBook", substring = true).assertIsDisplayed()
        saveShot("unified-agent-search-en-light")

        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        saveShot("unified-agent-search-en-dark")

        rule.onNodeWithText("Quarterly release retro").performClick()
        rule.waitForIdle()
        assertEquals(archived.key, openedSession?.key)
    }

    @Test fun recompositionWithFreshAgentSearchLambdaDoesNotRetriggerSearch() {
        val active = Session("mac-1", "live-1", title = "Quarterly rollout", cwd = "/code/persona", updatedAt = "2026-12-01T10:00:00Z")
        val archived = Session(
            machineId = "mac-1",
            sessionId = "arch-1",
            title = "Quarterly release retro",
            cwd = "/code/persona",
            archived = true,
            archiveSource = ArchiveSource(kind = "user"),
            updatedAt = "2026-11-28T09:00:00Z",
        )
        var recomposeTick by mutableStateOf(0)
        var searchCalls = 0
        rule.setContent {
            val tick = recomposeTick
            // Intentionally allocate a brand-new lambda on every recomposition to verify LaunchedEffect stability.
            val freshSearch: suspend (String, Int) -> AgentSearchResult? = { _, _ ->
                searchCalls += 1 + (tick - tick)
                AgentSearchResult(listOf(active, archived), setOf(null))
            }
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(640.dp)) {
                    AssistantFullSearch(
                        chats = emptyList(),
                        known = emptyList(),
                        searchOn = false,
                        management = null,
                        hubKey = "stable-hub",
                        words = ConversationWords("Chat", "Hand to Persona", "Hand to Persona: %1\$s"),
                        onOpen = {},
                        onDismiss = {},
                        initialQuery = "Quarterly",
                        overlay = false,
                        agents = listOf(active),
                        agentMachines = mapOf("mac-1" to "MacBook Pro"),
                        agentsFirst = true,
                        agentSearch = freshSearch,
                        onOpenAgentSession = {},
                    )
                }
            }
        }
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()
        assertEquals(1, searchCalls)
        rule.onNodeWithText("Quarterly release retro").assertIsDisplayed()

        repeat(3) {
            rule.runOnIdle { recomposeTick += 1 }
            rule.mainClock.advanceTimeBy(300)
            rule.waitForIdle()
        }
        assertEquals(1, searchCalls)
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
    fun zhCnUnifiedAgentSearchDisplaysArchivedChipAndOrigin() {
        val active = Session("mac-1", "live-1", title = "季度发布检查单", cwd = "/code/persona", updatedAt = "2026-12-01T10:00:00Z")
        val archived = Session(
            machineId = "mac-1",
            sessionId = "arch-1",
            title = "季度发布复盘",
            cwd = "/code/persona",
            archived = true,
            archiveSource = ArchiveSource(kind = "space_close", client = "macos-app", device = "MacBook"),
            updatedAt = "2026-11-28T09:00:00Z",
        )
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(640.dp).testTag("unified-search-shot")) {
                    AssistantFullSearch(
                        chats = emptyList(),
                        known = emptyList(),
                        searchOn = false,
                        management = null,
                        hubKey = "test-hub-zh",
                        words = ConversationWords("新对话", "转给 Persona", "转给 Persona：%1\$s"),
                        onOpen = {},
                        onDismiss = {},
                        initialQuery = "季度",
                        overlay = false,
                        agents = listOf(active),
                        agentMachines = mapOf("mac-1" to "MacBook Pro"),
                        agentsFirst = true,
                        agentSearch = { _, _ -> AgentSearchResult(listOf(active, archived), setOf(null)) },
                        onOpenAgentSession = {},
                    )
                }
            }
        }
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()
        rule.onNodeWithText("季度发布检查单").assertIsDisplayed()
        rule.onNodeWithText("季度发布复盘").assertIsDisplayed()
        rule.onNodeWithText("已归档").assertIsDisplayed()
        rule.onNodeWithText("关闭空间时归档 · Mac · MacBook", substring = true).assertIsDisplayed()
        saveShot("unified-agent-search-zh-light")

        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        saveShot("unified-agent-search-zh-dark")
    }

    private fun saveShot(name: String) {
        val dirPath = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))?.takeIf(String::isNotBlank) ?: return
        val dir = File(dirPath).also { it.mkdirs() }
        val bitmap = rule.onNodeWithTag("unified-search-shot").captureToImage().asAndroidBitmap()
        File(dir, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}
