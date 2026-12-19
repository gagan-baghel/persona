package persona.core.contracts.api

import java.io.File
import java.io.IOException

/** Feature flag announced by the hub when `/api/v1/lark/conversations/{feed}/images` and `/files` are available. */
const val LARK_ATTACHMENTS_FEATURE = "lark_attachments"

/** Feature flag announced by the hub when Lark attachment routes preserve quote (`reply_to`) and thread (`thread` / `thread_root`) routing. */
const val LARK_ATTACHMENT_REPLY_FEATURE = "lark_attachment_reply"

/** Shared limits aligned with Web (`web/src/lib/lark-attachments.ts`) and iOS (`LarkAttachment.swift`). */
object LarkAttachmentLimits {
    const val MAX_BATCH: Int = 4
    const val MAX_FILE_BYTES: Long = 100L * 1024L * 1024L
    const val MAX_IMAGE_BYTES: Int = 15 shl 19 // 7.5 MiB (7,864,320 bytes)
    const val MAX_IMAGE_SIDE: Int = 2560
    const val IMAGE_JPEG_QUALITY: Int = 88
    const val IMAGE_UPLOAD_TIMEOUT_SECONDS: Long = 180L

    /** Upload timeout budget: 128 KiB/s + 60s processing, minimum 180s (~14 min for 100 MiB). */
    fun uploadTimeoutSeconds(bytes: Long): Long {
        val bounded = bytes.coerceIn(0L, MAX_FILE_BYTES)
        return maxOf(IMAGE_UPLOAD_TIMEOUT_SECONDS, bounded / (128L * 1024L) + 60L)
    }

    /**
     * Still pictures go as JPEG images; animated images (GIF), drawings (SVG), icons, and vendor formats keep their
     * original bytes as files (matches Web `sendsAsImage` and iOS "Original").
     */
    fun sendsAsImage(mime: String?): Boolean {
        val normalized = mime?.trim()?.lowercase().orEmpty()
        if (!normalized.startsWith("image/")) return false
        val sub = normalized.removePrefix("image/")
        return sub != "gif" && sub != "svg+xml" && sub != "x-icon" && !sub.startsWith("vnd.")
    }

    /** Whether [route] can be sent safely with the hub's announced [features]. Empty [features] means unknown (allow attempt). */
    fun routeAllowed(route: LarkAttachmentRoute, features: Collection<String>): Boolean =
        route.replyTo.isNullOrBlank() || features.isEmpty() || LARK_ATTACHMENT_REPLY_FEATURE in features

    /** Whether the hub supports Lark attachment uploads. Empty [features] means unknown (allow attempt, handle 404/405/501). */
    fun attachmentsSupported(features: Collection<String>): Boolean =
        features.isEmpty() || LARK_ATTACHMENTS_FEATURE in features
}

enum class LarkAttachmentKind { Image, File }

/** Routing context for a Lark attachment: plain chat, quoted message, or thread reply. */
data class LarkAttachmentRoute(
    val replyTo: String? = null,
    val thread: Boolean = false,
    val threadRoot: String? = null,
) {
    val isThread: Boolean get() = !replyTo.isNullOrBlank() && thread
    val effectiveThreadRoot: String? get() = if (isThread) threadRoot?.trim()?.takeIf { it.isNotEmpty() } ?: replyTo?.trim() else null
}

/** One attachment upload request to `/api/v1/lark/conversations/{feed}/images` or `/files`. */
data class LarkAttachmentUpload(
    val clientId: String,
    val kind: LarkAttachmentKind,
    val name: String,
    val mime: String,
    val file: File,
    val size: Long,
    val route: LarkAttachmentRoute = LarkAttachmentRoute(),
)

/** Accepted receipt from a Lark attachment upload (`messageId` may be null for accepted file uploads). */
data class LarkAttachmentReceipt(
    val messageId: String? = null,
)

/** Thrown when the hub response cannot confirm an attachment send (missing or unreadable receipt). */
class LarkAttachmentReceiptMissing(message: String = "No valid attachment receipt") : IllegalStateException(message)

/** Thrown before any upload is attempted because the hub connection is offline; callers may retry once connected. */
class LarkAttachmentOfflineException(message: String = "sends once connected") : IOException(message)
