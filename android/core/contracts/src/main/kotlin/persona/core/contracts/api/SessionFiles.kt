package persona.core.contracts.api

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewTargetSpec
import java.io.File
import java.io.InputStream
import java.io.OutputStream

class InlineFileTooLarge : Exception()

class InlineFileBudget(val maxBytes: Int, metadataBytes: Int = 16 * 1024) {
    init { require(maxBytes >= 0 && metadataBytes >= 0) }
    val maxEncodedChars = (maxBytes + 2L) / 3 * 4
    val maxResponseBytes = maxEncodedChars + metadataBytes

    fun check(content: SessionFileContent): SessionFileContent {
        if ((content.data?.length ?: 0) > maxEncodedChars) throw InlineFileTooLarge()
        return content
    }

    companion object {
        val MarkdownImage = InlineFileBudget(20 shl 20)
    }
}

/** Hub hello capability announcing read-only archive directory listing and single-entry streaming. */
const val FILE_ARCHIVE_FEATURE = "file_archive"

/** Hub hello capability announcing folder creation (`POST /api/v1/machines/{mid}/files/mkdir`). */
const val FILE_MKDIR_FEATURE = "file_mkdir"

/** Hub hello capability announcing text file creation and revision-safe writes (`POST /api/v1/machines/{mid}/files/write`). */
const val FILE_WRITE_FEATURE = "file_write"

/** Hub hello capability announcing remote file copy and duplicate (`POST /api/v1/machines/{mid}/files/copy`). */
const val FILE_COPY_FEATURE = "file_copy"

/** Hub hello capability announcing remote ZIP compression and multi-item/folder ZIP download (`POST /api/v1/machines/{mid}/files/zip`). */
const val FILE_ZIP_FEATURE = "file_zip"

/** Hub hello capability announcing detailed `GET /api/v1/machines/{mid}/stat?detail=1` and symlink listing fields. */
const val FILE_INFO_FEATURE = "file_info"

/** Hub hello capability announcing directory file uploads (`POST /api/v1/machines/{mid}/files?dest=dir`). */
const val UPLOAD_DIR_FEATURE = "upload_dir"

/** Hub hello capability announcing remote Unix permission updates (`POST /api/v1/machines/{mid}/files/chmod`). */
const val FILE_CHMOD_FEATURE = "file_chmod"

/** Maximum directory upload size enforced by hub and node (`proto.MaxDirUploadBytes`, 2 GiB). */
const val MAX_DIR_UPLOAD_BYTES = 2L shl 30

/** Maximum Unix permission bitmask accepted by `files/chmod` (`0..0777`; setuid/setgid/sticky are rejected). */
const val MAX_CHMOD_MODE = 0x1FF

/** Maximum text file size opened in the inline editor (1 MiB, matching web and iOS). */
const val MAX_TEXT_EDIT_BYTES = 1L shl 20

/** Default single-entry decompressed streaming ceiling enforced by the node (50 MiB). */
const val ARCHIVE_DEFAULT_MAX_ENTRY_BYTES = 50L shl 20

/** Access to the machine hosting a session: reads and file changes where the hub offers them. */
interface SessionFiles {
    suspend fun directory(machineId: String, cwd: String, path: String): SessionDirectory
    suspend fun file(machineId: String, cwd: String, path: String): SessionFileContent
    /**
     * [file] for the viewer, asked with `stream=1` (hub feature `file_stream`, web `fileURL`, iOS `fetchBytes`): a
     * picture, PDF, video, audio or Office file comes described ([SessionFileContent.stream], no `data`) and its bytes
     * from [download]. An older hub ignores the flag and sends the base64 as before; transports without it read [file].
     */
    suspend fun filePreview(machineId: String, cwd: String, path: String): SessionFileContent = file(machineId, cwd, path)
    suspend fun boundedFile(machineId: String, cwd: String, path: String, budget: InlineFileBudget, preview: Boolean): SessionFileContent =
        budget.check(if (preview) filePreview(machineId, cwd, path) else file(machineId, cwd, path))
    suspend fun status(machineId: String, cwd: String): SessionGitStatus
    suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean): SessionGitDiff
    suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int = 50): SessionGitLog
    suspend fun show(machineId: String, cwd: String, hash: String): SessionGitShow
    /**
     * Which of the paths a conversation names are there on the machine (`GET …/stat`, relative ones in [cwd]): the
     * chat links only those. A source that cannot say throws, and the paths stay plain text.
     */
    suspend fun stat(machineId: String, cwd: String, paths: List<String>): SessionPathStats =
        throw UnsupportedOperationException("stat")
    /** Whether [fileInfo] returns detailed metadata (`file_info` capability; an unknown feature list offers it). */
    fun readsFileInfo(machineId: String): Boolean = false
    /**
     * `GET /api/v1/machines/{mid}/stat?path=<path>&cwd=<cwd>&detail=1` (docs/protocol/protocol.md "File details and links"):
     * returns detailed metadata (permissions, owner, group, timestamps, item counts, symlink target/real path) for one entry.
     */
    suspend fun fileInfo(machineId: String, cwd: String, path: String): SessionPathStat =
        throw UnsupportedOperationException("fileInfo")
    /** Whether [chmod] works for [machineId] (its hub's `file_chmod` capability). */
    fun changesPermissions(machineId: String): Boolean = false
    /**
     * `POST /api/v1/machines/{mid}/files/chmod` (docs/protocol/protocol.md "Changing files"):
     * updates permission bits [mode] (`0..0777`) for [path] and returns the applied mode.
     * Windows computers answer `409 unsupported`; non-writable paths answer `409 read_only`.
     */
    suspend fun chmod(machineId: String, cwd: String, path: String, mode: Int): SessionFileChmodResult =
        throw UnsupportedOperationException("chmod")
    /**
     * `GET /api/v1/machines/{mid}/fs/find?cwd=<directory>[&limit=<limit>]`:
     * lists file paths relative to [directory] for name search under the shown folder.
     */
    suspend fun findFiles(machineId: String, directory: String, limit: Int? = null): SessionFileFindResult =
        throw UnsupportedOperationException("findFiles")
    /**
     * A file's whole bytes (file/download, not capped at the 2 MB of [file]) written to [into]; the byte count.
     * Transports that can't stream say so with [UnsupportedOperationException].
     */
    suspend fun download(machineId: String, cwd: String, path: String, into: File): Long =
        throw UnsupportedOperationException("download")

    /**
     * [download] with [onProgress] (`downloaded` bytes written so far, `total` bytes from `Content-Length` or `-1` when
     * unknown). Transports that only implement the four-argument [download] fall back to it and report at the end.
     */
    suspend fun download(
        machineId: String,
        cwd: String,
        path: String,
        into: File,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long = download(machineId, cwd, path, into).also { onProgress(it, it) }

    /**
     * Streams a file's whole bytes (`file/download`) directly into [into] without buffering the file in memory,
     * reporting `(downloaded, total)` as chunks arrive (`total` is `-1` when the response carries no length).
     */
    suspend fun download(
        machineId: String,
        cwd: String,
        path: String,
        into: OutputStream,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): Long = withContext(Dispatchers.IO) {
        val temp = File.createTempFile("persona-download-", ".part")
        try {
            val total = download(machineId, cwd, path, temp)
            temp.inputStream().use { input ->
                val buffer = ByteArray(64 * 1024)
                var written = 0L
                onProgress(0L, total)
                while (true) {
                    currentCoroutineContext().ensureActive()
                    val read = input.read(buffer)
                    if (read < 0) break
                    currentCoroutineContext().ensureActive()
                    into.write(buffer, 0, read)
                    written += read
                    onProgress(written, total)
                }
                into.flush()
                written
            }
        } finally {
            val _ = temp.delete()
        }
    }
    /** The authenticated file stream's bounded text suffix for a background command's live output. */
    suspend fun readLogTail(machineId: String, cwd: String, path: String, manager: String?): SessionLogTail =
        throw UnsupportedOperationException("log tail")
    /** Whether [blob] works for [machineId] (its hub's `git_blob` feature): the Git page compares documents and pictures. */
    fun comparesVersions(machineId: String): Boolean = false
    /**
     * A file as it is in [rev] (`HEAD`, `INDEX`, a commit or`hash^`), [path] relative to the repository's root
     * (`GET …/git/blob`): where the node put it, read with [download] or [file]; `missing` when that version has no
     * such file.
     */
    suspend fun blob(machineId: String, cwd: String, path: String, rev: String): SessionGitBlob =
        throw UnsupportedOperationException("blob")
    /**
     * A picture of the file at most [size] px on its long side (`GET …/file/thumb`, the first page of a document, a
     * frame of a video); null when the machine cannot draw it (404 `no_thumbnail`). Older transports throw.
     */
    suspend fun thumbnail(machineId: String, cwd: String, path: String, size: Int): ByteArray? =
        throw UnsupportedOperationException("thumbnail")
    /**
     * The file as a PDF the machine's LibreOffice writes (`GET …/file/convert?to=pdf`): where it is on the machine, read
     * then like any file. A machine without LibreOffice answers 404 `no_converter`.
     */
    suspend fun convertToPdf(machineId: String, cwd: String, path: String): SessionConvertedFile =
        throw UnsupportedOperationException("convert")
    /**
     * `POST …/git/pull`: a fast-forward pull of the working tree's branch from its upstream (docs/protocol/protocol.md); the
     * hub refuses a diverged branch, local changes, no upstream or a failed sign-in, with its reason.
     */
    suspend fun pull(machineId: String, cwd: String): SessionGitPull = throw UnsupportedOperationException("pull")
    /** Whether Git panel writes and branch PR operations work for [machineId] (its hub's `git_write` capability). */
    fun writesGit(machineId: String): Boolean = false
    /** `GET /api/v1/machines/{mid}/git/branches?cwd=`: local branches followed by remote-only branches, newest first. */
    suspend fun branches(machineId: String, cwd: String): SessionGitBranches =
        throw UnsupportedOperationException("branches")
    /** `GET /api/v1/machines/{mid}/git/pr?cwd=`: the current branch's pull request, checks, and unresolved review threads. */
    suspend fun pullRequest(machineId: String, cwd: String): SessionGitPullRequestAnswer =
        throw UnsupportedOperationException("pullRequest")
    /** `POST /api/v1/machines/{mid}/git/stage`: stages [paths] (`git add`) or unstages them (`git restore --staged`). */
    suspend fun stage(machineId: String, cwd: String, paths: List<String>, unstage: Boolean = false): SessionGitWriteResult =
        throw UnsupportedOperationException("stage")
    /** `POST /api/v1/machines/{mid}/git/commit`: commits staged changes with [message] (hub waits up to 5 minutes). */
    suspend fun commit(machineId: String, cwd: String, message: String): SessionGitWriteResult =
        throw UnsupportedOperationException("commit")
    /** `POST /api/v1/machines/{mid}/git/push`: pushes the current branch without forcing (hub waits up to 3 minutes). */
    suspend fun push(machineId: String, cwd: String, setUpstream: Boolean = false): SessionGitWriteResult =
        throw UnsupportedOperationException("push")
    /** `POST /api/v1/machines/{mid}/git/switch`: switches to [branch] or creates it from [from] (empty = HEAD). */
    suspend fun switchBranch(
        machineId: String,
        cwd: String,
        branch: String,
        create: Boolean = false,
        from: String? = null,
    ): SessionGitWriteResult = throw UnsupportedOperationException("switchBranch")
    /** `POST /api/v1/machines/{mid}/git/stash`: lists, pushes, applies, pops, or drops stash entries. */
    suspend fun stash(machineId: String, cwd: String, request: SessionGitStashRequest): SessionGitWriteResult =
        throw UnsupportedOperationException("stash")
    /** `POST /api/v1/machines/{mid}/git/pr`: opens a pull request for the current pushed branch (hub waits up to 2 minutes). */
    suspend fun createPullRequest(
        machineId: String,
        cwd: String,
        request: SessionGitPrCreateRequest,
    ): SessionGitPullRequestAnswer = throw UnsupportedOperationException("createPullRequest")
    /** `POST /api/v1/machines/{mid}/git/pr/merge`: merges a pull request or toggles auto-merge (hub waits up to 3 minutes). */
    suspend fun mergePullRequest(
        machineId: String,
        cwd: String,
        request: SessionGitPrMergeRequest,
    ): SessionGitPullRequestAnswer = throw UnsupportedOperationException("mergePullRequest")
    /**
     * Whether [rename], [move], [trash] and [restore] work for [machineId] (its hub's `file_edit` feature). An unknown feature list
     * (an older hub's reply) offers them and lets the answer tell, as iOS `FolderEdits.available`.
     */
    fun editsFiles(machineId: String): Boolean = false
    /**
     * `POST …/files/rename` (docs/protocol/protocol.md "Changing files"): [path] (as in a listing) renamed to [name] in its
     * folder; the new path, in the form [path] used. The machine refuses outside the home (409 `read_only`) and a name
     * already taken (409 `exists`).
     */
    suspend fun rename(machineId: String, cwd: String, path: String, name: String): String = throw UnsupportedOperationException("rename")
    /**
     * `POST …/files/move`: one [path] into [directory]. A null [conflict] leaves both items in place on 409 `exists`.
     * The other policies are for a retry after the user chooses how to handle that conflict.
     */
    suspend fun move(machineId: String, cwd: String, path: String, directory: String, conflict: SessionMoveConflictPolicy? = null): SessionMovedFile =
        throw UnsupportedOperationException("move")
    /**
     * `POST …/files/move`: one or more [paths] into [directory]. Without [conflict], any taken destination name refuses
     * the whole move with `409 exists` before anything moves.
     */
    suspend fun move(
        machineId: String,
        cwd: String,
        paths: List<String>,
        directory: String,
        conflict: SessionMoveConflictPolicy? = null,
    ): List<SessionMovedFile> = paths.map { move(machineId, cwd, it, directory, conflict) }
    /** `POST …/files/trash`: [paths] to the machine's trash, each with the id [restore] takes to put it back. */
    suspend fun trash(machineId: String, cwd: String, paths: List<String>): List<SessionTrashedFile> =
        throw UnsupportedOperationException("trash")
    /** `POST …/files/restore` (Undo): what [trash] took put back where it was; the paths it is at again. */
    suspend fun restore(machineId: String, trashIds: List<String>): List<String> = throw UnsupportedOperationException("restore")
    /** Whether [copy] works for [machineId] (its hub's `file_copy` capability). */
    fun copiesFiles(machineId: String): Boolean = false
    /**
     * `POST …/files/copy` (docs/protocol/protocol.md "Changing files"): copies [paths] into [directory].
     * A null [conflict] refuses the whole copy on `409 exists` ([SessionFileExistsException]);
     * [SessionMoveConflictPolicy.KeepBoth] auto-numbers collisions (also used for Duplicate into the same folder),
     * and [SessionMoveConflictPolicy.Replace] moves an existing file to the computer's Trash before copying.
     * Cancelling the calling coroutine cancels the HTTP request and propagates cancellation to the node.
     */
    suspend fun copy(
        machineId: String,
        cwd: String,
        paths: List<String>,
        directory: String,
        conflict: SessionMoveConflictPolicy? = null,
        operationId: String? = null,
    ): List<SessionMovedFile> = throw UnsupportedOperationException("copy")
    /** Whether [zip] works for [machineId] (its hub's `file_zip` capability). */
    fun zipsFiles(machineId: String): Boolean = false
    /**
     * `POST …/files/zip` (docs/protocol/protocol.md "Changing files"): zips [paths] into [directory] as [name],
     * or when [directory] is null into a temporary node archive for [download]. Cancelling the calling coroutine
     * cancels the HTTP request and propagates cancellation to the node.
     */
    suspend fun zip(
        machineId: String,
        cwd: String,
        paths: List<String>,
        name: String? = null,
        directory: String? = null,
        operationId: String? = null,
    ): SessionZippedFile = throw UnsupportedOperationException("zip")
    /**
     * `GET …/files/operations/{oid}` (docs/protocol/protocol.md "Changing files"): polls progress for an in-flight
     * or recently settled copy or zip operation. The original POST remains authoritative for completion and errors.
     */
    suspend fun fileOperation(machineId: String, operationId: String): SessionFileOperation =
        throw UnsupportedOperationException("fileOperation")
    /** Whether [makeFolder] works for [machineId] (its hub's `file_mkdir` capability). */
    fun createsFolders(machineId: String): Boolean = false
    /** Whether [upload] into a browsed folder works for [machineId] (its hub's `upload_dir` capability). */
    fun uploadsFiles(machineId: String): Boolean = false
    /**
     * `POST /api/v1/machines/{mid}/files?name=<name>&dest=dir&dir=<directory>[&cwd=<cwd>][&conflict=replace|keep]`
     * (docs/protocol/protocol.md "Changing files"): streams [contentLength] bytes from [openInput] into [directory]
     * without buffering the file in memory, reporting `(uploaded, total)` as chunks are written.
     *
     * Without [conflict], a taken destination name refuses with `409 exists` ([SessionFileExistsException]) before
     * bytes are written; retry with [SessionMoveConflictPolicy.Replace] or [SessionMoveConflictPolicy.KeepBoth].
     * Cancelling the calling coroutine cancels the HTTP call and aborts the partial file on the node.
     */
    suspend fun upload(
        machineId: String,
        cwd: String,
        directory: String,
        name: String,
        contentLength: Long,
        openInput: () -> InputStream,
        conflict: SessionMoveConflictPolicy? = null,
        onProgress: (uploaded: Long, total: Long) -> Unit = { _, _ -> },
    ): SessionUploadedFile = throw UnsupportedOperationException("upload")
    /**
     * `POST …/files/mkdir` (docs/protocol/protocol.md "Changing files"): creates folder [name] inside [directory]
     * and returns its path. Throws [SessionFileExistsException] on `409 exists`.
     */
    suspend fun makeFolder(machineId: String, cwd: String, directory: String, name: String): String =
        throw UnsupportedOperationException("makeFolder")
    /** Whether [writeTextFile] works for [machineId] (its hub's `file_write` capability). */
    fun writesTextFiles(machineId: String): Boolean = false
    /**
     * `POST …/files/write` (docs/protocol/protocol.md "Changing files"): creates a new text file (`options.create`)
     * or replaces an existing one only while it still matches `options.revision` / `options.sha256` (unless
     * `options.force`). Throws [SessionFileExistsException] on `409 exists` and [SessionFileChangedException] on
     * `409 file_changed`.
     */
    suspend fun writeTextFile(
        machineId: String,
        cwd: String,
        path: String,
        text: String,
        options: SessionFileWriteOptions = SessionFileWriteOptions(),
    ): SessionWrittenFile = throw UnsupportedOperationException("writeTextFile")
    /** Whether [review] works for [machineId] (its hub's `git_review` feature): Compare Runs and Branch review. */
    fun reviewsChanges(machineId: String): Boolean = false
    /**
     * `GET /api/v1/machines/{id}/git/review` (docs/web/review.md, #151): every file changed in [target]'s scope
     * (`uncommitted`, `branch`, `commit`, `turn`), with its hunks.
     */
    suspend fun review(machineId: String, cwd: String, target: GitReviewTargetSpec = GitReviewTargetSpec()): GitReview =
        throw UnsupportedOperationException("review")

    /** Whether [archiveList] and [downloadArchiveEntry] work for [machineId] (its hub's `file_archive` capability). */
    fun previewsArchives(machineId: String): Boolean = false

    /**
     * Lists entries inside an archive on the computer without extracting it to disk
     * (`GET /api/v1/machines/{mid}/file/archive?path=...&cwd=...`).
     */
    suspend fun archiveList(machineId: String, cwd: String, path: String): SessionArchiveListing =
        throw UnsupportedOperationException("archive list")

    /**
     * Streams one archive entry's bytes (`GET /api/v1/machines/{mid}/file/archive/entry`) into [into],
     * returning the written byte count.
     */
    suspend fun downloadArchiveEntry(
        machineId: String,
        cwd: String,
        path: String,
        entry: String,
        revision: String,
        into: File,
        inline: Boolean = false,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): Long = throw UnsupportedOperationException("archive entry")

    /**
     * Streams one archive entry's bytes (`GET /api/v1/machines/{mid}/file/archive/entry`) directly into [into].
     */
    suspend fun downloadArchiveEntry(
        machineId: String,
        cwd: String,
        path: String,
        entry: String,
        revision: String,
        into: OutputStream,
        inline: Boolean = false,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): Long = withContext(Dispatchers.IO) {
        val temp = File.createTempFile("persona-archive-entry-", ".part")
        try {
            val total = downloadArchiveEntry(machineId, cwd, path, entry, revision, temp, inline)
            temp.inputStream().use { input ->
                val buffer = ByteArray(64 * 1024)
                var written = 0L
                onProgress(0L, total)
                while (true) {
                    currentCoroutineContext().ensureActive()
                    val read = input.read(buffer)
                    if (read < 0) break
                    currentCoroutineContext().ensureActive()
                    into.write(buffer, 0, read)
                    written += read
                    onProgress(written, total)
                }
                into.flush()
                written
            }
        } finally {
            val _ = temp.delete()
        }
    }
}

/** `POST …/files/rename` and each of `…/files/restore`'s answers: where the file is now. */
data class SessionLogTail(val text: String, val suffix: Boolean)

@Serializable data class SessionFilePath(val path: String)

enum class SessionMoveConflictPolicy { KeepBoth, Replace }

/** Where the item came from and where it landed, including any numbered name chosen by the node. */
@Serializable data class SessionMovedFile(val from: String, val to: String)

@Serializable data class SessionMovedFiles(val moved: List<SessionMovedFile> = emptyList())

@Serializable data class SessionCopiedFiles(val copied: List<SessionMovedFile> = emptyList())

/** Answer of `POST /api/v1/machines/{mid}/files/zip`: the archive created in a folder or temporary download area. */
@Serializable data class SessionZippedFile(
    val path: String,
    val name: String = "",
    val size: Long = 0,
    val files: Int = 0,
)

/** Answer of `GET /api/v1/machines/{mid}/files/operations/{oid}` (`proto.FileOperation`). */
@Serializable data class SessionFileOperation(
    val id: String,
    val kind: String = "",
    val state: String = "",
    @SerialName("files_done") val filesDone: Int = 0,
    @SerialName("files_total") val filesTotal: Int = 0,
    @SerialName("bytes_done") val bytesDone: Long = 0,
    @SerialName("bytes_total") val bytesTotal: Long = 0,
) {
    val running: Boolean get() = state == "running"
    val done: Boolean get() = state == "done"
    val failed: Boolean get() = state == "failed"
    val cancelled: Boolean get() = state == "cancelled"
}

/** One path `POST …/files/trash` moved to the machine's trash, and the opaque id that puts it back. */
@Serializable data class SessionTrashedFile(val path: String, @SerialName("trash_id") val trashId: String)

@Serializable data class SessionTrashedFiles(val trashed: List<SessionTrashedFile> = emptyList())

@Serializable data class SessionRestoredFiles(val restored: List<SessionFilePath> = emptyList())

/** Options for `POST /api/v1/machines/{mid}/files/write`. */
data class SessionFileWriteOptions(
    val create: Boolean = false,
    val revision: String? = null,
    val sha256: String? = null,
    val force: Boolean = false,
)

/** Answer of `POST /api/v1/machines/{mid}/files?dest=dir` (`proto.UploadedFile`). */
@Serializable data class SessionUploadedFile(
    val path: String,
    val name: String = "",
    val size: Long = 0,
)

/** Answer of `POST /api/v1/machines/{mid}/files/write`: the file's new metadata for subsequent revision checks. */
@Serializable data class SessionWrittenFile(
    val path: String,
    val size: Long = 0,
    val revision: String = "",
    val mtime: String? = null,
    val sha256: String? = null,
)

/** Refusal from `files/mkdir` or `files/write` when a target path already exists (`409 exists`). */
class SessionFileExistsException(
    val name: String,
    message: String? = null,
    cause: Throwable? = null,
) : Exception(message ?: name, cause)

/** Refusal from `files/write` when the file changed on the machine since it was opened (`409 file_changed`). */
class SessionFileChangedException(
    val revision: String? = null,
    val mtime: String? = null,
    message: String? = null,
    cause: Throwable? = null,
) : Exception(message ?: "file_changed", cause)

/** `GET /api/v1/machines/{id}/git/blob`: the version's copy in the node's cache, or `missing`. */
@Serializable data class SessionGitBlob(val path: String? = null, val size: Long = 0, val missing: Boolean = false)

/** `GET /api/v1/machines/{id}/file/convert`: the converted file, an absolute path on the machine. */
@Serializable data class SessionConvertedFile(val path: String, val size: Long = 0, val mime: String = "")

/** What a pull did: the repository's status after it, and whether it brought anything. */
@Serializable data class SessionGitPull(val status: SessionGitStatus, val updated: Boolean = false)

/** `GET /api/v1/machines/{id}/stat`: each path as asked, `file`, `dir`, `link`, `denied` or `missing`, plus optional `detail=1` metadata. */
@Serializable data class SessionPathStats(val stats: List<SessionPathStat> = emptyList())

@Serializable data class SessionPathStat(
    val path: String,
    val kind: String = "missing",
    val size: Long = 0,
    val mode: Int? = null,
    val owner: String? = null,
    val group: String? = null,
    val mtime: String? = null,
    val ctime: String? = null,
    val birthtime: String? = null,
    val items: Int? = null,
    @SerialName("items_more") val itemsMore: Boolean = false,
    val symlink: Boolean = false,
    @SerialName("link_target") val linkTarget: String? = null,
    @SerialName("link_real") val linkReal: String? = null,
    @SerialName("link_broken") val linkBroken: Boolean = false,
    val mime: String? = null,
) {
    /** Whether the node populated `detail=1` fields rather than a legacy `{path, kind, size}` answer. */
    val detailed: Boolean
        get() = mode != null || owner != null || group != null || mtime != null || ctime != null ||
            birthtime != null || items != null || symlink || mime != null
}

/** Answer of `GET /api/v1/machines/{mid}/fs/find`: file paths relative to [cwd]. */
@Serializable data class SessionFileFindResult(
    val cwd: String = "",
    val files: List<String> = emptyList(),
    val truncated: Boolean = false,
    val source: String = "",
)

/** Answer of `POST /api/v1/machines/{mid}/files/chmod`: the path and resulting Unix mode bits. */
@Serializable data class SessionFileChmodResult(
    val path: String = "",
    val mode: Int = 0,
)

@Serializable data class SessionDirectory(
    val path: String,
    val entries: List<SessionFileEntry> = emptyList(),
    val truncated: Boolean = false,
)

@Serializable data class SessionFileEntry(
    val name: String,
    val dir: Boolean = false,
    val symlink: Boolean = false,
    val size: Long = 0,
    val mtime: String? = null,
    @SerialName("link_target") val linkTarget: String? = null,
    @SerialName("link_broken") val linkBroken: Boolean = false,
)

@Serializable data class SessionFileContent(
    val path: String,
    val name: String,
    val size: Long = 0,
    val mime: String? = null,
    val text: String? = null,
    val data: String? = null,
    val truncated: Boolean = false,
    @SerialName("is_dir") val isDir: Boolean = false,
    val entries: List<String> = emptyList(),
    /** Asked with stream=1 and binary: no [data], the bytes come from file/download. */
    val stream: Boolean = false,
    /** The hub's name for this version of the file (size and modification time); null from an older hub. */
    val revision: String? = null,
)

@Serializable data class SessionGitFile(
    val path: String,
    @SerialName("orig_path") val originalPath: String? = null,
    val index: String = ".",
    val worktree: String = ".",
    val added: Int = 0,
    val deleted: Int = 0,
    val binary: Boolean = false,
) {
    val untracked get() = index == "?"
    val conflicted get() = index == "U" || worktree == "U" || index + worktree in setOf("AA", "DD")
    val staged get() = !untracked && index !in listOf(".", " ", "")
    val unstaged get() = untracked || worktree !in listOf(".", " ", "")
    val letter get() = when { conflicted -> "!"; untracked -> "U"; staged -> index; else -> worktree }
}

@Serializable data class SessionGitCommit(
    val hash: String,
    val short: String = "",
    val subject: String = "",
    val body: String? = null,
    val author: String = "",
    val date: String? = null,
    val refs: String? = null,
)

@Serializable data class SessionGitStatus(
    @SerialName("is_repo") val isRepo: Boolean,
    val root: String? = null,
    val branch: String? = null,
    val head: SessionGitCommit? = null,
    val upstream: String? = null,
    val ahead: Int = 0,
    val behind: Int = 0,
    val stashes: Int = 0,
    val files: List<SessionGitFile> = emptyList(),
    val commits: List<SessionGitCommit> = emptyList(),
    /** The upstream was deleted on the remote (a merged pull request's branch): ahead and behind are 0 and mean nothing. */
    val gone: Boolean = false,
)

@Serializable data class SessionGitDiff(val path: String = "", val diff: String = "", val truncated: Boolean = false)
@Serializable data class SessionGitLog(val commits: List<SessionGitCommit> = emptyList())
@Serializable data class SessionGitShow(
    val commit: SessionGitCommit,
    val files: List<SessionGitFile> = emptyList(),
    val diff: String = "",
    val truncated: Boolean = false,
)

/** One entry inside an archive (`proto.ArchiveEntry`). [path] is display-only and never used to write directly to disk. */
@Serializable data class SessionArchiveEntry(
    val path: String,
    val name: String = "",
    @SerialName("is_dir") val isDir: Boolean = false,
    val size: Long = 0,
    @SerialName("size_known") val sizeKnown: Boolean = false,
    @SerialName("compressed_size") val compressedSize: Long? = null,
    val mtime: String? = null,
    val encrypted: Boolean = false,
    val symlink: Boolean = false,
    @SerialName("link_target") val linkTarget: String? = null,
    val mime: String? = null,
)

/** Answer of `GET /api/v1/machines/{mid}/file/archive` (`proto.ArchiveListResponse`). */
@Serializable data class SessionArchiveListing(
    val path: String,
    val name: String = "",
    val format: String = "",
    val size: Long = 0,
    val revision: String = "",
    val entries: List<SessionArchiveEntry> = emptyList(),
    @SerialName("total_entries") val totalEntries: Int = 0,
    @SerialName("unsafe_entries") val unsafeEntries: Int = 0,
    @SerialName("max_entry_bytes") val maxEntryBytes: Long = 0,
)
