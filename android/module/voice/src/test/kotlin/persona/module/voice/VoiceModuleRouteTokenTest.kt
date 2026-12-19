package persona.module.voice

import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.moduleapi.ModuleHub
import persona.module.voice.ProtocolCompatibilityMockServer as MockWebServer

/**
 * Verifies [VoiceModule.services] re-reads [ModuleHub.token] and [ModuleHub.address] per call so switching from a
 * primary hub to a mesh member hub uses the member's credential on both HTTP and WebSocket requests (Refs #21994).
 */
class VoiceModuleRouteTokenTest {
    @Test fun voiceModuleUsesActiveRouteTokenAcrossRouteSwitch() = runBlocking<Unit> {
        MockWebServer().use { primary ->
            MockWebServer().use { member ->
                var currentAddress: String = primary.url("/").toString().trimEnd('/')
                var currentToken = "primary-token"
                val moduleHub = object : ModuleHub {
                    override val identity = "pairing-1"
                    override val features = MutableStateFlow(setOf("extensions"))
                    override val token: String get() = currentToken
                    override val http = OkHttpClient()
                    override fun address() = currentAddress
                    override fun isCurrent() = true
                }
                val voice = (VoiceModule.services(moduleHub) as VoiceServices).extensions

                primary.enqueue(MockResponse().setBody("""{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"running"}]}"""))
                assertEquals("voice", voice.voiceExtension()?.id)
                assertEquals("Bearer primary-token", primary.takeRequest().getHeader("Authorization"))

                // Route switches to a paired member hub with its own credential.
                currentAddress = member.url("/").toString().trimEnd('/')
                currentToken = "member-token"

                member.enqueue(MockResponse().setBody("""{"voices":[{"id":"alloy","name":"Alloy"}],"default":"alloy"}"""))
                assertEquals("alloy", voice.voices("voice", null).default)
                val voicesReq = member.takeRequest()
                assertEquals("/api/v1/extensions/voice/voices", voicesReq.path)
                assertEquals("Bearer member-token", voicesReq.getHeader("Authorization"))

                val opened = CountDownLatch(1)
                val closed = CountDownLatch(1)
                member.enqueue(MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                    override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                        webSocket.close(code, null)
                    }
                    override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                        closed.countDown()
                    }
                }))
                val ws = voice.connect("voice", object : VoiceSocketListener {
                    override fun onOpen() = opened.countDown()
                    override fun onText(text: String) = Unit
                    override fun onBinary(bytes: ByteArray) = Unit
                    override fun onClosed(code: Int, reason: String) = Unit
                    override fun onFailure(error: Throwable, status: Int?) = Unit
                })
                try {
                    assertTrue("voice WebSocket did not open", opened.await(5, TimeUnit.SECONDS))
                    val wsReq = member.takeRequest()
                    assertEquals("/api/v1/extensions/voice/ws", wsReq.path)
                    assertEquals("Bearer member-token", wsReq.getHeader("Authorization"))
                } finally {
                    ws.close()
                    assertTrue("voice WebSocket did not close", closed.await(5, TimeUnit.SECONDS))
                }
            }
        }
    }
}
