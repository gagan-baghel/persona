package persona.android.quota

import android.app.Activity
import android.app.Application
import android.appwidget.AppWidgetManager
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.util.SizeF
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.ProgressBar
import android.widget.RemoteViews
import android.widget.TextView
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.android.R

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(application = Application::class, sdk = [35], qualifiers = "en-w400dp-h800dp-xhdpi")
class QuotaWidgetTest {
    private val context: Context get() = ApplicationProvider.getApplicationContext()
    private val now = Instant.parse("2026-01-10T10:00:00Z")
    private val demo = demoSnapshot(now).display(now.epochSecond, false, true)

    @Test fun removedWidgetsDoNotStartBackgroundWorkFromStaleBroadcasts() {
        val widget = QuotaWidget()
        assertTrue(QuotaWidget.ids(context).isEmpty())
        for (action in listOf(QuotaWidget.REFRESH, QuotaWidget.NEXT_PAGE, AppWidgetManager.ACTION_APPWIDGET_UPDATE,
            AppWidgetManager.ACTION_APPWIDGET_OPTIONS_CHANGED)) {
            widget.onReceive(context, Intent(action).putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, 7))
            assertFalse(shadowOf(widget).wentAsync())
        }
    }

    @Test fun packageChangeRebroadcastDoesNotScheduleAnotherRead() {
        val store = QuotaStore(context)
        assertTrue(store.claimRefresh(1000, false))
        assertFalse(QuotaStore(context).claimRefresh(1001, false))
        assertTrue(store.claimRefresh(1002, true))
        assertFalse(store.claimRefresh(1003, false))
        assertTrue(store.claimRefresh(2802, false))
        assertTrue(store.claimRefresh(900, false))
    }

    @Test fun storeRoundTripAndInvalidData() {
        val snapshot = demoSnapshot(now)
        QuotaStore(context).write(snapshot)
        assertEquals(snapshot, QuotaStore(context).read())
        val prefs = context.getSharedPreferences("quota-widget", Context.MODE_PRIVATE)
        listOf("{", prefs.getString("snapshot", null)!!.replace("\"left\":18", "\"left\":101")).forEach {
            prefs.edit().putString("snapshot", it).apply()
            assertEquals(QuotaSnapshot(), QuotaStore(context).read())
        }
    }

    @Test fun timeLeftRoundsUpWithoutInventingResets() {
        fun text(seconds: Long) = resetText(context, now.epochSecond + seconds, now)
        assertEquals("Resets in 1m", text(1))
        assertEquals("Resets in 1h 0m", text(3599))
        assertEquals("Resets in 2d 3h", text(51 * 3600))
        assertEquals("Reset time unknown", text(0))
        assertEquals(text(0), resetText(context, null, now))
    }

    private fun render(state: QuotaDisplay, count: Int, width: Int, height: Int, compact: Boolean = count == 1): View {
        return layout(quotaViews(context, state, count, now, compact, id = 7), width, height)
    }

    private fun layout(remote: RemoteViews, width: Int, height: Int): View {
        val view = remote.apply(context, FrameLayout(context))
        fun exact(dp: Int) = View.MeasureSpec.makeMeasureSpec(dp * 2, View.MeasureSpec.EXACTLY)
        view.measure(exact(width), exact(height))
        view.layout(0, 0, width * 2, height * 2)
        return view
    }

    private fun View.text(id: Int) = findViewById<TextView>(id).text.toString()

    @Test fun emptyFailedStaleAndRefreshingKeepTheCardReadable() {
        fun card(state: QuotaDisplay) = render(state, 1, 150, 150)
        fun message(state: QuotaDisplay, expected: Int) =
            assertEquals(context.getString(expected), card(state).text(R.id.quota_message))
        message(QuotaDisplay(), R.string.app_quota_pair)
        message(QuotaDisplay(paired = true), R.string.app_quota_empty)
        message(QuotaDisplay(paired = true, failed = true), R.string.app_quota_retry)
        for ((state, title) in listOf(demo to R.string.app_quota_demo_short,
            demo.copy(rows = demo.rows.take(1)) to R.string.app_quota_demo,
            demo.copy(loading = true) to R.string.app_quota_loading,
            demo.copy(stale = true) to R.string.app_quota_stale,
            demo.copy(failed = true) to R.string.app_quota_failed)) {
            val view = card(state)
            assertEquals(context.getString(title), view.text(R.id.quota_title))
            assertEquals("18%", view.text(R.id.quota_value))
            assertEquals(18, view.findViewById<ProgressBar>(R.id.quota_bar).progress)
        }
        val exhausted = card(demo.copy(rows = listOf(demo.rows.first().copy(left = 0))))
        assertEquals("0%", exhausted.text(R.id.quota_value))
        assertEquals(context.getColor(R.color.quota_critical), exhausted.findViewById<TextView>(R.id.quota_value).currentTextColor)
    }

    private fun verify(view: View) {
        if (view.visibility == View.GONE) return
        if (view is TextView && view.text.isNotEmpty()) {
            assertTrue(view.text.toString(), view.width > 0 && view.height > 0)
            assertEquals(view.text.toString(), 0, view.layout.getEllipsisCount(0))
            assertTrue(view.text.toString(), view.layout.height <= view.height + 1)
        }
        if (view is ViewGroup) repeat(view.childCount) { verify(view.getChildAt(it)) }
    }

    @Test fun compactAndWideLayoutsFitTallGridsInEveryLanguage() {
        for (language in listOf("zh", "en", "ja")) {
            RuntimeEnvironment.setQualifiers("$language-w400dp-h800dp-xhdpi")
            val compact = render(demo, 3, 166, 264, compact = true)
            val wide = render(demo, 4, 350, 264)
            verify(compact)
            verify(wide)
            assertEquals(3, compact.findViewById<ViewGroup>(R.id.quota_rows).childCount)
            assertEquals(4, wide.findViewById<ViewGroup>(R.id.quota_rows).childCount)
        }
    }

    // Let Android select from the actual responsive map, including rounding at fractional launcher sizes.
    private fun responsive(state: QuotaDisplay, width: Float, height: Float, page: Int = 0): View {
        val views = responsiveViews(context, state, 7, page, now)
        val selected = RemoteViews::class.java.getMethod("getRemoteViewsToApply", Context::class.java, SizeF::class.java)
            .invoke(views, context, SizeF(width, height)) as RemoteViews
        return layout(selected, width.toInt(), height.toInt())
    }

    private fun verifyRows(view: View, expected: List<QuotaRow>) {
        verify(view)
        val rows = view.findViewById<ViewGroup>(R.id.quota_rows)
        assertEquals(expected.size, rows.childCount)
        expected.forEachIndexed { index, item ->
            val row = rows.getChildAt(index)
            assertEquals("${item.provider} · ${item.label}", row.text(R.id.quota_label))
            assertEquals(item.left, row.findViewById<ProgressBar>(R.id.quota_bar).progress)
            assertTrue(row.top >= 0 && row.bottom <= rows.height)
            assertTrue(row.findViewById<View>(R.id.quota_meter).height > 0)
            if (index > 0) assertTrue(rows.getChildAt(index - 1).bottom <= row.top)
        }
    }

    @Test fun androidAndLegacyHostsChooseTheSameCapacity() {
        for ((w, h, count) in listOf(
            Triple(160, 144, 1), Triple(160, 145, 2), Triple(160, 189, 2), Triple(160, 190, 3),
            Triple(180, 195, 3), Triple(198, 220, 3), Triple(239, 230, 3), Triple(240, 145, 2),
            Triple(240, 150, 3), Triple(240, 220, 3), Triple(240, 230, 4), Triple(350, 264, 4),
        )) {
            assertEquals(count, quotaSize(w, h).capacity)
            val view = responsive(demo, w.toFloat(), h.toFloat())
            verifyRows(view, demo.rows.take(count))
            assertEquals(if (count < 4) View.VISIBLE else View.GONE, view.findViewById<View>(R.id.quota_next).visibility)
        }
        verifyRows(responsive(demo, 198.4f, 220.34286f), demo.rows.take(3))
    }

    @Test fun compactTwoAndThreeWindowsFitInEveryLanguage() {
        for (language in listOf("zh", "en", "ja")) {
            RuntimeEnvironment.setQualifiers("$language-w400dp-h800dp-xhdpi")
            for (count in 1..3) {
                val picked = demo.select(demo.rows.take(count).map { it.identity }.toSet())
                val view = responsive(picked, 198f, 220f)
                verifyRows(view, picked.rows)
                assertEquals(View.GONE, view.findViewById<View>(R.id.quota_next).visibility)
            }
            verifyRows(responsive(demo, 160f, 145f), demo.rows.take(2))
            verifyRows(responsive(demo, 160f, 190f), demo.rows.take(3))
            verifyRows(responsive(demo, 198f, 220f, page = 1), demo.rows.takeLast(1))
        }
    }

    @Test fun intentAndCursorBelongToTheTappedInstanceAndCapacity() {
        val store = QuotaStore(context)
        val next = QuotaWidget.pageIntent(context, 7, 3)
        val shorter = QuotaWidget.pageIntent(context, 7, 2)
        val other = QuotaWidget.pageIntent(context, 8, 3)
        assertNotEquals(next, other)
        assertNotEquals(next, shorter)
        assertEquals(PageTurn(7, 3), QuotaWidget.pageTurn(shadowOf(next).savedIntent))
        assertEquals(PageTurn(7, 2), QuotaWidget.pageTurn(shadowOf(shorter).savedIntent))
        assertEquals(PageTurn(8, 3), QuotaWidget.pageTurn(shadowOf(other).savedIntent))
        assertNull(QuotaWidget.pageTurn(Intent(QuotaWidget.NEXT_PAGE)))
        assertEquals(1, store.page(7, 4, 3))
        assertEquals(1, QuotaStore(context).page(7, 4))
        assertEquals(0, store.page(8, 4))
        assertEquals(1, store.page(8, 4, 2))
        assertEquals(0, store.page(7, 4, 3))
        assertEquals(1, store.page(8, 4))
        assertEquals(0, store.page(8, 3))
        assertEquals(0, store.page(8, 4))
        assertEquals(0, store.page(7, 0, 3))
    }

    @Test fun resizeClampMatchesVisiblePageAndConfigurationOrRemovalClearsCursor() {
        val store = QuotaStore(context)
        repeat(3) { store.page(7, 4, 1) }
        assertEquals(3, store.page(7, 4))
        val view = responsive(demo, 198f, 220f, store.page(7, 4))
        assertEquals("2/2 ›", view.text(R.id.quota_next))
        verifyRows(view, demo.rows.takeLast(1))
        assertEquals(0, store.page(7, 4, 3))
        assertEquals(1, store.page(7, 4, 2))
        store.saveSelection(7, setOf(demo.rows.first().identity))
        assertEquals(0, store.page(7, 4))
        assertEquals(1, store.page(7, 4, 3))
        QuotaWidget().onDeleted(context, intArrayOf(7))
        assertEquals(0, store.page(7, 4))
        assertTrue(context.getSharedPreferences("quota-widget", Context.MODE_PRIVATE).all.keys.none { it.endsWith(".7") })
    }

    @Test fun wideCardsAlsoPageAfterFiltering() {
        val extra = demo.rows.first().copy(provider = "Example", identity = "extra")
        val state = demo.copy(rows = demo.rows + extra)
        verifyRows(responsive(state, 350f, 264f), demo.rows)
        verifyRows(responsive(state, 350f, 264f, 1), listOf(extra))
        val selected = state.select(state.rows.drop(1).map { it.identity }.toSet())
        val view = responsive(selected, 350f, 264f, 1)
        assertEquals(View.GONE, view.findViewById<View>(R.id.quota_next).visibility)
        verifyRows(view, selected.rows)
    }

    @Test fun launcherViewsAtBothSizesInDayAndNight() {
        val dir = File("build/quota-shots").apply { mkdirs() }
        for (theme in listOf("notnight", "night")) {
            RuntimeEnvironment.setQualifiers("zh-w400dp-h800dp-$theme-xhdpi")
            val mode = if (theme == "night") "dark" else "light"
            fun shot(name: String, view: View, expected: List<QuotaRow>) {
                verifyRows(view, expected)
                val bitmap = Bitmap.createBitmap(view.width, view.height, Bitmap.Config.ARGB_8888)
                view.draw(Canvas(bitmap))
                File(dir, "robo-$name-$mode.png").outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
            }
            val three = demo.copy(rows = demo.rows.take(3))
            val plain = responsive(three, 198f, 220f)
            assertEquals(View.GONE, plain.findViewById<View>(R.id.quota_next).visibility)
            assertEquals(context.getColor(R.color.quota_low), plain.findViewById<TextView>(R.id.quota_value).currentTextColor)
            shot("198x220-3items", plain, three.rows)
            for (page in 0..1) {
                val view = responsive(demo, 198f, 220f, page)
                val next = view.findViewById<TextView>(R.id.quota_next)
                assertEquals("${page + 1}/2 ›", next.text.toString())
                assertEquals(context.getString(R.string.app_quota_next, page + 1, 2), next.contentDescription)
                shot("198x220-page${page + 1}", view, demo.rows.drop(page * 3).take(3))
            }
            shot("2x2", responsive(demo, 158f, 166f), demo.rows.take(2))
            shot("4x2", responsive(demo, 336f, 166f), three.rows)
        }
    }

    @Test fun unknownWidgetIsCancelledWithoutOpeningTheEditor() {
        for (id in listOf(AppWidgetManager.INVALID_APPWIDGET_ID, 42)) {
            val intent = Intent(context, QuotaConfigureActivity::class.java)
                .setAction(AppWidgetManager.ACTION_APPWIDGET_CONFIGURE).putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, id)
            val activity = Robolectric.buildActivity(QuotaConfigureActivity::class.java, intent).create().get()
            assertTrue(activity.isFinishing)
            assertEquals(Activity.RESULT_CANCELED, shadowOf(activity).resultCode)
        }
    }

    @Test fun deletionOnlyRemovesTheDeletedWidgetAndAutomaticNeedsNoPreference() {
        val store = QuotaStore(context)
        assertTrue(store.selection(1).isEmpty())
        val first = setOf(demo.rows.first().identity)
        val second = setOf(demo.rows.last().identity)
        store.saveSelection(1, first)
        store.saveSelection(2, second)
        assertEquals(first, QuotaStore(context).selection(1))
        QuotaWidget().onDeleted(context, intArrayOf(1))
        assertTrue(store.selection(1).isEmpty())
        assertEquals(second, store.selection(2))
        store.saveSelection(2, emptySet())
        assertTrue(context.getSharedPreferences("quota-widget", Context.MODE_PRIVATE).all.keys.none { it.startsWith("selection.") })
    }

    @Test fun twoInstancesRenderSeparateProvidersAcrossRefreshAndLoss() {
        val store = QuotaStore(context)
        fun select(id: Int, name: String) = store.saveSelection(id, demo.rows.filter { it.provider == name }.map { it.identity }.toSet())
        select(1, "Claude")
        select(2, "Codex")
        fun labels(state: QuotaDisplay, id: Int): List<String> {
            val view = render(state.select(QuotaStore(context).selection(id)), 4, 350, 264)
            val group = view.findViewById<ViewGroup>(R.id.quota_rows)
            return List(group.childCount) { group.getChildAt(it).text(R.id.quota_label) }
        }
        for (state in listOf(demo, demo.copy(loading = true), demoSnapshot(now.plusSeconds(60)).display(now.epochSecond + 60, false, true))) {
            assertEquals(listOf("Claude · 5h", "Claude · 7d"), labels(state, 1))
            assertEquals(listOf("Codex · 5h", "Codex · 7d"), labels(state, 2))
        }
        val missing = demo.copy(rows = demo.rows.filter { it.provider == "Codex" }).select(store.selection(1))
        val empty = render(missing, 1, 158, 166)
        assertEquals(context.getString(R.string.app_quota_unavailable), empty.text(R.id.quota_message))
        val partial = demo.copy(rows = demo.rows.drop(1)).select(store.selection(1))
        val card = render(partial, 1, 158, 166)
        assertEquals(context.getString(R.string.app_quota_partial), card.text(R.id.quota_title))
        assertEquals("Claude · 7d", card.text(R.id.quota_label))
    }
}
