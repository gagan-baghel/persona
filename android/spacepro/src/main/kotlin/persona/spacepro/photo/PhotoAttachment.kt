package persona.spacepro.photo

import persona.core.contracts.CoreText

/** Why a headset photo could not be taken or sent; the panes turn each into plain words. */
enum class PhotoFailure {
    NoCamera,
    NoCameraApp,
    PermissionDenied,
    Cancelled,
    CaptureFailed,

    /** No hub to send a photo to, so none was taken; only the notice strip says so. */
    Offline,
    UploadOffline,
    UploadTooLarge,
    UploadUnsupported,
    UploadFailed,
    DemoMode,
    ;

    /**
     * Whether trying again can help: a missing camera, a photo that is too large, a hub or computer that needs an
     * update, or Demo mode cannot.
     */
    val retryable: Boolean
        get() = this !in setOf(NoCamera, NoCameraApp, UploadTooLarge, UploadUnsupported, DemoMode)

    /** Failures that happen after the photo was taken: a retry sends the kept file again instead of reopening the camera. */
    val afterCapture: Boolean
        get() = this in setOf(UploadOffline, UploadTooLarge, UploadUnsupported, UploadFailed)
}

sealed interface PhotoState {
    data object Capturing : PhotoState
    data object Staging : PhotoState
    data object Uploading : PhotoState
    /** On the computer at [remotePath]; the message carries the path in its `<attached_images>` block. */
    data class Ready(val remotePath: String) : PhotoState
    data class Failed(val reason: PhotoFailure, val retryable: Boolean) : PhotoState
}

/** One photo waiting in a conversation's composer. [localPath] is the capture, then the staged JPEG; blank before. */
data class PendingPhoto(
    val id: String,
    val localPath: String,
    val name: String,
    val state: PhotoState,
) {
    val busy: Boolean
        get() = state == PhotoState.Capturing || state == PhotoState.Staging || state == PhotoState.Uploading
}

sealed interface PhotoEvent {
    val id: String

    data class CaptureStarted(override val id: String, val name: String) : PhotoEvent
    data class Captured(override val id: String, val localPath: String) : PhotoEvent
    data class CaptureCancelled(override val id: String) : PhotoEvent
    data class CaptureFailed(override val id: String, val reason: PhotoFailure) : PhotoEvent
    data class Staged(override val id: String, val stagedPath: String) : PhotoEvent
    data class Uploaded(override val id: String, val remotePath: String) : PhotoEvent
    data class UploadFailed(override val id: String, val reason: PhotoFailure, val retryable: Boolean) : PhotoEvent
    data class Removed(override val id: String) : PhotoEvent
    data class RetryRequested(override val id: String) : PhotoEvent
}

/** The composer's pending photos as a pure state machine; events for unknown ids change nothing. */
object PhotoAttachmentReducer {
    fun reduce(list: List<PendingPhoto>, event: PhotoEvent): List<PendingPhoto> {
        if (event is PhotoEvent.CaptureStarted) {
            if (list.any { it.id == event.id }) return list
            return list + PendingPhoto(event.id, localPath = "", name = event.name, state = PhotoState.Capturing)
        }
        val current = list.firstOrNull { it.id == event.id } ?: return list
        val next: PendingPhoto? = when (event) {
            is PhotoEvent.CaptureStarted -> current
            is PhotoEvent.Captured -> current.copy(localPath = event.localPath, state = PhotoState.Staging)
            is PhotoEvent.CaptureCancelled -> null
            is PhotoEvent.Removed -> null
            is PhotoEvent.CaptureFailed -> if (event.reason == PhotoFailure.Cancelled) null else
                current.copy(localPath = "", state = PhotoState.Failed(event.reason, event.reason.retryable))
            is PhotoEvent.Staged -> current.copy(localPath = event.stagedPath, state = PhotoState.Uploading)
            is PhotoEvent.Uploaded -> current.copy(state = PhotoState.Ready(event.remotePath))
            is PhotoEvent.UploadFailed -> current.copy(state = PhotoState.Failed(event.reason, event.retryable))
            is PhotoEvent.RetryRequested -> when (val state = current.state) {
                is PhotoState.Failed -> when {
                    !state.retryable -> current
                    state.reason.afterCapture && current.localPath.isNotBlank() -> current.copy(state = PhotoState.Uploading)
                    else -> current.copy(localPath = "", state = PhotoState.Capturing)
                }
                else -> current
            }
        }
        return if (next == null) list.filterNot { it.id == event.id } else list.map { if (it.id == event.id) next else it }
    }

    /**
     * The hub client's upload failure as a photo failure. Spacepro has no `CoreText.words` resolver (only the phone app
     * installs one), so the key picks a `spacepro_photo_*` string instead of showing the English `shown` text.
     */
    fun uploadFailureFor(key: CoreText.Key): PhotoFailure = when (key) {
        CoreText.Key.ComposerUploadOffline -> PhotoFailure.UploadOffline
        CoreText.Key.UploadTooLarge, CoreText.Key.ComposerFileTooLarge -> PhotoFailure.UploadTooLarge
        CoreText.Key.UploadHubUnsupported, CoreText.Key.UploadNodeOutdated -> PhotoFailure.UploadUnsupported
        else -> PhotoFailure.UploadFailed
    }
}
