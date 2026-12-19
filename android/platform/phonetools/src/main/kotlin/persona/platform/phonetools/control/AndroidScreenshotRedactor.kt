package persona.platform.phonetools.control

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.util.Base64
import java.io.ByteArrayOutputStream

/**
 * Decodes the JPEG, fills each rectangle with an opaque block and encodes it again at the requested quality.
 * Holds no Android object of its own, so the executor can name it as a default even where Android classes are stubs.
 */
internal object AndroidScreenshotRedactor : ScreenshotRedactor {
    override fun cover(shot: ScreenshotPayload, rects: List<PixelRect>, quality: Int): ScreenshotPayload? = runCatching {
        val bytes = Base64.decode(shot.dataBase64, Base64.DEFAULT)
        val options = BitmapFactory.Options().apply { inMutable = true }
        val bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options) ?: return null
        try {
            if (bitmap.width != shot.width || bitmap.height != shot.height) return null
            val canvas = Canvas(bitmap)
            val paint = Paint().apply {
                color = Color.BLACK
                style = Paint.Style.FILL
                isAntiAlias = false
            }
            rects.forEach { r -> canvas.drawRect(r.left.toFloat(), r.top.toFloat(), r.right.toFloat(), r.bottom.toFloat(), paint) }
            val out = ByteArrayOutputStream()
            if (!bitmap.compress(Bitmap.CompressFormat.JPEG, quality, out)) return null
            val encoded = out.toByteArray()
            if (encoded.size > ScreenshotEncoder.MAX_BYTES) return null
            shot.copy(bytes = encoded.size, dataBase64 = Base64.encodeToString(encoded, Base64.NO_WRAP))
        } finally {
            bitmap.recycle()
        }
    }.getOrNull()
}
