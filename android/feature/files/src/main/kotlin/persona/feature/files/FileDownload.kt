package persona.feature.files

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ContentValues
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.content.res.Resources
import android.net.Uri
import android.os.Environment
import android.provider.DocumentsContract
import android.provider.MediaStore
import android.webkit.MimeTypeMap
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
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.SessionFileOperation
import persona.core.contracts.api.SessionZippedFile
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.FileThumbnails
import persona.core.designsystem.JAction
import persona.core.designsystem.JBottomBar
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JMenu
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.hub.HubFailure
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.io.OutputStreamWriter
import java.io.StringReader
import java.nio.charset.StandardCharsets
import java.util.Base64
import java.util.Locale
import java.util.UUID
import kotlin.coroutines.coroutineContext

/** Archive entry coordinates for streaming a single entry out of a remote archive. */
internal data class ArchiveDownloadSource(
    val archivePath: String,
    val entryPath: String,
    val revision: String,
)

/** Metadata of a remote file to save or share from the preview page or the file browser. */
internal data class FileDownloadTarget(
    val path: String,
    val name: String,
    val size: Long,
    val mime: String? = null,
    val revision: String? = null,
    val content: SessionFileContent? = null,
    val archiveEntry: ArchiveDownloadSource? = null,
    val zipSources: List<String>? = null,
) {
    companion object {
        fun from(file: SessionFileContent, fallbackPath: String = file.path): FileDownloadTarget {
            val resolvedPath = file.path.ifEmpty { fallbackPath }
            val resolvedName = file.name.ifEmpty { FilesPaths.name(resolvedPath) }
            return FileDownloadTarget(
                path = resolvedPath,
                name = resolvedName,
                size = file.size,
                mime = file.mime,
                revision = file.revision,
                content = file,
            )
        }

        fun from(path: String, entry: SessionFileEntry, cachedContent: SessionFileContent? = null): FileDownloadTarget {
            val matching = cachedContent?.takeIf { !it.isDir && it.size == entry.size }
            return FileDownloadTarget(
                path = path,
                name = entry.name.ifEmpty { FilesPaths.name(path) },
                size = entry.size,
                mime = matching?.mime,
                revision = matching?.revision,
                content = matching,
            )
        }

        fun fromArchiveEntry(
            archivePath: String,
            entryPath: String,
            entryName: String,
            size: Long,
            sizeKnown: Boolean,
            mime: String?,
            revision: String,
            content: SessionFileContent? = null,
        ): FileDownloadTarget = FileDownloadTarget(
            path = "$archivePath#$entryPath",
            name = entryName.ifBlank { FilesPaths.name(entryPath) },
            size = if (sizeKnown) size else 0L,
            mime = mime,
            revision = revision.ifBlank { null },
            content = content,
            archiveEntry = ArchiveDownloadSource(archivePath, entryPath, revision),
        )

        fun forZip(paths: List<String>, archiveName: String): FileDownloadTarget {
            val zipName = FilesPaths.ensureZipExtension(archiveName.ifBlank { "Archive.zip" })
            return FileDownloadTarget(
                path = "zip:${paths.joinToString("\n")}",
                name = zipName,
                size = 0L,
                mime = "application/zip",
                zipSources = paths,
            )
        }
    }
}

/** Phase of an active download transfer shown in [FileDownloadBar]. */
internal enum class FileDownloadPhase {
    Zipping,
    Downloading,
}

/** Active download progress shown in the bottom bar. */
internal data class FileDownloadProgress(
    val fileName: String,
    val downloaded: Long,
    val total: Long,
    val phase: FileDownloadPhase = FileDownloadPhase.Downloading,
    val filesDone: Int = 0,
    val filesTotal: Int = 0,
) {
    val fraction: Float?
        get() = when {
            total > 0L -> (downloaded.toDouble() / total.toDouble()).toFloat().coerceIn(0f, 1f)
            phase == FileDownloadPhase.Zipping && filesTotal > 0 ->
                (filesDone.toDouble() / filesTotal.toDouble()).toFloat().coerceIn(0f, 1f)
            else -> null
        }
}

/** Where MediaStore places a saved file on Android 11+ (`minSdk 30`), without storage permissions. */
internal enum class MediaStoreBucket(
    val relativePath: String,
    val inGallery: Boolean,
) {
    Images(Environment.DIRECTORY_PICTURES + "/Persona", inGallery = true),
    Videos(Environment.DIRECTORY_MOVIES + "/Persona", inGallery = true),
    Downloads(Environment.DIRECTORY_DOWNLOADS, inGallery = false);

    val collectionUri: Uri
        get() = when (this) {
            Images -> MediaStore.Images.Media.EXTERNAL_CONTENT_URI
            Videos -> MediaStore.Video.Media.EXTERNAL_CONTENT_URI
            Downloads -> MediaStore.Downloads.EXTERNAL_CONTENT_URI
        }
}

/** Result of writing a file into MediaStore or a user-chosen SAF document URI. */
internal data class SavedRemoteFile(
    val uri: Uri,
    val fileName: String,
    val mimeType: String,
    val inGallery: Boolean,
)

/** Input for the system SAF `ACTION_CREATE_DOCUMENT` picker with per-file MIME type. */
internal data class SaveAsDocumentRequest(
    val fileName: String,
    val mimeType: String,
)

/**
 * [ActivityResultContracts.CreateDocument] subclass that carries each file's own MIME type on the intent
 * instead of fixing one MIME type at composition time.
 */
internal class DynamicCreateDocumentContract : ActivityResultContracts.CreateDocument("*/*") {
    var currentMimeType: String = "application/octet-stream"

    override fun createIntent(context: Context, input: String): Intent =
        super.createIntent(context, input).setType(currentMimeType)
}

internal typealias RemoteStreamDownload = suspend (
    path: String,
    into: OutputStream,
    onProgress: (downloaded: Long, total: Long) -> Unit,
) -> Long

internal typealias ArchiveEntryStreamDownload = suspend (
    archivePath: String,
    entryPath: String,
    revision: String,
    into: OutputStream,
    onProgress: (downloaded: Long, total: Long) -> Unit,
) -> Long

internal typealias RemoteZipCreate = suspend (
    paths: List<String>,
    name: String,
    operationId: String,
) -> SessionZippedFile

internal typealias RemoteFileOperationPoll = suspend (
    operationId: String,
) -> SessionFileOperation

internal object FileDownload {
    internal const val BUFFER_BYTES = 64 * 1024
    private const val CHAR_BUFFER_SIZE = 16 * 1024
    internal const val MAX_FILENAME_UTF8_BYTES = 180
    private const val MAX_EXTENSION_UTF8_BYTES = 24
    private const val ILLEGAL_FILENAME_CHARS = ":*?\"<>|/\\"

    /**
     * Cache directories that hold unmodified whole remote files.
     * `files-office` is intentionally excluded because it holds the LibreOffice-converted PDF, never the original Office file.
     */
    internal val RAW_CACHE_FOLDERS = listOf(
        "files-pdf-whole",
        "files-image",
        "files-video",
        "files-audio",
        "files-sheet",
    )

    private val rasterImageExtensions = setOf(
        "png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "bmp", "tif", "tiff", "avif",
    )

    private val extensionMimeTypes = mapOf(
        "png" to "image/png",
        "jpg" to "image/jpeg",
        "jpeg" to "image/jpeg",
        "gif" to "image/gif",
        "webp" to "image/webp",
        "heic" to "image/heic",
        "heif" to "image/heif",
        "bmp" to "image/bmp",
        "tif" to "image/tiff",
        "tiff" to "image/tiff",
        "avif" to "image/avif",
        "svg" to "image/svg+xml",
        "mp4" to "video/mp4",
        "m4v" to "video/mp4",
        "mov" to "video/quicktime",
        "webm" to "video/webm",
        "mkv" to "video/x-matroska",
        "avi" to "video/x-msvideo",
        "mpeg" to "video/mpeg",
        "mpg" to "video/mpeg",
        "3gp" to "video/3gpp",
        "mp3" to "audio/mpeg",
        "m4a" to "audio/mp4",
        "aac" to "audio/aac",
        "wav" to "audio/wav",
        "ogg" to "audio/ogg",
        "oga" to "audio/ogg",
        "opus" to "audio/opus",
        "flac" to "audio/flac",
        "pdf" to "application/pdf",
        "docx" to "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
        "docm" to "application/vnd.ms-word.document.macroenabled.12",
        "dotx" to "application/vnd.openxmlformats-officedocument.wordprocessingml.template",
        "doc" to "application/msword",
        "dot" to "application/msword",
        "xlsx" to "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
        "xlsm" to "application/vnd.ms-excel.sheet.macroenabled.12",
        "xls" to "application/vnd.ms-excel",
        "pptx" to "application/vnd.openxmlformats-officedocument.presentationml.presentation",
        "pptm" to "application/vnd.ms-powerpoint.presentation.macroenabled.12",
        "ppsx" to "application/vnd.openxmlformats-officedocument.presentationml.slideshow",
        "potx" to "application/vnd.openxmlformats-officedocument.presentationml.template",
        "ppt" to "application/vnd.ms-powerpoint",
        "pps" to "application/vnd.ms-powerpoint",
        "odt" to "application/vnd.oasis.opendocument.text",
        "odp" to "application/vnd.oasis.opendocument.presentation",
        "ods" to "application/vnd.oasis.opendocument.spreadsheet",
        "csv" to "text/csv",
        "tsv" to "text/tab-separated-values",
        "json" to "application/json",
        "jsonl" to "application/json",
        "ndjson" to "application/json",
        "ipynb" to "application/x-ipynb+json",
        "html" to "text/html",
        "htm" to "text/html",
        "xhtml" to "application/xhtml+xml",
        "xml" to "text/xml",
        "md" to "text/markdown",
        "markdown" to "text/markdown",
        "mdx" to "text/markdown",
        "rtf" to "application/rtf",
        "zip" to "application/zip",
        "gz" to "application/gzip",
        "tgz" to "application/gzip",
        "tar" to "application/x-tar",
        "apk" to "application/vnd.android.package-archive",
        "txt" to "text/plain",
        "log" to "text/plain",
        "kt" to "text/plain",
        "kts" to "text/plain",
        "java" to "text/plain",
        "go" to "text/plain",
        "rs" to "text/plain",
        "swift" to "text/plain",
        "ts" to "text/plain",
        "tsx" to "text/plain",
        "js" to "text/plain",
        "jsx" to "text/plain",
        "py" to "text/plain",
        "rb" to "text/plain",
        "c" to "text/plain",
        "h" to "text/plain",
        "cpp" to "text/plain",
        "m" to "text/plain",
        "sh" to "text/plain",
        "zsh" to "text/plain",
        "yaml" to "text/plain",
        "yml" to "text/plain",
        "toml" to "text/plain",
        "css" to "text/css",
        "sql" to "text/plain",
        "gradle" to "text/plain",
        "plist" to "text/plain",
    )

    /**
     * Cleans [raw] into a safe single filename aligned with `ChatWebDownloads.kt`: strips path components, control
     * characters and unpaired surrogates, replaces `/:*?"<>|\` with `_`, drops leading dots, and caps UTF-8 byte
     * length at [MAX_FILENAME_UTF8_BYTES] on Unicode code-point boundaries while preserving the extension.
     */
    fun sanitizeFileName(raw: String, fallback: String = "download"): String {
        val leaf = raw.replace('\\', '/').substringAfterLast('/')
        val cleaned = buildString(leaf.length) {
            var i = 0
            while (i < leaf.length) {
                val cp = leaf.codePointAt(i)
                val charCount = Character.charCount(cp)
                when {
                    cp < 0x20 || cp == 0x7F || cp in 0xD800..0xDFFF -> Unit
                    cp < 128 && cp.toChar() in ILLEGAL_FILENAME_CHARS -> append('_')
                    else -> appendCodePoint(cp)
                }
                i += charCount
            }
        }.trim().trimStart('.').trim()
        if (cleaned.isEmpty() || cleaned == "." || cleaned == "..") return fallback
        return truncateFileNameUtf8(cleaned, MAX_FILENAME_UTF8_BYTES) ?: fallback
    }

    private fun truncateFileNameUtf8(name: String, maxBytes: Int): String? {
        if (name.toByteArray(StandardCharsets.UTF_8).size <= maxBytes) return name
        val dot = name.lastIndexOf('.')
        if (dot > 0) {
            val ext = name.substring(dot)
            val extBytes = ext.toByteArray(StandardCharsets.UTF_8).size
            if (ext.length > 1 && extBytes <= MAX_EXTENSION_UTF8_BYTES && extBytes < maxBytes) {
                val stem = truncateToUtf8Bytes(name.substring(0, dot), maxBytes - extBytes).trimEnd()
                if (stem.isNotEmpty() && stem != "." && stem != "..") {
                    return stem + ext
                }
            }
        }
        return truncateToUtf8Bytes(name, maxBytes).trim().trimStart('.').trim().takeIf {
            it.isNotEmpty() && it != "." && it != ".."
        }
    }

    private fun truncateToUtf8Bytes(text: String, maxBytes: Int): String {
        if (maxBytes <= 0) return ""
        val out = StringBuilder(text.length.coerceAtMost(maxBytes))
        var usedBytes = 0
        var i = 0
        while (i < text.length) {
            val cp = text.codePointAt(i)
            val charCount = Character.charCount(cp)
            if (cp in 0xD800..0xDFFF) {
                i += charCount
                continue
            }
            val cpBytes = when {
                cp <= 0x7F -> 1
                cp <= 0x7FF -> 2
                cp <= 0xFFFF -> 3
                else -> 4
            }
            if (usedBytes + cpBytes > maxBytes) break
            out.appendCodePoint(cp)
            usedBytes += cpBytes
            i += charCount
        }
        return out.toString()
    }

    /** Resolves a clean MIME type for MediaStore, SAF and `ACTION_VIEW` from [name] and optional [rawMime]. */
    fun resolveMimeType(name: String, rawMime: String? = null, hasText: Boolean = false): String {
        val explicit = rawMime?.substringBefore(';')?.trim()?.lowercase(Locale.ROOT)
            ?.takeIf { it.isNotEmpty() && it != "application/octet-stream" }
        val ext = FilesPaths.extension(name)
        if (hasText && explicit?.startsWith("text/") == true) return explicit
        if (ext == "svg") return "image/svg+xml"
        if (!hasText && explicit != null && (explicit.startsWith("image/") || explicit.startsWith("video/") || explicit.startsWith("audio/") || explicit == "application/pdf")) {
            return explicit
        }
        extensionMimeTypes[ext]?.let { mapped ->
            if (!hasText || (!mapped.startsWith("image/") && !mapped.startsWith("video/") && !mapped.startsWith("audio/"))) {
                return mapped
            }
        }
        if (ext.isNotEmpty()) {
            val platform = runCatching { MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext) }.getOrNull()
            if (!platform.isNullOrBlank() && (!hasText || (!platform.startsWith("image/") && !platform.startsWith("video/")))) {
                return platform
            }
        }
        if (explicit != null) return explicit
        return if (hasText) "text/plain" else "application/octet-stream"
    }

    /** Picks the MediaStore bucket: raster images and videos go to the gallery; SVG, PDF, Office, code and others go to Downloads. */
    fun bucketFor(target: FileDownloadTarget): MediaStoreBucket {
        val hasText = target.content?.text != null
        if (hasText) return MediaStoreBucket.Downloads
        val cleanName = sanitizeFileName(target.name)
        val ext = FilesPaths.extension(cleanName)
        val mime = resolveMimeType(cleanName, target.mime, hasText = false)
        return when {
            ext == "svg" || mime.startsWith("image/svg") -> MediaStoreBucket.Downloads
            mime.startsWith("image/") || ext in rasterImageExtensions -> MediaStoreBucket.Images
            mime.startsWith("video/") || FileThumbnails.isVideo(cleanName) -> MediaStoreBucket.Videos
            else -> MediaStoreBucket.Downloads
        }
    }

    fun isGalleryMedia(target: FileDownloadTarget): Boolean = bucketFor(target).inGallery

    /**
     * Returns an existing local raw cache file only when it holds the complete, unmodified original bytes and its
     * length matches [target.size]. Office conversions (`files-office`) and truncated previews are never returned.
     */
    fun findReusableCacheFile(cacheDir: File, target: FileDownloadTarget): File? {
        if (target.size <= 0L) return null
        val archiveSource = target.archiveEntry
        if (archiveSource != null) {
            val candidate = ArchiveEntryCache.entryFile(
                cacheDir = cacheDir,
                archivePath = archiveSource.archivePath,
                entryPath = archiveSource.entryPath,
                revision = archiveSource.revision,
                entryName = target.name,
            )
            return candidate.takeIf { it.isFile && it.length() == target.size }
        }
        val content = target.content
        if (content != null && (WholeFiles.isOffice(content) || content.truncated)) return null
        if (content?.text == null && FilesPaths.extension(target.name) in WholeFiles.office) return null
        val cacheName = AudioFiles.cacheName(target.path, target.size, target.name, target.revision)
        for (folder in RAW_CACHE_FOLDERS) {
            val candidate = File(File(cacheDir, folder), cacheName)
            if (candidate.isFile && candidate.length() == target.size) {
                return candidate
            }
        }
        return null
    }

    /**
     * Streams [target]'s complete raw bytes into [into] using a 64 KiB buffer without allocating the whole file in heap:
     * 1. Reuses a verified whole raw cache file if one exists with matching byte count;
     * 2. Otherwise streams from [download] (`file/download`);
     * 3. Falls back to inline non-truncated preview content only when the transport or node predates `file/download`.
     */
    suspend fun streamToOutput(
        cacheDir: File,
        target: FileDownloadTarget,
        into: OutputStream,
        download: RemoteStreamDownload,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): Long = withContext(Dispatchers.IO) {
        val cached = findReusableCacheFile(cacheDir, target)
        if (cached != null) {
            return@withContext cached.inputStream().use { input ->
                copyStream(input, into, target.size, onProgress)
            }
        }
        try {
            download(target.path, into) { done, total ->
                onProgress(done, if (total > 0L) total else target.size)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            val older = error is UnsupportedOperationException || (error as? HubFailure)?.status == 409
            val content = target.content
            if (!older || content == null || content.truncated || content.stream) throw error
            val inlineData = content.data
            val inlineText = content.text
            when {
                inlineData != null -> Base64.getMimeDecoder()
                    .wrap(inlineData.byteInputStream(StandardCharsets.ISO_8859_1))
                    .use { decoded -> copyStream(decoded, into, target.size, onProgress) }
                inlineText != null -> copyTextUtf8(inlineText, into, target.size, onProgress)
                else -> throw error
            }
        }
    }

    /** Writes [target]'s complete raw bytes atomically into [into] via a sibling `.part` file. */
    suspend fun writeToFile(
        cacheDir: File,
        target: FileDownloadTarget,
        into: File,
        download: RemoteStreamDownload,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): Long = withContext(Dispatchers.IO) {
        val _ = into.parentFile?.mkdirs()
        val part = File(into.path + ".part-" + System.nanoTime())
        try {
            val written = part.outputStream().use { out ->
                streamToOutput(cacheDir, target, out, download, onProgress)
            }
            coroutineContext.ensureActive()
            if (into.exists()) {
                val _ = into.delete()
            }
            if (!part.renameTo(into)) throw IOException("Could not rename downloaded file")
            written
        } finally {
            val _ = part.delete()
        }
    }

    /**
     * Atomically writes [target] into [MediaStore] (`IS_PENDING = 1` → 64 KiB stream → `IS_PENDING = 0`), deleting the
     * pending row on cancellation or any failure so partial placeholders never remain in MediaStore.
     */
    suspend fun saveToMediaStore(
        context: Context,
        target: FileDownloadTarget,
        download: RemoteStreamDownload,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): SavedRemoteFile = withContext(Dispatchers.IO) {
        val cleanName = sanitizeFileName(target.name)
        val hasText = target.content?.text != null
        val mimeType = resolveMimeType(cleanName, target.mime, hasText = hasText)
        val bucket = bucketFor(target)
        val resolver = context.contentResolver
        val values = ContentValues().apply {
            put(MediaStore.MediaColumns.DISPLAY_NAME, cleanName)
            put(MediaStore.MediaColumns.MIME_TYPE, mimeType)
            put(MediaStore.MediaColumns.RELATIVE_PATH, bucket.relativePath)
            put(MediaStore.MediaColumns.IS_PENDING, 1)
        }
        val uri = resolver.insert(bucket.collectionUri, values)
            ?: throw IOException("MediaStore rejected $cleanName")
        var completed = false
        try {
            coroutineContext.ensureActive()
            val stream = resolver.openOutputStream(uri)
                ?: throw IOException("MediaStore output stream unavailable")
            stream.use { out ->
                val _ = streamToOutput(context.cacheDir, target, out, download, onProgress)
                out.flush()
            }
            coroutineContext.ensureActive()
            val publish = ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }
            val _ = resolver.update(uri, publish, null, null)
            completed = true
            SavedRemoteFile(uri = uri, fileName = cleanName, mimeType = mimeType, inGallery = bucket.inGallery)
        } finally {
            if (!completed) {
                val _ = runCatching { resolver.delete(uri, null, null) }
            }
        }
    }

    /** Streams [target] into a user-selected SAF [uri] (`ACTION_CREATE_DOCUMENT`), removing partial documents on failure. */
    suspend fun saveToDocumentUri(
        context: Context,
        uri: Uri,
        target: FileDownloadTarget,
        download: RemoteStreamDownload,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): SavedRemoteFile = withContext(Dispatchers.IO) {
        val cleanName = sanitizeFileName(target.name)
        val mimeType = resolveMimeType(cleanName, target.mime, hasText = target.content?.text != null)
        val resolver = context.contentResolver
        var completed = false
        try {
            coroutineContext.ensureActive()
            val stream = runCatching { resolver.openOutputStream(uri, "wt") }.getOrNull()
                ?: resolver.openOutputStream(uri)
                ?: throw IOException("Document output stream unavailable")
            stream.use { out ->
                val _ = streamToOutput(context.cacheDir, target, out, download, onProgress)
                out.flush()
            }
            coroutineContext.ensureActive()
            completed = true
            SavedRemoteFile(uri = uri, fileName = cleanName, mimeType = mimeType, inGallery = false)
        } finally {
            if (!completed) {
                val deleted = runCatching { DocumentsContract.deleteDocument(resolver, uri) }.getOrDefault(false)
                if (!deleted) {
                    val _ = runCatching { resolver.delete(uri, null, null) }
                }
            }
        }
    }

    /**
     * Opens a saved `content://` [uri] directly with `Intent.ACTION_VIEW` and read permission (never `FileProvider`).
     * Returns `false` when no installed app handles the URI so the caller can show a polite notice.
     */
    fun openSavedFile(context: Context, uri: Uri, mimeType: String): Boolean {
        val activity = context.findActivity()
        val launchContext = if (activity != null && (activity.isDestroyed || activity.isFinishing)) {
            context.applicationContext ?: context
        } else {
            context
        }
        val cleanMime = mimeType.substringBefore(';').trim()
            .takeIf { it.isNotEmpty() && it != "application/octet-stream" }
        val view = Intent(Intent.ACTION_VIEW).apply {
            if (cleanMime != null) setDataAndType(uri, cleanMime) else data = uri
            clipData = ClipData.newRawUri("", uri)
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            if (launchContext.findActivity() == null) addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        return try {
            launchContext.startActivity(view)
            true
        } catch (_: ActivityNotFoundException) {
            false
        } catch (_: Exception) {
            false
        }
    }

    internal suspend fun copyStream(
        input: InputStream,
        out: OutputStream,
        total: Long,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        val buffer = ByteArray(BUFFER_BYTES)
        var written = 0L
        onProgress(0L, total)
        while (true) {
            coroutineContext.ensureActive()
            val read = input.read(buffer)
            if (read < 0) break
            coroutineContext.ensureActive()
            out.write(buffer, 0, read)
            written += read
            onProgress(written, total)
        }
        coroutineContext.ensureActive()
        out.flush()
        return written
    }

    private suspend fun copyTextUtf8(
        text: String,
        out: OutputStream,
        expectedTotal: Long,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        var writtenBytes = 0L
        val counting = object : OutputStream() {
            override fun write(b: Int) {
                out.write(b)
                writtenBytes += 1
            }

            override fun write(b: ByteArray, off: Int, len: Int) {
                out.write(b, off, len)
                writtenBytes += len
            }

            override fun flush() = out.flush()
        }
        val chars = CharArray(CHAR_BUFFER_SIZE)
        onProgress(0L, expectedTotal)
        StringReader(text).use { reader ->
            OutputStreamWriter(counting, StandardCharsets.UTF_8).use { writer ->
                while (true) {
                    coroutineContext.ensureActive()
                    val read = reader.read(chars)
                    if (read < 0) break
                    coroutineContext.ensureActive()
                    writer.write(chars, 0, read)
                    writer.flush()
                    onProgress(writtenBytes, if (expectedTotal > 0L) expectedTotal else writtenBytes)
                }
            }
        }
        coroutineContext.ensureActive()
        out.flush()
        return writtenBytes
    }
}

private tailrec fun Context.findActivity(): Activity? = when (this) {
    is Activity -> this
    is ContextWrapper -> baseContext.findActivity()
    else -> null
}

/** Coordinates one active download / Save As / Share transfer at a time for the Files pane and preview page. */
@Stable
internal class FileDownloadCoordinator(
    private val scope: CoroutineScope,
    private val downloadStream: RemoteStreamDownload,
    private val downloadArchiveEntryStream: ArchiveEntryStreamDownload? = null,
    private val createZip: RemoteZipCreate? = null,
    private val pollOperation: RemoteFileOperationPoll? = null,
    private val pollIntervalMs: Long = 250L,
) {
    constructor(scope: CoroutineScope, downloadStream: RemoteStreamDownload) :
        this(scope, downloadStream, null, null, null, 250L)
    private val lock = Any()
    private val mutableProgress = MutableStateFlow<FileDownloadProgress?>(null)
    val progress: StateFlow<FileDownloadProgress?> = mutableProgress.asStateFlow()

    var pendingSaveAs: FileDownloadTarget? by mutableStateOf(null)
        private set

    private var nextToken = 0L
    private var activeToken = 0L
    private var activeJob: Job? = null

    val busy: Boolean
        get() = synchronized(lock) { activeToken != 0L }

    private fun streamFor(target: FileDownloadTarget): RemoteStreamDownload {
        val source = target.archiveEntry ?: return downloadStream
        val archiveDownload = downloadArchiveEntryStream
            ?: return { _, _, _ -> throw UnsupportedOperationException("archive entry") }
        return { _, into, onProgress ->
            archiveDownload(source.archivePath, source.entryPath, source.revision, into, onProgress)
        }
    }

    private suspend fun resolveTarget(
        token: Long,
        target: FileDownloadTarget,
        displayName: String,
    ): FileDownloadTarget {
        val sources = target.zipSources ?: return target
        val zipCreator = createZip ?: throw UnsupportedOperationException("zip")
        val operationId = UUID.randomUUID().toString()
        val zipped = coroutineScope {
            val pollJob = pollOperation?.let { poll ->
                launch {
                    while (isActive) {
                        delay(pollIntervalMs)
                        val snapshot = runCatching { poll(operationId) }.getOrNull() ?: continue
                        updateProgress(
                            token,
                            FileDownloadProgress(
                                fileName = displayName,
                                downloaded = snapshot.bytesDone,
                                total = snapshot.bytesTotal,
                                phase = FileDownloadPhase.Zipping,
                                filesDone = snapshot.filesDone,
                                filesTotal = snapshot.filesTotal,
                            ),
                        )
                    }
                }
            }
            try {
                zipCreator(sources, displayName, operationId)
            } finally {
                pollJob?.cancel()
            }
        }
        coroutineContext.ensureActive()
        updateProgress(token, FileDownloadProgress(displayName, 0L, zipped.size, phase = FileDownloadPhase.Downloading))
        return FileDownloadTarget(
            path = zipped.path,
            name = displayName,
            size = zipped.size,
            mime = "application/zip",
        )
    }

    fun saveDefault(
        context: Context,
        resources: Resources,
        feedback: AppFeedback?,
        target: FileDownloadTarget,
    ) {
        val displayName = FileDownload.sanitizeFileName(target.name)
        val isZip = target.zipSources != null
        val initial = FileDownloadProgress(
            fileName = displayName,
            downloaded = 0L,
            total = target.size,
            phase = if (isZip) FileDownloadPhase.Zipping else FileDownloadPhase.Downloading,
        )
        val isArchiveEntry = target.archiveEntry != null
        startTransfer(displayName, initial, resources, feedback, isArchiveEntry = isArchiveEntry, isZip = isZip) { token ->
            val resolved = resolveTarget(token, target, displayName)
            val stream = streamFor(resolved)
            val saved = FileDownload.saveToMediaStore(context, resolved, stream) { done, total ->
                updateProgress(token, FileDownloadProgress(displayName, done, total, phase = FileDownloadPhase.Downloading))
            }
            if (isActiveTransfer(token)) {
                val message = resources.getString(
                    if (saved.inGallery) R.string.files_saved_to_photos else R.string.files_saved_to_downloads,
                )
                reportSaved(context, resources, feedback, message, saved)
            }
        }
    }

    fun requestSaveAs(
        target: FileDownloadTarget,
        launchPicker: (SaveAsDocumentRequest) -> Unit,
    ) {
        synchronized(lock) {
            if (activeToken != 0L) return
            pendingSaveAs = target
        }
        val cleanName = FileDownload.sanitizeFileName(target.name)
        val mimeType = FileDownload.resolveMimeType(cleanName, target.mime, hasText = target.content?.text != null)
        launchPicker(SaveAsDocumentRequest(cleanName, mimeType))
    }

    fun onSaveAsChosen(
        uri: Uri?,
        context: Context,
        resources: Resources,
        feedback: AppFeedback?,
    ) {
        val target = synchronized(lock) {
            val current = pendingSaveAs
            pendingSaveAs = null
            current?.takeIf { activeToken == 0L }
        } ?: return
        if (uri == null) return
        val displayName = FileDownload.sanitizeFileName(target.name)
        val isZip = target.zipSources != null
        val initial = FileDownloadProgress(
            fileName = displayName,
            downloaded = 0L,
            total = target.size,
            phase = if (isZip) FileDownloadPhase.Zipping else FileDownloadPhase.Downloading,
        )
        val isArchiveEntry = target.archiveEntry != null
        startTransfer(displayName, initial, resources, feedback, isArchiveEntry = isArchiveEntry, isZip = isZip) { token ->
            val resolved = try {
                resolveTarget(token, target, displayName)
            } catch (cancelled: CancellationException) {
                deleteSafDocument(context, uri)
                throw cancelled
            } catch (error: Exception) {
                deleteSafDocument(context, uri)
                throw error
            }
            val stream = streamFor(resolved)
            val saved = FileDownload.saveToDocumentUri(context, uri, resolved, stream) { done, total ->
                updateProgress(token, FileDownloadProgress(displayName, done, total, phase = FileDownloadPhase.Downloading))
            }
            if (isActiveTransfer(token)) {
                val message = resources.getString(R.string.files_saved_as, saved.fileName)
                reportSaved(context, resources, feedback, message, saved)
            }
        }
    }

    private suspend fun deleteSafDocument(context: Context, uri: Uri) = withContext(NonCancellable + Dispatchers.IO) {
        val resolver = context.contentResolver
        val deleted = if (DocumentsContract.isDocumentUri(context, uri)) {
            runCatching { DocumentsContract.deleteDocument(resolver, uri) }.getOrDefault(false)
        } else {
            false
        }
        if (!deleted) {
            val _ = runCatching { resolver.delete(uri, null, null) }
        }
    }

    fun share(
        context: Context,
        resources: Resources,
        feedback: AppFeedback?,
        target: FileDownloadTarget,
    ) {
        val content = target.content
        val displayName = FileDownload.sanitizeFileName(target.name)
        val isZip = target.zipSources != null
        val inline = !isZip && content != null && FileShare.sharesInlineText(content)
        val initial = if (!inline) {
            FileDownloadProgress(
                fileName = displayName,
                downloaded = 0L,
                total = target.size,
                phase = if (isZip) FileDownloadPhase.Zipping else FileDownloadPhase.Downloading,
            )
        } else null
        val isArchiveEntry = target.archiveEntry != null
        startTransfer(displayName, initial, resources, feedback, isArchiveEntry = isArchiveEntry, isZip = isZip) { token ->
            val resolved = resolveTarget(token, target, displayName)
            val stream = streamFor(resolved)
            val shared = FileShare.shareTarget(context, resolved, stream) { done, total ->
                if (!inline) {
                    updateProgress(token, FileDownloadProgress(displayName, done, total, phase = FileDownloadPhase.Downloading))
                }
            }
            if (!shared && isActiveTransfer(token)) {
                val _ = feedback?.notice(resources.getString(R.string.files_share_failed), FeedbackStyle.Error)
            }
        }
    }

    fun cancel() {
        val jobToCancel = synchronized(lock) {
            pendingSaveAs = null
            activeToken = 0L
            val current = activeJob
            activeJob = null
            mutableProgress.value = null
            current
        }
        jobToCancel?.cancel()
    }

    private fun startTransfer(
        displayName: String,
        initialProgress: FileDownloadProgress?,
        resources: Resources,
        feedback: AppFeedback?,
        isArchiveEntry: Boolean = false,
        isZip: Boolean = false,
        block: suspend (token: Long) -> Unit,
    ) {
        val token = synchronized(lock) {
            if (activeToken != 0L) return
            val next = nextToken + 1L
            nextToken = next
            activeToken = next
            mutableProgress.value = initialProgress
            next
        }
        val launched = scope.launch(start = CoroutineStart.LAZY) {
            try {
                block(token)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (isActiveTransfer(token)) {
                    val reason = when {
                        isArchiveEntry -> ArchiveProblem.of(error, listing = false)?.message(resources)
                            ?: WholeFiles.reason(resources, error)
                        isZip -> {
                            val refusal = editRefusal(error, displayName)
                            if (refusal !is EditRefusal.Other) editRefusalText(resources, refusal)
                            else WholeFiles.reason(resources, error)
                        }
                        else -> WholeFiles.reason(resources, error)
                    }
                    val _ = feedback?.notice(
                        resources.getString(R.string.files_download_failed, displayName, reason),
                        FeedbackStyle.Error,
                    )
                }
            } finally {
                finishTransfer(token)
            }
        }
        val shouldStart = synchronized(lock) {
            if (activeToken == token) {
                activeJob = launched
                true
            } else {
                false
            }
        }
        if (!shouldStart) {
            launched.cancel()
            return
        }
        val _ = launched.invokeOnCompletion { finishTransfer(token) }
        if (!launched.start()) {
            finishTransfer(token)
        }
    }

    private fun isActiveTransfer(token: Long): Boolean = synchronized(lock) { activeToken == token }

    private fun updateProgress(token: Long, value: FileDownloadProgress) {
        synchronized(lock) {
            if (activeToken == token) {
                mutableProgress.value = value
            }
        }
    }

    private fun finishTransfer(token: Long) {
        synchronized(lock) {
            if (activeToken == token) {
                activeToken = 0L
                activeJob = null
                mutableProgress.value = null
            }
        }
    }

    private fun reportSaved(
        context: Context,
        resources: Resources,
        feedback: AppFeedback?,
        message: String,
        saved: SavedRemoteFile,
    ) {
        if (feedback == null) return
        val openAction = FeedbackAction(resources.getString(R.string.files_download_open)) {
            if (!FileDownload.openSavedFile(context, saved.uri, saved.mimeType)) {
                val _ = feedback.notice(resources.getString(R.string.files_open_no_app), FeedbackStyle.Info)
            }
        }
        val shownWithAction = feedback.notice(message, openAction, FeedbackStyle.Success)
        if (!shownWithAction) {
            val _ = feedback.notice(message, FeedbackStyle.Success)
        }
    }
}

/** Remembers a [FileDownloadCoordinator] bound to the system SAF `CreateDocument` launcher, cancelling on leave. */
@Composable
internal fun rememberFileDownloadHandle(controller: FilesController): FileDownloadHandle {
    val context = LocalContext.current
    val resources = LocalResources.current
    val feedback = LocalAppFeedback.current
    val scope = rememberCoroutineScope()
    val coordinator = remember(controller, scope) {
        FileDownloadCoordinator(
            scope = scope,
            downloadStream = controller::download,
            downloadArchiveEntryStream = controller::downloadArchiveEntry,
            createZip = controller::createDownloadZip,
            pollOperation = controller::fileOperation,
        )
    }
    val currentContext by rememberUpdatedState(context)
    val currentResources by rememberUpdatedState(resources)
    val currentFeedback by rememberUpdatedState(feedback)
    val contract = remember { DynamicCreateDocumentContract() }
    val launcher = rememberLauncherForActivityResult(contract) { uri ->
        coordinator.onSaveAsChosen(uri, currentContext, currentResources, currentFeedback)
    }
    DisposableEffect(coordinator) {
        onDispose { coordinator.cancel() }
    }
    return remember(coordinator, launcher, contract, context, resources, feedback) {
        FileDownloadHandle(
            coordinator = coordinator,
            saveDefault = { target -> coordinator.saveDefault(context, resources, feedback, target) },
            saveAs = { target ->
                coordinator.requestSaveAs(target) { request ->
                    contract.currentMimeType = request.mimeType
                    launcher.launch(request.fileName)
                }
            },
            share = { target -> coordinator.share(context, resources, feedback, target) },
        )
    }
}

@Stable
internal class FileDownloadHandle(
    val coordinator: FileDownloadCoordinator,
    val saveDefault: (FileDownloadTarget) -> Unit,
    val saveAs: (FileDownloadTarget) -> Unit,
    val share: (FileDownloadTarget) -> Unit,
)

/** Top-bar download action in `FilePreview`: single tap saves directly, long press opens Save / Save as… / Share. */
@Composable
internal fun FilePreviewDownloadAction(
    target: FileDownloadTarget?,
    busy: Boolean,
    onSaveDefault: (FileDownloadTarget) -> Unit,
    onSaveAs: (FileDownloadTarget) -> Unit,
    onShare: ((FileDownloadTarget) -> Unit)?,
) {
    var menuOpen by remember(target?.path) { mutableStateOf(false) }
    val enabled = target != null && !busy
    Box {
        JIconButton(
            icon = PersonaIcons.down,
            contentDescription = stringResource(R.string.files_download),
            onClick = { if (target != null && !busy) onSaveDefault(target) },
            modifier = Modifier.testTag("files-preview-download"),
            enabled = enabled,
            onLongClick = if (enabled) ({ menuOpen = true }) else null,
            onLongClickLabel = stringResource(R.string.files_download_more),
        )
        if (target != null) {
            val gallery = FileDownload.isGalleryMedia(target)
            JMenu(
                expanded = menuOpen,
                onDismiss = { menuOpen = false },
                actions = listOfNotNull(
                    JAction(
                        label = stringResource(if (gallery) R.string.files_save_to_photos else R.string.files_save_to_downloads),
                        icon = if (gallery) PersonaIcons.photo else PersonaIcons.down,
                    ) { onSaveDefault(target) },
                    JAction(
                        label = stringResource(R.string.files_save_as),
                        icon = PersonaIcons.folder,
                    ) { onSaveAs(target) },
                    onShare?.let {
                        JAction(
                            label = stringResource(R.string.files_share),
                            icon = PersonaIcons.share,
                        ) { onShare(target) }
                    },
                ),
            )
        }
    }
}

/** Bottom progress bar shown while a remote file streams to MediaStore, SAF or the share cache. */
@Composable
internal fun FileDownloadBar(
    progress: FileDownloadProgress,
    onCancel: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val locale = currentLocale
    val status = when (progress.phase) {
        FileDownloadPhase.Zipping -> when {
            progress.filesTotal > 0 && progress.total > 0L -> stringResource(
                R.string.files_zip_progress_items_bytes,
                progress.filesDone,
                progress.filesTotal,
                fileSize(progress.downloaded, locale),
                fileSize(progress.total, locale),
            )
            progress.filesTotal > 0 -> stringResource(
                R.string.files_zip_progress_items,
                progress.filesDone,
                progress.filesTotal,
            )
            progress.total > 0L -> stringResource(
                R.string.files_zip_progress_bytes,
                fileSize(progress.downloaded, locale),
                fileSize(progress.total, locale),
            )
            else -> stringResource(R.string.files_zip_preparing)
        }
        FileDownloadPhase.Downloading -> if (progress.total > 0L) {
            stringResource(R.string.files_download_progress, fileSize(progress.downloaded, locale), fileSize(progress.total, locale))
        } else {
            stringResource(R.string.files_downloading_bytes, fileSize(progress.downloaded, locale))
        }
    }
    val icon = if (progress.phase == FileDownloadPhase.Zipping) PersonaIcons.archive else PersonaIcons.down
    JBottomBar(modifier.testTag("files-download-progress").semantics { liveRegion = LiveRegionMode.Polite }) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            JIcon(icon, null, tint = palette.accent, decorative = true)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(
                    progress.fileName,
                    style = PersonaTheme.type.bodyStrong,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    status,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                progress.fraction?.let { fraction ->
                    Box(Modifier.fillMaxWidth().height(Tokens.Size.bar).clip(CircleShape).background(palette.line)) {
                        Box(Modifier.fillMaxWidth(fraction).fillMaxHeight().background(palette.accent, CircleShape))
                    }
                }
            }
            JTextButton(
                stringResource(R.string.files_download_cancel),
                onCancel,
                modifier = Modifier.testTag("files-download-cancel"),
            )
        }
    }
}
