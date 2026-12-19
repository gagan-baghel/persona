package persona.core.domain

import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.isRemoteAttachmentPath

/**
 * Drops delivered ([DeliveryState.Sent]) outbox messages already represented in `Session.queued` using 1-to-1
 * consumption so a follow-up queued while the session is busy does not render in both the upper chat stream and
 * `ChatQueueStrip` (web `dedupeQueuedOutbox`, #14871; iOS `QueuePlacement.split`, #6220).
 *
 * Non-delivered states (`Sending`, `Queued`, `WaitingForNetwork`, `Refused`, `Rejected`, `Unknown`, `Verifying`,
 * `NeedsConfirmation`, `Held`) always remain visible and never consume a queued entry.
 */
fun dedupeQueuedOutbox(outbox: List<OutboxMessage>, queued: List<String>): List<OutboxMessage> {
    if (outbox.isEmpty() || queued.isEmpty()) return outbox
    val remaining = queued.mapTo(ArrayList(queued.size), ::parseQueuedMessageParts)
    return outbox.filter { message ->
        if (message.state != DeliveryState.Sent) return@filter true
        val sent = parseQueuedMessageParts(message.text)
        val exact = remaining.indexOfFirst { queuedParts -> matchesQueuedExact(queuedParts, sent) }
        val matched = if (exact != -1) exact else remaining.indexOfFirst { queuedParts -> matchesQueuedPrefix(queuedParts, sent) }
        if (matched == -1) {
            true
        } else {
            remaining.removeAt(matched)
            false
        }
    }
}

/** Whether a raw `Session.queued` string represents the same user message as a local [outboxText]. */
fun matchesQueuedOutboxText(queuedRaw: String, outboxText: String): Boolean {
    val queued = parseQueuedMessageParts(queuedRaw)
    val sent = parseQueuedMessageParts(outboxText)
    return matchesQueuedExact(queued, sent) || matchesQueuedPrefix(queued, sent)
}

private data class QueuedContextSignature(
    val kind: String,
    val title: String,
    val url: String?,
    val body: String,
)

private data class QueuedMessageParts(
    val text: String,
    val photoPaths: List<String>,
    val photoCount: Int,
    val files: List<Pair<String, String>>,
    val contexts: List<QueuedContextSignature>,
) {
    val isEmpty: Boolean
        get() = text.isEmpty() && photoCount == 0 && files.isEmpty() && contexts.isEmpty()
}

private val attachedImagesBlock = Regex("<attached_images>([\\s\\S]*?)</attached_images>")
private val pastedContentTags = Regex("</?pasted_content[^>]*>")
private val imagePlaceholder = Regex("\\[Image #\\d+]\\s*")
private val legacyPhotoNotes = listOf(
    Regex("(?:\\A|\\n)\\s*相关图片：[^\\n]*\\z"), // i18n-ignore: legacy hub photo note
    Regex("\\s*（我从手机发来了图片，请用 Read 查看：[^）]*）\\s*\\z"), // i18n-ignore: legacy hub photo note
)
private val whitespaceRun = Regex("\\s+")
private val previewEllipsis = Regex("^(.*?)(?:\\.{3}|…)$")

// Photo- and file-only stand-in words sent by current and older clients: wire data, not interface copy.
private val photoOrFileStandIns = setOf(
    "Please look at the image",
    "Please look at the images",
    "Please look at the photos",
    "See the images",
    "Please look at the video",
    "Please look at the attached files",
    "请看图片", // i18n-ignore
    "请看视频", // i18n-ignore
    "请看附件", // i18n-ignore
    "画像を見てください", // i18n-ignore
    "動画を見てください", // i18n-ignore
    "添付ファイルを見てください", // i18n-ignore
)

// Context- and forward-only stand-in words sent by current and older clients: wire data, not interface copy.
private val contextStandIns = setOf(
    "See the content above.",
    "See the context above.",
    "Refer to the content above.",
    "Please look at the forwarded message above.",
    "Please look at the forwarded messages above.",
    "参考上面的内容。", // i18n-ignore
    "请看上面转发的消息。", // i18n-ignore
    "请看上面转发的这些消息。", // i18n-ignore
    "上の内容を参考にしてください。", // i18n-ignore
    "上の内容を参照してください。", // i18n-ignore
    "上の転送されたメッセージを見てください。", // i18n-ignore
    "上に転送したメッセージを確認してください。", // i18n-ignore
)

private fun normalizeQueuedWhitespace(value: String): String =
    whitespaceRun.replace(value, " ").trim()

private fun extractPhotoPaths(text: String): List<String> {
    val fromBlocks = attachedImagesBlock.findAll(text)
        .flatMap { it.groupValues[1].replace("\r\n", "\n").splitToSequence('\n', '、') }
        .filter { '\r' !in it }
        .map { it.trim().removePrefix("path:").trim() }
        .filter { isRemoteAttachmentPath(it, allowHome = true) }
        .distinct()
        .toList()
    if (fromBlocks.isNotEmpty()) return fromBlocks
    return imagePaths(text).distinct()
}

private fun parseQueuedMessageParts(raw: String): QueuedMessageParts {
    val (rawContexts, withoutContexts) = parseContexts(raw)
    val contexts = rawContexts
        .filterNot { it.isInterjectContext() || it.kind == "skill-instructions" }
        .map { ctx ->
            QueuedContextSignature(
                kind = ctx.kind,
                title = ctx.title,
                url = ctx.url,
                body = normalizeQueuedWhitespace(ctx.body),
            )
        }
    val (attachedFiles, withoutFiles) = parseAttachedFiles(withoutContexts)
    val files = attachedFiles.map { it.kind to it.path }
    val unwrapped = pastedContentTags.replace(withoutFiles, "")
    val photoPaths = extractPhotoPaths(unwrapped)
    val placeholderCount = imagePlaceholder.findAll(unwrapped).count()
    val photoCount = maxOf(photoPaths.size, placeholderCount)
    var stripped = attachedImagesBlock.replace(unwrapped, "\n")
    for (note in legacyPhotoNotes) stripped = note.replace(stripped, "\n")
    stripped = imagePlaceholder.replace(stripped, "")
    val normalized = normalizeQueuedWhitespace(stripped)
    val hasAttachments = photoCount > 0 || files.isNotEmpty()
    val hasContexts = contexts.isNotEmpty()
    val isStandIn = (hasAttachments && normalized in photoOrFileStandIns) ||
        (hasContexts && normalized in contextStandIns)
    return QueuedMessageParts(
        text = if (isStandIn) "" else normalized,
        photoPaths = photoPaths,
        photoCount = photoCount,
        files = files,
        contexts = contexts,
    )
}

private fun photosCompatible(queued: QueuedMessageParts, sent: QueuedMessageParts): Boolean {
    if (queued.photoCount > 0) {
        if (sent.photoCount != queued.photoCount) return false
        if (queued.photoPaths.isNotEmpty() && sent.photoPaths.isNotEmpty()) {
            return queued.photoPaths.toSet() == sent.photoPaths.toSet()
        }
        return true
    }
    // A photo-only outbox message must never match a queued item without photos.
    if (sent.photoCount > 0 && sent.text.isEmpty() && sent.files.isEmpty() && sent.contexts.isEmpty()) {
        return false
    }
    return true
}

private fun matchesQueuedExact(queued: QueuedMessageParts, sent: QueuedMessageParts): Boolean {
    if (queued.isEmpty || sent.isEmpty) return false
    if (!photosCompatible(queued, sent)) return false
    return sent.text == queued.text &&
        sent.files == queued.files &&
        sent.contexts == queued.contexts
}

private fun previewPrefix(text: String): String? {
    val base = previewEllipsis.matchEntire(text)?.groupValues?.get(1)?.trim() ?: return null
    return base.takeIf { it.length >= 4 }
}

private fun matchesQueuedPrefix(queued: QueuedMessageParts, sent: QueuedMessageParts): Boolean {
    if (queued.isEmpty || sent.isEmpty || sent.text.isEmpty()) return false
    if (!photosCompatible(queued, sent)) return false
    if (queued.files.isNotEmpty() && sent.files != queued.files) return false
    if (queued.contexts.isNotEmpty() && sent.contexts != queued.contexts) return false
    val prefix = previewPrefix(queued.text) ?: return false
    return sent.text.startsWith(prefix, ignoreCase = true)
}
