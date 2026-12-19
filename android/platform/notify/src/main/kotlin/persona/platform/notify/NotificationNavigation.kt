package persona.platform.notify

import android.net.Uri
import persona.core.navigation.TerminalRoute
import java.net.URLEncoder

/** Carries the terminal target and session identifiers for the shell VIEW intent integration. */
internal fun terminalLink(route: TerminalRoute): String {
    fun encode(value: String) = URLEncoder.encode(value, "UTF-8").replace("+", "%20")
    return "persona://open?target=terminal&machine=${encode(route.machineId)}&session=${encode(route.sessionId)}"
}

/**
 * Converts a hub-validated push app path (e.g. `/reviews/2026-W49`, #19485) into a `persona://open?route=<path>` URI.
 * Rejects non-app paths, traversal segments, and unsafe characters (matching server `PushLinkOK` and iOS `PushLink`).
 */
internal fun appLinkUri(path: String): Uri? {
    if (!isSafeAppPath(path)) return null
    return Uri.Builder().scheme("persona").authority("open").appendQueryParameter("route", path).build()
}

internal fun isSafeAppPath(path: String): Boolean {
    val bytes = path.toByteArray(Charsets.UTF_8)
    if (bytes.size < 2 || bytes.size > 200) return false
    if (!path.startsWith("/") || path.startsWith("//")) return false
    if ("/../" in path || path.endsWith("/..")) return false
    return path.all { c ->
        c in 'a'..'z' || c in 'A'..'Z' || c in '0'..'9' || c in "/-_.~"
    }
}
