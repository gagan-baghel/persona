package persona.platform.phonetools

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.res.Resources
import android.icu.text.ListFormatter
import android.icu.text.MeasureFormat
import android.icu.util.Measure
import android.icu.util.MeasureUnit
import android.provider.AlarmClock
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.api.PhoneToolResult
import persona.core.designsystem.LocalizedFormats
import java.time.DayOfWeek
import java.time.Instant
import java.time.LocalDate
import java.time.LocalTime
import java.time.ZoneId
import java.time.ZonedDateTime
import java.time.format.TextStyle
import java.time.temporal.ChronoUnit
import java.util.Calendar
import java.util.Locale

/**
 * phone_alarm_create, phone_timer_start and phone_alarm_cancel (iOS AlarmsTool, #2278) on Android (#4050): after
 * Persona's card, the phone's clock app sets the alarm or timer through AlarmClock's intents and rings it. Android lets
 * apps hand alarms and timers over but not read them back, so Persona cannot list them, confirm one was saved, or pause,
 * resume or cancel a running timer; the results say what was handed over and what Android cannot do.
 */
internal object AlarmsTool {
    fun alarmConfirmation(args: JsonObject): PhoneConfirmationText {
        val alarm = ClockAlarm.plan(AlarmRequest.parse(args))
        return { res -> alarm.summary(res) }
    }

    fun timerConfirmation(args: JsonObject): PhoneConfirmationText {
        val timer = TimerRequest.parse(args)
        return { res -> timer.summary(res) }
    }

    fun cancelConfirmation(args: JsonObject): PhoneConfirmationText {
        val alarm = AlarmId.parse(args)
        return { res -> alarm.summary(res) }
    }

    /** ACTION_SET_ALARM without the clock app's own screen: Persona's card was the confirmation. */
    fun create(context: Context, args: JsonObject, now: Instant = Instant.now(), zone: ZoneId = ZoneId.systemDefault()): PhoneToolResult {
        val alarm = try {
            ClockAlarm.plan(AlarmRequest.parse(args, now, zone), now, zone)
        } catch (failure: PhoneToolFailure) {
            return PhoneToolText.failure(failure, PhoneSource.Alarms)
        }
        val intent = Intent(AlarmClock.ACTION_SET_ALARM)
            .putExtra(AlarmClock.EXTRA_HOUR, alarm.time.hour)
            .putExtra(AlarmClock.EXTRA_MINUTES, alarm.time.minute)
            .putExtra(AlarmClock.EXTRA_SKIP_UI, true)
        if (alarm.weekdays.isNotEmpty()) {
            intent.putIntegerArrayListExtra(AlarmClock.EXTRA_DAYS, ArrayList(alarm.weekdays.map(::calendarDay)))
        }
        alarm.label?.let { intent.putExtra(AlarmClock.EXTRA_MESSAGE, it) }
        handOver(context, intent, NOTHING_SET)?.let { return it }
        return PhoneToolResult.text(buildJsonObject {
            put("id", alarm.id.text)
            put("handed_to_android", true)
            alarm.label?.let { put("label", it) }
            put("schedule", buildJsonObject {
                if (alarm.rings != null) {
                    put("at", iso(alarm.rings.toInstant(), zone))
                } else {
                    put("time", alarm.id.clock)
                    if (alarm.weekdays.isNotEmpty()) put("repeat", buildJsonArray { alarm.weekdays.forEach { add(JsonPrimitive(it)) } })
                }
            })
            put("note", "Android's clock app has the alarm and rings it. Android lets apps set an alarm but not read the " +
                "clock's alarms, so Persona cannot list it or confirm it was saved. phone_alarm_cancel with this id " +
                "turns off its next ring.")
        }.toString())
    }

    /** ACTION_SET_TIMER: the clock app starts it at once. */
    fun startTimer(context: Context, args: JsonObject, now: Instant = Instant.now(), zone: ZoneId = ZoneId.systemDefault()): PhoneToolResult {
        val timer = try {
            TimerRequest.parse(args)
        } catch (failure: PhoneToolFailure) {
            return PhoneToolText.failure(failure, PhoneSource.Alarms)
        }
        val intent = Intent(AlarmClock.ACTION_SET_TIMER)
            .putExtra(AlarmClock.EXTRA_LENGTH, timer.seconds)
            .putExtra(AlarmClock.EXTRA_SKIP_UI, true)
        timer.label?.let { intent.putExtra(AlarmClock.EXTRA_MESSAGE, it) }
        handOver(context, intent, NOTHING_SET)?.let { return it }
        return PhoneToolResult.text(buildJsonObject {
            put("handed_to_android", true)
            timer.label?.let { put("label", it) }
            put("seconds", timer.seconds)
            put("ends_at", iso(now.plusSeconds(timer.seconds.toLong()), zone))
            // iOS returns an id to pause, resume and cancel the timer with; Android's clock app keeps that to itself.
            put("cancellable", false)
            put("note", "Android's clock app runs the timer and rings when it ends. Android lets apps start a timer but " +
                "not pause, resume or cancel it, so there is no id: the user stops it in the clock app.")
        }.toString())
    }

    /**
     * ACTION_DISMISS_ALARM, searched by the alarm's time: Android has no id of the clock's own to name it by. A one-time
     * alarm is then off; a repeating one skips only its next ring (AlarmClock's documented meaning of dismiss).
     */
    fun cancel(context: Context, args: JsonObject): PhoneToolResult {
        val alarm = try {
            AlarmId.parse(args)
        } catch (failure: PhoneToolFailure) {
            return PhoneToolText.failure(failure, PhoneSource.Alarms)
        }
        val intent = Intent(AlarmClock.ACTION_DISMISS_ALARM)
            .putExtra(AlarmClock.EXTRA_ALARM_SEARCH_MODE, AlarmClock.ALARM_SEARCH_MODE_TIME)
            .putExtra(AlarmClock.EXTRA_HOUR, alarm.time.hour)
            .putExtra(AlarmClock.EXTRA_MINUTES, alarm.time.minute)
            // The hour is already 0–23; without AM / PM the clock app would ask the user which one is meant.
            .putExtra(AlarmClock.EXTRA_IS_PM, alarm.time.hour >= 12)
        handOver(context, intent, NOTHING_TURNED_OFF)?.let { return it }
        return PhoneToolResult.text(buildJsonObject {
            put("id", alarm.text)
            put("handed_to_android", true)
            put("time", alarm.clock)
            // iOS deletes the alarm; Android's clock app turns off its next ring, which ends a one-time alarm only.
            put("deletes_alarm", false)
            put("note", "Android's clock app turns off the next ring of its ${alarm.clock} alarm: a one-time alarm is " +
                "then off, a repeating alarm still rings on its later days. If several alarms are set for " +
                "${alarm.clock}, the clock app asks the user which one; some clock apps only turn off an alarm that " +
                "rings within 24 hours. Persona cannot read the clock's alarms to confirm.")
        }.toString())
    }

    /** Starts [intent] in the clock app; a definite failure (nothing happened) when there is none or it cannot start. */
    private fun handOver(context: Context, intent: Intent, nothing: String): PhoneToolResult? {
        intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        if (intent.resolveActivity(context.packageManager) == null) return clockFailure(nothing)
        return try {
            context.startActivity(intent)
            null
        } catch (_: ActivityNotFoundException) {
            clockFailure(nothing)
        } catch (_: SecurityException) {
            clockFailure(nothing)
        }
    }

    private const val NOTHING_SET = "nothing was set"
    private const val NOTHING_TURNED_OFF = "nothing was turned off"

    private fun clockFailure(nothing: String) = PhoneToolText.unavailable(
        "安卓上没有能接收闹钟和计时器的时钟 App / Android has no clock app that takes alarms and timers from other " +  // i18n-ignore: tool result for the model
            "apps. Install or enable one and try again; $nothing.",
    )

    /** java.util.Calendar's day numbers, which AlarmClock.EXTRA_DAYS takes, for iOS's mon…sun. */
    fun calendarDay(day: String): Int = when (day) {
        "mon" -> Calendar.MONDAY
        "tue" -> Calendar.TUESDAY
        "wed" -> Calendar.WEDNESDAY
        "thu" -> Calendar.THURSDAY
        "fri" -> Calendar.FRIDAY
        "sat" -> Calendar.SATURDAY
        "sun" -> Calendar.SUNDAY
        else -> error("not a weekday: $day")
    }
}

/** When the alarm rings, read from the arguments as iOS's AlarmsTool.AlarmRequest reads them, before anything is set. */
internal data class AlarmRequest(val whenever: When, val label: String?) {
    sealed interface When {
        /** One exact moment, as the model wrote it ([raw]) for the error that says Android cannot set it. */
        data class At(val instant: Instant, val raw: String) : When
        /** A time of day: the next one, or on these weekdays (mon…sun, in week order) every week. */
        data class Time(val hour: Int, val minute: Int, val weekdays: List<String>) : When
    }

    companion object {
        val WEEKDAYS = listOf("mon", "tue", "wed", "thu", "fri", "sat", "sun")

        fun parse(args: JsonObject, now: Instant = Instant.now(), zone: ZoneId = ZoneId.systemDefault()): AlarmRequest {
            val raw = args.printed("time") ?: invalid("time is required")
            val days = mutableListOf<String>()
            (args["repeat"] as? JsonArray)?.forEach { item ->
                val day = (item.printed() ?: "").lowercase(Locale.ROOT).take(3)
                if (day !in WEEKDAYS) invalid("repeat takes mon, tue, wed, thu, fri, sat or sun")
                if (day !in days) days += day
            }
            val label = args.printed("label")
            // Swift's split(separator:) leaves out empty pieces.
            val clock = raw.split(':').filter { it.isNotEmpty() }
            val hour = clock.getOrNull(0)?.toIntOrNull()
            val minute = clock.getOrNull(1)?.toIntOrNull()
            if (clock.size == 2 && hour != null && minute != null && raw.length <= 5) {
                if (hour !in 0..23 || minute !in 0..59) invalid("time \"$raw\" is not a time of day (00:00–23:59)")
                return AlarmRequest(When.Time(hour, minute, WEEKDAYS.filter(days::contains)), label)
            }
            if (days.isNotEmpty()) invalid("repeat goes with a time of day (HH:mm), not a date")
            val date = parseTime(raw, zone)
            if (date == null || !date.isAfter(now)) invalid("time \"$raw\" is in the past")
            return AlarmRequest(When.At(date, raw), label)
        }
    }
}

/**
 * What the clock app is asked for: a time of day and the days it repeats. The clock app sets an alarm by time of day
 * only, so one exact moment can be set only when it is the next time the clock reaches it ([rings]); a later one is
 * refused before anything is shown or set.
 */
internal data class ClockAlarm(val time: LocalTime, val weekdays: List<String>, val label: String?, val rings: ZonedDateTime?) {
    val id: AlarmId get() = AlarmId(time)

    fun summary(res: Resources, zone: ZoneId = ZoneId.systemDefault(), today: LocalDate = LocalDate.now(zone)): String {
        val locale = res.configuration.locales[0]
        val lines = mutableListOf<String>()
        if (rings != null) {
            val day = LocalizedFormats.formatter(
                if (rings.year == today.year) LocalizedFormats.MONTH_DAY else LocalizedFormats.DATE, locale, zone).format(rings)
            lines += res.getString(R.string.phonetools_alarm_set_for, "$day ${clockText(time, locale)}")
        } else {
            lines += res.getString(R.string.phonetools_alarm_set_at, clockText(time, locale))
            if (weekdays.isNotEmpty()) lines += res.getString(R.string.phonetools_alarm_repeats, weekdayList(weekdays, locale))
        }
        label?.let { lines += res.getString(R.string.phonetools_alarm_label, it) }
        return lines.joinToString("\n")
    }

    companion object {
        fun plan(request: AlarmRequest, now: Instant = Instant.now(), zone: ZoneId = ZoneId.systemDefault()): ClockAlarm =
            when (val whenever = request.whenever) {
                is AlarmRequest.When.Time ->
                    ClockAlarm(LocalTime.of(whenever.hour, whenever.minute), whenever.weekdays, request.label, null)
                is AlarmRequest.When.At -> {
                    val moment = whenever.instant.atZone(zone).truncatedTo(ChronoUnit.MINUTES)
                    val next = nextRing(moment.toLocalTime(), now, zone)
                    if (next.toInstant() != moment.toInstant()) unavailable(
                        "安卓的时钟 App 只按几点几分设闹钟，什么也没设 / Android's clock app sets an alarm by time of day " +  // i18n-ignore: tool result for the model
                            "only, so one exact moment can be set only when it is the next time the clock shows it " +
                            "(within 24 hours). \"${whenever.raw}\" is not: the clock would ring at " +
                            "${iso(next.toInstant(), zone)} instead. Nothing was set: set it on that day, or pass HH:mm " +
                            "with the repeat days.",
                    )
                    ClockAlarm(moment.toLocalTime(), emptyList(), request.label, next)
                }
            }

        /** When the clock app rings an alarm set now for [time]: today if that is still ahead, else tomorrow. */
        fun nextRing(time: LocalTime, now: Instant, zone: ZoneId): ZonedDateTime {
            val today = now.atZone(zone).toLocalDate()
            val ring = ZonedDateTime.of(today, time, zone)
            return if (ring.toInstant().isAfter(now)) ring else ZonedDateTime.of(today.plusDays(1), time, zone)
        }
    }
}

/** A countdown's length, 1 second to 24 hours (iOS AlarmsTool.timerSeconds; AlarmClock.EXTRA_LENGTH has the same range). */
internal data class TimerRequest(val seconds: Int, val label: String?) {
    fun summary(res: Resources): String {
        val locale = res.configuration.locales[0]
        return listOfNotNull(
            res.getString(R.string.phonetools_timer_start, duration(seconds, locale)),
            label?.let { res.getString(R.string.phonetools_alarm_label, it) },
        ).joinToString("\n")
    }

    companion object {
        fun parse(args: JsonObject): TimerRequest {
            // iOS JSONValue.int: a number, or a string that reads as one, toward zero.
            val value = (args["seconds"] as? JsonPrimitive)?.takeUnless { it is JsonNull }?.content?.toDoubleOrNull()
                ?.takeIf { it.isFinite() }?.toLong()
            if (value == null || value !in 1..86_400) invalid("seconds must be 1–86400")
            return TimerRequest(value.toInt(), args.printed("label"))
        }

        /** iOS Duration.formatted(.units(allowed: [.hours, .minutes, .seconds], width: .wide)): "1 hour, 30 minutes". */
        fun duration(seconds: Int, locale: Locale): String {
            val parts = listOf(seconds / 3600 to MeasureUnit.HOUR, seconds % 3600 / 60 to MeasureUnit.MINUTE,
                seconds % 60 to MeasureUnit.SECOND).filter { it.first > 0 }.map { Measure(it.first, it.second) }
            return MeasureFormat.getInstance(locale, MeasureFormat.FormatWidth.WIDE).formatMeasures(*parts.toTypedArray())
        }
    }
}

/**
 * An alarm Android's phone_alarm_create handed over, named by its time of day (`android-alarm-07:30`): the clock app
 * gives apps no id of its own, and dismisses an alarm found by its time.
 */
internal data class AlarmId(val time: LocalTime) {
    val clock: String get() = "%02d:%02d".format(Locale.ROOT, time.hour, time.minute)
    val text: String get() = PREFIX + clock

    fun summary(res: Resources): String = listOf(
        res.getString(R.string.phonetools_alarm_turn_off, clockText(time, res.configuration.locales[0])),
        res.getString(R.string.phonetools_alarm_turn_off_detail),
    ).joinToString("\n")

    companion object {
        private const val PREFIX = "android-alarm-"
        private val pattern = Regex("""android-alarm-(\d{2}):(\d{2})""")

        fun parse(args: JsonObject): AlarmId {
            val raw = args.printed("id") ?: invalid("id is required")
            val match = pattern.matchEntire(raw)
            val hour = match?.groupValues?.get(1)?.toInt()
            val minute = match?.groupValues?.get(2)?.toInt()
            if (hour == null || minute == null || hour !in 0..23 || minute !in 0..59) invalid(
                "\"$raw\" is not an alarm this Android phone set: pass the id phone_alarm_create returned here, such " +
                    "as android-alarm-07:30. Android cannot list the clock app's alarms or cancel a timer, so nothing " +
                    "was turned off",
            )
            return AlarmId(LocalTime.of(hour, minute))
        }
    }
}

/** A time of day in the language's own clock style (7:30 AM · 07:30). */
private fun clockText(time: LocalTime, locale: Locale): String =
    LocalizedFormats.formatter(LocalizedFormats.TIME, locale).withZone(null).format(time)

/** Short weekday names in the language, as a list (Mon, Wed, and Fri · 周一、周三和周五). */
private fun weekdayList(days: List<String>, locale: Locale): String =
    ListFormatter.getInstance(locale).format(days.map { day ->
        DayOfWeek.of(AlarmRequest.WEEKDAYS.indexOf(day) + 1).getDisplayName(TextStyle.SHORT, locale)
    })

/** iOS ToolArgs.string: a string (or a number or boolean as it prints), trimmed; null when missing or blank. */
private fun JsonObject.printed(key: String): String? = get(key)?.printed()?.trim()?.takeIf { it.isNotEmpty() }

private fun JsonElement.printed(): String? = (this as? JsonPrimitive)?.takeUnless { it is JsonNull }?.content
