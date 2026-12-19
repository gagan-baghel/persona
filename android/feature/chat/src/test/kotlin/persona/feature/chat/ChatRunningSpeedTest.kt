package persona.feature.chat

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.LiveEvent
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionLive
import persona.core.contracts.TokenUsage
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaPalette
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.SessionTokenRateCache
import persona.core.domain.TokenRate

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h840dp-xhdpi")
class ChatRunningSpeedTest {
    @get:Rule val rule = createComposeRule()

    private val context: Context get() = ApplicationProvider.getApplicationContext()

    @Before fun setUp() {
        SessionTokenRateCache.clear()
        context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    @After fun tearDown() {
        SessionTokenRateCache.clear()
        context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    private class FakeHubConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 32)
        override fun reconnect() = Unit
        override fun send(message: JsonObject): Boolean = true
    }

    private fun contrastRatio(fg: Color, bg: Color): Float {
        val l1 = fg.luminance()
        val l2 = bg.luminance()
        return (maxOf(l1, l2) + 0.05f) / (minOf(l1, l2) + 0.05f)
    }

    @Test fun agentChatShowsTpsByDefaultAndOpensDetailSheetWhileEmptyDataRendersZeroChrome() {
        val store = AppStyleStore(context)
        val key = SessionKey("dev-box", "agent-1")
        val timedItems = listOf(
            Item("u1", 1, ts = "2026-12-12T02:00:00Z", role = "user", kind = "text", text = "Benchmark turn one"),
            Item(
                "a1",
                2,
                ts = "2026-12-12T02:00:04Z",
                role = "assistant",
                kind = "text",
                text = "First benchmark reply.",
                usage = listOf(TokenUsage(output = 140)),
            ),
            Item("u2", 3, ts = "2026-12-12T02:00:10Z", role = "user", kind = "text", text = "Benchmark turn two"),
            Item(
                "a2",
                4,
                ts = "2026-12-12T02:00:15Z",
                role = "assistant",
                kind = "text",
                text = "Second benchmark reply.",
                usage = listOf(TokenUsage(output = 210)),
            ),
        )
        val snapshotFlow = MutableStateFlow(ChatSnapshot(items = emptyList(), loading = false))
        val sessionFlow = MutableStateFlow(
            listOf(Session(machineId = key.machineId, sessionId = key.sessionId, title = "Agent Benchmark", status = "idle", state = "idle", agent = "claude")),
        )
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = snapshotFlow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Dev Box", online = true)))
            override val sessions = sessionFlow
            override suspend fun refresh() = Unit
        }
        val hub = FakeHubConnection()

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ChatScreen(
                        sessionKey = key,
                        repository = chats,
                        sender = sender,
                        interactions = interactions,
                        sessions = sessionsRepo,
                        onBack = {},
                        renderStyle = ChatRenderStyle.Agent,
                        chrome = ChatChromeBindings(connection = hub),
                    )
                }
            }
        }
        rule.waitForIdle()
        // Empty transcript & no live data: zero TPS pill rendered.
        assertTrue(rule.onAllNodesWithTag("chat-running-speed-pill").fetchSemanticsNodes().isEmpty())

        // Populate timed turns: Agent session displays settled latest-turn 42 tok/s (210 / 5s) by default.
        snapshotFlow.value = ChatSnapshot(items = timedItems, loading = false)
        rule.waitUntil(10_000) { rule.onAllNodesWithTag("chat-running-speed-pill").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithTag("chat-running-speed-pill").assertIsDisplayed()
        rule.onNodeWithText("42 tok/s").assertIsDisplayed()

        // Tap opens speed detail sheet with Latest turn, Average, Output, Peak, Duration, and Recent turns.
        rule.onNodeWithTag("chat-running-speed-pill").performClick()
        rule.waitForIdle()
        rule.onNode(isDialog() and androidx.compose.ui.test.hasAnyDescendant(hasTestTag("chat-running-speed-latest"))).assertExists()
        rule.onNodeWithTag("chat-running-speed-latest").assertIsDisplayed()
        rule.onNodeWithTag("chat-running-speed-average").assertIsDisplayed()
        rule.onNodeWithTag("chat-running-speed-output").assertIsDisplayed()
        rule.onNodeWithTag("chat-running-speed-peak").assertIsDisplayed()
        rule.onNodeWithTag("chat-running-speed-duration").assertIsDisplayed()
        rule.onNodeWithTag("chat-running-speed-recent-turns").assertIsDisplayed()
    }

    @Test fun assistantChatHidesTpsByDefaultAndShowsLiveAndSettledTpsWhenOptInSettingEnabled() {
        val store = AppStyleStore(context)
        val key = SessionKey("hub", "assistant-main")
        val items = listOf(
            Item("u1", 1, ts = "2026-12-12T02:00:00Z", role = "user", kind = "text", text = "Summarize my week"),
            Item(
                "a1",
                2,
                ts = "2026-12-12T02:00:05Z",
                role = "assistant",
                kind = "text",
                text = "Here is your weekly summary.",
                usage = listOf(TokenUsage(output = 240)),
            ),
        )
        val snapshotFlow = MutableStateFlow(ChatSnapshot(items = items, loading = false))
        val sessionFlow = MutableStateFlow(
            listOf(Session(machineId = key.machineId, sessionId = key.sessionId, title = "Persona", assistant = true, status = "idle", state = "idle")),
        )
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = snapshotFlow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Hub", online = true)))
            override val sessions = sessionFlow
            override suspend fun refresh() = Unit
        }
        val hub = FakeHubConnection()

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ChatScreen(
                        sessionKey = key,
                        repository = chats,
                        sender = sender,
                        interactions = interactions,
                        sessions = sessionsRepo,
                        onBack = {},
                        renderStyle = ChatRenderStyle.Assistant,
                        chrome = ChatChromeBindings(connection = hub),
                    )
                }
            }
        }
        rule.waitUntil(10_000) { rule.onAllNodesWithText("Here is your weekly summary.", substring = true).fetchSemanticsNodes().isNotEmpty() }
        // Default OFF: Assistant chat stays minimal with zero TPS pill.
        assertTrue(rule.onAllNodesWithTag("chat-running-speed-pill").fetchSemanticsNodes().isEmpty())

        // Enabling opt-in setting reveals settled latest-turn 48 tok/s (240 / 5s).
        rule.runOnIdle { store.setAssistantTokenSpeed(true) }
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("chat-running-speed-pill").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("48 tok/s").assertIsDisplayed()

        // Start a live turn and emit LiveEvent token readings across >=3s with sub-second timestamps.
        sessionFlow.value = listOf(
            Session(
                machineId = key.machineId,
                sessionId = key.sessionId,
                title = "Persona",
                assistant = true,
                status = "working",
                state = "working",
                stateSince = "2026-12-12T02:05:00.000Z",
            ),
        )
        rule.waitForIdle()
        for (sec in 1..5) {
            hub.events.tryEmit(
                LiveEvent(
                    key.machineId,
                    key.sessionId,
                    SessionLive(
                        verb = "Replying",
                        elapsedSeconds = sec,
                        tokensDown = sec * 60,
                        at = "2026-12-12T02:05:0$sec.000Z",
                    ),
                ),
            )
            rule.waitForIdle()
        }
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("60 tok/s", substring = true).fetchSemanticsNodes().isNotEmpty()
        }

        // Ignore LiveEvent frames belonging to another session while working.
        hub.events.tryEmit(
            LiveEvent(
                key.machineId,
                "other-session",
                SessionLive(verb = "Replying", elapsedSeconds = 5, tokensDown = 9_999, at = "2026-12-12T02:05:05.500Z"),
            ),
        )
        rule.waitForIdle()
        rule.onNodeWithText("60 tok/s", substring = true).assertIsDisplayed()

        // Start a second turn in the same open ChatScreen (new stateSince) and verify turnKey updates cleanly without
        // retaining Turn 1's 60 tok/s before Turn 2 measures its own 30 tok/s sample.
        sessionFlow.value = listOf(
            Session(
                machineId = key.machineId,
                sessionId = key.sessionId,
                title = "Persona",
                assistant = true,
                status = "working",
                state = "working",
                stateSince = "2026-12-12T02:06:00.000Z",
            ),
        )
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithTag("chat-running-speed-pill").fetchSemanticsNodes().isEmpty())
        for (sec in 1..5) {
            hub.events.tryEmit(
                LiveEvent(
                    key.machineId,
                    key.sessionId,
                    SessionLive(
                        verb = "Replying",
                        elapsedSeconds = sec,
                        tokensDown = sec * 30,
                        at = "2026-12-12T02:06:0$sec.000Z",
                    ),
                ),
            )
            rule.waitForIdle()
        }
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("30 tok/s", substring = true).fetchSemanticsNodes().isNotEmpty()
        }

        // Disabling opt-in setting hides TPS immediately again.
        rule.runOnIdle { store.setAssistantTokenSpeed(false) }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithTag("chat-running-speed-pill").fetchSemanticsNodes().isEmpty())
    }

    @Test fun rendersReadableContrastAcrossGlassBriefAndBoardInLightAndDarkModes() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var sheetVisible by mutableStateOf(false)
        var capturedPalette: PersonaPalette? = null

        val breakdown = TokenRate.SpeedBreakdown(
            rate = 54.2,
            average = 48.6,
            peak = 68.0,
            outputTokens = 1_240,
            elapsedSeconds = 25L,
            samples = listOf(
                TokenRate.RateSample(3_000L, 41.0),
                TokenRate.RateSample(8_000L, 49.5),
                TokenRate.RateSample(15_000L, 68.0),
                TokenRate.RateSample(25_000L, 54.2),
            ),
            recentTurns = listOf(
                TokenRate.TurnSpeedPoint(1, 41.0, 320, 7_800L),
                TokenRate.TurnSpeedPoint(2, 48.6, 540, 11_100L),
                TokenRate.TurnSpeedPoint(3, 54.2, 1_240, 25_000L),
            ),
            live = true,
        )

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                val p = PersonaTheme.palette
                SideEffect { capturedPalette = p }
                Box(
                    Modifier
                        .fillMaxSize()
                        .background(p.background)
                        .padding(Tokens.Space.m)
                        .testTag("tps-style-shot"),
                ) {
                    Column(Modifier.fillMaxWidth()) {
                        ChatRunningSpeedBar(breakdown = breakdown)
                    }
                    if (sheetVisible) {
                        ChatRunningSpeedSheet(breakdown = breakdown, onDismiss = { sheetVisible = false })
                    }
                }
            }
        }

        val shotsDir = System.getProperty("persona.shots")?.takeIf { it.isNotBlank() }?.let { File(it).also(File::mkdirs) }
        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }

        for (appStyle in AppStyle.entries) {
            for (darkTheme in listOf(false, true)) {
                val modeName = "${appStyle.name.lowercase()}-${if (darkTheme) "dark" else "light"}"
                rule.runOnIdle {
                    style = appStyle
                    dark = darkTheme
                    sheetVisible = false
                }
                rule.waitForIdle()
                val pillNode = rule.onNodeWithTag("chat-running-speed-pill")
                pillNode.assertIsDisplayed()
                val pillTouch = pillNode.fetchSemanticsNode().touchBoundsInRoot
                assertTrue("$modeName pill touch height (${pillTouch.height}) >= 48dp", pillTouch.height >= minTouchPx - 0.5f)
                assertTrue("$modeName pill touch width (${pillTouch.width}) >= 48dp", pillTouch.width >= minTouchPx - 0.5f)

                val palette = rule.runOnIdle { checkNotNull(capturedPalette) }
                val pillContrast = contrastRatio(palette.ink, palette.surfaceOpaque)
                val mutedPillContrast = contrastRatio(palette.ink2, palette.surfaceOpaque)
                val sheetContainer = if (appStyle == AppStyle.Brief) palette.background else palette.surfaceOpaque
                val sheetHeroContrast = contrastRatio(palette.ink, sheetContainer)
                assertTrue("$modeName live pill contrast ($pillContrast) must be >= 4.5", pillContrast >= 4.5f)
                assertTrue("$modeName settled pill contrast ($mutedPillContrast) must be >= 3.0", mutedPillContrast >= 3.0f)
                assertTrue("$modeName sheet primary contrast ($sheetHeroContrast) must be >= 4.5", sheetHeroContrast >= 4.5f)

                if (shotsDir != null) {
                    val pillBmp = rule.onNodeWithTag("tps-style-shot").captureToImage().asAndroidBitmap()
                    File(shotsDir, "robolectric-pill-$modeName.png").outputStream().use {
                        check(pillBmp.compress(Bitmap.CompressFormat.PNG, 100, it))
                    }
                }

                rule.runOnIdle { sheetVisible = true }
                rule.waitForIdle()
                rule.onNodeWithTag("chat-running-speed-latest").assertIsDisplayed()
                rule.onNodeWithTag("chat-running-speed-sparkline").assertIsDisplayed()
                if (shotsDir != null) {
                    val sheetBmp = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
                    File(shotsDir, "robolectric-sheet-$modeName.png").outputStream().use {
                        check(sheetBmp.compress(Bitmap.CompressFormat.PNG, 100, it))
                    }
                }
            }
        }
    }
}
