package persona.feature.settings

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.res.Resources
import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.contracts.api.ExtensionUploadInput
import persona.core.contracts.api.ExtensionUploadProgress
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.generated.ExtensionUIUpload
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JCard
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JLinearProgress
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.R as DesignR
import persona.core.designsystem.Tokens
import persona.core.designsystem.UiText
import java.io.Closeable
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.util.Locale
import kotlin.coroutines.coroutineContext

// Files from the user on declarative extension pages (docs/extensions/extensions.md "Files from the user", #29546):
// local validation matching web/src/lib/extension-upload.ts, SAF document picking (single and multi), bounded spooling
// for unknown-length virtual streams, and inline upload progress / cancellation / error UI.

/** Top-level exception thrown when an unknown-length virtual stream exceeds the page's declared `max_bytes`. */
internal class ExtensionUploadTooLargeException(
    val fileName: String,
    val maxBytes: Long,
) : Exception("Upload exceeds $maxBytes bytes")

/** One file selected by the user from Android's document picker (bytes are opened lazily). */
internal data class ExtensionPickedFile(
    val name: String,
    /** Byte size when known (`>= 0`), or `-1L` for virtual providers whose length must be spooled. */
    val size: Long,
    val mimeType: String? = null,
    val openInput: () -> InputStream,
)

/** Local pre-upload refusal reasons, matching `web/src/lib/extension-upload.ts`. */
internal sealed interface ExtensionUploadProblem {
    data object Empty : ExtensionUploadProblem
    data class TooManyFiles(val maxFiles: Int) : ExtensionUploadProblem
    data class WrongType(val fileName: String, val accept: List<String>) : ExtensionUploadProblem
    data class TooLarge(val fileName: String, val maxBytes: Long) : ExtensionUploadProblem
}

/** Prepared streaming inputs and any temporary spool files that must be deleted when the upload finishes. */
internal class PreparedExtensionUploadBatch(
    val inputs: List<ExtensionUploadInput>,
    private val tempFiles: List<File>,
) : Closeable {
    override fun close() {
        for (file in tempFiles) {
            val _ = file.delete()
        }
    }
}

/**
 * Optional test override for Android's SAF document picker (`OpenDocument` / `OpenMultipleDocuments`),
 * letting Compose / Robolectric tests supply deterministic [ExtensionPickedFile] selections.
 */
internal val LocalExtensionUploadPicker =
    staticCompositionLocalOf<((spec: ExtensionUIUpload, onPicked: (List<ExtensionPickedFile>) -> Unit) -> Unit)?> { null }

internal object ExtensionUploadPolicy {
    private const val SPOOL_BUFFER_BYTES = 64 * 1024

    /** Lowercase file extension with leading dot (`".epub"`), or `""` when there is none (`"txt"`, `".hidden"`). */
    fun extensionOf(name: String): String {
        val leaf = sanitizeLeafName(name)
        val dot = leaf.lastIndexOf('.')
        return if (dot > 0) leaf.substring(dot).lowercase(Locale.ROOT) else ""
    }

    /** Strips directory separators and control characters while keeping the filename stem and extension. */
    fun sanitizeLeafName(raw: String?): String {
        val leaf = raw.orEmpty().replace('\\', '/').substringAfterLast('/')
        return buildString(leaf.length) {
            var i = 0
            while (i < leaf.length) {
                val cp = leaf.codePointAt(i)
                val count = Character.charCount(cp)
                if (cp >= 0x20 && cp != 0x7F && cp !in 0xD800..0xDFFF) {
                    appendCodePoint(cp)
                }
                i += count
            }
        }.trim()
    }

    /** Whether a file matches at least one entry in [accept] (extensions like `".epub"` or MIME wildcard patterns). */
    fun matchesAccept(fileName: String, mimeType: String?, accept: List<String>): Boolean {
        if (accept.isEmpty()) return false
        val ext = extensionOf(fileName)
        val normalizedMime = mimeType?.substringBefore(';')?.trim()?.lowercase(Locale.ROOT).orEmpty()
        return accept.any { raw ->
            val rule = raw.trim().lowercase(Locale.ROOT)
            when {
                rule.isEmpty() -> false
                rule.startsWith(".") -> ext.isNotEmpty() && ext == rule
                '/' in rule -> matchesMime(normalizedMime, rule)
                else -> ext.isNotEmpty() && ext == ".$rule"
            }
        }
    }

    private fun matchesMime(actual: String, pattern: String): Boolean {
        if (pattern == "*/*") return true
        if (actual.isEmpty()) return false
        if (pattern.endsWith("/*")) {
            val prefix = pattern.substringBefore('/')
            return actual.startsWith("$prefix/")
        }
        return actual == pattern
    }

    /** Validates [files] against [spec] before any upload network request starts; returns `null` when valid. */
    fun validate(spec: ExtensionUIUpload, files: List<ExtensionPickedFile>): ExtensionUploadProblem? {
        if (files.isEmpty()) return ExtensionUploadProblem.Empty
        val maxFiles = (spec.maxFiles ?: 1).coerceAtLeast(1)
        if (files.size > maxFiles) return ExtensionUploadProblem.TooManyFiles(maxFiles)
        val maxBytes = spec.maxBytes.toLong().coerceAtLeast(0L)
        for (file in files) {
            val cleanName = sanitizeLeafName(file.name)
            if (cleanName.isEmpty() || !matchesAccept(cleanName, file.mimeType, spec.accept)) {
                return ExtensionUploadProblem.WrongType(cleanName.ifEmpty { file.name }, spec.accept)
            }
            if (file.size >= 0L && file.size > maxBytes) {
                return ExtensionUploadProblem.TooLarge(cleanName, maxBytes)
            }
        }
        return null
    }

    /** True when the page allows selecting more than one file at once (`OpenMultipleDocuments` vs `OpenDocument`). */
    fun usesMultiplePicker(spec: ExtensionUIUpload): Boolean = (spec.maxFiles ?: 1) > 1

    /**
     * MIME filter array passed to SAF `OpenDocument` / `OpenMultipleDocuments`.
     * Explicit MIME lists pass through directly; extension-based manifests (`.epub`, `.txt`, `.md`) use wildcard
     * filtering because Android document providers frequently label extension files as `application/octet-stream`,
     * while [validate] enforces the exact `accept` list immediately after selection.
     */
    fun safMimeTypes(accept: List<String>): Array<String> {
        val cleaned = accept.map { it.trim() }.filter { it.isNotEmpty() }
        if (cleaned.isEmpty()) return arrayOf("*/*")
        return if (cleaned.all { '/' in it }) cleaned.distinct().toTypedArray() else arrayOf("*/*")
    }

    /** A size limit in the largest whole unit, matching Web `sizeText` (`12 B`, `2 KB`, `200 MB`, `1 GB`). */
    fun formatLimitSize(bytes: Long): String {
        val clamped = bytes.coerceAtLeast(0L)
        val gb = 1L shl 30
        val mb = 1L shl 20
        val kb = 1L shl 10
        return when {
            clamped >= gb && clamped % gb == 0L -> "${clamped / gb} GB"
            clamped >= mb -> "${(clamped + mb - 1) / mb} MB"
            clamped >= kb -> "${(clamped + kb - 1) / kb} KB"
            else -> "$clamped B"
        }
    }

    /** Transferred byte progress in compact units (`0 B`, `64 KB`, `12.5 MB`, `1.2 GB`). */
    fun formatTransferSize(bytes: Long): String {
        val clamped = bytes.coerceAtLeast(0L)
        val gb = 1L shl 30
        val mb = 1L shl 20
        val kb = 1L shl 10
        return when {
            clamped >= gb -> String.format(Locale.US, "%.1f GB", clamped.toDouble() / gb)
            clamped >= mb -> {
                val whole = clamped / mb
                if (clamped % mb == 0L) "$whole MB"
                else String.format(Locale.US, "%.1f MB", clamped.toDouble() / mb)
            }
            clamped >= kb -> "${clamped / kb} KB"
            else -> "$clamped B"
        }
    }

    /** Formats a local validation problem into a localized user-facing sentence matching Web `settings-extensionview`. */
    fun problemText(problem: ExtensionUploadProblem, res: Resources): String = when (problem) {
        ExtensionUploadProblem.Empty -> ""
        is ExtensionUploadProblem.TooManyFiles -> res.getQuantityString(
            R.plurals.settings_ext_upload_too_many,
            problem.maxFiles,
            problem.maxFiles,
        )
        is ExtensionUploadProblem.WrongType -> res.getString(
            R.string.settings_ext_upload_wrong_type,
            problem.fileName,
            problem.accept.joinToString(", "),
        )
        is ExtensionUploadProblem.TooLarge -> res.getString(
            R.string.settings_ext_upload_too_large,
            problem.fileName,
            formatLimitSize(problem.maxBytes),
        )
    }

    /** Converts a validation problem into [UiText] so it renders in the active app language. */
    fun problemUiText(problem: ExtensionUploadProblem): UiText = when (problem) {
        ExtensionUploadProblem.Empty -> UiText.Plain("")
        is ExtensionUploadProblem.TooManyFiles -> UiText.Plural(
            R.plurals.settings_ext_upload_too_many,
            problem.maxFiles,
            listOf(problem.maxFiles),
        )
        is ExtensionUploadProblem.WrongType -> UiText.Res(
            R.string.settings_ext_upload_wrong_type,
            listOf(problem.fileName, problem.accept.joinToString(", ")),
        )
        is ExtensionUploadProblem.TooLarge -> UiText.Res(
            R.string.settings_ext_upload_too_large,
            listOf(problem.fileName, formatLimitSize(problem.maxBytes)),
        )
    }

    /** True when any interactive element in [view] declares `action.upload = true`. */
    fun hasUploadAction(view: ExtensionView?): Boolean {
        if (view == null) return false
        return view.sections.any { section ->
            section.link?.action?.upload == true ||
                section.more?.action?.upload == true ||
                section.items.any { item ->
                    item.action?.upload == true ||
                        item.button?.action?.upload == true ||
                        item.actions.orEmpty().any { it.action.upload } ||
                        item.tiles.orEmpty().any { tile ->
                            tile.action?.upload == true || tile.actions.orEmpty().any { it.action.upload }
                        } ||
                        item.buttons.orEmpty().any { it.action.upload }
                }
        }
    }

    /**
     * Turns picked files into streaming [ExtensionUploadInput] entries. Files with a known size stream directly from
     * their provider without copying; unknown-length virtual streams (`size < 0`) are spooled to a bounded temp file
     * capped at [maxBytes] on [Dispatchers.IO].
     */
    suspend fun prepareInputs(
        files: List<ExtensionPickedFile>,
        maxBytes: Long,
        cacheDir: File?,
    ): PreparedExtensionUploadBatch = withContext(Dispatchers.IO) {
        val inputs = ArrayList<ExtensionUploadInput>(files.size)
        val tempFiles = mutableListOf<File>()
        try {
            for (file in files) {
                coroutineContext.ensureActive()
                val safeName = sanitizeLeafName(file.name).ifEmpty { file.name }
                if (file.size >= 0L) {
                    inputs += ExtensionUploadInput(
                        name = safeName,
                        size = file.size,
                        openInput = file.openInput,
                    )
                } else {
                    val temp = spoolBounded(file, safeName, maxBytes, cacheDir)
                    tempFiles += temp
                    inputs += ExtensionUploadInput(
                        name = safeName,
                        size = temp.length(),
                        openInput = { temp.inputStream() },
                    )
                }
            }
            PreparedExtensionUploadBatch(inputs, tempFiles)
        } catch (failure: Throwable) {
            for (temp in tempFiles) {
                val _ = temp.delete()
            }
            throw failure
        }
    }

    private suspend fun spoolBounded(
        file: ExtensionPickedFile,
        safeName: String,
        maxBytes: Long,
        cacheDir: File?,
    ): File {
        val dir = cacheDir?.let { File(it, "extension-upload-spool").apply { mkdirs() } }
        val temp = if (dir != null) File.createTempFile("persona-ext-upload-", ".part", dir)
        else File.createTempFile("persona-ext-upload-", ".part")
        var succeeded = false
        try {
            file.openInput().use { input ->
                temp.outputStream().use { out ->
                    val buffer = ByteArray(SPOOL_BUFFER_BYTES)
                    var total = 0L
                    while (true) {
                        coroutineContext.ensureActive()
                        val read = input.read(buffer)
                        if (read < 0) break
                        if (read == 0) continue
                        total += read
                        if (total > maxBytes) throw ExtensionUploadTooLargeException(safeName, maxBytes)
                        out.write(buffer, 0, read)
                    }
                    out.flush()
                }
            }
            succeeded = true
            return temp
        } finally {
            if (!succeeded) {
                val _ = temp.delete()
            }
        }
    }
}

/** Reads display name, byte size, and MIME type for a SAF `content://` [uri] without buffering file contents. */
internal fun resolveExtensionPickedFile(context: Context, uri: Uri): ExtensionPickedFile {
    val resolver = context.contentResolver
    var displayName: String? = null
    var size = -1L
    val _ = runCatching {
        resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { cursor ->
            if (cursor.moveToFirst()) {
                val nameIdx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                if (nameIdx >= 0 && !cursor.isNull(nameIdx)) {
                    displayName = cursor.getString(nameIdx)
                }
                val sizeIdx = cursor.getColumnIndex(OpenableColumns.SIZE)
                if (sizeIdx >= 0 && !cursor.isNull(sizeIdx)) {
                    size = cursor.getLong(sizeIdx)
                }
            }
        }
    }
    if (size < 0L) {
        size = runCatching {
            resolver.openAssetFileDescriptor(uri, "r")?.use { it.length } ?: -1L
        }.getOrDefault(-1L)
    }
    val mimeType = runCatching { resolver.getType(uri) }.getOrNull()
    val safeName = ExtensionUploadPolicy.sanitizeLeafName(displayName ?: uri.lastPathSegment)
    return ExtensionPickedFile(
        name = safeName,
        size = size,
        mimeType = mimeType,
        openInput = {
            resolver.openInputStream(uri) ?: throw IOException("Unable to open selected file: $safeName")
        },
    )
}

/**
 * Remembers launchers for Android's native SAF single (`OpenDocument`) and multi (`OpenMultipleDocuments`)
 * document pickers, resolving metadata lazily on [Dispatchers.IO].
 */
@Composable
internal fun rememberExtensionUploadPicker(
    onPicked: (List<ExtensionPickedFile>) -> Unit,
    onError: (UiText) -> Unit,
): (ExtensionUIUpload) -> Unit {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val testPicker = LocalExtensionUploadPicker.current
    val currentOnPicked by rememberUpdatedState(onPicked)
    val currentOnError by rememberUpdatedState(onError)
    var active by remember { mutableStateOf(false) }

    fun handleUris(uris: List<Uri>) {
        active = false
        if (uris.isEmpty()) return
        scope.launch {
            val picked = try {
                withContext(Dispatchers.IO) {
                    uris.map { uri -> resolveExtensionPickedFile(context, uri) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                currentOnError(UiText.Res(R.string.settings_ext_upload_unreadable))
                return@launch
            }
            if (picked.isNotEmpty()) currentOnPicked(picked)
        }
    }

    val singleLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        handleUris(listOfNotNull(uri))
    }
    val multiLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        handleUris(uris)
    }

    return remember(testPicker, singleLauncher, multiLauncher) {
        { spec ->
            if (testPicker != null) {
                testPicker(spec) { picked ->
                    if (picked.isNotEmpty()) currentOnPicked(picked)
                }
            } else if (!active) {
                active = true
                val mimeTypes = ExtensionUploadPolicy.safMimeTypes(spec.accept)
                try {
                    if (ExtensionUploadPolicy.usesMultiplePicker(spec)) {
                        multiLauncher.launch(mimeTypes)
                    } else {
                        singleLauncher.launch(mimeTypes)
                    }
                } catch (_: ActivityNotFoundException) {
                    active = false
                    currentOnError(UiText.Res(R.string.settings_ext_upload_no_picker))
                }
            }
        }
    }
}

/** Inline progress card rendered above the declarative extension page while streaming chunks to the manager. */
@Composable
internal fun ExtensionUploadProgressCard(
    progress: ExtensionUploadProgress,
    onCancel: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val sentText = ExtensionUploadPolicy.formatTransferSize(progress.sentBytes)
    val totalText = ExtensionUploadPolicy.formatTransferSize(progress.totalBytes)
    val detail = if (progress.fileCount > 1) {
        stringResource(
            R.string.settings_ext_upload_bytes_multi,
            progress.fileIndex + 1,
            progress.fileCount,
            sentText,
            totalText,
        )
    } else {
        stringResource(R.string.settings_ext_upload_bytes_single, sentText, totalText)
    }
    JCard(
        modifier = modifier
            .fillMaxWidth()
            .testTag("extension-upload-progress")
            .semantics { liveRegion = LiveRegionMode.Polite },
    ) {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Column(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    Text(
                        text = stringResource(R.string.settings_ext_uploading, progress.fileName, progress.percent),
                        style = type.bodyStrong,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.testTag("extension-upload-progress-title"),
                    )
                    Text(
                        text = detail,
                        style = type.caption,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.testTag("extension-upload-progress-detail"),
                    )
                }
                JTextButton(
                    text = stringResource(DesignR.string.designsystem_cancel),
                    onClick = onCancel,
                    modifier = Modifier.testTag("extension-upload-cancel"),
                )
            }
            JLinearProgress(progress = progress.fraction)
        }
    }
}

/** Inline localized upload validation / transfer failure notice shown without disturbing page state. */
@Composable
internal fun ExtensionUploadErrorBanner(
    message: String,
    modifier: Modifier = Modifier,
) {
    JInlineStatus(
        text = message,
        modifier = modifier.fillMaxWidth().testTag("extension-upload-error"),
        tone = InlineTone.Failed,
    )
}
