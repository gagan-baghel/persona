package persona.feature.inbox

import android.content.Context
import android.content.res.Resources
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.net.Uri
import android.provider.OpenableColumns
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import persona.core.contracts.api.LarkAttachmentKind
import persona.core.contracts.api.LarkAttachmentLimits
import persona.core.contracts.api.LarkAttachmentOfflineException
import persona.core.contracts.api.LarkAttachmentReceiptMissing
import persona.core.contracts.api.LarkAttachmentRoute
import persona.core.contracts.api.LarkAttachmentUpload
import persona.core.designsystem.decodeSampledBitmap
import persona.core.designsystem.jpegBytes
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import java.io.File
import java.util.Locale
import java.util.UUID
import kotlin.math.roundToInt

private const val LARK_THUMBNAIL_MAX_SIDE = 192
private const val LARK_STREAM_BUFFER_BYTES = 64 * 1024

private fun File.deleteQuietly() {
    try {
        val _ = delete()
    } catch (_: Exception) {
    }
}

/** One locally staged Feishu image or file waiting in the composer tray. */
data class LarkStagedAttachment(
    val id: String = UUID.randomUUID().toString(),
    val clientId: String = UUID.randomUUID().toString(),
    val kind: LarkAttachmentKind,
    val name: String,
    val mime: String,
    val file: File,
    val size: Long,
    val thumbnail: ImageBitmap? = null,
    val sending: Boolean = false,
    val error: String? = null,
    val outcomeUnknown: Boolean = false,
) {
    /** A file whose previous upload outcome is unknown must be checked in chat rather than resent automatically. */
    val canSend: Boolean get() = !sending && !(kind == LarkAttachmentKind.File && outcomeUnknown)
}

/** Result of admitting [incoming] picks into the remaining slots of a 4-item Feishu batch. */
data class LarkAttachmentPickFit<T>(
    val take: List<T>,
    val dropped: Int,
)

/** Fits [incoming] into the remaining capacity out of [LarkAttachmentLimits.MAX_BATCH]. */
fun <T> fitLarkAttachmentPick(existingCount: Int, incoming: List<T>): LarkAttachmentPickFit<T> {
    val room = (LarkAttachmentLimits.MAX_BATCH - existingCount).coerceAtLeast(0)
    val take = incoming.take(room)
    return LarkAttachmentPickFit(take = take, dropped = (incoming.size - take.size).coerceAtLeast(0))
}

/** Human-readable byte size for staged file cards (binary KiB/MiB thresholds matching attachment caps). */
fun formatLarkAttachmentSize(bytes: Long): String {
    val safe = bytes.coerceAtLeast(0L)
    return when {
        safe < 1024L -> "$safe B"
        safe < 1024L * 1024L -> String.format(Locale.US, "%.1f KB", safe / 1024.0)
        else -> String.format(Locale.US, "%.1f MB", safe / (1024.0 * 1024.0))
    }
}

/** Older Persona servers or Lark extensions without attachment endpoints answer 404, 405, or 501. */
fun isLarkAttachmentUnsupportedStatus(error: Throwable): Boolean =
    (error as? HubFailure)?.status in setOf(404, 405, 501)

/**
 * Matches Web `fileOutcomeUnknown`, iOS `LarkChatOutbox`, and `docs/extensions/lark-attachments.md`: a file upload
 * interrupted by a timeout, 5xx, 408, or unreadable receipt may already have landed in Feishu and must not be resent
 * blindly; confirmed pre-send offline/local refusals and pre-connect failures remain retryable.
 */
fun isLarkFileOutcomeUnknown(error: Throwable): Boolean {
    if (error is LarkAttachmentOfflineException || error is IllegalArgumentException) return false
    if (error is LarkAttachmentReceiptMissing) return true
    if (error is HubFailure) {
        val status = error.status
        if (status != null) return status >= 500 || status == 408
        return error.kind !in setOf(
            HubError.NoNetwork,
            HubError.AddressNotFound,
            HubError.ConnectionRefused,
            HubError.Unreachable,
            HubError.PairingExpired,
            HubError.TlsRequired,
            HubError.CertificateMismatch,
        )
    }
    return true
}

/** User-facing validation failure while staging a picked photo or file. */
class LarkAttachmentStageException(val userMessage: String) : IllegalArgumentException(userMessage)

/** Snapshot observed by the Feishu composer attachment bar and send button. */
data class LarkAttachmentDraftState(
    val items: List<LarkStagedAttachment> = emptyList(),
    val stagingCount: Int = 0,
    val sending: Boolean = false,
    val notice: String? = null,
) {
    val hasAttachments: Boolean get() = items.isNotEmpty()
    val hasSendableAttachments: Boolean get() = items.any { it.canSend }
    val hasUnknownFile: Boolean get() = items.any { it.kind == LarkAttachmentKind.File && it.outcomeUnknown }
    val roomLeft: Int get() = (LarkAttachmentLimits.MAX_BATCH - items.size - stagingCount).coerceAtLeast(0)
    val canAddMore: Boolean get() = roomLeft > 0 && !sending
}

/**
 * Manages staged Feishu attachments for one chat or thread composer: enforces count/size limits, prevents duplicate
 * submissions, uploads sequentially, preserves unsent/failed items on error, and cleans up temporary copies.
 */
class LarkAttachmentDraftController {
    private val mutableState = MutableStateFlow(LarkAttachmentDraftState())
    val state: StateFlow<LarkAttachmentDraftState> = mutableState.asStateFlow()
    private val sendLock = Mutex()

    fun addStaged(items: List<LarkStagedAttachment>, notice: String? = null) {
        if (items.isEmpty() && notice == null) return
        mutableState.update { current ->
            val fit = fitLarkAttachmentPick(current.items.size, items)
            items.drop(fit.take.size).forEach { it.file.deleteQuietly() }
            current.copy(
                items = current.items + fit.take,
                notice = notice ?: current.notice,
            )
        }
    }

    fun showNotice(message: String) {
        mutableState.update { it.copy(notice = message) }
    }

    fun dismissNotice() {
        mutableState.update { it.copy(notice = null) }
    }

    fun remove(id: String) {
        var removed: LarkStagedAttachment? = null
        mutableState.update { current ->
            val target = current.items.firstOrNull { it.id == id } ?: return@update current
            if (target.sending) return@update current
            removed = target
            val remaining = current.items.filterNot { it.id == id }
            current.copy(
                items = remaining,
                notice = if (remaining.isEmpty()) null else current.notice,
            )
        }
        removed?.file?.deleteQuietly()
    }

    fun clearAll() {
        val doomed = mutableState.value.items
        mutableState.value = LarkAttachmentDraftState()
        doomed.forEach { it.file.deleteQuietly() }
    }

    /** Stages picked Android URIs off the main thread, enforcing the 4-item batch cap and per-kind size limits. */
    suspend fun stageUris(
        context: Context,
        uris: List<Uri>,
        preferImage: Boolean,
        resources: Resources = context.resources,
        stager: suspend (Context, Uri, Boolean) -> LarkStagedAttachment = ::stageLarkAttachmentFromUri,
    ) {
        if (uris.isEmpty()) return
        val current = mutableState.value
        val fit = fitLarkAttachmentPick(current.items.size + current.stagingCount, uris)
        var firstError: String? = if (fit.dropped > 0) {
            resources.getQuantityString(R.plurals.inbox_lark_attach_too_many, fit.dropped, fit.dropped)
        } else null
        if (fit.take.isEmpty()) {
            firstError?.let(::showNotice)
            return
        }
        mutableState.update { it.copy(stagingCount = it.stagingCount + fit.take.size, notice = firstError) }
        for (uri in fit.take) {
            try {
                val staged = withContext(Dispatchers.IO) { stager(context, uri, preferImage) }
                mutableState.update { now ->
                    if (now.items.size >= LarkAttachmentLimits.MAX_BATCH) {
                        staged.file.deleteQuietly()
                        now.copy(
                            stagingCount = (now.stagingCount - 1).coerceAtLeast(0),
                            notice = firstError ?: resources.getQuantityString(R.plurals.inbox_lark_attach_too_many, 1, 1),
                        )
                    } else {
                        now.copy(
                            items = now.items + staged,
                            stagingCount = (now.stagingCount - 1).coerceAtLeast(0),
                        )
                    }
                }
            } catch (cancelled: CancellationException) {
                mutableState.update { it.copy(stagingCount = (it.stagingCount - 1).coerceAtLeast(0)) }
                throw cancelled
            } catch (error: Exception) {
                val message = (error as? LarkAttachmentStageException)?.userMessage
                    ?: resources.getString(R.string.inbox_lark_attach_unreadable, resources.getString(R.string.inbox_lark_attach_default_name))
                if (firstError == null) firstError = message
                mutableState.update {
                    it.copy(
                        stagingCount = (it.stagingCount - 1).coerceAtLeast(0),
                        notice = firstError,
                    )
                }
            }
        }
    }

    /**
     * Pre-send gate shared between text-only and mixed text+attachment submits: returns a localized refusal message
     * when attachments are present and cannot be sent under the current hub capabilities or sender selection.
     */
    fun preSendBlocker(
        route: LarkAttachmentRoute,
        hubFeatures: Collection<String>,
        alternateSender: Boolean,
        resources: Resources,
    ): String? {
        val current = mutableState.value
        if (current.items.isEmpty()) return null
        if (alternateSender) return resources.getString(R.string.inbox_lark_attach_native_only)
        if (!LarkAttachmentLimits.attachmentsSupported(hubFeatures)) {
            return resources.getString(R.string.inbox_lark_attach_upgrade)
        }
        if (!LarkAttachmentLimits.routeAllowed(route, hubFeatures)) {
            return resources.getString(R.string.inbox_lark_attach_quote_unsupported)
        }
        if (!current.hasSendableAttachments) {
            val unknown = current.items.firstOrNull { it.outcomeUnknown }
            if (unknown != null) {
                return resources.getString(R.string.inbox_lark_attach_unknown_result, unknown.name)
            }
        }
        return null
    }

    /**
     * Uploads all sendable staged attachments sequentially in order. Successful items are removed and cleaned up;
     * any failed item and remaining unsent items stay in the tray with a recoverable notice.
     * Returns true if at least one attachment succeeded (caller should refresh the conversation/thread).
     */
    suspend fun sendAll(
        repository: InboxRepository,
        feedId: String,
        route: LarkAttachmentRoute,
        hubFeatures: Collection<String>,
        alternateSender: Boolean,
        resources: Resources,
    ): Boolean {
        if (!sendLock.tryLock()) return false
        try {
            val snapshot = mutableState.value
            if (snapshot.sending || snapshot.stagingCount > 0 || snapshot.items.isEmpty()) return false
            preSendBlocker(route, hubFeatures, alternateSender, resources)?.let { blocker ->
                showNotice(blocker)
                return false
            }
            val queue = snapshot.items.filter { it.canSend }
            if (queue.isEmpty()) return false
            mutableState.update { it.copy(sending = true, notice = null) }
            var anySent = false
            try {
                for (item in queue) {
                    if (mutableState.value.items.none { it.id == item.id }) continue
                    mutableState.update { cur ->
                        cur.copy(items = cur.items.map { if (it.id == item.id) it.copy(sending = true, error = null) else it })
                    }
                    val upload = LarkAttachmentUpload(
                        clientId = item.clientId,
                        kind = item.kind,
                        name = item.name,
                        mime = item.mime,
                        file = item.file,
                        size = item.size,
                        route = route,
                    )
                    try {
                        withContext(repository.pagePins) {
                            repository.sendLarkAttachment(feedId, upload)
                        }
                        anySent = true
                        mutableState.update { cur ->
                            cur.copy(items = cur.items.filterNot { it.id == item.id })
                        }
                        item.file.deleteQuietly()
                    } catch (cancelled: CancellationException) {
                        val unknownFile = item.kind == LarkAttachmentKind.File
                        mutableState.update { cur ->
                            cur.copy(
                                items = cur.items.map {
                                    if (it.id == item.id) it.copy(
                                        sending = false,
                                        outcomeUnknown = unknownFile || it.outcomeUnknown,
                                        error = if (unknownFile) resources.getString(R.string.inbox_lark_attach_unknown_result, item.name) else null,
                                    ) else it
                                },
                            )
                        }
                        throw cancelled
                    } catch (error: Exception) {
                        val unsupported = isLarkAttachmentUnsupportedStatus(error)
                        val unknownFile = !unsupported && item.kind == LarkAttachmentKind.File && isLarkFileOutcomeUnknown(error)
                        val message = when {
                            unsupported -> resources.getString(R.string.inbox_lark_attach_upgrade)
                            unknownFile -> resources.getString(R.string.inbox_lark_attach_unknown_result, item.name)
                            error is LarkAttachmentOfflineException -> resources.getString(
                                R.string.inbox_lark_attach_send_failed_detail,
                                item.name,
                                resources.getString(R.string.inbox_conn_waiting_network),
                            )
                            else -> {
                                val detail = (error as? HubFailure)?.message?.trim()?.takeIf { it.isNotEmpty() }
                                if (detail != null) resources.getString(R.string.inbox_lark_attach_send_failed_detail, item.name, detail)
                                else resources.getString(R.string.inbox_lark_attach_send_failed, item.name)
                            }
                        }
                        mutableState.update { cur ->
                            cur.copy(
                                items = cur.items.map {
                                    if (it.id == item.id) it.copy(sending = false, error = message, outcomeUnknown = unknownFile) else it
                                },
                                notice = message,
                            )
                        }
                        break
                    }
                }
                return anySent
            } finally {
                mutableState.update { cur ->
                    cur.copy(
                        sending = false,
                        items = cur.items.map { if (it.sending) it.copy(sending = false) else it },
                    )
                }
            }
        } finally {
            sendLock.unlock()
        }
    }
}

/** Stages a picked content URI into a private JPEG or raw file copy with Feishu size/dimension limits enforced. */
internal fun stageLarkAttachmentFromUri(
    context: Context,
    uri: Uri,
    preferImage: Boolean,
): LarkStagedAttachment {
    val resources = context.resources
    val resolver = context.contentResolver
    val defaultName = resources.getString(
        if (preferImage) R.string.inbox_lark_attach_default_photo_name else R.string.inbox_lark_attach_default_name,
    )
    val displayName = runCatching {
        resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
            if (cursor.moveToFirst() && !cursor.isNull(0)) cursor.getString(0)?.trim()?.takeIf { it.isNotEmpty() } else null
        }
    }.getOrNull() ?: defaultName
    val reportedSize = runCatching {
        resolver.query(uri, arrayOf(OpenableColumns.SIZE), null, null, null)?.use { cursor ->
            if (cursor.moveToFirst() && !cursor.isNull(0)) cursor.getLong(0).takeIf { it >= 0L } else null
        }
    }.getOrNull()
    if (reportedSize != null && reportedSize == 0L) {
        throw LarkAttachmentStageException(resources.getString(R.string.inbox_lark_attach_empty, displayName))
    }
    if (reportedSize != null && reportedSize > LarkAttachmentLimits.MAX_FILE_BYTES) {
        throw LarkAttachmentStageException(resources.getString(R.string.inbox_lark_attach_too_big, displayName))
    }

    val mime = runCatching { resolver.getType(uri) }.getOrNull()?.trim()?.takeIf { it.isNotEmpty() }
        ?: if (preferImage) "image/jpeg" else "application/octet-stream"
    val asImage = LarkAttachmentLimits.sendsAsImage(mime)
    val stagingDir = File(context.cacheDir, "lark-attachments").apply { mkdirs() }

    if (asImage) {
        val bitmap = decodeLarkPhoto(context, uri)
        if (bitmap != null) {
            return try {
                val jpeg = bitmap.jpegBytes(LarkAttachmentLimits.MAX_IMAGE_SIDE, LarkAttachmentLimits.IMAGE_JPEG_QUALITY)
                if (jpeg.size > LarkAttachmentLimits.MAX_IMAGE_BYTES) {
                    throw LarkAttachmentStageException(resources.getString(R.string.inbox_lark_attach_image_too_big, displayName))
                }
                val thumb = createThumbnailBitmap(bitmap)
                val target = File.createTempFile("lark-img-", ".jpg", stagingDir)
                try {
                    target.writeBytes(jpeg)
                } catch (error: Throwable) {
                    target.deleteQuietly()
                    throw error
                }
                val base = displayName.substringBeforeLast('.', missingDelimiterValue = displayName).ifBlank { "image" }
                LarkStagedAttachment(
                    kind = LarkAttachmentKind.Image,
                    name = "$base.jpg",
                    mime = "image/jpeg",
                    file = target,
                    size = jpeg.size.toLong(),
                    thumbnail = thumb,
                )
            } finally {
                bitmap.recycle()
            }
        }
        // Undecodable image (for example HEIC on an older device) falls back to sending raw bytes as a file, matching Web.
    }

    val target = File.createTempFile("lark-file-", ".bin", stagingDir)
    try {
        val total = resolver.openInputStream(uri)?.use { input ->
            target.outputStream().use { output ->
                val buffer = ByteArray(LARK_STREAM_BUFFER_BYTES)
                var copied = 0L
                while (true) {
                    val read = input.read(buffer)
                    if (read < 0) break
                    copied += read
                    if (copied > LarkAttachmentLimits.MAX_FILE_BYTES) {
                        throw LarkAttachmentStageException(resources.getString(R.string.inbox_lark_attach_too_big, displayName))
                    }
                    output.write(buffer, 0, read)
                }
                copied
            }
        } ?: throw LarkAttachmentStageException(resources.getString(R.string.inbox_lark_attach_unreadable, displayName))
        if (total <= 0L) {
            throw LarkAttachmentStageException(resources.getString(R.string.inbox_lark_attach_empty, displayName))
        }
        return LarkStagedAttachment(
            kind = LarkAttachmentKind.File,
            name = displayName,
            mime = mime,
            file = target,
            size = total,
        )
    } catch (error: Throwable) {
        target.deleteQuietly()
        throw error
    }
}

private fun decodeLarkPhoto(context: Context, uri: Uri): Bitmap? = runCatching {
    ImageDecoder.decodeBitmap(ImageDecoder.createSource(context.contentResolver, uri)) { decoder, info, _ ->
        decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        val longSide = maxOf(info.size.width, info.size.height, 1)
        val scale = minOf(1.0, LarkAttachmentLimits.MAX_IMAGE_SIDE.toDouble() / longSide)
        decoder.setTargetSize(
            maxOf(1, (info.size.width * scale).roundToInt()),
            maxOf(1, (info.size.height * scale).roundToInt()),
        )
    }
}.getOrNull() ?: runCatching {
    decodeSampledBitmap(LarkAttachmentLimits.MAX_IMAGE_SIDE) { options ->
        context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, options) }
    }
}.getOrNull()

private fun createThumbnailBitmap(source: Bitmap): ImageBitmap? = runCatching {
    val longSide = maxOf(source.width, source.height, 1)
    val scale = minOf(1f, LARK_THUMBNAIL_MAX_SIDE.toFloat() / longSide.toFloat())
    val width = maxOf(1, (source.width * scale).roundToInt())
    val height = maxOf(1, (source.height * scale).roundToInt())
    val scaled = if (width == source.width && height == source.height) {
        source.copy(Bitmap.Config.ARGB_8888, false)
    } else {
        Bitmap.createScaledBitmap(source, width, height, true)
    }
    scaled.asImageBitmap()
}.getOrNull()
