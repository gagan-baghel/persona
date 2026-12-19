package persona.core.contracts

private val windowsDriveRoot = Regex("^[A-Za-z]:[/\\\\]")
/** A path on a remote node, whose filesystem syntax can differ from the client's. */
fun isRemoteAttachmentPath(path: String, allowHome: Boolean = false): Boolean {
    if (path.isBlank() || path.any { it == '\n' || it == '\r' || it == '\u0000' }) return false
    if (path.startsWith('/') || windowsDriveRoot.containsMatchIn(path)) return true
    if (path.startsWith("\\\\")) {
        val parts = path.drop(2).split('/', '\\', limit = 3)
        return parts.size >= 2 && parts.take(2).all { part ->
            part.isNotBlank() && part != "." && part != ".." && part.none { it in ":?*\"<>|" }
        }
    }
    return allowHome && (path.startsWith("~/") || path.startsWith("~\\"))
}

/** Compact last path segment for POSIX or Windows paths, blank for bare roots (e.g. "/", "C:\"). */
fun compactFolderName(path: String?): String {
    val trimmed = path?.trim().orEmpty().trimEnd('/', '\\')
    if (trimmed.isEmpty()) return ""
    val segment = trimmed.substringAfterLast('/').substringAfterLast('\\')
    return if (segment.length == 2 && segment[0].isLetter() && segment[1] == ':') "" else segment
}
