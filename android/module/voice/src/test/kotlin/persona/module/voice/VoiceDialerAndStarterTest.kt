package persona.module.voice

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.nio.file.Files
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.SessionKey
import persona.core.contracts.api.HubExtension
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.moduleapi.ComposerStarterContribution
import persona.core.moduleapi.StarterComposerContext
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator

/**
 * Tests for calling Persona from the new-chat composer (#31272, docs/assistant/voice.md §6.14):
 * dialing state machine, >20 s cold-start resilience, cancel abort, protocol 2 explicit target binding,
 * extension availability probing, and dialing bar UI.
 */
@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class VoiceDialerAndStarterTest {
    @get:Rule val rule = createComposeRule()

    private val directory: File = Files.createTempDirectory("voice-starter").toFile()
    private val prefs = VoicePrefs(File(directory, "voice.json"))

    @After fun clean() {
        directory.deleteRecursively()
    }

    @Test fun dialerConnectsAfterMoreThan20SecondsColdStart() = runTest {
        val dialer = VoiceDialer(this, clock = { 1_000L })
        val extension = HubExtension("voice", "Voice", "voice", "running", manager = "mgr-a")
        val connected = mutableListOf<VoiceRoute>()

        dialer.dial(
            label = "Persona",
            extension = extension,
            openConversation = { wanted ->
                assertTrue("must still be wanted while waiting", wanted())
                delay(25_000L)
                assertTrue("must still be wanted past 20 s", wanted())
                SessionKey("mac-1", "side-9")
            },
            onConnect = { connected += it },
        )

        assertNotNull("Calling state shows immediately on press", dialer.state.value)
        advanceTimeBy(20_000L)
        runCurrent()
        assertNotNull("Must not time out at 20 s during cold start", dialer.state.value)
        assertTrue(connected.isEmpty())

        advanceTimeBy(5_000L)
        advanceUntilIdle()
        assertNull("Dialing state clears once connected", dialer.state.value)
        assertEquals(
            listOf(
                VoiceRoute(
                    extensionId = "voice",
                    title = "Voice",
                    manager = "mgr-a",
                    targetMachineId = "mac-1",
                    targetSessionId = "side-9",
                ),
            ),
            connected,
        )
    }

    @Test fun dialerCancelAbortsImmediatelyAndNeverConnectsIfOpenSettlesLater() = runTest {
        val dialer = VoiceDialer(this, clock = { 2_000L })
        val extension = HubExtension("voice", "Voice", "voice", "running")
        val connected = mutableListOf<VoiceRoute>()
        val openResult = CompletableDeferred<SessionKey?>()
        var capturedWanted: (() -> Boolean)? = null

        dialer.dial(
            label = "Persona",
            extension = extension,
            openConversation = { wanted ->
                capturedWanted = wanted
                openResult.await()
            },
            onConnect = { connected += it },
        )
        runCurrent()
        assertNotNull(dialer.state.value)
        assertTrue(capturedWanted!!.invoke())

        dialer.cancel()
        assertNull("Cancel clears dialing state immediately", dialer.state.value)
        assertFalse("wanted() turns false immediately on cancel", capturedWanted!!.invoke())

        // Even if the conversation creation request finishes afterwards, no call may start.
        openResult.complete(SessionKey("mac-1", "late-session"))
        advanceUntilIdle()
        assertNull(dialer.state.value)
        assertTrue("No VoiceRoute may open after cancel", connected.isEmpty())
    }

    @Test fun dialerClearsStateWhenOpenFailsOrReturnsNull() = runTest {
        val dialer = VoiceDialer(this)
        val extension = HubExtension("voice", "Voice", "voice", "running")
        val connected = mutableListOf<VoiceRoute>()

        dialer.dial("Persona", extension, openConversation = { null }, onConnect = { connected += it })
        advanceUntilIdle()
        assertNull(dialer.state.value)
        assertTrue(connected.isEmpty())

        dialer.dial("Persona", extension, openConversation = { error("refused") }, onConnect = { connected += it })
        advanceUntilIdle()
        assertNull(dialer.state.value)
        assertTrue(connected.isEmpty())
    }

    @Test fun voicePageBindsExplicitTargetIntoProtocol2StartFrameWithoutQueryingMainTarget() = runTest {
        val extensions = FakeExtensions().apply {
            extensionInfo = VoiceExtensionInfo(protocol = 2, features = setOf("avatar"))
            assistantTarget = VoiceTarget("mac-main", "sess-main")
        }
        val explicit = VoiceTarget("mac-side", "sess-side")
        val page = VoicePage(
            extensions = extensions,
            extensionId = "voice",
            prefs = prefs,
            scope = this,
            text = voiceText(),
            explicitTarget = explicit,
        ) { FakeAudio() }

        page.begin()
        advanceUntilIdle()
        extensions.extension.onOpen()

        val start = extensions.socket.texts.single()
        assertTrue("Expected protocol 2 start frame, got $start", start.contains(""""protocol":2"""))
        assertTrue(
            "Expected explicit target in start frame, got $start",
            start.contains(""""target":{"machine_id":"mac-side","session_id":"sess-side"}"""),
        )
        assertTrue("Must not query /api/v1/assistant main target when explicit target is provided", extensions.targetManagers.isEmpty())
        page.close()
    }

    @Test fun voicePageWithoutExplicitTargetStillQueriesMainTargetForProtocol2() = runTest {
        val extensions = FakeExtensions().apply {
            extensionInfo = VoiceExtensionInfo(protocol = 2)
            assistantTarget = VoiceTarget("mac-main", "sess-main")
        }
        val page = VoicePage(
            extensions = extensions,
            extensionId = "voice",
            prefs = prefs,
            scope = this,
            text = voiceText(),
        ) { FakeAudio() }

        page.begin()
        advanceUntilIdle()
        extensions.extension.onOpen()

        val start = extensions.socket.texts.single()
        assertTrue(start.contains(""""target":{"machine_id":"mac-main","session_id":"sess-main"}"""))
        assertEquals(listOf<String?>(null), extensions.targetManagers)
        page.close()
    }

    @Test fun starterComposerAvailabilityFollowsExtensionProtocolPermissionAndCanStart() {
        val opened = mutableListOf<NavKey>()
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) { opened += key }
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val extensions = FakeExtensions().apply {
            extensionInfo = VoiceExtensionInfo(protocol = 2)
        }
        var services by mutableStateOf<VoiceServices?>(VoiceServices("pairing", extensions))
        var canStart by mutableStateOf(true)
        var startsMain by mutableStateOf(false)
        var contribution by mutableStateOf<ComposerStarterContribution?>(null)

        rule.setContent {
            PersonaTheme {
                contribution = VoiceModule.starterComposer(
                    StarterComposerContext(
                        navigator = navigator,
                        services = services,
                        canStart = canStart,
                        assistantName = "Persona",
                        startsMain = startsMain,
                        openConversation = { SessionKey("m1", "s1") },
                    ),
                )
            }
        }
        rule.waitForIdle()
        assertNotNull("Offered when online with protocol 2 voice extension", contribution?.action)
        assertEquals("composer-voice-call", contribution?.action?.testTag)

        // Offline / sending hides the button.
        canStart = false
        rule.waitForIdle()
        assertNull("Hidden while offline or sending", contribution)

        // Protocol 1 extension: hidden on new side chat, offered when starting main conversation.
        extensions.extensionInfo = null
        canStart = true
        startsMain = false
        rule.waitForIdle()
        assertNull("Protocol 1 cannot bind a new one-off chat", contribution)

        startsMain = true
        rule.waitForIdle()
        assertNotNull("Protocol 1 can still call a newly opened main chat", contribution?.action)

        // Answer-only credential (403 on /info): hidden everywhere.
        extensions.infoError = HubFailure(HubError.Server, status = 403)
        canStart = false
        rule.waitForIdle()
        canStart = true
        rule.waitForIdle()
        assertNull("403 on /info hides starter voice button", contribution)

        // No running voice extension: hidden.
        extensions.infoError = null
        extensions.discovered = null
        canStart = false
        rule.waitForIdle()
        canStart = true
        rule.waitForIdle()
        assertNull("No voice extension hides starter voice button", contribution)

        // Demo mode (services == null): hidden.
        services = null
        rule.waitForIdle()
        assertNull(contribution)
    }

    @Test fun voiceDialingBarShowsCallingSwitchesAfterSlowDelayAndCancels() {
        var now = 10_000L
        var cancelled = 0
        var dialing by mutableStateOf(VoiceDialingState(id = 1L, label = "Persona", sinceMs = 10_000L))
        rule.setContent {
            PersonaTheme {
                VoiceDialingBar(dialing = dialing, onCancel = { cancelled++ }, nowMs = { now })
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("voice-dialing-status").assertIsDisplayed()
        rule.onNodeWithTag("voice-dialing-cancel").assertIsDisplayed().performClick()
        assertEquals(1, cancelled)

        // Past 8 seconds: subtitle transitions to "Still opening…"
        now = 10_000L + VOICE_DIALING_SLOW_MS + 100L
        dialing = VoiceDialingState(id = 2L, label = "Persona", sinceMs = 10_000L)
        rule.waitForIdle()
        val slowText = voiceText().string(R.string.voice_dialing_slow)
        rule.onNodeWithText(slowText).assertIsDisplayed()
    }

    @Test fun starterComposerStillNavigatesToVoiceRouteWhenOpenImmediatelyUnmountsSlot() {
        val opened = mutableListOf<NavKey>()
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) { opened += key }
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val extensions = FakeExtensions().apply {
            extensionInfo = VoiceExtensionInfo(protocol = 2)
        }
        val services = VoiceServices("pairing-unmount", extensions)
        var showStarter by mutableStateOf(true)
        var contribution by mutableStateOf<ComposerStarterContribution?>(null)
        val openGate = CompletableDeferred<Unit>()

        try {
            rule.setContent {
                PersonaTheme {
                    if (showStarter) {
                        contribution = VoiceModule.starterComposer(
                            StarterComposerContext(
                                navigator = navigator,
                                services = services,
                                canStart = true,
                                assistantName = "Persona",
                                startsMain = false,
                                openConversation = { wanted ->
                                    if (!wanted()) return@StarterComposerContext null
                                    // Mirrors openStarterEmptyConversation switching active session immediately
                                    // before returning SessionKey, which unmounts starterComposer.
                                    showStarter = false
                                    openGate.await()
                                    SessionKey("mac-side", "sess-unmount")
                                },
                            ),
                        )
                    }
                }
            }
            rule.waitForIdle()
            val callAction = contribution?.action
            assertNotNull("Expected call action before tapping", callAction)

            rule.runOnIdle { callAction!!.onClick() }
            rule.waitForIdle()
            assertFalse("starterComposer slot should have unmounted", showStarter)
            assertNotNull("Dialing remains active across slot unmount until open finishes", services.dialer.state.value)

            openGate.complete(Unit)
            rule.waitUntil(timeoutMillis = 5_000L) { opened.isNotEmpty() }
            assertEquals(
                listOf<NavKey>(
                    VoiceRoute(
                        extensionId = "voice",
                        title = "语音",
                        manager = null,
                        targetMachineId = "mac-side",
                        targetSessionId = "sess-unmount",
                    ),
                ),
                opened,
            )
            assertNull("Dialing state clears after navigating to VoiceRoute", services.dialer.state.value)
        } finally {
            services.close()
        }
    }

    @Test fun starterComposerSurvivesTransientCanStartFlickerDuringColdStart() {
        val opened = mutableListOf<NavKey>()
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) { opened += key }
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val extensions = FakeExtensions().apply {
            extensionInfo = VoiceExtensionInfo(protocol = 2)
        }
        val services = VoiceServices("pairing-flicker", extensions)
        var canStart by mutableStateOf(true)
        var contribution by mutableStateOf<ComposerStarterContribution?>(null)
        val openResult = CompletableDeferred<SessionKey?>()

        try {
            rule.setContent {
                PersonaTheme {
                    val current = VoiceModule.starterComposer(
                        StarterComposerContext(
                            navigator = navigator,
                            services = services,
                            canStart = canStart,
                            assistantName = "Persona",
                            startsMain = false,
                            openConversation = { wanted ->
                                val key = openResult.await()
                                if (wanted()) key else null
                            },
                        ),
                    )
                    contribution = current
                    current?.banner?.invoke()
                }
            }
            rule.waitForIdle()
            val callAction = contribution?.action
            assertNotNull(callAction)

            rule.runOnIdle { callAction!!.onClick() }
            rule.waitForIdle()
            rule.onNodeWithTag("voice-dialing-bar").assertIsDisplayed()

            // Brief connection/canStart flicker during >20s cold start must NOT cancel the call.
            canStart = false
            rule.waitForIdle()
            rule.onNodeWithTag("voice-dialing-bar").assertIsDisplayed()
            assertNotNull("Dialing must survive transient canStart=false", services.dialer.state.value)

            canStart = true
            rule.waitForIdle()
            openResult.complete(SessionKey("mac-1", "sess-after-flicker"))
            rule.waitUntil(timeoutMillis = 5_000L) { opened.isNotEmpty() }
            assertEquals(
                listOf<NavKey>(
                    VoiceRoute(
                        extensionId = "voice",
                        title = "语音",
                        manager = null,
                        targetMachineId = "mac-1",
                        targetSessionId = "sess-after-flicker",
                    ),
                ),
                opened,
            )
        } finally {
            services.close()
        }
    }
}
