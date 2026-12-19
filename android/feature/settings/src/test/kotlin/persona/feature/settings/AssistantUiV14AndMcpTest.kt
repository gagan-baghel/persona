package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.AssistantViewAnswer
import persona.core.contracts.api.TasksApi
import persona.core.contracts.api.VisualAnswersDensity
import persona.core.contracts.generated.ExtensionAction
import persona.core.contracts.generated.ExtensionAssistantHTMLActionInput
import persona.core.contracts.generated.ExtensionButtonComponent
import persona.core.contracts.generated.ExtensionDataModel
import persona.core.contracts.generated.ExtensionSetActionTarget
import persona.core.contracts.generated.ExtensionSurfaceBeginFrame
import persona.core.contracts.generated.ExtensionSurfaceID
import persona.core.contracts.generated.ExtensionSurfacePatchItemFrame
import persona.core.contracts.generated.ExtensionSurfacePatchSectionFrame
import persona.core.contracts.generated.ExtensionViewAction
import persona.core.contracts.generated.ExtensionViewActionInput
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AssistantVisualSettings
import persona.core.designsystem.LocalAssistantCards
import persona.core.designsystem.LocalAssistantVisualSettings
import persona.core.designsystem.LocalThemeAccent
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.ThemeColor
import persona.core.designsystem.Tokens
import persona.core.domain.views.AssistantCardActions
import persona.core.domain.views.AssistantCardsHost
import persona.core.domain.views.AssistantViewStore
import persona.core.domain.views.SurfaceStreamReducer
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h2400dp-xhdpi")
class AssistantUiV14AndMcpTest {
    @get:Rule val rule = createComposeRule()

    private fun repoFile(relPath: String): String =
        generateSequence(File(System.getProperty("persona.repo.root") ?: System.getProperty("user.dir")).absoluteFile) { it.parentFile }
            .map { File(it, relPath) }.first { it.exists() }.readText()

    private class FakeApi : TasksApi {
        override val features = kotlinx.coroutines.flow.MutableStateFlow(setOf("assistant_views", "assistant_html_bridge"))
        val sent = mutableListOf<Pair<String, ExtensionViewActionInput>>()
        override suspend fun todos() = emptyList<Todo>()
        override suspend fun feed(conversation: String, since: String?) = FeedResponse()
        override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
        override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
        override suspend fun retryTask(todoId: String): Todo = error("unused")
        override suspend fun removeTask(todoId: String) = Unit
        override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
        override suspend fun today(conversation: String): FeedItem = error("unused")
        override suspend fun mainConversation(): String? = null
        override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        override suspend fun viewAction(conversation: String, key: String, input: ExtensionViewActionInput): AssistantViewAnswer {
            sent += key to input
            return AssistantViewAnswer.Recorded(
                ExtensionViewAction(key = key, action = input.action, values = input.values, clientMsgId = input.clientMsgId, status = "sent", revision = 1, at = "2026-12-05T12:00:00Z"),
            )
        }
        override suspend fun viewHtmlAction(conversation: String, key: String, input: ExtensionAssistantHTMLActionInput): AssistantViewAnswer = error("unused")
    }

    @Test fun htmlThemeTokensInjectAllSemanticVarsAcrossStylesLightDarkAndThemeColor() {
        var captured: HtmlThemeTokens? = null
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var accent by mutableStateOf(ThemeColor.Style.preset)

        rule.setContent {
            CompositionLocalProvider(LocalThemeAccent provides accent) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    captured = HtmlThemeTokens.from(PersonaTheme.palette, PersonaTheme.shapes)
                }
            }
        }

        val accentByCombo = HashSet<String>()
        for (s in AppStyle.entries) {
            for (d in listOf(false, true)) {
                style = s; dark = d; accent = ThemeColor.Style.preset
                rule.waitForIdle()
                val tokens = requireNotNull(captured)
                assertEquals(if (d) "dark" else "light", tokens.colorScheme)
                for (name in HtmlThemeTokens.RequiredVariables) {
                    assertTrue("Missing $name for $s dark=$d", tokens.variables[name]?.isNotBlank() == true)
                }
                val doc = AssistantHtmlSandbox.document("<p>hi</p>", bridge = true, theme = tokens, enableMorphDom = true)
                assertTrue(doc.indexOf("Content-Security-Policy") < doc.indexOf("persona-theme"))
                assertTrue(doc.contains("--p-surface:"))
                assertTrue(doc.contains("bridgeVersion:'1.1'"))
                assertTrue(doc.contains("__personaMorphHtml"))
                assertTrue(tokens.toUpdateScript().contains("setProperty('--p-accent'"))
                assertEquals(if (d) "#0f0f11" else "#ffffff", tokens.variables["--p-page"])
                assertEquals(if (d) "#18181b" else "#f6f6f4", tokens.variables["--p-surface"])
                assertEquals(if (d) "#222226" else "#ecece8", tokens.variables["--p-inset"])
                assertEquals(if (d) "#f0f0f2" else "#18181b", tokens.variables["--p-ink"])
                assertEquals(if (d) "#729ad1" else "#3b6399", tokens.variables["--p-accent"])
                assertEquals(if (d) "#5da590" else "#397867", tokens.variables["--p-green"])
                assertEquals(if (d) "#d89f6e" else "#c98a55", tokens.variables["--p-orange"])
                assertEquals(if (d) "#dc8671" else "#bf6550", tokens.variables["--p-red"])
                assertEquals(if (d) "#9c92d4" else "#6d62a6", tokens.variables["--p-ai"])
                assertEquals("20px", tokens.variables["--p-radius-card"])
                accentByCombo += "${s.name}:$d:${tokens.variables["--p-surface"]}"
            }
        }
        assertEquals(6, accentByCombo.size)

        // ThemeColor override updates --p-accent
        style = AppStyle.Glass; dark = false; accent = ThemeColor.Style.preset
        rule.waitForIdle()
        val defaultAccent = captured!!.variables["--p-accent"]
        accent = ThemeColor.Coral.preset
        rule.waitForIdle()
        val coralAccent = captured!!.variables["--p-accent"]
        assertTrue("Coral ThemeColor must update --p-accent", defaultAccent != coralAccent)
    }

    @Test fun resizeObserverAndSep1865BridgeEnforceSecurityAndBounds() {
        val policy = HtmlBridgePolicy()
        // Resize clamping [44..640], capped at CONTENT_MOST = 100_000, never alters asking/declines
        assertEquals(44, policy.readResize("""{"kind":"resize","height":12}""", true, 1, 1))
        assertEquals(360, policy.readResize("""{"kind":"resize","height":359.2}""", true, 1, 1))
        assertEquals(640, policy.readResize("""{"kind":"resize","height":2400}""", true, 1, 1))
        assertNull(policy.readResize("""{"kind":"resize","height":100001}""", true, 1, 1))
        assertNull(policy.readResize("""{"kind":"resize","height":-5}""", true, 1, 1))
        assertNull(policy.readResize("""{"kind":"resize","height":200}""", false, 1, 1))
        assertFalse(policy.asking)
        assertEquals(0, policy.declines)

        val ctx = Sep1865HostContext(theme = null, locale = "zh-Hans-CN", displayMode = "inline", containerWidthDp = 390)

        // ui/initialize
        val initEvent = Sep1865BridgeAdapter.handleInbound(
            """{"kind":"mcp_rpc","payload":{"jsonrpc":"2.0","id":1,"method":"ui/initialize","params":{}}}""",
            mainFrame = true, instance = 1, current = 1, policy = policy, context = ctx,
        ) as Sep1865HostEvent.ReplyJsonRpc
        val result = initEvent.payload["result"] as JsonObject
        assertEquals(Sep1865BridgeAdapter.ProtocolVersion, (result["protocolVersion"] as JsonPrimitive).contentOrNull)
        assertEquals(JsonPrimitive(false), (result["hostCapabilities"] as JsonObject)["network"])

        // ui/size-changed
        val sizeEvent = Sep1865BridgeAdapter.handleInbound(
            """{"kind":"mcp_rpc","payload":{"jsonrpc":"2.0","id":2,"method":"ui/size-changed","params":{"height":420}}}""",
            mainFrame = true, instance = 1, current = 1, policy = policy, context = ctx,
        ) as Sep1865HostEvent.Resize
        assertEquals(420, sizeEvent.heightDp)

        // ui/request-display-mode (side_panel maps to fullscreen on mobile)
        val modeEvent = Sep1865BridgeAdapter.handleInbound(
            """{"kind":"mcp_rpc","payload":{"jsonrpc":"2.0","id":3,"method":"ui/request-display-mode","params":{"mode":"side_panel"}}}""",
            mainFrame = true, instance = 1, current = 1, policy = policy, context = ctx,
        ) as Sep1865HostEvent.DisplayMode
        assertTrue(modeEvent.fullscreen)

        // ui/open-link blocks javascript: and file:
        val badLink = Sep1865BridgeAdapter.handleInbound(
            """{"kind":"mcp_rpc","payload":{"jsonrpc":"2.0","id":4,"method":"ui/open-link","params":{"url":"javascript:alert(1)"}}}""",
            mainFrame = true, instance = 1, current = 1, policy = policy, context = ctx,
        ) as Sep1865HostEvent.ReplyJsonRpc
        assertEquals(Sep1865BridgeAdapter.ErrInvalidParams, ((badLink.payload["error"] as JsonObject)["code"] as JsonPrimitive).intOrNull)

        // ui/message enters native confirm policy
        val msgEvent = Sep1865BridgeAdapter.handleInbound(
            """{"kind":"mcp_rpc","payload":{"jsonrpc":"2.0","id":5,"method":"ui/message","params":{"text":"Run next step"}}}""",
            mainFrame = true, instance = 1, current = 1, policy = policy, context = ctx,
        ) as Sep1865HostEvent.ConfirmAction
        assertEquals(HtmlBridgeRequest.Reply("Run next step"), msgEvent.request)
        assertTrue(policy.asking)
        policy.answered(confirmed = false)
        assertEquals(1, policy.declines)

        // Credential scrubbing on tool-input notification
        val scrubbed = Sep1865BridgeAdapter.sanitizeToolInput(
            JsonObject(mapOf("query" to JsonPrimitive("ok"), "hub_token" to JsonPrimitive("secret"), "cookie" to JsonPrimitive("sid=1"))),
        )
        assertEquals(setOf("query"), scrubbed.keys)
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun streamingHtmlThrottlerCoalescesWithinWindowAndFlushesOnFinalize() = runTest {
        val dispatched = mutableListOf<Pair<String, Boolean>>()
        var now = 1_000L
        val throttler = StreamingHtmlThrottler(
            scope = this,
            windowMs = 75L,
            clockMs = { now },
            onDispatch = { html, isFinal -> dispatched += html to isFinal },
        )
        throttler.submit("<p>1</p>")
        now += 20L
        throttler.submit("<p>2</p>")
        now += 20L
        throttler.submit("<p>3</p>")
        assertEquals("Only initial chunk dispatched immediately", 1, dispatched.size)
        assertEquals("<p>1</p>" to false, dispatched[0])

        now += 60L
        advanceTimeBy(80L)
        assertEquals("Coalesced latest chunk dispatched after 75ms window", 2, dispatched.size)
        assertEquals("<p>3</p>" to false, dispatched[1])

        throttler.finalize("<p>final</p><script>window.ok=1</script>")
        assertEquals(3, dispatched.size)
        assertEquals("<p>final</p><script>window.ok=1</script>" to true, dispatched[2])
    }

    @Test fun rfc44LlmDecodeCardReactsLocallyWithZeroRoundtripAndSendsBoundReplyValues() {
        val api = FakeApi()
        val store = AssistantViewStore()
        store.block("c1", "v14/0")
        val host = AssistantCardsHost("c1", store, AssistantCardActions(api, store, reload = {}), interactive = true)
        val raw = repoFile("schema/extension/examples/assistant/v14-llm-decode.json")

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalAssistantCards provides host) {
                    AssistantBlock("v14/0", raw, complete = true)
                }
            }
        }
        rule.waitForIdle()
        // Initial B=32 -> 30.87 FLOP/B
        assertTrue(rule.onAllNodesWithText("30.87 FLOP/B").fetchSemanticsNodes().isNotEmpty())
        assertTrue(api.sent.isEmpty())

        // Tap B = 256 -> updates reactively to 198.05 FLOP/B with ZERO network requests
        rule.onNodeWithText("B = 256").performClick()
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("198.05 FLOP/B").fetchSemanticsNodes().isNotEmpty())
        assertTrue("control_bar must be zero-roundtrip", api.sent.isEmpty())

        // Tap reply action -> sends bound value selected_batch = "256"
        rule.onNodeWithText("Analyze memory & latency at selected batch").performClick()
        rule.waitForIdle()
        assertEquals(1, api.sent.size)
        assertEquals("ask_selected_batch", api.sent.single().second.action)
        assertEquals(mapOf("selected_batch" to "256"), api.sent.single().second.values)
    }

    @Test fun visualAnswersDensityAndStreamingSurfaceRespectReadOnlyAndCompactModes() {
        val api = FakeApi()
        val store = AssistantViewStore()
        val host = AssistantCardsHost("c1", store, AssistantCardActions(api, store, reload = {}), interactive = true)
        val raw = repoFile("schema/extension/examples/View.v14-matrix-grid.json")
        var density by mutableStateOf(VisualAnswersDensity.TextOnly)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(
                    LocalAssistantCards provides host,
                    LocalAssistantVisualSettings provides AssistantVisualSettings(intelligentUiV1 = true, density = density),
                ) {
                    AssistantBlock("m/0", raw, complete = true)
                }
            }
        }

        // text_only -> shows plain fallback, hides matrix_grid controls
        rule.onNodeWithText("2x2 tiled matrix layout showing tile [0,0]..[1,1] with local tile size slider and reset button.").assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithText("Reset Tile").fetchSemanticsNodes().size)

        // compact -> shows Expand button; tapping reveals full visual
        density = VisualAnswersDensity.Compact
        rule.waitForIdle()
        rule.onNodeWithText("展开").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Reset Tile").assertIsDisplayed()

        // Streaming surface locks persistent reply before commit while allowing local set
        val reducer = SurfaceStreamReducer("s1")
        reducer.apply(
            ExtensionSurfaceBeginFrame(
                protocol = 2, surfaceId = ExtensionSurfaceID("s1"), seq = 1, uiVersion = 14,
                fallback = "streaming", model = ExtensionDataModel(mapOf("v" to JsonPrimitive(1))),
            ),
            hubReadonly = true,
        )
        reducer.apply(ExtensionSurfacePatchSectionFrame(protocol = 2, surfaceId = ExtensionSurfaceID("s1"), seq = 2, sectionKey = "s"), hubReadonly = true)
        reducer.apply(
            ExtensionSurfacePatchItemFrame(
                protocol = 2, surfaceId = ExtensionSurfaceID("s1"), seq = 3, sectionKey = "s", itemKey = "b1",
                item = ExtensionButtonComponent(key = "b1", title = "Local", action = ExtensionAction(id = "set1", set = ExtensionSetActionTarget(mapOf("v" to JsonPrimitive(2))))),
            ),
            hubReadonly = true,
        )
        val snap = reducer.snapshot()
        assertNotNull(snap.card)
        assertTrue(snap.readOnly)
    }

    @Test fun rendersUiV14CardsAcrossStylesAndLightDark() {
        val rawDecode = repoFile("schema/extension/examples/assistant/v14-llm-decode.json")
        val rawMatrix = repoFile("schema/extension/examples/View.v14-matrix-grid.json")
        val outDir = File(System.getProperty("persona.shots") ?: "build/v14-card-shots").also { it.mkdirs() }
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(Modifier.testTag("v14-shot").width(400.dp).background(PersonaTheme.palette.background)) {
                    Column(Modifier.fillMaxWidth().padding(Tokens.Space.l), verticalArrangement = Arrangement.spacedBy(Tokens.Space.l)) {
                        AssistantBlock("demo/0", rawDecode, complete = true)
                        AssistantBlock("demo/1", rawMatrix, complete = true)
                    }
                }
            }
        }
        for (s in AppStyle.entries) {
            for (d in listOf(false, true)) {
                style = s; dark = d
                rule.waitForIdle()
                val bmp = rule.onNodeWithTag("v14-shot").captureToImage().asAndroidBitmap()
                val bg = bmp.getPixel(1, 1)
                var inkPixels = 0
                for (y in 0 until bmp.height step 7) for (x in 0 until bmp.width step 7) if (bmp.getPixel(x, y) != bg) inkPixels++
                assertTrue("UI v14 shot ${s.name} dark=$d drew nothing", inkPixels > 100)
                File(outDir, "v14-${s.name.lowercase()}-${if (d) "dark" else "light"}.png").outputStream().use {
                    bmp.compress(Bitmap.CompressFormat.PNG, 100, it)
                }
            }
        }
    }

    @Test fun portraitStatGridSplitsUnitsAndNeverTruncatesCoreMetrics() {
        val flops = persona.core.designsystem.splitStatValue("198.05 FLOP/B")
        assertNotNull(flops)
        assertEquals("198.05", flops!!.main)
        assertEquals(" ", flops.sep)
        assertEquals("FLOP/B", flops.unit)

        val pct = persona.core.designsystem.splitStatValue("100.0%")
        assertNotNull(pct)
        assertEquals("100.0", pct!!.main)
        assertEquals("", pct.sep)
        assertEquals("%", pct.unit)

        val tps = persona.core.designsystem.splitStatValue("22286 tok/s")
        assertNotNull(tps)
        assertEquals("22286", tps!!.main)
        assertEquals(" ", tps.sep)
        assertEquals("tok/s", tps.unit)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp)) {
                    IntelligentCardContainer {
                        ExtensionStatGridV35(
                            listOf(
                                persona.core.designsystem.JStat("Arithmetic Intensity", "198.05 FLOP/B", "Compute-Bound", persona.core.designsystem.Tone.Positive),
                                persona.core.designsystem.JStat("Compute Util", "100.0%", "vs 312 TFLOPS"),
                                persona.core.designsystem.JStat("Throughput", "22286 tok/s", "max(mem, compute)"),
                            ),
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("198.05 FLOP/B").assertIsDisplayed()
        rule.onNodeWithText("100.0%").assertIsDisplayed()
        rule.onNodeWithText("22286 tok/s").assertIsDisplayed()
    }
}
