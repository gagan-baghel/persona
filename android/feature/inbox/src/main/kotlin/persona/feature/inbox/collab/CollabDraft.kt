package persona.feature.inbox.collab

import androidx.lifecycle.SavedStateHandle
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.DraftKey
import persona.core.contracts.api.DraftRepository
import persona.core.contracts.generated.ExtensionMessagingOutgoing
import persona.core.contracts.generated.ParticipantBinding
import persona.core.contracts.generated.ParticipantID

/** One editor revision, including the exact request if its receipt has not been reconciled. */
@Serializable
internal data class CollabDraft(
    val text: String = "",
    val selected: List<ParticipantID> = emptyList(),
    val bindings: Map<String, ParticipantBinding> = emptyMap(),
    val pending: ExtensionMessagingOutgoing? = null,
    val topic: String? = null,
    val creating: Boolean = false,
)

/** The app's existing pairing-scoped draft store owns durability and compare-and-set. No background sender. */
internal class CollabDraftJournal(
    private val repository: DraftRepository?,
    private val key: DraftKey.Collab,
    private val saved: SavedStateHandle,
) {
    private val writes = Mutex()
    private var version: Long? = null
    private var committed = CollabDraft()
    private var stale = false
    val loaded get() = repository == null || version != null
    var current = saved.get<String>("editor")?.let { JsonCodec.decodeFromString<CollabDraft>(it) } ?: CollabDraft()
        set(value) {
            field = value
            // Lightweight hosts without the app database still support saved-state restoration.
            if (repository == null) saved["editor"] = JsonCodec.encodeToString(value)
        }

    suspend fun restore() {
        if (loaded || repository == null) return
        val row = repository.read(key)
        val draft = if (row.text.isEmpty()) CollabDraft() else JsonCodec.decodeFromString<CollabDraft>(row.text)
        version = row.version
        committed = draft
        current = draft
    }

    /** Only an explicit request to replace this editor may release a version conflict. */
    fun useSavedVersion() {
        version = null
        stale = false
    }

    /** Claim a fresh revision even for an unchanged retry so a stale window cannot post an old envelope. */
    suspend fun flush(claim: Boolean): Boolean {
        if (repository == null) return true
        return withContext(NonCancellable) {
            writes.withLock {
                if (stale) return@withLock false
                val expected = version ?: return@withLock !claim
                val draft = current
                if (!claim && committed == draft) return@withLock true
                val text = if (draft == CollabDraft()) "" else JsonCodec.encodeToString(draft)
                try {
                    version = repository.save(key, text, expected).version
                } catch (error: IllegalStateException) {
                    if (repository.read(key).version == expected) throw error
                    stale = true
                    return@withLock false
                }
                committed = draft
                true
            }
        }
    }
}
