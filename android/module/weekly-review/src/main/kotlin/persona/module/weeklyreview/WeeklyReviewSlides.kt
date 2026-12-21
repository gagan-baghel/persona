package persona.module.weeklyreview

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.JCard
import persona.core.designsystem.JDivider
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.time.ZoneId
import java.util.Locale

/**
 * Renders one slide of a weekly review (`docs/design/DESIGN_SYSTEM.md` "Presenting a weekly review").
 * Unknown page kinds fall through cleanly to items + measures so newer hubs still display readable content.
 */
@Composable
internal fun WeeklyReviewSlide(
    page: WeeklyReviewPage,
    modifier: Modifier = Modifier,
    locale: Locale = Locale.getDefault(),
    zone: ZoneId = ZoneId.systemDefault(),
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(
        modifier = modifier
            .fillMaxWidth()
            .testTag("weekly-review-page-${page.rawKind}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xl),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(
                text = page.title,
                style = type.largeTitle,
                color = palette.ink,
                modifier = Modifier.semantics { heading() },
            )
            page.lead?.takeIf { it.isNotBlank() }?.let { lead ->
                Text(
                    text = lead,
                    style = type.title,
                    color = palette.ink2,
                )
            }
        }
        when (page.kind) {
            WeeklyReviewPageKind.Summary -> WeeklyReviewNumbers(page.measures)
            WeeklyReviewPageKind.Effort -> WeeklyReviewBars(page.measures)
            WeeklyReviewPageKind.Rhythm -> WeeklyReviewRhythm(page.days, locale)
            else -> {
                WeeklyReviewItems(page.items, page.more, locale, zone)
                if (page.measures.isNotEmpty()) {
                    WeeklyReviewBars(page.measures)
                }
            }
        }
    }
}

/**
 * Summary counters in rows of two; when there is a lone last card, it spans the full row so no row leaves a hole.
 */
@Composable
private fun WeeklyReviewNumbers(measures: List<WeeklyReviewMeasure>) {
    if (measures.isEmpty()) return
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val rows = measures.chunked(2)
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        rows.forEach { row ->
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .height(IntrinsicSize.Min),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                row.forEach { measure ->
                    JCard(
                        modifier = Modifier
                            .weight(1f)
                            .fillMaxHeight()
                            .semantics(mergeDescendants = true) {},
                        padding = Tokens.Space.l,
                    ) {
                        Text(
                            text = measure.value.toString(),
                            style = type.number,
                            color = palette.ink,
                            maxLines = 1,
                        )
                        Spacer(Modifier.height(Tokens.Space.xs))
                        Text(
                            text = measure.label,
                            style = type.callout,
                            color = palette.ink2,
                        )
                    }
                }
            }
        }
    }
}

/**
 * Itemized list card (highlights, done, stuck, next, sources, or unknown page kinds) with optional "+N more" footer.
 */
@Composable
private fun WeeklyReviewItems(
    items: List<WeeklyReviewItem>,
    more: Int,
    locale: Locale,
    zone: ZoneId,
) {
    if (items.isEmpty() && more <= 0) return
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    JCard(padding = Tokens.Space.flush) {
        items.forEachIndexed { index, item ->
            if (index > 0) JDivider(inset = Tokens.Space.l)
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.m),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                Text(
                    text = item.text,
                    style = type.bodyStrong,
                    color = palette.ink,
                )
                val meta = WeeklyReviewText.itemMeta(item, locale, zone)
                if (meta.isNotEmpty()) {
                    Text(
                        text = meta,
                        style = type.caption,
                        color = palette.ink3,
                    )
                }
            }
        }
        if (more > 0) {
            if (items.isNotEmpty()) JDivider(inset = Tokens.Space.l)
            Text(
                text = pluralStringResource(R.plurals.weekly_review_more, more, more),
                style = type.caption,
                color = palette.ink3,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.m),
            )
        }
    }
}

/** Proportional effort bars ordered largest first as returned by the hub. */
@Composable
private fun WeeklyReviewBars(measures: List<WeeklyReviewMeasure>) {
    if (measures.isEmpty()) return
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val top = measures.maxOf { it.value }.coerceAtLeast(1)
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.l)) {
        measures.forEach { measure ->
            val unitLabel = measureUnitText(measure)
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .semantics(mergeDescendants = true) {},
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = measure.label,
                        style = type.bodyStrong,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    Spacer(Modifier.width(Tokens.Space.s))
                    Text(
                        text = unitLabel,
                        style = type.micro,
                        color = palette.ink2,
                        maxLines = 1,
                    )
                }
                val fraction = (measure.value.toFloat() / top.toFloat()).coerceIn(0f, 1f)
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(Tokens.Space.m)
                        .clip(CircleShape)
                        .background(palette.sunken),
                ) {
                    if (fraction > 0f) {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth(fraction)
                                .fillMaxHeight()
                                .clip(CircleShape)
                                .background(palette.accent),
                        )
                    }
                }
            }
        }
    }
}

/** Day-by-hour activity heatmap matching Web and iOS rhythm slides. */
@Composable
private fun WeeklyReviewRhythm(days: List<WeeklyReviewDay>, locale: Locale) {
    if (days.isEmpty()) return
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val top = days.flatMap { it.hours }.maxOrNull()?.coerceAtLeast(1) ?: 1
    val sectionLabel = stringResource(R.string.weekly_review_rhythm_label)
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .semantics { contentDescription = sectionLabel },
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        days.forEach { day ->
            val dayLabel = WeeklyReviewText.shortWeekday(day.date, locale)
            val (total, busiestHour) = WeeklyReviewText.rhythmSummary(day)
            val a11yLine = if (busiestHour == null) {
                stringResource(R.string.weekly_review_rhythm_day_empty, dayLabel)
            } else {
                stringResource(
                    R.string.weekly_review_rhythm_day_busy,
                    dayLabel,
                    total,
                    WeeklyReviewText.hourLabel(busiestHour),
                )
            }
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .semantics(mergeDescendants = true) { contentDescription = a11yLine },
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = dayLabel,
                    style = type.micro,
                    color = palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.width(Tokens.Size.slimBar),
                )
                Canvas(
                    modifier = Modifier
                        .weight(1f)
                        .height(Tokens.Size.iconXS),
                ) {
                    val gap = Tokens.Space.xxs.toPx()
                    val radius = Tokens.Space.xxs.toPx()
                    val cellWidth = ((size.width - gap * 23f) / 24f).coerceAtLeast(1f)
                    for (hour in 0 until 24) {
                        val count = day.hours.getOrElse(hour) { 0 }
                        val left = hour * (cellWidth + gap)
                        val color = if (count > 0) {
                            palette.accent.copy(alpha = 0.25f + 0.75f * (count.toFloat() / top.toFloat()))
                        } else {
                            palette.sunken
                        }
                        drawRoundRect(
                            color = color,
                            topLeft = Offset(left, 0f),
                            size = Size(cellWidth, size.height),
                            cornerRadius = CornerRadius(radius, radius),
                        )
                    }
                }
            }
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Spacer(Modifier.width(Tokens.Size.slimBar))
            Row(modifier = Modifier.weight(1f)) {
                listOf(0, 6, 12, 18).forEach { hour ->
                    Text(
                        text = WeeklyReviewText.hourLabel(hour),
                        style = type.micro,
                        color = palette.ink3,
                        maxLines = 1,
                        modifier = Modifier.weight(1f),
                    )
                }
            }
        }
    }
}

@Composable
private fun measureUnitText(measure: WeeklyReviewMeasure): String = when (measure.unit) {
    WeeklyReviewUnit.Todos -> pluralStringResource(R.plurals.weekly_review_unit_todos, measure.value, measure.value)
    WeeklyReviewUnit.Messages -> pluralStringResource(R.plurals.weekly_review_unit_messages, measure.value, measure.value)
    WeeklyReviewUnit.Unknown -> measure.value.toString()
}
