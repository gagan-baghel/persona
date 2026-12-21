package persona.feature.chat

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import persona.core.designsystem.FileThumbnails
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JIcon
import persona.core.designsystem.PathChip
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberCopy
import persona.core.designsystem.rememberOpenEdge
import persona.core.designsystem.unfolding
import persona.core.domain.PathRefs
import java.util.Locale

/** Hub hello capability announcing `GET /api/v1/machines/{mid}/file/thumb`. */
internal const val FILE_THUMB_FEATURE = "file_thumb"

/** Maximum unique file path candidates extracted from an assistant reply before splitting and capping. */
internal const val REPLY_FILE_CANDIDATE_LIMIT = 24

/** Long side requested from `file/thumb` for reply picture tiles (matches web `PICTURE_THUMB = 256`). */
internal const val REPLY_PICTURE_THUMB_PIXELS = 256

/** Square reply picture tile size (56 dp, matching iOS `box56` and the composer tile scale). */
private val ReplyPictureThumbSize = Tokens.Size.box64 - Tokens.Space.Standard.s

/**
 * Which of an answer's files show how ([ReplyFileRows], #25541 / #25663; mirrors iOS `ReplyFileSplit` and web
 * `ReplyFileList`): pictures first as thumbnails (at most [MOST_PICTURES]), the rest as chips (at most [MOST_EACH])
 * and document cards (at most [MOST_EACH]). Two or more non-thumbnail files fold under one row whose count matches
 * what opens.
 */
internal data class ReplyFileSplit(
    val pictures: List<String>,
    val chips: List<String>,
    val documents: List<String>,
) {
    /** The files other than the thumbnails: what the fold counts and opens. */
    val count: Int get() = chips.size + documents.size

    /** Two or more of them fold into one row; one alone shows as it is. */
    val folds: Boolean get() = count > 1

    val isEmpty: Boolean get() = pictures.isEmpty() && count == 0

    fun showsFiles(unfolded: Boolean): Boolean = count == 1 || (count > 1 && unfolded)

    companion object {
        /** Most thumbnails under one answer (matches iOS `ReplyFileSplit.mostPictures` and web's 8-path cap). */
        const val MOST_PICTURES = 8

        /** Most chips, and most document cards (matches iOS `ReplyFileSplit.mostEach`). */
        const val MOST_EACH = 6

        private val PICTURE_EXTENSIONS = setOf(
            "png", "jpg", "jpeg", "gif", "webp", "heic", "heif",
            "avif", "svg", "bmp", "tif", "tiff", "ico",
        )

        /** Whether [path] names a picture shown as a thumbnail under a reply rather than a chip. */
        fun isPicture(path: String): Boolean {
            if (path.endsWith("/") || path.endsWith("\\")) return false
            val name = fileLabel(path)
            val dot = name.lastIndexOf('.')
            if (dot <= 0 || dot + 1 >= name.length) return false
            return name.substring(dot + 1).lowercase(Locale.ROOT) in PICTURE_EXTENSIONS
        }

        /**
         * Splits [chips] (non-document paths, including pictures) and [documents] (document paths).
         * Pictures in [failed], or all pictures when [thumbnailsAvailable] is false, degrade back to chips.
         */
        fun split(
            chips: List<String>,
            documents: List<String>,
            failed: Set<String> = emptySet(),
            thumbnailsAvailable: Boolean = true,
        ): ReplyFileSplit {
            val pictures = if (!thumbnailsAvailable) emptyList()
            else chips.filter { isPicture(it) && it !in failed }.take(MOST_PICTURES)
            val pictureSet = pictures.toSet()
            val remainingChips = chips.filter { it !in pictureSet }.take(MOST_EACH)
            val cappedDocuments = documents.take(MOST_EACH)
            return ReplyFileSplit(pictures = pictures, chips = remainingChips, documents = cappedDocuments)
        }

        /** Convenience split from an ordered list of linkable reply paths, partitioning documents automatically. */
        fun fromPaths(
            paths: List<String>,
            failed: Set<String> = emptySet(),
            thumbnailsAvailable: Boolean = true,
        ): ReplyFileSplit {
            val (documents, nonDocuments) = paths.partition(FileThumbnails::isDocument)
            return split(
                chips = nonDocuments,
                documents = documents,
                failed = failed,
                thumbnailsAvailable = thumbnailsAvailable,
            )
        }
    }
}

/**
 * Extracts up to [REPLY_FILE_CANDIDATE_LIMIT] unique file paths referenced in an assistant reply outside
 * `persona-card` / `persona-view` fences, preserving appearance order.
 */
internal fun replyPathsInText(text: String, exclude: Collection<String> = emptyList()): List<String> {
    val cards = PathLinks.cardFences(text)
    val refs = PathLinks.outsideCards(PathRefs.find(text, Int.MAX_VALUE), cards)
    val unique = PathRefs.unique(PathRefs.split(refs) { true }, limit = REPLY_FILE_CANDIDATE_LIMIT + exclude.size)
    return if (exclude.isEmpty()) unique.take(REPLY_FILE_CANDIDATE_LIMIT)
    else unique.filterNot { it in exclude }.take(REPLY_FILE_CANDIDATE_LIMIT)
}

/**
 * The files an answer names that exist on the computer (#25541 / #25663; web `ReplyFileList`, iOS `ReplyFileRows`):
 * pictures as thumbnails in a wrapping flow row, other files as chips or document cards with two or more folded
 * under one "N files" row that opens them in place. Pictures without a thumbnail (no `file_thumb` hub capability or
 * load/decode failure) gracefully degrade back to file chips.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ReplyFileRows(
    paths: List<String>,
    itemId: String,
    onOpenImage: ((String) -> Boolean)? = null,
) {
    val actions = LocalChatRowActions.current
    val open = actions?.openPath
    if (open == null && onOpenImage == null) return
    if (paths.isEmpty()) return

    val presence = actions?.paths
    if (presence != null) LaunchedEffect(presence, paths) { presence.ask(paths) }

    val candidates = if (open != null) paths else paths.filter(ReplyFileSplit::isPicture)
    val shown = if (presence == null) candidates else candidates.filter(presence::linkable)
    if (shown.isEmpty()) return

    val thumbnailsAvailable = actions?.thumbnails != null
    var failed by remember(itemId, thumbnailsAvailable) { mutableStateOf(emptySet<String>()) }
    var unfolded by rememberSaveable(itemId) { mutableStateOf(false) }
    var inspecting by remember(itemId) { mutableStateOf<String?>(null) }

    val split = remember(shown, failed, thumbnailsAvailable, open != null) {
        if (open == null) {
            ReplyFileSplit.split(
                chips = shown,
                documents = emptyList(),
                failed = failed,
                thumbnailsAvailable = thumbnailsAvailable,
            )
        } else {
            ReplyFileSplit.fromPaths(shown, failed = failed, thumbnailsAvailable = thumbnailsAvailable)
        }
    }
    if (split.isEmpty) return

    val openPicture: (String) -> Unit = { path ->
        if (onOpenImage?.invoke(path) != true) open?.invoke(path, null)
    }
    val edge = rememberOpenEdge(itemId)
    val revealing = edge.revealing(unfolded)

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(top = Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
    ) {
        if (split.pictures.isNotEmpty()) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                split.pictures.forEach { path ->
                    key(path) {
                        ReplyPictureThumb(
                            path = path,
                            thumbnail = actions?.thumbnails?.invoke(path),
                            onClick = { openPicture(path) },
                            onLongClick = { inspecting = path },
                            onFail = { failed = failed + path },
                        )
                    }
                }
            }
        }
        if (split.folds) {
            PathChip(
                text = pluralStringResource(R.plurals.chat_reply_files_count, split.count, split.count),
                icon = PersonaIcons.file,
                onClick = { unfolded = !unfolded },
                modifier = Modifier.testTag("reply-files-fold"),
                disclosure = unfolded,
            )
        }
        if (split.showsFiles(unfolded)) {
            Column(
                modifier = if (split.folds) Modifier.unfolding(revealing) else Modifier,
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
            ) {
                if (split.chips.isNotEmpty()) {
                    FileChipRow(
                        paths = split.chips,
                        alignEnd = false,
                        open = open,
                        onOpenImage = onOpenImage,
                        topPadding = false,
                    )
                }
                if (split.documents.isNotEmpty()) {
                    DocumentCards(split.documents, alreadyChecked = true, topPadding = false)
                }
            }
        }
    }

    inspecting?.let { path ->
        ReplyPictureActionSheet(
            path = path,
            onDismiss = { inspecting = null },
            onOpen = { openPicture(path) },
        )
    }
}

private sealed interface ReplyThumbLoad {
    data object Loading : ReplyThumbLoad
    data object Failed : ReplyThumbLoad
    class Ready(val image: ImageBitmap) : ReplyThumbLoad
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun ReplyPictureThumb(
    path: String,
    thumbnail: Pair<String, suspend (Int) -> ByteArray?>?,
    onClick: () -> Unit,
    onLongClick: () -> Unit,
    onFail: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val shape = PersonaTheme.shapes.controlShape
    val well = if (palette.sunken == palette.surface || palette.sunken == palette.background) {
        palette.surfaceStrong
    } else {
        palette.sunken
    }
    val name = fileLabel(path)
    val viewLabel = stringResource(R.string.chat_viewed_view)
    val actionsLabel = stringResource(R.string.chat_reply_picture_actions)

    val currentOnFail by rememberUpdatedState(onFail)
    val initial: ReplyThumbLoad = when {
        thumbnail == null -> ReplyThumbLoad.Failed
        else -> FileThumbnails.cached(thumbnail.first)?.let { ReplyThumbLoad.Ready(it) } ?: ReplyThumbLoad.Loading
    }
    val state by produceState<ReplyThumbLoad>(initial, thumbnail?.first, thumbnail != null) {
        if (thumbnail == null) {
            value = ReplyThumbLoad.Failed
            currentOnFail()
            return@produceState
        }
        val cached = FileThumbnails.cached(thumbnail.first)
        if (cached != null) {
            value = ReplyThumbLoad.Ready(cached)
            return@produceState
        }
        value = ReplyThumbLoad.Loading
        val loaded = FileThumbnails.picture(thumbnail.first, REPLY_PICTURE_THUMB_PIXELS, thumbnail.second)
        if (loaded != null) {
            value = ReplyThumbLoad.Ready(loaded)
        } else {
            value = ReplyThumbLoad.Failed
            currentOnFail()
        }
    }

    if (state is ReplyThumbLoad.Failed) return

    val ready = (state as? ReplyThumbLoad.Ready)?.image
    Box(
        modifier = Modifier
            .testTag("reply-picture-$path")
            .size(ReplyPictureThumbSize)
            .clip(shape)
            .background(well)
            .border(Tokens.Size.hairline, palette.line, shape)
            .combinedClickable(
                role = Role.Button,
                onClickLabel = viewLabel,
                onClick = onClick,
                onLongClickLabel = actionsLabel,
                onLongClick = onLongClick,
            )
            .semantics { contentDescription = name },
        contentAlignment = Alignment.Center,
    ) {
        if (ready != null) {
            Image(
                bitmap = ready,
                contentDescription = null,
                modifier = Modifier.fillMaxSize(),
                contentScale = ContentScale.Crop,
            )
        } else {
            JIcon(
                PersonaIcons.photo,
                null,
                size = Tokens.Size.iconXS,
                tint = palette.ink3,
                decorative = true,
            )
        }
    }
}

@Composable
private fun ReplyPictureActionSheet(
    path: String,
    onDismiss: () -> Unit,
    onOpen: () -> Unit,
) {
    val copy = rememberCopy()
    val pathCopied = stringResource(R.string.chat_file_path_copied)
    JActionSheet(
        actions = listOf(
            JAction(stringResource(R.string.chat_file_open), PersonaIcons.photo, onClick = onOpen),
            JAction(stringResource(R.string.chat_file_copy_path), PersonaIcons.copy) { copy(path, pathCopied) },
        ),
        onDismiss = onDismiss,
        title = fileLabel(path),
        preview = path,
    )
}
