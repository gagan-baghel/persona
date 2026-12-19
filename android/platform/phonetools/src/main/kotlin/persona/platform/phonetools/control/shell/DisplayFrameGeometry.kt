package persona.platform.phonetools.control.shell

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Rect
import androidx.core.graphics.createBitmap

internal data class DisplayFrameGeometry(
    val bufferWidth: Int,
    val bufferHeight: Int,
    val rotation: Int,
) {
    private val sideways: Boolean get() = rotation == 1 || rotation == 3
    val width: Int get() = if (sideways) bufferHeight else bufferWidth
    val height: Int get() = if (sideways) bufferWidth else bufferHeight

    fun scaledSize(maxWidth: Int): Pair<Int, Int> {
        val safeW = width.coerceAtLeast(1)
        val safeH = height.coerceAtLeast(1)
        val w = minOf(maxWidth.coerceAtLeast(1), safeW)
        val h = maxOf(1, (safeH.toLong() * w / safeW).toInt())
        return w to h
    }
}

internal fun uprightDisplayFrame(
    buffer: Bitmap,
    geometry: DisplayFrameGeometry,
    maxWidth: Int = geometry.width,
    paint: Paint = Paint(Paint.FILTER_BITMAP_FLAG),
): Bitmap {
    val (width, height) = geometry.scaledSize(maxWidth)
    val result = createBitmap(width, height)
    Canvas(result).apply {
        scale(
            width.toFloat() / geometry.width.coerceAtLeast(1),
            height.toFloat() / geometry.height.coerceAtLeast(1),
        )
        when (geometry.rotation) {
            1 -> {
                translate(0f, geometry.bufferWidth.toFloat())
                rotate(-90f)
            }
            2 -> {
                translate(geometry.bufferWidth.toFloat(), geometry.bufferHeight.toFloat())
                rotate(180f)
            }
            3 -> {
                translate(geometry.bufferHeight.toFloat(), 0f)
                rotate(90f)
            }
        }
        val content = Rect(0, 0, geometry.bufferWidth, geometry.bufferHeight)
        drawBitmap(buffer, content, content, paint)
    }
    return result
}
