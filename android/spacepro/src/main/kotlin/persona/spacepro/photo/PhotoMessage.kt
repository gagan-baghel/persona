package persona.spacepro.photo

import persona.core.contracts.isRemoteAttachmentPath
import persona.core.domain.ComposerMessage
import persona.core.domain.MessageText
import persona.core.domain.messageText

/** Whether the composer may send: words or a ready photo, and no photo still on its way or failed. */
enum class SendGate {
    Ready,
    Empty,
    PhotosNotReady,
}

/**
 * The message a headset photo rides in, written exactly as the phone's composer writes it
 * (docs/protocol/protocol.md, `<attached_images>`), and read back for the transcript.
 */
object PhotoMessage {
    /**
     * The English photo-only stand-in, used until a photo is attached with the app's language at hand. Wire data the
     * phone and web composers recognise (`ChatComposerState.composerPhotoStandIns`), not interface copy.
     */
    const val ENGLISH_PHOTO_ONLY = "Please look at the image" // i18n-ignore: wire data other clients match

    /**
     * [words], then the photos' paths on the computer in an `<attached_images>` block. With no words the message
     * says [photosOnly], one of the stand-in phrases the phone and web composers draw as a photo-only row.
     */
    fun compose(words: String, remotePaths: List<String>, photosOnly: String): String =
        ComposerMessage.text(words, remotePaths, emptyList(), photosOnly = photosOnly)

    /** What a message's row shows: the words without the image block, and the photo paths it carried. */
    fun shown(raw: String): MessageText = messageText(raw, files = false)

    /**
     * The photo paths of [raw]'s `<attached_images>` block as an agent's transcript echoes it. For Claude Code the node
     * writes each path twice (a bare line Claude Code turns into a picture and drops, then `path:<path>`), so the echo
     * often keeps only the `path:` lines; they count too, once per path (phone: `composerImagePaths`).
     */
    fun echoedPaths(raw: String): List<String> {
        val body = imageBlock.find(raw)?.groupValues?.get(1) ?: return emptyList()
        return body.replace("\r\n", "\n").split('\n')
            .map { it.trim().removePrefix(PATH_LINE_PREFIX).trim() }
            .filter { isRemoteAttachmentPath(it, allowHome = true) }
            .distinct()
    }

    /** Whether [raw] carries an `<attached_images>` block at all, even one whose path lines the agent dropped. */
    fun hasImageBlock(raw: String): Boolean = imageBlock.containsMatchIn(raw)

    private val imageBlock = Regex("<attached_images>([\\s\\S]*?)</attached_images>")
    private const val PATH_LINE_PREFIX = "path:"

    fun canSend(draft: String, photos: List<PendingPhoto>): SendGate = when {
        photos.any { it.busy || it.state is PhotoState.Failed } -> SendGate.PhotosNotReady
        draft.isNotBlank() || photos.any { it.state is PhotoState.Ready } -> SendGate.Ready
        else -> SendGate.Empty
    }
}
