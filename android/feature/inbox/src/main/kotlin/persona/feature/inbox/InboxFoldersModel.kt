package persona.feature.inbox

import android.content.res.Resources
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.util.Locale
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CancellationException
import persona.core.contracts.FolderCrumb
import persona.core.contracts.FolderNode
import persona.core.contracts.InboxFolder
import persona.core.contracts.InboxFolderBy
import persona.core.contracts.InboxFolderItemFields
import persona.core.contracts.InboxFolderMove
import persona.core.contracts.InboxFolderSettingsPatch
import persona.core.contracts.InboxFolderState
import persona.core.contracts.InboxFolders
import persona.core.contracts.UnfiledSummary
import persona.core.contracts.api.hubCodedFailure
import persona.core.inbox.InboxRecord
import persona.core.inbox.InboxRepository
import persona.core.inbox.LarkContentSource

/** Precomputed folder bar state derived from the items matching the active non-folder filters. */
data class InboxFolderBarSnapshot(
    val folder: String,
    val crumbs: List<FolderCrumb>,
    val children: List<FolderNode>,
    val unfiled: UnfiledSummary,
) {
    val isUnfiled: Boolean get() = folder == InboxFolders.UNFILED_FILTER
    val showsChildrenStrip: Boolean get() = children.isNotEmpty() || (folder.isEmpty() && unfiled.count > 0)

    companion object {
        fun compute(
            items: List<InboxFolderItemFields>,
            folder: String,
            locale: Locale = Locale.getDefault(),
        ): InboxFolderBarSnapshot {
            val isUnfiled = folder == InboxFolders.UNFILED_FILTER
            return InboxFolderBarSnapshot(
                folder = folder,
                crumbs = InboxFolders.folderCrumbs(folder),
                children = if (isUnfiled) emptyList() else InboxFolders.childFolders(items, folder, locale),
                unfiled = InboxFolders.unfiledCount(items),
            )
        }
    }
}

/**
 * Folder badge label for an Inbox row: shown when folder browsing is visible and the row is filed under a path
 * different from the currently selected folder filter.
 */
internal fun rowFolderBadge(
    itemFolder: String?,
    activeFolder: String,
    foldersVisible: Boolean,
): String? {
    if (!foldersVisible) return null
    val path = itemFolder?.takeIf { it.isNotEmpty() } ?: return null
    if (path == activeFolder) return null
    return InboxFolders.folderName(path).takeIf { it.isNotEmpty() }
}

/** Confirmation toast text after a move completes. */
internal fun moveFolderNotice(res: Resources, move: InboxFolderMove, updated: InboxRecord): String = when (move) {
    is InboxFolderMove.Set -> {
        val resolved = updated.item.folder?.takeIf { it.isNotEmpty() } ?: InboxFolders.normalizeFolder(move.path)
        res.getString(R.string.inbox_folders_moved, resolved)
    }
    InboxFolderMove.Unfiled -> res.getString(R.string.inbox_folders_moved_none)
    InboxFolderMove.LetAiDecide -> res.getString(R.string.inbox_folders_moved_auto)
}

/**
 * Coordinates Inbox folder settings (`GET`/`PUT /api/v1/inbox/folders`) and item folder moves
 * (`PUT /api/v1/inbox/{id}/folder`), degrading cleanly on older hubs (404/405) and protecting against stale
 * responses overwriting newer operations or switched assistants.
 */
@Stable
class InboxFoldersController(private val repository: InboxRepository) {
    var state by mutableStateOf<InboxFolderState?>(null)
        private set

    /** False once an older hub answers 404/405 or returns null from [InboxRepository.inboxFolders]. */
    var supported by mutableStateOf(true)
        private set

    var loaded by mutableStateOf(false)
        private set

    var loading by mutableStateOf(false)
        private set

    var loadFailed by mutableStateOf(false)
        private set

    var savingSettings by mutableStateOf(false)
        private set

    var movingItemId by mutableStateOf<String?>(null)
        private set

    val enabled: Boolean get() = supported && state?.enabled == true
    val rules: String get() = state?.rules.orEmpty()
    val folders: List<InboxFolder> get() = state?.folders.orEmpty()

    private var activeManager: String? = null
    var activeContentSource: LarkContentSource? = null
        private set
    private var scopeInitialized = false
    private val scopeEpoch = AtomicLong(0L)
    private val settingsSeq = AtomicLong(0L)
    private val appliedSettingsSeq = AtomicLong(0L)
    private val loadSeq = AtomicLong(0L)
    private val saveSeq = AtomicLong(0L)
    private val moveSeq = AtomicLong(0L)

    /** Folder bar and row badges appear only when supported and either automatic filing is on or an item is filed. */
    fun isVisible(hasFiledItems: Boolean): Boolean = supported && (enabled || hasFiledItems)

    /** Prevents a stored folder filter from trapping the list when folder browsing is hidden. */
    fun effectiveFolder(stored: String, hasFiledItems: Boolean): String =
        if (isVisible(hasFiledItems)) stored else ""

    fun syncScope(manager: String?, contentSource: LarkContentSource? = activeContentSource) {
        if (!scopeInitialized) {
            scopeInitialized = true
            activeManager = manager
            activeContentSource = contentSource
            return
        }
        if (activeManager == manager && activeContentSource === contentSource) return
        activeManager = manager
        activeContentSource = contentSource
        resetState()
    }

    fun reset() {
        scopeInitialized = false
        activeManager = null
        activeContentSource = null
        resetState()
    }

    private fun resetState() {
        scopeEpoch.incrementAndGet()
        appliedSettingsSeq.set(settingsSeq.get())
        state = null
        supported = true
        loaded = false
        loading = false
        loadFailed = false
        savingSettings = false
        movingItemId = null
    }

    /** Loads folder settings for [manager]. 404/405 disables folder controls without error; transient errors allow retry. */
    suspend fun load(
        manager: String? = null,
        force: Boolean = false,
        contentSource: LarkContentSource? = activeContentSource,
    ) {
        syncScope(manager, contentSource)
        if (!force && (loaded || loading)) return
        val epoch = scopeEpoch.get()
        val seq = settingsSeq.incrementAndGet()
        val myLoadSeq = loadSeq.incrementAndGet()
        loading = true
        loadFailed = false
        try {
            val fresh = repository.inboxFolders(manager)
            if (epoch != scopeEpoch.get() || seq <= appliedSettingsSeq.get()) return
            appliedSettingsSeq.set(seq)
            if (fresh == null) {
                markUnsupported()
            } else {
                state = fresh
                supported = true
                loaded = true
                loadFailed = false
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (epoch != scopeEpoch.get() || seq <= appliedSettingsSeq.get()) return
            appliedSettingsSeq.set(seq)
            if (isUnsupportedHubError(e)) {
                markUnsupported()
            } else {
                loaded = false
                loadFailed = true
            }
        } finally {
            if (epoch == scopeEpoch.get() && loadSeq.get() == myLoadSeq) {
                loading = false
            }
        }
    }

    /** Saves automatic filing and folder rules for [manager]. Returns the authoritative server state on success. */
    suspend fun updateSettings(
        manager: String?,
        enabled: Boolean,
        rules: String,
        contentSource: LarkContentSource? = activeContentSource,
    ): Result<InboxFolderState> {
        syncScope(manager, contentSource)
        val epoch = scopeEpoch.get()
        val seq = settingsSeq.incrementAndGet()
        val mySaveSeq = saveSeq.incrementAndGet()
        savingSettings = true
        return try {
            val fresh = repository.updateInboxFolders(
                InboxFolderSettingsPatch(enabled = enabled, rules = rules),
                manager = manager,
            )
            if (epoch == scopeEpoch.get() && seq > appliedSettingsSeq.get()) {
                appliedSettingsSeq.set(seq)
                state = fresh
                supported = true
                loaded = true
                loadFailed = false
            }
            Result.success(fresh)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (epoch == scopeEpoch.get() && seq > appliedSettingsSeq.get() && isUnsupportedHubError(e)) {
                appliedSettingsSeq.set(seq)
                markUnsupported()
            }
            Result.failure(e)
        } finally {
            if (epoch == scopeEpoch.get() && saveSeq.get() == mySaveSeq) {
                savingSettings = false
            }
        }
    }

    /** Moves [record] to [move], guarding against stale responses overwriting a newer move or switched scope. */
    suspend fun move(record: InboxRecord, move: InboxFolderMove): Result<InboxRecord> {
        val epoch = scopeEpoch.get()
        val seq = moveSeq.incrementAndGet()
        movingItemId = record.item.id
        return try {
            val updated = repository.moveInboxItemFolder(record, move)
            Result.success(updated)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            // A 404 on PUT /api/v1/inbox/{id}/folder can mean the item no longer exists, not that the hub lacks folders.
            if (epoch == scopeEpoch.get() && isUnsupportedMoveError(e)) {
                markUnsupported()
            }
            Result.failure(e)
        } finally {
            if (epoch == scopeEpoch.get() && moveSeq.get() == seq) {
                movingItemId = null
            }
        }
    }

    private fun markUnsupported() {
        supported = false
        loaded = true
        loadFailed = false
        state = InboxFolderState(enabled = false, rules = "", folders = emptyList())
    }

    companion object {
        internal fun isUnsupportedHubError(error: Throwable): Boolean =
            error is UnsupportedOperationException || hubCodedFailure(error)?.status in setOf(404, 405)

        internal fun isUnsupportedMoveError(error: Throwable): Boolean =
            error is UnsupportedOperationException || hubCodedFailure(error)?.status == 405
    }
}

/** Editable form state for the Move-to-Folder sheet. */
@Stable
class InboxMoveFolderState(
    val record: InboxRecord,
) {
    var pathInput by mutableStateOf(record.item.folder.orEmpty())
    var busy by mutableStateOf(false)
    var errorMessage by mutableStateOf<String?>(null)

    val normalizedPath: String get() = InboxFolders.normalizeFolder(pathInput)
    val hasRawInput: Boolean get() = pathInput.trim().isNotEmpty()
    val isInvalidInput: Boolean get() = hasRawInput && normalizedPath.isEmpty()
    val canMoveToPath: Boolean get() = !busy && normalizedPath.isNotEmpty()

    /** Disabled when already explicitly filed as manual Unfiled (`folder_by == "user"` and empty folder). */
    val canMarkUnfiled: Boolean
        get() = !busy && !(record.item.folderBy == InboxFolderBy.USER && record.item.folder.isNullOrEmpty())

    /** Disabled when untouched by user or model and currently unfiled. */
    val canLetAiDecide: Boolean
        get() = !busy && (record.item.folderBy != null || !record.item.folder.isNullOrEmpty())

    private val initialNormalized = InboxFolders.normalizeFolder(record.item.folder.orEmpty())

    fun filteredSuggestions(
        knownSuggestions: List<String>,
        hubFolders: List<InboxFolder>,
        locale: Locale = Locale.getDefault(),
        limit: Int = 8,
    ): List<String> {
        val normalized = normalizedPath
        val merged = mergedSuggestions(knownSuggestions, hubFolders, locale)
        val showAllOnInitial = normalized.isEmpty() || normalized == initialNormalized
        return merged.filter { folder ->
            folder != normalized && (showAllOnInitial || folder.contains(normalized, ignoreCase = true))
        }.take(limit)
    }

    companion object {
        fun mergedSuggestions(
            known: List<String>,
            hubFolders: List<InboxFolder>,
            locale: Locale = Locale.getDefault(),
        ): List<String> {
            val itemFields = known.filter { it.isNotEmpty() }.map { InboxFolderItemFields(folder = it) }
            return InboxFolders.knownFolders(itemFields, extraFolders = hubFolders, locale = locale)
        }
    }
}
