package persona.feature.files

import android.content.ClipData
import android.content.Context
import android.content.Intent
import androidx.core.content.FileProvider
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import persona.core.contracts.api.SessionFileContent
import java.io.File
import java.io.OutputStream

/** Shares files of the files pane from this module's cache folder (`files-share/`), read-only. */
class FilesShareProvider : FileProvider()

internal object FileShare {
    /** Text this long goes as a file: a chooser carries its extras through a binder transaction that caps near 1 MB. */
    private const val INLINE_TEXT = 100_000

    /** Whether ⋯ offers "Share": any non-directory file can be shared inline or fetched whole through `file/download`. */
    fun canShare(file: SessionFileContent): Boolean = !file.isDir

    /** Only non-truncated short text is shared inline as `EXTRA_TEXT`; truncated text must download the full file. */
    internal fun sharesInlineText(file: SessionFileContent): Boolean {
        val text = file.text
        return text != null && !file.truncated && text.length <= INLINE_TEXT
    }

    /**
     * Shares [file] as text, or its whole bytes as a file through [FilesShareProvider] (reusing local whole-file cache
     * when valid and streaming truncated or binary files from [download]); false when it cannot be shared.
     */
    suspend fun share(
        context: Context,
        file: SessionFileContent,
        download: suspend (path: String, into: File) -> Long = { _, _ -> throw UnsupportedOperationException("download") },
    ): Boolean = shareTarget(
        context = context,
        target = FileDownloadTarget.from(file),
        download = { path, into, onProgress ->
            val temp = File.createTempFile("persona-share-", ".part", context.cacheDir)
            try {
                val total = download(path, temp)
                temp.inputStream().use { input -> FileDownload.copyStream(input, into, total, onProgress) }
            } finally {
                val _ = temp.delete()
            }
        },
    )

    internal suspend fun shareTarget(
        context: Context,
        target: FileDownloadTarget,
        download: RemoteStreamDownload,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): Boolean {
        val content = target.content
        if (content?.isDir == true) return false
        val cleanName = FileDownload.sanitizeFileName(target.name, fallback = "file")
        val send = if (content != null && sharesInlineText(content)) {
            Intent(Intent.ACTION_SEND)
                .setType("text/plain")
                .putExtra(Intent.EXTRA_TEXT, content.text)
                .putExtra(Intent.EXTRA_SUBJECT, cleanName)
        } else {
            val into = withContext(Dispatchers.IO) { shareFile(context, cleanName) }
            try {
                val _ = FileDownload.writeToFile(context.cacheDir, target, into, download, onProgress)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                return false
            }
            currentCoroutineContext().ensureActive()
            val uri = FileProvider.getUriForFile(context, "${context.packageName}.files.share", into)
            val mimeType = if (content != null) shareType(content) else FileDownload.resolveMimeType(cleanName, target.mime)
            Intent(Intent.ACTION_SEND)
                .setType(mimeType)
                .putExtra(Intent.EXTRA_STREAM, uri)
                .putExtra(Intent.EXTRA_SUBJECT, cleanName)
                .also { it.clipData = ClipData.newRawUri(cleanName, uri) }
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        }
        context.startActivity(Intent.createChooser(send, context.getString(R.string.files_share)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        return true
    }

    internal fun shareType(file: SessionFileContent): String =
        FileDownload.resolveMimeType(file.name, file.mime, hasText = file.text != null)

    /** Where the one file being shared goes (the previous one is removed), under its own name so the receiving app shows it. */
    private fun shareFile(context: Context, name: String): File {
        val folder = File(context.cacheDir, "files-share")
        val _ = folder.deleteRecursively()
        val _ = folder.mkdirs()
        val safe = FileDownload.sanitizeFileName(name, fallback = "file")
        return File(folder, safe)
    }
}
