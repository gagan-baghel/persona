package persona.feature.agents.taskskernel

import android.icu.util.Calendar
import android.icu.util.ChineseCalendar
import persona.core.domain.tasks.isSimplifiedChineseLocale
import java.time.LocalDate
import java.time.ZoneId
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

/**
 * Simplified Chinese lunar calendar labels (#19237, iOS `TodoCalendarLunar.swift`), backed by Android's built-in
 * `android.icu.util.ChineseCalendar` with zero third-party dependencies.
 *
 * Shown only when the active locale is Simplified Chinese (`zh`, `zh-CN`, `zh-Hans`, `zh-SG`).
 * Lunar day 1 displays the month name (e.g., 正月 / 冬月 / 腊月, or 闰X月 for leap months); other days display 初二..三十.
 */
internal object TodoCalendarLunar {
    private val STEMS = arrayOf("甲", "乙", "丙", "丁", "戊", "己", "庚", "辛", "壬", "癸") // i18n-ignore: Chinese calendar name
    private val BRANCHES = arrayOf("子", "丑", "寅", "卯", "辰", "巳", "午", "未", "申", "酉", "戌", "亥") // i18n-ignore: Chinese calendar name
    private val MONTHS = arrayOf("正月", "二月", "三月", "四月", "五月", "六月", "七月", "八月", "九月", "十月", "冬月", "腊月") // i18n-ignore: Chinese calendar name
    private val DAYS = arrayOf(
        "初一", "初二", "初三", "初四", "初五", "初六", "初七", "初八", "初九", "初十", // i18n-ignore: Chinese calendar name
        "十一", "十二", "十三", "十四", "十五", "十六", "十七", "十八", "十九", "二十", // i18n-ignore: Chinese calendar name
        "廿一", "廿二", "廿三", "廿四", "廿五", "廿六", "廿七", "廿八", "廿九", "三十", // i18n-ignore: Chinese calendar name
    )
    private const val LEAP_PREFIX = "闰" // i18n-ignore: Chinese calendar name
    private const val YEAR_SUFFIX = "年" // i18n-ignore: Chinese calendar name
    private const val CACHE_LIMIT = 1024

    private data class LunarParts(
        val cyclicYear: Int,
        val monthIndex: Int,
        val isLeapMonth: Boolean,
        val dayOfMonth: Int,
    ) {
        val yearName: String
            get() {
                val idx = ((cyclicYear - 1) % 60 + 60) % 60
                return STEMS[idx % 10] + BRANCHES[idx % 12] + YEAR_SUFFIX
            }

        val monthName: String
            get() {
                val base = MONTHS[monthIndex.coerceIn(0, MONTHS.lastIndex)]
                return if (isLeapMonth) LEAP_PREFIX + base else base
            }

        val dayName: String
            get() = DAYS[(dayOfMonth - 1).coerceIn(0, DAYS.lastIndex)]

        val cellLabel: String
            get() = if (dayOfMonth == 1) monthName else dayName

        val fullDate: String
            get() = yearName + monthName + dayName
    }

    private data class CacheKey(val epochDay: Long, val zoneId: String)

    private val cache = ConcurrentHashMap<CacheKey, LunarParts>()

    private fun partsOf(date: LocalDate, zone: ZoneId): LunarParts {
        val key = CacheKey(date.toEpochDay(), zone.id)
        cache[key]?.let { return it }
        val cal = ChineseCalendar()
        cal.timeZone = android.icu.util.TimeZone.getTimeZone(zone.id)
        cal.timeInMillis = date.atTime(12, 0).atZone(zone).toInstant().toEpochMilli()
        val parts = LunarParts(
            cyclicYear = cal.get(Calendar.YEAR),
            monthIndex = cal.get(Calendar.MONTH).coerceIn(0, 11),
            isLeapMonth = cal.get(ChineseCalendar.IS_LEAP_MONTH) == 1,
            dayOfMonth = cal.get(Calendar.DAY_OF_MONTH).coerceIn(1, 30),
        )
        if (cache.size >= CACHE_LIMIT) cache.clear()
        cache[key] = parts
        return parts
    }

    /** Short lunar label under a Gregorian day figure (month name on day 1, else 初二..三十), or null outside zh-Hans. */
    fun dayLabel(date: LocalDate, locale: Locale, zone: ZoneId = ZoneId.systemDefault()): String? {
        if (!isSimplifiedChineseLocale(locale)) return null
        return partsOf(date, zone).cellLabel
    }

    /** Full lunar date line for the day view heading (e.g., 丙午年九月廿七), or null outside zh-Hans. */
    fun fullDateLabel(date: LocalDate, locale: Locale, zone: ZoneId = ZoneId.systemDefault()): String? {
        if (!isSimplifiedChineseLocale(locale)) return null
        return partsOf(date, zone).fullDate
    }

    /** Cyclic lunar year name for the year view heading (e.g., 丙午年), or null outside zh-Hans. */
    fun yearLabel(year: Int, locale: Locale, zone: ZoneId = ZoneId.systemDefault()): String? {
        if (!isSimplifiedChineseLocale(locale)) return null
        // March 1 always falls after Lunar New Year, naming the lunar year that begins in this Gregorian year.
        return partsOf(LocalDate.of(year, 3, 1), zone).yearName
    }
}
