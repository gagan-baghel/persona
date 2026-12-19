package persona.feature.files

import android.content.res.Resources
import persona.core.contracts.api.MAX_TEXT_EDIT_BYTES
import persona.core.contracts.api.SessionFileContent
import java.security.MessageDigest

/** Why a previewed file cannot be opened in the inline text editor. */
internal enum class FileEditProblem {
    NotText,
    TooLarge,
    Partial,
}

/** Returns null when [file] can be edited inline (non-binary, whole file, up to 1 MiB). */
internal fun fileEditProblem(file: SessionFileContent?): FileEditProblem? {
    if (file == null || file.isDir) return FileEditProblem.NotText
    val isText = file.text != null || (file.size == 0L && !file.stream && file.data == null)
    if (!isText) return FileEditProblem.NotText
    if (file.size > MAX_TEXT_EDIT_BYTES) return FileEditProblem.TooLarge
    if (file.truncated) return FileEditProblem.Partial
    return null
}

internal fun fileEditProblemText(resources: Resources, problem: FileEditProblem): String = resources.getString(
    when (problem) {
        FileEditProblem.NotText -> R.string.files_editor_not_text
        FileEditProblem.TooLarge -> R.string.files_editor_too_large
        FileEditProblem.Partial -> R.string.files_editor_partial
    },
)

/** Original line-ending and UTF-8 BOM metadata preserved across an inline edit session. */
internal data class EditTextFormat(
    val crlf: Boolean,
    val bom: Boolean,
)

/** Normalized LF body held by the editor alongside [format] for lossless write-back. */
internal data class PreparedEditText(
    val body: String,
    val format: EditTextFormat,
)

private const val UTF8_BOM = "\uFEFF"

/**
 * Normalizes [raw] for editing (strips a leading UTF-8 BOM and converts pure CRLF files to LF),
 * mirroring web `editText` and iOS `FileEditText`. Mixed line endings are left untouched.
 */
internal fun prepareEditText(raw: String): PreparedEditText {
    val bom = raw.startsWith(UTF8_BOM)
    val withoutBom = if (bom) raw.substring(1) else raw
    var crlfs = 0
    var lfs = 0
    for (i in withoutBom.indices) {
        if (withoutBom[i] == '\n') {
            lfs++
            if (i > 0 && withoutBom[i - 1] == '\r') crlfs++
        }
    }
    val crlf = crlfs > 0 && crlfs == lfs
    val body = if (crlf) withoutBom.replace("\r\n", "\n") else withoutBom
    return PreparedEditText(body = body, format = EditTextFormat(crlf = crlf, bom = bom))
}

/** Restores original CRLF line endings and UTF-8 BOM before posting [edited] to `files/write`. */
internal fun restoreFileText(edited: String, format: EditTextFormat): String {
    val withLineEndings = if (format.crlf) edited.replace("\n", "\r\n") else edited
    return if (format.bom) UTF8_BOM + withLineEndings else withLineEndings
}

/** Lowercase hex SHA-256 of [text]'s UTF-8 bytes, matching web `sha256Hex` and the node check. */
internal fun sha256Hex(text: String): String {
    val digest = MessageDigest.getInstance("SHA-256").digest(text.toByteArray(Charsets.UTF_8))
    val chars = CharArray(digest.size * 2)
    val hex = "0123456789abcdef"
    for (i in digest.indices) {
        val v = digest[i].toInt() and 0xFF
        chars[i * 2] = hex[v ushr 4]
        chars[i * 2 + 1] = hex[v and 0x0F]
    }
    return String(chars)
}

/** Generates `"name 2.ext"`, `"name 3.ext"`, … matching web `copyName` and iOS `FileEditModel.saveCopy`. */
internal fun copyName(name: String, index: Int): String {
    val dot = name.lastIndexOf('.')
    return if (dot > 0) "${name.substring(0, dot)} $index${name.substring(dot)}" else "$name $index"
}

/** Bounded undo stack for the inline text editor. */
internal class UndoHistory(
    initial: String,
    private val maxDepth: Int = 100,
) {
    private val past = ArrayDeque<String>()
    var current: String = initial
        private set

    val canUndo: Boolean get() = past.isNotEmpty()

    fun record(next: String) {
        if (next == current) return
        if (past.size >= maxDepth) past.removeFirst()
        past.addLast(current)
        current = next
    }

    fun undo(): String? {
        if (past.isEmpty()) return null
        current = past.removeLast()
        return current
    }
}

/** Pure non-overlapping substring search & replace engine for the inline editor. */
internal object TextSearchEngine {
    fun findMatches(text: String, query: String, matchCase: Boolean): List<IntRange> {
        if (query.isEmpty() || text.isEmpty()) return emptyList()
        val matches = mutableListOf<IntRange>()
        var start = 0
        while (start <= text.length - query.length) {
            val found = text.indexOf(query, startIndex = start, ignoreCase = !matchCase)
            if (found < 0) break
            val endExclusive = found + query.length
            matches += found until endExclusive
            start = endExclusive
        }
        return matches
    }

    fun replaceOne(text: String, match: IntRange, replacement: String): Pair<String, Int> {
        val updated = text.replaceRange(match.first, match.last + 1, replacement)
        return updated to (match.first + replacement.length)
    }

    fun replaceAll(text: String, query: String, replacement: String, matchCase: Boolean): Pair<String, Int> {
        val matches = findMatches(text, query, matchCase)
        if (matches.isEmpty()) return text to 0
        val out = StringBuilder(text.length + (replacement.length - query.length) * matches.size)
        var cursor = 0
        for (match in matches) {
            out.append(text, cursor, match.first)
            out.append(replacement)
            cursor = match.last + 1
        }
        out.append(text, cursor, text.length)
        return out.toString() to matches.size
    }
}
