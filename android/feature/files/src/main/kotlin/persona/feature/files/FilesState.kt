package persona.feature.files

import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewFile
import persona.core.contracts.GitReviewScopeKind
import persona.core.contracts.GitReviewTargetSpec
import persona.core.contracts.api.*
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.hub.HubFailure
import java.io.File
import java.io.InputStream
import java.util.UUID
import java.util.concurrent.atomic.AtomicLong
import kotlin.coroutines.coroutineContext

enum class FilesPane { Files, Git }

/** The file on disk, in a [FileSelection.Compare]. */
const val WORKTREE = "WORKTREE"

/** A page shown over the browser. Pages stack: a commit's file opens over the commit, a linked file over its README. */
sealed interface FileSelection {
    /** [line] (1-based): opened from a message's `path:12`, the text scrolls to that line and marks it. */
    data class File(val path: String, val line: Int? = null, val startEditing: Boolean = false) : FileSelection
    data class Diff(val file: SessionGitFile, val staged: Boolean) : FileSelection
    data class Commit(val hash: String) : FileSelection
    /** One file of a commit: its part of the commit's diff (the commit is read once and kept). */
    data class CommitFile(val hash: String, val file: SessionGitFile) : FileSelection
    /**
     * A document's or picture's two versions side by side (#2805): [path] and [beforePath] (a rename's old name)
     * relative to the repository's root; [before] / [after] are `HEAD`, `INDEX`, a commit, `hash^` or `WORKTREE`
     * (the file on disk). [deleted]: gone from the working tree, so there is no new version to read.
     */
    data class Compare(val path: String, val beforePath: String, val before: String, val after: String, val deleted: Boolean = false,
        /** The working-tree change it shows a half of; null for a commit's file. */
        val change: SessionGitFile? = null) : FileSelection {
        /** Staged and changed again: the page switches between Unstaged and Staged, as the text diff does. */
        val bothHalves: Boolean get() = change?.let { it.staged && it.unstaged } == true
        val staged: Boolean get() = before == "HEAD" && after == "INDEX"
    }
    /** One readable file inside an archive opened over the archive directory tree. */
    data class ArchiveEntry(
        val archivePath: String,
        val archiveName: String,
        val entryPath: String,
        val entryName: String,
        val size: Long,
        val sizeKnown: Boolean,
        val mime: String?,
        val revision: String,
    ) : FileSelection
    /** Session line-level code review page (`GET …/git/review`). */
    data class Review(val initialScope: GitReviewScopeKind = GitReviewScopeKind.UNCOMMITTED) : FileSelection
    /** Branch list, switch, and branch creation page (`GET …/git/branches`, `POST …/git/switch`). */
    data object Branches : FileSelection
    /** Stash creation and management page (`POST …/git/stash`). */
    data object Stashes : FileSelection
    /** Current branch pull request details, checks, threads, and merge page (`GET …/git/pr`, `POST …/git/pr/merge`). */
    data object PullRequest : FileSelection
    /** Create pull request page for the current pushed branch (`POST …/git/pr`). */
    data object CreatePullRequest : FileSelection
}

/** UI state of an open archive tree, retained across single-entry previews so Back preserves expansion, filter, and scroll. */
data class ArchiveBrowserState(
    val path: String,
    val loading: Boolean = true,
    val listing: SessionArchiveListing? = null,
    val tree: ArchiveTree? = null,
    val expanded: Set<String> = emptySet(),
    val filter: String = "",
    val visibleRows: List<Int> = emptyList(),
    val scrollIndex: Int = 0,
    val scrollOffset: Int = 0,
    val problem: ArchiveProblem? = null,
) {
    val filtering: Boolean get() = filter.isNotBlank()
    val hasFolders: Boolean get() = (tree?.folders ?: 0) > 0
    val allExpanded: Boolean get() = hasFolders && expanded.size >= (tree?.folders ?: 0)
    val offersFilter: Boolean get() = (listing?.entries?.size ?: 0) > ARCHIVE_FILTER_THRESHOLD || filter.isNotEmpty()
}

/** One version of a compared file: its revision and where it is on the machine; no [path]: not in that version. */
data class CompareSide(val rev: String, val path: String?)

data class CompareSides(val before: CompareSide, val after: CompareSide)

data class FilesState(
    /** The top of the breadcrumb: the session's folder, or above it once the user went up. Absolute once listed. */
    val root: String = "",
    /** The folder the browser shows. */
    val here: String = "",
    val directory: SessionDirectory? = null,
    val directoryLoading: Boolean = false,
    val directoryError: String? = null,
    val git: SessionGitStatus? = null,
    val gitLoading: Boolean = false,
    val gitError: Boolean = false,
    val older: List<SessionGitCommit> = emptyList(),
    val moreLoading: Boolean = false,
    val moreError: Boolean = false,
    val noMore: Boolean = false,
    /** A fast-forward pull is running ("Pulling"): the button is off and status / history loads wait for it. */
    val pulling: Boolean = false,
    /** The last pull's line under the branch: brought new commits / already up to date, or the hub's reason. */
    val pullMessage: String? = null,
    val pullFailed: Boolean = false,
    val stack: List<FileSelection> = emptyList(),
    /** The pages were opened straight from the conversation (a path in a message): back returns there. */
    val direct: Boolean = false,
    val content: SessionFileContent? = null,
    val diff: SessionGitDiff? = null,
    val commit: SessionGitShow? = null,
    /** The two versions of the file a [FileSelection.Compare] shows, once both are found. */
    val compare: CompareSides? = null,
    /** Open archive tree state when the active [FileSelection.File] is inspected via `file_archive`. */
    val archive: ArchiveBrowserState? = null,
    val previewError: String? = null,
    /** Folder browser back/forward history (#5827). */
    val backStack: List<String> = emptyList(),
    val forwardStack: List<String> = emptyList(),
    /** Entry name temporarily highlighted after Show in Files or Go to real location. */
    val highlightedName: String? = null,
    /** Active Find-by-name state under [here]. */
    val findState: FileFindState = FileFindState.Idle,
    /** Key of an in-flight Git write operation (prevents duplicate submissions). */
    val gitWriteBusy: String? = null,
    /** Last Git write refusal shown in a dialog with conflict files and git output. */
    val gitWriteRefusal: GitWriteRefusal? = null,
    /** Loaded local and remote branches for the Branches page. */
    val branches: SessionGitBranches? = null,
    val branchesLoading: Boolean = false,
    val branchesError: String? = null,
    /** Loaded stash entries for the Stashes page. */
    val stashes: List<SessionGitStashEntry>? = null,
    val stashesLoading: Boolean = false,
    val stashesError: String? = null,
    /** Current branch's pull request state (`GET …/git/pr`). */
    val prAnswer: SessionGitPullRequestAnswer? = null,
    val prLoading: Boolean = false,
    val prError: String? = null,
    val prErrorCode: SessionGitWriteErrorCode? = null,
    /** Session line-level code review state (`GET …/git/review`). */
    val reviewState: ReviewDraftState = ReviewDraftState(),
) {
    val selection: FileSelection? get() = stack.lastOrNull()
    /** The browser is in a folder below its top: back goes up a level before it leaves. */
    val belowRoot: Boolean get() = here.isNotEmpty() && here.trimEnd('/') != root.trimEnd('/')
    val crumbs: List<Pair<String, String>> get() = FilesPaths.crumbs(root, here)
    /** The folder above the browser's, if any: the ⋯ menu's "Parent folder", which may go above the session's folder. */
    val parent: String? get() = FilesPaths.parent(here)
    val canGoBack: Boolean get() = backStack.isNotEmpty()
    val canGoForward: Boolean get() = forwardStack.isNotEmpty()
}

/** Owned by the session pane; leaving it cancels its coroutine scope. */
class FilesController(
    private val api: SessionFiles,
    private val machineId: String,
    val cwd: String,
    private val scope: CoroutineScope,
    /** Why a load failed, in words for the page (the hub's message when the machine said why). */
    private val describe: (Throwable) -> String = { it.message.orEmpty() },
    /** A pull's success line: "Pulled the latest code" when it brought commits, "Already up to date" otherwise. */
    private val pulled: (updated: Boolean) -> String = { if (it) "updated" else "up to date" },
    /** The hub connection: coming back online reads again what failed while it was away. */
    private val connection: StateFlow<ConnectionState>? = null,
    /** Background dispatcher for building and filtering large archive trees off the main thread. */
    private val computeDispatcher: CoroutineDispatcher = Dispatchers.Default,
    /** IO dispatcher for spooling unknown-length upload streams off the main thread. */
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
    /** Polling interval for `GET …/files/operations/{oid}` during long remote copy/zip calls. */
    private val operationPollIntervalMs: Long = 250L,
    /** Debounce before scoring a Find-by-name query. */
    private val findDebounceMs: Long = 120L,
    /** Message shown when an older node lacks `GET …/fs/find`. */
    private val findUnsupported: () -> String = { "find unsupported" },
    /** Active session identifier used for `turn` and `session` code-review scopes. */
    val sessionId: String = "",
    /** Classifies Git write/PR failures (including 403, old-hub 404/405/501, and 409 conflict files). */
    private val parseRefusal: (Throwable) -> GitWriteRefusal = { error ->
        GitWriteRefusal(GitWriteRefusalKind.OTHER, detail = describe(error))
    },
) {
    private val mutable = MutableStateFlow(FilesState(root = cwd, here = cwd))
    val state = mutable.asStateFlow()
    private var directoryJob: Job? = null
    private var gitJob: Job? = null
    private var previewJob: Job? = null
    private var archiveFilterJob: Job? = null
    private var findJob: Job? = null
    private var highlightJob: Job? = null
    private var moreJob: Job? = null
    private var gitWriteJob: Job? = null
    private var branchesJob: Job? = null
    private var prJob: Job? = null
    private var reviewJob: Job? = null
    private var watcher: Job? = null
    private var directoryGeneration = 0
    private var gitGeneration = 0
    private var previewGeneration = 0
    private var archiveFilterGeneration = 0
    private var findGeneration = 0
    private var branchesGeneration = 0
    private var prGeneration = 0
    private var reviewGeneration = 0
    private var lastPrFingerprint: String? = null
    private data class CachedFindIndex(val entries: List<FileFindHit>, val truncated: Boolean, val cachedAtMs: Long)
    private val findIndexes = LinkedHashMap<String, CachedFindIndex>()
    /** Folders already listed: going back up shows them at once while they refresh. */
    private val listings = LinkedHashMap<String, SessionDirectory>()
    /** Files shown lately: back to a page under the one on top (a README under the file it links) shows it at once. */
    private val contents = object : LinkedHashMap<String, SessionFileContent>(4, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, SessionFileContent>?) = size > 4
    }
    /** Archive tree states retained so returning from a single-entry preview restores expansion, filter, and scroll. */
    private val archives = object : LinkedHashMap<String, ArchiveBrowserState>(4, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, ArchiveBrowserState>?) = size > 4
    }
    /** Archive paths that fell back to whole-archive download on an older hub or node (`409 node_outdated` / plain `404`). */
    private val archiveFallbacks = LinkedHashSet<String>()
    /** `git show` by hash: a commit's files open their part of the diff without asking again. */
    private val shows = object : LinkedHashMap<String, SessionGitShow>(8, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, SessionGitShow>?) = size > 8
    }

    /**
     * The first load. With [initialPath] (a path from the conversation: absolute, "~…", or relative to the session's
     * folder) a file opens straight away and back returns to the conversation; a folder (a trailing slash, or the hub
     * saying it is one) opens in the browser as its top. [initialLine] opens a file at that line (iOS `goTo(line)`).
     */
    fun start(initialPath: String? = null, initialLine: Int? = null) {
        if (watcher == null) connection?.let { states ->
            // Best effort: a StateFlow can fold a quick drop and return into one Online, and nothing is retried then.
            watcher = scope.launch {
                var was = states.value
                states.collect { now ->
                    if (now == ConnectionState.Online && was != ConnectionState.Online) recover()
                    was = now
                }
            }
        }
        refreshGit()
        val asked = initialPath?.trim()?.takeIf { it.isNotEmpty() }
        when {
            asked == null -> directory()
            FilesPaths.namesDirectory(asked) -> browse(FilesPaths.resolve(asked, cwd), top = true)
            else -> {
                mutable.update { it.copy(direct = true) }
                preview(FileSelection.File(FilesPaths.resolve(asked, cwd), initialLine?.takeIf { it > 0 }))
            }
        }
    }

    /** Lists [path] (the folder shown by default); keeps showing what was there before while it reloads. */
    fun directory(path: String = state.value.here) {
        directoryJob?.cancel()
        val generation = ++directoryGeneration
        mutable.update {
            it.copy(here = path, directory = listings[path], directoryError = null, directoryLoading = true)
        }
        directoryJob = scope.launch {
            try {
                val result = api.directory(machineId, cwd, path)
                if (generation != directoryGeneration) return@launch
                listings[path] = result
                if (result.path.isNotEmpty()) listings[result.path] = result
                mutable.update {
                    // The hub answers with the folder it read ("~" expanded, "a/../b" cleaned): the breadcrumb follows.
                    val resolved = result.path.ifEmpty { path }
                    it.copy(directory = result, directoryLoading = false, here = resolved,
                        root = if (it.root == path) resolved else it.root)
                }
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) {
                if (generation == directoryGeneration) mutable.update { it.copy(directoryLoading = false, directoryError = describe(error)) }
            }
        }
    }

    /**
     * Back online: reads again whatever failed or is still on its way (the folder, Git's status or its older history,
     * the page on top), so a dropped network does not leave the page on its error until the user taps "Retry". A read
     * started while offline may still fail after this, so it is started again too. A pull is not run again.
     */
    private fun recover() {
        val now = state.value
        if (now.directoryError != null || now.directoryLoading) directory()
        if (now.gitError || now.gitLoading) refreshGit()
        else if (now.moreError || now.moreLoading) { moreJob?.cancel(); mutable.update { it.copy(moreLoading = false) }; more() }
        // A page already shown (a comparison too) stays as it is: only one that failed or is still on its way is read again.
        val archiveMissing = now.archive?.let { it.loading || it.problem?.retryable == true } == true
        if (now.stack.isNotEmpty() && ((now.content == null && now.diff == null && now.commit == null && now.compare == null && now.archive == null) || archiveMissing)) reload()
    }

    /** Into a folder: below the top it extends the breadcrumb; anywhere else it becomes the top. */
    fun open(path: String) = navigateTo(path)

    /** Navigates to [path], recording the previous folder on the browser back stack and clearing forward history. */
    fun navigateTo(path: String) {
        val target = path.trim()
        if (target.isEmpty()) return
        val current = state.value.here
        val same = current.isNotEmpty() && FilesPaths.normalize(current) == FilesPaths.normalize(target)
        if (!same && current.isNotEmpty()) {
            mutable.update {
                val updatedBack = (it.backStack + current).takeLast(FilesNavPaths.HISTORY_LIMIT)
                it.copy(backStack = updatedBack, forwardStack = emptyList(), findState = FileFindState.Idle)
            }
        } else {
            mutable.update { it.copy(findState = FileFindState.Idle) }
        }
        findJob?.cancel()
        browse(target, top = !FilesPaths.isWithin(target, state.value.root))
    }

    /** Browser Back across visited folders (#5827). */
    fun goBack() {
        val now = state.value
        val previous = now.backStack.lastOrNull() ?: return
        findJob?.cancel()
        mutable.update {
            it.copy(
                backStack = it.backStack.dropLast(1),
                forwardStack = (it.forwardStack + it.here).takeLast(FilesNavPaths.HISTORY_LIMIT),
                findState = FileFindState.Idle,
            )
        }
        browse(previous, top = !FilesPaths.isWithin(previous, now.root))
    }

    /** Browser Forward across visited folders (#5827). */
    fun goForward() {
        val now = state.value
        val next = now.forwardStack.lastOrNull() ?: return
        findJob?.cancel()
        mutable.update {
            it.copy(
                backStack = (it.backStack + it.here).takeLast(FilesNavPaths.HISTORY_LIMIT),
                forwardStack = it.forwardStack.dropLast(1),
                findState = FileFindState.Idle,
            )
        }
        browse(next, top = !FilesPaths.isWithin(next, now.root))
    }

    /** Jumps to [home] (or `~` when unknown) in the browser history. */
    fun goHome(home: String?) {
        val target = home?.trim()?.takeIf { it.isNotEmpty() } ?: "~"
        navigateTo(target)
    }

    /**
     * Reveals [targetPath] in the file browser (#5826, #5827): closes any open preview, opens a folder directly or
     * opens a file's parent folder and temporarily highlights its row.
     */
    fun showInFiles(targetPath: String, isDir: Boolean = false) {
        val clean = targetPath.trim()
        if (clean.isEmpty()) return
        if (isDir) {
            highlightJob?.cancel()
            mutable.update { it.copy(highlightedName = null) }
            navigateTo(clean)
            return
        }
        val folder = FilesPaths.parent(clean) ?: "/"
        val entryName = FilesPaths.name(clean)
        highlightJob?.cancel()
        navigateTo(folder)
        mutable.update { it.copy(highlightedName = entryName) }
        highlightJob = scope.launch {
            delay(2_500L)
            mutable.update { if (it.highlightedName == entryName) it.copy(highlightedName = null) else it }
        }
    }

    private fun browse(path: String, top: Boolean) {
        mutable.update {
            it.copy(root = if (top) path else it.root, stack = emptyList(), direct = false,
                content = null, diff = null, commit = null, compare = null, archive = null, previewError = null)
        }
        previewJob?.cancel()
        archiveFilterJob?.cancel()
        directory(path)
    }

    /** One level up: records current folder in back history and moves the breadcrumb's top up as needed. */
    fun up() {
        val now = state.value
        val parent = now.parent ?: return
        navigateTo(parent)
    }

    fun refreshGit() {
        if (state.value.pulling) return
        gitJob?.cancel()
        moreJob?.cancel()
        val generation = ++gitGeneration
        mutable.update { it.copy(gitLoading = true, gitError = false, moreLoading = false, moreError = false) }
        gitJob = scope.launch {
            try {
                val result = api.status(machineId, cwd)
                if (generation == gitGeneration) {
                    mutable.update {
                        it.copy(git = result, gitLoading = false, older = emptyList(), noMore = result.commits.size < 30)
                    }
                    maybeRefreshPullRequest(result)
                }
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (_: Exception) {
                if (generation == gitGeneration) mutable.update { it.copy(gitLoading = false, gitError = true) }
            }
        }
    }

    fun more() {
        val snapshot = state.value
        if (snapshot.moreLoading || snapshot.noMore || snapshot.gitLoading || snapshot.pulling || snapshot.git == null) return
        val generation = gitGeneration
        mutable.update { it.copy(moreLoading = true, moreError = false) }
        moreJob = scope.launch {
            try {
                val result = api.log(machineId, cwd, snapshot.git.commits.size + snapshot.older.size)
                if (generation == gitGeneration) mutable.update {
                    val known = snapshot.git.commits.map { commit -> commit.hash }.toSet()
                    it.copy(older = (it.older + result.commits).distinctBy { commit -> commit.hash }.filterNot { commit -> commit.hash in known },
                        moreLoading = false, noMore = result.commits.size < 50)
                }
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (_: Exception) {
                if (generation == gitGeneration) mutable.update { it.copy(moreLoading = false, moreError = true) }
            }
        }
    }

    /**
     * `git pull --ff-only` on the machine (iOS GitPullModel): the returned status replaces the shown one and the history
     * starts over; on a refusal (diverged, local changes, no upstream) the hub's reason shows and the status is read again.
     */
    fun pull() {
        val snapshot = state.value
        if (snapshot.pulling || snapshot.git?.upstream == null || snapshot.git.gone || snapshot.git.branch == null) return
        // A status or log read in flight would land after the pull and show the branch as it was.
        gitJob?.cancel()
        moreJob?.cancel()
        val generation = ++gitGeneration
        mutable.update { it.copy(pulling = true, pullMessage = null, pullFailed = false, gitLoading = false, moreLoading = false) }
        gitJob = scope.launch {
            try {
                val result = api.pull(machineId, cwd)
                if (generation == gitGeneration) {
                    mutable.update {
                        it.copy(pulling = false, pullMessage = pulled(result.updated), git = result.status, gitError = false,
                            older = emptyList(), moreError = false, noMore = result.status.commits.size < 30)
                    }
                    maybeRefreshPullRequest(result.status)
                }
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) {
                if (generation != gitGeneration) return@launch
                mutable.update { it.copy(pulling = false, pullMessage = describe(error), pullFailed = true) }
                refreshGit()
            }
        }
    }

    /** Shows [selection] as the only page over the browser; null closes the pages. */
    fun preview(selection: FileSelection?) = show(listOfNotNull(selection))

    /** Opens [selection] over the page shown now. */
    fun push(selection: FileSelection) = show(state.value.stack + selection)

    /** Reloads the page shown now. */
    fun reload() = show(state.value.stack, fresh = true)

    /** A file's whole bytes into [into] (audio plays from a local copy); see [SessionFiles.download]. */
    suspend fun download(path: String, into: java.io.File): Long = api.download(machineId, cwd, path, into)

    /** Streams [path]'s whole bytes into [into], reporting `(downloaded, total)` as chunks arrive. */
    suspend fun download(
        path: String,
        into: java.io.OutputStream,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): Long = api.download(machineId, cwd, path, into, onProgress)

    /** Whether this machine's hub advertises `file_archive` for archive tree inspection and entry streaming. */
    val previewsArchives: Boolean get() = api.previewsArchives(machineId)

    /** Streams a single entry out of [archivePath] into [into]. */
    suspend fun downloadArchiveEntry(
        archivePath: String,
        entryPath: String,
        revision: String,
        into: java.io.File,
        inline: Boolean = false,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): Long = api.downloadArchiveEntry(machineId, cwd, archivePath, entryPath, revision, into, inline, onProgress)

    /** Streams a single entry out of [archivePath] directly into [into]. */
    suspend fun downloadArchiveEntry(
        archivePath: String,
        entryPath: String,
        revision: String,
        into: java.io.OutputStream,
        onProgress: (downloaded: Long, total: Long) -> Unit = { _, _ -> },
    ): Long = api.downloadArchiveEntry(machineId, cwd, archivePath, entryPath, revision, into, false, onProgress)

    /** Opens a readable [node] from the current archive listing as a pushed single-entry preview page. */
    internal fun openArchiveEntry(node: ArchiveTreeNode) {
        val currentArchive = state.value.archive ?: return
        val listing = currentArchive.listing ?: return
        if (node.isDir || ArchiveEntryBlock.of(node, listing.maxEntryBytes) != null) return
        val archivePath = listing.path.ifBlank { currentArchive.path }
        val archiveName = listing.name.ifBlank { FilesPaths.name(archivePath) }
        push(
            FileSelection.ArchiveEntry(
                archivePath = archivePath,
                archiveName = archiveName,
                entryPath = node.path,
                entryName = node.name,
                size = node.size,
                sizeKnown = node.sizeKnown,
                mime = node.mime,
                revision = listing.revision,
            ),
        )
    }

    /** Pops an archive entry preview (e.g. after `409 file_changed`) and reloads the parent archive listing. */
    fun reloadArchiveFromEntry() {
        val now = state.value
        val top = now.selection as? FileSelection.ArchiveEntry ?: return
        archives.remove(top.archivePath)
        val remaining = now.stack.dropLast(1)
        if (remaining.isNotEmpty()) {
            show(remaining, fresh = true)
        } else {
            show(listOf(FileSelection.File(top.archivePath)), fresh = true)
        }
    }

    /** Saves the current scroll position of the archive tree so returning from an entry restores it. */
    fun saveArchiveScroll(index: Int, offset: Int) {
        val current = state.value.archive ?: return
        if (current.scrollIndex == index && current.scrollOffset == offset) return
        val updated = current.copy(scrollIndex = index, scrollOffset = offset)
        archives[current.path] = updated
        mutable.update { if (it.archive?.path == current.path) it.copy(archive = updated) else it }
    }

    /** Toggles expansion of [dirPath] in the open archive tree and flattens visible rows off the main thread. */
    fun toggleArchiveFolder(dirPath: String) {
        val current = state.value.archive ?: return
        if (current.tree == null || current.filtering) return
        val nextExpanded = if (dirPath in current.expanded) current.expanded - dirPath else current.expanded + dirPath
        updateArchiveRows(current, expanded = nextExpanded, filter = current.filter)
    }

    /** Expands or collapses every folder in the open archive tree. */
    fun setAllArchiveFolders(open: Boolean) {
        val current = state.value.archive ?: return
        val tree = current.tree ?: return
        val nextExpanded = if (open) tree.folderPaths else emptySet()
        updateArchiveRows(current, expanded = nextExpanded, filter = current.filter)
    }

    /** Updates the filter query for the open archive tree off the main thread. */
    fun setArchiveFilter(query: String) {
        val current = state.value.archive ?: return
        if (current.filter == query) return
        updateArchiveRows(current, expanded = current.expanded, filter = query)
    }

    private fun updateArchiveRows(current: ArchiveBrowserState, expanded: Set<String>, filter: String) {
        val tree = current.tree ?: return
        archiveFilterJob?.cancel()
        val filterGen = ++archiveFilterGeneration
        val pending = current.copy(expanded = expanded, filter = filter)
        archives[current.path] = pending
        mutable.update { if (it.archive?.path == current.path) it.copy(archive = pending) else it }
        archiveFilterJob = scope.launch {
            val rows = withContext(computeDispatcher) { tree.flatten(expanded, filter) }
            if (filterGen != archiveFilterGeneration) return@launch
            mutable.update { st ->
                val active = st.archive
                if (active != null && active.path == current.path && active.tree === tree) {
                    val done = active.copy(expanded = expanded, filter = filter, visibleRows = rows)
                    archives[current.path] = done
                    st.copy(archive = done)
                } else st
            }
        }
    }

    /** Recently previewed metadata for [path], if still in the LRU cache. */
    internal fun cachedContent(path: String): SessionFileContent? = contents[path]

    /**
     * A file's thumbnail (`file/thumb`): the cache key (machine, path and the listing's size and time, so a changed file
     * is asked again) and the loader at a pixel size.
     */
    fun thumbnail(path: String, size: Long, modified: String?): Pair<String, suspend (Int) -> ByteArray?> {
        val key = listOf(machineId, path, size.toString(), modified.orEmpty()).joinToString("\n")
        return key to { pixels -> api.thumbnail(machineId, cwd, path, pixels) }
    }

    /** The PDF the machine's LibreOffice makes of an Office document (`file/convert`), fetched whole into [into]. */
    suspend fun convertToPdf(path: String, into: java.io.File): Long {
        val converted = api.convertToPdf(machineId, cwd, path)
        return api.download(machineId, cwd, converted.path, into)
    }

    /**
     * Back: closes the page on top (to the conversation when it was opened from there), then goes up to the
     * breadcrumb's top. False when there is nothing left to go back to here: the caller returns to the conversation.
     */
    fun back(pane: FilesPane = FilesPane.Files): Boolean {
        val now = state.value
        return when {
            now.stack.size > 1 -> { show(now.stack.dropLast(1), fresh = false); true }
            now.stack.size == 1 -> if (now.direct) false else { show(emptyList()); true }
            pane == FilesPane.Files && now.belowRoot -> { now.parent?.let(::directory); true }
            else -> false
        }
    }

    /** Shows the top of [stack]; a file seen lately shows as it was unless [fresh]. */
    private fun show(stack: List<FileSelection>, fresh: Boolean = true) {
        previewJob?.cancel()
        archiveFilterJob?.cancel()
        val generation = ++previewGeneration
        val top = stack.lastOrNull()
        val isArchiveCandidate = top is FileSelection.File &&
            api.previewsArchives(machineId) &&
            ArchiveFileType.matches(top.path) &&
            top.path !in archiveFallbacks
        if (fresh && top is FileSelection.File) {
            archives.remove(top.path)
        }
        val keptArchive = (top as? FileSelection.File)?.takeIf { !fresh && isArchiveCandidate }?.let { archives[it.path] }
        val kept = (top as? FileSelection.File)?.takeIf { !fresh && !isArchiveCandidate }?.let { contents[it.path] }
        val initialArchive = when {
            keptArchive != null -> keptArchive
            isArchiveCandidate && top is FileSelection.File -> ArchiveBrowserState(path = top.path, loading = true)
            else -> null
        }
        mutable.update {
            it.copy(
                stack = stack,
                content = kept,
                diff = null,
                commit = null,
                compare = null,
                archive = initialArchive,
                previewError = null,
            )
        }
        if (top == null || kept != null || keptArchive != null || top is FileSelection.ArchiveEntry) return
        when (top) {
            is FileSelection.Review -> {
                loadReview(scope = top.initialScope)
                return
            }
            FileSelection.Branches -> {
                loadBranches()
                return
            }
            FileSelection.Stashes -> {
                loadStashes()
                return
            }
            FileSelection.PullRequest -> {
                if (state.value.prAnswer == null && !state.value.prLoading) loadPullRequest(force = true)
                return
            }
            FileSelection.CreatePullRequest -> return
            else -> Unit
        }
        val gitRoot = state.value.git?.root ?: cwd
        previewJob = scope.launch {
            try {
                when (top) {
                    is FileSelection.File -> {
                        if (isArchiveCandidate) {
                            val loadedArchive = try {
                                val listing = api.archiveList(machineId, cwd, top.path)
                                val tree = withContext(computeDispatcher) { ArchiveTree.build(listing.entries) }
                                val expanded = tree.defaultExpanded
                                val rows = withContext(computeDispatcher) { tree.flatten(expanded, "") }
                                if (generation != previewGeneration) return@launch
                                val resolvedPath = listing.path.ifBlank { top.path }
                                val ready = ArchiveBrowserState(
                                    path = resolvedPath,
                                    loading = false,
                                    listing = listing,
                                    tree = tree,
                                    expanded = expanded,
                                    visibleRows = rows,
                                )
                                archives[top.path] = ready
                                archives[resolvedPath] = ready
                                mutable.update { it.copy(archive = ready) }
                                true
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (error: Exception) {
                                if (generation != previewGeneration) return@launch
                                val problem = ArchiveProblem.of(error, listing = true)
                                if (problem == null) {
                                    // Older hub (plain 404) or older node (409 node_outdated): fall back cleanly to whole-archive download.
                                    archiveFallbacks.add(top.path)
                                    mutable.update { it.copy(archive = null) }
                                    false
                                } else {
                                    val failed = ArchiveBrowserState(path = top.path, loading = false, problem = problem)
                                    mutable.update { it.copy(archive = failed) }
                                    true
                                }
                            }
                            if (loadedArchive) return@launch
                        }
                        val file = if (TableFiles.isWorkbook(top.path) || TableFiles.isDelimited(top.path)) {
                            api.boundedFile(machineId, cwd, top.path, InlineFileBudget(MaxDocumentBytes.toInt()), preview = true)
                        } else api.filePreview(machineId, cwd, top.path)
                        if (generation != previewGeneration) return@launch
                        // A folder opens in the browser: opened from the conversation, as the breadcrumb's top (back
                        // returns to the conversation from there); from a page here, where the browser can reach it.
                        val folder = file.path.ifEmpty { top.path }
                        when {
                            !file.isDir -> { contents[top.path] = file; mutable.update { it.copy(content = file, archive = null) } }
                            state.value.direct -> browse(folder, top = true)
                            else -> open(folder)
                        }
                    }
                    is FileSelection.Diff -> {
                        val diff = api.diff(machineId, gitRoot, top.file.path, top.staged)
                        if (generation == previewGeneration) mutable.update { it.copy(diff = diff) }
                    }
                    is FileSelection.Commit -> {
                        val show = commit(gitRoot, top.hash)
                        if (generation == previewGeneration) mutable.update { it.copy(commit = show) }
                    }
                    is FileSelection.CommitFile -> {
                        val show = commit(gitRoot, top.hash)
                        if (generation == previewGeneration) mutable.update { it.copy(commit = show) }
                    }
                    is FileSelection.Compare -> {
                        val before = side(gitRoot, top.beforePath, top.before, gone = false)
                        val after = side(gitRoot, top.path, top.after, gone = top.deleted)
                        if (generation == previewGeneration) mutable.update { it.copy(compare = CompareSides(before, after)) }
                    }
                    is FileSelection.ArchiveEntry -> Unit
                }
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) {
                if (generation == previewGeneration) mutable.update { it.copy(previewError = describe(error)) }
            }
        }
    }

    /** Whether this machine's hub offers file changes (`file_edit`). */
    val editsFiles: Boolean get() = api.editsFiles(machineId)

    /** Whether this machine's hub offers folder creation (`file_mkdir`). */
    val createsFolders: Boolean get() = api.createsFolders(machineId)

    /** Whether this machine's hub offers directory file uploads (`upload_dir`). */
    val uploadsFiles: Boolean get() = api.uploadsFiles(machineId)

    /** Whether this machine's hub offers text file creation and inline writes (`file_write`). */
    val writesTextFiles: Boolean get() = api.writesTextFiles(machineId)

    /** Whether this machine's hub offers file copy and duplicate (`file_copy`). */
    val copiesFiles: Boolean get() = api.copiesFiles(machineId)

    /** Whether this machine's hub offers ZIP compression and multi-item/folder ZIP download (`file_zip`). */
    val zipsFiles: Boolean get() = api.zipsFiles(machineId)

    /** Whether this machine's hub supports `stat?detail=1` (`file_info`). */
    val readsFileInfo: Boolean get() = api.readsFileInfo(machineId)

    /** Whether this machine's hub supports `files/chmod` (`file_chmod`). */
    val changesPermissions: Boolean get() = api.changesPermissions(machineId)

    /** Reads detailed metadata (`GET …/stat?detail=1`) for [path]. */
    suspend fun fileInfo(path: String): SessionPathStat = api.fileInfo(machineId, cwd, path)

    /** Updates Unix permission bits (`POST …/files/chmod`) for [path] and refreshes the folder listing. */
    suspend fun chmod(path: String, mode: Int): SessionFileChmodResult {
        val updated = api.chmod(machineId, cwd, path, mode)
        listings.clear()
        directory()
        return updated
    }

    /** Clears active Find-by-name search state and cancels any in-flight search job. */
    fun clearFind() {
        findJob?.cancel()
        findJob = null
        findGeneration++
        mutable.update { it.copy(findState = FileFindState.Idle) }
    }

    /**
     * Searches by name under the shown folder via `GET …/fs/find`, caching the folder's index for 60 s
     * and debouncing rapid typing while cancelling any superseded search.
     */
    fun find(query: String, forceRefresh: Boolean = false) {
        findJob?.cancel()
        val trimmed = query.trim()
        if (trimmed.isEmpty()) {
            findGeneration++
            mutable.update { it.copy(findState = FileFindState.Idle) }
            return
        }
        val rootDir = state.value.directory?.path?.ifBlank { state.value.here } ?: state.value.here
        val generation = ++findGeneration
        findJob = scope.launch {
            val nowMs = System.currentTimeMillis()
            var cached = if (forceRefresh) null else findIndexes[rootDir]?.takeIf { nowMs - it.cachedAtMs <= FIND_CACHE_TTL_MS }
            if (cached == null) {
                if (state.value.findState !is FileFindState.Ready) {
                    mutable.update { it.copy(findState = FileFindState.Loading) }
                }
                val fetched = try {
                    api.findFiles(machineId, rootDir)
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    if (generation == findGeneration) {
                        val message = if (isFindUnsupported(error)) findUnsupported() else describe(error)
                        mutable.update { it.copy(findState = FileFindState.Failed(message)) }
                    }
                    return@launch
                }
                val indexed = withContext(computeDispatcher) { FileFindEngine.entries(fetched.files) }
                if (generation != findGeneration) return@launch
                cached = CachedFindIndex(indexed, fetched.truncated, System.currentTimeMillis())
                findIndexes[rootDir] = cached
                if (findIndexes.size > FIND_CACHE_MAX_DIRS) {
                    findIndexes.keys.firstOrNull { it != rootDir }?.let(findIndexes::remove)
                }
            }
            if (findDebounceMs > 0L) delay(findDebounceMs)
            if (generation != findGeneration) return@launch
            val hits = withContext(computeDispatcher) { FileFindEngine.search(cached.entries, trimmed) }
            if (generation != findGeneration) return@launch
            mutable.update { it.copy(findState = FileFindState.Ready(rootDir, hits, cached.truncated)) }
        }
    }

    private fun isFindUnsupported(error: Throwable): Boolean {
        if (error is UnsupportedOperationException) return true
        val failure = (error as? HubFailure) ?: generateSequence(error) { it.cause }.take(8).filterIsInstance<HubFailure>().firstOrNull()
        val status = failure?.status
        return status == 404 || status == 405 || failure?.message?.contains("unknown method", ignoreCase = true) == true
    }

    /** Creates a temporary node ZIP archive for download (`POST …/files/zip` without `dir`). */
    suspend fun createDownloadZip(paths: List<String>, name: String, operationId: String): SessionZippedFile =
        api.zip(machineId, cwd, paths, name = name, directory = null, operationId = operationId)

    /** Polls progress for a running remote copy or zip operation (`GET …/files/operations/{oid}`). */
    suspend fun fileOperation(operationId: String): SessionFileOperation =
        api.fileOperation(machineId, operationId)

    /** Creates folder [name] inside [directory] (`files/mkdir`) and refreshes the listing. */
    suspend fun createFolder(directory: String, name: String): String {
        val created = api.makeFolder(machineId, cwd, directory, name)
        listings.remove(directory)
        listings.remove(state.value.here)
        directory()
        refreshGit()
        return created
    }

    /** Creates an empty text file [name] inside [directory] (`files/write` with `create=true`) and refreshes. */
    suspend fun createTextFile(directory: String, name: String): SessionWrittenFile {
        val target = joinRemotePath(directory, name)
        val written = api.writeTextFile(machineId, cwd, target, "", SessionFileWriteOptions(create = true))
        listings.remove(directory)
        listings.remove(state.value.here)
        contents[written.path] = SessionFileContent(
            path = written.path,
            name = FilesPaths.name(written.path),
            size = written.size,
            text = "",
            revision = written.revision.ifBlank { null },
        )
        directory()
        refreshGit()
        return written
    }

    /** Opens a freshly created text file immediately into the inline editor using its local initial state. */
    fun openCreatedTextFile(written: SessionWrittenFile) {
        val cached = contents[written.path] ?: SessionFileContent(
            path = written.path,
            name = FilesPaths.name(written.path),
            size = written.size,
            text = "",
            revision = written.revision.ifBlank { null },
        ).also { contents[written.path] = it }
        contents[written.path] = cached
        show(state.value.stack + FileSelection.File(written.path, startEditing = true), fresh = false)
    }

    /** Writes [text] to [path] (`files/write`) and invalidates cached previews and listings. */
    suspend fun writeTextFile(
        path: String,
        text: String,
        options: SessionFileWriteOptions = SessionFileWriteOptions(),
    ): SessionWrittenFile {
        val written = api.writeTextFile(machineId, cwd, path, text, options)
        contents.remove(path)
        if (written.path != path) contents.remove(written.path)
        listings.clear()
        directory()
        refreshGit()
        return written
    }

    /** Reloads the currently previewed file after saving, saving a copy, or discarding local edits. */
    fun reloadAfterEdit() {
        val now = state.value
        val updatedStack = now.stack.mapIndexed { index, entry ->
            if (index == now.stack.lastIndex && entry is FileSelection.File && entry.startEditing) {
                entry.copy(startEditing = false)
            } else entry
        }
        val top = updatedStack.lastOrNull() as? FileSelection.File
        if (top != null) contents.remove(top.path)
        listings.clear()
        directory()
        refreshGit()
        show(updatedStack, fresh = true)
    }

    private val mutableMove = MutableStateFlow<FileMove?>(null)
    internal val moveStatus = mutableMove.asStateFlow()

    private val mutableRemoteOperation = MutableStateFlow<RemoteFileOperationProgress?>(null)
    internal val remoteOperation = mutableRemoteOperation.asStateFlow()

    private val mutableCopyConflict = MutableStateFlow<CopyConflictState?>(null)
    internal val copyConflict = mutableCopyConflict.asStateFlow()

    private val mutableUploadProgress = MutableStateFlow<FileUploadProgress?>(null)
    internal val uploadProgress = mutableUploadProgress.asStateFlow()

    private val mutableUploadConflict = MutableStateFlow<UploadConflictState?>(null)
    internal val uploadConflict = mutableUploadConflict.asStateFlow()

    private var remoteOperationJob: Job? = null
    private var remotePollJob: Job? = null
    private var uploadJob: Job? = null
    private var uploadConflictAnswer: CompletableDeferred<UploadConflictAnswer>? = null
    private val uploadSeq = AtomicLong(0L)

    /** The picker browses on the same machine without changing the folder behind it. */
    internal fun destinationBrowser(scope: CoroutineScope) = FilesController(api, machineId, cwd, scope, describe)

    internal fun move(source: MoveSource, directory: String, report: (FileEdit) -> Unit) =
        move(listOf(source), directory, report)

    internal fun move(sources: List<MoveSource>, directory: String, report: (FileEdit) -> Unit) {
        val request = MoveOrCopyRequest(sources, copying = false)
        if (!editsFiles || mutableMove.value != null || !request.canLandIn(directory)) return
        sendMove(sources, directory, null, report)
    }

    internal fun answerMove(conflict: FileMove.Conflict, policy: SessionMoveConflictPolicy?, report: (FileEdit) -> Unit) {
        if (mutableMove.value !== conflict) return
        if (policy == null) mutableMove.value = null
        else sendMove(conflict.sources, conflict.directory, policy, report)
    }

    private fun sendMove(
        sources: List<MoveSource>,
        directory: String,
        policy: SessionMoveConflictPolicy?,
        report: (FileEdit) -> Unit,
    ) {
        mutableMove.value = FileMove.Pending
        edits.launch {
            val moved = try {
                if (sources.size == 1) {
                    listOf(api.move(machineId, cwd, sources.first().path, directory, policy))
                } else {
                    api.move(machineId, cwd, sources.map { it.path }, directory, policy)
                }
            } catch (cancelled: CancellationException) {
                mutableMove.value = null
                throw cancelled
            } catch (error: Exception) {
                val fallback = FilesPaths.name(sources.first().path)
                val refusal = editRefusal(error, fallback)
                val isExists = error is SessionFileExistsException ||
                    (HubFailure.from(error).status == 409 && refusal is EditRefusal.Exists)
                if (policy == null && isExists && refusal is EditRefusal.Exists) {
                    mutableMove.value = FileMove.Conflict(sources, directory, refusal.name)
                } else {
                    mutableMove.value = null
                    report(FileEdit.Failed(refusal))
                }
                return@launch
            }
            // A folder move can invalidate listings and previews at every path beneath it.
            listings.clear()
            contents.clear()
            archives.clear()
            directory()
            refreshGit()
            mutableMove.value = null
            val firstName = moved.firstOrNull()?.let { FilesPaths.name(it.to) } ?: FilesPaths.name(sources.first().path)
            report(FileEdit.Moved(firstName, FilesPaths.name(directory), count = moved.size.coerceAtLeast(1)))
        }
    }

    /** Copies [sources] into [directory] with conflict resolution and cancellable progress polling. */
    internal fun copy(
        sources: List<MoveSource>,
        directory: String,
        label: String,
        report: (FileEdit) -> Unit,
    ) {
        val request = MoveOrCopyRequest(sources, copying = true)
        if (!copiesFiles || mutableRemoteOperation.value != null || !request.canLandIn(directory)) return
        sendCopy(
            sources = sources,
            remainingPaths = request.paths,
            directory = directory,
            policy = null,
            skippedCount = 0,
            label = label,
            report = report,
        )
    }

    /** Answers a `409 exists` collision returned by [copy]. Each retry uses a fresh `operation_id`. */
    internal fun answerCopyConflict(
        conflict: CopyConflictState,
        choice: CopyConflictChoice,
        label: String,
        report: (FileEdit) -> Unit,
    ) {
        if (mutableCopyConflict.value !== conflict) return
        mutableCopyConflict.value = null
        when (choice) {
            CopyConflictChoice.Cancel -> Unit
            CopyConflictChoice.KeepBoth -> sendCopy(
                sources = conflict.sources,
                remainingPaths = conflict.remainingPaths,
                directory = conflict.directory,
                policy = SessionMoveConflictPolicy.KeepBoth,
                skippedCount = conflict.skippedCount,
                label = label,
                report = report,
            )
            CopyConflictChoice.Replace -> sendCopy(
                sources = conflict.sources,
                remainingPaths = conflict.remainingPaths,
                directory = conflict.directory,
                policy = SessionMoveConflictPolicy.Replace,
                skippedCount = conflict.skippedCount,
                label = label,
                report = report,
            )
            CopyConflictChoice.Skip -> {
                val exactRemoved = conflict.remainingPaths.filterNot { FilesPaths.name(it) == conflict.name }
                val remaining = when {
                    exactRemoved.size < conflict.remainingPaths.size -> exactRemoved
                    else -> {
                        val foldRemoved = conflict.remainingPaths.filterNot {
                            FilesPaths.name(it).equals(conflict.name, ignoreCase = true)
                        }
                        if (foldRemoved.size < conflict.remainingPaths.size) foldRemoved
                        else conflict.remainingPaths.drop(1)
                    }
                }
                val newlySkipped = (conflict.remainingPaths.size - remaining.size).coerceAtLeast(1)
                val totalSkipped = conflict.skippedCount + newlySkipped
                if (remaining.isEmpty()) {
                    report(FileEdit.SkippedAll)
                } else {
                    sendCopy(
                        sources = conflict.sources,
                        remainingPaths = remaining,
                        directory = conflict.directory,
                        policy = null,
                        skippedCount = totalSkipped,
                        label = label,
                        report = report,
                    )
                }
            }
        }
    }

    private fun sendCopy(
        sources: List<MoveSource>,
        remainingPaths: List<String>,
        directory: String,
        policy: SessionMoveConflictPolicy?,
        skippedCount: Int,
        label: String,
        report: (FileEdit) -> Unit,
    ) {
        val operationId = UUID.randomUUID().toString()
        launchRemoteOperation(
            operationId = operationId,
            kind = RemoteFileOperationKind.Copy,
            label = label,
            work = {
                api.copy(machineId, cwd, remainingPaths, directory, conflict = policy, operationId = operationId)
            },
            onSuccess = { copied ->
                listings.clear()
                directory()
                refreshGit()
                val firstName = copied.firstOrNull()?.let { FilesPaths.name(it.to) }
                    ?: FilesPaths.name(remainingPaths.first())
                report(
                    FileEdit.Copied(
                        name = firstName,
                        folder = FilesPaths.name(directory),
                        count = copied.size.coerceAtLeast(1),
                        skipped = skippedCount,
                    ),
                )
            },
            onError = { error ->
                val fallback = FilesPaths.name(remainingPaths.first())
                val refusal = editRefusal(error, fallback)
                val isExists = error is SessionFileExistsException ||
                    (HubFailure.from(error).status == 409 && refusal is EditRefusal.Exists)
                if (policy == null && isExists && refusal is EditRefusal.Exists) {
                    mutableCopyConflict.value = CopyConflictState(
                        sources = sources,
                        remainingPaths = remainingPaths,
                        directory = directory,
                        name = refusal.name,
                        skippedCount = skippedCount,
                    )
                } else {
                    report(FileEdit.Failed(refusal))
                }
            },
        )
    }

    /** Duplicates [paths] inside their parent folder (`POST …/files/copy` with `conflict = "keep"`). */
    internal fun duplicate(paths: List<String>, label: String, report: (FileEdit) -> Unit) {
        if (!copiesFiles || paths.isEmpty() || mutableRemoteOperation.value != null) return
        val targetDir = FilesPaths.parent(paths.first()) ?: state.value.here
        val operationId = UUID.randomUUID().toString()
        launchRemoteOperation(
            operationId = operationId,
            kind = RemoteFileOperationKind.Duplicate,
            label = label,
            work = {
                api.copy(
                    machineId = machineId,
                    cwd = cwd,
                    paths = paths,
                    directory = targetDir,
                    conflict = SessionMoveConflictPolicy.KeepBoth,
                    operationId = operationId,
                )
            },
            onSuccess = { copied ->
                listings.clear()
                directory()
                refreshGit()
                val firstName = copied.firstOrNull()?.let { FilesPaths.name(it.to) } ?: FilesPaths.name(paths.first())
                report(FileEdit.Duplicated(firstName, count = copied.size.coerceAtLeast(1)))
            },
            onError = { error ->
                report(FileEdit.Failed(editRefusal(error, FilesPaths.name(paths.first()))))
            },
        )
    }

    /** Compresses [paths] into a `.zip` archive inside [directory] (`POST …/files/zip`). */
    internal fun compress(
        paths: List<String>,
        directory: String,
        archiveName: String,
        label: String,
        report: (FileEdit) -> Unit,
    ) {
        if (!zipsFiles || paths.isEmpty() || mutableRemoteOperation.value != null) return
        val wantedName = FilesPaths.ensureZipExtension(archiveName)
        val operationId = UUID.randomUUID().toString()
        launchRemoteOperation(
            operationId = operationId,
            kind = RemoteFileOperationKind.Compress,
            label = label,
            work = {
                api.zip(
                    machineId = machineId,
                    cwd = cwd,
                    paths = paths,
                    name = wantedName,
                    directory = directory,
                    operationId = operationId,
                )
            },
            onSuccess = { zipped ->
                listings.clear()
                directory()
                refreshGit()
                report(FileEdit.Compressed(zipped.name.ifBlank { wantedName }))
            },
            onError = { error ->
                report(FileEdit.Failed(editRefusal(error, wantedName)))
            },
        )
    }

    /** Cancels an active copy, duplicate, or compress operation, propagating HTTP cancellation to the node. */
    internal fun cancelRemoteOperation(report: ((FileEdit) -> Unit)? = null) {
        val hadActive = remoteOperationJob != null || mutableRemoteOperation.value != null
        remotePollJob?.cancel()
        remotePollJob = null
        remoteOperationJob?.cancel()
        remoteOperationJob = null
        mutableRemoteOperation.value = null
        mutableCopyConflict.value = null
        if (hadActive) {
            report?.invoke(FileEdit.OperationCancelled)
        }
    }

    /**
     * Streams [sources] sequentially into [directory] (`POST …/files?dest=dir`), updating [uploadProgress]
     * and prompting via [uploadConflict] on `409 exists` with optional apply-to-remaining batch memory.
     */
    internal fun uploadFiles(
        directory: String,
        sources: List<LocalUploadSource>,
        cacheDir: File? = null,
        report: (FileEdit) -> Unit,
    ) {
        if (!uploadsFiles || sources.isEmpty() || mutableUploadProgress.value != null ||
            mutableRemoteOperation.value != null || mutableMove.value != null
        ) return
        val mine = uploadSeq.incrementAndGet()
        uploadJob?.cancel()
        uploadConflictAnswer?.cancel()
        uploadConflictAnswer = null
        mutableUploadConflict.value = null
        val totalFiles = sources.size
        val first = sources.first()
        mutableUploadProgress.value = FileUploadProgress(
            directory = directory,
            fileName = first.name,
            uploadedBytes = 0L,
            totalBytes = first.size.coerceAtLeast(0L),
            currentIndex = 1,
            totalFiles = totalFiles,
        )
        val job = scope.launch {
            var uploadedCount = 0
            var lastUploadedName = ""
            var skippedCount = 0
            var failedCount = 0
            var firstFailure: EditRefusal? = null
            var rememberedChoice: UploadConflictChoice? = null
            var batchCancelled = false
            try {
                for ((index, source) in sources.withIndex()) {
                    coroutineContext.ensureActive()
                    if (uploadSeq.get() != mine) throw CancellationException("Upload superseded")
                    val itemIndex = index + 1
                    val remainingAfter = totalFiles - itemIndex
                    if (uploadSeq.get() == mine) {
                        mutableUploadProgress.value = FileUploadProgress(
                            directory = directory,
                            fileName = source.name,
                            uploadedBytes = 0L,
                            totalBytes = source.size.coerceAtLeast(0L),
                            currentIndex = itemIndex,
                            totalFiles = totalFiles,
                        )
                    }
                    var spooledTemp: File? = null
                    try {
                        val effectiveSize: Long
                        val effectiveOpen: () -> InputStream
                        if (source.size >= 0L) {
                            if (source.size > MAX_DIR_UPLOAD_BYTES) {
                                failedCount++
                                if (firstFailure == null) firstFailure = EditRefusal.UploadTooLarge(source.name)
                                continue
                            }
                            effectiveSize = source.size
                            effectiveOpen = source.openInput
                        } else {
                            val temp = withContext(ioDispatcher) { spoolUploadSource(source, cacheDir) }
                            spooledTemp = temp
                            effectiveSize = temp.length()
                            effectiveOpen = { temp.inputStream() }
                            if (uploadSeq.get() == mine) {
                                mutableUploadProgress.update { current ->
                                    if (current != null && current.currentIndex == itemIndex) {
                                        current.copy(totalBytes = effectiveSize)
                                    } else current
                                }
                            }
                        }

                        var policy: SessionMoveConflictPolicy? = when (rememberedChoice) {
                            UploadConflictChoice.Replace -> SessionMoveConflictPolicy.Replace
                            UploadConflictChoice.KeepBoth -> SessionMoveConflictPolicy.KeepBoth
                            else -> null
                        }
                        var finishedItem = false
                        while (!finishedItem) {
                            coroutineContext.ensureActive()
                            if (uploadSeq.get() != mine) throw CancellationException("Upload superseded")
                            try {
                                val uploaded = api.upload(
                                    machineId = machineId,
                                    cwd = cwd,
                                    directory = directory,
                                    name = source.name,
                                    contentLength = effectiveSize,
                                    openInput = effectiveOpen,
                                    conflict = policy,
                                    onProgress = { sent, total ->
                                        if (uploadSeq.get() == mine) {
                                            mutableUploadProgress.update { current ->
                                                if (uploadSeq.get() == mine && current != null && current.currentIndex == itemIndex) {
                                                    current.copy(
                                                        uploadedBytes = sent.coerceAtLeast(0L),
                                                        totalBytes = if (total > 0L) total else current.totalBytes,
                                                        waitingConflict = false,
                                                    )
                                                } else current
                                            }
                                        }
                                    },
                                )
                                uploadedCount++
                                lastUploadedName = uploaded.name.ifBlank { FilesPaths.name(uploaded.path).ifBlank { source.name } }
                                finishedItem = true
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (error: Exception) {
                                val refusal = editRefusal(error, source.name)
                                val isExists = error is SessionFileExistsException ||
                                    (HubFailure.from(error).status == 409 && refusal is EditRefusal.Exists)
                                if (policy == null && isExists && refusal is EditRefusal.Exists) {
                                    if (rememberedChoice == UploadConflictChoice.Skip) {
                                        skippedCount++
                                        finishedItem = true
                                    } else {
                                        val conflictName = refusal.name.ifBlank { source.name }
                                        if (uploadSeq.get() == mine) {
                                            mutableUploadProgress.update { current -> current?.copy(waitingConflict = true) }
                                        }
                                        val answer = awaitUploadConflict(
                                            mine = mine,
                                            conflict = UploadConflictState(
                                                fileName = conflictName,
                                                directory = directory,
                                                remainingCount = remainingAfter,
                                            ),
                                        )
                                        when (answer.choice) {
                                            UploadConflictChoice.Replace -> {
                                                if (answer.applyToRemaining) rememberedChoice = UploadConflictChoice.Replace
                                                policy = SessionMoveConflictPolicy.Replace
                                                if (uploadSeq.get() == mine) {
                                                    mutableUploadProgress.update { current ->
                                                        current?.copy(uploadedBytes = 0L, waitingConflict = false)
                                                    }
                                                }
                                            }
                                            UploadConflictChoice.KeepBoth -> {
                                                if (answer.applyToRemaining) rememberedChoice = UploadConflictChoice.KeepBoth
                                                policy = SessionMoveConflictPolicy.KeepBoth
                                                if (uploadSeq.get() == mine) {
                                                    mutableUploadProgress.update { current ->
                                                        current?.copy(uploadedBytes = 0L, waitingConflict = false)
                                                    }
                                                }
                                            }
                                            UploadConflictChoice.Skip -> {
                                                if (answer.applyToRemaining) rememberedChoice = UploadConflictChoice.Skip
                                                skippedCount++
                                                finishedItem = true
                                            }
                                            UploadConflictChoice.Cancel -> {
                                                batchCancelled = true
                                                finishedItem = true
                                            }
                                        }
                                    }
                                } else {
                                    failedCount++
                                    if (firstFailure == null) {
                                        firstFailure = if (refusal == EditRefusal.TooLarge) EditRefusal.UploadTooLarge(source.name) else refusal
                                    }
                                    finishedItem = true
                                }
                            }
                        }
                        if (batchCancelled) break
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (_: UploadSourceTooLargeException) {
                        failedCount++
                        if (firstFailure == null) firstFailure = EditRefusal.UploadTooLarge(source.name)
                    } catch (error: Exception) {
                        failedCount++
                        if (firstFailure == null) firstFailure = editRefusal(error, source.name)
                    } finally {
                        val _ = spooledTemp?.delete()
                    }
                }
            } catch (cancelled: CancellationException) {
                if (uploadedCount > 0) {
                    listings.remove(directory)
                    listings.remove(state.value.here)
                    directory()
                    refreshGit()
                }
                throw cancelled
            } finally {
                if (uploadSeq.get() == mine) {
                    uploadConflictAnswer?.cancel()
                    uploadConflictAnswer = null
                    mutableUploadConflict.value = null
                    mutableUploadProgress.value = null
                    uploadJob = null
                }
            }
            if (uploadedCount > 0) {
                listings.remove(directory)
                listings.remove(state.value.here)
                directory()
                refreshGit()
            }
            if (uploadSeq.get() != mine) return@launch
            when {
                batchCancelled -> report(FileEdit.UploadCancelled)
                failedCount == 0 && uploadedCount > 0 -> report(
                    FileEdit.Uploaded(
                        name = lastUploadedName,
                        count = uploadedCount,
                        skipped = skippedCount,
                    ),
                )
                failedCount == 0 && skippedCount > 0 -> report(FileEdit.UploadSkippedAll)
                uploadedCount > 0 && firstFailure != null -> report(
                    FileEdit.UploadPartialFailure(
                        uploaded = uploadedCount,
                        total = totalFiles,
                        refusal = firstFailure,
                    ),
                )
                firstFailure != null -> report(FileEdit.Failed(firstFailure))
            }
        }
        if (uploadSeq.get() == mine && job.isActive) {
            uploadJob = job
        }
    }

    private suspend fun awaitUploadConflict(mine: Long, conflict: UploadConflictState): UploadConflictAnswer {
        if (uploadSeq.get() != mine) throw CancellationException("Upload superseded")
        val deferred = CompletableDeferred<UploadConflictAnswer>()
        uploadConflictAnswer = deferred
        mutableUploadConflict.value = conflict
        return try {
            deferred.await()
        } finally {
            if (uploadSeq.get() == mine) {
                if (uploadConflictAnswer === deferred) uploadConflictAnswer = null
                if (mutableUploadConflict.value === conflict) mutableUploadConflict.value = null
            }
        }
    }

    /** Resolves an active upload `409 exists` collision prompt. */
    internal fun answerUploadConflict(
        conflict: UploadConflictState,
        choice: UploadConflictChoice,
        applyToRemaining: Boolean,
    ) {
        if (mutableUploadConflict.value !== conflict) return
        mutableUploadConflict.value = null
        uploadConflictAnswer?.complete(UploadConflictAnswer(choice, applyToRemaining))
        uploadConflictAnswer = null
    }

    /** Cancels the active upload, aborts its in-flight HTTP stream, and clears all remaining queued items. */
    internal fun cancelUpload(report: ((FileEdit) -> Unit)? = null) {
        val hadActive = uploadJob != null || mutableUploadProgress.value != null || mutableUploadConflict.value != null
        val _ = uploadSeq.incrementAndGet()
        uploadConflictAnswer?.cancel()
        uploadConflictAnswer = null
        mutableUploadConflict.value = null
        mutableUploadProgress.value = null
        uploadJob?.cancel()
        uploadJob = null
        if (hadActive) {
            report?.invoke(FileEdit.UploadCancelled)
        }
    }

    private fun <T> launchRemoteOperation(
        operationId: String,
        kind: RemoteFileOperationKind,
        label: String,
        work: suspend () -> T,
        onSuccess: (T) -> Unit,
        onError: (Exception) -> Unit,
    ) {
        remotePollJob?.cancel()
        remoteOperationJob?.cancel()
        mutableCopyConflict.value = null
        mutableRemoteOperation.value = RemoteFileOperationProgress(
            operationId = operationId,
            kind = kind,
            label = label,
        )
        remotePollJob = scope.launch {
            while (isActive) {
                delay(operationPollIntervalMs)
                val snapshot = runCatching { api.fileOperation(machineId, operationId) }.getOrNull() ?: continue
                mutableRemoteOperation.update { current ->
                    if (current?.operationId == operationId) {
                        current.copy(
                            filesDone = snapshot.filesDone,
                            filesTotal = snapshot.filesTotal,
                            bytesDone = snapshot.bytesDone,
                            bytesTotal = snapshot.bytesTotal,
                            serverProgressConfirmed = true,
                        )
                    } else current
                }
            }
        }
        remoteOperationJob = edits.launch {
            try {
                val result = work()
                stopRemoteTracking(operationId)
                onSuccess(result)
            } catch (cancelled: CancellationException) {
                stopRemoteTracking(operationId)
                throw cancelled
            } catch (error: Exception) {
                stopRemoteTracking(operationId)
                onError(error)
            }
        }
    }

    private fun stopRemoteTracking(operationId: String) {
        if (mutableRemoteOperation.value?.operationId == operationId) {
            remotePollJob?.cancel()
            remotePollJob = null
            remoteOperationJob = null
            mutableRemoteOperation.value = null
        }
    }

    /**
     * Renames [path] to [name] in its folder (`files/rename`), then reads the folder shown again (iOS `FolderEdits.rename`).
     * A name the machine can't take is said without asking it; the same name sends nothing.
     */
    internal fun rename(path: String, name: String, report: (FileEdit) -> Unit) {
        val wanted = name.trim()
        nameProblem(wanted)?.let { report(FileEdit.Invalid(it)); return }
        if (wanted == FilesPaths.name(path)) return
        edit(wanted, restoring = false, report) { api.rename(machineId, cwd, path, wanted); FileEdit.Renamed }
    }

    /** Moves [paths] to the machine's trash (`files/trash`), then reads the folder again; the report carries Undo's ids. */
    internal fun trash(paths: List<String>, report: (FileEdit) -> Unit) {
        if (paths.isEmpty()) return
        edit(null, restoring = false, report) { FileEdit.Trashed(paths, api.trash(machineId, cwd, paths).map { it.trashId }) }
    }

    /** Undo: puts back what [trash] took (`files/restore`), then reads the folder again. [name] is what a 409 `exists` names. */
    internal fun restore(trashIds: List<String>, name: String, report: (FileEdit) -> Unit) {
        if (trashIds.isEmpty()) return
        edit(name, restoring = true, report) { api.restore(machineId, trashIds); FileEdit.Restored }
    }

    /**
     * Where changes run: on the page's dispatcher but not in its job, so one runs to its end when the page closes
     * meanwhile. The machine may already have done it, and the window's toast still says so, with Undo, as iOS's task does.
     */
    private val edits = CoroutineScope(scope.coroutineContext.minusKey(Job) + SupervisorJob())

    /** Runs a change in [edits], reads the folder again when it happened, and reports it. */
    private fun edit(name: String?, restoring: Boolean, report: (FileEdit) -> Unit, work: suspend () -> FileEdit) {
        edits.launch {
            val result = try { work() } catch (cancelled: CancellationException) { throw cancelled }
                catch (error: Exception) { FileEdit.Failed(editRefusal(error, name), restoring) }
            if (result !is FileEdit.Failed) directory()
            report(result)
        }
    }

    /** Whether this machine's hub hands out old versions: the Git page compares documents and pictures then. */
    val comparesVersions: Boolean get() = api.comparesVersions(machineId)

    /** Whether this machine's hub advertises `git_write` for Git write and branch PR actions. */
    val writesGit: Boolean get() = api.writesGit(machineId)

    /** Whether this machine's hub advertises `git_review` for line-level code review. */
    val reviewsChanges: Boolean get() = api.reviewsChanges(machineId)

    fun dismissGitWriteRefusal() {
        mutable.update { it.copy(gitWriteRefusal = null) }
    }

    /** Stages or unstages [paths], automatically updating Git status on completion. */
    fun stageFiles(paths: List<String>, unstage: Boolean, onDone: ((String?) -> Unit)? = null) {
        if (paths.isEmpty()) return
        val busyKey = if (paths.size == 1) "stage:${paths.first()}" else "stage:all"
        runGitWrite(busyKey, onDone = onDone) {
            api.stage(machineId, gitWorkdir(), paths, unstage)
        }
    }

    /** Stages all changes, or unstages all if every file is already fully staged. */
    fun toggleStageAll(onDone: ((String?) -> Unit)? = null) {
        val git = state.value.git ?: return
        if (git.files.isEmpty()) return
        stageFiles(git.files.map { it.path }, unstage = git.allStaged, onDone = onDone)
    }

    /** Commits staged changes with [message]; returns true through [onCommitted] when a commit was created. */
    fun commitChanges(message: String, onCommitted: ((SessionGitCommit?) -> Unit)? = null) {
        val trimmed = message.trim()
        val git = state.value.git
        if (trimmed.isEmpty() || git == null || git.branch.isNullOrBlank() || git.stagedCount == 0) return
        runGitWrite("commit", onSuccess = { result ->
            onCommitted?.invoke(result.commit)
        }) {
            api.commit(machineId, gitWorkdir(), trimmed)
        }
    }

    /** Pushes the current branch (setting upstream when [setUpstream] is true). */
    fun pushBranch(setUpstream: Boolean, onPushed: (() -> Unit)? = null) {
        val git = state.value.git ?: return
        if (git.branch.isNullOrBlank()) return
        runGitWrite("push", onSuccess = { _ -> onPushed?.invoke() }) {
            api.push(machineId, gitWorkdir(), setUpstream)
        }
    }

    /** Loads local and remote branches for the repository (`GET …/git/branches`). */
    fun loadBranches() {
        branchesJob?.cancel()
        val generation = ++branchesGeneration
        mutable.update { it.copy(branchesLoading = true, branchesError = null) }
        branchesJob = scope.launch {
            try {
                val result = api.branches(machineId, gitWorkdir())
                if (generation == branchesGeneration) {
                    mutable.update { it.copy(branches = result, branchesLoading = false, branchesError = null) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (generation == branchesGeneration) {
                    val refusal = parseRefusal(error)
                    mutable.update { it.copy(branchesLoading = false, branchesError = refusal.detail) }
                }
            }
        }
    }

    /** Switches to [branch] or creates it when [create] is true. */
    fun switchToBranch(
        branch: String,
        create: Boolean = false,
        from: String? = null,
        onSwitched: (() -> Unit)? = null,
    ) {
        val trimmed = branch.trim()
        if (!isValidBranchName(trimmed)) return
        val busyKey = if (create) "switch:create:$trimmed" else "switch:$trimmed"
        runGitWrite(busyKey, onSuccess = { _ ->
            loadBranches()
            onSwitched?.invoke()
        }) {
            api.switchBranch(machineId, gitWorkdir(), trimmed, create, from?.trim()?.takeIf(String::isNotEmpty))
        }
    }

    /** Loads stash entries (`POST …/git/stash` with `op = list`). */
    fun loadStashes() {
        val busyKey = "stash:list"
        if (state.value.gitWriteBusy != null) return
        mutable.update { it.copy(stashesLoading = true, stashesError = null, gitWriteBusy = busyKey) }
        gitWriteJob = scope.launch {
            try {
                val result = api.stash(machineId, gitWorkdir(), SessionGitStashRequest(op = SessionGitStashOp.LIST))
                mutable.update {
                    it.copy(
                        stashes = result.stashes,
                        stashesLoading = false,
                        stashesError = null,
                        gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy,
                    )
                }
            } catch (cancelled: CancellationException) {
                mutable.update {
                    it.copy(
                        stashesLoading = false,
                        gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy,
                    )
                }
                throw cancelled
            } catch (error: Exception) {
                val refusal = parseRefusal(error)
                mutable.update {
                    it.copy(
                        stashesLoading = false,
                        stashesError = refusal.detail,
                        gitWriteRefusal = refusal,
                        gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy,
                    )
                }
            }
        }
    }

    /** Pushes uncommitted changes onto the stash stack. */
    fun pushStash(message: String, untracked: Boolean, onStashed: (() -> Unit)? = null) {
        runGitWrite("stash:push", onSuccess = { result ->
            mutable.update { it.copy(stashes = result.stashes, stashesError = null) }
            onStashed?.invoke()
        }) {
            api.stash(
                machineId,
                gitWorkdir(),
                SessionGitStashRequest(
                    op = SessionGitStashOp.PUSH,
                    message = message.trim().takeIf(String::isNotEmpty),
                    untracked = untracked,
                ),
            )
        }
    }

    /** Applies, pops, or drops [entry] using its verified object ID. */
    fun mutateStash(op: SessionGitStashOp, entry: SessionGitStashEntry, onDone: (() -> Unit)? = null) {
        if (op !in setOf(SessionGitStashOp.APPLY, SessionGitStashOp.POP, SessionGitStashOp.DROP)) return
        if (!entry.hasIdentity) return
        val oid = entry.oid ?: return
        runGitWrite(
            busyKey = "stash:${op.wire}:${entry.index}",
            onSuccess = { result ->
                mutable.update { it.copy(stashes = result.stashes, stashesError = null) }
                onDone?.invoke()
            },
            onRefused = {
                loadStashes()
            },
        ) {
            api.stash(
                machineId,
                gitWorkdir(),
                SessionGitStashRequest(op = op, index = entry.index, oid = oid),
            )
        }
    }

    /** Reads the current branch's pull request (`GET …/git/pr`). */
    fun loadPullRequest(force: Boolean = false) {
        val git = state.value.git
        if (!writesGit || git == null || !git.isRepo || git.branch.isNullOrBlank()) {
            prJob?.cancel()
            lastPrFingerprint = null
            mutable.update { it.copy(prAnswer = null, prLoading = false, prError = null, prErrorCode = null) }
            return
        }
        val fingerprint = prFingerprint(git)
        if (!force && fingerprint == lastPrFingerprint && (state.value.prAnswer != null || state.value.prError != null)) {
            return
        }
        lastPrFingerprint = fingerprint
        prJob?.cancel()
        val generation = ++prGeneration
        mutable.update { it.copy(prLoading = true, prError = null, prErrorCode = null) }
        prJob = scope.launch {
            try {
                val answer = api.pullRequest(machineId, gitWorkdir())
                if (generation == prGeneration) {
                    mutable.update { it.copy(prAnswer = answer, prLoading = false, prError = null, prErrorCode = null) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (generation == prGeneration) {
                    val refusal = parseRefusal(error)
                    mutable.update {
                        it.copy(
                            prLoading = false,
                            prError = refusal.detail,
                            prErrorCode = refusal.code.takeUnless { c -> c == SessionGitWriteErrorCode.UNKNOWN },
                        )
                    }
                }
            }
        }
    }

    /** Creates a pull request for the current pushed branch (`POST …/git/pr`). */
    fun createPullRequest(request: SessionGitPrCreateRequest, onCreated: ((SessionGitPullRequestAnswer) -> Unit)? = null) {
        if (request.title.isBlank()) return
        if (state.value.gitWriteBusy != null) return
        val busyKey = "pr:create"
        mutable.update { it.copy(gitWriteBusy = busyKey, gitWriteRefusal = null) }
        gitWriteJob = scope.launch {
            try {
                val answer = api.createPullRequest(machineId, gitWorkdir(), request)
                mutable.update {
                    it.copy(
                        prAnswer = answer,
                        prError = null,
                        prErrorCode = null,
                        gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy,
                    )
                }
                onCreated?.invoke(answer)
            } catch (cancelled: CancellationException) {
                mutable.update { it.copy(gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy) }
                throw cancelled
            } catch (error: Exception) {
                val refusal = parseRefusal(error)
                mutable.update {
                    it.copy(
                        gitWriteRefusal = refusal,
                        gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy,
                    )
                }
            }
        }
    }

    /** Merges a pull request or toggles its auto-merge setting (`POST …/git/pr/merge`). */
    fun mergePullRequest(request: SessionGitPrMergeRequest, onMerged: ((SessionGitPullRequestAnswer) -> Unit)? = null) {
        if (request.number <= 0 || state.value.gitWriteBusy != null) return
        val busyKey = when {
            request.autoOff -> "pr:auto_off"
            request.auto -> "pr:auto"
            else -> "pr:merge"
        }
        mutable.update { it.copy(gitWriteBusy = busyKey, gitWriteRefusal = null) }
        gitWriteJob = scope.launch {
            try {
                val answer = api.mergePullRequest(machineId, gitWorkdir(), request)
                mutable.update {
                    it.copy(
                        prAnswer = answer,
                        prError = null,
                        prErrorCode = null,
                        gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy,
                    )
                }
                refreshGit()
                onMerged?.invoke(answer)
            } catch (cancelled: CancellationException) {
                mutable.update { it.copy(gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy) }
                throw cancelled
            } catch (error: Exception) {
                val refusal = parseRefusal(error)
                mutable.update {
                    it.copy(
                        gitWriteRefusal = refusal,
                        gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy,
                    )
                }
            }
        }
    }

    private fun runGitWrite(
        busyKey: String,
        onSuccess: ((SessionGitWriteResult) -> Unit)? = null,
        onDone: ((String?) -> Unit)? = null,
        onRefused: (() -> Unit)? = null,
        call: suspend () -> SessionGitWriteResult,
    ) {
        if (state.value.gitWriteBusy != null || state.value.pulling) return
        mutable.update { it.copy(gitWriteBusy = busyKey, gitWriteRefusal = null) }
        gitWriteJob = scope.launch {
            try {
                val result = call()
                val updatedStatus = result.status
                mutable.update { current ->
                    val nextGit = updatedStatus ?: current.git
                    val headChanged = updatedStatus != null && updatedStatus.head?.hash != current.git?.head?.hash
                    current.copy(
                        git = nextGit,
                        gitError = false,
                        older = if (headChanged) emptyList() else current.older,
                        noMore = if (headChanged && updatedStatus != null) updatedStatus.commits.size < 30 else current.noMore,
                        gitWriteBusy = if (current.gitWriteBusy == busyKey) null else current.gitWriteBusy,
                    )
                }
                if (updatedStatus != null) {
                    maybeRefreshPullRequest(updatedStatus)
                } else {
                    refreshGit()
                }
                onSuccess?.invoke(result)
                onDone?.invoke(result.output)
            } catch (cancelled: CancellationException) {
                mutable.update { it.copy(gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy) }
                throw cancelled
            } catch (error: Exception) {
                val refusal = parseRefusal(error)
                mutable.update {
                    it.copy(
                        gitWriteRefusal = refusal,
                        gitWriteBusy = if (it.gitWriteBusy == busyKey) null else it.gitWriteBusy,
                    )
                }
                refreshGit()
                onRefused?.invoke()
            }
        }
    }

    private fun maybeRefreshPullRequest(status: SessionGitStatus) {
        if (!writesGit || !status.isRepo || status.branch.isNullOrBlank()) {
            lastPrFingerprint = null
            mutable.update { it.copy(prAnswer = null, prLoading = false, prError = null, prErrorCode = null) }
            return
        }
        val fp = prFingerprint(status)
        if (fp != lastPrFingerprint) {
            loadPullRequest(force = true)
        }
    }

    private fun prFingerprint(status: SessionGitStatus): String =
        "${status.branch.orEmpty()}|${status.upstream.orEmpty()}|${status.gone}|${status.ahead}|${status.head?.hash.orEmpty()}"

    private fun gitWorkdir(): String = state.value.git?.root?.takeIf(String::isNotBlank) ?: cwd

    /** Loads code review diffs for [scope] (`uncommitted`, `branch`, `turn`, `session`, `commit`). */
    fun loadReview(
        scope: GitReviewScopeKind = state.value.reviewState.scope,
        commitBase: String = state.value.reviewState.commitBase,
        branchBase: String? = null,
    ) {
        reviewJob?.cancel()
        val generation = ++reviewGeneration
        val resolvedCommitBase = commitBase.trim().ifEmpty {
            if (scope == GitReviewScopeKind.COMMIT) state.value.git?.commits?.firstOrNull()?.hash.orEmpty() else ""
        }
        mutable.update { current ->
            current.copy(
                reviewState = current.reviewState.copy(
                    scope = scope,
                    commitBase = resolvedCommitBase,
                    loading = true,
                    error = null,
                    errorCode = null,
                    loadedFiles = emptyMap(),
                    loadingFilePaths = emptySet(),
                ),
            )
        }
        if (scope == GitReviewScopeKind.COMMIT && resolvedCommitBase.isEmpty()) {
            mutable.update { current ->
                current.copy(
                    reviewState = current.reviewState.copy(
                        review = null,
                        loading = false,
                        error = null,
                        errorCode = "bad_base",
                    ),
                )
            }
            return
        }
        val target = when (scope) {
            GitReviewScopeKind.UNCOMMITTED -> GitReviewTargetSpec(scope = GitReviewScopeKind.UNCOMMITTED.wire)
            GitReviewScopeKind.BRANCH -> GitReviewTargetSpec(
                scope = GitReviewScopeKind.BRANCH.wire,
                base = branchBase?.trim()?.takeIf(String::isNotEmpty),
            )
            GitReviewScopeKind.COMMIT -> GitReviewTargetSpec(
                scope = GitReviewScopeKind.COMMIT.wire,
                base = resolvedCommitBase,
            )
            GitReviewScopeKind.TURN -> GitReviewTargetSpec(
                scope = GitReviewScopeKind.TURN.wire,
                session = sessionId.takeIf(String::isNotBlank),
            )
            GitReviewScopeKind.SESSION -> GitReviewTargetSpec(
                scope = GitReviewScopeKind.SESSION.wire,
                session = sessionId.takeIf(String::isNotBlank),
            )
            GitReviewScopeKind.UNKNOWN -> GitReviewTargetSpec(scope = GitReviewScopeKind.UNCOMMITTED.wire)
        }
        reviewJob = this.scope.launch {
            try {
                val result = api.review(machineId, gitWorkdir(), target)
                if (generation == reviewGeneration) {
                    mutable.update { current ->
                        current.copy(
                            reviewState = current.reviewState.copy(
                                review = result,
                                loading = false,
                                error = null,
                                errorCode = null,
                            ),
                        )
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (generation == reviewGeneration) {
                    val failure = (error as? HubFailure)
                        ?: generateSequence<Throwable>(error) { it.cause }.take(8).filterIsInstance<HubFailure>().firstOrNull()
                    val code = when {
                        failure?.status == 403 -> "read_only"
                        failure?.status in setOf(404, 405, 501) -> "hub_unsupported"
                        else -> failure?.code
                    }
                    mutable.update { current ->
                        current.copy(
                            reviewState = current.reviewState.copy(
                                review = null,
                                loading = false,
                                error = describe(error),
                                errorCode = code,
                            ),
                        )
                    }
                }
            }
        }
    }

    /** Fetches an individually requested large file diff (`file.big == true`) against the active review's pinned base. */
    fun loadReviewFile(file: GitReviewFile) {
        val currentReview = state.value.reviewState.review ?: return
        if (file.path in state.value.reviewState.loadingFilePaths) return
        val generation = reviewGeneration
        mutable.update { current ->
            current.copy(
                reviewState = current.reviewState.copy(
                    loadingFilePaths = current.reviewState.loadingFilePaths + file.path,
                ),
            )
        }
        val paths = listOfNotNull(file.oldPath?.takeIf(String::isNotBlank), file.path).distinct()
        val scopeKind = currentReview.scopeKind
        val target = when {
            scopeKind == GitReviewScopeKind.TURN || scopeKind == GitReviewScopeKind.SESSION -> GitReviewTargetSpec(
                scope = scopeKind.wire,
                session = currentReview.session ?: sessionId.takeIf(String::isNotBlank),
                base = currentReview.base.hash.takeIf(String::isNotBlank),
                target = currentReview.target?.hash?.takeIf(String::isNotBlank),
                live = currentReview.target?.hash.isNullOrBlank(),
                paths = paths,
            )
            currentReview.base.hash.isNotBlank() -> GitReviewTargetSpec(
                scope = GitReviewScopeKind.COMMIT.wire,
                base = currentReview.base.hash,
                paths = paths,
            )
            else -> GitReviewTargetSpec(
                scope = currentReview.scope,
                paths = paths,
            )
        }
        scope.launch {
            try {
                val single = api.review(machineId, gitWorkdir(), target)
                val matched = single.files.firstOrNull { it.path == file.path }
                if (generation == reviewGeneration) {
                    mutable.update { current ->
                        val nextLoaded = if (matched != null) current.reviewState.loadedFiles + (file.path to matched)
                        else current.reviewState.loadedFiles
                        current.copy(
                            reviewState = current.reviewState.copy(
                                loadedFiles = nextLoaded,
                                loadingFilePaths = current.reviewState.loadingFilePaths - file.path,
                            ),
                        )
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (generation == reviewGeneration) {
                    mutable.update { current ->
                        current.copy(
                            reviewState = current.reviewState.copy(
                                loadingFilePaths = current.reviewState.loadingFilePaths - file.path,
                            ),
                        )
                    }
                }
            }
        }
    }

    /** Toggles viewed state for [path]; marking a file viewed also collapses its diff, unmarking expands it. */
    fun toggleReviewFileViewed(path: String) {
        mutable.update { current ->
            val rs = current.reviewState
            val nowViewed = path !in rs.viewedPaths
            val nextViewed = if (nowViewed) rs.viewedPaths + path else rs.viewedPaths - path
            val nextCollapsed = if (nowViewed) rs.collapsedPaths + path else rs.collapsedPaths - path
            current.copy(reviewState = rs.copy(viewedPaths = nextViewed, collapsedPaths = nextCollapsed))
        }
    }

    fun toggleReviewFileCollapsed(path: String) {
        mutable.update { current ->
            val rs = current.reviewState
            val nextCollapsed = if (path in rs.collapsedPaths) rs.collapsedPaths - path else rs.collapsedPaths + path
            current.copy(reviewState = rs.copy(collapsedPaths = nextCollapsed))
        }
    }

    fun upsertReviewComment(comment: ReviewLineComment) {
        val cleanBody = comment.body.trim()
        val cleanSuggestion = comment.suggestion?.trimEnd()?.takeIf { it.isNotBlank() }
        if (cleanBody.isEmpty() && cleanSuggestion == null) return
        val normalized = comment.copy(body = cleanBody, suggestion = cleanSuggestion)
        mutable.update { current ->
            val existing = current.reviewState.comments
            val index = existing.indexOfFirst { it.id == normalized.id }
            val updated = if (index >= 0) {
                existing.toMutableList().apply { this[index] = normalized }
            } else {
                existing + normalized
            }
            current.copy(reviewState = current.reviewState.copy(comments = updated))
        }
    }

    fun deleteReviewComment(id: String) {
        mutable.update { current ->
            current.copy(
                reviewState = current.reviewState.copy(
                    comments = current.reviewState.comments.filterNot { it.id == id },
                ),
            )
        }
    }

    fun updateReviewSummary(summary: String) {
        mutable.update { current ->
            current.copy(reviewState = current.reviewState.copy(summary = summary))
        }
    }

    fun clearReviewComments() {
        mutable.update { current ->
            current.copy(reviewState = current.reviewState.copy(comments = emptyList(), summary = ""))
        }
    }

    /** A version on the machine: the tree's file as it is, or git's copy (`git/blob`) in the node's cache. */
    private suspend fun side(root: String, path: String, rev: String, gone: Boolean): CompareSide = when {
        gone -> CompareSide(rev, null)
        rev == WORKTREE -> CompareSide(rev, joinRemotePath(root, path))
        else -> api.blob(machineId, root, path, rev).let { CompareSide(rev, if (it.missing) null else it.path) }
    }

    private suspend fun commit(root: String, hash: String): SessionGitShow =
        synchronized(shows) { shows[hash] } ?: api.show(machineId, root, hash).also { synchronized(shows) { shows[hash] = it } }

    companion object {
        private const val FIND_CACHE_TTL_MS = 60_000L
        private const val FIND_CACHE_MAX_DIRS = 12
    }
}

fun gitMark(status: SessionGitStatus?, path: String, directory: Boolean): String? = gitChange(status, path, directory)?.letter

/** The change of a file, or for a folder the first change inside it; null when unchanged or outside the repository. */
internal fun gitChange(status: SessionGitStatus?, path: String, directory: Boolean): SessionGitFile? {
    val root = status?.root?.trimEnd('/') ?: return null
    if (!path.startsWith("$root/")) return null
    val relative = path.removePrefix("$root/").trimEnd('/')
    if (!directory) return status.files.firstOrNull { it.path == relative }
    // A folder shows its first change, or a conflict inside it when there is one.
    val inside = status.files.filter { it.path.startsWith("$relative/") }
    return inside.firstOrNull { it.conflicted } ?: inside.firstOrNull()
}
