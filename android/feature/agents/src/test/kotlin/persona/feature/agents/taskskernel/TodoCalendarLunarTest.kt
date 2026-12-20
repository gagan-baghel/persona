package persona.feature.agents.taskskernel

import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.LocalDate
import java.time.ZoneId
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/**
 * Pure lunar-calendar label semantics migrated verbatim from the legacy
 * TodoCalendarReworkTest (#34278, PR-1) when the unreachable calendar subtree
 * was removed. [TodoCalendarLunar] is backed by android.icu, so it runs under
 * Robolectric at API 35 like the neighboring taskskernel Robolectric tests.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class TodoCalendarLunarTest {
    private val shanghai = ZoneId.of("Asia/Shanghai")

    @Test
    fun lunarLabelsWorkInSimplifiedChineseOnlyAndShowMonthNameOnFirstDay() {
        val zhHans = Locale.forLanguageTag("zh-Hans-CN")
        // 2026-02-17 is Chinese New Year (丙午年正月初一)
        assertEquals("正月", TodoCalendarLunar.dayLabel(LocalDate.of(2026, 2, 17), zhHans, shanghai))
        assertEquals("初二", TodoCalendarLunar.dayLabel(LocalDate.of(2026, 2, 18), zhHans, shanghai))
        assertEquals("丙午年", TodoCalendarLunar.yearLabel(2026, zhHans, shanghai))
        assertEquals("丙午年正月初一", TodoCalendarLunar.fullDateLabel(LocalDate.of(2026, 2, 17), zhHans, shanghai))
        // Non-null for zh without country (Robolectric "zh")
        assertNotNull(TodoCalendarLunar.dayLabel(LocalDate.of(2026, 11, 5), Locale.forLanguageTag("zh"), shanghai))

        // Strictly hidden outside Simplified Chinese
        for (other in listOf(Locale.US, Locale.JAPAN, Locale.forLanguageTag("zh-TW"), Locale.forLanguageTag("zh-Hant"))) {
            assertNull("dayLabel must be null for $other", TodoCalendarLunar.dayLabel(LocalDate.of(2026, 2, 17), other, shanghai))
            assertNull("fullDateLabel must be null for $other", TodoCalendarLunar.fullDateLabel(LocalDate.of(2026, 2, 17), other, shanghai))
            assertNull("yearLabel must be null for $other", TodoCalendarLunar.yearLabel(2026, other, shanghai))
        }
        // Cache key includes zone so lookups in distinct time zones stay independent
        val la = ZoneId.of("America/Los_Angeles")
        assertNotNull(TodoCalendarLunar.dayLabel(LocalDate.of(2026, 2, 17), zhHans, la))
        assertEquals("正月", TodoCalendarLunar.dayLabel(LocalDate.of(2026, 2, 17), zhHans, shanghai))
    }
}
