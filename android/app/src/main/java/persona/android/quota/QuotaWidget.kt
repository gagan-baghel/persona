package persona.android.quota

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.text.format.DateFormat
import android.util.SizeF
import android.view.View
import android.widget.RemoteViews
import java.time.Instant
import java.util.Date
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import persona.android.MainActivity
import persona.android.PersonaApp
import persona.android.R

class QuotaWidget : AppWidgetProvider() {
    override fun onDeleted(context: Context, appWidgetIds: IntArray) {
        val store = QuotaStore(context)
        appWidgetIds.filter { it > 0 }.forEach { store.saveSelection(it, emptySet()) }
    }

    override fun onReceive(context: Context, intent: Intent) {
        when (intent.action) {
            NEXT_PAGE, REFRESH, AppWidgetManager.ACTION_APPWIDGET_UPDATE,
            AppWidgetManager.ACTION_APPWIDGET_OPTIONS_CHANGED -> {
                // A queued tap or update can outlive the last copy on the launcher.
                if (ids(context).isEmpty()) return
                val app = context.applicationContext as PersonaApp
                val pending = goAsync()
                app.scope.launch(Dispatchers.IO) {
                    try {
                        if (intent.action == NEXT_PAGE) {
                            pageTurn(intent)?.let { app.quota.nextPage(it) }
                        } else app.quota.request(manual = intent.action == REFRESH,
                            resize = intent.action == AppWidgetManager.ACTION_APPWIDGET_OPTIONS_CHANGED)
                    } finally { pending.finish() }
                }
            }
            else -> super.onReceive(context, intent)
        }
    }

    companion object {
        internal const val REFRESH = "persona.android.quota.REFRESH"
        internal const val NEXT_PAGE = "persona.android.quota.NEXT_PAGE"
        private const val CAPACITY = "capacity"

        internal fun pageTurn(intent: Intent): PageTurn? {
            val id = intent.getIntExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, AppWidgetManager.INVALID_APPWIDGET_ID)
            val capacity = intent.getIntExtra(CAPACITY, 0)
            return if (intent.action == NEXT_PAGE && id > 0 && capacity in 1..4) PageTurn(id, capacity) else null
        }

        internal fun pageIntent(context: Context, id: Int, capacity: Int): PendingIntent {
            // Extras alone do not distinguish PendingIntents. Each size must send its own visible page size.
            val intent = Intent(context, QuotaWidget::class.java).setAction(NEXT_PAGE)
                .setIdentifier(capacity.toString())
                .putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, id)
                .putExtra(CAPACITY, capacity)
            return PendingIntent.getBroadcast(context, id, intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        }

        internal fun ids(context: Context): IntArray =
            AppWidgetManager.getInstance(context).getAppWidgetIds(ComponentName(context, QuotaWidget::class.java))

        internal fun draw(context: Context, state: QuotaDisplay, now: Instant, turn: PageTurn? = null) {
            val manager = AppWidgetManager.getInstance(context)
            val store = QuotaStore(context)
            for (id in ids(context)) {
                if (turn != null && turn.id != id) continue
                val selected = state.select(store.selection(id))
                val page = store.page(id, selected.rows.size, turn?.capacity)
                val remote = if (Build.VERSION.SDK_INT >= 31) {
                    responsiveViews(context, selected, id, page, now)
                } else {
                    val options: Bundle = manager.getAppWidgetOptions(id)
                    val width = options.getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_WIDTH)
                    val height = options.getInt(AppWidgetManager.OPTION_APPWIDGET_MAX_HEIGHT)
                    val size = quotaSize(width, height)
                    quotaViews(context, selected, size.capacity, now, size.compact, id, page)
                }
                manager.updateAppWidget(id, remote)
            }
        }
    }
}

internal data class PageTurn(val id: Int, val capacity: Int)

internal data class QuotaSize(val width: Int, val height: Int, val capacity: Int) {
    val compact get() = width < 240
}

// In increasing height within each width class, so the legacy host uses the same breakpoints.
private val sizes = listOf(
    QuotaSize(100, 100, 1), QuotaSize(100, 145, 2), QuotaSize(100, 190, 3),
    QuotaSize(240, 100, 2), QuotaSize(240, 150, 3), QuotaSize(240, 230, 4),
)

internal fun quotaSize(width: Int, height: Int): QuotaSize =
    sizes.lastOrNull { width >= it.width && height >= it.height } ?: sizes.first()

@androidx.annotation.RequiresApi(31)
internal fun responsiveViews(context: Context, state: QuotaDisplay, id: Int, page: Int, now: Instant): RemoteViews =
    RemoteViews(sizes.associate { size ->
        SizeF(size.width.toFloat(), size.height.toFloat()) to quotaViews(context, state, size.capacity, now, size.compact, id, page)
    })

internal fun resetText(context: Context, reset: Long?, now: Instant, brief: Boolean = false): String {
    if (reset == null || reset <= now.epochSecond) return context.getString(R.string.app_quota_unknown)
    val minutes = (reset - now.epochSecond + 59) / 60
    val short = when {
        minutes < 60 -> context.getString(R.string.app_quota_minutes, minutes)
        minutes < 1440 -> context.getString(R.string.app_quota_hours, minutes / 60, minutes % 60)
        else -> context.getString(R.string.app_quota_days, minutes / 1440, minutes / 60 % 24)
    }
    return if (brief) short else context.getString(R.string.app_quota_reset, short)
}

internal fun quotaViews(context: Context, state: QuotaDisplay, count: Int, now: Instant, compact: Boolean = count == 1,
                        id: Int = AppWidgetManager.INVALID_APPWIDGET_ID, page: Int = 0): RemoteViews {
    val pages = quotaPages(state.rows.size, count)
    val index = page.coerceIn(0, pages - 1)
    val rows = state.rows.drop(index * count).take(count)
    val dense = compact && (rows.size == 3 || (rows.size == 2 && count == 2))
    val pkg = context.packageName
    val open = Intent.makeMainActivity(ComponentName(context, MainActivity::class.java))
    val refresh = Intent(context, QuotaWidget::class.java).setAction(QuotaWidget.REFRESH)
    val flags = PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
    val title = when {
        state.loading -> R.string.app_quota_loading
        state.failed -> R.string.app_quota_failed
        state.missing && state.rows.isNotEmpty() -> R.string.app_quota_partial
        state.stale -> R.string.app_quota_stale
        state.demo && compact && pages > 1 -> R.string.app_quota_demo_short
        state.demo -> R.string.app_quota_demo
        compact && pages > 1 -> R.string.app_quota_short
        else -> R.string.app_quota_title
    }
    return RemoteViews(pkg, R.layout.quota_widget).apply {
        setOnClickPendingIntent(R.id.quota_card, PendingIntent.getActivity(context, 0, open, flags))
        setOnClickPendingIntent(R.id.quota_refresh, PendingIntent.getBroadcast(context, 0, refresh, flags))
        setTextViewText(R.id.quota_title, context.getString(title))
        setViewVisibility(R.id.quota_next, if (pages > 1) View.VISIBLE else View.GONE)
        if (pages > 1) {
            setTextViewText(R.id.quota_next, context.getString(R.string.app_quota_page, index + 1, pages))
            setContentDescription(R.id.quota_next, context.getString(R.string.app_quota_next, index + 1, pages))
            setOnClickPendingIntent(R.id.quota_next, QuotaWidget.pageIntent(context, id, count))
        }
        val stamp = state.updated?.takeIf { !compact }?.let {
            val time = DateFormat.getTimeFormat(context).format(Date(it * 1000))
            if (pages > 1) time else context.getString(R.string.app_quota_updated, time)
        }
        setTextViewText(R.id.quota_stamp, stamp.orEmpty())
        removeAllViews(R.id.quota_rows)
        if (state.rows.isEmpty()) {
            val message = when {
                state.loading -> R.string.app_quota_loading
                state.failed -> R.string.app_quota_retry
                !state.paired && !state.demo -> R.string.app_quota_pair
                state.missing -> R.string.app_quota_unavailable
                else -> R.string.app_quota_empty
            }
            addView(R.id.quota_rows, RemoteViews(pkg, R.layout.quota_empty).apply {
                setTextViewText(R.id.quota_message, context.getString(message))
            })
        }
        rows.forEach { row ->
            val (color, bar) = when (row.level) {
                Level.Normal -> R.color.quota_normal to R.layout.quota_bar_normal
                Level.Low -> R.color.quota_low to R.layout.quota_bar_low
                Level.Critical -> R.color.quota_critical to R.layout.quota_bar_critical
                Level.Unknown -> R.color.quota_secondary to R.layout.quota_bar_normal
            }
            val layout = when {
                dense -> R.layout.quota_dense
                compact -> R.layout.quota_compact
                else -> R.layout.quota_row
            }
            addView(R.id.quota_rows, RemoteViews(pkg, layout).apply {
                val name = row.provider.ifBlank { context.getString(R.string.app_quota_name) }
                setTextViewText(R.id.quota_label, listOf(name, row.label).filter(String::isNotBlank).joinToString(" · "))
                setTextViewText(R.id.quota_value, row.left?.let { context.getString(R.string.app_quota_percent, it) } ?: "—")
                if (Build.VERSION.SDK_INT >= 31) setColor(R.id.quota_value, "setTextColor", color)
                else setTextColor(R.id.quota_value, context.getColor(color))
                setTextViewText(R.id.quota_reset, resetText(context, row.reset, now, brief = dense))
                removeAllViews(R.id.quota_meter)
                addView(R.id.quota_meter, RemoteViews(pkg, bar).apply {
                    setProgressBar(R.id.quota_bar, 100, row.left ?: 0, false)
                })
            })
        }
    }
}
