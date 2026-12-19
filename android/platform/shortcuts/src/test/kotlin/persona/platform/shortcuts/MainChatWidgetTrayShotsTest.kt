package persona.platform.shortcuts

import android.appwidget.AppWidgetManager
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
import persona.core.contracts.JsonCodec
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.AssistantSnapshot
import persona.core.designsystem.AppStyle
import persona.core.designsystem.ColorSchemeChoice
import java.io.File
import java.time.Instant
import java.util.Locale

/**
 * The main chat widget with and without something waiting (#23995), drawn from the real Glance layout through
 * RemoteViews, in each language, light and dark. The waiting case is a task held for the owner's go-live approval, which
 * no card stands for: before #23995 the widget showed nothing waiting for it. PNGs go to `build/i18n-shots/` (or
 * `-Dpersona.shots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@OptIn(ExperimentalGlanceApi::class)
class MainChatWidgetTrayShotsTest {
    private val context: Context get() = ApplicationProvider.getApplicationContext()
    private val at = "2026-11-10T08:00:00Z"
    private val mainKey = SessionKey("hub", "main-chat")

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/i18n-shots").also { it.mkdirs() }

    @Config(sdk = [35], qualifiers = "en-w400dp-h800dp-xhdpi")
    @Test fun english() = shots("en", "Waiting on you: Ship the photo importer", "Ship the photo importer", "All set for today.")

    @Config(sdk = [35], qualifiers = "zh-w400dp-h800dp-xhdpi")
    @Test fun simplifiedChinese() = shots("zh", "待你确认：上线照片导入", "上线照片导入", "今天的事都处理好了。")

    @Config(sdk = [35], qualifiers = "ja-w400dp-h800dp-xhdpi")
    @Test fun japanese() = shots("ja", "対応待ち：写真インポートを公開", "写真インポートを公開", "今日はすべて完了しました。")

    private fun shots(language: String, banner: String, title: String, summary: String) {
        val goLive = JsonCodec.decodeFromString(Todo.serializer(), """
            {"id":"live","title":"$title","origin":"main-chat","created_at":"$at","updated_at":"$at",
             "agents":[{"machine_id":"box","session_id":"worker","linked_at":"$at"}],
             "delivery":{"state":"merged","gate":"Approve the go-live","unblock":"user"}}
        """.trimIndent())
        val main = Session("hub", "main-chat", assistant = true, status = "idle", lastText = summary, updatedAt = at)
        fun snapshot(tray: MainChatTray) = MainChatWidgetState.build(
            paired = true,
            assistant = AssistantSnapshot(mainSession = mainKey, conversations = listOf(main)),
            sessions = listOf(main),
            interactions = emptyList(),
            resources = context.resources,
            tray = tray,
            now = Instant.parse("2026-11-10T09:30:00Z").toEpochMilli(),
            manager = AssistantManagerChoice.Choice(),
        )
        val waiting = snapshot(MainChatTray(todos = listOf(goLive)))
        val clear = snapshot(MainChatTray())
        for ((name, state) in listOf("waiting" to waiting, "clear" to clear)) for (dark in listOf(false, true)) {
            val view = render(state, dark)
            val texts = texts(view)
            if (name == "waiting") assertTrue("$language banner in $texts", banner in texts)
            else assertTrue("$language no banner in $texts", texts.none { it.startsWith(banner.substringBefore(title)) })
            val bitmap = Bitmap.createBitmap(view.width, view.height, Bitmap.Config.ARGB_8888)
            view.draw(Canvas(bitmap))
            File(out(), "main-chat-widget-$language-$name-${if (dark) "dark" else "light"}.png").outputStream()
                .use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }

    /** The widget at the launcher's default 4×2 cell, as RemoteViews inflate it. */
    private fun render(snapshot: MainChatWidgetSnapshot, dark: Boolean): View {
        val look = MainChatWidgetLook.of(AppStyle.Glass, scheme = if (dark) ColorSchemeChoice.Dark else ColorSchemeChoice.Light)
        val night = Configuration(context.resources.configuration).apply {
            uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
        }
        val themed = context.createConfigurationContext(night)
        val widget = object : GlanceAppWidget() {
            override val sizeMode: SizeMode = SizeMode.Exact
            override suspend fun provideGlance(context: Context, id: GlanceId) = provideContent {
                MainChatWidget().Content(context, look, snapshot, AppWidgetManager.INVALID_APPWIDGET_ID)
            }
        }
        val size = DpSize(320.dp, 180.dp)
        val views = runBlocking { widget.compose(themed, size = size) }
        val host = FrameLayout(themed)
        val view = views.apply(themed, host)
        val density = themed.resources.displayMetrics.density
        val w = (size.width.value * density).toInt()
        val h = (size.height.value * density).toInt()
        host.addView(view, FrameLayout.LayoutParams(w, h))
        host.measure(View.MeasureSpec.makeMeasureSpec(w, View.MeasureSpec.EXACTLY), View.MeasureSpec.makeMeasureSpec(h, View.MeasureSpec.EXACTLY))
        host.layout(0, 0, w, h)
        return host
    }

    private fun texts(view: View): List<String> = when (view) {
        is TextView -> listOf(view.text.toString())
        is ViewGroup -> (0 until view.childCount).flatMap { texts(view.getChildAt(it)) }
        else -> emptyList()
    }
}
