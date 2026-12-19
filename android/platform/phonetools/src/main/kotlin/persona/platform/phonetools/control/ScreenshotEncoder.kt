package persona.platform.phonetools.control

import android.graphics.Bitmap
import android.util.Base64
import java.io.ByteArrayOutputStream
import kotlin.math.max
import kotlin.math.roundToInt

/**
 * Scales a screenshot so its longer edge fits the requested size and encodes it as JPEG under a hard 2 MiB cap,
 * retrying once smaller and at lower quality before giving up with `size_limit`.
 */
internal object ScreenshotEncoder {
    const val DEFAULT_MAX_EDGE = 1080
    const val MIN_MAX_EDGE = 360
    const val MAX_MAX_EDGE = 1440
    const val DEFAULT_QUALITY = 70
    const val MIN_QUALITY = 40
    const val MAX_QUALITY = 90
    const val MAX_BYTES = 2 * 1024 * 1024
    private const val FALLBACK_MAX_EDGE = 720
    private const val FALLBACK_QUALITY = 55

    fun encodeJpeg(
        source: Bitmap,
        requestedMaxEdge: Int = DEFAULT_MAX_EDGE,
        requestedQuality: Int = DEFAULT_QUALITY,
        maxBytes: Int = MAX_BYTES,
    ): ScreenshotCaptureResult {
        val origW = source.width
        val origH = source.height
        if (origW <= 0 || origH <= 0) {
            return ScreenshotCaptureResult(omittedReason = "empty_bitmap")
        }
        val clampedEdge = requestedMaxEdge.coerceIn(MIN_MAX_EDGE, MAX_MAX_EDGE)
        val clampedQuality = requestedQuality.coerceIn(MIN_QUALITY, MAX_QUALITY)

        val first = compressScaled(source, origW, origH, clampedEdge, clampedQuality)
        if (first != null && first.bytes <= maxBytes) {
            return ScreenshotCaptureResult(payload = first)
        }
        val retry = compressScaled(
            source,
            origW,
            origH,
            minOf(clampedEdge, FALLBACK_MAX_EDGE),
            minOf(clampedQuality, FALLBACK_QUALITY),
        )
        if (retry != null && retry.bytes <= maxBytes) {
            return ScreenshotCaptureResult(payload = retry)
        }
        return ScreenshotCaptureResult(payload = null, omittedReason = "size_limit")
    }

    private fun compressScaled(
        source: Bitmap,
        origW: Int,
        origH: Int,
        maxEdge: Int,
        quality: Int,
    ): ScreenshotPayload? {
        val longest = max(origW, origH)
        val (targetW, targetH) = if (longest > maxEdge) {
            val ratio = maxEdge.toDouble() / longest.toDouble()
            (origW * ratio).roundToInt().coerceAtLeast(1) to (origH * ratio).roundToInt().coerceAtLeast(1)
        } else {
            origW to origH
        }
        val working = if (targetW != origW || targetH != origH) {
            Bitmap.createScaledBitmap(source, targetW, targetH, true)
        } else {
            source
        }
        return try {
            val out = ByteArrayOutputStream()
            if (!working.compress(Bitmap.CompressFormat.JPEG, quality, out)) return null
            val bytes = out.toByteArray()
            ScreenshotPayload(
                mimeType = "image/jpeg",
                width = targetW,
                height = targetH,
                scaleX = origW.toDouble() / targetW.toDouble(),
                scaleY = origH.toDouble() / targetH.toDouble(),
                bytes = bytes.size,
                dataBase64 = Base64.encodeToString(bytes, Base64.NO_WRAP),
            )
        } finally {
            if (working !== source) {
                working.recycle()
            }
        }
    }
}
