package persona.feature.inbox

import android.content.Context
import android.content.Intent
import android.webkit.WebResourceRequest
import android.webkit.WebView
import androidx.core.net.toUri
import persona.core.inbox.WebLinkKind
import persona.core.inbox.larkWebUrl
import persona.core.inbox.webIntentAllowed
import persona.core.inbox.webLinkKind

/** What an in-app web page does with a link once [handOffWebNavigation] has looked at it. */
sealed interface WebHandoff {
    /** The page loads the link itself: an ordinary page, or an AppLink no app took. */
    data object Load : WebHandoff
    /** Another app took the link. */
    data object Started : WebHandoff
    /** No app took it: the page loads [url] instead (an `intent:` link's `browser_fallback_url`). */
    data class Fallback(val url: String) : WebHandoff
    /** Nothing opens and the page stays where it is: a refused link, or another app's link no app takes. */
    data object Stay : WebHandoff
}

/**
 * The intent another app's link may start, or null to drop it. `intent:` URIs ([Intent.parseUri]) lose their component,
 * selector, clip data and every URI-grant flag (a page could otherwise make this app grant another app its files, or
 * start one of its own screens that are not exported); an intent whose data is this app's own link, another intent, a
 * script, a local file or a provider, or that targets this app's package, is dropped. What starts carries
 * [Intent.CATEGORY_BROWSABLE], so only activities that accept links from a browser take it.
 */
fun webAppIntent(url: String, ownPackage: String): Intent? {
    val link = url.trim()
    if (webLinkKind(link) != WebLinkKind.App) return null
    val intent = runCatching {
        if (link.substringBefore(':').equals("intent", ignoreCase = true)) Intent.parseUri(link, Intent.URI_INTENT_SCHEME)
        else Intent(Intent.ACTION_VIEW, link.toUri())
    }.getOrNull() ?: return null
    intent.component = null
    intent.selector = null
    intent.clipData = null
    intent.flags = intent.flags and GRANT_FLAGS.inv()
    if (!webIntentAllowed(intent.data?.scheme, intent.`package`, ownPackage)) return null
    return intent.addCategory(Intent.CATEGORY_BROWSABLE).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
}

/** An `intent:` link's `browser_fallback_url` while it is an http(s) page; null for anything else. */
fun webBrowserFallback(url: String): String? {
    val link = url.trim()
    if (!link.substringBefore(':').equals("intent", ignoreCase = true)) return null
    val fallback = runCatching { Intent.parseUri(link, Intent.URI_INTENT_SCHEME).getStringExtra("browser_fallback_url") }.getOrNull()
    return fallback?.let(::larkWebUrl)
}

/**
 * Where [url] goes from an in-app web page: an http(s) page loads there; a Feishu AppLink opens in the installed Feishu /
 * Lark app ([launchLarkApp]), else loads as before; another app's link ([webAppIntent]) goes to the system, else to its
 * `browser_fallback_url`, else nowhere; a refused link goes nowhere. [start] starts an activity, [installed] tells which
 * Feishu / Lark apps are on the phone.
 */
fun handOffWebNavigation(url: String, ownPackage: String, installed: (String) -> Boolean, start: (Intent) -> Unit): WebHandoff =
    when (webLinkKind(url)) {
        WebLinkKind.Page -> WebHandoff.Load
        WebLinkKind.Refused -> WebHandoff.Stay
        WebLinkKind.LarkAppLink -> if (launchLarkApp(url, installed, start)) WebHandoff.Started else WebHandoff.Load
        WebLinkKind.App -> {
            val intent = webAppIntent(url, ownPackage)
            if (intent != null && runCatching { start(intent) }.isSuccess) WebHandoff.Started
            else webBrowserFallback(url)?.let(WebHandoff::Fallback) ?: WebHandoff.Stay
        }
    }

fun handOffWebNavigation(context: Context, url: String): WebHandoff =
    handOffWebNavigation(url, context.packageName, context.packageManager::hasLarkApp) { context.startActivity(it) }

/**
 * For `shouldOverrideUrlLoading` in the app's web pages ("return handOff(request) != WebHandoff.Load"): [handOffWebNavigation]
 * for [request], loading a fallback page here. Only something the user did on a page they see ([appsAllowed], and a tap or a
 * redirect it started) may start another app; otherwise such a link goes nowhere and an AppLink loads as a page.
 */
fun WebView.handOff(request: WebResourceRequest, appsAllowed: Boolean = true): WebHandoff {
    val url = request.url.toString()
    val kind = webLinkKind(url)
    if (kind == WebLinkKind.Page) return WebHandoff.Load
    if (!appsAllowed || !(request.hasGesture() || request.isRedirect)) {
        return if (kind == WebLinkKind.LarkAppLink) WebHandoff.Load else WebHandoff.Stay
    }
    val handoff = handOffWebNavigation(context, url)
    if (handoff is WebHandoff.Fallback) loadUrl(handoff.url)
    return handoff
}

private const val GRANT_FLAGS = Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION or
    Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION or Intent.FLAG_GRANT_PREFIX_URI_PERMISSION
