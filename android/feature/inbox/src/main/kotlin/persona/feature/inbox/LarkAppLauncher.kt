package persona.feature.inbox

import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import androidx.core.net.toUri
import persona.core.inbox.larkAppLinks

/**
 * The intents that open [url] in the Feishu / Lark app, in the order to try them: only apps [installed] says are on the
 * phone; empty for a link that is not Feishu's or with neither app installed (the caller then does what it did before).
 */
fun larkAppIntents(url: String, installed: (String) -> Boolean): List<Intent> {
    val known = mutableMapOf<String, Boolean>()
    return larkAppLinks(url).filter { known.getOrPut(it.packageName) { installed(it.packageName) } }.map { link ->
        Intent(Intent.ACTION_VIEW, link.uri.toUri()).setPackage(link.packageName)
            .addCategory(Intent.CATEGORY_BROWSABLE).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
}

/** Starts the first of [url]'s intents the app takes; false when none did (not Feishu's, no app, or each one refused). */
fun launchLarkApp(url: String, installed: (String) -> Boolean, start: (Intent) -> Unit): Boolean =
    larkAppIntents(url, installed).any { intent -> runCatching { start(intent) }.isSuccess }

/** Opens [url] in the Feishu / Lark app on this phone; false: the caller falls back to how it opened the link before. */
fun launchLarkApp(context: Context, url: String): Boolean =
    launchLarkApp(url, context.packageManager::hasLarkApp) { context.startActivity(it) }

/** Whether the Feishu / Lark app could open [url] here ("Open in Feishu" shows only then). */
fun canLaunchLarkApp(context: Context, url: String): Boolean = larkAppIntents(url, context.packageManager::hasLarkApp).isNotEmpty()

// Seen on Android 11+ through the <queries> in this module's manifest.
internal fun PackageManager.hasLarkApp(packageName: String): Boolean =
    runCatching { getPackageInfo(packageName, 0) }.isSuccess
