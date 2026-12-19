package persona.feature.settings

import android.annotation.SuppressLint
import android.os.Message
import android.util.Base64
import android.webkit.CookieManager
import android.webkit.GeolocationPermissions
import android.webkit.JsPromptResult
import android.webkit.JsResult
import android.webkit.PermissionRequest
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import persona.core.contracts.ClientLanguage
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ExtensionViewItem
import persona.core.designsystem.EditorialV35
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JDialog
import persona.core.designsystem.JFullScreen
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.LocalAssistantVisualSettings
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rowPadding
import persona.core.domain.views.AssistantCard
import persona.core.domain.views.AssistantCards
import persona.core.domain.views.AssistantOpen
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.ceil

// An assistant's `html` component (docs/assistant/assistant-views.md "Free-form HTML" "Security boundaries each platform must verify").
//
// Android HTML sandbox security acceptance runs against a real WebView and loopback observer in
// `AssistantHtmlSecurityInstrumentedTest` (network, redirects, forms, popups, dialogs, cookies/storage isolation,
// bridge origin/frame/cap checks, render-process-gone recovery, and offscreen teardown). The sandbox below is never
// claimed as a hard CPU or memory limit (a loop in the page holds the app's shared renderer until destroyed).

/** What a card gives its HTML pages: their bridge's two calls, each after the user confirmed it in the app. */
internal class HtmlBridgeHost(
    /** Null: the card cannot answer now (answered, not registered, read-only); a page's reply is refused. */
    val reply: (suspend (componentKey: String, text: String) -> Unit)?,
    val open: suspend (componentKey: String, url: String) -> Unit,
)

internal object AssistantHtmlSandbox {
    /** Whether Android's HTML sandbox passed real-WebView security acceptance (`AssistantHtmlSecurityInstrumentedTest`). */
    const val Accepted = true

    /** At most this many pages run at once; the others wait for "Run". */
    const val MostRunning = 2

    /** Inline adaptive height bounds (RFC Section 3.5). */
    const val MinHeightDp = 44
    const val MaxHeightDp = 640

    /** Hard ceiling on reported content height to prevent malicious layout inflation. */
    const val ContentMost = 100_000

    /**
     * The policy put before anything of the page's: inline script and style only, pictures and fonts from data: only,
     * no connection, frame, worker, object, form target or base. A policy the page adds can only narrow it.
     */
    const val Policy = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; font-src data:; " +
        "media-src 'none'; connect-src 'none'; frame-src 'none'; child-src 'none'; worker-src 'none'; object-src 'none'; " +
        "manifest-src 'none'; form-action 'none'; base-uri 'none'"

    /** The listener's object; the page sees only the frozen `persona` bridge around it. */
    const val BridgeObject = "personaBridge"

    private const val Bridge = "(function(){var b=window.$BridgeObject;if(!b)return;" +
        "function s(m){try{b.postMessage(JSON.stringify(m))}catch(e){}}" +
        "var host=Object.freeze({bridgeVersion:'1.1',displayModes:Object.freeze(['inline','fullscreen']),tier:'tier1',mcpAppsReady:true});" +
        "function reportHeight(h){var n=Number(h);if(isFinite(n)&&n>0&&n<=$ContentMost){s({kind:'resize',height:Math.ceil(n)})}}" +
        "Object.defineProperty(window,'persona',{value:Object.freeze({" +
        "reply:function(t){s({kind:'reply',text:String(t)})}," +
        "open:function(u){s({kind:'open',url:String(u)})}," +
        "resize:function(h){reportHeight(h)}," +
        "host:host})," +
        "writable:false,configurable:false,enumerable:false});" +
        "var origPost=window.postMessage?window.postMessage.bind(window):null;" +
        "window.__personaReceiveRpc=function(msg){try{window.dispatchEvent(new MessageEvent('message',{data:msg}))}catch(e){}};" +
        "try{var forwardRpc=function(m){if(m&&typeof m==='object'&&m.jsonrpc==='2.0'){s({kind:'mcp_rpc',payload:m});return true}return false};" +
        "if(window.parent&&window.parent===window&&origPost){window.postMessage=function(m,t){if(!forwardRpc(m)){origPost(m,t)}}}}catch(e){}" +
        "var raf=0,lastH=0;" +
        "function measure(){raf=0;var el=document.body||document.documentElement;if(!el)return;" +
        "var h=Math.max(el.scrollHeight||0,Math.ceil(el.getBoundingClientRect().height||0));" +
        "if(h>0&&h!==lastH){lastH=h;reportHeight(h)}}" +
        "function schedule(){if(!raf){raf=(window.requestAnimationFrame||function(cb){return setTimeout(cb,16)})(measure)}}" +
        "if(typeof ResizeObserver==='function'){var ro=new ResizeObserver(schedule);" +
        "var bindRo=function(){if(document.body){ro.observe(document.body);schedule()}else{document.addEventListener('DOMContentLoaded',function(){if(document.body){ro.observe(document.body);schedule()}},{once:true})}};" +
        "bindRo()}else{window.addEventListener('load',schedule,{once:true})}" +
        "})();"

    /** Clamp a measured height from ResizeObserver / ui/size-changed into `[MinHeightDp, MaxHeightDp]`. */
    fun clampMeasuredHeight(raw: Double?): Int? {
        if (raw == null || !raw.isFinite() || raw <= 0.0 || raw > ContentMost.toDouble()) return null
        return ceil(raw).toInt().coerceIn(MinHeightDp, MaxHeightDp)
    }

    /**
     * The page as loaded: CSP policy first, optional `--p-*` semantic theme tokens, optional frozen bridge +
     * ResizeObserver + SEP-1865 shim + morphdom runtime, then the assistant's HTML.
     */
    fun document(
        html: String,
        bridge: Boolean,
        theme: HtmlThemeTokens? = null,
        enableMorphDom: Boolean = false,
    ): String = buildString {
        append("<!doctype html><html><head><meta charset=\"utf-8\">")
        append("<meta http-equiv=\"Content-Security-Policy\" content=\"").append(Policy).append("\">")
        append("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
        if (theme != null) append(theme.toCssStyleBlock())
        if (bridge) append("<script>").append(Bridge).append("</script>")
        if (enableMorphDom) append("<script>").append(StreamingHtmlThrottler.MorphDomRuntimeJs).append("</script>")
        append("</head><body>").append(html).append("</body></html>")
    }

    /** Whether a page may run here: accepted, and this WebView can take bridge messages with their frame. */
    fun runnable(): Boolean = Accepted && runCatching { WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER) }.getOrDefault(false)

    /**
     * A WebView that keeps nothing, reaches nothing and goes nowhere: no file or content access, no storage, every
     * request answered empty here (the policy stops the ones that never ask, WebSocket), every navigation refused,
     * no windows, dialogs or permissions. Cookies are refused for this view only (never the app's cookie store).
     */
    @SuppressLint("SetJavaScriptEnabled")
    fun configure(view: WebView, blocked: () -> Unit, gone: () -> Unit, onFinished: (WebView) -> Unit = {}) {
        val isolatedProfile = if (runCatching { WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE) }.getOrDefault(false)) {
            runCatching {
                WebViewCompat.setProfile(view, "persona-assistant-html")
                WebViewCompat.getProfile(view).takeIf { it.name == "persona-assistant-html" }
            }.getOrNull()
        } else {
            null
        }
        view.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = false
            @Suppress("DEPRECATION") databaseEnabled = false
            allowFileAccess = false
            allowContentAccess = false
            @Suppress("DEPRECATION") allowFileAccessFromFileURLs = false
            @Suppress("DEPRECATION") allowUniversalAccessFromFileURLs = false
            blockNetworkLoads = true
            blockNetworkImage = true
            loadsImagesAutomatically = true
            cacheMode = WebSettings.LOAD_NO_CACHE
            setSupportMultipleWindows(false)
            javaScriptCanOpenWindowsAutomatically = false
            mediaPlaybackRequiresUserGesture = true
            setGeolocationEnabled(false)
            setSupportZoom(false)
        }
        val cookies = isolatedProfile?.let { runCatching { it.cookieManager }.getOrNull() } ?: CookieManager.getInstance()
        cookies.setAcceptThirdPartyCookies(view, false)
        if (isolatedProfile != null && cookies !== CookieManager.getInstance()) {
            cookies.setAcceptCookie(false)
        }
        view.isLongClickable = false
        view.webViewClient = SandboxClient(blocked, gone, onFinished)
        view.webChromeClient = SandboxChrome
    }

    /** The page's HTML as one data: document (an opaque origin: no cookies, no storage of the app's). */
    fun load(
        view: WebView,
        html: String,
        bridge: Boolean,
        theme: HtmlThemeTokens? = null,
        enableMorphDom: Boolean = false,
    ) {
        val encoded = Base64.encodeToString(
            document(html, bridge, theme, enableMorphDom).toByteArray(Charsets.UTF_8),
            Base64.NO_PADDING or Base64.NO_WRAP,
        )
        val _ = runCatching { (view.webViewClient as? SandboxClient)?.allowDocument(encoded) }
        view.loadData(encoded, "text/html; charset=utf-8", "base64")
    }

    /** Sync updated `--p-*` theme tokens and SEP-1865 host context into an already running WebView without reloading. */
    fun syncTheme(view: WebView, theme: HtmlThemeTokens, context: Sep1865HostContext? = null) {
        val _ = runCatching { view.evaluateJavascript(theme.toUpdateScript(), null) }
        if (context != null) {
            val _ = runCatching {
                view.evaluateJavascript(Sep1865BridgeAdapter.deliveryScript(Sep1865BridgeAdapter.hostContextChangedNotification(context)), null)
            }
        }
    }

    internal class SandboxClient(
        private val blocked: () -> Unit,
        private val gone: () -> Unit,
        private val onFinished: (WebView) -> Unit = {},
    ) : WebViewClient() {
        private val pendingDocumentBase64 = AtomicReference<String?>(null)

        override fun onPageFinished(view: WebView?, url: String?) {
            if (view != null && url?.startsWith("data:text/html", ignoreCase = true) == true) {
                onFinished(view)
            }
        }

        internal fun allowDocument(base64: String) {
            pendingDocumentBase64.set(base64)
        }

        override fun shouldInterceptRequest(view: WebView?, request: WebResourceRequest?): WebResourceResponse? {
            if (request != null) {
                val rawUrl = request.url?.toString().orEmpty()
                val scheme = request.url?.scheme?.lowercase()
                if (scheme == "data") {
                    if (request.isForMainFrame) {
                        val expected = pendingDocumentBase64.get()
                        if (!expected.isNullOrEmpty() &&
                            rawUrl.startsWith("data:text/html", ignoreCase = true) &&
                            rawUrl.substringAfter(";base64,", "") == expected &&
                            pendingDocumentBase64.compareAndSet(expected, null)
                        ) {
                            return null
                        }
                    } else if (isAllowedDataSubresource(rawUrl)) {
                        return null
                    }
                }
            }
            blocked()
            return WebResourceResponse("text/plain", "utf-8", 403, "Blocked", emptyMap(), java.io.ByteArrayInputStream(ByteArray(0)))
        }

        private fun isAllowedDataSubresource(rawUrl: String): Boolean {
            val lower = rawUrl.lowercase()
            return lower.startsWith("data:image/") ||
                lower.startsWith("data:font/") ||
                lower.startsWith("data:application/font-") ||
                lower.startsWith("data:application/x-font-")
        }

        override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean { blocked(); return true }

        @Deprecated("Deprecated in Java")
        override fun shouldOverrideUrlLoading(view: WebView?, url: String?): Boolean { blocked(); return true }

        /** The renderer died (or was killed for memory): this page stops; the app goes on. */
        override fun onRenderProcessGone(view: WebView?, detail: RenderProcessGoneDetail?): Boolean { gone(); return true }
    }

    internal object SandboxChrome : WebChromeClient() {
        override fun onCreateWindow(view: WebView?, isDialog: Boolean, isUserGesture: Boolean, resultMsg: Message?) = false
        override fun onJsAlert(view: WebView?, url: String?, message: String?, result: JsResult?): Boolean { result?.cancel(); return true }
        override fun onJsConfirm(view: WebView?, url: String?, message: String?, result: JsResult?): Boolean { result?.cancel(); return true }
        override fun onJsPrompt(view: WebView?, url: String?, message: String?, defaultValue: String?, result: JsPromptResult?): Boolean {
            result?.cancel(); return true
        }
        override fun onJsBeforeUnload(view: WebView?, url: String?, message: String?, result: JsResult?): Boolean { result?.cancel(); return true }
        override fun onPermissionRequest(request: PermissionRequest?) { request?.deny() }
        override fun onGeolocationPermissionsShowPrompt(origin: String?, callback: GeolocationPermissions.Callback?) {
            callback?.invoke(origin, false, false)
        }
    }

    internal val running = AtomicInteger(0)
}

/** A request a page made through its bridge, once read and checked. */
internal sealed interface HtmlBridgeRequest {
    data class Reply(val text: String) : HtmlBridgeRequest
    data class Open(val url: String) : HtmlBridgeRequest
}

/**
 * Which bridge messages a page's instance takes: only from its main frame, only from the instance on screen now (a
 * page reloaded or replaced never speaks for the new one), one at a time while a confirm is open, and none after the
 * user turned down [MostDeclines] of them (a page asking again and again is not shown again).
 */
internal class HtmlBridgePolicy {
    companion object { const val MostDeclines = 2 }

    var declines = 0
        private set
    var asking = false
        private set
    val stopped: Boolean get() = declines >= MostDeclines

    fun read(message: String?, mainFrame: Boolean, instance: Int, current: Int): HtmlBridgeRequest? {
        if (!mainFrame || instance != current || asking || stopped || message == null || message.length > 16_384) return null
        val o = runCatching { JsonCodec.parseToJsonElement(message) }.getOrNull() as? JsonObject ?: return null
        fun string(name: String) = (o[name] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
        val request = when (string("kind")) {
            "reply" -> string("text")?.takeIf { it.isNotBlank() && it.codePointCount(0, it.length) <= AssistantCards.ReplyMost }?.let { HtmlBridgeRequest.Reply(it) }
            "open" -> string("url")?.takeIf { it.length <= AssistantOpen.HtmlMaxUrlLength && AssistantOpen.target(it) != null }?.let { HtmlBridgeRequest.Open(it) }
            else -> null
        } ?: return null
        asking = true
        return request
    }

    /** Accept a pre-validated SEP-1865 action request under the exact same single-confirm and decline-cap rules. */
    fun accept(request: HtmlBridgeRequest, mainFrame: Boolean, instance: Int, current: Int): HtmlBridgeRequest? {
        if (!mainFrame || instance != current || asking || stopped) return null
        asking = true
        return request
    }

    /** Parse a ResizeObserver height message without mutating confirm/decline state. */
    fun readResize(message: String?, mainFrame: Boolean, instance: Int, current: Int): Int? {
        if (!mainFrame || instance != current || message == null || message.length > 2_048) return null
        val o = runCatching { JsonCodec.parseToJsonElement(message) }.getOrNull() as? JsonObject ?: return null
        val kind = (o["kind"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
        if (kind != "resize") return null
        val height = (o["height"] as? JsonPrimitive)?.takeIf { !it.isString }?.doubleOrNull
        return AssistantHtmlSandbox.clampMeasuredHeight(height)
    }

    fun answered(confirmed: Boolean) {
        asking = false
        if (!confirmed) declines++
    }
}

private data class PendingHtmlConfirm(val request: HtmlBridgeRequest, val rpcId: JsonElement? = null)

/**
 * An `html` item of a card: its fallback until the sandbox is accepted; then the page in its own WebView, run while on
 * screen (at most [AssistantHtmlSandbox.MostRunning] at once), destroyed when it leaves, with adaptive ResizeObserver
 * height `[44..640]`, `--p-*` theme token injection, fullscreen modal expansion, and SEP-1865 JSON-RPC 2.0 support.
 */
@Composable
internal fun AssistantHtmlItem(item: ExtensionViewItem, card: AssistantCard, modifier: Modifier, bridge: HtmlBridgeHost?) {
    val palette = PersonaTheme.palette
    val v35 = EditorialV35.of(palette.dark)
    val type = PersonaTheme.type
    val visualSettings = LocalAssistantVisualSettings.current
    val title = item.title?.takeIf { it.isNotBlank() } ?: stringResource(R.string.settings_card_html_title)
    val initialHeight = (item.height ?: 320).coerceIn(AssistantHtmlSandbox.MinHeightDp, AssistantHtmlSandbox.MaxHeightDp)
    val defaultFullscreen = card.displayMode == "fullscreen"
    var fullScreen by remember(item) { mutableStateOf(false) }

    if (visualSettings.intelligentUiV1 && AssistantHtmlSandbox.runnable()) {
        val v35CardShape = RoundedCornerShape(Tokens.Radius.Standard.bubble)
        Box(
            modifier
                .fillMaxWidth()
                .clip(v35CardShape)
                .background(v35.card),
        ) {
            HtmlPage(
                item = item,
                initialHeight = initialHeight,
                bridge = bridge.takeIf { !item.key.isNullOrBlank() },
                seamless = true,
                suspended = fullScreen,
                onExpand = { fullScreen = true },
                showExpandHint = defaultFullscreen,
            )
        }
    } else {
        JGroupItem(GroupPosition.Single, modifier) {
            Column(
                Modifier.fillMaxWidth().padding(horizontal = rowPadding, vertical = Tokens.Space.m),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    JIcon(PersonaIcons.agents, null, size = Tokens.Space.l, tint = palette.ink3)
                    Spacer(Modifier.width(Tokens.Space.xs))
                    Text(title, Modifier.weight(1f), style = type.caption, color = palette.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (AssistantHtmlSandbox.runnable()) {
                        JIconButton(PersonaIcons.expandMessage, stringResource(R.string.settings_card_fullscreen), { fullScreen = true })
                    }
                }
                if (!AssistantHtmlSandbox.runnable()) {
                    Text(stringResource(R.string.settings_card_html_fallback), style = type.caption, color = palette.ink3)
                    Text(card.fallback, style = type.body, color = palette.ink)
                } else {
                    HtmlPage(
                        item = item,
                        initialHeight = initialHeight,
                        bridge = bridge.takeIf { !item.key.isNullOrBlank() },
                        seamless = false,
                        suspended = fullScreen,
                        onExpand = { fullScreen = true },
                        showExpandHint = false,
                    )
                }
            }
        }
    }

    if (fullScreen && AssistantHtmlSandbox.runnable()) {
        HtmlFullScreenModal(
            title = title,
            item = item,
            bridge = bridge.takeIf { !item.key.isNullOrBlank() },
            onDismiss = { fullScreen = false },
        )
    }
}

@Composable
private fun HtmlFullScreenModal(
    title: String,
    item: ExtensionViewItem,
    bridge: HtmlBridgeHost?,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    JFullScreen(onDismiss = onDismiss) {
        Column(Modifier.fillMaxSize().safeDrawingPadding()) {
            Row(
                Modifier.fillMaxWidth().padding(horizontal = rowPadding, vertical = Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(title, Modifier.weight(1f), style = type.headline, color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                JIconButton(PersonaIcons.close, stringResource(R.string.settings_card_close_fullscreen), onDismiss)
            }
            Box(Modifier.fillMaxWidth().weight(1f)) {
                HtmlPage(
                    item = item,
                    initialHeight = AssistantHtmlSandbox.MaxHeightDp,
                    bridge = bridge,
                    seamless = true,
                    fullScreen = true,
                    suspended = false,
                    onExpand = {},
                    onCollapse = onDismiss,
                    showExpandHint = false,
                )
            }
        }
    }
}

@SuppressLint("ClickableViewAccessibility")
@Composable
private fun HtmlPage(
    item: ExtensionViewItem,
    initialHeight: Int,
    bridge: HtmlBridgeHost?,
    seamless: Boolean,
    suspended: Boolean,
    onExpand: () -> Unit,
    onCollapse: () -> Unit = {},
    fullScreen: Boolean = false,
    showExpandHint: Boolean = false,
) {
    val hasBridge = bridge != null
    val scope = rememberCoroutineScope()
    val palette = PersonaTheme.palette
    val shapes = PersonaTheme.shapes
    val type = PersonaTheme.type
    val themeTokens = remember(palette, shapes) { HtmlThemeTokens.from(palette, shapes) }
    val currentTheme by rememberUpdatedState(themeTokens)
    val localeTag = remember { ClientLanguage.localeTag() }

    var run by remember(item) { mutableIntStateOf(0) }
    var stopped by remember(item) { mutableStateOf(false) }
    var slot by remember(item) { mutableStateOf(false) }
    var measuredHeight by remember(item, initialHeight) { mutableIntStateOf(initialHeight) }
    var asking by remember(item) { mutableStateOf<PendingHtmlConfirm?>(null) }
    var webViewRef by remember(item, run, hasBridge, fullScreen) { mutableStateOf<WebView?>(null) }
    val policy = remember(item, run, hasBridge, fullScreen) { HtmlBridgePolicy() }
    val displayModeName = if (fullScreen) "fullscreen" else "inline"

    DisposableEffect(item, run, stopped, suspended) {
        slot = !stopped && !suspended && AssistantHtmlSandbox.running.incrementAndGet() <= AssistantHtmlSandbox.MostRunning
        if (!slot && !stopped && !suspended) AssistantHtmlSandbox.running.decrementAndGet()
        onDispose { if (slot) { AssistantHtmlSandbox.running.decrementAndGet(); slot = false } }
    }

    BoxWithConstraints(Modifier.fillMaxWidth().then(if (fullScreen) Modifier.fillMaxSize() else Modifier)) {
        val widthDp = maxWidth.value.toInt().coerceAtLeast(1)
        val currentWidth by rememberUpdatedState(widthDp)

        LaunchedEffect(webViewRef, themeTokens, displayModeName, widthDp) {
            val view = webViewRef ?: return@LaunchedEffect
            val ctx = Sep1865HostContext(themeTokens, localeTag, displayModeName, widthDp)
            AssistantHtmlSandbox.syncTheme(view, themeTokens, ctx)
        }

        Column(Modifier.fillMaxWidth().then(if (fullScreen) Modifier.fillMaxSize() else Modifier)) {
            Box(Modifier.fillMaxWidth().then(if (fullScreen) Modifier.weight(1f) else Modifier)) {
                if (!stopped && slot) {
                    val instance = run
                    key(item, run, hasBridge, fullScreen) {
                        AndroidView(
                            factory = { context ->
                                WebView(context).also { view ->
                                    webViewRef = view
                                    AssistantHtmlSandbox.configure(
                                        view,
                                        blocked = {},
                                        gone = { asking = null; stopped = true },
                                        onFinished = { v ->
                                            val ctx = Sep1865HostContext(currentTheme, localeTag, displayModeName, currentWidth)
                                            AssistantHtmlSandbox.syncTheme(v, currentTheme, ctx)
                                        },
                                    )
                                    val componentKey = item.key
                                    if (bridge != null && componentKey != null) {
                                        WebViewCompat.addWebMessageListener(view, AssistantHtmlSandbox.BridgeObject, setOf("*")) { _, message, _, isMainFrame, _ ->
                                            val data = message.data
                                            val resized = policy.readResize(data, isMainFrame, instance, run)
                                            if (resized != null) {
                                                if (!fullScreen) measuredHeight = resized
                                                return@addWebMessageListener
                                            }
                                            val hostCtx = Sep1865HostContext(currentTheme, localeTag, displayModeName, currentWidth)
                                            val rpcEvent = Sep1865BridgeAdapter.handleInbound(data, isMainFrame, instance, run, policy, hostCtx)
                                            if (rpcEvent != null) {
                                                when (rpcEvent) {
                                                    is Sep1865HostEvent.ReplyJsonRpc -> {
                                                        val _ = runCatching { view.evaluateJavascript(Sep1865BridgeAdapter.deliveryScript(rpcEvent.payload), null) }
                                                    }
                                                    is Sep1865HostEvent.Resize -> {
                                                        if (!fullScreen) measuredHeight = rpcEvent.heightDp
                                                        rpcEvent.response?.let { resp ->
                                                            val _ = runCatching { view.evaluateJavascript(Sep1865BridgeAdapter.deliveryScript(resp), null) }
                                                        }
                                                    }
                                                    is Sep1865HostEvent.DisplayMode -> {
                                                        if (rpcEvent.fullscreen && !fullScreen) onExpand()
                                                        else if (!rpcEvent.fullscreen && fullScreen) onCollapse()
                                                        rpcEvent.response?.let { resp ->
                                                            val _ = runCatching { view.evaluateJavascript(Sep1865BridgeAdapter.deliveryScript(resp), null) }
                                                        }
                                                    }
                                                    is Sep1865HostEvent.ConfirmAction -> {
                                                        asking = PendingHtmlConfirm(rpcEvent.request, rpcEvent.rpcId)
                                                    }
                                                }
                                                return@addWebMessageListener
                                            }
                                            policy.read(data, isMainFrame, instance, run)?.let { asking = PendingHtmlConfirm(it) }
                                        }
                                    }
                                    AssistantHtmlSandbox.load(view, item.html.orEmpty(), hasBridge, currentTheme, enableMorphDom = true)
                                }
                            },
                            modifier = if (fullScreen) Modifier.fillMaxSize() else Modifier.fillMaxWidth().height(measuredHeight.dp),
                            onRelease = { view ->
                                if (webViewRef === view) webViewRef = null
                                val _ = runCatching { WebViewCompat.removeWebMessageListener(view, AssistantHtmlSandbox.BridgeObject) }
                                view.stopLoading()
                                view.loadUrl("about:blank")
                                view.destroy()
                            },
                        )
                    }
                } else if (!suspended) {
                    Text(
                        stringResource(if (stopped) R.string.settings_card_html_stopped else R.string.settings_card_html_too_many),
                        Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.m),
                        style = type.caption,
                        color = palette.ink3,
                    )
                }
            }

            if (seamless && !fullScreen) {
                SeamlessHtmlFooterControls(
                    stopped = stopped,
                    showExpandHint = showExpandHint,
                    onExpand = onExpand,
                    onStop = { asking = null; stopped = true },
                    onRetry = { asking = null; stopped = false; run++ },
                )
            }

            if (!seamless) {
                Row(
                    Modifier.padding(top = Tokens.Space.s),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    if (!stopped) JButton(stringResource(R.string.settings_card_html_stop), { asking = null; stopped = true }, kind = JButtonKind.Quiet, size = JButtonSize.Small, icon = PersonaIcons.interrupt)
                    JButton(stringResource(R.string.settings_card_html_retry), { asking = null; stopped = false; run++ }, kind = JButtonKind.Quiet, size = JButtonSize.Small, icon = PersonaIcons.retry)
                }
            }
        }
    }

    asking?.let { pending ->
        val key = item.key.orEmpty()
        fun done(confirmed: Boolean) {
            policy.answered(confirmed)
            asking = null
            pending.rpcId?.let { id ->
                val resp = if (confirmed) {
                    Sep1865BridgeAdapter.successResponse(id)
                } else {
                    Sep1865BridgeAdapter.errorResponse(id, Sep1865BridgeAdapter.ErrUserDeclined, "user declined")
                }
                val _ = runCatching { webViewRef?.evaluateJavascript(Sep1865BridgeAdapter.deliveryScript(resp), null) }
            }
        }
        when (val request = pending.request) {
            is HtmlBridgeRequest.Reply -> JDialog(
                { done(false) },
                title = stringResource(R.string.settings_card_html_reply_title),
                text = stringResource(R.string.settings_card_html_reply_text, request.text),
                confirm = if (bridge?.reply != null) {
                    stringResource(R.string.settings_card_html_send) to {
                        done(true)
                        scope.launch { bridge.reply.invoke(key, request.text) }
                    }
                } else null,
            )
            is HtmlBridgeRequest.Open -> JDialog(
                { done(false) },
                title = stringResource(R.string.settings_card_html_open_title),
                text = stringResource(R.string.settings_card_html_open_text, request.url),
                confirm = stringResource(R.string.settings_card_html_open) to {
                    done(true)
                    scope.launch { bridge?.open?.invoke(key, request.url) }
                },
            )
        }
    }
}

@Composable
private fun SeamlessHtmlFooterControls(
    stopped: Boolean,
    showExpandHint: Boolean,
    onExpand: () -> Unit,
    onStop: () -> Unit,
    onRetry: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val v35 = EditorialV35.of(PersonaTheme.palette.dark)
    val type = PersonaTheme.type
    Row(
        modifier
            .fillMaxWidth()
            .padding(start = Tokens.Radius.Standard.bubble, end = Tokens.Space.s, bottom = Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            stringResource(if (showExpandHint) R.string.settings_card_fullscreen else R.string.settings_card_visual_badge),
            Modifier.weight(1f),
            style = type.micro,
            color = v35.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        JIconButton(PersonaIcons.expandMessage, stringResource(R.string.settings_card_fullscreen), onExpand, tint = v35.ink3)
        if (!stopped) {
            JIconButton(PersonaIcons.interrupt, stringResource(R.string.settings_card_html_stop), onStop, tint = v35.ink3)
        }
        JIconButton(PersonaIcons.retry, stringResource(R.string.settings_card_html_retry), onRetry, tint = v35.ink3)
    }
}
