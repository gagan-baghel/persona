package persona.core.contracts

import java.net.URI
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** Hub hello capability announcing every manager supports persisting and serving private to-do images (#11084). */
const val TODO_IMAGES_FEATURE = "todo_images"

/** Manager-enforced per-image decoded byte limit (1 MiB; server/internal/assistant/todo_images.go). */
const val TODO_IMAGE_MAX_BYTES = 1024 * 1024

/** Manager-enforced long-side pixel limit (4096 px; server/internal/assistant/todo_images.go). */
const val TODO_IMAGE_MAX_SIDE = 4096

/** Maximum number of images attached to one to-do (kb.MaxPhotos = 50; web TODO_IMAGE_LIMIT). */
const val TODO_IMAGE_MAX_COUNT = 50

/** Maximum source file bytes read before refusing to decode (64 MiB; web MAX_PICTURE_SOURCE). */
const val TODO_IMAGE_MAX_SOURCE_BYTES = 64L * 1024L * 1024L

/** Maximum source pixels decoded to guard against decompression bombs (50 MP; web TODO_IMAGE_SOURCE_PIXELS). */
const val TODO_IMAGE_MAX_SOURCE_PIXELS = 50_000_000L

/**
 * Private image metadata carried on a [Todo] (`GET /api/v1/todos`, #11084).
 * Never contains raw bytes or local paths; private bytes are read separately from [url].
 */
@Serializable
data class TodoImage(
    val id: String,
    val mime: String = "",
    val width: Int = 0,
    val height: Int = 0,
    val url: String = "",
    val name: String = "",
    val size: Int = 0,
)

/**
 * Additive image payload sent on `POST /api/v1/todos` (`images` field, #11084).
 * [data] is standard Base64 of a validated PNG or JPEG within [TODO_IMAGE_MAX_BYTES] and [TODO_IMAGE_MAX_SIDE].
 */
@Serializable
data class TodoImageUpload(
    val id: String,
    val mime: String,
    val data: String,
    val name: String = "",
)

/** One read-only causal audit event returned by `GET /api/v1/todos/{id}/trace` (#16433). */
@Serializable
data class TodoCausalTraceEvent(
    val id: String = "",
    val at: String = "",
    val category: String = "",
    val kind: String = "",
    val summary: String = "",
    val ref: String? = null,
    val url: String? = null,
)

/** Response returned by `GET /api/v1/todos/{id}/trace` (#16433). */
@Serializable
data class TodoCausalTraceResponse(
    @SerialName("todo_id") val todoId: String = "",
    val title: String = "",
    val events: List<TodoCausalTraceEvent> = emptyList(),
    val count: Int = 0,
)

/** Thrown when a client attempts to read or attach to-do images on a hub without `todo_images` support. */
class TodoImagesUnsupportedException(
    message: String = "To-do images unavailable",
) : UnsupportedOperationException(message)

/**
 * Thrown when `POST /api/v1/todos` created a to-do without persisting the requested images
 * (for example against an older manager that ignored the `images` field).
 */
class TodoImagesNotSavedException(
    val cleanupFailed: Boolean,
    message: String,
) : IllegalStateException(message)

/**
 * Validates that [image] points strictly to the owning manager's expected private media route for [todoId],
 * returning the relative `/api/v1/...` path (or null when [image.url] does not match).
 * Mirrors Web `storedTodoImagePath` (`web/src/features/todos/detail/TodoImages.tsx`).
 */
fun storedTodoImagePath(todoId: String, image: TodoImage): String? {
    if (todoId.isBlank() || image.id.isBlank()) return null
    val expected = "/api/v1/todos/${encodeTodoPathSegment(todoId)}/images/${encodeTodoPathSegment(image.id)}"
    return if (image.url == expected) expected else null
}

/**
 * Percent-encodes one URI path segment using RFC 3986 unreserved characters (matching JS `encodeURIComponent`
 * and Go `url.PathEscape` for todo/image IDs).
 */
internal fun encodeTodoPathSegment(raw: String): String {
    val bytes = raw.toByteArray(Charsets.UTF_8)
    val sb = StringBuilder(bytes.size)
    for (byte in bytes) {
        val c = byte.toInt() and 0xFF
        val unreserved = (c in 'A'.code..'Z'.code) ||
            (c in 'a'.code..'z'.code) ||
            (c in '0'.code..'9'.code) ||
            c == '-'.code || c == '_'.code || c == '.'.code || c == '~'.code
        if (unreserved) {
            sb.append(c.toChar())
        } else {
            sb.append('%')
            sb.append(HEX[c ushr 4])
            sb.append(HEX[c and 0x0F])
        }
    }
    return sb.toString()
}

private val HEX = "0123456789ABCDEF".toCharArray()

/**
 * Returns a safe external `http://` or `https://` URL for a causal trace event, rejecting userinfo (`@` in authority),
 * backslash confusion (`\`), control/whitespace characters, or non-HTTP(S) schemes.
 * Mirrors Web `safeTraceUrl` / `safeWebURL` (`TodoCausalTraceSection.test.tsx`).
 */
fun safeCausalTraceUrl(raw: String?): String? {
    val trimmed = raw?.trim().orEmpty()
    if (trimmed.isEmpty()) return null
    if (trimmed.any { it == '\\' || it.code <= 0x20 || it.code == 0x7F }) return null
    val lower = trimmed.lowercase()
    val schemeLen = when {
        lower.startsWith("https://") -> 8
        lower.startsWith("http://") -> 7
        else -> return null
    }
    val rest = trimmed.substring(schemeLen)
    val endAuthority = rest.indexOfFirst { it == '/' || it == '?' || it == '#' }
    val authority = if (endAuthority < 0) rest else rest.substring(0, endAuthority)
    if (authority.isEmpty() || '@' in authority) return null
    val parsed = runCatching { URI(trimmed) }.getOrNull() ?: return null
    val scheme = parsed.scheme?.lowercase()
    if (scheme != "http" && scheme != "https") return null
    if (parsed.rawUserInfo != null || parsed.host.isNullOrBlank()) return null
    return trimmed
}
