package persona.core.domain.workspaceboard

/**
 * Matches Go `workspaceboard.CanonicalCwd` and Web `web/src/lib/workspace-directory.ts` for remote POSIX,
 * Windows drive (`C:\...`), and UNC (`\\server\share\...`) paths.
 */
fun canonicalWorkspaceDirectory(path: String): String? {
    if (path.isEmpty() || path.any { it.isISOControl() }) return null
    val slashed = path.replace('\\', '/')
    if (slashed.startsWith("//?/") || slashed.startsWith("//./") || slashed.startsWith("/??/") ||
        slashed == "//?" || slashed == "//." || slashed == "/??"
    ) {
        return null
    }
    if (path.length >= 2 && path[0].isAsciiLetter() && path[1] == ':') {
        if (path.length < 3 || (path[2] != '/' && path[2] != '\\')) return null
        return path.substring(0, 2).lowercase() + cleanAbsolutePath(path.substring(2).replace('\\', '/'))
    }
    if (path.startsWith("\\\\") || path.startsWith("//")) {
        val parts = path.substring(2).replace('\\', '/').split('/')
        if (parts.size < 2) return null
        val server = parts[0]
        val share = parts[1]
        if (server.isEmpty() || server == "." || server == ".." || server == "?" ||
            share.isEmpty() || share == "." || share == ".."
        ) {
            return null
        }
        val root = "//${server.lowercase()}/${share.lowercase()}"
        val rest = cleanAbsolutePath(parts.drop(2).joinToString("/"))
        return if (rest == "/") root else root + rest
    }
    if (!path.startsWith("/")) return null
    return cleanAbsolutePath(path)
}

/**
 * Comparison identity matching Go `workspaceboard.CwdKey` and Web `directoryKey`:
 * case-insensitive on Windows drives and UNC paths, case-sensitive on POSIX paths.
 */
fun workspaceDirectoryKey(path: String): String? {
    val canonical = canonicalWorkspaceDirectory(path) ?: return null
    val isWindowsDrive = canonical.length >= 3 &&
        canonical[0].isAsciiLetter() &&
        canonical[1] == ':' &&
        canonical[2] == '/'
    return if (isWindowsDrive || canonical.startsWith("//")) canonical.lowercase() else canonical
}

fun sameWorkspaceDirectory(a: String, b: String): Boolean {
    val keyA = workspaceDirectoryKey(a) ?: return false
    return keyA == workspaceDirectoryKey(b)
}

private fun cleanAbsolutePath(raw: String): String {
    val stack = ArrayList<String>()
    for (part in raw.split('/')) {
        if (part.isEmpty() || part == ".") continue
        if (part == "..") {
            if (stack.isNotEmpty()) stack.removeAt(stack.lastIndex)
        } else {
            stack.add(part)
        }
    }
    return "/" + stack.joinToString("/")
}

private fun Char.isAsciiLetter(): Boolean = (this in 'a'..'z') || (this in 'A'..'Z')
