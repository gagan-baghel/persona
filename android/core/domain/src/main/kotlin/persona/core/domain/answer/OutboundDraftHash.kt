package persona.core.domain.answer

import java.security.MessageDigest

/**
 * Canonical LF-normalized UTF-8 SHA-256 matching `server/internal/proto.DraftSHA256`,
 * `web/src/lib/sha256.ts`, and Apple/Harmony clients.
 */
object OutboundDraftHash {
    private val HEX_DIGITS = charArrayOf(
        '0', '1', '2', '3', '4', '5', '6', '7',
        '8', '9', 'a', 'b', 'c', 'd', 'e', 'f',
    )

    /** Normalizes CRLF (`\r\n`) and bare CR (`\r`) to LF (`\n`). */
    fun normalizeLineEndings(text: String): String =
        text.replace("\r\n", "\n").replace('\r', '\n')

    /** True when [edited] differs from [original] after canonical CRLF/CR -> LF normalization. */
    fun isTextChanged(original: String?, edited: String?): Boolean {
        if (original == null || edited == null) return false
        return normalizeLineEndings(edited) != normalizeLineEndings(original)
    }

    /** Returns the canonical 64-character lowercase hexadecimal SHA-256 digest of [text] after LF normalization. */
    fun sha256Hex(text: String): String {
        val normalized = normalizeLineEndings(text)
        val digest = MessageDigest.getInstance("SHA-256")
            .digest(normalized.toByteArray(Charsets.UTF_8))
        val chars = CharArray(digest.size * 2)
        for (i in digest.indices) {
            val b = digest[i].toInt() and 0xFF
            chars[i * 2] = HEX_DIGITS[b ushr 4]
            chars[i * 2 + 1] = HEX_DIGITS[b and 0x0F]
        }
        return String(chars)
    }
}
