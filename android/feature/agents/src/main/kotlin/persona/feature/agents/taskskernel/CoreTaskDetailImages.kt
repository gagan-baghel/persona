package persona.feature.agents.taskskernel

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import persona.core.contracts.TODO_IMAGE_MAX_COUNT
import persona.core.contracts.TodoImage
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.TaskAddress
import persona.core.designsystem.ImageViewer
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JIcon
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSpinner
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.ViewerImage
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.agents.R
import persona.feature.agents.StoredImageEntry
import persona.feature.agents.StoredImageLoadState
import persona.feature.agents.defaultDecodeTodoThumb

private const val CORE_TASK_IMAGE_PARALLEL = 3

/**
 * Scoped private image loader for [CoreTaskDetailScreen], backed directly by [CoreTasksApi.image]
 * and reusing [StoredImageEntry] / [StoredImageLoadState] / [defaultDecodeTodoThumb] / [ImageViewer].
 */
@Stable
internal class CoreTaskImagesState(
    private val api: CoreTasksApi,
    private val decodeThumb: suspend (ByteArray) -> ImageBitmap? = ::defaultDecodeTodoThumb,
) {
    var entries by mutableStateOf<List<StoredImageEntry>>(emptyList())
        private set
    var viewerImageId by mutableStateOf<String?>(null)

    private var activeScopeKey: String = ""
    private var activeAddress: TaskAddress? = null
    private var generation: Long = 0L
    private val semaphore = Semaphore(CORE_TASK_IMAGE_PARALLEL)
    private val jobs = LinkedHashMap<String, Job>()

    fun sync(address: TaskAddress, images: List<TodoImage>, scope: CoroutineScope) {
        val nextScope = "${System.identityHashCode(api)}/${address.manager.raw}/${address.id.raw}"
        val valid = images
            .take(TODO_IMAGE_MAX_COUNT)
            .mapNotNull { img -> CoreTaskDetailFormat.validTaskImagePath(address.id.raw, img)?.let { path -> img to path } }

        if (nextScope != activeScopeKey) {
            clearActiveJobs()
            generation++
            activeScopeKey = nextScope
            activeAddress = address
            viewerImageId = null
            entries = valid.map { (img, path) -> StoredImageEntry(image = img, path = path) }
        } else {
            val existingById = entries.associateBy { it.image.id }
            val wantedIds = valid.mapTo(HashSet()) { it.first.id }
            jobs.keys.filter { it !in wantedIds }.forEach { id -> jobs.remove(id)?.cancel() }

            entries = valid.map { (img, path) ->
                val prev = existingById[img.id]
                if (prev != null && prev.path == path) {
                    prev.copy(image = img)
                } else {
                    jobs.remove(img.id)?.cancel()
                    StoredImageEntry(image = img, path = path)
                }
            }
            if (viewerImageId != null && viewerImageId !in wantedIds) {
                viewerImageId = null
            }
        }

        val currentGen = generation
        for (entry in entries) {
            if (entry.state == StoredImageLoadState.Queued && entry.image.id !in jobs) {
                launchLoad(entry.image.id, entry.path, currentGen, scope)
            }
        }
    }

    fun retry(imageId: String, scope: CoroutineScope) {
        val target = entries.firstOrNull { it.image.id == imageId } ?: return
        if (target.state != StoredImageLoadState.Failed) return
        jobs.remove(imageId)?.cancel()
        updateEntry(imageId) { it.copy(state = StoredImageLoadState.Queued) }
        launchLoad(imageId, target.path, generation, scope)
    }

    fun openViewer(imageId: String) {
        viewerImageId = imageId
    }

    fun closeViewer() {
        viewerImageId = null
    }

    fun dispose() {
        clearActiveJobs()
        generation++
        entries = emptyList()
        viewerImageId = null
        activeScopeKey = ""
        activeAddress = null
    }

    fun readyViewerImages(fallbackLabel: (Int) -> String): Pair<List<ViewerImage>, Int> {
        val ready = entries.mapIndexedNotNull { idx, entry ->
            val bytes = entry.bytes ?: return@mapIndexedNotNull null
            if (entry.state != StoredImageLoadState.Ready) return@mapIndexedNotNull null
            val label = entry.image.name.trim().ifEmpty { fallbackLabel(idx + 1) }
            entry.image.id to ViewerImage(
                key = "$activeScopeKey/${entry.image.id}",
                description = label,
                width = entry.image.width.takeIf { it > 0 },
                height = entry.image.height.takeIf { it > 0 },
                load = { bytes },
            )
        }
        val selected = viewerImageId
        val startIndex = if (selected == null) -1 else ready.indexOfFirst { it.first == selected }
        return ready.map { it.second } to startIndex
    }

    private fun launchLoad(imageId: String, path: String, expectedGen: Long, scope: CoroutineScope) {
        val address = activeAddress ?: run {
            updateEntry(imageId) { it.copy(state = StoredImageLoadState.Failed) }
            return
        }
        val job = scope.launch {
            try {
                semaphore.withPermit {
                    if (generation != expectedGen) return@withPermit
                    updateEntry(imageId) {
                        if (it.path == path) it.copy(state = StoredImageLoadState.Loading) else it
                    }
                    val bytes = api.image(address, imageId)
                    if (generation != expectedGen) return@withPermit
                    val thumb = runCatching { decodeThumb(bytes) }.getOrNull()
                    if (generation != expectedGen) return@withPermit
                    updateEntry(imageId) {
                        if (it.path == path) {
                            it.copy(state = StoredImageLoadState.Ready, bytes = bytes, thumbnail = thumb)
                        } else {
                            it
                        }
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (generation == expectedGen) {
                    updateEntry(imageId) {
                        if (it.path == path) it.copy(state = StoredImageLoadState.Failed) else it
                    }
                }
            } finally {
                if (generation == expectedGen) {
                    jobs.remove(imageId)
                }
            }
        }
        jobs[imageId] = job
    }

    private fun updateEntry(imageId: String, transform: (StoredImageEntry) -> StoredImageEntry) {
        entries = entries.map { if (it.image.id == imageId) transform(it) else it }
    }

    private fun clearActiveJobs() {
        jobs.values.forEach { it.cancel() }
        jobs.clear()
    }
}

@Composable
internal fun rememberCoreTaskImagesState(
    address: TaskAddress,
    images: List<TodoImage>,
    api: CoreTasksApi,
): CoreTaskImagesState {
    val scope = rememberCoroutineScope()
    val state = remember(api) { CoreTaskImagesState(api) }
    LaunchedEffect(address, images, api) {
        if (images.isNotEmpty()) {
            state.sync(address, images, scope)
        } else {
            state.dispose()
        }
    }
    DisposableEffect(state) {
        onDispose { state.dispose() }
    }
    return state
}

internal fun LazyListScope.coreTaskImagesSection(
    state: CoreTaskImagesState,
    scope: CoroutineScope,
) {
    if (state.entries.isEmpty()) return
    item(key = "core-detail-images-header") {
        JSectionHeader(
            title = stringResource(R.string.agents_tasks_kernel_images_title),
            count = state.entries.size,
            modifier = Modifier.testTag("core-detail-images-header"),
        )
    }
    item(key = "core-detail-images-card") {
        CoreTaskImagesCard(state = state, scope = scope)
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CoreTaskImagesCard(
    state: CoreTaskImagesState,
    scope: CoroutineScope,
) {
    val res = LocalResources.current
    val palette = PersonaTheme.palette
    val entries = state.entries
    val readyCount = entries.count { it.state == StoredImageLoadState.Ready }
    val failedEntries = entries.mapIndexedNotNull { idx, entry ->
        if (entry.state == StoredImageLoadState.Failed) idx to entry else null
    }

    JCard(Modifier.fillMaxWidth().testTag("core-detail-images-section")) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                entries.forEachIndexed { index, entry ->
                    val name = entry.image.name.trim().ifEmpty {
                        stringResource(R.string.agents_tasks_kernel_image_label, index + 1)
                    }
                    CoreTaskImageThumb(
                        entry = entry,
                        name = name,
                        onOpen = { state.openViewer(entry.image.id) },
                        onRetry = { state.retry(entry.image.id, scope) },
                    )
                }
            }

            if (readyCount == 0 && failedEntries.isEmpty()) {
                Text(
                    text = stringResource(R.string.agents_tasks_kernel_images_loading),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                    modifier = Modifier.testTag("core-detail-images-loading"),
                )
            }

            if (failedEntries.isNotEmpty()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    failedEntries.forEach { (index, entry) ->
                        val name = entry.image.name.trim().ifEmpty {
                            stringResource(R.string.agents_tasks_kernel_image_label, index + 1)
                        }
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_image_retry, name),
                            onClick = { state.retry(entry.image.id, scope) },
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.retry,
                            modifier = Modifier.testTag("core-detail-image-retry-${entry.image.id}"),
                        )
                    }
                }
            }
        }
    }

    val (viewerImages, startIndex) = remember(entries, state.viewerImageId) {
        state.readyViewerImages { n -> res.getString(R.string.agents_tasks_kernel_image_label, n) }
    }
    if (startIndex >= 0 && viewerImages.isNotEmpty()) {
        ImageViewer(
            images = viewerImages,
            initialIndex = startIndex,
            onDismiss = state::closeViewer,
        )
    }
}

@Composable
private fun CoreTaskImageThumb(
    entry: StoredImageEntry,
    name: String,
    onOpen: () -> Unit,
    onRetry: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val shape = RoundedCornerShape(Tokens.Radius.control)
    val openLabel = stringResource(R.string.agents_tasks_kernel_image_open, name)
    val retryLabel = stringResource(R.string.agents_tasks_kernel_image_retry, name)
    val borderColor = if (entry.state == StoredImageLoadState.Failed) palette.danger.dot else palette.line

    val clickModifier = when (entry.state) {
        StoredImageLoadState.Ready -> Modifier
            .clickable(role = Role.Button, onClickLabel = openLabel, onClick = onOpen)
            .semantics { contentDescription = openLabel }
        StoredImageLoadState.Failed -> Modifier
            .clickable(role = Role.Button, onClickLabel = retryLabel, onClick = onRetry)
            .semantics { contentDescription = retryLabel }
        else -> Modifier.semantics { contentDescription = name }
    }

    Box(
        modifier = Modifier
            .size(Tokens.Size.box80)
            .clip(shape)
            .background(palette.surfaceStrong)
            .border(Tokens.Size.line, borderColor, shape)
            .then(clickModifier)
            .testTag("core-detail-image-thumb-${entry.image.id}"),
        contentAlignment = Alignment.Center,
    ) {
        when (entry.state) {
            StoredImageLoadState.Ready -> {
                val bitmap = entry.thumbnail
                if (bitmap != null) {
                    Image(
                        bitmap = bitmap,
                        contentDescription = null,
                        modifier = Modifier.fillMaxSize(),
                        contentScale = ContentScale.Crop,
                    )
                } else {
                    JIcon(PersonaIcons.fileImage, null, size = Tokens.Size.icon, tint = palette.ink2)
                }
            }
            StoredImageLoadState.Queued, StoredImageLoadState.Loading -> {
                JSpinner(modifier = Modifier.size(Tokens.Size.iconXS))
            }
            StoredImageLoadState.Failed -> {
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                    modifier = Modifier.padding(Tokens.Space.xs),
                ) {
                    JIcon(PersonaIcons.retry, null, size = Tokens.Size.iconXS, tint = palette.danger.text)
                    Text(
                        text = stringResource(R.string.agents_tasks_kernel_image_failed_short),
                        style = PersonaTheme.type.micro,
                        color = palette.danger.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}
