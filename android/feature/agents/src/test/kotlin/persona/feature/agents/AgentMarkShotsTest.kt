package persona.feature.agents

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
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.*
import persona.core.contracts.api.*
import persona.core.designsystem.*
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.io.File
import java.time.Instant

/**
 * Each agent's mark before its state on its row (#6390), with hosting engine badges on Glass avatars; in every style
 * and appearance, the detailed and the compact list.
 * Written as PNGs to `build/agent-mark-shots/` (or `-Dpersona.shots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h1400dp-xhdpi")
class AgentMarkShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/agent-mark-shots").also { it.mkdirs() }

    private val now = Instant.now()
    private fun ago(minutes: Long) = now.minusSeconds(minutes * 60).toString()
    private val machines = listOf(Machine("mac", "MacBook Pro", online = true, engine = "herdr"))
    private val sessions = listOf(
        Session("mac", "s1", title = "整理发布说明", cwd = "/code/app", state = "working", spaceId = "w1", spaceName = "app",
            slotName = "1", lastText = "在写中文版", updatedAt = ago(1), paneId = "w1:p1", agent = "claude", agentSurface = "cli"),
        Session("mac", "s2", title = "修复订单列表的 N+1 查询", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
            slotName = "2", lastText = "改成一次 JOIN 了", updatedAt = ago(4), paneId = "w1:p2", agent = "codex", agentSurface = "desktop"),
        Session("mac", "s3", title = "TRAE CLI 的一个会话", cwd = "/code/app", state = "needs_you", spaceId = "w1", spaceName = "app",
            slotName = "3", lastText = "要跑测试吗？", updatedAt = ago(6), paneId = "w1:p3", agent = "traex", agentSurface = "cli"),
        Session("mac", "s4", title = "amp 的一个会话", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
            slotName = "4", lastText = "好的", updatedAt = ago(30), paneId = "w1:p4", agent = "amp"),
    ) + listOf("Grok" to "grok", "Antigravity CLI" to "agy", "OpenCode" to "opencode").mapIndexed { index, (name, agent) ->
        Session("mac", "mark-$agent", title = name, cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
            agent = agent, agentLabelHint = name, updatedAt = ago(8L + index))
    }

    private class Connection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>()
        override val lastHello: Hello get() = Hello(serverVersion = "1.0.0", protocol = 1)
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }
    private class Interactions : InteractionCenter {
        override val pending = MutableStateFlow<List<Interaction>>(emptyList())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) = Unit
    }
    private class Sender : MessageSender {
        override val outbox = MutableStateFlow<List<OutboxMessage>>(emptyList())
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
    }
    private class Repository(sessions: List<Session>, machines: List<Machine>) : SessionsRepository {
        override val sessions = MutableStateFlow(sessions)
        override val machines = MutableStateFlow(machines)
        override suspend fun refresh() = Unit
    }
    private object Nowhere : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private fun preferences(): AgentsPreferences {
        val store = object : DataStore<Preferences> {
            override val data = MutableStateFlow<Preferences>(emptyPreferences())
            override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences =
                transform(data.value).also { data.value = it }
        }
        val hub = object : HubPreferences {
            override val preferences = MutableStateFlow(HubPreferencesSnapshot())
            override suspend fun refresh() = Unit
            override suspend fun togglePin(path: String, space: Boolean) = Unit
            override suspend fun toggleMute(path: String, space: Boolean) = Unit
            override suspend fun markSeen(session: SessionKey, version: String) = Unit
        }
        return AgentsPreferences(store, hub)
    }

    @Test fun marksBeforeTheState() {
        val model = AgentsViewModel(Repository(sessions, machines), Interactions(), Connection(), Sender(), preferences())
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(Modifier.testTag("shot").width(400.dp).height(1100.dp).background(PersonaTheme.palette.background)) {
                    AgentsScreen(model, Nowhere, AgentsMetadata())
                }
            }
        }
        rule.waitForIdle()
        for (compact in listOf(false, true)) {
            if (compact) { rule.runOnIdle { model.compact() }; rule.waitForIdle() }
            for (s in AppStyle.entries) for (d in listOf(false, true)) {
                rule.runOnIdle { style = s; dark = d }
                rule.waitForIdle()
                val list = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                val name = "marks-${if (compact) "compact" else "list"}-${s.name.lowercase()}-${if (d) "dark" else "light"}.png"
                File(out(), name).outputStream().use { assertTrue(list.compress(Bitmap.CompressFormat.PNG, 100, it)) }
                val hosted = listOf("Claude Code（命令行版）", "Codex（桌面版）", "TRAE CLI（命令行版）", "amp")
                val unhosted = listOf("Grok", "Antigravity CLI", "OpenCode")
                val expected = if (s == AppStyle.Glass && !compact) hosted.map { "$it · herdr" } + unhosted
                    else hosted + unhosted
                for (said in expected) {
                    assertEquals("$said in $s ${if (d) "dark" else "light"} ${if (compact) "compact" else "list"}", 1,
                        rule.onAllNodesWithContentDescription(said, useUnmergedTree = true).fetchSemanticsNodes().size)
                }
            }
        }
    }

    @Test fun antigravityDesktopGeminiGrokAndOrcaBadgeShots() {
        val focusSessions = listOf(
            Session("mac", "shot-agy-desktop", title = "Antigravity Desktop", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
                agent = "antigravity-desktop", agentLabelHint = "Antigravity Desktop", model = "gemini-4-neon-xhigh", updatedAt = ago(1)),
            Session("mac", "shot-gemini", title = "Gemini CLI", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
                agent = "gemini", agentLabelHint = "Gemini CLI", model = "gemini-2.5-pro", updatedAt = ago(2)),
            Session("mac", "shot-grok", title = "Grok", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
                agent = "grok", agentLabelHint = "Grok", updatedAt = ago(3)),
            Session("mac", "shot-agy-orca", title = "Antigravity Orca", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
                agent = "agy", agentLabelHint = "Antigravity", host = "orca", agentSurface = "desktop", updatedAt = ago(4)),
            Session("mac", "shot-claude-orca", title = "Claude Orca", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
                agent = "claude", host = "orca", agentSurface = "desktop", updatedAt = ago(5)),
        )
        val model = AgentsViewModel(Repository(focusSessions, machines), Interactions(), Connection(), Sender(), preferences())
        val styleStore = AppStyleStore(rule.activity)
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides styleStore) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.testTag("focus-shot").width(400.dp).height(760.dp).background(PersonaTheme.palette.background)) {
                        AgentsScreen(model, Nowhere, AgentsMetadata())
                    }
                }
            }
        }
        rule.waitForIdle()
        try {
            for (backdrop in listOf(AgentIconBackdrop.None, AgentIconBackdrop.Circle)) {
                rule.runOnIdle { styleStore.setAgentIconBackdrop(backdrop) }
                for (d in listOf(false, true)) {
                    rule.runOnIdle { dark = d }
                    rule.waitForIdle()
                    val bitmap = rule.onNodeWithTag("focus-shot").captureToImage().asAndroidBitmap()
                    val suffix = "${backdrop.key}-${if (d) "dark" else "light"}"
                    File(out(), "focus-marks-$suffix.png").outputStream().use {
                        assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
                    }
                    for (said in listOf("Antigravity Desktop", "Gemini CLI", "Grok", "Antigravity（桌面版） · Orca", "Claude Code（桌面版） · Orca")) {
                        assertEquals("$said in $suffix", 1,
                            rule.onAllNodesWithContentDescription(said, useUnmergedTree = true).fetchSemanticsNodes().size)
                    }
                }
            }
        } finally {
            styleStore.setAgentIconBackdrop(AgentIconBackdrop.None)
        }
    }

    @Test fun driverDescriptorLightAndDarkShots() {
        val futureDriver = DriverDescriptorWire(
            family = DriverFamily.Unknown("future-driver"),
            displayName = "Quantum Agent",
            icon = DriverIconWire(kind = DriverIconKind.Builtin, key = "future"),
            brand = DriverBrandWire(glyph = "Q"),
        )
        val extDriver = DriverDescriptorWire(
            family = DriverFamily.Unknown("acme/nebula"),
            displayName = "Nebula CLI",
            icon = DriverIconWire(kind = DriverIconKind.Extension, path = "icons/nebula.svg"),
        )
        val descriptorSessions = listOf(
            Session("mac", "d-claude", title = "Descriptor Claude", cwd = "/code/app", state = "working", spaceId = "w1", spaceName = "app",
                agent = "claude", agentSurface = "cli", driver = BuiltinDrivers.Claude, updatedAt = ago(1)),
            Session("mac", "d-codex", title = "Descriptor Codex", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
                agent = "codex", agentSurface = "desktop", driver = BuiltinDrivers.Codex, updatedAt = ago(2)),
            Session("mac", "d-traex", title = "Descriptor TRAE CLI", cwd = "/code/app", state = "needs_you", spaceId = "w1", spaceName = "app",
                agent = "traex", agentSurface = "cli", driver = BuiltinDrivers.Traex, updatedAt = ago(3)),
            Session("mac", "d-agy", title = "Descriptor Antigravity", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
                agent = "agy", driver = BuiltinDrivers.Agy, updatedAt = ago(4)),
            Session("mac", "d-future", title = "Descriptor Unknown Glyph", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
                agent = null, model = "claude-sonnet-4", driver = futureDriver, updatedAt = ago(5)),
            Session("mac", "d-ext", title = "Descriptor Extension Letter", cwd = "/code/app", state = "unread", spaceId = "w1", spaceName = "app",
                agent = "acme/nebula", driver = extDriver, updatedAt = ago(6)),
        )
        val model = AgentsViewModel(Repository(descriptorSessions, machines), Interactions(), Connection(), Sender(), preferences())
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("driver-shot").width(400.dp).height(960.dp).background(PersonaTheme.palette.background)) {
                    AgentsScreen(model, Nowhere, AgentsMetadata())
                }
            }
        }
        rule.waitForIdle()
        for (d in listOf(false, true)) {
            rule.runOnIdle { dark = d }
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("driver-shot").captureToImage().asAndroidBitmap()
            val suffix = if (d) "dark" else "light"
            File(out(), "driver-descriptors-$suffix.png").outputStream().use {
                assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
            for (said in listOf("Claude Code（命令行版）", "Codex（桌面版）", "TRAE CLI（命令行版）", "Antigravity", "Quantum Agent", "Nebula CLI")) {
                assertEquals("$said in $suffix", 1,
                    rule.onAllNodesWithContentDescription(said, useUnmergedTree = true).fetchSemanticsNodes().size)
            }
        }
    }
}
