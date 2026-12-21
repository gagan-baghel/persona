package persona.module.voice

import android.Manifest
import android.app.Application
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.navigation3.runtime.NavEntry
import androidx.navigation3.runtime.NavKey
import androidx.navigation3.runtime.entryProvider
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.nio.file.Files
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import okhttp3.OkHttpClient
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.MockResponse
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.HubExtension
import persona.core.hub.HubHttpClient
import persona.core.hub.ManagerHeader
import persona.core.moduleapi.AudioBroker
import persona.core.moduleapi.MenuSlot
import persona.core.moduleapi.ModuleHub
import persona.core.moduleapi.ModuleNavContext
import persona.core.moduleapi.ModuleUiContext
import persona.core.navigation.AppTab
import persona.core.navigation.ModelPurposeRoute
import persona.core.navigation.Navigator
import persona.module.voice.ProtocolCompatibilityMockServer as MockWebServer

/**
 * Multi-manager routing and follow-up guarantees for Android voice extensions (#22552, aligned with iOS #22550/#22890):
 * - Non-default manager (`m-2`) sends `X-Persona-Manager: m-2` on `/models`, `/voices`, `/model-config/purposes/plugin.<id>`,
 *   and `/ws` upgrades (including reconnects), without adding `?manager=`.
 * - Default manager (`assistant` before roster read, or the roster's default) and unstamped items send no `X-Persona-Manager`.
 * - When the roster's default moves away from `assistant`, an extension stamped `assistant` starts sending `X-Persona-Manager: assistant`.
 * - Voice settings/model configuration links open the copy on the extension's own manager.
 * - `VoicePrefs` isolates picked voices per manager (`<id>@<manager>`) while keeping the default manager's key unchanged.
 */
@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class VoiceManagerRoutingTest {
    @get:Rule val rule = createComposeRule()

    private val tempDir: File = Files.createTempDirectory("voice-manager-routing").toFile()

    @After fun tearDown() {
        AssistantManagerChoice.reset()
        VoiceAudioOverride.factory = null
        tempDir.deleteRecursively()
    }

    @Test fun managerHeaderRuleMatchesDefaultAndMovedRoster() {
        assertEquals("m-2", voiceManagerHeader("m-2", defaultManagerId = null))
        assertEquals("m-2", voiceManagerHeader("m-2", defaultManagerId = "assistant"))
        assertNull(voiceManagerHeader("assistant", defaultManagerId = null))
        assertNull(voiceManagerHeader("assistant", defaultManagerId = "assistant"))
        assertNull(voiceManagerHeader(null, defaultManagerId = null))
        assertNull(voiceManagerHeader("", defaultManagerId = null))
        assertNull(voiceManagerHeader("   ", defaultManagerId = null))
        assertNull(voiceManagerHeader(null, defaultManagerId = "m-1"))
        assertNull(voiceManagerHeader("", defaultManagerId = "m-1"))
        assertNull(voiceManagerHeader("m-1", defaultManagerId = "m-1"))
        assertEquals("assistant", voiceManagerHeader("assistant", defaultManagerId = "m-1"))
        assertEquals("m-2", voiceManagerHeader("m-2", defaultManagerId = "m-1"))
    }

    @Test fun nonDefaultManagerSendsHeaderOnEveryRequestAndReconnect() = runBlocking<Unit> {
        MockWebServer().use { server ->
            val api = HttpVoiceExtensions(
                baseUrl = server.url("/").toString(),
                token = "fixture-token",
                client = OkHttpClient(),
                legacy = { false },
                defaultManager = { "assistant" },
            )

            // Discovery asks the merged list without X-Persona-Manager and preserves HubExtension.manager.
            server.enqueue(MockResponse().setBody("""{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"running","manager":"m-2"}]}"""))
            val discovered = api.voiceExtension()!!
            assertEquals("voice", discovered.id)
            assertEquals("m-2", discovered.manager)
            val listReq = server.takeRequest()
            assertEquals("/api/v1/extensions", listReq.path)
            assertNull(listReq.getHeader(ManagerHeader))

            // /models
            server.enqueue(MockResponse().setBody("""{"models":[{"id":"custom/live"}],"default":"custom/live"}"""))
            assertEquals("custom/live", api.models(discovered.id, discovered.manager).default)
            val modelsReq = server.takeRequest()
            assertEquals("/api/v1/extensions/voice/models", modelsReq.path)
            assertEquals("m-2", modelsReq.getHeader(ManagerHeader))

            // /model-config/purposes/plugin.<id>
            server.enqueue(MockResponse().setBody("""{"purpose":{"id":"plugin.voice","effective":{"model":"custom/live"},"status":""},"providers":[]}"""))
            assertEquals("custom/live", api.modelChoice(discovered.id, discovered.manager)?.model)
            val choiceReq = server.takeRequest()
            assertEquals("/api/v1/model-config/purposes/plugin.voice", choiceReq.path)
            assertEquals("m-2", choiceReq.getHeader(ManagerHeader))

            // /voices
            server.enqueue(MockResponse().setBody("""{"voices":[{"id":"marin","name":"Marin"}],"default":"marin"}"""))
            assertEquals("marin", api.voices(discovered.id, "custom/live", discovered.manager).default)
            val voicesReq = server.takeRequest()
            assertEquals("/api/v1/extensions/voice/voices?model=custom%2Flive", voicesReq.path)
            assertEquals("m-2", voicesReq.getHeader(ManagerHeader))

            // /ws initial connection and reconnect both carry X-Persona-Manager: m-2 (header, not query).
            repeat(2) { attempt ->
                val opened = CountDownLatch(1)
                val closed = CountDownLatch(1)
                server.enqueue(MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                    override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                        webSocket.close(code, null)
                    }
                    override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                        closed.countDown()
                    }
                }))
                val socket = api.connect(discovered.id, object : VoiceSocketListener {
                    override fun onOpen() = opened.countDown()
                    override fun onText(text: String) = Unit
                    override fun onBinary(bytes: ByteArray) = Unit
                    override fun onClosed(code: Int, reason: String) = Unit
                    override fun onFailure(error: Throwable, status: Int?) = Unit
                }, discovered.manager)
                try {
                    assertTrue("attempt $attempt did not open", opened.await(5, TimeUnit.SECONDS))
                    val wsReq = server.takeRequest()
                    assertEquals("/api/v1/extensions/voice/ws", wsReq.path)
                    assertEquals("m-2", wsReq.getHeader(ManagerHeader))
                    assertNull("WebSocket must use header, not ?manager= query", wsReq.requestUrl?.queryParameter("manager"))
                } finally {
                    socket.close()
                    assertTrue("attempt $attempt did not close", closed.await(5, TimeUnit.SECONDS))
                }
            }
        }
    }

    @Test fun defaultAndUnstampedExtensionsSendNoManagerHeader() = runBlocking<Unit> {
        // Even when the sidebar shows another assistant (m-3), a default or unstamped voice extension sends no header.
        AssistantManagerChoice.choose("hub-1", "m-3", "assistant")
        val hubHttp = HubHttpClient(hubId = "hub-1", fingerprint = null, version = "test")
        try {
            MockWebServer().use { server ->
                val api = HttpVoiceExtensions(
                    baseUrl = server.url("/").toString(),
                    token = "fixture-token",
                    client = hubHttp.client,
                    legacy = { false },
                )
                for (stamp in listOf("assistant", null, "")) {
                    server.enqueue(MockResponse().setBody("""{"models":[{"id":"deep"}],"default":"deep"}"""))
                    api.models("voice", stamp)
                    val modelsReq = server.takeRequest()
                    assertEquals("/api/v1/extensions/voice/models", modelsReq.path)
                    assertNull("stamp=$stamp must not send X-Persona-Manager", modelsReq.getHeader(ManagerHeader))

                    server.enqueue(MockResponse().setBody("""{"purpose":{"id":"plugin.voice","effective":{"model":"deep"},"status":""}}"""))
                    api.modelChoice("voice", stamp)
                    val choiceReq = server.takeRequest()
                    assertEquals("/api/v1/model-config/purposes/plugin.voice", choiceReq.path)
                    assertNull("stamp=$stamp must not send X-Persona-Manager", choiceReq.getHeader(ManagerHeader))

                    server.enqueue(MockResponse().setBody("""{"voices":[{"id":"calm","name":"Calm"}],"default":"calm"}"""))
                    api.voices("voice", "deep", stamp)
                    val voicesReq = server.takeRequest()
                    assertEquals("/api/v1/extensions/voice/voices?model=deep", voicesReq.path)
                    assertNull("stamp=$stamp must not send X-Persona-Manager", voicesReq.getHeader(ManagerHeader))

                    val opened = CountDownLatch(1)
                    val closed = CountDownLatch(1)
                    server.enqueue(MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                            webSocket.close(code, null)
                        }
                        override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                            closed.countDown()
                        }
                    }))
                    val ws = api.connect("voice", object : VoiceSocketListener {
                        override fun onOpen() = opened.countDown()
                        override fun onText(text: String) = Unit
                        override fun onBinary(bytes: ByteArray) = Unit
                        override fun onClosed(code: Int, reason: String) = Unit
                        override fun onFailure(error: Throwable, status: Int?) = Unit
                    }, stamp)
                    try {
                        assertTrue(opened.await(5, TimeUnit.SECONDS))
                        val wsReq = server.takeRequest()
                        assertEquals("/api/v1/extensions/voice/ws", wsReq.path)
                        assertNull("stamp=$stamp must not send X-Persona-Manager on /ws", wsReq.getHeader(ManagerHeader))
                    } finally {
                        ws.close()
                        assertTrue(closed.await(5, TimeUnit.SECONDS))
                    }
                }
            }
        } finally {
            hubHttp.close()
        }
    }

    @Test fun movingRosterDefaultToAnotherManagerStartsNamingAssistant() = runBlocking<Unit> {
        MockWebServer().use { server ->
            val api = HttpVoiceExtensions(
                baseUrl = server.url("/").toString(),
                token = "fixture-token",
                client = OkHttpClient(),
                legacy = { false },
            )

            // Before the roster is read, defaultId is "assistant": an extension stamped "assistant" sends no header.
            server.enqueue(MockResponse().setBody("""{"models":[{"id":"deep"}],"default":"deep"}"""))
            api.models("voice", "assistant")
            assertNull(server.takeRequest().getHeader(ManagerHeader))

            // Roster moves default to "m-1": now "m-1" sends no header, while "assistant" sends X-Persona-Manager: assistant.
            AssistantManagerChoice.choose("hub-1", null, "m-1")

            server.enqueue(MockResponse().setBody("""{"models":[{"id":"deep"}],"default":"deep"}"""))
            api.models("voice", "m-1")
            assertNull(server.takeRequest().getHeader(ManagerHeader))

            server.enqueue(MockResponse().setBody("""{"models":[{"id":"deep"}],"default":"deep"}"""))
            api.models("voice", "assistant")
            assertEquals("assistant", server.takeRequest().getHeader(ManagerHeader))

            server.enqueue(MockResponse().setBody("""{"purpose":{"id":"plugin.voice","effective":{"model":"deep"},"status":""}}"""))
            api.modelChoice("voice", "assistant")
            assertEquals("assistant", server.takeRequest().getHeader(ManagerHeader))

            server.enqueue(MockResponse().setBody("""{"voices":[{"id":"calm","name":"Calm"}],"default":"calm"}"""))
            api.voices("voice", null, "assistant")
            assertEquals("assistant", server.takeRequest().getHeader(ManagerHeader))

            val opened = CountDownLatch(1)
            val closed = CountDownLatch(1)
            server.enqueue(MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(code, null)
                }
                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                    closed.countDown()
                }
            }))
            val ws = api.connect("voice", object : VoiceSocketListener {
                override fun onOpen() = opened.countDown()
                override fun onText(text: String) = Unit
                override fun onBinary(bytes: ByteArray) = Unit
                override fun onClosed(code: Int, reason: String) = Unit
                override fun onFailure(error: Throwable, status: Int?) = Unit
            }, "assistant")
            try {
                assertTrue(opened.await(5, TimeUnit.SECONDS))
                assertEquals("assistant", server.takeRequest().getHeader(ManagerHeader))
            } finally {
                ws.close()
                assertTrue(closed.await(5, TimeUnit.SECONDS))
            }
        }
    }

    @Test fun legacyPluginsPrefixAndRouteTokenSwitchKeepManagerHeader() = runBlocking<Unit> {
        MockWebServer().use { primary ->
            MockWebServer().use { member ->
                var currentAddress = primary.url("/").toString().trimEnd('/')
                var currentToken = "primary-token"
                val features = MutableStateFlow(emptySet<String>()) // legacy /api/v1/plugins
                val moduleHub = object : ModuleHub {
                    override val identity = "pairing-1"
                    override val features = features
                    override val token: String get() = currentToken
                    override val http = OkHttpClient()
                    override fun address() = currentAddress
                    override fun isCurrent() = true
                }
                val voice = (VoiceModule.services(moduleHub) as VoiceServices).extensions

                primary.enqueue(MockResponse().setBody("""{"plugins":[{"id":"voice","name":"Voice","kind":"voice","status":"running","manager":"m-2"}]}"""))
                val ext = voice.voiceExtension()!!
                assertEquals("m-2", ext.manager)
                val listReq = primary.takeRequest()
                assertEquals("/api/v1/plugins", listReq.path)
                assertNull(listReq.getHeader(ManagerHeader))

                // Switch active route and token to member hub while keeping legacy prefix.
                currentAddress = member.url("/").toString().trimEnd('/')
                currentToken = "member-token"

                member.enqueue(MockResponse().setBody("""{"voices":[{"id":"alloy","name":"Alloy"}],"default":"alloy"}"""))
                voice.voices(ext.id, null, ext.manager)
                val voicesReq = member.takeRequest()
                assertEquals("/api/v1/plugins/voice/voices", voicesReq.path)
                assertEquals("Bearer member-token", voicesReq.getHeader("Authorization"))
                assertEquals("m-2", voicesReq.getHeader(ManagerHeader))
            }
        }
    }

    @Test fun voicePageThreadsManagerThroughRequestsReconnectAndPrefs() = runTest {
        val prefsFile = File(tempDir, "voice.json")
        val prefs = VoicePrefs(prefsFile) { "assistant" }
        prefs.setVoice("voice", "calm", manager = null) // default manager's saved preference

        val extensions = FakeExtensions()
        val page = VoicePage(extensions, "voice", prefs, this, voiceText(), manager = "m-2") { FakeAudio() }
        assertNull("Non-default manager must not read default manager's saved voice", page.state.value.voice)

        page.begin()
        advanceUntilIdle()
        assertEquals(listOf<String?>("m-2"), extensions.modelManagers)
        assertEquals(listOf<String?>("m-2"), extensions.choiceManagers)
        assertEquals(listOf<String?>("m-2"), extensions.voiceManagers)
        assertEquals(listOf<String?>("m-2"), extensions.connectManagers)

        // Picking a voice saves under voice@m-2 and reconnects carrying m-2.
        page.pickVoice("soft")
        assertEquals("soft", prefs.voice("voice", manager = "m-2"))
        assertEquals("calm", prefs.voice("voice", manager = null))
        assertEquals(listOf<String?>("m-2", "m-2"), extensions.connectManagers)

        // Restarting after a dropped connection carries m-2 again.
        extensions.extension.onClosed(1001, "restarting")
        page.begin()
        advanceUntilIdle()
        assertEquals(listOf<String?>("m-2", "m-2"), extensions.modelManagers)
        assertEquals(listOf<String?>("m-2", "m-2"), extensions.choiceManagers)
        assertEquals(listOf<String?>("m-2", "m-2"), extensions.voiceManagers)
        assertEquals(listOf<String?>("m-2", "m-2", "m-2"), extensions.connectManagers)
        page.close()
    }

    @Test fun menuDiscoveryPreservesExtensionManagerOnVoiceRoute() {
        val opened = mutableListOf<NavKey>()
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) { opened += key }
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val extensions = FakeExtensions().apply {
            discovered = HubExtension("voice", "Voice", "voice", "running", manager = "m-2")
        }
        val services = VoiceServices("pairing", extensions)

        var menuAction: (() -> Unit)? = null
        rule.setContent {
            menuAction = VoiceModule.menuActions(MenuSlot.AssistantTitle, ModuleUiContext(navigator, services, active = true))
                .singleOrNull()?.onClick
        }
        rule.waitForIdle()
        menuAction!!.invoke()
        assertEquals(listOf<NavKey>(VoiceRoute("voice", "Voice", "m-2")), opened)
    }

    @Test fun modelConfigLinksFromVoiceErrorAndMenuOpenExtensionsManager() {
        val opened = mutableListOf<NavKey>()
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) { opened += key }
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val extensions = FakeExtensions().apply {
            choice = VoiceModelChoice("retired", null) // triggers VoiceSetup.Unavailable with Model configuration action
        }
        val services = VoiceServices("pairing", extensions)

        shadowOf(ApplicationProvider.getApplicationContext<Application>()).grantPermissions(Manifest.permission.RECORD_AUDIO)
        VoiceAudioOverride.factory = { FakeAudio() }
        val provider = entryProvider<NavKey>(fallback = { key -> NavEntry(key) {} }) {
            VoiceModule.navEntries(
                this,
                ModuleNavContext(navigator, services, unavailable = {}, audioFocus = AudioBroker.withoutSystem().forModule(VoiceModule)),
            )
        }
        rule.setContent {
            persona.core.designsystem.PersonaTheme {
                provider(VoiceRoute("voice", "Voice", "m-2")).Content()
            }
        }
        rule.waitForIdle()

        val ctx = ApplicationProvider.getApplicationContext<android.content.Context>()
        val modelConfigLabel = ctx.getString(R.string.voice_model_configuration)
        // Error state's "Model configuration" button opens m-2's plugin.voice.
        rule.onNodeWithText(modelConfigLabel).performClick()
        rule.waitForIdle()
        assertEquals(listOf<NavKey>(ModelPurposeRoute("plugin.voice", "m-2")), opened)

        // Top bar's single action button ("Model configuration") also opens m-2's plugin.voice.
        rule.onNodeWithContentDescription(modelConfigLabel).performClick()
        rule.waitForIdle()
        assertEquals(
            listOf<NavKey>(ModelPurposeRoute("plugin.voice", "m-2"), ModelPurposeRoute("plugin.voice", "m-2")),
            opened,
        )
    }

    @Test fun modelConfigLinkForUnstampedExtensionKeepsNullManager() {
        val opened = mutableListOf<NavKey>()
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) { opened += key }
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val extensions = FakeExtensions().apply {
            choice = VoiceModelChoice("retired", null)
        }
        val services = VoiceServices("pairing", extensions)

        shadowOf(ApplicationProvider.getApplicationContext<Application>()).grantPermissions(Manifest.permission.RECORD_AUDIO)
        VoiceAudioOverride.factory = { FakeAudio() }
        val provider = entryProvider<NavKey>(fallback = { key -> NavEntry(key) {} }) {
            VoiceModule.navEntries(
                this,
                ModuleNavContext(navigator, services, unavailable = {}, audioFocus = AudioBroker.withoutSystem().forModule(VoiceModule)),
            )
        }
        rule.setContent {
            persona.core.designsystem.PersonaTheme {
                provider(VoiceRoute("voice", "Voice", null)).Content()
            }
        }
        rule.waitForIdle()

        val ctx = ApplicationProvider.getApplicationContext<android.content.Context>()
        val modelConfigLabel = ctx.getString(R.string.voice_model_configuration)
        rule.onNodeWithText(modelConfigLabel).performClick()
        rule.waitForIdle()
        assertEquals(listOf<NavKey>(ModelPurposeRoute("plugin.voice", null)), opened)
    }
}
