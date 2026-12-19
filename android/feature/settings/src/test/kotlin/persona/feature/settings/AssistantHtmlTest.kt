package persona.feature.settings

import android.webkit.WebView
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

// Configuration, bridge gating, and client interception unit tests for [AssistantHtmlSandbox]
// (docs/assistant/assistant-views.md "Security boundaries each platform must verify"). Robolectric's WebView runs no
// page scripts or network requests; real-WebView security acceptance is verified in [AssistantHtmlSecurityInstrumentedTest].
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class AssistantHtmlTest {
    @Test fun sandboxIsAcceptedOnceWebMessageListenerIsSupported() {
        assertTrue(AssistantHtmlSandbox.Accepted)
        // Robolectric's shadow WebView reports WEB_MESSAGE_LISTENER unsupported, so JVM unit tests render the fallback.
        assertFalse(AssistantHtmlSandbox.runnable())
    }

    @Test fun thePolicyComesBeforeThePage() {
        val doc = AssistantHtmlSandbox.document("<meta http-equiv=\"refresh\" content=\"0;url=https://example.com\"><script>fetch('https://example.com')</script>", bridge = true)
        val policy = doc.indexOf("Content-Security-Policy")
        assertTrue(policy in 0 until doc.indexOf("refresh"))
        assertTrue(policy < doc.indexOf("persona"))
        for (rule in listOf("default-src 'none'", "connect-src 'none'", "frame-src 'none'", "form-action 'none'", "base-uri 'none'", "img-src data:"))
            assertTrue(rule, AssistantHtmlSandbox.Policy.contains(rule))
        assertFalse("No bridge without a key", AssistantHtmlSandbox.document("x", bridge = false).contains(AssistantHtmlSandbox.BridgeObject))
    }

    @Test fun theWebViewKeepsNothingAndGoesNowhere() {
        val view = WebView(ApplicationProvider.getApplicationContext())
        var blocked = 0
        AssistantHtmlSandbox.configure(view, blocked = { blocked++ }, gone = {})
        with(view.settings) {
            assertTrue(javaScriptEnabled)
            assertFalse(domStorageEnabled)
            assertFalse(allowFileAccess)
            assertFalse(allowContentAccess)
            assertTrue(blockNetworkLoads)
            assertFalse(javaScriptCanOpenWindowsAutomatically)
        }
        val client = AssistantHtmlSandbox.SandboxClient(blocked = { blocked++ }, gone = {})
        val response = requireNotNull(client.shouldInterceptRequest(view, null as android.webkit.WebResourceRequest?))
        assertEquals(403, response.statusCode)
        assertEquals(-1, response.data.read())
        assertTrue(client.shouldOverrideUrlLoading(view, null as android.webkit.WebResourceRequest?))
        assertEquals(2, blocked)
        client.allowDocument("YWJj")
        val initialDocReq = object : android.webkit.WebResourceRequest {
            override fun getUrl() = android.net.Uri.parse("data:text/html; charset=utf-8;base64,YWJj")
            override fun isForMainFrame() = true
            override fun isRedirect() = false
            override fun hasGesture() = false
            override fun getMethod() = "GET"
            override fun getRequestHeaders() = emptyMap<String, String>()
        }
        assertNull(client.shouldInterceptRequest(view, initialDocReq))
        assertEquals(403, requireNotNull(client.shouldInterceptRequest(view, initialDocReq)).statusCode)
        client.allowDocument("ZGVm")
        val upperDocReq = object : android.webkit.WebResourceRequest {
            override fun getUrl() = android.net.Uri.parse("DATA:text/html; charset=utf-8;base64,ZGVm")
            override fun isForMainFrame() = true
            override fun isRedirect() = false
            override fun hasGesture() = false
            override fun getMethod() = "GET"
            override fun getRequestHeaders() = emptyMap<String, String>()
        }
        assertNull(client.shouldInterceptRequest(view, upperDocReq))
        assertEquals(403, requireNotNull(client.shouldInterceptRequest(view, upperDocReq)).statusCode)
        val dataImgReq = object : android.webkit.WebResourceRequest {
            override fun getUrl() = android.net.Uri.parse("data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=")
            override fun isForMainFrame() = false
            override fun isRedirect() = false
            override fun hasGesture() = false
            override fun getMethod() = "GET"
            override fun getRequestHeaders() = emptyMap<String, String>()
        }
        assertNull(client.shouldInterceptRequest(view, dataImgReq))
        val dataJsSubReq = object : android.webkit.WebResourceRequest {
            override fun getUrl() = android.net.Uri.parse("data:text/javascript;base64,YWxlcnQoMSk=")
            override fun isForMainFrame() = false
            override fun isRedirect() = false
            override fun hasGesture() = false
            override fun getMethod() = "GET"
            override fun getRequestHeaders() = emptyMap<String, String>()
        }
        assertEquals(403, requireNotNull(client.shouldInterceptRequest(view, dataJsSubReq)).statusCode)
        assertFalse(AssistantHtmlSandbox.SandboxChrome.onCreateWindow(view, false, true, null))
    }

    @Test fun theBridgeTakesOneCheckedMessageFromTheMainFrameOfThisInstance() {
        val policy = HtmlBridgePolicy()
        val reply = """{"kind":"reply","text":"继续讨论这个方案"}"""
        assertNull("A subframe", policy.read(reply, mainFrame = false, instance = 1, current = 1))
        assertNull("An instance replaced since", policy.read(reply, mainFrame = true, instance = 1, current = 2))
        assertNull("Not JSON", policy.read("persona.reply('x')", true, 1, 1))
        assertNull("Too long", policy.read("""{"kind":"reply","text":"${"字".repeat(2001)}"}""", true, 1, 1))
        assertNull("Another kind", policy.read("""{"kind":"eval","text":"x"}""", true, 1, 1))
        assertEquals(HtmlBridgeRequest.Reply("继续讨论这个方案"), policy.read(reply, true, 1, 1))
        assertNull("One confirm at a time", policy.read(reply, true, 1, 1))
        policy.answered(confirmed = false)
        assertEquals(HtmlBridgeRequest.Open("https://example.com"), policy.read("""{"kind":"open","url":"https://example.com"}""", true, 1, 1))
        policy.answered(confirmed = true)
        assertNull("javascript scheme", policy.read("""{"kind":"open","url":"javascript:alert(1)"}""", true, 1, 1))
        assertNull("http scheme", policy.read("""{"kind":"open","url":"http://example.com"}""", true, 1, 1))
        assertNull("file scheme", policy.read("""{"kind":"open","url":"file:///etc/passwd"}""", true, 1, 1))
        assertNull("content scheme", policy.read("""{"kind":"open","url":"content://media/external/images/media/1"}""", true, 1, 1))
        assertNull("settings scheme", policy.read("""{"kind":"open","url":"persona://settings/hub"}""", true, 1, 1))
        assertNull("encoded newline", policy.read("""{"kind":"open","url":"https://example.com/%0A"}""", true, 1, 1))
        assertNull("encoded nul", policy.read("""{"kind":"open","url":"https://example.com/%00"}""", true, 1, 1))
        assertNull("invalid percent escape", policy.read("""{"kind":"open","url":"https://example.com/%ZZ"}""", true, 1, 1))
        val maxHtmlUrl = "https://example.com/" + "a".repeat(persona.core.domain.views.AssistantOpen.HtmlMaxUrlLength - "https://example.com/".length)
        assertNull("over html url cap", policy.read("""{"kind":"open","url":"${maxHtmlUrl}x"}""", true, 1, 1))
        assertEquals(HtmlBridgeRequest.Open(maxHtmlUrl), policy.read("""{"kind":"open","url":"$maxHtmlUrl"}""", true, 1, 1))
        policy.answered(confirmed = true)
        assertEquals(HtmlBridgeRequest.Open("persona://kb/docs/notes/plan.md"), policy.read("""{"kind":"open","url":"persona://kb/docs/notes/plan.md"}""", true, 1, 1))
        policy.answered(confirmed = true)
        assertEquals(HtmlBridgeRequest.Open("persona://file/my-mac/%2Ftmp%2Freport.md"), policy.read("""{"kind":"open","url":"persona://file/my-mac/%2Ftmp%2Freport.md"}""", true, 1, 1))
        policy.answered(confirmed = true)
        assertEquals(HtmlBridgeRequest.Open("HTTPS://example.com/ok"), policy.read("""{"kind":"open","url":"HTTPS://example.com/ok"}""", true, 1, 1))
        policy.answered(confirmed = true)
        assertEquals(HtmlBridgeRequest.Open("persona://task/t1"), policy.read("""{"kind":"open","url":"persona://task/t1"}""", true, 1, 1))
        policy.answered(confirmed = false)
        assertTrue(policy.stopped)
        assertNull("Turned down twice: not asked again", policy.read(reply, true, 1, 1))
        assertNull("Turned down twice: open not asked again", policy.read("""{"kind":"open","url":"https://example.com/2"}""", true, 1, 1))
    }
}
