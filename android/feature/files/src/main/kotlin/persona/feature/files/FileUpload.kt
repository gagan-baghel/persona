package persona.feature.files

import android.content.ActivityNotFoundException
import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.contracts.api.MAX_DIR_UPLOAD_BYTES
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JBottomBar
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JCheckMark
import persona.core.designsystem.JDialog
import persona.core.designsystem.JIcon
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.R as DesignR
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import java.io.File
import java.io.IOException
import java.io.InputStream
import kotlin.coroutines.coroutineContext
import kotlin.math.roundToInt

/** Top-level exception thrown when an unknown-length upload stream exceeds [MAX_DIR_UPLOAD_BYTES]. */
internal class UploadSourceTooLargeException : Exception("Upload exceeds 2 GB")

/** One local file selected for streaming upload into a remote folder (`POST …/files?dest=dir`). */
internal data class LocalUploadSource(
    val name: String,
    /** Byte size when known from the provider (`>= 0`), or `-1L` for virtual streams whose length must be spooled. */
    val size: Long,
    val openInput: () -> InputStream,
)

/** Active directory upload progress shown in the Files browser bottom bar. */
internal data class FileUploadProgress(
    val directory: String,
    val fileName: String,
    val uploadedBytes: Long,
    val totalBytes: Long,
    val currentIndex: Int,
    val totalFiles: Int,
    val waitingConflict: Boolean = false,
) {
    val fraction: Float?
        get() = if (totalBytes > 0L) {
            (uploadedBytes.toDouble() / totalBytes.toDouble()).toFloat().coerceIn(0f, 1f)
        } else null

    val percent: Int?
        get() = fraction?.let { (it * 100f).roundToInt().coerceIn(0, 100) }
}

/** User choice when `POST /files?dest=dir` returns `409 exists`. */
internal enum class UploadConflictChoice {
    Replace,
    KeepBoth,
    Skip,
    Cancel,
}

/** Pending destination-collision prompt for an active directory upload. */
internal data class UploadConflictState(
    val fileName: String,
    val directory: String,
    val remainingCount: Int = 0,
)

/** Resolved answer to an [UploadConflictState] prompt. */
internal data class UploadConflictAnswer(
    val choice: UploadConflictChoice,
    val applyToRemaining: Boolean = false,
)

/**
 * Optional test override for the system multi-file document picker (`OpenMultipleDocuments`),
 * allowing Robolectric UI tests to supply deterministic [LocalUploadSource] batches.
 */
internal val LocalUploadFilePicker = staticCompositionLocalOf<((onPicked: (List<LocalUploadSource>) -> Unit) -> Unit)?> { null }

/**
 * Extracts a safe single leaf filename for directory uploads: strips path segments, slashes, backslashes,
 * and control characters while keeping valid dotfiles (e.g. `.gitignore`).
 */
internal fun sanitizeUploadName(raw: String?, fallback: String = "upload"): String {
    val leaf = raw.orEmpty().replace('\\', '/').substringAfterLast('/')
    val cleaned = buildString(leaf.length) {
        var i = 0
        while (i < leaf.length) {
            val cp = leaf.codePointAt(i)
            val count = Character.charCount(cp)
            when {
                cp < 0x20 || cp == 0x7F || cp in 0xD800..0xDFFF -> Unit
                cp == '/'.code || cp == '\\'.code -> append('_')
                else -> appendCodePoint(cp)
            }
            i += count
        }
    }.trim()
    return if (cleaned.isEmpty() || cleaned == "." || cleaned == "..") fallback else cleaned
}

/**
 * Reads display name and byte size for a picked SAF `content://` [uri] via [Context.getContentResolver],
 * returning a lazy streaming [LocalUploadSource] that never loads the file into memory.
 */
internal fun resolveUploadSource(context: Context, uri: Uri): LocalUploadSource {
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
    val safeName = sanitizeUploadName(displayName ?: uri.lastPathSegment)
    return LocalUploadSource(
        name = safeName,
        size = size,
        openInput = {
            resolver.openInputStream(uri) ?: throw IOException("Unable to open selected file: $safeName")
        },
    )
}

/**
 * Spools a virtual unknown-length [source] into a temporary file under [cacheDir] while enforcing
 * [MAX_DIR_UPLOAD_BYTES] so `POST …/files?dest=dir` always receives an exact `Content-Length` and supports 409 retries.
 */
internal suspend fun spoolUploadSource(source: LocalUploadSource, cacheDir: File?): File {
    val dir = cacheDir?.let { File(it, "files-upload-spool").apply { mkdirs() } }
    val temp = if (dir != null) File.createTempFile("persona-upload-", ".part", dir)
    else File.createTempFile("persona-upload-", ".part")
    var succeeded = false
    try {
        source.openInput().use { input ->
            temp.outputStream().use { out ->
                val buffer = ByteArray(64 * 1024)
                var total = 0L
                while (true) {
                    coroutineContext.ensureActive()
                    val read = input.read(buffer)
                    if (read < 0) break
                    if (read == 0) continue
                    total += read
                    if (total > MAX_DIR_UPLOAD_BYTES) throw UploadSourceTooLargeException()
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

/**
 * Remembers a launcher that opens Android's multi-file system picker (`OpenMultipleDocuments`)
 * and forwards resolved [LocalUploadSource] items into [onPicked].
 */
@Composable
internal fun rememberFileUploadPicker(
    onPicked: (directory: String, sources: List<LocalUploadSource>) -> Unit,
): (directory: String) -> Unit {
    val context = LocalContext.current
    val resources = LocalResources.current
    val feedback = LocalAppFeedback.current
    val scope = rememberCoroutineScope()
    val testPicker = LocalUploadFilePicker.current
    val currentOnPicked by rememberUpdatedState(onPicked)
    var pendingDirectory by rememberSaveable { mutableStateOf<String?>(null) }

    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        val targetDir = pendingDirectory
        pendingDirectory = null
        if (targetDir.isNullOrBlank() || uris.isEmpty()) return@rememberLauncherForActivityResult
        scope.launch {
            val sources = try {
                withContext(Dispatchers.IO) {
                    uris.map { uri -> resolveUploadSource(context, uri) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                feedback?.notice(resources.getString(R.string.files_upload_unreadable), FeedbackStyle.Error)
                return@launch
            }
            if (sources.isNotEmpty()) currentOnPicked(targetDir, sources)
        }
    }

    return remember(testPicker, launcher, feedback, resources) {
        { directory ->
            if (testPicker != null) {
                testPicker { sources ->
                    if (sources.isNotEmpty()) currentOnPicked(directory, sources)
                }
            } else {
                pendingDirectory = directory
                try {
                    launcher.launch(arrayOf("*/*"))
                } catch (_: ActivityNotFoundException) {
                    pendingDirectory = null
                    feedback?.notice(resources.getString(R.string.files_upload_no_picker), FeedbackStyle.Error)
                }
            }
        }
    }
}

/** Bottom progress bar shown while files stream to the computer (`POST …/files?dest=dir`). */
@Composable
internal fun FileUploadBar(
    progress: FileUploadProgress,
    onCancel: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val locale = currentLocale
    val pct = progress.percent
    val status = when {
        progress.waitingConflict && progress.totalFiles > 1 -> stringResource(
            R.string.files_upload_waiting_choice_batch,
            progress.currentIndex,
            progress.totalFiles,
        )
        progress.waitingConflict -> stringResource(R.string.files_upload_waiting_choice)
        progress.totalBytes > 0L && pct != null && progress.totalFiles > 1 -> stringResource(
            R.string.files_upload_progress_batch_bytes,
            progress.currentIndex,
            progress.totalFiles,
            pct,
            fileSize(progress.uploadedBytes, locale),
            fileSize(progress.totalBytes, locale),
        )
        progress.totalBytes > 0L && pct != null -> stringResource(
            R.string.files_upload_progress_bytes,
            pct,
            fileSize(progress.uploadedBytes, locale),
            fileSize(progress.totalBytes, locale),
        )
        progress.totalFiles > 1 -> stringResource(
            R.string.files_upload_progress_batch_indeterminate,
            progress.currentIndex,
            progress.totalFiles,
        )
        else -> stringResource(R.string.files_uploading)
    }
    JBottomBar(modifier.testTag("files-upload-progress").semantics { liveRegion = LiveRegionMode.Polite }) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            JIcon(PersonaIcons.send, null, tint = palette.accent, decorative = true)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(
                    text = progress.fileName,
                    style = PersonaTheme.type.bodyStrong,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = status,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.testTag("files-upload-status"),
                )
                if (!progress.waitingConflict) {
                    progress.fraction?.let { fraction ->
                        Box(Modifier.fillMaxWidth().height(Tokens.Size.bar).clip(CircleShape).background(palette.line)) {
                            Box(Modifier.fillMaxWidth(fraction).fillMaxHeight().background(palette.accent, CircleShape))
                        }
                    }
                }
            }
            JTextButton(
                stringResource(R.string.files_download_cancel),
                onCancel,
                modifier = Modifier.testTag("files-upload-cancel"),
            )
        }
    }
}

/** Conflict resolution dialog for `POST /files?dest=dir` (`409 exists`): Keep Both, Replace, Skip, and Apply to remaining. */
@Composable
internal fun UploadConflictDialog(
    conflict: UploadConflictState,
    onAnswer: (choice: UploadConflictChoice, applyToRemaining: Boolean) -> Unit,
) {
    var applyToRemaining by remember(conflict.fileName, conflict.directory) { mutableStateOf(false) }
    val cancel = { onAnswer(UploadConflictChoice.Cancel, false) }
    JDialog(
        onDismiss = cancel,
        title = stringResource(R.string.files_edit_exists, conflict.fileName),
        text = stringResource(R.string.files_upload_conflict_message),
        dismiss = null,
    ) {
        Column(
            modifier = Modifier.imePadding().testTag("files-upload-conflict-dialog"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            if (conflict.remainingCount > 0) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(PersonaTheme.shapes.control))
                        .toggleable(
                            value = applyToRemaining,
                            role = Role.Checkbox,
                            onValueChange = { applyToRemaining = it },
                        )
                        .padding(vertical = Tokens.Space.s)
                        .testTag("files-upload-apply-remaining"),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JCheckMark(ToggleableState(applyToRemaining))
                    Text(
                        text = pluralStringResource(
                            R.plurals.files_upload_apply_remaining,
                            conflict.remainingCount,
                            conflict.remainingCount,
                        ),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                }
            }
            JButton(
                text = stringResource(R.string.files_move_keep_both),
                onClick = { onAnswer(UploadConflictChoice.KeepBoth, applyToRemaining) },
                modifier = Modifier.fillMaxWidth().testTag("files-upload-conflict-keep"),
            )
            JButton(
                text = stringResource(R.string.files_move_replace),
                onClick = { onAnswer(UploadConflictChoice.Replace, applyToRemaining) },
                modifier = Modifier.fillMaxWidth().testTag("files-upload-conflict-replace"),
                kind = JButtonKind.Destructive,
            )
            JButton(
                text = stringResource(R.string.files_copy_skip),
                onClick = { onAnswer(UploadConflictChoice.Skip, applyToRemaining) },
                modifier = Modifier.fillMaxWidth().testTag("files-upload-conflict-skip"),
                kind = JButtonKind.Secondary,
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_cancel),
                onClick = cancel,
                modifier = Modifier.fillMaxWidth().testTag("files-upload-conflict-cancel"),
                kind = JButtonKind.Secondary,
            )
        }
    }
}
