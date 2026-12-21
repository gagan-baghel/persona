package persona.module.weeklyreview

import java.time.DayOfWeek
import java.time.Instant
import java.time.LocalDate
import java.time.LocalTime
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.TextStyle
import java.util.Locale

/**
 * Date, weekday, clock, and item metadata formatting for the weekly review module.
 * All titles, leads, and numbers come from the hub; the client formats only timestamps, weekdays, and units.
 */
internal object WeeklyReviewText {
    /** The window's dates, last day inclusive: `to` is exclusive on the wire. */
    fun windowDates(
        from: String,
        to: String,
        locale: Locale = Locale.getDefault(),
        zone: ZoneId = ZoneId.systemDefault(),
    ): Pair<String, String>? {
        val start = parseInstant(from) ?: return null
        val end = parseInstant(to)?.minusMillis(1) ?: return null
        val formatter = monthDayFormatter(locale).withZone(zone)
        return formatter.format(start) to formatter.format(end)
    }

    /** Quiet line under an item: detail, project, and formatted timestamp separated by a middle dot. */
    fun itemMeta(
        item: WeeklyReviewItem,
        locale: Locale = Locale.getDefault(),
        zone: ZoneId = ZoneId.systemDefault(),
    ): String {
        val time = item.at?.let { formatItemTime(it, locale, zone) }
        return listOfNotNull(
            item.detail?.trim()?.takeIf { it.isNotEmpty() },
            item.project?.trim()?.takeIf { it.isNotEmpty() },
            time?.takeIf { it.isNotEmpty() },
        ).joinToString(" · ")
    }

    /** Weekday 1 (Monday) .. 7 (Sunday) in full display form. */
    fun weekdayName(weekday: Int, locale: Locale = Locale.getDefault()): String {
        if (weekday !in 1..7) return weekday.toString()
        return DayOfWeek.of(weekday).getDisplayName(TextStyle.FULL, locale)
    }

    /** A local ISO date (`YYYY-MM-DD`) as its short weekday, independent of the device time zone. */
    fun shortWeekday(isoDate: String, locale: Locale = Locale.getDefault()): String = try {
        LocalDate.parse(isoDate).dayOfWeek.getDisplayName(TextStyle.SHORT, locale)
    } catch (_: Exception) {
        isoDate
    }

    fun hourLabel(hour: Int): String = String.format(Locale.US, "%02d:00", hour.coerceIn(0, 23))

    /** A meeting slot or booked time (RFC 3339) formatted with weekday, month/day, and 24-hour clock. */
    fun meetingTime(
        at: String,
        locale: Locale = Locale.getDefault(),
        zone: ZoneId = ZoneId.systemDefault(),
    ): String {
        val instant = parseInstant(at) ?: return at
        return meetingTimeFormatter(locale).withZone(zone).format(instant)
    }

    fun parseClock(clock: String): LocalTime {
        val parts = clock.split(':')
        val hour = parts.getOrNull(0)?.toIntOrNull()?.coerceIn(0, 23) ?: 17
        val minute = parts.getOrNull(1)?.toIntOrNull()?.coerceIn(0, 59) ?: 0
        return LocalTime.of(hour, minute)
    }

    fun formatClock(time: LocalTime): String = String.format(Locale.US, "%02d:%02d", time.hour, time.minute)

    /** Busiest hour index and total message count for a rhythm day's accessibility label. */
    fun rhythmSummary(day: WeeklyReviewDay): Pair<Int, Int?> {
        val total = day.hours.sum()
        if (total <= 0) return 0 to null
        var bestHour = 0
        var bestCount = -1
        for (h in 0 until minOf(day.hours.size, 24)) {
            if (day.hours[h] > bestCount) {
                bestCount = day.hours[h]
                bestHour = h
            }
        }
        return total to bestHour
    }

    private fun parseInstant(raw: String): Instant? = try {
        OffsetDateTime.parse(raw).toInstant()
    } catch (_: Exception) {
        try {
            Instant.parse(raw)
        } catch (_: Exception) {
            null
        }
    }

    private fun formatItemTime(raw: String, locale: Locale, zone: ZoneId): String? {
        val instant = parseInstant(raw) ?: return null
        return formatSkeleton(instant, persona.core.designsystem.LocalizedFormats.MONTH_DAY_TIME_24, "MMM d, HH:mm", locale, zone, force24 = true)
    }

    private fun monthDayFormatter(locale: Locale): DateTimeFormatter =
        skeletonFormatter(persona.core.designsystem.LocalizedFormats.MONTH_DAY, "MMM d", locale, force24 = false)

    private fun meetingTimeFormatter(locale: Locale): DateTimeFormatter =
        skeletonFormatter("EEEMMMdHHmm", "EEE, MMM d, HH:mm", locale, force24 = true)

    private fun formatSkeleton(
        instant: Instant,
        skeleton: String,
        fallbackPattern: String,
        locale: Locale,
        zone: ZoneId,
        force24: Boolean,
    ): String = skeletonFormatter(skeleton, fallbackPattern, locale, force24).withZone(zone).format(instant)

    private fun skeletonFormatter(
        skeleton: String,
        fallbackPattern: String,
        locale: Locale,
        force24: Boolean,
    ): DateTimeFormatter {
        val pattern = try {
            val best = android.text.format.DateFormat.getBestDateTimePattern(locale, skeleton)
            if (force24) best.replace(Regex("(?<!H)H(?!H)"), "HH") else best
        } catch (_: Throwable) {
            fallbackPattern
        }
        return DateTimeFormatter.ofPattern(pattern, locale)
    }
}
