package persona.feature.assistant.artifacts

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import androidx.core.content.FileProvider
import persona.core.contracts.ArtifactStateExportResult
import persona.core.contracts.ArtifactsApiException
import persona.feature.chat.artifactApiErrorMessage
import java.io.File
import persona.core.designsystem.R as DesignR

internal const val EXTRA_CUSTOM_TABS_SESSION = "android.support.customtabs.extra.SESSION"
internal const val EXTRA_CUSTOM_TABS_TOOLBAR_COLOR = "android.support.customtabs.extra.TOOLBAR_COLOR"
internal const val EXTRA_CUSTOM_TABS_SHARE_STATE = "android.support.customtabs.extra.SHARE_STATE"
internal const val EXTRA_CUSTOM_TABS_ENABLE_URLBAR_HIDING = "android.support.customtabs.extra.ENABLE_URLBAR_HIDING"
internal const val EXTRA_CUSTOM_TABS_TITLE_VISIBILITY = "android.support.customtabs.extra.TITLE_VISIBILITY"
internal const val CUSTOM_TABS_SHARE_STATE_OFF = 2
internal const val CUSTOM_TABS_SHOW_PAGE_TITLE = 1

private const val EXPORT_SHARED_DIR = "shared"
private const val EXPORT_FILE_PREFIX = "page-data-"
private const val EXPORT_RETENTION_MS = 24L * 60L * 60L * 1000L

/**
 * Builds an Android Chrome Custom Tabs intent using the platform Custom Tabs protocol extras.
 *
 * Sets [CUSTOM_TABS_SHARE_STATE_OFF] when [disableShare] is true so one-time owner `claim_url`
 * links cannot be shared out of the Custom Tabs toolbar. Never logs or persists [url].
 */
internal fun buildCustomTabsIntent(
    url: String,
    toolbarColor: Int? = null,
    disableShare: Boolean = true,
    addNewTaskFlag: Boolean = false,
): Intent = Intent(Intent.ACTION_VIEW, Uri.parse(url)).apply {
    val sessionExtras = Bundle().apply {
        putBinder(EXTRA_CUSTOM_TABS_SESSION, null)
    }
    putExtras(sessionExtras)
    putExtra(EXTRA_CUSTOM_TABS_ENABLE_URLBAR_HIDING, true)
    putExtra(EXTRA_CUSTOM_TABS_TITLE_VISIBILITY, CUSTOM_TABS_SHOW_PAGE_TITLE)
    if (disableShare) {
        putExtra(EXTRA_CUSTOM_TABS_SHARE_STATE, CUSTOM_TABS_SHARE_STATE_OFF)
    }
    if (toolbarColor != null) {
        putExtra(EXTRA_CUSTOM_TABS_TOOLBAR_COLOR, toolbarColor)
    }
    if (addNewTaskFlag) {
        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
}

/**
 * Opens [url] in Chrome Custom Tabs, falling back cleanly to a plain browser `ACTION_VIEW` intent
 * if Custom Tabs cannot be started on the device. Never logs or persists [url].
 */
internal fun openUrlInCustomTabOrBrowser(
    context: Context,
    url: String,
    toolbarColor: Int? = null,
    disableShare: Boolean = true,
) {
    val needsNewTask = context !is Activity
    val customTabIntent = buildCustomTabsIntent(
        url = url,
        toolbarColor = toolbarColor,
        disableShare = disableShare,
        addNewTaskFlag = needsNewTask,
    )
    try {
        context.startActivity(customTabIntent)
    } catch (_: ActivityNotFoundException) {
        val fallbackIntent = Intent(Intent.ACTION_VIEW, Uri.parse(url)).apply {
            if (needsNewTask) addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        context.startActivity(fallbackIntent)
    }
}

/**
 * Fallback JSON export helper using the app's existing private cache [FileProvider] (`<pkg>.chat.files`)
 * with zero storage permissions.
 */
internal fun shareExportedJsonViaFileProvider(
    context: Context,
    export: ArtifactStateExportResult,
): Boolean {
    val dir = File(context.cacheDir, EXPORT_SHARED_DIR)
    if (!dir.exists() && !dir.mkdirs()) return false
    pruneExpiredExports(dir, System.currentTimeMillis())
    val safeName = sanitizeExportFileName(export.filename)
    val file = File(dir, safeName)
    file.writeBytes(export.bytes)
    val uri = FileProvider.getUriForFile(context, "${context.packageName}.chat.files", file)
    val shareIntent = Intent(Intent.ACTION_SEND).apply {
        type = "application/json"
        putExtra(Intent.EXTRA_STREAM, uri)
        putExtra(Intent.EXTRA_SUBJECT, safeName)
        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    }
    val chooser = Intent.createChooser(shareIntent, safeName).apply {
        if (context !is Activity) addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
    context.startActivity(chooser)
    return true
}

internal fun sanitizeExportFileName(raw: String): String {
    val clean = raw.trim()
        .replace('/', '_')
        .replace('\\', '_')
        .replace("..", "_")
        .filter { it.code > 0x1f && it.code != 0x7f }
    val base = clean.ifEmpty { "${EXPORT_FILE_PREFIX}export.json" }
    return if (base.endsWith(".json", ignoreCase = true)) base else "$base.json"
}

private fun pruneExpiredExports(dir: File, nowMs: Long) {
    val cutoff = nowMs - EXPORT_RETENTION_MS
    dir.listFiles()?.forEach { candidate ->
        if (candidate.isFile &&
            candidate.name.startsWith(EXPORT_FILE_PREFIX) &&
            candidate.name.endsWith(".json") &&
            candidate.lastModified() < cutoff
        ) {
            val _ = candidate.delete()
        }
    }
}

/** Maps Web Publishing API errors including `not_revoked` into plain localized wording. */
internal fun publishedPageErrorMessage(context: Context, error: Throwable): String = when {
    error is ArtifactsApiException && error.isNotRevoked ->
        context.getString(DesignR.string.designsystem_web_publishing_error_not_revoked)
    else -> artifactApiErrorMessage(context, error)
}

/**
 * Maps JSON export failures consistently across the Page Data sheet and the permanent-delete dialog:
 * Hub/API failures use localized [publishedPageErrorMessage], while local document write failures fall
 * back to the localized export-failed message instead of leaking raw English IOException text.
 */
internal fun publishedPageExportErrorMessage(context: Context, error: Throwable): String = when (error) {
    is ArtifactsApiException,
    is persona.core.contracts.api.HubCodedFailure -> publishedPageErrorMessage(context, error)
    else -> context.getString(DesignR.string.designsystem_web_publishing_state_export_failed)
}
