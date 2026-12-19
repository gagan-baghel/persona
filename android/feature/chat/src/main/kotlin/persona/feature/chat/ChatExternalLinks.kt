package persona.feature.chat

import android.content.Context
import android.content.Intent
import persona.feature.inbox.webAppIntent

/**
 * The intent a link for another app may start, or null to drop it: the same rules as a link from a web page
 * ([webAppIntent]: `intent:` URIs lose their component, selector, clip data and every URI-grant flag; this app's own
 * links, other intents, local files, providers and this app's own package are refused).
 */
internal fun externalIntent(url: String, ownPackage: String): Intent? =
    if (ChatLinks.kind(url.trim()) != ChatLinkKind.External) null else webAppIntent(url, ownPackage)

/** Starts the app for [url] once the user said so; false when it was refused or no app takes it. */
internal fun openExternal(context: Context, url: String): Boolean {
    val intent = externalIntent(url, context.packageName) ?: return false
    return runCatching { context.startActivity(intent) }.isSuccess
}
