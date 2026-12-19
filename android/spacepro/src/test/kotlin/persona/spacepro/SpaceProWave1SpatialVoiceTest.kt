package persona.spacepro

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.luminance
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.spacepro.hooks.AppFunctionDispatcher
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.state.HubDictationSettings
import persona.spacepro.state.SpatialAppearance
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.VoiceCaptureStatus
import persona.spacepro.state.VoiceEngineSource
import persona.spacepro.state.VoiceOrbState
import persona.spacepro.state.withVoiceCapture
import persona.spacepro.ui.SpatialDictationHold
import persona.spacepro.ui.SpatialMarkdownBlock
import persona.spacepro.ui.SpatialMarkdownParser
import persona.spacepro.ui.SpatialPalettes
import persona.spacepro.voice.HubDictationFrame
import persona.spacepro.voice.HubDictationProtocol
import persona.spacepro.voice.PicoImeVoiceBridge
import persona.spacepro.voice.VoiceOrbState as RecognitionState

class SpaceProWave1SpatialVoiceTest {
    @Test
    fun hubDictationProtocolBuildsWsUrlsAndParsesFrames() {
        assertEquals(
            "wss://hub.example.com/api/v1/assistant/dictation",
            HubDictationProtocol.buildDictationWsUrl("https://hub.example.com/"),
        )
        assertEquals(
            "ws://127.0.0.1:18660/api/v1/assistant/dictation",
            HubDictationProtocol.buildDictationWsUrl("http://127.0.0.1:18660"),
        )
        assertNull(HubDictationProtocol.buildDictationWsUrl("ftp://hub.example.com"))

        val startJson = HubDictationProtocol.encodeStartFrame("zh-CN")
        assertTrue(startJson.contains("\"type\":\"start\""))
        assertTrue(startJson.contains("\"lang\":\"zh-CN\""))

        assertEquals(HubDictationFrame.Ready, HubDictationProtocol.parseServerFrame("""{"type":"ready"}"""))
        assertEquals(
            HubDictationFrame.Interim("hello"),
            HubDictationProtocol.parseServerFrame("""{"type":"interim","text":"hello"}"""),
        )
        assertEquals(
            HubDictationFrame.Sentence("world"),
            HubDictationProtocol.parseServerFrame("""{"type":"sentence","text":"world"}"""),
        )
        assertEquals(HubDictationFrame.Done, HubDictationProtocol.parseServerFrame("""{"type":"done"}"""))
        assertEquals(
            HubDictationFrame.Error("no_upstream"),
            HubDictationProtocol.parseServerFrame("""{"type":"error","code":"no_upstream"}"""),
        )
        assertNull(HubDictationProtocol.parseServerFrame("not-json"))
    }

    @Test
    fun startVoiceInputHookAndAppFunctionRoundTrip() {
        assertEquals(
            "${AppFunctionDispatcher.ENTRY_POINT_CLASS}#startVoiceInput",
            AppFunctionDispatcher.identifier("persona.start_voice_input"),
        )
        val outcome = AppFunctionDispatcher.resolve("persona.start_voice_input", connectedToHub = true)
        assertTrue(outcome is AppFunctionDispatcher.Outcome.Dispatch)
        val dispatch = outcome as AppFunctionDispatcher.Outcome.Dispatch
        assertEquals(PicoOsHooks.ResolvedIntentCommand.StartVoiceInput, dispatch.command)
        val launch = AppFunctionDispatcher.launch(dispatch)
        assertNotNull(launch)
        assertEquals(PicoOsHooks.ACTION_START_VOICE, launch!!.action)
        assertEquals(
            PicoOsHooks.ResolvedIntentCommand.StartVoiceInput,
            PicoOsHooks.commandForAction(launch.action, null, null),
        )
    }

    @Test
    fun picoImeBridgeTargetsNativeImeVoiceAction() {
        assertEquals("com.bytedance.pico.inputmethod", PicoImeVoiceBridge.PICO_IME_PACKAGE)
        assertEquals("com.bytedance.pico.action.START_VOICE_INPUT", PicoImeVoiceBridge.ACTION_PICO_START_VOICE_INPUT)
    }

    @Test
    fun dictationHoldJoinDraftAndCancelThresholdsMatchCanonicalPersonaSpec() {
        assertEquals("hello world", SpatialDictationHold.joinDraft("hello", "world"))
        assertEquals("你好世界", SpatialDictationHold.joinDraft("你好", "世界"))
        assertEquals("hello世界", SpatialDictationHold.joinDraft("hello", "世界"))
        assertEquals("hello, world", SpatialDictationHold.joinDraft("hello,", " world "))
        assertEquals("keep", SpatialDictationHold.joinDraft("keep", "   "))
        assertEquals("fresh", SpatialDictationHold.joinDraft("   ", "fresh"))

        assertFalse(SpatialDictationHold.shouldCancel(dxDp = -90f, release = true, velocityX = -100f))
        assertTrue(SpatialDictationHold.shouldCancel(dxDp = -101f, release = true, velocityX = 0f))
        assertTrue(SpatialDictationHold.shouldCancel(dxDp = -10f, release = true, velocityX = -450f))
        assertFalse(SpatialDictationHold.shouldCancel(dxDp = -120f, release = false))
        assertTrue(SpatialDictationHold.shouldCancel(dxDp = -160f, release = false))
    }

    @Test
    fun hubDictationSettingsRespectAutoHubAndDeviceModes() {
        val autoReady = HubDictationSettings(mode = "auto", ready = true)
        assertTrue(autoReady.shouldUseHub)
        assertTrue(autoReady.allowDeviceFallback)

        val autoNotReady = HubDictationSettings(mode = "auto", ready = false)
        assertFalse(autoNotReady.shouldUseHub)
        assertTrue(autoNotReady.allowDeviceFallback)

        val hubOnly = HubDictationSettings(mode = "hub", ready = true)
        assertTrue(hubOnly.shouldUseHub)
        assertFalse(hubOnly.allowDeviceFallback)

        val deviceOnly = HubDictationSettings(mode = "device", ready = true)
        assertFalse(deviceOnly.shouldUseHub)
        assertTrue(deviceOnly.allowDeviceFallback)
    }

    @Test
    fun hubDictationSourceStaysAvailableEvenWithoutDeviceSpeechService() {
        val state = SpatialUiState().withVoiceCapture(
            VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                speechRecognizerAvailable = false,
                engineSource = VoiceEngineSource.HubDictation,
                partialTranscript = "check agents",
            ),
        )
        assertTrue(state.voiceOrb is RecognitionState.Listening)
        assertEquals("check agents", (state.voiceOrb as RecognitionState.Listening).partial)
    }

    @Test
    fun activeConversationSessionPrioritizesDictationAndInspectedAgentOverAssistant() {
        val assistant = Session(machineId = "hub", sessionId = "main", title = "Main", assistant = true)
        val agent = Session(machineId = "mac", sessionId = "codex-1", title = "Fix tests", assistant = false)
        val base = SpatialUiState(
            sessions = listOf(assistant, agent),
            mainAssistantSessionId = "main",
        )
        assertEquals(assistant.key, base.activeConversationSession?.key)

        val inspecting = base.copy(subwindowMode = SubwindowMode.AgentInspector(agent.key))
        assertEquals(agent.key, inspecting.activeConversationSession?.key)

        val dictating = base.copy(activeDictationSessionKey = SessionKey("mac", "codex-1"))
        assertEquals(agent.key, dictating.activeConversationSession?.key)
    }

    @Test
    fun spatialMarkdownParserHandlesHeadingsListsQuotesAndCodeBlocks() {
        val sample = """
            ## Summary
            Here is **bold** and `inline()`.

            - First item
            - Second item

            1. Step one
            2. Step two

            > Important note

            ```kotlin
            val x = 42
            ```
        """.trimIndent()

        val blocks = SpatialMarkdownParser.parse(sample)
        assertEquals(6, blocks.size)
        assertEquals(SpatialMarkdownBlock.Heading(2, "Summary"), blocks[0])
        assertEquals(SpatialMarkdownBlock.Paragraph("Here is **bold** and `inline()`."), blocks[1])
        assertEquals(SpatialMarkdownBlock.BulletList(listOf("First item", "Second item")), blocks[2])
        assertEquals(SpatialMarkdownBlock.OrderedList(listOf("1." to "Step one", "2." to "Step two")), blocks[3])
        assertEquals(SpatialMarkdownBlock.BlockQuote("Important note"), blocks[4])
        assertEquals(SpatialMarkdownBlock.CodeBlock("kotlin", "val x = 42"), blocks[5])
    }

    @Test
    fun canonicalLightAndDarkPalettesMaintainLegibleContrastOnLightAndDarkSurroundings() {
        assertEquals(SpatialAppearance.System, SpatialAppearance.fromPrefKey("system"))
        assertEquals(SpatialAppearance.Light, SpatialAppearance.fromPrefKey("light"))
        assertEquals(SpatialAppearance.Dark, SpatialAppearance.fromPrefKey("dark"))
        assertEquals(SpatialAppearance.Dark, SpatialAppearance.fromPrefKey("midnight"))
        assertEquals(SpatialAppearance.System, SpatialAppearance.fromPrefKey("unknown"))

        assertEquals(SpatialPalettes.Light, SpatialPalettes.resolve(SpatialAppearance.System, systemDark = false))
        assertEquals(SpatialPalettes.Dark, SpatialPalettes.resolve(SpatialAppearance.System, systemDark = true))
        assertEquals(SpatialPalettes.Light, SpatialPalettes.resolve(SpatialAppearance.Light, systemDark = true))
        assertEquals(SpatialPalettes.Dark, SpatialPalettes.resolve(SpatialAppearance.Dark, systemDark = false))
        assertFalse(SpatialPalettes.Light.isDark)
        assertTrue(SpatialPalettes.Dark.isDark)

        // Canonical Persona DESIGN_SYSTEM.md status hues: Needs You = Blue, Working = Amber, Unread = Green.
        assertEquals(Color(0xFF007AFF), SpatialPalettes.Light.needsYouDot)
        assertEquals(Color(0xFFE8890C), SpatialPalettes.Light.workingDot)
        assertEquals(Color(0xFF30A46C), SpatialPalettes.Light.unreadDot)
        assertEquals(Color(0xFF0A84FF), SpatialPalettes.Dark.needsYouDot)
        assertEquals(Color(0xFFFFB224), SpatialPalettes.Dark.workingDot)
        assertEquals(Color(0xFF4CC38A), SpatialPalettes.Dark.unreadDot)

        for (palette in listOf(SpatialPalettes.Light, SpatialPalettes.Dark)) {
            for (surrounding in listOf(Color.White, Color.Black)) {
                val window = palette.windowGlass.compositeOver(surrounding)
                val canvas = palette.canvasSurface.compositeOver(window)
                val floating = palette.floatingGlass.compositeOver(surrounding)
                assertTrue(
                    "Low primary contrast for isDark=${palette.isDark} on $surrounding",
                    contrast(canvas, palette.primaryInk) >= 4.5f,
                )
                assertTrue(
                    "Low floating contrast for isDark=${palette.isDark} on $surrounding",
                    contrast(floating, palette.primaryInk) >= 4.5f,
                )
            }
        }
    }

    private fun contrast(a: Color, b: Color): Float {
        val l1 = maxOf(a.luminance(), b.luminance())
        val l2 = minOf(a.luminance(), b.luminance())
        return (l1 + 0.05f) / (l2 + 0.05f)
    }
}
