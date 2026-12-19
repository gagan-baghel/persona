package persona.spacepro.state

import android.content.Context
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import persona.core.contracts.HubScope
import persona.core.contracts.ImageLimits
import persona.core.contracts.ImageLimitsTable
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatComposerService
import persona.core.contracts.api.ComposerOperationException
import persona.core.contracts.api.MessageTransport
import persona.spacepro.R
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.photo.PendingPhoto
import persona.spacepro.photo.PhotoAttachmentReducer
import persona.spacepro.photo.PhotoCaptureActivity
import persona.spacepro.photo.PhotoEvent
import persona.spacepro.photo.PhotoFailure
import persona.spacepro.photo.PhotoMessage
import persona.spacepro.photo.PhotoSizingPolicy
import persona.spacepro.photo.PhotoStager
import persona.spacepro.photo.PhotoState
import java.io.File
import java.util.UUID

internal fun Map<SessionKey, List<PendingPhoto>>.withPhotos(
    sessionKey: SessionKey,
    photos: List<PendingPhoto>,
): Map<SessionKey, List<PendingPhoto>> = if (photos.isEmpty()) this - sessionKey else this + (sessionKey to photos)

/**
 * Coordinates headset camera capture, JPEG staging, attachment upload with connection-ready grace window,
 * failed-tile retry/removal, and stale capture file cleanup.
 */
internal class SpatialPhotoCoordinator(
    private val state: MutableStateFlow<SpatialUiState>,
    private val defaultScope: CoroutineScope,
    private val activeScopeProvider: () -> CoroutineScope?,
    private val activeHubScopeProvider: () -> HubScope?,
    private val activeComposerProvider: () -> ChatComposerService?,
    private val activeImageLimitsProvider: () -> ImageLimitsTable,
    private val hubStorageLock: Any = Any(),
    private val currentGenLocked: () -> Long = { 0L },
    private val deferredRestorePhotosProvider: () -> List<PendingPhoto> = { emptyList() },
    private val onPendingPhotosRemovedLocked: (SessionKey) -> Unit = {},
    private val onComposerPhotosMutatedLocked: (SessionKey) -> Unit = {},
    private val onComposerGenerationBumpedLocked: (SessionKey) -> Unit = {},
) {
    /** Photo-only stand-in words in the app's language, refreshed whenever a photo is attached. */
    @Volatile
    var photoOnlyWords: String = PhotoMessage.ENGLISH_PHOTO_ONLY

    /** Turns a capture into the JPEG that goes up; replaced in tests, which cannot decode images. */
    var photoStager: suspend (File, ImageLimits) -> File = PhotoStager::stage

    fun attachPhoto(
        context: Context,
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        expectedDictationOwner: SpatialDictationOwner? = null,
    ) {
        photoOnlyWords = SpatialLocale.wrapContext(context.applicationContext).getString(R.string.spacepro_photo_only_text)
        val photoId = beginPhotoCapture(
            sessionKey = sessionKey,
            expectedHubGen = expectedHubGen,
            expectedDictationOwner = expectedDictationOwner,
        ) ?: return
        try {
            PhotoCaptureActivity.launch(context.applicationContext, sessionKey, photoId)
        } catch (_: RuntimeException) {
            onPhotoCaptureFailed(sessionKey, photoId, PhotoFailure.CaptureFailed)
        }
    }

    /** Adds a Capturing tile and returns its id, or null when no photo can be taken now (Demo, offline, no room). */
    fun beginPhotoCapture(
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        expectedDictationOwner: SpatialDictationOwner? = null,
    ): String? {
        return synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return null
            val current = state.value
            if (isLockedByOtherDictationOwner(current, sessionKey, expectedDictationOwner)) return null
            if (current.workspaceMode == WorkspaceMode.Demo) {
                state.update { it.copy(photoNotice = PhotoFailure.DemoMode) }
                return null
            }
            if (activeComposerProvider() == null || activeHubScopeProvider() == null) {
                state.update { it.copy(photoNotice = PhotoFailure.Offline) }
                return null
            }
            // Photos of a message still on its way keep their slot: a failed send brings them back to the composer.
            val held = current.pendingPhotos[sessionKey].orEmpty().size + current.sendingPhotos[sessionKey].orEmpty().size
            if (PhotoSizingPolicy.roomFor(held, imageLimitsFor(sessionKey)) <= 0) return null
            val photoId = "photo-${UUID.randomUUID()}"
            val _ = reducePhotos(sessionKey, PhotoEvent.CaptureStarted(photoId, "$photoId.jpg"))
            // Bump composer generation without discarding an untouched restored draft until a photo is actually captured.
            onComposerGenerationBumpedLocked(sessionKey)
            // A new attempt replaces an earlier camera notice; a failure sets it again.
            state.update { it.copy(photoNotice = null) }
            photoId
        }
    }

    /** The image limits for [sessionKey]'s agent: its own row of the hub's table, else the top level (phone: `forAgent`). */
    private fun imageLimitsFor(sessionKey: SessionKey): ImageLimits =
        activeImageLimitsProvider().forAgent(state.value.sessions.firstOrNull { it.key == sessionKey }?.agent)

    /** The camera wrote [file] for [photoId]: stage it as a JPEG and send it to the session's computer. */
    fun onPhotoCaptured(sessionKey: SessionKey, photoId: String, file: File) {
        // The camera worked (for example after a Retry that allowed it): an earlier camera notice is no longer true.
        val accepted = synchronized(hubStorageLock) {
            state.update { it.copy(photoNotice = null) }
            val reduced = reducePhotos(sessionKey, PhotoEvent.Captured(photoId, file.absolutePath))
            if (reduced) {
                // Keep untouched restored-draft identity until staging succeeds so a staging failure
                // followed by tile removal still allows late delivery-receipt cleanup.
                onComposerGenerationBumpedLocked(sessionKey)
            }
            reduced
        }
        if (!accepted) {
            // No tile waits for this photo any more, typically because Android ended Persona while the camera was
            // open. It cannot be matched to a message, so say so instead of dropping it silently.
            deleteFile(file)
            state.update { it.copy(photoNotice = PhotoFailure.CaptureFailed) }
            return
        }
        val hubScope = activeHubScopeProvider()
        val activeScope = activeScopeProvider() ?: defaultScope
        val limits = imageLimitsFor(sessionKey)
        activeScope.launch {
            val staged = try {
                photoStager(file, limits)
            } catch (cancelled: CancellationException) {
                // The workspace went away mid-staging: the stager may already have written its copy.
                deleteFile(file)
                deleteFile(stagedFileFor(file))
                throw cancelled
            } catch (_: Exception) {
                deleteFile(file)
                synchronized(hubStorageLock) {
                    if (activeHubScopeProvider() === hubScope &&
                        reducePhotos(sessionKey, PhotoEvent.CaptureFailed(photoId, PhotoFailure.CaptureFailed))
                    ) {
                        onComposerGenerationBumpedLocked(sessionKey)
                    }
                }
                return@launch
            }
            val stagedOk = synchronized(hubStorageLock) {
                if (activeHubScopeProvider() !== hubScope) {
                    false
                } else {
                    val ok = reducePhotos(sessionKey, PhotoEvent.Staged(photoId, staged.absolutePath))
                    if (ok) {
                        onComposerPhotosMutatedLocked(sessionKey)
                    }
                    ok
                }
            }
            if (!stagedOk) {
                deleteFile(staged)
                return@launch
            }
            uploadStagedPhoto(sessionKey, photoId, staged)
        }
    }

    /**
     * Uploads a staged photo into the computer's attachments, waiting a little for the connection to catch up (it often
     * lags after the camera Activity). A failure keeps the file, so the tile's Retry sends it again.
     */
    suspend fun uploadStagedPhoto(sessionKey: SessionKey, photoId: String, staged: File) {
        val hubScope = activeHubScopeProvider()
        val service = activeComposerProvider()
        if (service == null) {
            val _ = reducePhotos(sessionKey, PhotoEvent.UploadFailed(photoId, PhotoFailure.UploadOffline, retryable = true))
            return
        }
        (service as? MessageTransport)?.readyToSend?.let { ready ->
            val _ = withTimeoutOrNull(UPLOAD_READY_WAIT_MILLIS) { ready.first { it } }
        }
        val event = try {
            PhotoEvent.Uploaded(photoId, service.upload(sessionKey, "$photoId.jpg", staged, "attachment"))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: ComposerOperationException) {
            val reason = PhotoAttachmentReducer.uploadFailureFor(error.text.key)
            PhotoEvent.UploadFailed(photoId, reason, reason.retryable)
        } catch (_: Exception) {
            PhotoEvent.UploadFailed(photoId, PhotoFailure.UploadFailed, retryable = true)
        }
        if (activeHubScopeProvider() !== hubScope) return
        if (!reducePhotos(sessionKey, event)) deleteFile(staged)
    }

    /** The capture did not produce a photo: Cancelled drops the tile silently; anything else stays as a Failed tile. */
    fun onPhotoCaptureFailed(sessionKey: SessionKey, photoId: String, reason: PhotoFailure) {
        synchronized(hubStorageLock) {
            val changed = reducePhotos(sessionKey, PhotoEvent.CaptureFailed(photoId, reason))
            if (changed) {
                onComposerGenerationBumpedLocked(sessionKey)
            }
            if (reason in setOf(PhotoFailure.NoCamera, PhotoFailure.NoCameraApp, PhotoFailure.PermissionDenied)) {
                state.update { it.copy(photoNotice = reason) }
            }
            if (changed && state.value.pendingPhotos[sessionKey].isNullOrEmpty()) {
                onPendingPhotosRemovedLocked(sessionKey)
            }
        }
    }

    private fun isLockedByOtherDictationOwner(
        current: SpatialUiState,
        sessionKey: SessionKey,
        expectedDictationOwner: SpatialDictationOwner?,
    ): Boolean = expectedDictationOwner != null &&
        current.activeDictationSessionKey == sessionKey &&
        current.activeDictationOwner != expectedDictationOwner

    fun removePendingPhoto(
        sessionKey: SessionKey,
        photoId: String,
        expectedHubGen: Long? = null,
        expectedDictationOwner: SpatialDictationOwner? = null,
    ) {
        val photo = synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            if (isLockedByOtherDictationOwner(state.value, sessionKey, expectedDictationOwner)) return
            val existing = state.value.pendingPhotos[sessionKey].orEmpty().firstOrNull { it.id == photoId } ?: return
            val _ = reducePhotos(sessionKey, PhotoEvent.Removed(photoId))
            val unstagedTile = existing.state is PhotoState.Capturing ||
                existing.state is PhotoState.Staging ||
                (existing.state is PhotoState.Failed && !existing.state.reason.afterCapture)
            if (unstagedTile) {
                onComposerGenerationBumpedLocked(sessionKey)
            } else {
                onComposerPhotosMutatedLocked(sessionKey)
            }
            onPendingPhotosRemovedLocked(sessionKey)
            existing
        }
        deleteLocalPhoto(photo)
    }

    /** The tile's Retry: sends a kept photo again, or opens the camera again when there is nothing to send. */
    fun retryPendingPhoto(
        context: Context,
        sessionKey: SessionKey,
        photoId: String,
        expectedHubGen: Long? = null,
        expectedDictationOwner: SpatialDictationOwner? = null,
    ) {
        val (failed, after, launchScope) = synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            if (isLockedByOtherDictationOwner(state.value, sessionKey, expectedDictationOwner)) return
            val before = state.value.pendingPhotos[sessionKey].orEmpty().firstOrNull { it.id == photoId } ?: return
            val failedState = before.state as? PhotoState.Failed ?: return
            if (!reducePhotos(sessionKey, PhotoEvent.RetryRequested(photoId))) return
            val next = state.value.pendingPhotos[sessionKey].orEmpty().firstOrNull { it.id == photoId } ?: return
            Triple(failedState, next, activeScopeProvider() ?: defaultScope)
        }
        when (after.state) {
            PhotoState.Uploading -> {
                val staged = File(after.localPath)
                launchScope.launch { uploadStagedPhoto(sessionKey, photoId, staged) }
            }
            PhotoState.Capturing -> try {
                PhotoCaptureActivity.launch(
                    context.applicationContext,
                    sessionKey,
                    photoId,
                    openSettingsIfBlocked = failed.reason == PhotoFailure.PermissionDenied,
                )
            } catch (_: RuntimeException) {
                onPhotoCaptureFailed(sessionKey, photoId, PhotoFailure.CaptureFailed)
            }
            else -> Unit
        }
    }

    /** Applies [event] to [sessionKey]'s photos; false when the photo is no longer there (removed or sent). */
    private fun reducePhotos(sessionKey: SessionKey, event: PhotoEvent): Boolean {
        var known = false
        state.update { current ->
            val list = current.pendingPhotos[sessionKey].orEmpty()
            known = event is PhotoEvent.CaptureStarted || list.any { it.id == event.id }
            if (!known) return@update current
            current.copy(pendingPhotos = current.pendingPhotos.withPhotos(sessionKey, PhotoAttachmentReducer.reduce(list, event)))
        }
        return known
    }

    fun deleteLocalPhoto(photo: PendingPhoto) {
        if (photo.localPath.isNotBlank()) deleteFile(File(photo.localPath))
    }

    /** Where [PhotoStager.stage] writes the upload copy of [source]. */
    private fun stagedFileFor(source: File): File = File(source.parentFile, "upload-${source.nameWithoutExtension}.jpg")

    /**
     * Clears what earlier runs left in the capture [directory] (a process killed mid-send, a cancelled staging), keeping
     * the files a photo in the composer, or one being sent, still points at. Files written since [sweptBefore] stay too:
     * the camera may still be writing one for a capture that outlived the app's process.
     */
    fun sweepPhotoCaptures(
        directory: File,
        sweptBefore: Long = System.currentTimeMillis() - CAPTURE_SWEEP_GRACE_MILLIS,
    ) {
        val current = state.value
        val kept = (
            current.pendingPhotos.values.flatten() +
                current.sendingPhotos.values.flatten() +
                deferredRestorePhotosProvider()
            )
            .mapNotNull { photo -> photo.localPath.takeIf { it.isNotBlank() }?.let { File(it).absoluteFile } }
            .toSet()
        directory.listFiles()
            ?.filter { it.isFile && it.absoluteFile !in kept && it.lastModified() < sweptBefore }
            ?.forEach(::deleteFile)
    }

    private fun deleteFile(file: File) {
        if (file.exists() && !file.delete()) file.deleteOnExit()
    }

    companion object {
        /** How long a photo upload waits for the connection to catch up after the camera (the phone waits as long). */
        const val UPLOAD_READY_WAIT_MILLIS = 15_000L
        /** How old a capture file must be before the start-up sweep may delete it. */
        const val CAPTURE_SWEEP_GRACE_MILLIS = 10 * 60 * 1000L
    }
}
