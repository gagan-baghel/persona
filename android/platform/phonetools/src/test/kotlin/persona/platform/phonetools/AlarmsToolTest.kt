package persona.platform.phonetools

import android.app.Application
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.content.pm.ResolveInfo
import android.content.res.Configuration
import android.os.Bundle
import android.provider.AlarmClock
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.api.PhoneToolCall
import persona.core.contracts.api.PhoneToolResult
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.util.Calendar
import java.util.Locale

/**
 * phone_alarm_create, phone_timer_start and phone_alarm_cancel on Android (#4050): after Persona's card the clock app
 * gets an AlarmClock intent. Arguments are read as iOS reads them; what Android cannot do (read alarms back, set a far
 * moment, cancel a timer, delete a repeating alarm) is refused or said in the result, never guessed.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class AlarmsToolTest {
    private val context: Context get() = ApplicationProvider.getApplicationContext()
    private val application: Application get() = ApplicationProvider.getApplicationContext()
    private val shanghai = ZoneId.of("Asia/Shanghai")
    /** 22:00 in Shanghai on 2026-12-15. */
    private val evening = Instant.parse("2026-12-15T14:00:00Z")

    private fun text(result: PhoneToolResult) = result.content.single().jsonObject.getValue("text").jsonPrimitive.content
    /** The resources in [language]; these tests run in Simplified Chinese unless they say otherwise (build-logic/robolectric). */
    private fun res(language: String) = context.createConfigurationContext(Configuration(context.resources.configuration).apply {
        setLocale(Locale.forLanguageTag(language))
    }).resources
    private fun body(result: PhoneToolResult): JsonObject = Json.parseToJsonElement(text(result)).jsonObject

    private fun installClock(vararg actions: String = arrayOf(AlarmClock.ACTION_SET_ALARM, AlarmClock.ACTION_SET_TIMER, AlarmClock.ACTION_DISMISS_ALARM)) {
        val clock = ResolveInfo().apply { activityInfo = ActivityInfo().apply { packageName = "com.example.clock"; name = "Clock" } }
        for (action in actions) shadowOf(context.packageManager).addResolveInfoForIntent(Intent(action), clock)
    }

    private fun registry(
        context: Context = this.context,
        foreground: () -> Boolean = { true },
        sources: () -> Set<PhoneSource> = { setOf(PhoneSource.Alarms) },
        cards: MutableList<String> = mutableListOf(),
    ) = PhoneToolRegistry(sources, { true }, foreground, { _, _ -> true },
        { render -> cards += render(res("en")); PhoneConfirmation.Allowed },
        AndroidPhoneTools(context, foreground)::execute)

    private fun started(): Intent = requireNotNull(shadowOf(application).nextStartedActivity) { "no intent was started" }

    private fun assertNothingStarted() = assertNull("no clock intent may be started", shadowOf(application).nextStartedActivity)

    private fun alarm(time: Any, vararg repeat: String, label: String? = null) = buildJsonObject {
        when (time) {
            is Number -> put("time", time)
            else -> put("time", time.toString())
        }
        if (repeat.isNotEmpty()) put("repeat", JsonArray(repeat.map(::JsonPrimitive)))
        label?.let { put("label", it) }
    }

    @Test fun anAlarmAtATimeOfDayGoesToTheClockAppAfterTheCard() = runBlocking {
        installClock()
        val cards = mutableListOf<String>()
        val result = registry(cards = cards).call(PhoneToolCall("alarm", "phone_alarm_create",
            alarm(" 7:30 ", "Fri", "monday", "mon", label = " Gym ")))

        assertFalse(text(result), result.isError)
        assertEquals(1, cards.size)
        val card = cards.single().lines()
        assertTrue(card.toString(), card[0].startsWith("Set an alarm at ") && card[0].contains("7:30"))
        assertTrue(card.toString(), card[1].startsWith("Repeats: ") && card[1].contains("Mon") && card[1].contains("Fri"))
        assertEquals("Label: Gym", card[2])

        val intent = started()
        assertEquals(AlarmClock.ACTION_SET_ALARM, intent.action)
        assertEquals(7, intent.getIntExtra(AlarmClock.EXTRA_HOUR, -1))
        assertEquals(30, intent.getIntExtra(AlarmClock.EXTRA_MINUTES, -1))
        // iOS keeps the days in week order and drops repeats; Calendar's numbers are what the clock app reads.
        assertEquals(listOf(Calendar.MONDAY, Calendar.FRIDAY), intent.getIntegerArrayListExtra(AlarmClock.EXTRA_DAYS))
        assertEquals("Gym", intent.getStringExtra(AlarmClock.EXTRA_MESSAGE))
        assertTrue("Persona's card was the confirmation", intent.getBooleanExtra(AlarmClock.EXTRA_SKIP_UI, false))
        assertTrue("an application-context handoff needs NEW_TASK", intent.flags and Intent.FLAG_ACTIVITY_NEW_TASK != 0)
        assertNothingStarted()

        val body = body(result)
        assertEquals("android-alarm-07:30", body.getValue("id").jsonPrimitive.content)
        assertTrue(body.getValue("handed_to_android").jsonPrimitive.boolean)
        assertEquals("Gym", body.getValue("label").jsonPrimitive.content)
        val schedule = body.getValue("schedule").jsonObject
        assertEquals("07:30", schedule.getValue("time").jsonPrimitive.content)
        assertEquals(listOf("mon", "fri"), schedule.getValue("repeat").jsonArray.map { it.jsonPrimitive.content })
        val note = body.getValue("note").jsonPrimitive.content
        assertTrue(note, note.contains("cannot list it or confirm it was saved"))
        assertFalse("Android cannot see the clock's alarms, so it claims no state", body.containsKey("state"))
    }

    @Test fun aOnceAlarmWithoutALabelLeavesThemOut() = runBlocking {
        installClock()
        val result = registry().call(PhoneToolCall("once", "phone_alarm_create", alarm("23:05")))
        assertFalse(text(result), result.isError)
        val intent = started()
        assertEquals(23, intent.getIntExtra(AlarmClock.EXTRA_HOUR, -1))
        assertEquals(5, intent.getIntExtra(AlarmClock.EXTRA_MINUTES, -1))
        assertFalse(intent.hasExtra(AlarmClock.EXTRA_DAYS))
        assertFalse(intent.hasExtra(AlarmClock.EXTRA_MESSAGE))
        val body = body(result)
        assertFalse(body.containsKey("label"))
        assertEquals(buildJsonObject { put("time", "23:05") }, body.getValue("schedule"))
    }

    @Test fun oneExactMomentIsSetOnlyWhenItIsTheNextTimeTheClockShowsIt() {
        installClock()
        // Tomorrow 07:30 is the next 07:30 the clock reaches: set, rings then. The offset may differ from the phone's.
        for (raw in listOf("2026-12-16T07:30:00+08:00", "2026-12-15T23:30:00Z", "2026-12-16 07:30")) {
            val result = AlarmsTool.create(context, alarm(raw), evening, shanghai)
            assertFalse(text(result), result.isError)
            val intent = started()
            assertEquals(7, intent.getIntExtra(AlarmClock.EXTRA_HOUR, -1))
            assertEquals(30, intent.getIntExtra(AlarmClock.EXTRA_MINUTES, -1))
            assertFalse(intent.hasExtra(AlarmClock.EXTRA_DAYS))
            assertEquals(buildJsonObject { put("at", "2026-12-16T07:30:00+08:00") }, body(result).getValue("schedule"))
        }
        // Two days ahead: the clock app would ring tomorrow instead, so nothing is set and the error says when.
        val later = AlarmsTool.create(context, alarm("2026-12-17T07:30:00+08:00"), evening, shanghai)
        assertTrue(later.isError)
        assertTrue(text(later), text(later).contains("by time of day only") &&
            text(later).contains("2026-12-16T07:30:00+08:00") && text(later).contains("Nothing was set"))
        assertFalse(text(later), text(later).contains("参数错误"))
        val past = AlarmsTool.create(context, alarm("2026-12-15T21:00:00+08:00"), evening, shanghai)
        assertEquals("参数错误 / Invalid argument: time \"2026-12-15T21:00:00+08:00\" is in the past", text(past))
        assertNothingStarted()

        assertEquals(Instant.parse("2026-12-15T23:30:00Z"),
            ClockAlarm.nextRing(java.time.LocalTime.of(7, 30), evening, shanghai).toInstant())
        assertEquals(Instant.parse("2026-12-15T14:30:00Z"),
            ClockAlarm.nextRing(java.time.LocalTime.of(22, 30), evening, shanghai).toInstant())
        // The minute that is now has already gone for the clock: it rings tomorrow.
        assertEquals(Instant.parse("2026-12-16T14:00:00Z"),
            ClockAlarm.nextRing(java.time.LocalTime.of(22, 0), evening, shanghai).toInstant())
    }

    @Test fun alarmArgumentsAreCheckedAsOnIosBeforeAnyCard() = runBlocking {
        installClock()
        val cards = mutableListOf<String>()
        val registry = registry(cards = cards)
        fun failure(args: JsonObject) = runBlocking {
            val result = registry.call(PhoneToolCall("bad-${args.hashCode()}", "phone_alarm_create", args))
            assertTrue(text(result), result.isError)
            text(result)
        }
        assertEquals("参数错误 / Invalid argument: time is required", failure(buildJsonObject { put("label", "x") }))
        assertTrue(failure(alarm(" ")).endsWith("time is required"))
        assertTrue(failure(alarm("24:00")).endsWith("time \"24:00\" is not a time of day (00:00–23:59)"))
        assertTrue(failure(alarm("07:60")).endsWith("time \"07:60\" is not a time of day (00:00–23:59)"))
        assertTrue(failure(alarm("07:30", "someday")).endsWith("repeat takes mon, tue, wed, thu, fri, sat or sun"))
        assertTrue(failure(alarm("2027-01-04T07:30:00+08:00", "mon")).endsWith("repeat goes with a time of day (HH:mm), not a date"))
        assertTrue(failure(alarm("half past seven")).contains("cannot read the time \"half past seven\""))
        assertTrue(failure(alarm(730)).contains("cannot read the time \"730\""))
        assertTrue("invalid alarms must not show a card", cards.isEmpty())
        assertNothingStarted()
    }

    @Test fun aTimerStartsInTheClockAppAndCannotBeCancelledFromPersona() = runBlocking {
        installClock()
        val cards = mutableListOf<String>()
        val result = registry(cards = cards).call(PhoneToolCall("timer", "phone_timer_start",
            buildJsonObject { put("seconds", 5400); put("label", "Tea") }))
        assertFalse(text(result), result.isError)
        assertEquals("Start a timer for 1 hour, 30 minutes\nLabel: Tea", cards.single())
        val intent = started()
        assertEquals(AlarmClock.ACTION_SET_TIMER, intent.action)
        assertEquals(5400, intent.getIntExtra(AlarmClock.EXTRA_LENGTH, -1))
        assertEquals("Tea", intent.getStringExtra(AlarmClock.EXTRA_MESSAGE))
        assertTrue(intent.getBooleanExtra(AlarmClock.EXTRA_SKIP_UI, false))
        assertTrue(intent.flags and Intent.FLAG_ACTIVITY_NEW_TASK != 0)
        val body = body(result)
        assertTrue(body.getValue("handed_to_android").jsonPrimitive.boolean)
        assertEquals(5400, body.getValue("seconds").jsonPrimitive.int)
        assertFalse(body.getValue("cancellable").jsonPrimitive.boolean)
        assertFalse("Android has no timer id to pause, resume or cancel with", body.containsKey("id"))
        assertTrue(body.getValue("note").jsonPrimitive.content.contains("not pause, resume or cancel it"))

        val timed = AlarmsTool.startTimer(context, buildJsonObject { put("seconds", 600) }, evening, shanghai)
        assertEquals("2026-12-15T22:10:00+08:00", body(timed).getValue("ends_at").jsonPrimitive.content)
        assertFalse(started().hasExtra(AlarmClock.EXTRA_MESSAGE))
    }

    @Test fun timerSecondsAreReadAsOnIos() = runBlocking {
        installClock()
        val cards = mutableListOf<String>()
        val registry = registry(cards = cards)
        for ((index, seconds) in listOf(JsonPrimitive(0), JsonPrimitive(86_401), JsonPrimitive("ten"), JsonPrimitive(true)).withIndex()) {
            val result = registry.call(PhoneToolCall("bad-$index", "phone_timer_start", buildJsonObject { put("seconds", seconds) }))
            assertEquals("参数错误 / Invalid argument: seconds must be 1–86400", text(result))
        }
        val missing = registry.call(PhoneToolCall("missing", "phone_timer_start", buildJsonObject { }))
        assertEquals("参数错误 / Invalid argument: seconds must be 1–86400", text(missing))
        assertTrue(cards.isEmpty())
        assertNothingStarted()
        // iOS JSONValue.int: a numeric string counts, a fraction goes toward zero.
        assertEquals(TimerRequest(90, null), TimerRequest.parse(buildJsonObject { put("seconds", "90") }))
        assertEquals(TimerRequest(90, "x"), TimerRequest.parse(buildJsonObject { put("seconds", 90.9); put("label", " x ") }))
        assertEquals(TimerRequest(86_400, null), TimerRequest.parse(buildJsonObject { put("seconds", 86_400) }))
    }

    @Test fun cancelTurnsOffTheAlarmsNextRingFoundByItsTime() = runBlocking {
        installClock()
        val cards = mutableListOf<String>()
        val result = registry(cards = cards).call(PhoneToolCall("cancel", "phone_alarm_cancel",
            buildJsonObject { put("id", "android-alarm-19:05") }))
        assertFalse(text(result), result.isError)
        val card = cards.single().lines()
        assertTrue(card.toString(), card[0].startsWith("Turn off the ") && card[0].contains("7:05") &&
            card[0].endsWith(" alarm in the clock app"))
        assertEquals("A repeating alarm skips only its next ring", card[1])
        val intent = started()
        assertEquals(AlarmClock.ACTION_DISMISS_ALARM, intent.action)
        assertEquals(AlarmClock.ALARM_SEARCH_MODE_TIME, intent.getStringExtra(AlarmClock.EXTRA_ALARM_SEARCH_MODE))
        assertEquals(19, intent.getIntExtra(AlarmClock.EXTRA_HOUR, -1))
        assertEquals(5, intent.getIntExtra(AlarmClock.EXTRA_MINUTES, -1))
        assertTrue("PM, so the clock app does not have to ask", intent.getBooleanExtra(AlarmClock.EXTRA_IS_PM, false))
        assertTrue(intent.flags and Intent.FLAG_ACTIVITY_NEW_TASK != 0)
        val body = body(result)
        assertEquals("android-alarm-19:05", body.getValue("id").jsonPrimitive.content)
        assertEquals("19:05", body.getValue("time").jsonPrimitive.content)
        assertFalse("a repeating alarm stays on: Android never claims iOS's delete", body.getValue("deletes_alarm").jsonPrimitive.boolean)
        assertFalse(body.containsKey("cancelled"))
        val note = body.getValue("note").jsonPrimitive.content
        assertTrue(note, note.contains("a repeating alarm still rings on its later days") && note.contains("asks the user which one"))

        val morning = registry().call(PhoneToolCall("am", "phone_alarm_cancel", buildJsonObject { put("id", "android-alarm-00:30") }))
        assertFalse(text(morning), morning.isError)
        val am = started()
        assertEquals(0, am.getIntExtra(AlarmClock.EXTRA_HOUR, -1))
        assertFalse(am.getBooleanExtra(AlarmClock.EXTRA_IS_PM, true))
    }

    @Test fun anIdAndroidDidNotHandOutIsRefusedBeforeAnyCard() = runBlocking {
        installClock()
        val cards = mutableListOf<String>()
        val registry = registry(cards = cards)
        // An iOS AlarmKit id (from phone_alarms_list), a timer, a malformed or impossible time, nothing.
        for (id in listOf("6F9619FF-8B86-D011-B42D-00CF4FC964FF", "android-alarm-7:30", "android-alarm-24:00", "07:30")) {
            val result = registry.call(PhoneToolCall("bad-$id", "phone_alarm_cancel", buildJsonObject { put("id", id) }))
            assertTrue(text(result), result.isError)
            assertTrue(text(result), text(result).contains("\"$id\" is not an alarm this Android phone set") &&
                text(result).contains("nothing was turned off"))
        }
        val missing = registry.call(PhoneToolCall("missing", "phone_alarm_cancel", buildJsonObject { }))
        assertEquals("参数错误 / Invalid argument: id is required", text(missing))
        assertTrue(cards.isEmpty())
        assertNothingStarted()
    }

    @Test fun noClockAppOrAFailedLaunchSetsNothingAndSaysSo() = runBlocking {
        val none = registry()
        for ((name, args) in listOf("phone_alarm_create" to alarm("07:30"),
            "phone_timer_start" to buildJsonObject { put("seconds", 60) },
            "phone_alarm_cancel" to buildJsonObject { put("id", "android-alarm-07:30") })) {
            val result = none.call(PhoneToolCall("none-$name", name, args))
            assertTrue(text(result), result.isError)
            assertTrue(text(result), text(result).contains("Android has no clock app"))
            assertTrue(text(result), text(result).contains(if (name == "phone_alarm_cancel") "nothing was turned off" else "nothing was set"))
            assertFalse("a handoff that never happened is not an uncertain write: ${text(result)}",
                text(result).contains("不确定") || text(result).contains("uncertain", ignoreCase = true))
        }
        assertNothingStarted()

        installClock()
        val refusing = object : ContextWrapper(context) {
            override fun getApplicationContext(): Context = this
            override fun startActivity(intent: Intent) { throw SecurityException("SET_ALARM") }
            override fun startActivity(intent: Intent, options: Bundle?) { throw SecurityException("SET_ALARM") }
        }
        val failed = registry(refusing).call(PhoneToolCall("refused", "phone_alarm_create", alarm("07:30")))
        assertTrue(text(failed), failed.isError && text(failed).contains("nothing was set"))
        assertFalse(text(failed), text(failed).contains("uncertain", ignoreCase = true))
        assertNothingStarted()
    }

    @Test fun theAlarmsSwitchIsOffByDefaultAndPersonaMustBeOnScreen() = runBlocking {
        installClock()
        var foreground = false
        var sources = emptySet<PhoneSource>()
        val cards = mutableListOf<String>()
        val registry = registry(foreground = { foreground }, sources = { sources }, cards = cards)
        assertTrue(registry.enabledSpecs().isEmpty())
        val off = registry.call(PhoneToolCall("off", "phone_alarm_create", alarm("07:30")))
        assertTrue(text(off), text(off).contains("alarms data source is turned off"))
        sources = setOf(PhoneSource.Alarms)
        assertEquals(listOf("phone_alarm_create", "phone_timer_start", "phone_alarm_cancel"), registry.enabledSpecs().map { it.name })
        // Announced in the background too, as on iOS; a call there is refused before its card.
        val background = registry.call(PhoneToolCall("background", "phone_timer_start", buildJsonObject { put("seconds", 60) }))
        assertTrue(text(background), text(background).contains("open on screen"))
        assertTrue(cards.isEmpty())
        assertNothingStarted()
        foreground = true
        // Full autonomy: the hub and this phone both find it eligible, so no card; the switch and screen still apply.
        val autonomous = registry.call(PhoneToolCall("auto", "phone_timer_start", buildJsonObject { put("seconds", 60) }, autonomous = true))
        assertFalse(text(autonomous), autonomous.isError)
        assertTrue(cards.isEmpty())
        assertEquals(AlarmClock.ACTION_SET_TIMER, started().action)
    }

    @Test fun onlyTheInstallTimeSetAlarmPermissionIsDeclared() {
        assertTrue(PhonePermissions(context).permissions(PhoneSource.Alarms).isEmpty())
        assertEquals(PhoneAccess.NotNeeded, PhonePermissions(context).status(PhoneSource.Alarms))
        val requested = context.packageManager.getPackageInfo(context.packageName, PackageManager.GET_PERMISSIONS)
            .requestedPermissions?.toList().orEmpty()
        assertTrue(requested.toString(), "com.android.alarm.permission.SET_ALARM" in requested)
        assertTrue(listOf("phone_alarm_create", "phone_timer_start", "phone_alarm_cancel").all {
            it in PhoneToolCatalog.confirmedWriteNames && PhoneToolCatalog.autonomousEligible(it, buildJsonObject { })
        })
    }

    @Test fun theCardsInEachLanguage() {
        val weekly = ClockAlarm.plan(AlarmRequest.parse(alarm("07:30", "mon", "fri", label = "健身")))
        val zh = weekly.summary(res("zh")).lines()
        assertEquals("设一个 07:30 的闹钟", zh[0])
        assertTrue(zh[1], zh[1].startsWith("重复：") && zh[1].contains("周一") && zh[1].contains("周五"))
        assertEquals("标签：健身", zh[2])
        val ja = weekly.summary(res("ja")).lines()
        assertEquals("7:30 にアラームを設定", ja[0])
        assertTrue(ja[1], ja[1].startsWith("繰り返し：") && ja[1].contains("月") && ja[1].contains("金"))

        val once = ClockAlarm.plan(AlarmRequest.parse(alarm("2026-12-16T07:30:00+08:00"), evening, shanghai), evening, shanghai)
        assertEquals("设一个闹钟：12月16日 07:30", once.summary(res("zh"), shanghai, LocalDate.of(2026, 12, 15)))
        val nextYear = once.summary(res("zh"), shanghai, LocalDate.of(2025, 12, 15))
        assertTrue(nextYear, nextYear.startsWith("设一个闹钟：2026年12月16日"))

        val timer = TimerRequest(600, null)
        assertTrue(timer.summary(res("zh")), timer.summary(res("zh")).startsWith("开一个 10") && timer.summary(res("zh")).endsWith(" 的计时器"))
        assertTrue(timer.summary(res("ja")), timer.summary(res("ja")).startsWith("10") && timer.summary(res("ja")).endsWith(" のタイマーを開始"))
        assertEquals("Start a timer for 45 seconds", TimerRequest(45, null).summary(res("en")))

        val cancel = AlarmId.parse(buildJsonObject { put("id", "android-alarm-07:30") })
        assertEquals("在时钟 App 里关掉 07:30 的闹钟\n重复的闹钟只跳过下一次响铃", cancel.summary(res("zh")))
        assertEquals("時計アプリで 7:30 のアラームをオフにする\n繰り返しのアラームは次の1回だけスキップされます", cancel.summary(res("ja")))
    }
}
