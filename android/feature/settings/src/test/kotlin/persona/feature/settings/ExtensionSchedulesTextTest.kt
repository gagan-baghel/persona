package persona.feature.settings

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.JsonCodec
import persona.core.designsystem.LocalizedFormats
import persona.core.contracts.generated.ExtensionScheduleRun
import persona.core.contracts.generated.ExtensionScheduleRunStatus
import persona.core.contracts.generated.ExtensionScheduleState
import persona.core.contracts.generated.ExtensionScheduleView
import persona.core.contracts.generated.ExtensionScheduleID
import persona.core.contracts.generated.ExtensionScheduleRule
import persona.core.contracts.generated.ExtensionScheduleRuleKind
import java.io.File
import java.time.ZoneId
import java.util.Locale

/**
 * T13402-17 / #13402: the Automatic runs row's second-line builder ([ExtensionScheduleText]). Covers the on/off/held
 * states, a missing next run, the server-worded `next_text` priority (T13402-10b controller change) and the older-hub
 * device-zone fallback with an explicit zone label, plus every sample decoded from `spec/fixtures/extension-schedules/views.json`.
 * Robolectric provides the module's Simplified Chinese string resources (the Next/Off/Last labels).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ExtensionSchedulesTextTest {
    private val res get() = ApplicationProvider.getApplicationContext<Context>().resources
    private val shanghai = ZoneId.of("Asia/Shanghai")
    private val utc = ZoneId.of("UTC")

    private fun view(
        state: ExtensionScheduleState = ExtensionScheduleState.On,
        ruleText: String = "Every 30 minutes",
        nextRun: String? = "2026-12-07T07:00:00Z",
        nextText: String? = null,
        statusText: String? = "Done",
    ) = ExtensionScheduleView(
        id = ExtensionScheduleID("job"),
        title = "Water reminders",
        rule = ExtensionScheduleRule(kind = ExtensionScheduleRuleKind.Interval, everyMinutes = 30),
        ruleText = ruleText,
        state = state,
        nextRun = nextRun,
        nextText = nextText,
        lastRun = statusText?.let {
            ExtensionScheduleRun(status = ExtensionScheduleRunStatus.Ok, statusText = it)
        },
    )

    @Test fun prefersServerWordedNextTextVerbatimAndDoesNotDoubleLabel() {
        // The T13402-10b phrase already carries the localized "Next:" label and the owner-zone offset.
        val serverPhrase = "Next: Mon, Dec 7, 07:00 GMT+8"
        val line = ExtensionScheduleText.secondaryLine(
            res, view(nextText = serverPhrase), zone = shanghai, locale = Locale.ENGLISH,
        )
        assertEquals(
            "Every 30 minutes · $serverPhrase · 上次：Done",
            line,
        )
        // The client must not wrap the server phrase in its own "Next: …" template or reformat the instant.
        assertFalse(line.contains("下次："))
    }

    @Test fun olderHubFallbackFormatsNextRunInDeviceZoneAndLabelsTheZone() {
        val schedule = view(nextText = null)
        val expectedTime = LocalizedFormats.format(
            java.time.Instant.parse(schedule.nextRun), LocalizedFormats.MONTH_DAY_TIME_24,
            Locale.SIMPLIFIED_CHINESE, shanghai,
        )
        val segment = ExtensionScheduleText.nextSegment(res, schedule, shanghai, Locale.SIMPLIFIED_CHINESE)
        // 2026-12-07T07:00Z is 15:00 in Asia/Shanghai (GMT+8), not the UTC 07:00.
        assertEquals(res.getString(R.string.settings_ext_schedule_next, "$expectedTime GMT+8"), segment)
        assertTrue(segment!!.contains("GMT+8"))
        assertTrue(segment.contains("15:00"))
        // The whole row joins rule, the localized Next segment and the localized Last status.
        val line = ExtensionScheduleText.secondaryLine(
            res, schedule, zone = shanghai, locale = Locale.SIMPLIFIED_CHINESE,
        )
        assertTrue(line.startsWith("Every 30 minutes · 下次："))
        assertTrue(line.endsWith("上次：Done"))
    }

    @Test fun zoneLabelUsesShortGmtOffsetInServerStyle() {
        val instant = java.time.Instant.parse("2026-12-05T12:00:00Z")
        assertEquals("GMT+8", ExtensionScheduleText.zoneLabel(instant, ZoneId.of("Asia/Shanghai")))
        assertEquals("GMT-5", ExtensionScheduleText.zoneLabel(instant, ZoneId.of("America/New_York")))
        assertEquals("GMT+5:30", ExtensionScheduleText.zoneLabel(instant, ZoneId.of("Asia/Kolkata")))
        assertEquals("GMT+0", ExtensionScheduleText.zoneLabel(instant, utc))
    }

    @Test fun offAndHeldUseThePlainStateWordsAndOmitNext() {
        val off = ExtensionScheduleText.secondaryLine(res, view(state = ExtensionScheduleState.Off, nextRun = null))
        assertEquals("Every 30 minutes · 已关闭 · 上次：Done", off)

        val held = ExtensionScheduleText.secondaryLine(
            res, view(state = ExtensionScheduleState.Held, nextRun = null, statusText = "Skipped"),
        )
        assertEquals("Every 30 minutes · 等扩展可以运行时再开始 · 上次：Skipped", held)
    }

    @Test fun missingNextRunAndMissingStatusLeaveSegmentsOut() {
        val noNext = view(nextRun = null, nextText = null, statusText = null)
        assertEquals("Every 30 minutes", ExtensionScheduleText.secondaryLine(res, noNext))
        // A present next_text with no next_run is still shown verbatim (the server sends them together, but the
        // phrase is the authoritative owner-facing words).
        val onlyText = view(nextRun = null, nextText = "Next: soon GMT+0", statusText = null)
        assertEquals("Every 30 minutes · Next: soon GMT+0", ExtensionScheduleText.secondaryLine(res, onlyText))
        // An unparseable next_run without next_text leaves the Next segment out instead of crashing.
        val bad = view(nextRun = "not-a-date", nextText = null)
        assertEquals("Every 30 minutes · 上次：Done", ExtensionScheduleText.secondaryLine(res, bad, zone = utc))
    }

    @Test fun decodesEverySpecFixtureSampleAndComposesItsWords() {
        val root = generateSequence(File(System.getProperty("persona.repo.root") ?: System.getProperty("user.dir"))) {
            it.parentFile
        }.first { File(it, "spec/fixtures/extension-schedules/views.json").isFile }
        val fixture = Json.parseToJsonElement(
            File(root, "spec/fixtures/extension-schedules/views.json").readText(),
        ).jsonObject
        val cases = fixture["cases"]!!.jsonArray
        assertTrue("the fixture carries sample cases", cases.size >= 9)
        cases.forEach { caseElement ->
            val case = caseElement.jsonObject
            val name = case["name"]!!.jsonPrimitive.content
            val viewElement = case["expected"]!!.jsonObject["view"]!!.jsonObject
            val schedule = JsonCodec.decodeFromJsonElement(ExtensionScheduleView.serializer(), viewElement)
            val line = ExtensionScheduleText.secondaryLine(res, schedule, zone = utc, locale = Locale.ENGLISH)
            assertTrue("$name: rule words are drawn verbatim", line.contains(schedule.ruleText))
            schedule.lastRun?.statusText?.takeIf { it.isNotBlank() }?.let { status ->
                assertTrue("$name: last status words are drawn", line.contains(status))
            }
            when (schedule.state) {
                ExtensionScheduleState.Off -> assertTrue("$name: off word", line.contains("已关闭"))
                ExtensionScheduleState.Held -> assertTrue("$name: held word", line.contains("等扩展可以运行时再开始"))
                else -> {
                    // The checked-in fixtures predate next_text, so on rows with a next run use the UTC fallback label.
                    if (schedule.nextRun != null && schedule.nextText == null) {
                        assertTrue("$name: fallback zone label", line.contains("GMT+0"))
                    }
                }
            }
        }

        // Explicit fixture spot checks for the design's canonical rows.
        val byName = cases.associate { it.jsonObject["name"]!!.jsonPrimitive.content to it.jsonObject }
        val offView = JsonCodec.decodeFromJsonElement(
            ExtensionScheduleView.serializer(),
            byName["off_after_failure"]!!["expected"]!!.jsonObject["view"]!!.jsonObject,
        )
        assertEquals(ExtensionScheduleState.Off, offView.state)
        assertEquals("Failed", offView.lastRun?.statusText)
        val heldView = JsonCodec.decodeFromJsonElement(
            ExtensionScheduleView.serializer(),
            byName["held_cron_missed"]!!["expected"]!!.jsonObject["view"]!!.jsonObject,
        )
        assertEquals(ExtensionScheduleState.Held, heldView.state)
        assertEquals("Skipped", heldView.lastRun?.statusText)
        val doneView = JsonCodec.decodeFromJsonElement(
            ExtensionScheduleView.serializer(),
            byName["cron_on_last_done"]!!["expected"]!!.jsonObject["view"]!!.jsonObject,
        )
        assertEquals("Done", doneView.lastRun?.statusText)
        assertEquals("2026-12-07T07:00:00Z", doneView.nextRun)
    }
}
