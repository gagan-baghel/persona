package persona.feature.agents

import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import persona.core.contracts.TodoImage
import persona.core.designsystem.decodePicture

private const val TODO_IMAGE_THUMB_MAX_SIDE = 320

internal enum class StoredImageLoadState {
    Queued,
    Loading,
    Ready,
    Failed,
}

internal data class StoredImageEntry(
    val image: TodoImage,
    val path: String,
    val state: StoredImageLoadState = StoredImageLoadState.Queued,
    val bytes: ByteArray? = null,
    val thumbnail: ImageBitmap? = null,
)

internal suspend fun defaultDecodeTodoThumb(bytes: ByteArray): ImageBitmap? = withContext(Dispatchers.IO) {
    runCatching { decodePicture(bytes, TODO_IMAGE_THUMB_MAX_SIDE, atMost = true).asImageBitmap() }.getOrNull()
}
