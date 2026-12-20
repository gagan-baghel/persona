package persona.core.contracts.api

import persona.core.contracts.HubScope
import persona.core.contracts.generated.GroupID
import persona.core.contracts.SessionKey
import kotlinx.coroutines.flow.Flow
import kotlinx.serialization.Serializable

/** Keys are local to one hub and pairing generation. Keep share IDs stable across recreation. */
sealed interface DraftKey {
    data class Chat(val session: SessionKey) : DraftKey
    data class Assistant(val conversation: String = "main") : DraftKey
    data class Share(val id: String) : DraftKey
    data class LarkReply(val feedId: String, val threadId: String = "") : DraftKey
    data class InboxReply(val itemId: String) : DraftKey
    /** The original pairing stays part of the id when meshes merge. A null group tracks an unresolved creation. */
    data class Collab(val origin: HubScope, val storage: HubScope, val manager: String, val group: GroupID?) : DraftKey
}

/** [Video]: a video from the photo picker, sent as a `<persona-file kind="video">` tag (docs/protocol/protocol.md "Sending videos"). */
@Serializable
enum class DraftAttachmentType { Image, File, Video }

@Serializable
enum class DraftUploadState { Pending, Uploading, Uploaded, Failed, Invalid }

@Serializable
data class DraftAttachment(
    val id: String,
    val type: DraftAttachmentType,
    val uri: String,
    val name: String,
    val size: Long? = null,
    val uploadState: DraftUploadState = DraftUploadState.Pending,
    val uploadedPath: String? = null,
    val error: String? = null,
    /** A video's length in seconds, when the phone could read it. */
    val duration: Double? = null,
    /** Scaled/staged JPEG byte count for an inline photo, used for hub body-budget accounting. */
    val scaledBytes: Long? = null,
    /** A long picture's slice plan, so a restored draft keeps its picture count and its note (#35218); absent otherwise. */
    val slices: DraftImageSlices? = null,
)

/**
 * How a long picture is cut into ordered slices (#35106, docs/protocol/protocol.md "Pictures in a message"): slices
 * [shortSide] px across at JPEG [quality] (percent), the first [kept] of [total] going in the message.
 */
@Serializable
data class DraftImageSlices(val shortSide: Int, val quality: Int, val kept: Int, val total: Int)

/** History changes on transcript replacement; list rev changes on ordinary messages too. */
@Serializable
data class DraftSessionVersion(val history: String? = null, val instance: String? = null, val replaced: Boolean = false) {
    fun differsFrom(current: DraftSessionVersion): Boolean =
        (history != null && current.history != null && history != current.history) ||
            (instance != null && current.instance != null && instance != current.instance)
}

data class DraftSnapshot(
    val scope: HubScope, val key: DraftKey, val text: String = "", val version: Long = 0,
    val attachments: List<DraftAttachment> = emptyList(),
    val sessionVersion: DraftSessionVersion? = null,
    val hasPickedSavedPrompt: Boolean = false,
)

interface DraftRepository {
    /** Whether attachments and session versions are stored as structured fields rather than in the text. */
    val structured: Boolean get() = false
    fun observe(key: DraftKey): Flow<DraftSnapshot>
    suspend fun read(key: DraftKey): DraftSnapshot
    /** Compare-and-set, including clears. Returns only after the write commits. */
    suspend fun save(key: DraftKey, text: String, expectedVersion: Long): DraftSnapshot
    suspend fun save(
        key: DraftKey, text: String, expectedVersion: Long,
        attachments: List<DraftAttachment>, sessionVersion: DraftSessionVersion?,
    ): DraftSnapshot {
        check(attachments.isEmpty() && sessionVersion == null) { "Structured drafts are not supported" }
        return save(key, text, expectedVersion)
    }
    /** Structured stores can also keep the provenance of an unchanged saved-prompt body. */
    suspend fun save(
        key: DraftKey, text: String, expectedVersion: Long,
        attachments: List<DraftAttachment>, sessionVersion: DraftSessionVersion?, hasPickedSavedPrompt: Boolean,
    ): DraftSnapshot = save(key, text, expectedVersion, attachments, sessionVersion)
}

/** Callers clear only the submitted editor revision, and only after this call succeeds. */
interface DraftMessageSender {
    suspend fun sendDraft(session: SessionKey, draft: DraftSnapshot, clientMessageId: String)
}
