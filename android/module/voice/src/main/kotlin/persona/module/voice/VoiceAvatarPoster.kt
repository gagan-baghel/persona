package persona.module.voice

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * Decoded avatar poster image ready to display (docs/assistant/voice.md §5.13 "Poster").
 * Carries its ETag/version, decoded bitmap, pixel dimensions, and sampled edge backdrop ARGB color
 * (matching iOS `VoiceAvatarPoster.edge` and Web `edgeColor`).
 */
internal data class VoiceAvatarPosterImage(
    val version: String,
    val etag: String?,
    val bitmap: ImageBitmap,
    val size: VoiceAvatarVideoSize,
    val backdropArgb: Int?,
) {
    override fun equals(other: Any?): Boolean =
        this === other || (other is VoiceAvatarPosterImage && version == other.version && size == other.size && backdropArgb == other.backdropArgb)

    override fun hashCode(): Int {
        var result = version.hashCode()
        result = 31 * result + size.hashCode()
        result = 31 * result + (backdropArgb ?: 0)
        return result
    }
}

/** Poster loading state for the avatar box. */
internal sealed interface VoiceAvatarPosterState {
    /** No poster named (or 404 `avatar_poster_none`): fall back to the app's own VoiceOrb. */
    data object None : VoiceAvatarPosterState

    /** A poster version was named and is being fetched/decoded: keep a plain backdrop instead of flashing VoiceOrb. */
    data object Loading : VoiceAvatarPosterState

    /** Poster decoded and ready to draw. */
    data class Ready(val image: VoiceAvatarPosterImage) : VoiceAvatarPosterState

    /** Poster fetch or decode failed: fall back to the app's own VoiceOrb. */
    data object Failed : VoiceAvatarPosterState

    val imageOrNull: VoiceAvatarPosterImage? get() = (this as? Ready)?.image

    /** Whether the poster box owns the visual slot (Loading or Ready). */
    val covers: Boolean get() = this is Loading || this is Ready
}

/** Raw HTTP result of `GET /api/v1/extensions/<id>/avatar/poster`. */
sealed interface AvatarPosterFetchResult {
    data class Ok(val bytes: ByteArray, val etag: String?, val contentType: String?) : AvatarPosterFetchResult {
        override fun equals(other: Any?): Boolean =
            this === other || (other is Ok && bytes.contentEquals(other.bytes) && etag == other.etag && contentType == other.contentType)

        override fun hashCode(): Int {
            var result = bytes.contentHashCode()
            result = 31 * result + (etag?.hashCode() ?: 0)
            result = 31 * result + (contentType?.hashCode() ?: 0)
            return result
        }
    }

    /** HTTP 304 Not Modified: keep the cached poster. */
    data object NotModified : AvatarPosterFetchResult

    /** HTTP 404 (`avatar_poster_none` or unsupported older extension): no poster. */
    data object None : AvatarPosterFetchResult

    /** Transient network/server failure. */
    data object Failed : AvatarPosterFetchResult
}

/** Strips surrounding quotes and weak prefix from an HTTP ETag for version comparison. */
internal fun normalizeEtag(etag: String?): String? {
    val trimmed = etag?.trim()?.takeIf { it.isNotEmpty() } ?: return null
    val noWeak = if (trimmed.startsWith("W/")) trimmed.removePrefix("W/").trim() else trimmed
    val unquoted = if (noWeak.length >= 2 && noWeak.first() == '"' && noWeak.last() == '"') {
        noWeak.substring(1, noWeak.length - 1)
    } else {
        noWeak
    }
    return VoiceAvatarWire.posterVersion(unquoted)
}

/** Decodes poster bytes off the main thread, downsampling past [MAX_POSTER_PIXELS] and sampling its edge color. */
internal fun decodeAvatarPosterBytes(bytes: ByteArray, version: String, etag: String?): VoiceAvatarPosterImage? {
    if (bytes.isEmpty()) return null
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
    val rawW = bounds.outWidth
    val rawH = bounds.outHeight
    if (rawW <= 0 || rawH <= 0) return null

    var sample = 1
    while (maxOf(rawW / sample, rawH / sample) > MAX_POSTER_PIXELS) {
        sample *= 2
    }
    val opts = BitmapFactory.Options().apply {
        inSampleSize = sample
        inPreferredConfig = Bitmap.Config.ARGB_8888
    }
    val bmp = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts) ?: return null
    if (bmp.width <= 0 || bmp.height <= 0) return null
    val backdrop = sampleEdgeBackdropArgb(bmp)
    return VoiceAvatarPosterImage(
        version = version,
        etag = etag,
        bitmap = bmp.asImageBitmap(),
        size = VoiceAvatarVideoSize(bmp.width, bmp.height),
        backdropArgb = backdrop,
    )
}

/**
 * Samples the mean opaque RGB color along the top row and both sides down to 3/4 height (scaled to 16×16),
 * matching iOS `VoiceAvatarPosterImage.edge` and Web `edgeColor`.
 */
internal fun sampleEdgeBackdropArgb(bitmap: Bitmap): Int? {
    val n = 16
    val scaled = try {
        Bitmap.createScaledBitmap(bitmap, n, n, true)
    } catch (_: Exception) {
        return null
    }
    var rSum = 0L
    var gSum = 0L
    var bSum = 0L
    var count = 0
    val sideLimit = n * 3 / 4
    for (y in 0 until n) {
        for (x in 0 until n) {
            val top = y == 0
            val side = (x == 0 || x == n - 1) && y < sideLimit
            if (!top && !side) continue
            val px = scaled.getPixel(x, y)
            val a = (px ushr 24) and 0xFF
            if (a < 200) continue
            rSum += (px ushr 16) and 0xFF
            gSum += (px ushr 8) and 0xFF
            bSum += px and 0xFF
            count++
        }
    }
    if (scaled !== bitmap) scaled.recycle()
    if (count < n) return null
    val r = (rSum / count).toInt().coerceIn(0, 255)
    val g = (gSum / count).toInt().coerceIn(0, 255)
    val b = (bSum / count).toInt().coerceIn(0, 255)
    return (0xFF shl 24) or (r shl 16) or (g shl 8) or b
}

private const val MAX_POSTER_PIXELS = 2400

/** In-memory cache of the most recent poster per extension/manager key across calls. */
internal object VoiceAvatarPosterCache {
    private val kept = ConcurrentHashMap<String, VoiceAvatarPosterImage>()

    fun get(key: String): VoiceAvatarPosterImage? = if (key.isEmpty()) null else kept[key]
    fun put(key: String, image: VoiceAvatarPosterImage) {
        if (key.isNotEmpty()) kept[key] = image
    }

    fun remove(key: String) {
        if (key.isNotEmpty()) kept.remove(key)
    }

    fun clear() = kept.clear()
}

/**
 * Fetches and caches the avatar poster for one voice call (`GET /api/v1/extensions/<id>/avatar/poster`),
 * sending `If-None-Match` when a previous ETag is cached and handling 304 / 404 (`avatar_poster_none`).
 */
internal class VoiceAvatarPosterLoader(
    private val scope: CoroutineScope,
    private val cacheKey: String,
    private val fetchPoster: suspend (version: String, ifNoneMatch: String?) -> AvatarPosterFetchResult,
    private val decodePoster: suspend (bytes: ByteArray, version: String, etag: String?) -> VoiceAvatarPosterImage? = { b, v, e ->
        withContext(Dispatchers.Default) { decodeAvatarPosterBytes(b, v, e) }
    },
    private val onState: (VoiceAvatarPosterState) -> Unit,
) {
    private val lock = Any()
    private var heard = false
    private var wanted: String? = null
    private var state: VoiceAvatarPosterState = VoiceAvatarPosterState.None
    private var job: Job? = null

    fun current(): VoiceAvatarPosterState = synchronized(lock) { state }

    /**
     * Tells the loader which poster [version] `ready.avatar` or an `avatar` frame named (null means none).
     * Null forgets any cached poster; a matching cached version renders immediately.
     */
    fun want(version: String?) {
        val nextJob: Job?
        val emitState: VoiceAvatarPosterState?
        synchronized(lock) {
            if (heard && wanted == version) return
            heard = true
            wanted = version
            job?.cancel()
            job = null
            if (version == null) {
                VoiceAvatarPosterCache.remove(cacheKey)
                state = VoiceAvatarPosterState.None
                emitState = state
                nextJob = null
            } else {
                val cached = VoiceAvatarPosterCache.get(cacheKey)
                if (cached != null && cached.version == version) {
                    state = VoiceAvatarPosterState.Ready(cached)
                    emitState = state
                    nextJob = null
                } else {
                    if (state.imageOrNull == null) state = VoiceAvatarPosterState.Loading
                    emitState = state
                    val ifNoneMatch = cached?.etag ?: cached?.version?.let { "\"$it\"" }
                    nextJob = launchFetch(version, ifNoneMatch, cached)
                    job = nextJob
                }
            }
        }
        emitState?.let(onState)
        if (nextJob == null) return
    }

    /** Ends the current call's poster requests while preserving the cached image for the next call. */
    fun end() {
        synchronized(lock) {
            job?.cancel()
            job = null
            wanted = null
            heard = false
            state = VoiceAvatarPosterState.None
        }
    }

    private fun launchFetch(version: String, ifNoneMatch: String?, cached: VoiceAvatarPosterImage?): Job =
        scope.launch {
            val result = try {
                fetchPoster(version, ifNoneMatch)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                AvatarPosterFetchResult.Failed
            }
            val nextState: VoiceAvatarPosterState? = when (result) {
                is AvatarPosterFetchResult.Ok -> {
                    val resolvedVersion = normalizeEtag(result.etag) ?: version
                    val decoded = try {
                        decodePoster(result.bytes, resolvedVersion, result.etag ?: "\"$resolvedVersion\"")
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (_: Exception) {
                        null
                    }
                    if (decoded != null) {
                        VoiceAvatarPosterCache.put(cacheKey, decoded)
                        VoiceAvatarPosterState.Ready(decoded)
                    } else {
                        VoiceAvatarPosterCache.remove(cacheKey)
                        VoiceAvatarPosterState.Failed
                    }
                }
                AvatarPosterFetchResult.NotModified -> {
                    if (cached != null) {
                        val refreshed = cached.copy(version = version)
                        VoiceAvatarPosterCache.put(cacheKey, refreshed)
                        VoiceAvatarPosterState.Ready(refreshed)
                    } else {
                        VoiceAvatarPosterState.Failed
                    }
                }
                AvatarPosterFetchResult.None -> {
                    VoiceAvatarPosterCache.remove(cacheKey)
                    VoiceAvatarPosterState.None
                }
                AvatarPosterFetchResult.Failed -> {
                    VoiceAvatarPosterCache.remove(cacheKey)
                    VoiceAvatarPosterState.Failed
                }
            }
            val shouldEmit = synchronized(lock) {
                if (wanted != version) return@synchronized false
                job = null
                if (nextState != null) {
                    state = nextState
                    true
                } else {
                    false
                }
            }
            if (shouldEmit && nextState != null) onState(nextState)
        }
}
