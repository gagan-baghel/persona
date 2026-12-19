package persona.feature.files

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JLoading
import persona.core.designsystem.JRow
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import java.util.Locale

/** One matching file or folder found under the shown directory (#5827). */
data class FileFindHit(
    /** Path relative to the searched folder, using `/`. */
    val path: String,
    val dir: Boolean,
) {
    val name: String get() = path.substringAfterLast('/')
    /** Parent folder relative to the searched folder, or `""` at the top level. */
    val folder: String
        get() {
            val slash = path.lastIndexOf('/')
            return if (slash < 0) "" else path.substring(0, slash)
        }
}

/** UI state of Find-by-name in the active folder. */
sealed interface FileFindState {
    data object Idle : FileFindState
    data object Loading : FileFindState
    data class Ready(
        val root: String,
        val hits: List<FileFindHit>,
        val truncated: Boolean,
    ) : FileFindState
    data class Failed(val message: String) : FileFindState
}

/**
 * Pure name-search index & ranking matching `web/src/lib/files-find-name.ts` and iOS `FileFind`:
 * - Derives parent folders from the file listing so folders appear as hits of their own.
 * - Every whitespace-separated query word must match the item's name (case-insensitive).
 * - Ranks exact name (+4), prefix (+3), word-start (+2), anywhere (+1); then folders before files,
 *   then shorter path, then lexicographic order; caps at [MAX_HITS].
 */
internal object FileFindEngine {
    const val MAX_HITS = 200

    /** Expands [files] into sorted unique parent folders followed by files. */
    fun entries(files: List<String>): List<FileFindHit> {
        val dirs = LinkedHashSet<String>()
        for (raw in files) {
            val clean = raw.trim('/')
            if (clean.isEmpty()) continue
            var slash = clean.lastIndexOf('/')
            while (slash > 0) {
                val parent = clean.substring(0, slash)
                if (!dirs.add(parent)) break
                slash = parent.lastIndexOf('/')
            }
        }
        val folderHits = dirs.sorted().map { FileFindHit(it, dir = true) }
        val fileHits = files.mapNotNull { raw ->
            val clean = raw.trim('/')
            if (clean.isEmpty()) null else FileFindHit(clean, dir = false)
        }
        return folderHits + fileHits
    }

    /** Matches [query] words against [entries] and returns up to [limit] ranked hits. */
    fun search(entries: List<FileFindHit>, query: String, limit: Int = MAX_HITS): List<FileFindHit> {
        val words = query.trim().split(Regex("\\s+")).map { it.lowercase(Locale.ROOT) }.filter(String::isNotEmpty)
        if (words.isEmpty() || limit <= 0) return emptyList()
        val scored = ArrayList<Pair<Int, FileFindHit>>()
        for (entry in entries) {
            val name = entry.name.lowercase(Locale.ROOT)
            var score = 0
            var fits = true
            for (word in words) {
                val index = name.indexOf(word)
                if (index < 0) {
                    fits = false
                    break
                }
                score += when {
                    name == word -> 4
                    index == 0 -> 3
                    isWordStart(name, index) -> 2
                    else -> 1
                }
            }
            if (fits) scored.add(score to entry)
        }
        scored.sortWith(
            compareByDescending<Pair<Int, FileFindHit>> { it.first }
                .thenByDescending { it.second.dir }
                .thenBy { it.second.path.length }
                .thenBy { it.second.path },
        )
        return scored.take(limit).map { it.second }
    }

    private fun isWordStart(text: String, index: Int): Boolean {
        if (index <= 0) return true
        val prev = text[index - 1]
        return !prev.isLetterOrDigit()
    }
}

/** Renders the Find-by-name results list inside [FilesBrowser]'s `LazyColumn`. */
internal fun LazyListScope.fileFindResults(
    findState: FileFindState,
    home: String?,
    onOpenHit: (root: String, hit: FileFindHit) -> Unit,
    onRetry: () -> Unit,
) {
    when (findState) {
        FileFindState.Idle, FileFindState.Loading -> {
            item(key = "find-loading") {
                JLoading(text = stringResource(R.string.files_find_loading))
            }
        }
        is FileFindState.Failed -> {
            item(key = "find-failed") {
                RetryState(
                    title = stringResource(R.string.files_find_failed),
                    message = findState.message,
                    retry = onRetry,
                )
            }
        }
        is FileFindState.Ready -> {
            item(key = "find-count") {
                val folderName = FilesNavPaths.folderName(findState.root, home)
                Text(
                    text = pluralStringResource(R.plurals.files_find_found, findState.hits.size, folderName, findState.hits.size),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink2,
                    modifier = Modifier.padding(vertical = Tokens.Space.xs).testTag("files-find-count"),
                )
            }
            if (findState.hits.isEmpty()) {
                item(key = "find-empty") {
                    JEmptyState(
                        title = stringResource(R.string.files_find_empty_title),
                        description = stringResource(R.string.files_find_empty_message),
                    )
                }
            } else {
                itemsIndexed(
                    items = findState.hits,
                    key = { _, hit -> "find:${if (hit.dir) "d:" else "f:"}${hit.path}" },
                    contentType = { _, _ -> "find-hit" },
                ) { index, hit ->
                    JGroupItem(GroupPosition.of(index, findState.hits.size)) {
                        FileFindHitRow(hit = hit, onClick = { onOpenHit(findState.root, hit) })
                    }
                }
            }
            if (findState.truncated) {
                item(key = "find-truncated") {
                    Notice(stringResource(R.string.files_find_truncated), padded = false)
                }
            }
        }
    }
}

@Composable
private fun FileFindHitRow(
    hit: FileFindHit,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val relativeFolder = if (hit.folder.isEmpty()) "./" else "${hit.folder}/"
    JRow(
        onClick = onClick,
        modifier = Modifier.testTag("files-find-hit-${hit.path}"),
        chevron = hit.dir,
    ) {
        JIcon(
            icon = if (hit.dir) PersonaIcons.folder else fileIcon(hit.name),
            contentDescription = null,
            tint = if (hit.dir) palette.accent else palette.ink2,
            decorative = true,
        )
        Spacer(Modifier.width(Tokens.Space.l))
        Column(Modifier.weight(1f)) {
            Text(
                text = hit.name,
                style = PersonaTheme.type.body,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Text(
                text = relativeFolder,
                style = PersonaTheme.type.codeSmall,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}
