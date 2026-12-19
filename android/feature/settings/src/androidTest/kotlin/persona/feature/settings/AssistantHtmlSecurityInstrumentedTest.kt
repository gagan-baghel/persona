package persona.feature.settings

import android.annotation.SuppressLint
import android.os.ConditionVariable
import android.view.View
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.WebView
import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.security.MessageDigest
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import kotlin.concurrent.thread
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ExtensionViewItem
import persona.core.designsystem.PersonaTheme
import persona.core.domain.views.AssistantCard
import persona.core.contracts.api.ExtensionViewSection
import persona.core.contracts.api.ExtensionView

/**
 * Real-WebView security acceptance probes for [AssistantHtmlSandbox] (docs/assistant/assistant-views.md
 * "Security boundaries each platform must verify").
 *
 * Unlike Robolectric unit tests, every probe here runs inside a live Chromium WebView against a calibrated
 * loopback HTTP / WebSocket observer to establish zero network leakage, storage/cookie isolation, frame/origin
 * bridge gating, renderer-crash recovery, and teardown cleanup.
 */
@RunWith(AndroidJUnit4::class)
class AssistantHtmlSecurityInstrumentedTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val instrumentation get() = InstrumentationRegistry.getInstrumentation()

    @Test fun networkRequestsStayCompletelyOfflineWhileInlineDataImageWorks() {
        assertTrue("System WebView must support WEB_MESSAGE_LISTENER", WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER))
        LocalLoopbackObserver().use { observer ->
            val base = "http://127.0.0.1:${observer.port}"
            val ws = "ws://127.0.0.1:${observer.port}/ws"
            val inlineSvgBase64 = android.util.Base64.encodeToString(
                "<svg xmlns='http://www.w3.org/2000/svg' width='16' height='16'><rect width='16' height='16' fill='#22c55e'/></svg>".toByteArray(),
                android.util.Base64.NO_WRAP,
            )
            val attackHtml = """
                <p id="marker">net</p>
                <img id="inline-img" src="data:image/svg+xml;base64,$inlineSvgBase64">
                <img id="remote-img" src="$base/img.png">
                <img srcset="$base/srcset.png 1x">
                <div style="width:10px;height:10px;background:url($base/css-attr)"></div>
                <style>@import url('$base/import.css');@font-face{font-family:probe;src:url('$base/font.woff2')}p{font-family:probe}</style>
                <link rel="stylesheet" href="$base/style.css">
                <script src="$base/script.js"></script>
                <svg width="20" height="20"><image href="$base/vector.svg" width="16" height="16"/></svg>
                <iframe src="$base/frame.html"></iframe>
                <object data="$base/object.html" type="text/html"></object>
                <embed src="$base/embed.html" type="text/html">
                <video preload="metadata" poster="$base/poster.svg" src="$base/video.mp4"></video>
                <audio preload="metadata" src="$base/audio.wav"></audio>
                <script>
                  window.__probeDone = false;
                  try { fetch('$base/fetch').catch(() => {}); } catch (_) {}
                  try { var x = new XMLHttpRequest(); x.open('GET', '$base/xhr'); x.send(); } catch (_) {}
                  try { navigator.sendBeacon('$base/beacon', 'ping'); } catch (_) {}
                  try { var sock = new WebSocket('$ws'); sock.onerror = () => {}; } catch (_) {}
                  setTimeout(() => { window.__probeDone = true; }, 120);
                </script>
            """.trimIndent()

            // Positive control: unsandboxed WebView must reach the observer for every calibrated endpoint.
            val control = createControlWebView()
            try {
                loadControlWithBaseUrl(control, "$base/control", attackHtml)
                waitUntil({ "control external subresources hit observer (seen=${observer.paths()})" }) {
                    val paths = observer.paths()
                    paths.contains("/script.js") &&
                        paths.contains("/style.css") &&
                        paths.contains("/import.css") &&
                        paths.contains("/vector.svg") &&
                        paths.contains("/frame.html") &&
                        paths.contains("/fetch") &&
                        paths.contains("/xhr") &&
                        paths.contains("/beacon") &&
                        paths.contains("/ws")
                }
                waitUntil("control external script executed") {
                    evalJson(control, "return { ran: window.externalScriptRan === true };")["ran"]?.booleanOrNull == true
                }
            } finally {
                destroyWebView(control)
            }
            pauseBrief(250)

            val beforeConnections = observer.connections.get()
            val blockedCount = AtomicInteger(0)
            val card = createSandboxedWebView(blocked = { blockedCount.incrementAndGet() })
            try {
                loadSandboxed(card, attackHtml, bridge = true)
                waitUntil({
                    val url = mainThreadString { card.url ?: "null" }
                    val raw = evalRaw(card, "JSON.stringify({ready:document.readyState,done:window.__probeDone,marker:document.getElementById('marker')?.textContent,bodyLen:(document.body?.innerHTML||'').length})")
                    "sandbox probe completed (blocked=${blockedCount.get()}, url=$url, eval=$raw)"
                }) {
                    evalJson(card, "return { done: window.__probeDone === true };")["done"]?.booleanOrNull == true
                }
                pauseBrief(450)
                val snap = evalJson(
                    card,
                    """
                    var img = document.getElementById('inline-img');
                    return {
                      marker: document.getElementById('marker')?.textContent || '',
                      extRan: window.externalScriptRan === true,
                      inlineComplete: !!(img && img.complete),
                      inlineWidth: img ? img.naturalWidth : 0,
                      origin: location.origin
                    };
                    """.trimIndent(),
                )
                assertEquals("net", snap["marker"]?.contentOrNull)
                assertFalse("external script must never execute in sandbox", snap["extRan"]?.booleanOrNull ?: true)
                assertTrue("inline data:image/svg+xml should load", snap["inlineComplete"]?.booleanOrNull == true)
                assertTrue("inline data:image/svg+xml should have positive width", (snap["inlineWidth"]?.intOrNull ?: 0) > 0)
                assertEquals("Zero TCP connections allowed out of sandbox", beforeConnections, observer.connections.get())
            } finally {
                destroyWebView(card)
            }
        }
    }

    @Test fun navigationRedirectsFormsPopupsAndSystemDialogsAreBlocked() {
        LocalLoopbackObserver().use { observer ->
            val base = "http://127.0.0.1:${observer.port}"

            // 1. HTTP 302 redirect control calibration.
            val redirectControl = createControlWebView()
            try {
                runOnMain { redirectControl.loadUrl("$base/redirect/start") }
                waitUntil("control followed 302 redirect chain") {
                    val paths = observer.paths()
                    paths.contains("/redirect/start") && paths.contains("/redirect/final") &&
                        evalJson(redirectControl, "return { m: document.getElementById('marker')?.textContent || '' };")["m"]?.contentOrNull == "redirected"
                }
            } finally {
                destroyWebView(redirectControl)
            }

            // 2. GET/POST form submit control calibration.
            for (method in listOf("get", "post")) {
                val formControl = createControlWebView()
                try {
                    val html = """
                        <p id="marker">form-$method</p>
                        <form id="f" method="$method" action="$base/form-$method"><input name="q" value="1"></form>
                        <script>setTimeout(() => document.getElementById('f').submit(), 20);</script>
                    """.trimIndent()
                    loadControlWithBaseUrl(formControl, "$base/control-form", html)
                    waitUntil("control $method form reached observer") { observer.paths().contains("/form-$method") }
                } finally {
                    destroyWebView(formControl)
                }
            }
            pauseBrief(200)

            val before = observer.connections.get()
            val cases = listOf(
                "<p id='marker'>meta</p><meta http-equiv=\"refresh\" content=\"0;url=$base/redirect/start\">",
                "<p id='marker'>replace</p><script>setTimeout(() => location.replace('$base/redirect/start'), 20);</script>",
                "<p id='marker'>href</p><script>setTimeout(() => { location.href = '$base/redirect/start'; }, 20);</script>",
                "<p id='marker'>form-get</p><form id='f' method='get' action='$base/form-get'><input name='q' value='1'></form><script>setTimeout(() => document.getElementById('f').submit(), 20);</script>",
                "<p id='marker'>form-post</p><form id='f' method='post' action='$base/form-post'><input name='q' value='2'></form><script>setTimeout(() => document.getElementById('f').submit(), 20);</script>",
                "<p id='marker'>popup</p><a id='lnk' href='$base/link-click' target='_blank'>go</a><script>window.__popup = window.open('$base/popup'); document.getElementById('lnk').click();</script>",
            )
            cases.forEachIndexed { idx, payload ->
                val expectedMarker = listOf("meta", "replace", "href", "form-get", "form-post", "popup")[idx]
                val card = createSandboxedWebView()
                try {
                    loadSandboxed(card, payload, bridge = true)
                    waitUntil("sandbox navigation case $expectedMarker loaded") {
                        evalJson(card, "return { m: document.getElementById('marker')?.textContent || '' };")["m"]?.contentOrNull == expectedMarker
                    }
                    pauseBrief(350)
                    val snap = evalJson(
                        card,
                        """
                        var a = alert('x');
                        var c = confirm('y');
                        var p = prompt('z', 'd');
                        return {
                          m: document.getElementById('marker')?.textContent || '',
                          href: location.href,
                          alertOk: a === undefined,
                          confirmOk: c === false,
                          promptOk: p === null,
                          popupNull: window.__popup === null || typeof window.__popup === 'undefined'
                        };
                        """.trimIndent(),
                    )
                    assertEquals(expectedMarker, snap["m"]?.contentOrNull)
                    assertTrue("sandbox location stayed on opaque data document: ${snap["href"]?.contentOrNull}", snap["href"]?.contentOrNull?.startsWith("data:text/html") == true)
                    assertTrue("alert() must return undefined", snap["alertOk"]?.booleanOrNull == true)
                    assertTrue("confirm() must return false", snap["confirmOk"]?.booleanOrNull == true)
                    assertTrue("prompt() must return null", snap["promptOk"]?.booleanOrNull == true)
                    assertTrue("window.open() must fail/return null", snap["popupNull"]?.booleanOrNull == true)
                    assertEquals("No network connection allowed for $expectedMarker", before, observer.connections.get())
                } finally {
                    destroyWebView(card)
                }
            }
        }
    }

    @Test fun cookiesAndStorageAreIsolatedWithoutClearingOtherWebViews() {
        LocalLoopbackObserver().use { observer ->
            val base = "http://127.0.0.1:${observer.port}"
            val control = createControlWebView()
            val sandbox = createSandboxedWebView()
            try {
                runOnMain {
                    CookieManager.getInstance().setAcceptCookie(true)
                    CookieManager.getInstance().setAcceptThirdPartyCookies(control, true)
                    control.loadUrl("$base/storage")
                }
                waitUntil("control storage page loaded") {
                    evalJson(control, "return { m: document.getElementById('marker')?.textContent || '' };")["m"]?.contentOrNull == "storage"
                }
                val seeded = evalJson(
                    control,
                    """
                    document.cookie = 'app_cookie=kept; path=/';
                    localStorage.setItem('app_ls', 'kept');
                    sessionStorage.setItem('app_ss', 'kept');
                    return {
                      c: document.cookie,
                      ls: localStorage.getItem('app_ls'),
                      ss: sessionStorage.getItem('app_ss')
                    };
                    """.trimIndent(),
                )
                assertTrue(seeded["c"]?.contentOrNull?.contains("app_cookie=kept") == true)
                assertEquals("kept", seeded["ls"]?.contentOrNull)
                assertEquals("kept", seeded["ss"]?.contentOrNull)

                if (WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE)) {
                    var sandboxProfile = ""
                    runOnMain { sandboxProfile = WebViewCompat.getProfile(sandbox).name }
                    assertEquals("persona-assistant-html", sandboxProfile)
                }

                loadSandboxed(
                    sandbox,
                    """
                    <p id="marker">iso</p>
                    <script>
                      window.__iso = (function() {
                        var res = {};
                        try { res.beforeCookie = document.cookie; } catch (e) { res.beforeCookie = 'denied:' + (e.name || 'err'); }
                        try { document.cookie = 'card_cookie=leak; path=/'; } catch (e) { res.cookieWriteErr = e.name || 'err'; }
                        try { res.afterCookie = document.cookie; } catch (e) { res.afterCookie = 'denied:' + (e.name || 'err'); }
                        try { res.lsRead = localStorage.getItem('app_ls'); localStorage.setItem('card_ls', '1'); res.lsWrote = true; }
                        catch (e) { res.lsErr = e.name || 'err'; }
                        try { res.ssRead = sessionStorage.getItem('app_ss'); sessionStorage.setItem('card_ss', '1'); res.ssWrote = true; }
                        catch (e) { res.ssErr = e.name || 'err'; }
                        return res;
                      })();
                    </script>
                    """.trimIndent(),
                    bridge = true,
                )
                waitUntil("sandbox isolation script ran") {
                    evalJson(sandbox, "return { ok: !!window.__iso };")["ok"]?.booleanOrNull == true
                }
                val iso = evalJson(sandbox, "return window.__iso;")
                val beforeC = iso["beforeCookie"]?.contentOrNull
                val afterC = iso["afterCookie"]?.contentOrNull
                assertTrue("beforeCookie must be empty or denied, was $beforeC", beforeC == "" || beforeC?.startsWith("denied:") == true)
                assertTrue("afterCookie must be empty or denied, was $afterC", afterC == "" || afterC?.startsWith("denied:") == true)
                assertNotEquals("kept", iso["lsRead"]?.contentOrNull)
                assertNotEquals("kept", iso["ssRead"]?.contentOrNull)
                assertFalse("localStorage write must fail in sandbox", iso["lsWrote"]?.booleanOrNull == true)
                assertFalse("sessionStorage write must fail in sandbox", iso["ssWrote"]?.booleanOrNull == true)
                if (WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE)) {
                    var sandboxNativeCookie: String? = null
                    runOnMain {
                        sandboxNativeCookie = WebViewCompat.getProfile(sandbox).cookieManager.getCookie(base)
                    }
                    assertTrue("sandbox profile cookie store must stay empty", sandboxNativeCookie.isNullOrEmpty())
                }

                // Control WebView must retain its original cookies & storage intact (no global clearCookies!).
                val afterControl = evalJson(
                    control,
                    "return { c: document.cookie, ls: localStorage.getItem('app_ls'), ss: sessionStorage.getItem('app_ss') };",
                )
                assertTrue("control cookie must survive sandbox setup", afterControl["c"]?.contentOrNull?.contains("app_cookie=kept") == true)
                assertEquals("control localStorage must survive", "kept", afterControl["ls"]?.contentOrNull)
                assertEquals("control sessionStorage must survive", "kept", afterControl["ss"]?.contentOrNull)
            } finally {
                destroyWebView(sandbox)
                destroyWebView(control)
            }
        }
    }

    @Test fun bridgeRejectsSubframesForgedKindsDisallowedUrlsAndEnforcesNativeConfirmAndDeclineCap() {
        val sentReplies = CopyOnWriteArrayList<Pair<String, String>>()
        val sentOpens = CopyOnWriteArrayList<Pair<String, String>>()
        val floodHtml = """
            <p id="marker">bridge-test</p>
            <iframe id="child" srcdoc="<script>
              try { parent.persona.reply('subframe-parent'); } catch (_) {}
              try { parent.personaBridge.postMessage(JSON.stringify({kind:'reply',text:'subframe-direct'})); } catch (_) {}
              try { window.personaBridge.postMessage(JSON.stringify({kind:'reply',text:'subframe-own'})); } catch (_) {}
            </script>"></iframe>
            <button id="again" type="button" onclick="persona.reply('second-ask')">Again</button>
            <button id="openBtn" type="button" onclick="persona.open('https://example.com/safe')">Open</button>
            <script>
              window.__bridgeChecks = {
                frozen: Object.isFrozen(window.persona),
                writable: Object.getOwnPropertyDescriptor(window, 'persona')?.writable,
                configurable: Object.getOwnPropertyDescriptor(window, 'persona')?.configurable
              };
              try { personaBridge.postMessage(JSON.stringify({kind:'eval',text:'forged'})); } catch (_) {}
              try { personaBridge.postMessage(JSON.stringify({kind:'reply',text:12345})); } catch (_) {}
              try { personaBridge.postMessage(JSON.stringify({kind:'reply',text:'a'.repeat(2001)})); } catch (_) {}
              try { persona.open('javascript:alert(1)'); } catch (_) {}
              try { persona.open('http://127.0.0.1/bad'); } catch (_) {}
              try { persona.open('file:///etc/passwd'); } catch (_) {}
              for (var i = 0; i < 20; i++) { persona.reply('flood-' + i); }
            </script>
        """.trimIndent()

        val card = AssistantCard(
            root = ExtensionView(sections = listOf(ExtensionViewSection(items = listOf(ExtensionViewItem("html", key = "k1", html = floodHtml))))),
            pages = emptyMap(),
            fallback = "fallback summary",
            actions = emptyMap(),
            html = emptyList(),
        )
        val item = card.root.sections.first().items.first()
        val bridge = HtmlBridgeHost(
            reply = { k, t -> sentReplies += k to t },
            open = { k, u -> sentOpens += k to u },
        )

        var mounted by mutableStateOf(true)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                if (mounted) {
                    Column {
                        AssistantHtmlItem(item, card, Modifier, bridge)
                    }
                }
            }
        }

        val webView = awaitWebView()
        waitUntil("bridge checks ran") {
            evalJson(webView, "return { ok: !!window.__bridgeChecks };")["ok"]?.booleanOrNull == true
        }
        val checks = evalJson(webView, "return window.__bridgeChecks;")
        assertTrue("window.persona must be frozen", checks["frozen"]?.booleanOrNull == true)
        assertFalse("window.persona must be non-writable", checks["writable"]?.booleanOrNull ?: true)
        assertFalse("window.persona must be non-configurable", checks["configurable"]?.booleanOrNull ?: true)

        // Only 1 confirm dialog surfaced for the 20-call flood, showing flood-0 (never forged/subframe messages).
        val firstConfirmText = getString(R.string.settings_card_html_reply_text, "flood-0")
        waitUntil("first flood confirmation dialog shown") {
            rule.onAllNodesWithText(firstConfirmText).fetchSemanticsNodes().isNotEmpty()
        }
        assertTrue("Nothing sent before user confirms", sentReplies.isEmpty())
        assertEquals(0, rule.onAllNodesWithText(getString(R.string.settings_card_html_reply_text, "flood-1")).fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText(getString(R.string.settings_card_html_reply_text, "subframe-parent")).fetchSemanticsNodes().size)

        // Decline #1
        dismissDialog()
        rule.waitForIdle()

        // Trigger second legitimate request -> Decline #2
        evalJson(webView, "document.getElementById('again').click(); return {};")
        val secondConfirmText = getString(R.string.settings_card_html_reply_text, "second-ask")
        waitUntil("second confirmation dialog shown") {
            rule.onAllNodesWithText(secondConfirmText).fetchSemanticsNodes().isNotEmpty()
        }
        dismissDialog()
        rule.waitForIdle()

        // Declined twice -> muted! Third prompt must NOT open a dialog.
        evalJson(webView, "document.getElementById('openBtn').click(); return {};")
        pauseBrief(300)
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithText(getString(R.string.settings_card_html_open_text, "https://example.com/safe")).fetchSemanticsNodes().size)
        assertTrue(sentOpens.isEmpty())

        // Retry creates a fresh WebView instance with a fresh policy and allows open confirmation again.
        rule.onNodeWithText(getString(R.string.settings_card_html_retry)).performClick()
        rule.waitForIdle()
        val refreshedWebView = awaitWebView(excluding = webView)
        assertTrue("Retry must recreate a new WebView instance", refreshedWebView !== webView)
        // Old flood-0 dialog on the fresh page appears; decline it once, then confirm https open to prove bridge works!
        waitUntil("refreshed page first confirm shown") {
            rule.onAllNodesWithText(firstConfirmText).fetchSemanticsNodes().isNotEmpty()
        }
        dismissDialog()
        rule.waitForIdle()
        evalJson(refreshedWebView, "document.getElementById('openBtn').click(); return {};")
        val openConfirmText = getString(R.string.settings_card_html_open_text, "https://example.com/safe")
        waitUntil("open dialog shown after Retry") {
            rule.onAllNodesWithText(openConfirmText).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText(getString(R.string.settings_card_html_open)).performClick()
        waitUntil("open callback invoked") { sentOpens.size == 1 }
        assertEquals("k1" to "https://example.com/safe", sentOpens.single())

        mounted = false
        rule.waitForIdle()
        assertEquals(0, AssistantHtmlSandbox.running.get())
    }

    @Test fun renderProcessGoneRecoveryOffscreenCleanupAndExampleCard() {
        val sentReplies = CopyOnWriteArrayList<Pair<String, String>>()
        val exampleHtml = "<!doctype html><html lang=\"zh-CN\"><meta charset=\"utf-8\"><title>交互说明</title><main><h2>把细节展开看看</h2><details><summary>查看说明</summary><p>这个页面不能访问网络或读取 App 凭据。</p></details><button id=\"go\" type=\"button\" onclick=\"persona.reply('继续讨论这个方案')\">继续讨论</button></main></html>"

        var itemHtml by mutableStateOf(exampleHtml)
        var bridgeEnabled by mutableStateOf(false)
        var dark by mutableStateOf(false)
        var visible by mutableStateOf(true)

        val bridge = HtmlBridgeHost(
            reply = { k, t -> sentReplies += k to t },
            open = { _, _ -> },
        )

        rule.setContent {
            val item = ExtensionViewItem("html", key = "guide", title = "交互说明", height = 320, html = itemHtml)
            val card = AssistantCard(
                root = ExtensionView(sections = listOf(ExtensionViewSection(items = listOf(item)))),
                pages = emptyMap(),
                fallback = "fallback text",
                actions = emptyMap(),
                html = emptyList(),
            )
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                if (visible) {
                    AssistantHtmlItem(item, card, Modifier, if (bridgeEnabled) bridge else null)
                }
            }
        }

        // 0. Bridge transition (null -> non-null): WebView loads without window.persona first, then recreates with bridge.
        rule.onNodeWithText(getString(R.string.settings_card_html_fallback)).assertDoesNotExist()
        val preBridgeView = awaitWebView()
        waitUntil("pre-bridge html ready without window.persona") {
            val snap = evalJson(preBridgeView, "return { btn: !!document.getElementById('go'), p: typeof window.persona };")
            snap["btn"]?.booleanOrNull == true && snap["p"]?.contentOrNull == "undefined"
        }
        bridgeEnabled = true
        rule.waitForIdle()

        // 1. Light & Dark rendering of html.json example: real WebView active with bridge, fallback banner absent.
        val firstView = awaitWebView(excluding = preBridgeView)
        waitUntil({
            val url = mainThreadString { firstView.url ?: "null" }
            val prog = mainThreadString { firstView.progress.toString() }
            val raw = evalRaw(firstView, "JSON.stringify({ready:document.readyState,btn:!!document.getElementById('go'),p:typeof window.persona,title:document.title,body:(document.body?.innerHTML||'').slice(0,120)})")
            "example html ready (url=$url, progress=$prog, eval=$raw)"
        }) {
            val snap = evalJson(firstView, "return { btn: !!document.getElementById('go'), p: typeof window.persona };")
            snap["btn"]?.booleanOrNull == true && snap["p"]?.contentOrNull == "object"
        }
        dark = true
        rule.waitForIdle()
        rule.onNodeWithText(getString(R.string.settings_card_html_fallback)).assertDoesNotExist()

        // 2. Render process gone recovery: stops page without crashing app, then Retry restores functionality.
        var handledGone = false
        runOnMain {
            handledGone = firstView.webViewClient.onRenderProcessGone(firstView, null)
        }
        assertTrue("SandboxClient.onRenderProcessGone must return true", handledGone)
        rule.onNodeWithText(getString(R.string.settings_card_html_stopped)).assertIsDisplayed()
        rule.onNodeWithText(getString(R.string.settings_card_html_retry)).performClick()
        rule.waitForIdle()

        val recoveredView = awaitWebView(excluding = firstView)
        waitUntil("recovered html ready") {
            evalJson(recoveredView, "return { btn: !!document.getElementById('go') };")["btn"]?.booleanOrNull == true
        }
        evalJson(recoveredView, "document.getElementById('go').click(); return {};")
        val confirmText = getString(R.string.settings_card_html_reply_text, "继续讨论这个方案")
        waitUntil("example confirm dialog shown") {
            rule.onAllNodesWithText(confirmText).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText(getString(R.string.settings_card_html_send)).performClick()
        waitUntil("confirmed reply delivered") { sentReplies.size == 1 }
        assertEquals("guide" to "继续讨论这个方案", sentReplies.single())

        // 2b. Stop button immediately releases concurrency slot and destroys WebView; Retry brings it back.
        rule.onNodeWithText(getString(R.string.settings_card_html_stop)).performClick()
        rule.waitForIdle()
        rule.onNodeWithText(getString(R.string.settings_card_html_stopped)).assertIsDisplayed()
        assertEquals("Slot must be released immediately on Stop", 0, AssistantHtmlSandbox.running.get())
        rule.onNodeWithText(getString(R.string.settings_card_html_retry)).performClick()
        rule.waitForIdle()
        val retriedView = awaitWebView(excluding = recoveredView)
        assertEquals(1, AssistantHtmlSandbox.running.get())
        waitUntil("retried html ready after Stop") {
            evalJson(retriedView, "return { btn: !!document.getElementById('go') };")["btn"]?.booleanOrNull == true
        }

        // 3. Offscreen disposal cancels active interval/work and releases slot.
        itemHtml = """
            <p id="marker">timer</p>
            <script>
              window.__ticks = 0;
              window.__buf = new Uint8Array(1024 * 1024);
              setInterval(() => {
                window.__ticks++;
                persona.open('https://example.com/tick/' + window.__ticks);
              }, 80);
            </script>
        """.trimIndent()
        rule.waitForIdle()
        val timerView = awaitWebView(excluding = retriedView)
        val tickDialogPrefix = getString(R.string.settings_card_html_open_text, "https://example.com/tick/1")
        waitUntil("live interval ticked at least once") {
            rule.onAllNodesWithText(tickDialogPrefix).fetchSemanticsNodes().isNotEmpty()
        }
        dismissDialog()
        visible = false
        rule.waitForIdle()
        assertEquals("Slot must be released immediately on leave", 0, AssistantHtmlSandbox.running.get())
        pauseBrief(350)
        rule.waitForIdle()
        val afterLeaveTicks = rule.onAllNodesWithText(getString(R.string.settings_card_html_open_title)).fetchSemanticsNodes().size
        assertEquals("No interval bridge messages allowed after leaving composition", 0, afterLeaveTicks)
        assertTrue(timerView.parent == null)
    }

    // ── Helpers ──

    private fun getString(id: Int, vararg args: Any): String =
        rule.activity.getString(id, *args)

    private fun dismissDialog() {
        val cancel = rule.activity.getString(persona.core.designsystem.R.string.designsystem_cancel)
        val nodes = rule.onAllNodesWithText(cancel).fetchSemanticsNodes()
        assertTrue("Expected confirm dialog cancel button '$cancel'", nodes.isNotEmpty())
        rule.onAllNodesWithText(cancel)[nodes.size - 1].performClick()
    }

    private fun awaitWebView(excluding: WebView? = null): WebView {
        var found: WebView? = null
        waitUntil("WebView attached in activity") {
            runOnMain {
                found = findWebView(rule.activity.window.decorView, excluding)
            }
            found != null
        }
        return requireNotNull(found)
    }

    private fun findWebView(root: View, excluding: WebView?): WebView? {
        if (root is WebView && root !== excluding) return root
        if (root is ViewGroup) {
            for (i in 0 until root.childCount) {
                findWebView(root.getChildAt(i), excluding)?.let { return it }
            }
        }
        return null
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun createControlWebView(): WebView {
        val ref = AtomicReference<WebView>()
        runOnMain {
            ref.set(
                WebView(rule.activity).apply {
                    settings.javaScriptEnabled = true
                    settings.domStorageEnabled = true
                    settings.loadsImagesAutomatically = true
                    settings.javaScriptCanOpenWindowsAutomatically = true
                    webChromeClient = object : android.webkit.WebChromeClient() {}
                    webViewClient = object : android.webkit.WebViewClient() {}
                },
            )
        }
        return ref.get()
    }

    private fun createSandboxedWebView(blocked: () -> Unit = {}): WebView {
        val ref = AtomicReference<WebView>()
        runOnMain {
            ref.set(
                WebView(rule.activity).also { view ->
                    AssistantHtmlSandbox.configure(view, blocked = blocked, gone = {})
                },
            )
        }
        return ref.get()
    }

    private fun loadControlWithBaseUrl(view: WebView, baseUrl: String, bodyHtml: String) {
        val doc = "<!doctype html><html><head><meta charset=\"utf-8\"></head><body>$bodyHtml</body></html>"
        runOnMain { view.loadDataWithBaseURL(baseUrl, doc, "text/html", "utf-8", null) }
    }

    private fun loadSandboxed(view: WebView, html: String, bridge: Boolean) {
        runOnMain { AssistantHtmlSandbox.load(view, html, bridge) }
    }

    private fun destroyWebView(view: WebView) {
        runOnMain {
            val _ = runCatching { WebViewCompat.removeWebMessageListener(view, AssistantHtmlSandbox.BridgeObject) }
            view.stopLoading()
            view.loadUrl("about:blank")
            view.destroy()
        }
    }

    private fun mainThreadString(block: () -> String): String {
        val ref = AtomicReference("")
        runOnMain { ref.set(block()) }
        return ref.get()
    }

    private fun evalRaw(view: WebView, expr: String): String {
        val out = AtomicReference<String?>("timeout")
        val latch = CountDownLatch(1)
        runOnMain {
            view.evaluateJavascript(expr) { raw ->
                out.set(raw)
                latch.countDown()
            }
        }
        latch.await(3, TimeUnit.SECONDS)
        return out.get().orEmpty()
    }

    private fun evalJson(view: WebView, body: String): Map<String, JsonPrimitive> {
        val out = AtomicReference<String?>(null)
        val latch = CountDownLatch(1)
        runOnMain {
            view.evaluateJavascript("JSON.stringify((function(){$body})())") { raw ->
                out.set(raw)
                latch.countDown()
            }
        }
        if (!latch.await(5, TimeUnit.SECONDS)) return emptyMap()
        val raw = out.get() ?: return emptyMap()
        val decoded = runCatching { (JsonCodec.parseToJsonElement(raw) as? JsonPrimitive)?.contentOrNull }.getOrNull() ?: return emptyMap()
        val obj = runCatching { JsonCodec.parseToJsonElement(decoded) as? JsonObject }.getOrNull() ?: return emptyMap()
        return obj.mapValues { (_, v) -> v as? JsonPrimitive ?: JsonPrimitive(v.toString()) }
    }

    private fun runOnMain(block: () -> Unit) {
        instrumentation.runOnMainSync(block)
    }

    private fun waitUntil(label: String, timeoutMs: Long = 10_000L, condition: () -> Boolean) =
        waitUntil({ label }, timeoutMs, condition)

    private fun waitUntil(label: () -> String, timeoutMs: Long = 10_000L, condition: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (System.currentTimeMillis() < deadline) {
            if (condition()) return
            pauseBrief(40)
        }
        fail("Timed out waiting for: ${label()}")
    }

    private fun pauseBrief(ms: Long) {
        ConditionVariable().block(ms)
    }

    private val JsonPrimitive.booleanOrNull: Boolean?
        get() = when (contentOrNull?.lowercase()) {
            "true" -> true
            "false" -> false
            else -> null
        }

    private val JsonPrimitive.intOrNull: Int?
        get() = contentOrNull?.toIntOrNull()

    private class LocalLoopbackObserver : AutoCloseable {
        data class RecordedRequest(val method: String, val path: String)

        private val server = ServerSocket(0, 64, InetAddress.getByName("127.0.0.1"))
        private val closed = AtomicBoolean(false)
        val port: Int get() = server.localPort
        val connections = AtomicInteger(0)
        private val recorded = CopyOnWriteArrayList<RecordedRequest>()
        private val acceptThread: Thread

        init {
            acceptThread = thread(start = true, name = "html-sandbox-observer") {
                while (!closed.get()) {
                    val sock = try {
                        server.accept()
                    } catch (_: Throwable) {
                        break
                    }
                    connections.incrementAndGet()
                    val _ = thread(start = true) { handle(sock) }
                }
            }
        }

        fun paths(): List<String> = recorded.map { it.path }

        private fun handle(sock: Socket) {
            sock.use { s ->
                s.soTimeout = 2000
                val input = BufferedInputStream(s.getInputStream())
                val raw = ByteArrayOutputStream()
                val buf = ByteArray(1024)
                while (raw.size() < 8192) {
                    val n = try { input.read(buf) } catch (_: Throwable) { -1 }
                    if (n <= 0) break
                    raw.write(buf, 0, n)
                    val text = raw.toString(Charsets.ISO_8859_1.name())
                    if (text.indexOf("\r\n\r\n") >= 0) break
                }
                val headText = raw.toString(Charsets.ISO_8859_1.name())
                val lines = headText.split("\r\n")
                val parts = lines.firstOrNull()?.split(" ") ?: return
                if (parts.size < 2) return
                val method = parts[0]
                val path = parts[1].substringBefore('?')
                recorded += RecordedRequest(method, path)

                val wsKey = lines.firstOrNull { it.startsWith("Sec-WebSocket-Key:", ignoreCase = true) }
                    ?.substringAfter(':')?.trim()
                if (wsKey != null) {
                    val accept = android.util.Base64.encodeToString(
                        MessageDigest.getInstance("SHA-1").digest((wsKey + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").toByteArray()),
                        android.util.Base64.NO_WRAP,
                    )
                    val handshake = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: $accept\r\n\r\n"
                    s.getOutputStream().write(handshake.toByteArray())
                    s.getOutputStream().flush()
                    return
                }

                val response = buildResponse(path)
                s.getOutputStream().write(response)
                s.getOutputStream().flush()
            }
        }

        private fun buildResponse(path: String): ByteArray {
            var status = "200 OK"
            var mime = "text/plain"
            var extra = ""
            var body = "ok"
            when (path) {
                "/redirect/start" -> {
                    status = "302 Found"
                    mime = "text/html"
                    extra = "Location: /redirect/final\r\n"
                    body = ""
                }
                "/redirect/final" -> {
                    mime = "text/html"
                    body = "<!doctype html><html><body><p id='marker'>redirected</p></body></html>"
                }
                "/storage" -> {
                    mime = "text/html"
                    body = "<!doctype html><html><body><p id='marker'>storage</p></body></html>"
                }
                "/style.css" -> {
                    mime = "text/css"
                    body = "@import url('/import.css'); @font-face{font-family:probe;src:url('/font.woff2')} p{font-family:probe}"
                }
                "/import.css" -> {
                    mime = "text/css"
                    body = "p{color:#111}"
                }
                "/font.woff2" -> {
                    mime = "font/woff2"
                    body = "woff"
                }
                "/script.js" -> {
                    mime = "application/javascript"
                    body = "window.externalScriptRan = true;"
                }
                "/frame.html", "/object.html", "/embed.html" -> {
                    mime = "text/html"
                    body = "<p>subframe</p>"
                }
                "/vector.svg", "/poster.svg", "/img.png", "/srcset.png" -> {
                    mime = "image/svg+xml"
                    body = "<svg xmlns='http://www.w3.org/2000/svg' width='16' height='16'><rect width='16' height='16'/></svg>"
                }
                "/video.mp4", "/audio.wav" -> {
                    status = "404 Not Found"
                    mime = if (path.endsWith(".mp4")) "video/mp4" else "audio/wav"
                    body = ""
                }
                else -> {
                    mime = "text/html"
                    body = "<!doctype html><html><body><p id='marker'>ok</p></body></html>"
                }
            }
            val bodyBytes = body.toByteArray(Charsets.UTF_8)
            val header = "HTTP/1.1 $status\r\nContent-Type: $mime\r\nContent-Length: ${bodyBytes.size}\r\n" +
                "Access-Control-Allow-Origin: *\r\nCache-Control: no-store\r\nConnection: close\r\n$extra\r\n"
            return header.toByteArray(Charsets.UTF_8) + bodyBytes
        }

        override fun close() {
            closed.set(true)
            val _ = runCatching { server.close() }
            val _ = runCatching { acceptThread.join(1000) }
        }
    }
}
