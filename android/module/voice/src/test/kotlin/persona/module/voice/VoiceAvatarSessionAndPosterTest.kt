package persona.module.voice

import android.graphics.Bitmap
import android.view.Surface
import androidx.compose.ui.graphics.asImageBitmap
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.nio.file.Files
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import okhttp3.OkHttpClient
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.MockResponse
import okio.ByteString
import okio.ByteString.Companion.toByteString
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.hub.ManagerHeader
import persona.module.voice.ProtocolCompatibilityMockServer as MockWebServer

/**
 * End-to-end tests for Protocol 2 negotiation, Protocol 1 fallback, `X-Persona-Manager` routing on
 * `/info`, `/api/v1/assistant`, `/avatar/ws` and `/avatar/poster` (ETag / 304 / 404), Opus/PCM binary
 * routing, `clear(gen)` drop & decode-without-display rules, `avatar_view` transitions, stall fallback,
 * and `VoicePrefs` avatar mode persistence.
 */
@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class VoiceAvatarSessionAndPosterTest {
    private val tempDir: File = Files.createTempDirectory("voice-avatar-test").toFile()

    @After
    fun clean() {
        VoiceAvatarPosterCache.clear()
        tempDir.deleteRecursively()
    }

    @Test
    fun pageNegotiatesProtocol2WhenInfoReports2AndFallsBackToProtocol1Otherwise() = runTest {
        val prefs = VoicePrefs(File(tempDir, "voice.json"))
        val extensions = FakeExtensions().apply {
            extensionInfo = VoiceExtensionInfo(protocol = 2, features = setOf("target", "avatar"))
            assistantTarget = VoiceTarget(machineId = "hub-1", sessionId = "main-session")
        }
        val page = VoicePage(extensions, "voice", prefs, this, voiceText(), manager = "work") { FakeAudio() }
        page.begin()
        advanceUntilIdle()
        extensions.extension.onOpen()
        val p2Start = extensions.socket.texts.single()
        assertTrue("Protocol 2 start includes protocol:2", p2Start.contains(""""protocol":2"""))
        assertTrue("Protocol 2 start binds main target", p2Start.contains(""""target":{"machine_id":"hub-1","session_id":"main-session"}"""))
        assertTrue("Protocol 2 start offers h264+opus avatar", p2Start.contains(""""avatar":{"video":["h264"],"audio":["opus"]}"""))
        assertEquals(listOf("work"), extensions.infoManagers)
        assertEquals(listOf("work"), extensions.targetManagers)
        page.close()

        // Protocol 1 fallback when GET /info is 404 (null) or reports protocol 1.
        val legacyExt = FakeExtensions().apply {
            extensionInfo = VoiceExtensionInfo(protocol = 1)
            assistantTarget = VoiceTarget("hub-1", "main-session")
        }
        val legacyPage = VoicePage(legacyExt, "voice", prefs, this, voiceText()) { FakeAudio() }
        legacyPage.begin()
        advanceUntilIdle()
        legacyExt.extension.onOpen()
        assertEquals("""{"type":"start","model":"deep"}""", legacyExt.socket.texts.single())
        legacyPage.close()
    }

    @Test
    fun httpTransportForwardsManagerHeaderForInfoAssistantAvatarWsAndPosterEtag() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpVoiceExtensions(
                baseUrl = server.url("/").toString(),
                token = "tok",
                client = OkHttpClient(),
                legacy = { false },
                defaultManager = { "assistant" },
            )

            // 1. GET /info with non-default manager
            server.enqueue(MockResponse().setBody("""{"protocol":2,"features":["target","reply"]}"""))
            val info = api.info("voice", manager = "ops")
            assertEquals(VoiceExtensionInfo(2, setOf("target", "reply")), info)
            val infoReq = server.takeRequest()
            assertEquals("/api/v1/extensions/voice/info", infoReq.path)
            assertEquals("Bearer tok", infoReq.getHeader("Authorization"))
            assertEquals("ops", infoReq.getHeader(ManagerHeader))

            // 2. GET /api/v1/assistant with non-default manager
            server.enqueue(MockResponse().setBody("""{"machine_id":"m-fallback","main_machine_id":"m-main","main":"s-main"}"""))
            val target = api.mainTarget(manager = "ops")
            assertEquals(VoiceTarget("m-main", "s-main"), target)
            val assistantReq = server.takeRequest()
            assertEquals("/api/v1/assistant", assistantReq.path)
            assertEquals("ops", assistantReq.getHeader(ManagerHeader))

            // 3. GET /avatar/poster: 200 with ETag, 304 with If-None-Match, 404 avatar_poster_none
            val pngBytes = byteArrayOf(0x89.toByte(), 0x50, 0x4E, 0x47, 1, 2, 3, 4)
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .addHeader("Content-Type", "image/png")
                    .addHeader("ETag", "\"0123456789abcdef\"")
                    .setBody(okio.Buffer().write(pngBytes)),
            )
            val ok = api.avatarPoster("voice", version = "0123456789abcdef", ifNoneMatch = null, manager = "ops")
            assertTrue(ok is AvatarPosterFetchResult.Ok)
            assertArrayEquals(pngBytes, (ok as AvatarPosterFetchResult.Ok).bytes)
            assertEquals("\"0123456789abcdef\"", ok.etag)
            val posterReq1 = server.takeRequest()
            assertEquals("/api/v1/extensions/voice/avatar/poster?v=0123456789abcdef", posterReq1.path)
            assertEquals("ops", posterReq1.getHeader(ManagerHeader))

            server.enqueue(MockResponse().setResponseCode(304))
            assertEquals(
                AvatarPosterFetchResult.NotModified,
                api.avatarPoster("voice", version = "0123456789abcdef", ifNoneMatch = "\"0123456789abcdef\"", manager = "ops"),
            )
            val posterReq2 = server.takeRequest()
            assertEquals("\"0123456789abcdef\"", posterReq2.getHeader("If-None-Match"))
            assertEquals("ops", posterReq2.getHeader(ManagerHeader))

            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"code":"avatar_poster_none"}"""))
            assertEquals(AvatarPosterFetchResult.None, api.avatarPoster("voice", manager = "ops"))
            server.takeRequest()

            // 4. GET /avatar/ws?call=<token> with Bearer + X-Persona-Manager
            val serverClosed = LinkedBlockingQueue<Int>()
            server.enqueue(MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    webSocket.send(byteArrayOf(0x11, 0x01, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 1, 0x65).toByteString())
                }

                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(code, null)
                    serverClosed.add(code)
                }
            }))
            val received = LinkedBlockingQueue<ByteArray>()
            val ws = api.connectAvatar("voice", "call-tok-123", object : VoiceSocketListener {
                override fun onOpen() = Unit
                override fun onText(text: String) = Unit
                override fun onBinary(bytes: ByteArray) { received.add(bytes) }
                override fun onClosed(code: Int, reason: String) = Unit
                override fun onFailure(error: Throwable, status: Int?) = Unit
            }, manager = "ops")
            val wsReq = server.takeRequest()
            assertEquals("/api/v1/extensions/voice/avatar/ws?call=call-tok-123", wsReq.path)
            assertEquals("Bearer tok", wsReq.getHeader("Authorization"))
            assertEquals("ops", wsReq.getHeader(ManagerHeader))
            assertNotNull(received.poll(5, TimeUnit.SECONDS))
            ws.close(1000, "done")
            assertEquals(1000, serverClosed.poll(5, TimeUnit.SECONDS))
        }
    }

    @Test
    fun avatarSessionRoutesOpusPcmGenClearDecodesHiddenFramesAndTracksAvatarViewAndStall() = runTest {
        var now = 1_000L
        val fakeDecoder = RecordingVideoDecoder()
        val fakeOpus = FakeOpusDecoder()
        val fakeAudio = FakeAudio()
        val extensions = FakeExtensions().apply {
            posterResult = AvatarPosterFetchResult.Ok(
                bytes = byteArrayOf(1, 2, 3),
                etag = "\"abcd1234abcd1234\"",
                contentType = "image/png",
            )
        }
        val fakePosterImg = VoiceAvatarPosterImage(
            version = "abcd1234abcd1234",
            etag = "\"abcd1234abcd1234\"",
            bitmap = Bitmap.createBitmap(4, 4, Bitmap.Config.ARGB_8888).asImageBitmap(),
            size = VoiceAvatarVideoSize(448, 768),
            backdropArgb = 0xFF102030.toInt(),
        )
        val session = VoiceSession(
            extensions = extensions,
            extensionId = "voice",
            voice = "calm",
            model = "live-1",
            audio = fakeAudio,
            text = voiceText(),
            manager = "ops",
            protocol = 2,
            target = VoiceTarget("hub", "main"),
            avatarOffer = VoiceAvatarOffer(),
            initialAvatarMode = VoiceAvatarMode.Full,
            initialPageVisible = true,
            initialDeviceVideoAllowed = true,
            posterCacheKey = "test/voice@ops",
            externalScope = this,
            opusDecoderFactory = { fakeOpus },
            videoDecoderFactory = { cb, _ -> fakeDecoder.also { it.callbacks = cb } },
            decodePoster = { _, _, _ -> fakePosterImg },
            nowMs = { now },
        )

        session.start()
        extensions.extension.onOpen()
        // Ready negotiates avatar with portrait 448x768 + poster + token.
        extensions.extension.onText(
            """{"type":"ready","protocol":2,"features":["target","avatar","reply"],"input_rate":16000,"output_rate":24000,""" +
                """"avatar":{"state":"starting","token":"tok-1","poster":"abcd1234abcd1234","video":{"width":448,"height":768}}}""",
        )
        advanceUntilIdle()

        // Immediately sent avatar_view: true after ready and opened /avatar/ws?call=tok-1 with manager=ops.
        assertEquals("""{"type":"avatar_view","on":true}""", extensions.socket.texts[1])
        assertEquals(listOf(Triple("voice", "tok-1", "ops")), extensions.avatarConnectCalls)
        assertEquals(VoiceAvatarVideoSize(448, 768), session.state.value.avatar.announcedSize)
        assertEquals(448f / 768f, session.state.value.avatar.aspect, 0.0001f)
        assertTrue(session.state.value.avatar.poster is VoiceAvatarPosterState.Ready)
        assertFalse("Not showing video while state is starting", session.state.value.avatar.videoVisible)

        // Avatar transitions to live and delivers a keyframe -> video becomes visible.
        extensions.extension.onText("""{"type":"avatar","state":"live","poster":"abcd1234abcd1234"}""")
        fakeAudio.currentPlayhead = VoiceMediaStamp(1L, 100_000L)
        val keyUnit = VoiceAvatarAccessUnit(VoiceMediaStamp(1L, 100_000L), keyframe = true, annexB = byteArrayOf(0, 0, 0, 1, 0x65))
        extensions.avatarListener.onBinary(VoiceAvatarWire.encodeVideoFrame(keyUnit))
        assertEquals(1, fakeDecoder.decodedUnits.size)
        assertTrue("Live un-cut frame renders", fakeDecoder.buffers.last().rendered)
        assertTrue(session.state.value.avatar.videoVisible)

        // Opus frame (0x02) decodes into audio; unknown type (0x99) ignored.
        val opusGen1 = VoiceOpusPacket(VoiceMediaStamp(1L, 100_000L), byteArrayOf(10, 20))
        extensions.extension.onBinary(VoiceAvatarWire.encodeOpusFrame(opusGen1))
        extensions.extension.onBinary(byteArrayOf(0x99.toByte(), 1, 2, 3))
        assertEquals(1, fakeAudio.timedPlayed.size)
        assertEquals(VoiceMediaStamp(1L, 100_000L), fakeAudio.timedPlayed.single().second)

        // clear(gen=1): clears audio, drops Opus gen<=1, hides video gen<=1 while STILL decoding it!
        extensions.extension.onText("""{"type":"clear","gen":1}""")
        assertEquals(1, fakeAudio.clears)
        assertEquals(1, fakeOpus.resets)
        assertFalse("clear hides video immediately (shows poster)", session.state.value.avatar.videoVisible)

        // Stale Opus of gen 1 is dropped.
        extensions.extension.onBinary(VoiceAvatarWire.encodeOpusFrame(VoiceOpusPacket(VoiceMediaStamp(1L, 120_000L), byteArrayOf(30))))
        assertEquals("Dropped Opus gen<=1", 1, fakeAudio.timedPlayed.size)

        // Stale video frame of gen 1 is STILL fed to the H.264 decoder, but discarded without displaying.
        val staleVideo = VoiceAvatarAccessUnit(VoiceMediaStamp(1L, 140_000L), keyframe = false, annexB = byteArrayOf(0, 0, 0, 1, 0x41))
        extensions.avatarListener.onBinary(VoiceAvatarWire.encodeVideoFrame(staleVideo))
        assertEquals("Decoded to preserve reference chain", 2, fakeDecoder.decodedUnits.size)
        assertFalse("Hidden by gen<=1 rule", fakeDecoder.buffers.last().rendered)
        assertTrue("Cut buffer was discarded", fakeDecoder.buffers.last().discarded)
        assertFalse(session.state.value.avatar.videoVisible)

        // Idle frame (gen 0) displays once due on the idle clock; dynamic resolution change updates aspect.
        now = 1_200L
        val idleFrame = VoiceAvatarAccessUnit(VoiceMediaStamp(0L, 180_000L), keyframe = true, annexB = byteArrayOf(0, 0, 0, 1, 0x65))
        fakeDecoder.nextReportedSize = VoiceAvatarVideoSize(512, 512)
        extensions.avatarListener.onBinary(VoiceAvatarWire.encodeVideoFrame(idleFrame))
        now = 1_350L
        advanceTimeBy(160L)
        assertTrue(fakeDecoder.buffers.last().rendered)
        assertTrue(session.state.value.avatar.videoVisible)
        assertEquals(VoiceAvatarVideoSize(512, 512), session.state.value.avatar.decodedSize)
        assertEquals(1f, session.state.value.avatar.aspect, 0.0001f)

        // PCM reply (0x01) falls back to poster while audio plays.
        extensions.extension.onBinary(VoiceAvatarWire.encodePcmFrame(byteArrayOf(5, 6, 7, 8)))
        assertFalse("PCM reply hides video and shows poster", session.state.value.avatar.videoVisible)

        // After reply{end} and playback finishes, fresh idle frame restores live video.
        extensions.extension.onText("""{"type":"reply","state":"end"}""")
        now = 1_500L
        extensions.avatarListener.onBinary(VoiceAvatarWire.encodeVideoFrame(VoiceAvatarAccessUnit(VoiceMediaStamp(0L, 240_000L), false, byteArrayOf(0, 0, 0, 1, 0x41))))
        now = 1_650L
        advanceTimeBy(160L)
        assertTrue(session.state.value.avatar.videoVisible)

        // Stall > 1 s without a new frame falls back to poster.
        now = 2_800L
        advanceTimeBy(1_100L)
        assertFalse("Stall > 1 s falls back to poster", session.state.value.avatar.videoVisible)

        // Switching to Voice only sends avatar_view: false and closes video socket.
        session.setAvatarMode(VoiceAvatarMode.Voice)
        assertEquals("""{"type":"avatar_view","on":false}""", extensions.socket.texts.last())
        assertEquals(1000 to "bye", extensions.avatarSocket.closed)

        // Switching back to Side by side sends avatar_view: true and opens a fresh video socket.
        session.setAvatarMode(VoiceAvatarMode.Side)
        assertEquals("""{"type":"avatar_view","on":true}""", extensions.socket.texts.last())
        assertEquals(2, extensions.avatarSockets.size)

        // Battery saver / animations off (deviceVideoAllowed = false) sends avatar_view: false.
        session.setAvatarVisibility(pageVisible = true, deviceVideoAllowed = false)
        assertEquals("""{"type":"avatar_view","on":false}""", extensions.socket.texts.last())

        // Restoring deviceVideoAllowed sends avatar_view: true; backgrounding (pageVisible = false) sends false.
        session.setAvatarVisibility(pageVisible = true, deviceVideoAllowed = true)
        assertEquals("""{"type":"avatar_view","on":true}""", extensions.socket.texts.last())
        session.setAvatarVisibility(pageVisible = false, deviceVideoAllowed = true)
        assertEquals("""{"type":"avatar_view","on":false}""", extensions.socket.texts.last())

        session.stop()
        assertTrue(fakeOpus.closed)
    }

    @Test
    fun controllerNeverShowsVideoWithoutValidSurfaceAndSchedulesBuffersByAudioClock() = runTest {
        var now = 5_000L
        var playhead: VoiceMediaStamp? = VoiceMediaStamp(1L, 150_000L)
        val fakeDecoder = RecordingVideoDecoder().apply { surfaceReady = false }
        val sent = mutableListOf<String>()
        val videoListeners = mutableListOf<VoiceSocketListener>()
        var latestSnap = VoiceAvatarSnapshot()
        val loader = VoiceAvatarPosterLoader(
            scope = this,
            cacheKey = "sched/voice",
            fetchPoster = { _, _ -> AvatarPosterFetchResult.None },
            onState = {},
        )
        val controller = VoiceAvatarController(
            scope = this,
            initialMode = VoiceAvatarMode.Full,
            sendControl = { sent += it },
            openVideoSocket = { _, listener ->
                videoListeners += listener
                FakeSocket()
            },
            playhead = { playhead },
            posterLoader = loader,
            decoderFactory = { cb, _ -> fakeDecoder.also { it.callbacks = cb } },
            nowMs = { now },
            onSnapshot = { latestSnap = it },
        )

        controller.onReady(
            VoiceEvent.Ready(
                inputRate = 16_000,
                outputRate = 24_000,
                protocol = 2,
                features = setOf("avatar"),
                avatar = VoiceAvatarReady(VoiceAvatarState.Live, token = "t1"),
            ),
        )
        val vListener = videoListeners.single()

        // 1. Without a valid Surface (hasSurface = false), buffer is discarded and showingVideo stays FALSE.
        vListener.onBinary(VoiceAvatarWire.encodeVideoFrame(VoiceAvatarAccessUnit(VoiceMediaStamp(1L, 100_000L), true, byteArrayOf(0, 0, 0, 1, 0x65))))
        assertTrue("Buffer discarded when no surface", fakeDecoder.buffers.last().discarded)
        assertFalse("Never fade out poster without a valid Surface", latestSnap.showingVideo)

        // 2. Attach valid Surface: frame 1 (100 ms <= playhead 150 ms) renders immediately;
        //    frames 2 (200 ms) and 3 (300 ms) are held in schedule waiting for audio playhead (neither rendered nor discarded!).
        fakeDecoder.surfaceReady = true
        vListener.onBinary(VoiceAvatarWire.encodeVideoFrame(VoiceAvatarAccessUnit(VoiceMediaStamp(1L, 100_000L), true, byteArrayOf(0, 0, 0, 1, 0x65))))
        val buf100 = fakeDecoder.buffers.last()
        assertTrue(buf100.rendered)
        assertTrue(latestSnap.showingVideo)

        vListener.onBinary(VoiceAvatarWire.encodeVideoFrame(VoiceAvatarAccessUnit(VoiceMediaStamp(1L, 200_000L), false, byteArrayOf(0, 0, 0, 1, 0x41))))
        val buf200 = fakeDecoder.buffers.last()
        vListener.onBinary(VoiceAvatarWire.encodeVideoFrame(VoiceAvatarAccessUnit(VoiceMediaStamp(1L, 300_000L), false, byteArrayOf(0, 0, 0, 1, 0x41))))
        val buf300 = fakeDecoder.buffers.last()
        assertFalse("Early 200 ms frame waits for playhead", buf200.rendered || buf200.discarded)
        assertFalse("Early 300 ms frame waits for playhead", buf300.rendered || buf300.discarded)
        assertEquals(2, controller.pendingBuffers)

        // 3. Advance audio playhead to 220 ms -> 200 ms frame renders on tick; 300 ms frame still waits.
        playhead = VoiceMediaStamp(1L, 220_000L)
        now = 5_070L
        controller.tick()
        assertTrue("200 ms frame rendered on playhead", buf200.rendered)
        assertFalse("300 ms frame still waiting", buf300.rendered || buf300.discarded)
        assertEquals(1, controller.pendingBuffers)

        // 4. clear(gen=1) immediately discards the queued 300 ms buffer of gen 1 and hides video.
        controller.onClear(1L)
        assertTrue("Queued cut-generation buffer discarded immediately on clear", buf300.discarded)
        assertFalse(buf300.rendered)
        assertEquals(0, controller.pendingBuffers)
        assertFalse(latestSnap.showingVideo)

        controller.stop()
    }

    @Test
    fun avatarModePersistsInVoicePrefsWithoutDisturbingVoiceKeys() {
        val prefs = VoicePrefs(File(tempDir, "voice.json"))
        assertNull(prefs.avatarMode())
        prefs.setVoice("voice", "soft")
        prefs.setAvatarMode(VoiceAvatarMode.Side)
        assertEquals("soft", prefs.voice("voice"))
        assertEquals(VoiceAvatarMode.Side, prefs.avatarMode())
        prefs.setAvatarMode(VoiceAvatarMode.Voice)
        assertEquals(VoiceAvatarMode.Voice, prefs.avatarMode())
        assertEquals("soft", prefs.voice("voice"))
    }

    private class FakeOpusDecoder : OpusAudioDecoder {
        var resets = 0
        var closed = false
        override fun decode(packet: VoiceOpusPacket): DecodedOpusAudio =
            DecodedOpusAudio(ByteArray(0), ByteArray(960) { 1 }, packet.stamp)

        override fun reset() { resets++ }
        override fun close() { closed = true }
    }

    private class FakeVideoBuffer(override val hasSurface: Boolean) : DecodedVideoBuffer {
        var rendered = false
        var discarded = false

        override fun render(): Boolean {
            if (!hasSurface || rendered || discarded) return false
            rendered = true
            return true
        }

        override fun discard() {
            if (!rendered) discarded = true
        }
    }

    private class RecordingVideoDecoder : VoiceAvatarVideoDecoder {
        lateinit var callbacks: VoiceAvatarDecoderCallbacks
        val decodedUnits = mutableListOf<VoiceAvatarAccessUnit>()
        val buffers = mutableListOf<FakeVideoBuffer>()
        var surfaceReady = true
        var nextReportedSize: VoiceAvatarVideoSize? = null
        var closed = false

        override fun attachSurface(surface: Surface?) = Unit

        override fun decode(unit: VoiceAvatarAccessUnit) {
            decodedUnits += unit
            nextReportedSize?.let {
                callbacks.onVideoSize(it)
            }
            val buf = FakeVideoBuffer(hasSurface = surfaceReady)
            buffers += buf
            callbacks.onDecodedBuffer(unit.stamp, nextReportedSize, buf)
        }

        override fun reset() = Unit
        override fun close() { closed = true }
    }
}
