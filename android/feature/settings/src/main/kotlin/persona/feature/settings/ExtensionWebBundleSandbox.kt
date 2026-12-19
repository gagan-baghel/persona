package persona.feature.settings

import android.annotation.SuppressLint
import android.content.Context
import android.os.Message
import android.os.SystemClock
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.webkit.*
import android.widget.FrameLayout
import androidx.webkit.WebMessageCompat
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.ByteArrayInputStream
import java.util.Base64
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.abs

fun extensionWebBundleSupported(): Boolean = runCatching {
    WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)
}.getOrDefault(false)

internal class WebBundleRequests(encoded: String, private val assets: Set<String>) {
    private val initial = AtomicReference<String?>(encoded)

    fun allowed(url: String, mainFrame: Boolean): Boolean {
        if (!mainFrame) return url in assets
        val expected = initial.get() ?: return false
        return url.startsWith("data:text/html;base64,") && url.substringAfter(',') == expected && initial.compareAndSet(expected, null)
    }
}

internal class WebBundleSandbox(context: Context) : FrameLayout(context) {
    private var guest: WebView? = null
    private var session: WebBundleBridge? = null

    @SuppressLint("SetJavaScriptEnabled", "ClickableViewAccessibility")
    @Suppress("DEPRECATION")
    fun open(document: ExtensionWebBundleDocument, bridge: WebBundleBridge, failed: () -> Unit) {
        check(guest == null)
        val view = WebView(context)
        guest = view
        session = bridge
        if (WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE)) {
            WebViewCompat.setProfile(view, "persona-extension-offline")
            val cookies = WebViewCompat.getProfile(view).cookieManager
            check(cookies !== CookieManager.getInstance())
            cookies.setAcceptCookie(false)
            cookies.setAcceptThirdPartyCookies(view, false)
        } else CookieManager.getInstance().setAcceptThirdPartyCookies(view, false)
        view.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = false
            databaseEnabled = false
            allowFileAccess = false
            allowContentAccess = false
            allowFileAccessFromFileURLs = false
            allowUniversalAccessFromFileURLs = false
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            blockNetworkLoads = true
            blockNetworkImage = true
            cacheMode = WebSettings.LOAD_NO_CACHE
            setGeolocationEnabled(false)
            setSupportMultipleWindows(true)
            javaScriptCanOpenWindowsAutomatically = false
            mediaPlaybackRequiresUserGesture = true
        }
        view.isSaveEnabled = false
        view.importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS
        view.isLongClickable = false
        view.setOnLongClickListener { true }
        view.setDownloadListener { _, _, _, _, _ -> }
        view.webChromeClient = DenyChrome
        val encoded = Base64.getEncoder().encodeToString(document.html.encodeToByteArray())
        val requests = WebBundleRequests(encoded, document.assets)
        view.webViewClient = object : WebViewClient() {
            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? {
                if (requests.allowed(request.url.toString(), request.isForMainFrame)) return null
                return WebResourceResponse("text/plain", "utf-8", 403, "Blocked", emptyMap(), ByteArrayInputStream(byteArrayOf()))
            }
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true
            @Deprecated("Legacy WebView callback")
            override fun shouldOverrideUrlLoading(view: WebView, url: String) = true
            override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                if (view === guest) {
                    release(rendererGone = true)
                    failed()
                }
                return true
            }
        }
        val slop = ViewConfiguration.get(context).scaledTouchSlop
        var downX = 0f
        var downY = 0f
        var tapping = false
        view.setOnTouchListener { _, event ->
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downX = event.x
                    downY = event.y
                    tapping = true
                    bridge.gesture.record(null)
                }
                MotionEvent.ACTION_MOVE -> if (abs(event.x - downX) > slop || abs(event.y - downY) > slop) tapping = false
                MotionEvent.ACTION_UP -> if (tapping && event.eventTime - event.downTime < ViewConfiguration.getLongPressTimeout()) {
                    bridge.gesture.record(event.eventTime)
                }
                else -> tapping = false
            }
            false
        }
        view.setOnKeyListener { _, key, event ->
            if (event.action == KeyEvent.ACTION_UP && key in setOf(KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_SPACE, KeyEvent.KEYCODE_DPAD_CENTER)) {
                bridge.gesture.record(event.eventTime)
            }
            false
        }
        if (WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) {
            WebViewCompat.addWebMessageListener(view, Transport, setOf("*")) { sender, message, origin, mainFrame, reply ->
                if (sender !== guest || !mainFrame || origin.toString() != "null" || message.type != WebMessageCompat.TYPE_STRING) return@addWebMessageListener
                bridge.receive(message.data ?: return@addWebMessageListener, mainFrame, SystemClock.uptimeMillis()) { data ->
                    if (guest === sender) reply.postMessage(data)
                }
            }
        } else error("Web message listener unavailable")
        addView(view, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        view.loadData(encoded, "text/html", "base64")
    }

    fun release(rendererGone: Boolean = false) {
        session?.stop()
        session = null
        val view = guest ?: return
        guest = null
        removeView(view)
        if (!rendererGone) {
            if (WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) WebViewCompat.removeWebMessageListener(view, Transport)
            view.stopLoading()
        }
        view.destroy()
    }

    private object DenyChrome : WebChromeClient() {
        override fun onCreateWindow(view: WebView?, dialog: Boolean, gesture: Boolean, result: Message?) = false
        override fun onPermissionRequest(request: PermissionRequest) = request.deny()
        override fun onGeolocationPermissionsShowPrompt(origin: String, callback: GeolocationPermissions.Callback) = callback.invoke(origin, false, false)
        override fun onJsAlert(view: WebView?, url: String?, message: String?, result: JsResult?) = deny(result)
        override fun onJsConfirm(view: WebView?, url: String?, message: String?, result: JsResult?) = deny(result)
        override fun onJsPrompt(view: WebView?, url: String?, message: String?, defaultValue: String?, result: JsPromptResult?) = deny(result)
        override fun onJsBeforeUnload(view: WebView?, url: String?, message: String?, result: JsResult?) = deny(result)
        private fun deny(result: JsResult?): Boolean { result?.cancel(); return true }
    }

    private companion object { const val Transport = "personaBundleTransport" }
}
