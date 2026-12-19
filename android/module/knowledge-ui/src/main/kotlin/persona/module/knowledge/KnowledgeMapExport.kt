package persona.module.knowledge

import android.content.ActivityNotFoundException
import android.content.Context
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JNotice
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberCopy
import java.io.IOException
import java.time.LocalDate
import java.time.ZoneOffset
import java.util.Locale

// In-memory Markdown export for the knowledge map's topic tree (aligned with web/src/lib/kb-map-export.ts, #30754):
// built purely from the already-loaded map with zero extra hub requests.

private val LINE_BREAK_RUN = Regex("""\s*\r?\n\s*""")
private val TRIPLE_NEWLINE = Regex("""\n{3,}""")

/** Localized words and date formatter used when serializing the topic tree to Markdown. */
internal class MapExportWords(
    val kindLabel: (PointKind) -> String,
    val reason: (String) -> String,
    val cause: (String) -> String,
    val sources: (String) -> String,
    val confirmed: (String) -> String,
    val formatDay: (String) -> String = { it.trim() },
)

/** Formats a point's confirmation day (`YYYY-MM-DD`) in [locale]: month and day in [today]'s year, full date otherwise. */
internal fun formatExportPointDay(day: String, locale: Locale, today: LocalDate = LocalDate.now()): String {
    val trimmed = day.trim()
    val date = pointDate(trimmed) ?: return trimmed
    val skeleton = if (date.year == today.year) LocalizedFormats.MONTH_DAY else LocalizedFormats.DATE
    return LocalizedFormats.format(date.atStartOfDay(ZoneOffset.UTC).toInstant(), skeleton, locale, ZoneOffset.UTC)
}

/** Default Markdown export file name (`knowledge-topics-YYYY-MM-DD.md`), using [today]'s local calendar date. */
internal fun topicTreeExportFileName(today: LocalDate = LocalDate.now()): String =
    String.format(Locale.US, "knowledge-topics-%04d-%02d-%02d.md", today.year, today.monthValue, today.dayOfMonth)

/**
 * Serializes [root] (the topics map already in memory) into a Markdown document:
 * `# <root title>`, then each topic and subtopic as deeper Markdown headings (`##`..`######`, bold past level 6),
 * with each point formatted as a bullet carrying its kind, text, and optional reason/cause, sources, and confirmed day.
 * The collapsed "Other" loose-points bucket is never emitted as a heading; its points sit directly under the parent topic.
 */
internal fun topicTreeMarkdown(root: MapNode, words: MapExportWords): String {
    val out = mutableListOf(markdownHeading(1, root.title), "")
    for (child in root.kids) {
        if (child.isExportTopic() && !child.isOtherBucket()) {
            appendTopic(child, level = 2, words = words, out = out)
        }
    }
    val body = out.joinToString("\n").replace(TRIPLE_NEWLINE, "\n\n").trimEnd()
    return "$body\n"
}

private fun markdownHeading(level: Int, text: String): String {
    val clean = singleLine(text)
    val clamped = level.coerceAtLeast(1)
    return if (clamped <= 6) "${"#".repeat(clamped)} $clean" else "**$clean**"
}

private fun singleLine(text: String): String = text.replace(LINE_BREAK_RUN, " ").trim()

/** The map's collapsed "Other" bucket of loose points is a drawing aid; its points belong directly to its parent topic. */
private fun MapNode.isOtherBucket(): Boolean = id.endsWith("#other") || id.endsWith("/~other")

private fun MapNode.isExportTopic(): Boolean = kind == MapKind.Branch || kind == MapKind.Topic

private fun appendTopic(node: MapNode, level: Int, words: MapExportWords, out: MutableList<String>) {
    out += markdownHeading(level, node.title)
    out += ""
    node.body?.trim()?.takeIf { it.isNotEmpty() }?.let { body ->
        out += body
        out += ""
    }
    val loosePoints = node.kids.flatMap { kid ->
        when {
            kid.isOtherBucket() -> kid.kids
            kid.point != null -> listOf(kid)
            else -> emptyList()
        }
    }.filter { it.point != null }
    if (loosePoints.isNotEmpty()) {
        loosePoints.forEach { out += formatPointLine(it, words) }
        out += ""
    }
    for (kid in node.kids) {
        if (kid.isExportTopic() && !kid.isOtherBucket()) {
            appendTopic(kid, level + 1, words, out)
        }
    }
}

private fun formatPointLine(node: MapNode, words: MapExportWords): String {
    val point = requireNotNull(node.point)
    val kind = PointKind.of(point.kind)
    val sourceNames = pointSources(point, node.links).map { it.name.trim() }.filter { it.isNotEmpty() }
    val tail = buildList {
        point.why?.let(::singleLine)?.takeIf { it.isNotEmpty() }?.let { why ->
            add(if (kind == PointKind.Pitfall) words.cause(why) else words.reason(why))
        }
        if (sourceNames.isNotEmpty()) {
            add(words.sources(sourceNames.joinToString(", ")))
        }
        point.confirmed?.trim()?.takeIf { it.isNotEmpty() }?.let { day ->
            add(words.confirmed(words.formatDay(day)))
        }
    }
    val text = singleLine(point.text)
    val suffix = if (tail.isNotEmpty()) " (${tail.joinToString("; ")})" else ""
    return "- **${words.kindLabel(kind)}**: $text$suffix"
}

/** Outcome of saving the exported topic tree Markdown document. */
internal sealed interface MapExportSaveResult {
    data class Saved(val fileName: String) : MapExportSaveResult
    data object Cancelled : MapExportSaveResult
    data object NoPicker : MapExportSaveResult
    data object Failed : MapExportSaveResult
}

/** Platform hook for saving exported Markdown, overridable in Compose tests via [LocalTopicTreeMarkdownSaver]. */
internal fun interface TopicTreeMarkdownSaver {
    fun save(fileName: String, markdown: String, onResult: (MapExportSaveResult) -> Unit)
}

internal val LocalTopicTreeMarkdownSaver = staticCompositionLocalOf<TopicTreeMarkdownSaver?> { null }

private class PendingMarkdownExport(var fileName: String? = null, var markdown: String? = null, var launching: Boolean = false)

private fun writeUtf8Document(context: Context, uri: Uri, content: String) {
    val resolver = context.contentResolver
    val stream = try {
        resolver.openOutputStream(uri, "wt")
    } catch (_: IllegalArgumentException) {
        resolver.openOutputStream(uri)
    } catch (_: UnsupportedOperationException) {
        resolver.openOutputStream(uri)
    } ?: throw IOException("Unable to open destination document")
    stream.use { output ->
        output.write(content.toByteArray(Charsets.UTF_8))
        output.flush()
    }
}

@Composable
internal fun rememberMapExportWords(): MapExportWords {
    val resources = LocalResources.current
    val locale = currentLocale
    return remember(resources, locale) {
        MapExportWords(
            kindLabel = { kind -> resources.getString(kind.label) },
            reason = { text -> resources.getString(R.string.knowledge_ui_map_export_md_reason, text) },
            cause = { text -> resources.getString(R.string.knowledge_ui_map_export_md_cause, text) },
            sources = { names -> resources.getString(R.string.knowledge_ui_map_export_md_sources, names) },
            confirmed = { day -> resources.getString(R.string.knowledge_ui_map_export_md_confirmed, day) },
            formatDay = { day -> formatExportPointDay(day, locale) },
        )
    }
}

private data class ExportFeedback(val message: String, val isError: Boolean)

/**
 * Root-panel Markdown export controls for the Topics view:
 * "Download Markdown" saves via Android's native SAF document creator, and "Copy Markdown" copies to the clipboard.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun TopicTreeExportActions(
    root: MapNode,
    modifier: Modifier = Modifier,
) {
    val context = LocalContext.current
    val resources = LocalResources.current
    val appFeedback = LocalAppFeedback.current
    val copy = rememberCopy()
    val words = rememberMapExportWords()
    val currentRoot by rememberUpdatedState(root)
    val currentWords by rememberUpdatedState(words)
    val saverOverride = LocalTopicTreeMarkdownSaver.current
    val scope = rememberCoroutineScope()
    var pendingFileName by rememberSaveable { mutableStateOf<String?>(null) }
    val pending = remember { PendingMarkdownExport() }
    var saving by remember { mutableStateOf(false) }
    var inlineFeedback by remember { mutableStateOf<ExportFeedback?>(null) }

    fun handleSaveResult(result: MapExportSaveResult) {
        when (result) {
            is MapExportSaveResult.Saved -> {
                val msg = resources.getString(R.string.knowledge_ui_map_export_saved, result.fileName)
                inlineFeedback = ExportFeedback(msg, isError = false)
                appFeedback?.notice(msg, FeedbackStyle.Success)
            }
            MapExportSaveResult.Cancelled -> Unit
            MapExportSaveResult.NoPicker -> {
                val msg = resources.getString(R.string.knowledge_ui_map_export_no_picker)
                inlineFeedback = ExportFeedback(msg, isError = true)
                appFeedback?.notice(msg, FeedbackStyle.Error)
            }
            MapExportSaveResult.Failed -> {
                val msg = resources.getString(R.string.knowledge_ui_map_export_save_failed)
                inlineFeedback = ExportFeedback(msg, isError = true)
                appFeedback?.notice(msg, FeedbackStyle.Error)
            }
        }
    }

    val currentOnResult by rememberUpdatedState(::handleSaveResult)
    val documentLauncher = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("text/markdown")) { uri ->
        val savedFileName = pendingFileName
        val cachedFileName = pending.fileName
        val cachedMarkdown = pending.markdown
        pendingFileName = null
        pending.fileName = null
        pending.markdown = null
        pending.launching = false
        if (uri == null) {
            currentOnResult(MapExportSaveResult.Cancelled)
            return@rememberLauncherForActivityResult
        }
        val fileName = savedFileName ?: cachedFileName ?: topicTreeExportFileName()
        val markdown = cachedMarkdown ?: topicTreeMarkdown(currentRoot, currentWords)
        saving = true
        scope.launch {
            val outcome = try {
                withContext(Dispatchers.IO) { writeUtf8Document(context, uri, markdown) }
                MapExportSaveResult.Saved(fileName)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                MapExportSaveResult.Failed
            } finally {
                saving = false
            }
            currentOnResult(outcome)
        }
    }

    fun startSave() {
        if (saving || pending.launching) return
        val fileName = topicTreeExportFileName()
        val markdown = topicTreeMarkdown(currentRoot, currentWords)
        if (saverOverride != null) {
            saverOverride.save(fileName, markdown) { currentOnResult(it) }
            return
        }
        pendingFileName = fileName
        pending.fileName = fileName
        pending.markdown = markdown
        pending.launching = true
        try {
            documentLauncher.launch(fileName)
        } catch (_: ActivityNotFoundException) {
            pendingFileName = null
            pending.fileName = null
            pending.markdown = null
            pending.launching = false
            currentOnResult(MapExportSaveResult.NoPicker)
        } catch (_: SecurityException) {
            pendingFileName = null
            pending.fileName = null
            pending.markdown = null
            pending.launching = false
            currentOnResult(MapExportSaveResult.NoPicker)
        }
    }

    fun copyMarkdown() {
        val markdown = topicTreeMarkdown(root, words)
        val copiedMessage = resources.getString(R.string.knowledge_ui_map_export_copied)
        val ok = copy(markdown, copiedMessage)
        inlineFeedback = if (ok) ExportFeedback(copiedMessage, isError = false) else null
    }

    Column(
        modifier = modifier.fillMaxWidth().padding(bottom = Tokens.Space.s).testTag("knowledge-map-export-actions"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JButton(
                text = stringResource(R.string.knowledge_ui_map_export_download),
                onClick = ::startSave,
                modifier = Modifier.testTag("knowledge-map-export-download"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Medium,
                icon = PersonaIcons.down,
                loading = saving,
                loadingText = stringResource(R.string.knowledge_ui_map_export_saving),
            )
            JButton(
                text = stringResource(R.string.knowledge_ui_map_export_copy),
                onClick = ::copyMarkdown,
                modifier = Modifier.testTag("knowledge-map-export-copy"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Medium,
                icon = PersonaIcons.copy,
                enabled = !saving,
            )
        }
        inlineFeedback?.let { feedback ->
            JNotice(
                text = feedback.message,
                modifier = Modifier.testTag("knowledge-map-export-feedback"),
                status = if (feedback.isError) Status.NeedsYou else Status.Working,
                icon = if (feedback.isError) PersonaIcons.error else PersonaIcons.success,
                actionLabel = stringResource(persona.core.designsystem.R.string.designsystem_close),
                onAction = { inlineFeedback = null },
                inlineAction = true,
            )
        }
    }
}
