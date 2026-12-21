package persona.core.hub

import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.add
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import persona.core.contracts.api.SessionGitPull
import persona.core.contracts.GIT_REVIEW_FEATURE
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewTargetSpec
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.*
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.InternalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import kotlin.coroutines.coroutineContext
import kotlinx.serialization.SerializationException
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.json.decodeFromStream
import okhttp3.HttpUrl
import okhttp3.RequestBody
import okhttp3.Response
import okio.Buffer
import okio.BufferedSink
import okio.ForwardingSource
import okio.buffer
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.nio.file.AtomicMoveNotSupportedException
import java.nio.file.Files
import java.nio.file.StandardCopyOption
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

/** Uses the active pairing's authenticated route, including its certificate policy. */
class HubSessionFiles internal constructor(
    private val request: suspend (String) -> Response,
    private val decoding: CoroutineDispatcher = Dispatchers.Default,
    /** An unbuffered request, for bodies read as a stream (file/download). */
    private val stream: suspend (String) -> Response = request,
    /**
     * A request that waits longer than the client's 15 s read timeout (seconds given): file/convert and file/thumb
     * wait on the machine's LibreOffice, which takes longer than that on a cold start.
     */
    private val slow: suspend (String, Long) -> Response = { path, _ -> request(path) },
    /** A POST with a JSON body (git/pull); the hub waits up to 90 s on the machine for it. */
    private val post: suspend (String, String) -> Response = { _, _ -> throw UnsupportedOperationException("post") },
    /** The hub's features from its last hello. */
    private val features: () -> Set<String> = { emptySet() },
    /** A POST for files/rename, move, trash and restore: the hub gives the machine 2 minutes. */
    private val editPost: suspend (String, String) -> Response = post,
    /** File Range reads stay unbuffered until the response has proved its size and range. */
    private val range: suspend (String, Map<String, String>) -> SessionLogTail =
        { _, _ -> throw UnsupportedOperationException("log tail") },
    /** Unbuffered streaming download with an explicit read timeout ([DOWNLOAD_TIMEOUT_SECONDS]). */
    private val downloadStream: suspend (String, Long) -> Response = { path, _ -> stream(path) },
    private val readInline: suspend (String, InlineFileBudget) -> SessionFileContent = { path, budget ->
        stream(path).use { response -> withContext(decoding) { readInlineFile(response, budget) } }
    },
    /** A POST for long-running remote copy/zip operations: the hub waits up to 10 minutes (`hub/fileedit.go`). */
    private val longEditPost: suspend (String, String) -> Response = editPost,
    /** Streaming raw-body POST for `POST /api/v1/machines/{mid}/files?dest=dir` (`hub/upload.go`). */
    private val uploadPost: suspend (String, RequestBody) -> Response = { _, _ -> throw UnsupportedOperationException("upload") },
    /** A JSON POST with an explicit read timeout in seconds (git writes and PR operations). */
    private val postFor: suspend (String, String, Long) -> Response = { path, body, _ -> post(path, body) },
) : SessionFiles {
    constructor(connection: OkHttpHubConnection, decoding: CoroutineDispatcher = Dispatchers.Default) :
        this(
            { path -> connection.request(path, "GET", null) },
            decoding,
            { path -> connection.request(path, "GET", null, buffered = false, readTimeoutSeconds = DOWNLOAD_TIMEOUT_SECONDS) },
            { path, seconds -> connection.request(path, "GET", null, readTimeoutSeconds = seconds) },
            { path, body -> connection.request(path, "POST", body.toRequestBody(JSON), readTimeoutSeconds = 100) },
            { connection.serverFeatures.value },
            { path, body -> connection.request(path, "POST", body.toRequestBody(JSON), readTimeoutSeconds = EDIT_TIMEOUT_SECONDS) },
            { path, headers -> connection.consumeStream(path, headers, ::readSessionLogTail) },
            { path, seconds -> connection.request(path, "GET", null, buffered = false, readTimeoutSeconds = seconds) },
            { path, budget -> connection.consumeStream(path, emptyMap()) { readInlineFile(it, budget) } },
            { path, body -> connection.request(path, "POST", body.toRequestBody(JSON), readTimeoutSeconds = LONG_EDIT_TIMEOUT_SECONDS) },
            { path, body ->
                connection.request(
                    path = path,
                    method = "POST",
                    body = body,
                    readTimeoutSeconds = UPLOAD_TIMEOUT_SECONDS,
                    writeTimeoutSeconds = UPLOAD_TIMEOUT_SECONDS,
                )
            },
            { path, body, seconds -> connection.request(path, "POST", body.toRequestBody(JSON), readTimeoutSeconds = seconds) },
        )

    companion object {
        /** Aligns with iOS FileViewer's 120 s timeout for streaming file/download over slow links or large files. */
        const val DOWNLOAD_TIMEOUT_SECONDS = 120L
        /** Per-socket read/write idle timeout for streaming directory uploads (`POST …/files?dest=dir`, up to 2 GiB). */
        const val UPLOAD_TIMEOUT_SECONDS = 120L
        /** Past the hub's 2 minutes for file/convert (the node gives LibreOffice 90 s), as agent creation waits 130 s. */
        const val CONVERT_TIMEOUT_SECONDS = 130L
        /** Past the hub's 30 s for file/thumb (25 s at the node). */
        const val THUMB_TIMEOUT_SECONDS = 35L
        /** Past the hub's 2 minutes for a file change, as iOS waits 130 s for a trash or a restore. */
        const val EDIT_TIMEOUT_SECONDS = 130L
        /** Past the hub's 10 minutes for `files/copy` and `files/zip` (up to 2 GB, aligned with web `610_000 ms`). */
        const val LONG_EDIT_TIMEOUT_SECONDS = 610L
        /** Past the hub's 75 s node RPC budget for `git/review` (`server/internal/hub/gitreview.go`). */
        const val REVIEW_TIMEOUT_SECONDS = 80L
        /** Past the hub's 60 s node RPC budget for `file/archive` (`server/internal/hub/archive.go`). */
        const val ARCHIVE_LIST_TIMEOUT_SECONDS = 65L
        /** Past the hub's 30 s budget for `fs/find` (aligned with web `INDEX_TIMEOUT_MS = 30_000`). */
        const val FIND_TIMEOUT_SECONDS = 35L
        /** Past the hub's default 90 s proxy budget for `git/stage`, `git/switch`, and `git/stash`. */
        const val GIT_WRITE_TIMEOUT_SECONDS = 100L
        /** Past the hub's 5-minute budget for `git/commit` hooks (`server/internal/hub/git_routes.go`). */
        const val GIT_COMMIT_TIMEOUT_SECONDS = 310L
        /** Past the hub's 3-minute budget for `git/push` (`server/internal/hub/git_routes.go`). */
        const val GIT_PUSH_TIMEOUT_SECONDS = 190L
        /** Read timeout for `GET …/git/pr` (runs `gh pr view` and GraphQL review thread lookup on the node). */
        const val GIT_PR_TIMEOUT_SECONDS = 65L
        /** Past the hub's 2-minute budget for `git/pr` create (`server/internal/hub/git_routes.go`). */
        const val GIT_PR_CREATE_TIMEOUT_SECONDS = 130L
        /** Past the hub's 3-minute budget for `git/pr/merge` (`server/internal/hub/git_routes.go`). */
        const val GIT_PR_MERGE_TIMEOUT_SECONDS = 190L
        private const val STREAM_BUFFER_BYTES = 64 * 1024
    }

    override suspend fun directory(machineId: String, cwd: String, path: String) =
        get<SessionDirectory>(machineId, "fs", cwd, "path" to path)
    override suspend fun file(machineId: String, cwd: String, path: String) =
        get<SessionFileContent>(machineId, "file", cwd, "path" to path)
    override suspend fun filePreview(machineId: String, cwd: String, path: String) =
        get<SessionFileContent>(machineId, "file", cwd, "path" to path, "stream" to "1")
    override suspend fun boundedFile(machineId: String, cwd: String, path: String, budget: InlineFileBudget, preview: Boolean): SessionFileContent {
        require(machineId.isNotBlank() && cwd.isNotBlank())
        val url = if (preview) apiUrl(machineId, "file", cwd, "path" to path, "stream" to "1")
            else apiUrl(machineId, "file", cwd, "path" to path)
        return readInline(url, budget)
    }
    override suspend fun status(machineId: String, cwd: String) =
        get<SessionGitStatus>(machineId, "git/status", cwd)
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) =
        get<SessionGitDiff>(machineId, "git/diff", cwd, "path" to path, "staged" to if (staged) "1" else "0")
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int): SessionGitLog {
        require(skip >= 0 && limit in 1..100)
        return get(machineId, "git/log", cwd, "skip" to skip.toString(), "limit" to limit.toString())
    }
    override suspend fun show(machineId: String, cwd: String, hash: String) =
        get<SessionGitShow>(machineId, "git/show", cwd, "hash" to hash)
    override fun comparesVersions(machineId: String) = "git_blob" in features()
    override suspend fun blob(machineId: String, cwd: String, path: String, rev: String) =
        get<SessionGitBlob>(machineId, "git/blob", cwd, "path" to path, "rev" to rev)
    override fun reviewsChanges(machineId: String) = GIT_REVIEW_FEATURE in features()
    override suspend fun review(machineId: String, cwd: String, target: GitReviewTargetSpec): GitReview {
        val params = buildList {
            add("scope" to target.scope)
            target.base?.takeIf(String::isNotBlank)?.let { add("base" to it) }
            target.session?.takeIf(String::isNotBlank)?.let { add("session" to it) }
            target.target?.takeIf(String::isNotBlank)?.let { add("target" to it) }
            if (target.live) add("live" to "1")
            target.paths.forEach { path -> add("path" to path) }
        }
        return get(machineId, "git/review", cwd, *params.toTypedArray(), timeout = REVIEW_TIMEOUT_SECONDS)
    }

    override fun previewsArchives(machineId: String) = FILE_ARCHIVE_FEATURE in features()

    @OptIn(ExperimentalSerializationApi::class)
    override suspend fun archiveList(machineId: String, cwd: String, path: String): SessionArchiveListing {
        require(machineId.isNotBlank() && path.isNotBlank())
        val url = apiUrl(machineId, "file/archive", cwd, "path" to path)
        return slow(url, ARCHIVE_LIST_TIMEOUT_SECONDS).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(decoding) {
                try {
                    JsonCodec.decodeFromStream(SessionArchiveListing.serializer(), requireNotNull(response.body).byteStream())
                } catch (error: SerializationException) {
                    throw HubFailure(HubError.Protocol, retryable = false, cause = error)
                }
            }
        }
    }

    override suspend fun downloadArchiveEntry(
        machineId: String,
        cwd: String,
        path: String,
        entry: String,
        revision: String,
        into: File,
        inline: Boolean,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        require(machineId.isNotBlank() && path.isNotBlank() && entry.isNotBlank())
        val url = archiveEntryUrl(machineId, cwd, path, entry, revision, inline)
        return downloadStream(url, DOWNLOAD_TIMEOUT_SECONDS).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(Dispatchers.IO) {
                val _ = into.parentFile?.mkdirs()
                // A part file moved into place at the end, as `download` into a file does below.
                val part = File(into.path + ".part-" + System.nanoTime())
                try {
                    val n = part.outputStream().use { out ->
                        copyResponseBody(response, out, onProgress)
                    }
                    movePartIntoPlace(part, into)
                    n
                } finally {
                    val _ = part.delete()
                }
            }
        }
    }

    override suspend fun downloadArchiveEntry(
        machineId: String,
        cwd: String,
        path: String,
        entry: String,
        revision: String,
        into: OutputStream,
        inline: Boolean,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        require(machineId.isNotBlank() && path.isNotBlank() && entry.isNotBlank())
        val url = archiveEntryUrl(machineId, cwd, path, entry, revision, inline)
        return downloadStream(url, DOWNLOAD_TIMEOUT_SECONDS).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(Dispatchers.IO) {
                copyResponseBody(response, into, onProgress)
            }
        }
    }

    private fun archiveEntryUrl(
        machineId: String,
        cwd: String,
        path: String,
        entry: String,
        revision: String,
        inline: Boolean,
    ): String {
        val params = buildList {
            add("path" to path)
            add("entry" to entry)
            if (revision.isNotBlank()) add("revision" to revision)
            if (inline) add("inline" to "1")
        }
        return apiUrl(machineId, "file/archive/entry", cwd, *params.toTypedArray())
    }

    override suspend fun pull(machineId: String, cwd: String): SessionGitPull {
        require(machineId.isNotBlank() && cwd.isNotBlank())
        val path = HttpUrl.Builder().scheme("https").host("example.com")
            .addPathSegments("api/v1/machines").addPathSegment(machineId).addPathSegments("git/pull").build().encodedPath
        val body = buildJsonObject { put("cwd", cwd) }.toString()
        return post(path, body).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(decoding) {
                try { JsonCodec.decodeFromString<SessionGitPull>(requireNotNull(response.body).string()) }
                catch (error: SerializationException) { throw HubFailure(HubError.Protocol, retryable = false, cause = error) }
            }
        }
    }

    override fun writesGit(machineId: String) = GIT_WRITE_FEATURE in features()

    override suspend fun branches(machineId: String, cwd: String): SessionGitBranches =
        get(machineId, "git/branches", cwd)

    override suspend fun pullRequest(machineId: String, cwd: String): SessionGitPullRequestAnswer =
        get(machineId, "git/pr", cwd, timeout = GIT_PR_TIMEOUT_SECONDS)

    override suspend fun stage(
        machineId: String,
        cwd: String,
        paths: List<String>,
        unstage: Boolean,
    ): SessionGitWriteResult {
        require(machineId.isNotBlank() && cwd.isNotBlank() && paths.isNotEmpty() && paths.all(String::isNotBlank))
        return postGit(
            machineId = machineId,
            operation = "stage",
            timeoutSeconds = GIT_WRITE_TIMEOUT_SECONDS,
            body = buildJsonObject {
                put("cwd", cwd)
                putJsonArray("paths") { paths.forEach { add(it) } }
                if (unstage) put("unstage", true)
            },
        )
    }

    override suspend fun commit(machineId: String, cwd: String, message: String): SessionGitWriteResult {
        require(machineId.isNotBlank() && cwd.isNotBlank() && message.isNotBlank())
        return postGit(
            machineId = machineId,
            operation = "commit",
            timeoutSeconds = GIT_COMMIT_TIMEOUT_SECONDS,
            body = buildJsonObject {
                put("cwd", cwd)
                put("message", message)
            },
        )
    }

    override suspend fun push(machineId: String, cwd: String, setUpstream: Boolean): SessionGitWriteResult {
        require(machineId.isNotBlank() && cwd.isNotBlank())
        return postGit(
            machineId = machineId,
            operation = "push",
            timeoutSeconds = GIT_PUSH_TIMEOUT_SECONDS,
            body = buildJsonObject {
                put("cwd", cwd)
                if (setUpstream) put("set_upstream", true)
            },
        )
    }

    override suspend fun switchBranch(
        machineId: String,
        cwd: String,
        branch: String,
        create: Boolean,
        from: String?,
    ): SessionGitWriteResult {
        require(machineId.isNotBlank() && cwd.isNotBlank() && branch.isNotBlank())
        return postGit(
            machineId = machineId,
            operation = "switch",
            timeoutSeconds = GIT_WRITE_TIMEOUT_SECONDS,
            body = buildJsonObject {
                put("cwd", cwd)
                put("branch", branch)
                if (create) put("create", true)
                from?.takeIf(String::isNotBlank)?.let { put("from", it) }
            },
        )
    }

    override suspend fun stash(
        machineId: String,
        cwd: String,
        request: SessionGitStashRequest,
    ): SessionGitWriteResult {
        require(machineId.isNotBlank() && cwd.isNotBlank() && request.op != SessionGitStashOp.UNKNOWN)
        if (request.op in setOf(SessionGitStashOp.APPLY, SessionGitStashOp.POP, SessionGitStashOp.DROP)) {
            val idx = request.index
            require(idx != null && idx >= 0)
            require(!request.oid.isNullOrBlank())
        }
        return postGit(
            machineId = machineId,
            operation = "stash",
            timeoutSeconds = GIT_WRITE_TIMEOUT_SECONDS,
            body = buildJsonObject {
                put("cwd", cwd)
                put("op", request.op.wire)
                request.index?.let { put("index", it) }
                request.oid?.takeIf(String::isNotBlank)?.let { put("oid", it) }
                request.message?.takeIf(String::isNotBlank)?.let { put("message", it) }
                if (request.untracked) put("untracked", true)
            },
        )
    }

    override suspend fun createPullRequest(
        machineId: String,
        cwd: String,
        request: SessionGitPrCreateRequest,
    ): SessionGitPullRequestAnswer {
        require(machineId.isNotBlank() && cwd.isNotBlank() && request.title.isNotBlank())
        return postGit(
            machineId = machineId,
            operation = "pr",
            timeoutSeconds = GIT_PR_CREATE_TIMEOUT_SECONDS,
            body = buildJsonObject {
                put("cwd", cwd)
                put("title", request.title)
                put("body", request.body)
                request.base?.takeIf(String::isNotBlank)?.let { put("base", it) }
                if (request.draft) put("draft", true)
            },
        )
    }

    override suspend fun mergePullRequest(
        machineId: String,
        cwd: String,
        request: SessionGitPrMergeRequest,
    ): SessionGitPullRequestAnswer {
        require(machineId.isNotBlank() && cwd.isNotBlank() && request.number > 0)
        if (!request.autoOff) {
            val method = request.method
            require(method != null && method != SessionGitMergeMethod.UNKNOWN)
        }
        return postGit(
            machineId = machineId,
            operation = "pr/merge",
            timeoutSeconds = GIT_PR_MERGE_TIMEOUT_SECONDS,
            body = buildJsonObject {
                put("cwd", cwd)
                put("number", request.number)
                if (request.autoOff) {
                    put("auto_off", true)
                } else {
                    request.method?.let { put("method", it.wire) }
                    if (request.auto) put("auto", true)
                }
            },
        )
    }

    private suspend inline fun <reified T> postGit(
        machineId: String,
        operation: String,
        timeoutSeconds: Long,
        body: JsonObject,
    ): T {
        val path = HttpUrl.Builder().scheme("https").host("example.com")
            .addPathSegments("api/v1/machines").addPathSegment(machineId).addPathSegments("git/$operation").build().encodedPath
        return postFor(path, body.toString(), timeoutSeconds).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(decoding) {
                try { JsonCodec.decodeFromString<T>(requireNotNull(response.body).string()) }
                catch (error: SerializationException) { throw HubFailure(HubError.Protocol, retryable = false, cause = error) }
            }
        }
    }

    override fun editsFiles(machineId: String) = features().let { it.isEmpty() || "file_edit" in it }

    override suspend fun rename(machineId: String, cwd: String, path: String, name: String) =
        edit<SessionFilePath>(machineId, "rename", buildJsonObject { put("path", path); put("cwd", cwd); put("name", name) }).path

    override suspend fun move(machineId: String, cwd: String, path: String, directory: String, conflict: SessionMoveConflictPolicy?) =
        move(machineId, cwd, listOf(path), directory, conflict).singleOrNull()
            ?: throw HubFailure(HubError.Protocol, retryable = false)

    override suspend fun move(
        machineId: String,
        cwd: String,
        paths: List<String>,
        directory: String,
        conflict: SessionMoveConflictPolicy?,
    ): List<SessionMovedFile> {
        require(machineId.isNotBlank() && paths.isNotEmpty() && paths.all { it.isNotBlank() } && directory.isNotBlank())
        return edit<SessionMovedFiles>(machineId, "move", buildJsonObject {
            putJsonArray("paths") { paths.forEach { add(it) } }
            put("cwd", cwd)
            put("dir", directory)
            when (conflict) {
                SessionMoveConflictPolicy.KeepBoth -> put("conflict", "keep")
                SessionMoveConflictPolicy.Replace -> put("conflict", "replace")
                null -> Unit
            }
        }).moved
    }

    override suspend fun trash(machineId: String, cwd: String, paths: List<String>) =
        edit<SessionTrashedFiles>(machineId, "trash", buildJsonObject { putJsonArray("paths") { paths.forEach { add(it) } }; put("cwd", cwd) }).trashed

    override suspend fun restore(machineId: String, trashIds: List<String>) =
        edit<SessionRestoredFiles>(machineId, "restore", buildJsonObject { putJsonArray("trash_ids") { trashIds.forEach { add(it) } } })
            .restored.map { it.path }

    override fun copiesFiles(machineId: String) = FILE_COPY_FEATURE in features()

    override suspend fun copy(
        machineId: String,
        cwd: String,
        paths: List<String>,
        directory: String,
        conflict: SessionMoveConflictPolicy?,
        operationId: String?,
    ): List<SessionMovedFile> {
        require(machineId.isNotBlank() && paths.isNotEmpty() && paths.all { it.isNotBlank() } && directory.isNotBlank())
        operationId?.let { require(it.isNotBlank() && it.toByteArray(Charsets.UTF_8).size <= 128) }
        val fallbackName = paths.first().trimEnd('/').substringAfterLast('/').ifEmpty { paths.first() }
        val body = buildJsonObject {
            putJsonArray("paths") { paths.forEach { add(it) } }
            put("cwd", cwd)
            put("dir", directory)
            when (conflict) {
                SessionMoveConflictPolicy.KeepBoth -> put("conflict", "keep")
                SessionMoveConflictPolicy.Replace -> put("conflict", "replace")
                null -> Unit
            }
            operationId?.let { put("operation_id", it) }
        }
        return try {
            longEdit<SessionCopiedFiles>(machineId, "copy", body).copied
        } catch (failure: HubFailure) {
            throw mapFileWriteConflict(failure, fallbackName) ?: failure
        }
    }

    override fun zipsFiles(machineId: String) = FILE_ZIP_FEATURE in features()

    override suspend fun zip(
        machineId: String,
        cwd: String,
        paths: List<String>,
        name: String?,
        directory: String?,
        operationId: String?,
    ): SessionZippedFile {
        require(machineId.isNotBlank() && paths.isNotEmpty() && paths.all { it.isNotBlank() })
        operationId?.let { require(it.isNotBlank() && it.toByteArray(Charsets.UTF_8).size <= 128) }
        val body = buildJsonObject {
            putJsonArray("paths") { paths.forEach { add(it) } }
            put("cwd", cwd)
            directory?.takeIf(String::isNotBlank)?.let { put("dir", it) }
            name?.takeIf(String::isNotBlank)?.let { put("name", it) }
            operationId?.let { put("operation_id", it) }
        }
        return longEdit(machineId, "zip", body)
    }

    override suspend fun fileOperation(machineId: String, operationId: String): SessionFileOperation {
        require(machineId.isNotBlank() && operationId.isNotBlank())
        val path = HttpUrl.Builder().scheme("https").host("example.com")
            .addPathSegments("api/v1/machines")
            .addPathSegment(machineId)
            .addPathSegments("files/operations")
            .addPathSegment(operationId)
            .build().encodedPath
        return request(path).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(decoding) {
                try { JsonCodec.decodeFromString<SessionFileOperation>(requireNotNull(response.body).string()) }
                catch (error: SerializationException) { throw HubFailure(HubError.Protocol, retryable = false, cause = error) }
            }
        }
    }

    override fun createsFolders(machineId: String) = FILE_MKDIR_FEATURE in features()

    override fun uploadsFiles(machineId: String) = UPLOAD_DIR_FEATURE in features()

    @OptIn(InternalCoroutinesApi::class)
    override suspend fun upload(
        machineId: String,
        cwd: String,
        directory: String,
        name: String,
        contentLength: Long,
        openInput: () -> InputStream,
        conflict: SessionMoveConflictPolicy?,
        onProgress: (uploaded: Long, total: Long) -> Unit,
    ): SessionUploadedFile {
        require(machineId.isNotBlank() && directory.isNotBlank() && name.isNotBlank() && contentLength >= 0L)
        val urlBuilder = HttpUrl.Builder().scheme("https").host("example.com")
            .addPathSegments("api/v1/machines").addPathSegment(machineId).addPathSegments("files")
            .addQueryParameter("name", name)
            .addQueryParameter("dest", "dir")
            .addQueryParameter("dir", directory)
        if (cwd.isNotBlank()) urlBuilder.addQueryParameter("cwd", cwd)
        when (conflict) {
            SessionMoveConflictPolicy.KeepBoth -> urlBuilder.addQueryParameter("conflict", "keep")
            SessionMoveConflictPolicy.Replace -> urlBuilder.addQueryParameter("conflict", "replace")
            null -> Unit
        }
        val built = urlBuilder.build()
        val path = built.encodedPath + "?" + built.encodedQuery
        val cancelled = AtomicBoolean(false)
        val activeInput = AtomicReference<InputStream?>(null)
        val cancelRegistration = coroutineContext[Job]?.invokeOnCompletion(onCancelling = true) { cause ->
            if (cause != null) {
                cancelled.set(true)
                val _ = runCatching { activeInput.get()?.close() }
            }
        }
        val body = object : RequestBody() {
            override fun contentType() = OCTET_STREAM
            override fun contentLength() = contentLength
            override fun isOneShot() = true
            override fun writeTo(sink: BufferedSink) {
                if (cancelled.get()) throw IOException("Upload cancelled")
                val input = openInput()
                activeInput.set(input)
                try {
                    input.use { stream ->
                        val buffer = ByteArray(STREAM_BUFFER_BYTES)
                        var sent = 0L
                        onProgress(0L, contentLength)
                        while (sent < contentLength) {
                            if (cancelled.get()) throw IOException("Upload cancelled")
                            val maxRead = minOf(buffer.size.toLong(), contentLength - sent).toInt()
                            val read = stream.read(buffer, 0, maxRead)
                            if (read < 0) break
                            if (read == 0) continue
                            if (cancelled.get()) throw IOException("Upload cancelled")
                            sink.write(buffer, 0, read)
                            sink.flush()
                            sent += read
                            onProgress(sent, contentLength)
                        }
                        if (cancelled.get()) throw IOException("Upload cancelled")
                        if (sent != contentLength) {
                            throw IOException("Upload stream ended after $sent of $contentLength bytes")
                        }
                        sink.flush()
                    }
                } finally {
                    activeInput.compareAndSet(input, null)
                }
            }
        }
        return try {
            uploadPost(path, body).use { response ->
                if (!response.isSuccessful) throw HubFailure.from(response)
                withContext(decoding) {
                    try { JsonCodec.decodeFromString<SessionUploadedFile>(requireNotNull(response.body).string()) }
                    catch (error: SerializationException) { throw HubFailure(HubError.Protocol, retryable = false, cause = error) }
                }
            }
        } catch (failure: HubFailure) {
            coroutineContext.ensureActive()
            throw mapFileWriteConflict(failure, name) ?: failure
        } catch (error: IOException) {
            coroutineContext.ensureActive()
            throw error
        } catch (error: RuntimeException) {
            coroutineContext.ensureActive()
            throw error
        } finally {
            cancelRegistration?.dispose()
        }
    }

    override suspend fun makeFolder(machineId: String, cwd: String, directory: String, name: String): String {
        require(machineId.isNotBlank() && directory.isNotBlank() && name.isNotBlank())
        return editWithConflict<SessionFilePath>(
            machineId = machineId,
            operation = "mkdir",
            body = buildJsonObject {
                put("dir", directory)
                put("cwd", cwd)
                put("name", name)
            },
            fallbackName = name,
        ).path
    }

    override fun writesTextFiles(machineId: String) = FILE_WRITE_FEATURE in features()

    override suspend fun writeTextFile(
        machineId: String,
        cwd: String,
        path: String,
        text: String,
        options: SessionFileWriteOptions,
    ): SessionWrittenFile {
        require(machineId.isNotBlank() && path.isNotBlank())
        val fallbackName = path.trimEnd('/').substringAfterLast('/').ifEmpty { path }
        return editWithConflict(
            machineId = machineId,
            operation = "write",
            body = buildJsonObject {
                put("path", path)
                put("cwd", cwd)
                put("text", text)
                if (options.create) put("create", true)
                options.revision?.takeIf(String::isNotBlank)?.let { put("revision", it) }
                options.sha256?.takeIf(String::isNotBlank)?.let { put("sha256", it) }
                if (options.force) put("force", true)
            },
            fallbackName = fallbackName,
        )
    }

    private suspend inline fun <reified T> editWithConflict(
        machineId: String,
        operation: String,
        body: JsonObject,
        fallbackName: String,
    ): T {
        return try {
            edit(machineId, operation, body)
        } catch (failure: HubFailure) {
            throw mapFileWriteConflict(failure, fallbackName) ?: failure
        }
    }

    /** `POST …/files/{rename,move,trash,restore}` with [body]; the hub passes on the node's answer or refusal. */
    private suspend inline fun <reified T> edit(machineId: String, operation: String, body: JsonObject): T =
        postFileEdit(machineId, operation, body, editPost)

    /** `POST …/files/{copy,zip}` with [body] and the 10-minute hub timeout. */
    private suspend inline fun <reified T> longEdit(machineId: String, operation: String, body: JsonObject): T =
        postFileEdit(machineId, operation, body, longEditPost)

    private suspend inline fun <reified T> postFileEdit(
        machineId: String,
        operation: String,
        body: JsonObject,
        sender: suspend (String, String) -> Response,
    ): T {
        require(machineId.isNotBlank())
        val path = HttpUrl.Builder().scheme("https").host("example.com")
            .addPathSegments("api/v1/machines").addPathSegment(machineId).addPathSegments("files/$operation").build().encodedPath
        return sender(path, body.toString()).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(decoding) {
                try { JsonCodec.decodeFromString<T>(requireNotNull(response.body).string()) }
                catch (error: SerializationException) { throw HubFailure(HubError.Protocol, retryable = false, cause = error) }
            }
        }
    }

    override suspend fun stat(machineId: String, cwd: String, paths: List<String>) =
        get<SessionPathStats>(machineId, "stat", cwd, "paths" to paths.joinToString("\n"))

    override fun readsFileInfo(machineId: String) = features().let { it.isEmpty() || FILE_INFO_FEATURE in it }

    override suspend fun fileInfo(machineId: String, cwd: String, path: String): SessionPathStat {
        require(machineId.isNotBlank() && path.isNotBlank())
        val url = apiUrl(machineId, "stat", cwd, "path" to path, "detail" to "1")
        val stats = request(url).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(decoding) {
                try { JsonCodec.decodeFromString<SessionPathStats>(requireNotNull(response.body).string()) }
                catch (error: SerializationException) { throw HubFailure(HubError.Protocol, retryable = false, cause = error) }
            }
        }
        return stats.stats.firstOrNull() ?: throw HubFailure(HubError.Protocol, retryable = false)
    }

    override fun changesPermissions(machineId: String) = FILE_CHMOD_FEATURE in features()

    override suspend fun chmod(machineId: String, cwd: String, path: String, mode: Int): SessionFileChmodResult {
        require(machineId.isNotBlank() && path.isNotBlank() && mode in 0..MAX_CHMOD_MODE)
        return edit(
            machineId = machineId,
            operation = "chmod",
            body = buildJsonObject {
                put("path", path)
                put("cwd", cwd)
                put("mode", mode)
            },
        )
    }

    override suspend fun findFiles(machineId: String, directory: String, limit: Int?): SessionFileFindResult {
        require(machineId.isNotBlank() && directory.isNotBlank())
        limit?.let { require(it > 0) }
        val params = buildList {
            if (limit != null) add("limit" to limit.toString())
        }
        val url = apiUrl(machineId, "fs/find", directory, *params.toTypedArray())
        return slow(url, FIND_TIMEOUT_SECONDS).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(decoding) {
                try { JsonCodec.decodeFromString<SessionFileFindResult>(requireNotNull(response.body).string()) }
                catch (error: SerializationException) { throw HubFailure(HubError.Protocol, retryable = false, cause = error) }
            }
        }
    }

    override suspend fun convertToPdf(machineId: String, cwd: String, path: String) =
        get<SessionConvertedFile>(machineId, "file/convert", cwd, "path" to path, "to" to "pdf", timeout = CONVERT_TIMEOUT_SECONDS)

    override suspend fun thumbnail(machineId: String, cwd: String, path: String, size: Int): ByteArray? {
        require(machineId.isNotBlank() && cwd.isNotBlank())
        val url = apiUrl(machineId, "file/thumb", cwd, "path" to path, "size" to size.coerceIn(32, 1024).toString())
        // The connection throws for any status but 2xx: 404 (`no_thumbnail`) is the machine saying it cannot draw
        // this file, the row keeps its icon; anything else stays an error the caller may try again.
        val response = try { slow(url, THUMB_TIMEOUT_SECONDS) } catch (failure: HubFailure) {
            if (failure.status == 404 || failure.code == "no_thumbnail") return null
            throw failure
        }
        return response.use {
            if (!it.isSuccessful) {
                val failure = HubFailure.from(it)
                if (failure.status == 404 || failure.code == "no_thumbnail") return null
                throw failure
            }
            val type = it.header("Content-Type").orEmpty()
            if (!type.startsWith("image/")) throw HubFailure(HubError.Protocol, retryable = false)
            withContext(Dispatchers.IO) { requireNotNull(it.body).bytes() }
        }
    }

    override suspend fun download(machineId: String, cwd: String, path: String, into: File): Long =
        download(machineId, cwd, path, into) { _, _ -> }

    override suspend fun download(
        machineId: String,
        cwd: String,
        path: String,
        into: File,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        require(machineId.isNotBlank() && cwd.isNotBlank())
        val url = apiUrl(machineId, "file/download", cwd, "path" to path)
        return downloadStream(url, DOWNLOAD_TIMEOUT_SECONDS).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(Dispatchers.IO) {
                val _ = into.parentFile?.mkdirs()
                // A part file moved into place at the end: a download cut short never passes for the whole file, and
                // the file already there stays until the new one is complete.
                // Its own part name: two pages fetching one file don't write into each other.
                val part = File(into.path + ".part-" + System.nanoTime())
                try {
                    val n = part.outputStream().use { out ->
                        copyResponseBody(response, out, onProgress)
                    }
                    movePartIntoPlace(part, into)
                    n
                } finally {
                    val _ = part.delete()
                }
            }
        }
    }

    override suspend fun download(
        machineId: String,
        cwd: String,
        path: String,
        into: OutputStream,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        require(machineId.isNotBlank() && cwd.isNotBlank())
        val url = apiUrl(machineId, "file/download", cwd, "path" to path)
        return downloadStream(url, DOWNLOAD_TIMEOUT_SECONDS).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(Dispatchers.IO) {
                copyResponseBody(response, into, onProgress)
            }
        }
    }

    @OptIn(InternalCoroutinesApi::class)
    private suspend fun copyResponseBody(
        response: Response,
        out: OutputStream,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        val body = requireNotNull(response.body)
        val total = body.contentLength()
        // Closing the response as soon as the job enters Cancelling unblocks a stalled socket read immediately
        // instead of waiting out DOWNLOAD_TIMEOUT_SECONDS.
        val cancelRegistration = coroutineContext[Job]?.invokeOnCompletion(onCancelling = true) { cause ->
            if (cause != null) {
                val _ = runCatching { response.close() }
            }
        }
        try {
            return body.byteStream().use { input ->
                val buffer = ByteArray(STREAM_BUFFER_BYTES)
                var n = 0L
                onProgress(0L, total)
                while (true) {
                    // Leaving the page or tapping Cancel stops the download between chunks, not at the end of the file.
                    coroutineContext.ensureActive()
                    val read = try {
                        input.read(buffer)
                    } catch (e: IOException) {
                        coroutineContext.ensureActive()
                        throw e
                    } catch (e: RuntimeException) {
                        coroutineContext.ensureActive()
                        throw e
                    }
                    if (read < 0) break
                    coroutineContext.ensureActive()
                    out.write(buffer, 0, read)
                    n += read
                    onProgress(n, total)
                }
                coroutineContext.ensureActive()
                out.flush()
                n
            }
        } finally {
            cancelRegistration?.dispose()
        }
    }

    override suspend fun readLogTail(machineId: String, cwd: String, path: String, manager: String?): SessionLogTail {
        require(machineId.isNotBlank() && cwd.isNotBlank() && path.isNotBlank())
        // An empty pin also overrides the caller's ambient manager. The HTTP client omits it on the wire.
        val owner = manager?.takeUnless(String::isBlank).orEmpty()
        val url = apiUrl(machineId, "file/download", cwd, "path" to path, ManagerQuery to owner)
        return range(url, mapOf("Range" to "bytes=-$LOG_TAIL_BYTES", "Cache-Control" to "no-store"))
    }

    private fun apiUrl(machineId: String, operation: String, cwd: String, vararg query: Pair<String, String>): String {
        // The placeholder origin is discarded; only encoded path and query reach the connection.
        val url = HttpUrl.Builder().scheme("https").host("example.com")
            .addPathSegments("api/v1/machines").addPathSegment(machineId).addPathSegments(operation)
            .addQueryParameter("cwd", cwd).apply { query.forEach { (key, value) -> addQueryParameter(key, value) } }.build()
        return url.encodedPath + "?" + url.encodedQuery
    }

    private suspend inline fun <reified T> get(
        machineId: String, operation: String, cwd: String, vararg query: Pair<String, String>, timeout: Long? = null,
    ): T {
        require(machineId.isNotBlank() && cwd.isNotBlank())
        val url = apiUrl(machineId, operation, cwd, *query)
        return (if (timeout != null) slow(url, timeout) else request(url)).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            withContext(decoding) {
                try { JsonCodec.decodeFromString<T>(requireNotNull(response.body).string()) }
                catch (error: SerializationException) { throw HubFailure(HubError.Protocol, retryable = false, cause = error) }
            }
        }
    }
}

private val JSON = "application/json".toMediaType()
private val OCTET_STREAM = "application/octet-stream".toMediaType()

/**
 * Moves a finished download's [part] file onto [into], replacing a file already there on every host. `File.renameTo`
 * leaves an existing target alone on Windows and fails there (#32437), while Linux and Android replace it. The move is
 * atomic where the file system can do that, so a reader sees the old file or the whole new one, never a mix.
 */
private fun movePartIntoPlace(part: File, into: File) {
    try {
        Files.move(part.toPath(), into.toPath(), StandardCopyOption.REPLACE_EXISTING, StandardCopyOption.ATOMIC_MOVE)
    } catch (_: AtomicMoveNotSupportedException) {
        Files.move(part.toPath(), into.toPath(), StandardCopyOption.REPLACE_EXISTING)
    }
}

private fun mapFileWriteConflict(failure: HubFailure, fallbackName: String): Exception? {
    if (failure.status != 409) return null
    return when (failure.code) {
        "exists" -> {
            val name = parseConflictField(failure.body, "name") ?: fallbackName
            SessionFileExistsException(name = name, message = failure.message, cause = failure)
        }
        "file_changed" -> {
            val revision = parseConflictField(failure.body, "revision")
            val mtime = parseConflictField(failure.body, "mtime")
            SessionFileChangedException(revision = revision, mtime = mtime, message = failure.message, cause = failure)
        }
        else -> null
    }
}

private fun parseConflictField(body: String?, key: String): String? {
    if (body.isNullOrBlank()) return null
    val obj = runCatching { JsonCodec.parseToJsonElement(body).jsonObject }.getOrNull() ?: return null
    val direct = obj[key]?.jsonPrimitive?.contentOrNull?.takeIf { it.isNotBlank() }
    if (direct != null) return direct
    val nested = (obj["data"] as? JsonObject)?.get(key)?.jsonPrimitive?.contentOrNull?.takeIf { it.isNotBlank() }
    return nested
}

@OptIn(ExperimentalSerializationApi::class)
private fun readInlineFile(response: Response, budget: InlineFileBudget): SessionFileContent {
    if (!response.isSuccessful) throw HubFailure.from(response)
    val body = requireNotNull(response.body)
    if (body.contentLength() > budget.maxResponseBytes) throw InlineFileTooLarge()
    var remaining = budget.maxResponseBytes
    val limited = object : ForwardingSource(body.source()) {
        override fun read(sink: Buffer, byteCount: Long): Long {
            val count = super.read(sink, minOf(byteCount, remaining + 1))
            if (count > 0) remaining -= count
            if (remaining < 0) throw InlineFileTooLarge()
            return count
        }
    }
    return limited.buffer().inputStream().use { input ->
        try {
            budget.check(JsonCodec.decodeFromStream(SessionFileContent.serializer(), input))
        } catch (error: SerializationException) {
            if (remaining < 0) throw InlineFileTooLarge()
            throw HubFailure(HubError.Protocol, retryable = false, cause = error)
        }
    }
}
