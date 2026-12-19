package persona.spacepro.photo

import android.graphics.Bitmap
import android.graphics.ImageDecoder
import androidx.core.graphics.scale
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import persona.core.contracts.ImageLimits
import java.io.ByteArrayOutputStream
import java.io.File

/**
 * Turns a camera capture into the JPEG that goes to the computer: decoded off the main thread at the hub's
 * `max_side` (ImageDecoder applies the EXIF orientation), encoded down [PhotoSizingPolicy.ladder] until it fits
 * `image_bytes`. The capture is deleted once the staged copy is written.
 */
object PhotoStager {
    suspend fun stage(source: File, limits: ImageLimits): File = withContext(Dispatchers.IO) {
        val ladder = PhotoSizingPolicy.ladder(limits)
        val bitmap = ImageDecoder.decodeBitmap(ImageDecoder.createSource(source)) { decoder, info, _ ->
            decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            val (width, height) = PhotoSizingPolicy.targetSize(info.size.width, info.size.height, ladder.first().maxSide)
            decoder.setTargetSize(width, height)
        }
        val staged = File(source.parentFile, "upload-${source.nameWithoutExtension}.jpg")
        try {
            var bytes = ByteArray(0)
            for (step in ladder) {
                bytes = encode(bitmap, step)
                if (PhotoSizingPolicy.fits(bytes.size.toLong(), limits)) break
            }
            staged.writeBytes(bytes)
        } catch (error: Throwable) {
            if (!staged.delete() && staged.exists()) staged.deleteOnExit()
            throw error
        } finally {
            bitmap.recycle()
        }
        if (!source.delete() && source.exists()) source.deleteOnExit()
        staged
    }

    private fun encode(bitmap: Bitmap, step: PhotoSizingPolicy.Step): ByteArray {
        val (width, height) = PhotoSizingPolicy.targetSize(bitmap.width, bitmap.height, step.maxSide)
        val scaled = if (width == bitmap.width && height == bitmap.height) bitmap
            else bitmap.scale(width, height)
        try {
            val out = ByteArrayOutputStream()
            check(scaled.compress(Bitmap.CompressFormat.JPEG, step.quality, out)) { "JPEG encoding failed" }
            return out.toByteArray()
        } finally {
            if (scaled !== bitmap) scaled.recycle()
        }
    }
}
