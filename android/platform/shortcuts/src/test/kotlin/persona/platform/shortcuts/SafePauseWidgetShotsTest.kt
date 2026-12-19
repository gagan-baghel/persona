package persona.platform.shortcuts

import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Canvas
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.TextView
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.unit.dp
import androidx.glance.ExperimentalGlanceApi
import androidx.glance.GlanceId
import androidx.glance.appwidget.GlanceAppWidget
import androidx.glance.appwidget.SizeMode
import androidx.glance.appwidget.compose
import androidx.glance.appwidget.provideContent
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.AppStyle
import persona.platform.phonetools.control.SafePauseStatus
import java.io.File

/**
 * Renders [SafePauseWidgetContent] through real Glance `RemoteViews` across cell geometries (`1x1`, `2x1`, `4x1`,
 * `2x2`), Normal and Paused states, light and dark themes, and all supported languages (`en`, `zh`, `ja`).
 * PNGs are written when `-Dpersona.shots=<dir>` is provided (or to `build/safe-pause-shots/`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@OptIn(ExperimentalGlanceApi::class)
class SafePauseWidgetShotsTest {
    private val context: Context get() = ApplicationProvider.getApplicationContext()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/safe-pause-shots").also { it.mkdirs() }

    @Config(sdk = [35], qualifiers = "en-w400dp-h800dp-xhdpi")
    @Test fun english() = renderMatrix("en", expectedNormal = "Safe Pause", expectedPaused = "Safe Paused")

    @Config(sdk = [35], qualifiers = "zh-w400dp-h800dp-xhdpi")
    @Test fun simplifiedChinese() = renderMatrix("zh", expectedNormal = "安全暂停", expectedPaused = "已安全暂停")

    @Config(sdk = [35], qualifiers = "ja-w400dp-h800dp-xhdpi")
    @Test fun japanese() = renderMatrix("ja", expectedNormal = "安全一時停止", expectedPaused = "安全一時停止中")

    private fun renderMatrix(language: String, expectedNormal: String, expectedPaused: String) {
        val sizes = listOf(
            "1x1" to DpSize(76.dp, 84.dp),
            "2x1" to DpSize(180.dp, 76.dp),
            "4x1" to DpSize(320.dp, 76.dp),
            "2x2" to DpSize(180.dp, 180.dp),
        )
        val states = listOf(
            "normal" to SafePauseStatus(paused = false, phoneControlAccessibilityEnabled = true),
            "paused" to SafePauseStatus(paused = true, pauseRecorded = true, canWriteSecureSettings = true),
        )
        for ((sizeName, dpSize) in sizes) {
            for ((stateName, status) in states) {
                for (dark in listOf(false, true)) {
                    val view = render(status, dpSize, dark)
                    val texts = texts(view)
                    if (sizeName != "1x1") {
                        val expected = if (stateName == "normal") expectedNormal else expectedPaused
                        assertTrue("$language $sizeName $stateName expected '$expected' in $texts", expected in texts)
                    } else {
                        assertTrue("$language 1x1 $stateName should render short label in $texts", texts.isNotEmpty())
                    }
                    val bitmap = Bitmap.createBitmap(view.width, view.height, Bitmap.Config.ARGB_8888)
                    view.draw(Canvas(bitmap))
                    val themeName = if (dark) "dark" else "light"
                    File(out(), "safe-pause-widget-$language-$sizeName-$stateName-$themeName.png").outputStream()
                        .use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
                }
            }
        }
    }

    private fun render(status: SafePauseStatus, size: DpSize, dark: Boolean): View {
        val look = WidgetLook.of(AppStyle.Glass)
        val presentation = resolveSafePauseWidgetPresentation(status)
        val night = Configuration(context.resources.configuration).apply {
            uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
        }
        val themed = context.createConfigurationContext(night)
        val widget = object : GlanceAppWidget() {
            override val sizeMode: SizeMode = SizeMode.Exact
            override suspend fun provideGlance(context: Context, id: GlanceId) = provideContent {
                SafePauseWidgetContent(context, look, presentation)
            }
        }
        val views = runBlocking { widget.compose(themed, size = size) }
        val host = FrameLayout(themed)
        val view = views.apply(themed, host)
        val density = themed.resources.displayMetrics.density
        val w = (size.width.value * density).toInt()
        val h = (size.height.value * density).toInt()
        host.addView(view, FrameLayout.LayoutParams(w, h))
        host.measure(
            View.MeasureSpec.makeMeasureSpec(w, View.MeasureSpec.EXACTLY),
            View.MeasureSpec.makeMeasureSpec(h, View.MeasureSpec.EXACTLY),
        )
        host.layout(0, 0, w, h)
        return host
    }

    private fun texts(view: View): List<String> = buildList {
        if (view is TextView && !view.text.isNullOrBlank()) add(view.text.toString())
        if (view is ViewGroup) {
            for (i in 0 until view.childCount) addAll(texts(view.getChildAt(i)))
        }
    }
}
