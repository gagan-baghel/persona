package persona.core.inbox

import persona.core.contracts.ProtocolCompatibility
import java.net.URI

/** What an in-app web page does with a link it navigates to (`WebViewClient.shouldOverrideUrlLoading`). */
enum class WebLinkKind {
    /** An ordinary http(s) page: the page loads it. */
    Page,
    /** A Feishu / Lark AppLink (`applink.feishu.cn`, `applink.larksuite.com`): the Feishu / Lark app, else the page loads it. */
    LarkAppLink,
    /** Another app's link (Feishu's sign-in `lark://`, `feishu://`, `intent://`, `mailto:`, …): handed to the system. */
    App,
    /** Never opened from a page: scripts, local files, providers, data, this app's own links, or nothing parseable. */
    Refused,
}

private val refusedSchemes = setOf("content", "file", "javascript", "data", "about", "blob", "vbscript")
private val larkAppLinkHosts = setOf("applink.feishu.cn", "applink.larksuite.com")

fun webLinkKind(url: String): WebLinkKind {
    val link = url.trim()
    val scheme = link.substringBefore(':', "").lowercase()
    return when {
        scheme == "http" || scheme == "https" -> {
            val page = larkWebUrl(link) ?: return WebLinkKind.Refused
            if (runCatching { URI(page).host.lowercase() }.getOrNull() in larkAppLinkHosts) WebLinkKind.LarkAppLink else WebLinkKind.Page
        }
        scheme.isEmpty() || scheme in refusedSchemes || scheme in ProtocolCompatibility.appSchemes ||
            !scheme.all { it.isLetterOrDigit() || it == '+' || it == '-' || it == '.' } -> WebLinkKind.Refused
        else -> WebLinkKind.App
    }
}

/**
 * Whether an intent a link asks for may start: its data is not a refused scheme, this app's own link or another intent,
 * and it does not name this app ([ownPackage]) as its target.
 */
fun webIntentAllowed(dataScheme: String?, targetPackage: String?, ownPackage: String): Boolean {
    val scheme = dataScheme?.lowercase()
    if (scheme != null && (scheme in ProtocolCompatibility.appSchemes || scheme == "intent" || scheme in refusedSchemes)) return false
    return targetPackage != ownPackage
}
