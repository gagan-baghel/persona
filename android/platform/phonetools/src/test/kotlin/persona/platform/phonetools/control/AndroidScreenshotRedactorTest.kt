package persona.platform.phonetools.control

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.util.Base64
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.ByteArrayOutputStream
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/** The cover on real pixels (#29468): no trace of the code inside the covered area, the rest of the frame intact. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AndroidScreenshotRedactorTest {
    private val width = 540
    private val height = 1200

    /** A light screen with the code drawn large in dark text inside (50, 425, 450, 475), as the planner test places it. */
    private fun screenWithCode(): ScreenshotPayload {
        val bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bitmap)
        canvas.drawColor(Color.WHITE)
        val text = Paint().apply {
            color = Color.BLACK
            textSize = 44f
            isAntiAlias = true
        }
        canvas.drawText("640512", 60f, 468f, text)
        // Something else on screen that must survive.
        canvas.drawRect(40f, 700f, 500f, 760f, Paint().apply { color = Color.rgb(30, 120, 220) })
        val out = ByteArrayOutputStream()
        assertTrue(bitmap.compress(Bitmap.CompressFormat.JPEG, 90, out))
        val bytes = out.toByteArray()
        return ScreenshotPayload("image/jpeg", width, height, 2.0, 2.0, bytes.size, Base64.encodeToString(bytes, Base64.NO_WRAP))
    }

    private fun decode(shot: ScreenshotPayload): Bitmap {
        val bytes = Base64.decode(shot.dataBase64, Base64.DEFAULT)
        return BitmapFactory.decodeByteArray(bytes, 0, bytes.size)
    }

    private fun darkPixels(bitmap: Bitmap, r: PixelRect): Int {
        var dark = 0
        for (y in r.top until r.bottom) for (x in r.left until r.right) {
            val p = bitmap.getPixel(x, y)
            if (Color.red(p) < 128 && Color.green(p) < 128 && Color.blue(p) < 128) dark++
        }
        return dark
    }

    /** The largest per-channel difference in [r] from its first pixel. */
    private fun maxDeviation(bitmap: Bitmap, r: PixelRect): Int {
        val ref = bitmap.getPixel(r.left, r.top)
        var worst = 0
        for (y in r.top until r.bottom) for (x in r.left until r.right) {
            val p = bitmap.getPixel(x, y)
            worst = maxOf(
                worst,
                kotlin.math.abs(Color.red(p) - Color.red(ref)),
                kotlin.math.abs(Color.green(p) - Color.green(ref)),
                kotlin.math.abs(Color.blue(p) - Color.blue(ref)),
            )
        }
        return worst
    }

    @Test
    fun theCoveredAreaHoldsNoPixelOfTheCode() {
        val original = screenWithCode()
        val cover = PixelRect(32, 416, 464, 480)
        val before = decode(original)
        assertTrue("the code is drawn there to begin with", darkPixels(before, PixelRect(50, 425, 450, 475)) > 500)
        assertTrue("and it is not uniform", maxDeviation(before, cover) > 100)

        val covered = AndroidScreenshotRedactor.cover(original, listOf(cover), quality = 70)
        assertNotNull(covered)
        covered!!
        assertEquals(width, covered.width)
        assertEquals(height, covered.height)
        assertEquals(2.0, covered.scaleX, 0.0)
        val after = decode(covered)
        // One flat colour across the whole cover: no glyph edge, no anti-aliasing, nothing to read back.
        assertTrue("the cover is uniform (deviation ${maxDeviation(after, cover)})", maxDeviation(after, cover) <= 8)
        val p = after.getPixel(cover.left + 5, cover.top + 5)
        assertTrue(Color.red(p) < 16 && Color.green(p) < 16 && Color.blue(p) < 16)

        // The rest of the frame is still there: the blue bar and white background outside the cover.
        val bar = after.getPixel(270, 730)
        assertTrue(Color.blue(bar) > 180 && Color.red(bar) < 80)
        val outside = after.getPixel(270, 300)
        assertTrue(Color.red(outside) > 240 && Color.green(outside) > 240 && Color.blue(outside) > 240)
    }

    @Test
    fun anImageThatDoesNotDecodeIsNotReturned() {
        val broken = ScreenshotPayload("image/jpeg", width, height, 2.0, 2.0, 4, Base64.encodeToString(byteArrayOf(1, 2, 3, 4), Base64.NO_WRAP))
        assertNull(AndroidScreenshotRedactor.cover(broken, listOf(PixelRect(0, 0, 16, 16)), quality = 70))
        val wrongSize = screenWithCode().copy(width = 100)
        assertNull("sizes that do not match the frame are refused", AndroidScreenshotRedactor.cover(wrongSize, listOf(PixelRect(0, 0, 16, 16)), 70))
    }
}
