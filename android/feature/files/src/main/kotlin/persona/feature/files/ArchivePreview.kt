package persona.feature.files

import android.content.res.Resources
import androidx.annotation.StringRes
import org.json.JSONArray
import org.json.JSONObject
import persona.core.contracts.api.SessionArchiveEntry
import persona.core.designsystem.FileThumbnails
import persona.core.hub.HubFailure
import java.io.File
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.CodingErrorAction
import java.nio.charset.StandardCharsets
import java.text.Normalizer
import java.util.Locale

/**
 * Pure archive preview helpers aligned with `docs/protocol/protocol.md` ("File preview"),
 * Web `archive.ts`, and iOS `ArchivePreview.swift`.
 */
internal object ArchiveFileType {
    private val compoundSuffixes = listOf(".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst")
    private val singleExtensions = setOf(
        "zip", "tar", "tgz", "tbz2", "tbz", "txz", "tzst",
        "7z", "rar", "gz", "bz2", "xz", "zst",
    )

    /** Office and iWork ZIP-based document containers stay with their dedicated viewers. */
    internal val excludedDocumentExtensions = setOf(
        "docx", "docm", "dotx",
        "pptx", "pptm", "ppsx", "potx",
        "xlsx", "xlsm", "xlsb",
        "odt", "ods", "odp",
        "pages", "numbers", "key",
    )

    /** Whether [nameOrPath] should open as an archive tree when the hub advertises `file_archive`. */
    fun matches(nameOrPath: String): Boolean {
        val trimmed = nameOrPath.trim()
        if (trimmed.isEmpty() || trimmed.endsWith("/")) return false
        val leaf = FilesPaths.name(trimmed).trim().lowercase(Locale.ROOT)
        if (leaf.isEmpty() || leaf == "/") return false
        val ext = FilesPaths.extension(leaf)
        if (ext in excludedDocumentExtensions) return false
        if (compoundSuffixes.any { leaf == it }) return false
        if (compoundSuffixes.any { leaf.endsWith(it) && leaf.length > it.length }) return true
        val dot = leaf.lastIndexOf('.')
        if (dot <= 0) return false
        return ext.isNotEmpty() && ext in singleExtensions
    }
}

/** Maximum bytes buffered in memory for text/code/Markdown/JSON/HTML/CSV archive entry preview (4 MiB). */
internal const val ARCHIVE_TEXT_PREVIEW_MAX_BYTES = 4 * 1024 * 1024

/** Minimum total entry count above which the archive tree displays the inline filter field. */
internal const val ARCHIVE_FILTER_THRESHOLD = 15

/** Preview renderer category chosen for a single readable entry inside an archive. */
internal enum class ArchiveEntryKind {
    Image,
    Pdf,
    Video,
    Audio,
    Workbook,
    TextOrBinary;

    companion object {
        private val rasterImages = setOf("png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "bmp", "tif", "tiff", "avif")
        private val audioExtensions = setOf("mp3", "m4a", "aac", "wav", "ogg", "oga", "opus", "flac", "amr", "3gp", "mid", "midi")

        fun of(name: String, mime: String?): ArchiveEntryKind {
            val ext = FilesPaths.extension(name)
            val mediaType = mime?.substringBefore(';')?.trim()?.lowercase(Locale.ROOT).orEmpty()
            if (ext in rasterImages) return Image
            if (ext == "pdf") return Pdf
            if (ext == "key" && mediaType.startsWith("text/")) return TextOrBinary
            if (TableFiles.isWorkbook(name)) return Workbook
            if (FileThumbnails.isVideo(name)) return Video
            if (ext in audioExtensions) return Audio
            if (ext == "svg" || mediaType == "image/svg+xml") return TextOrBinary
            // Honor explicit binary media MIME when the extension does not identify a known text/source format.
            if (ext.isEmpty() || ext !in knownTextExtensions) {
                if (mediaType.startsWith("image/")) return Image
                if (mediaType == "application/pdf") return Pdf
                if (mediaType.startsWith("video/")) return Video
                if (mediaType.startsWith("audio/")) return Audio
            }
            return TextOrBinary
        }

        private val knownTextExtensions = setOf(
            "ts", "mts", "cts", "tsx", "js", "jsx", "mjs", "cjs", "kt", "kts", "java", "go", "rs", "swift",
            "py", "rb", "c", "h", "cpp", "hpp", "cc", "m", "mm", "sh", "zsh", "bash", "json", "jsonl", "ndjson",
            "yaml", "yml", "toml", "xml", "html", "htm", "css", "scss", "sql", "md", "markdown", "mdx", "txt",
            "log", "csv", "tsv", "ipynb", "gradle", "plist", "ini", "cfg", "conf", "env", "key",
        )
    }
}

/** Decodes [bytes] strictly as UTF-8 without NUL bytes; returns null for binary payloads. */
internal fun decodeArchivePreviewText(bytes: ByteArray): String? {
    for (b in bytes) {
        if (b == 0.toByte()) return null
    }
    val decoder = StandardCharsets.UTF_8.newDecoder()
        .onMalformedInput(CodingErrorAction.REPORT)
        .onUnmappableCharacter(CodingErrorAction.REPORT)
    return try {
        decoder.decode(ByteBuffer.wrap(bytes)).toString()
    } catch (_: CharacterCodingException) {
        null
    }
}

/** Formats a JSON object or array for readable preview; returns null when invalid or not JSON. */
internal fun prettyArchiveJson(text: String): String? {
    val trimmed = text.trim()
    if (trimmed.isEmpty()) return null
    return try {
        when (trimmed[0]) {
            '{' -> JSONObject(trimmed).toString(2)
            '[' -> JSONArray(trimmed).toString(2)
            else -> null
        }
    } catch (_: Exception) {
        null
    }
}

internal fun isJsonFileName(name: String): Boolean =
    FilesPaths.extension(name) in setOf("json", "geojson")

/** One node in an archive's directory tree. [path] is normalized without leading or trailing slashes. */
data class ArchiveTreeNode(
    val path: String,
    val name: String,
    val isDir: Boolean,
    val depth: Int = 0,
    val size: Long = 0,
    val sizeKnown: Boolean = true,
    val compressedSize: Long? = null,
    val mtime: String? = null,
    val encrypted: Boolean = false,
    val symlink: Boolean = false,
    val linkTarget: String? = null,
    val mime: String? = null,
    val fileCount: Int = 0,
    val children: List<Int> = emptyList(),
    val searchKey: String = "",
)

/**
 * Immutable directory tree built once off the main thread from flat [SessionArchiveEntry] items:
 * missing parent folders are synthesized, folders sort before files in natural case-insensitive order,
 * and flattening/filtering operate on flat index arrays for smooth scrolling up to 10,000 entries.
 */
class ArchiveTree private constructor(
    val nodes: List<ArchiveTreeNode>,
    val roots: List<Int>,
    val files: Int,
    val folders: Int,
) {
    val isEmpty: Boolean get() = roots.isEmpty()

    /** Auto-expands a lone top-level folder (common in release tarballs); keeps multi-root trees tidy. */
    val defaultExpanded: Set<String>
        get() = if (roots.size == 1 && nodes[roots[0]].isDir) setOf(nodes[roots[0]].path) else emptySet()

    /** Every directory path in this tree, for Expand all. */
    val folderPaths: Set<String>
        get() = nodes.asSequence().filter { it.isDir }.map { it.path }.toSet()

    /**
     * Flattens visible rows in display order (indices into [nodes]).
     * When [query] is non-blank, matches paths case-insensitively and retains matching entries with all ancestors expanded.
     */
    fun flatten(expanded: Set<String>, query: String = ""): List<Int> {
        val normalizedQuery = normalizeSearch(query.trim())
        if (normalizedQuery.isEmpty()) {
            val out = ArrayList<Int>(nodes.size.coerceAtMost(256))
            fun walkOpen(list: List<Int>) {
                for (index in list) {
                    out.add(index)
                    val node = nodes[index]
                    if (node.isDir && node.path in expanded) {
                        walkOpen(node.children)
                    }
                }
            }
            walkOpen(roots)
            return out
        }

        val out = ArrayList<Int>(64)
        fun walkFiltered(list: List<Int>): Boolean {
            var any = false
            for (index in list) {
                val node = nodes[index]
                val selfMatch = node.searchKey.contains(normalizedQuery)
                if (!node.isDir) {
                    if (selfMatch) {
                        out.add(index)
                        any = true
                    }
                    continue
                }
                val startSize = out.size
                out.add(index)
                val childMatch = walkFiltered(node.children)
                if (selfMatch || childMatch) {
                    any = true
                } else {
                    while (out.size > startSize) {
                        out.removeAt(out.lastIndex)
                    }
                }
            }
            return any
        }
        walkFiltered(roots)
        return out
    }

    companion object {
        fun build(entries: List<SessionArchiveEntry>): ArchiveTree {
            class MutableNode(
                val path: String,
                val name: String,
                val isDir: Boolean,
                var size: Long = 0,
                var sizeKnown: Boolean = true,
                var compressedSize: Long? = null,
                var mtime: String? = null,
                var encrypted: Boolean = false,
                var symlink: Boolean = false,
                var linkTarget: String? = null,
                var mime: String? = null,
                var depth: Int = 0,
                var fileCount: Int = 0,
                val children: MutableList<Int> = mutableListOf(),
            )

            val mutableNodes = ArrayList<MutableNode>(entries.size)
            val rootIndices = ArrayList<Int>()
            val byPath = HashMap<String, Int>(entries.size * 2)

            lateinit var ensureDir: (String) -> Int
            fun addNode(node: MutableNode, parent: String?): Int {
                val index = mutableNodes.size
                mutableNodes.add(node)
                byPath[node.path] = index
                if (parent == null) {
                    rootIndices.add(index)
                } else {
                    val parentIndex = ensureDir(parent)
                    mutableNodes[parentIndex].children.add(index)
                }
                return index
            }

            ensureDir = { dirPath ->
                byPath[dirPath] ?: run {
                    val slash = dirPath.lastIndexOf('/')
                    val name = if (slash >= 0) dirPath.substring(slash + 1) else dirPath
                    val parent = if (slash >= 0) dirPath.substring(0, slash) else null
                    addNode(MutableNode(path = dirPath, name = name, isDir = true), parent)
                }
            }

            for (raw in entries) {
                val clean = raw.path.trim('/')
                if (clean.isEmpty()) continue
                val slash = clean.lastIndexOf('/')
                if (raw.isDir && !raw.symlink) {
                    val dirIdx = ensureDir(clean)
                    if (!raw.mtime.isNullOrBlank()) mutableNodes[dirIdx].mtime = raw.mtime
                    continue
                }
                if (clean in byPath) continue
                val name = raw.name.ifBlank { if (slash >= 0) clean.substring(slash + 1) else clean }
                val parent = if (slash >= 0) clean.substring(0, slash) else null
                addNode(
                    MutableNode(
                        path = clean,
                        name = name,
                        isDir = false,
                        size = raw.size,
                        sizeKnown = raw.sizeKnown,
                        compressedSize = raw.compressedSize,
                        mtime = raw.mtime,
                        encrypted = raw.encrypted,
                        symlink = raw.symlink,
                        linkTarget = raw.linkTarget,
                        mime = raw.mime,
                    ),
                    parent,
                )
            }

            val comparator = Comparator<Int> { a, b ->
                val x = mutableNodes[a]
                val y = mutableNodes[b]
                if (x.isDir != y.isDir) return@Comparator if (x.isDir) -1 else 1
                val cmp = naturalCompare(x.name, y.name)
                if (cmp != 0) cmp else x.path.compareTo(y.path)
            }

            var fileCountTotal = 0
            var folderCountTotal = 0

            fun finalizeList(list: MutableList<Int>, depth: Int): Int {
                list.sortWith(comparator)
                var count = 0
                for (index in list) {
                    val node = mutableNodes[index]
                    node.depth = depth
                    if (node.isDir) {
                        folderCountTotal += 1
                        val subCount = finalizeList(node.children, depth + 1)
                        node.fileCount = subCount
                        count += subCount
                    } else {
                        fileCountTotal += 1
                        count += 1
                    }
                }
                return count
            }

            finalizeList(rootIndices, 0)

            val frozenNodes = mutableNodes.map { node ->
                ArchiveTreeNode(
                    path = node.path,
                    name = node.name,
                    isDir = node.isDir,
                    depth = node.depth,
                    size = node.size,
                    sizeKnown = node.sizeKnown,
                    compressedSize = node.compressedSize,
                    mtime = node.mtime,
                    encrypted = node.encrypted,
                    symlink = node.symlink,
                    linkTarget = node.linkTarget,
                    mime = node.mime,
                    fileCount = node.fileCount,
                    children = node.children.toList(),
                    searchKey = normalizeSearch(node.path),
                )
            }
            return ArchiveTree(
                nodes = frozenNodes,
                roots = rootIndices.toList(),
                files = fileCountTotal,
                folders = folderCountTotal,
            )
        }

        private fun normalizeSearch(text: String): String =
            if (text.isEmpty()) "" else Normalizer.normalize(text, Normalizer.Form.NFC).lowercase(Locale.ROOT)
    }
}

/**
 * Case-insensitive natural sort comparator (`file2.txt` before `file10.txt`), zero regex allocations.
 */
internal fun naturalCompare(a: String, b: String): Int {
    var ia = 0
    var ib = 0
    val na = a.length
    val nb = b.length
    while (ia < na && ib < nb) {
        val ca = a[ia]
        val cb = b[ib]
        if (ca in '0'..'9' && cb in '0'..'9') {
            var za = ia
            while (za < na && a[za] == '0') za++
            var zb = ib
            while (zb < nb && b[zb] == '0') zb++

            var ea = za
            while (ea < na && a[ea] in '0'..'9') ea++
            var eb = zb
            while (eb < nb && b[eb] in '0'..'9') eb++

            val lenA = ea - za
            val lenB = eb - zb
            if (lenA != lenB) return lenA - lenB
            for (k in 0 until lenA) {
                val diff = a[za + k] - b[zb + k]
                if (diff != 0) return diff
            }
            // Equal numeric values: fewer leading zeros first, then continue.
            val rawLenA = ea - ia
            val rawLenB = eb - ib
            if (rawLenA != rawLenB) return rawLenA - rawLenB
            ia = ea
            ib = eb
        } else {
            val la = ca.lowercaseChar()
            val lb = cb.lowercaseChar()
            if (la != lb) return la.compareTo(lb)
            ia++
            ib++
        }
    }
    return (na - ia) - (nb - ib)
}

/** Reason why a file inside an archive cannot be opened for preview. */
internal sealed interface ArchiveEntryBlock {
    data class Symlink(val target: String?) : ArchiveEntryBlock
    data object Encrypted : ArchiveEntryBlock
    data class TooLarge(val maxBytes: Long) : ArchiveEntryBlock

    fun hint(resources: Resources, locale: Locale): String = when (this) {
        is Symlink -> resources.getString(R.string.files_archive_symlink_hint)
        Encrypted -> resources.getString(R.string.files_archive_encrypted_entry_hint)
        is TooLarge -> resources.getString(R.string.files_archive_too_large_entry_hint, fileSize(maxBytes, locale))
    }

    companion object {
        fun of(node: ArchiveTreeNode, maxEntryBytes: Long): ArchiveEntryBlock? {
            if (node.isDir) return null
            if (node.symlink) return Symlink(node.linkTarget?.takeIf { it.isNotBlank() })
            if (node.encrypted) return Encrypted
            if (node.sizeKnown && maxEntryBytes > 0L && node.size > maxEntryBytes) return TooLarge(maxEntryBytes)
            return null
        }
    }
}

/**
 * Plain-language presentation of hub/node failures when listing an archive or reading a single entry.
 * Mirrors Web `archiveErrorCopy` and iOS `ArchiveProblem` without leaking raw error codes or internal RPC names.
 */
sealed interface ArchiveProblem {
    data object Encrypted : ArchiveProblem
    data object Corrupt : ArchiveProblem
    data object Unsupported : ArchiveProblem
    data object ArchiveTooLarge : ArchiveProblem
    data object EntryTooLarge : ArchiveProblem
    data object Symlink : ArchiveProblem
    data object InvalidEntry : ArchiveProblem
    data object NotFound : ArchiveProblem
    data object Changed : ArchiveProblem
    data class Failed(val listing: Boolean, val detail: String?) : ArchiveProblem

    val retryable: Boolean get() = this is Failed
    val reloadArchive: Boolean get() = this is Changed
    val canDownloadArchive: Boolean get() = this !is NotFound

    @get:StringRes
    val titleRes: Int
        get() = when (this) {
            Encrypted -> R.string.files_archive_encrypted_title
            Corrupt -> R.string.files_archive_corrupt_title
            Unsupported -> R.string.files_archive_unsupported_title
            ArchiveTooLarge -> R.string.files_archive_too_large_title
            EntryTooLarge -> R.string.files_archive_entry_too_large_title
            Symlink -> R.string.files_archive_symlink_title
            InvalidEntry -> R.string.files_archive_invalid_entry_title
            NotFound -> R.string.files_archive_not_found_title
            Changed -> R.string.files_archive_changed_title
            is Failed -> if (listing) R.string.files_archive_load_failed_title else R.string.files_archive_entry_failed_title
        }

    fun message(resources: Resources): String = when (this) {
        Encrypted -> resources.getString(R.string.files_archive_encrypted_detail)
        Corrupt -> resources.getString(R.string.files_archive_corrupt_detail)
        Unsupported -> resources.getString(R.string.files_archive_unsupported_detail)
        ArchiveTooLarge -> resources.getString(R.string.files_archive_too_large_detail)
        EntryTooLarge -> resources.getString(R.string.files_archive_entry_too_large_detail)
        Symlink -> resources.getString(R.string.files_archive_symlink_detail)
        InvalidEntry -> resources.getString(R.string.files_archive_invalid_entry_detail)
        NotFound -> resources.getString(R.string.files_archive_not_found_detail)
        Changed -> resources.getString(R.string.files_archive_changed_detail)
        is Failed -> detail ?: resources.getString(R.string.files_archive_generic_detail)
    }

    companion object {
        private val leakedTokens = listOf(
            "file.archive",
            "/file/archive",
            "/api/v1/",
            "archive_encrypted",
            "archive_corrupt",
            "archive_unsupported",
            "archive_too_large",
            "archive_symlink",
            "archive_invalid_entry",
            "archive_",
            "node_outdated",
            "file_changed",
            "not_found",
            "http ",
        )

        /**
         * Returns `null` when [listing] should silently fall back to the existing whole-archive download card
         * (`409 node_outdated`, plain `404` on an older hub without the route, or `UnsupportedOperationException`).
         */
        fun of(error: Throwable, listing: Boolean): ArchiveProblem? {
            if (listing && error is UnsupportedOperationException) return null
            val failure = (error as? HubFailure)
                ?: generateSequence(error) { it.cause }.take(8).filterIsInstance<HubFailure>().firstOrNull()
                ?: return Failed(listing = listing, detail = plainDetail(error.message))

            val code = failure.code?.trim()?.lowercase(Locale.ROOT)?.takeIf { it.isNotEmpty() }
            if (code == "node_outdated") {
                return if (listing) null else Failed(listing = false, detail = null)
            }
            if (listing && failure.status == 404 && code == null) {
                return null
            }

            return when (code) {
                "archive_encrypted" -> Encrypted
                "archive_corrupt" -> Corrupt
                "archive_unsupported" -> Unsupported
                "archive_too_large" -> if (listing) ArchiveTooLarge else EntryTooLarge
                "archive_symlink" -> Symlink
                "archive_invalid_entry" -> InvalidEntry
                "not_found" -> NotFound
                "file_changed" -> Changed
                else -> {
                    val candidate = failure.userMessage
                        ?: failure.message.takeUnless { failure.status != null && failure.status!! >= 500 || it == failure.kind.name }
                    Failed(listing = listing, detail = plainDetail(candidate))
                }
            }
        }

        /** Keeps user-friendly explanations while stripping internal RPC names, raw codes, and HTTP statuses. */
        internal fun plainDetail(raw: String?): String? {
            val text = raw?.trim()?.takeIf { it.isNotEmpty() } ?: return null
            val lower = text.lowercase(Locale.ROOT)
            if (leakedTokens.any { lower.contains(it) }) return null
            return text
        }
    }
}

/** Temporary cache directory for streamed single archive entries, cleaned up when leaving the file viewer. */
internal object ArchiveEntryCache {
    const val FOLDER = "files-archive-entries"

    fun directory(cacheDir: File): File = File(cacheDir, FOLDER)

    fun entryFile(cacheDir: File, archivePath: String, entryPath: String, revision: String, entryName: String): File {
        val dir = directory(cacheDir).apply { mkdirs() }
        val key = "$archivePath\u0000$entryPath"
        val name = AudioFiles.cacheName(key, 0L, entryName, revision.ifBlank { null })
        return File(dir, name)
    }

    fun clear(cacheDir: File) {
        val _ = runCatching { directory(cacheDir).deleteRecursively() }
    }
}
