package persona.core.designsystem

import android.content.res.Configuration
import android.content.res.Resources
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import java.time.ZoneOffset
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind
import persona.core.contracts.generated.TodoWaitPRBlocker
import persona.core.contracts.generated.TodoWaitWatch
import persona.core.contracts.generated.TodoWaitWatchRisk
import persona.core.contracts.generated.TodoWaitWatchTrigger

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class NaturalWaitSummaryTest {
    private val now = Instant.parse("2026-12-03T09:00:00Z")
    private val mechanicalPrefixes = listOf(
        "Date:",
        "External change:",
        "Review or merge:",
        "PR merge:",
        "Reply:",
        "\u7b49\u5f85\u6307\u5b9a\u65e5\u671f\uff1a",
        "\u7b49\u5f85\u5916\u90e8\u53d8\u5316\uff1a",
        "\u7b49\u5f85\u8bc4\u5ba1\u6216\u5408\u5e76\uff1a",
    )

    private fun resourcesFor(locale: Locale): Resources {
        val base = ApplicationProvider.getApplicationContext<android.content.Context>()
        val config = Configuration(base.resources.configuration)
        config.setLocale(locale)
        return base.createConfigurationContext(config).resources
    }

    private fun watch() = TodoWaitWatch(
        parkAt = "2026-12-03T08:00:00Z",
        machine = "builder-1",
        command = "gh pr checks",
        intervalS = 60,
        timeoutS = 10,
        trigger = TodoWaitWatchTrigger.ExitCode,
        exitCode = 0,
        risk = TodoWaitWatchRisk.Low,
    )

    @Test
    fun englishNaturalWaitSummariesAvoidMechanicalPrefixes() {
        val res = resourcesFor(Locale.ENGLISH)
        assertEquals(
            "Auto-recheck Dec 8, 00:06",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.Date, waitingOn = "2026-12-08 00:06"), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Auto-recheck Dec 8, 00:06",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.Date, wakeAt = "2026-12-08T00:06:00Z"), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Scheduled for Launch day",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.Date, waitingOn = "Launch day"), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Waiting on Alex to reply",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.PersonReply, waitingOn = "Alex"), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Waiting for PR #123 to merge",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.PrMerge, waitingOn = "PR #123"), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Waiting on PR #123 for review",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.MergeReview, waitingOn = "PR #123"), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Waiting on App Store Review",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent, waitingOn = "App Store Review"), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Waiting for CI",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent, waitingOn = "Waiting for CI"), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Watching for a change",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent, watch = watch()), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Usage limit \u00b7 Worker",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.UsageLimit, waitingOn = "Worker"), now, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            "Needs review \u00b7 Merge conflicts",
            res.naturalWaitBlockerSummary(listOf(TodoWaitPRBlocker.ReviewRequired, TodoWaitPRBlocker.Conflicts)),
        )
        for (kind in TodoWaitKind.ALL) {
            val fallback = res.naturalWaitSummary(TodoWait(kind = kind), now, ZoneOffset.UTC, Locale.ENGLISH)
            assertFalse("Bare Waiting violates #11090 for $kind", fallback == "Waiting")
            for (bad in mechanicalPrefixes) assertFalse("Mechanical prefix $bad in $fallback", fallback.startsWith(bad))
        }
    }

    @Test
    fun chineseNaturalWaitSummariesAvoidMechanicalPrefixes() {
        val res = resourcesFor(Locale.SIMPLIFIED_CHINESE)
        assertEquals(
            "12\u67088\u65e5 00:06 \u81ea\u52a8\u590d\u67e5",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.Date, waitingOn = "2026-12-08 00:06"), now, ZoneOffset.UTC, Locale.SIMPLIFIED_CHINESE),
        )
        assertEquals(
            "\u7b49 Alex \u56de\u590d",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.PersonReply, waitingOn = "Alex"), now, ZoneOffset.UTC, Locale.SIMPLIFIED_CHINESE),
        )
        assertEquals(
            "\u7b49 PR #123 \u5408\u5e76",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.PrMerge, waitingOn = "PR #123"), now, ZoneOffset.UTC, Locale.SIMPLIFIED_CHINESE),
        )
        assertEquals(
            "\u7b49 PR #123 \u8bc4\u5ba1\u5408\u5e76",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.MergeReview, waitingOn = "PR #123"), now, ZoneOffset.UTC, Locale.SIMPLIFIED_CHINESE),
        )
        assertEquals(
            "\u7b49\u5f85\u68c0\u67e5\u6761\u4ef6",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent, watch = watch()), now, ZoneOffset.UTC, Locale.SIMPLIFIED_CHINESE),
        )
        assertEquals(
            "\u7b49\u5f85\u5bf9\u65b9\u786e\u8ba4",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent, waitingOn = "\u7b49\u5f85\u5bf9\u65b9\u786e\u8ba4"), now, ZoneOffset.UTC, Locale.SIMPLIFIED_CHINESE),
        )
        for (kind in TodoWaitKind.ALL) {
            val fallback = res.naturalWaitSummary(TodoWait(kind = kind), now, ZoneOffset.UTC, Locale.SIMPLIFIED_CHINESE)
            assertFalse("Bare Waiting violates #11090 for $kind", fallback == "\u7b49\u5f85\u4e2d")
            for (bad in mechanicalPrefixes) assertFalse("Mechanical prefix $bad in $fallback", fallback.startsWith(bad))
        }
    }

    @Test
    fun japaneseNaturalWaitSummariesAvoidMechanicalPrefixes() {
        val res = resourcesFor(Locale.JAPANESE)
        assertEquals(
            "12\u67088\u65e5 00:06 \u306b\u81ea\u52d5\u78ba\u8a8d",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.Date, waitingOn = "2026-12-08 00:06"), now, ZoneOffset.UTC, Locale.JAPANESE),
        )
        assertEquals(
            "Alex \u306e\u8fd4\u4fe1\u5f85\u3061",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.PersonReply, waitingOn = "Alex"), now, ZoneOffset.UTC, Locale.JAPANESE),
        )
        assertEquals(
            "PR #123 \u306e\u30de\u30fc\u30b8\u5f85\u3061",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.PrMerge, waitingOn = "PR #123"), now, ZoneOffset.UTC, Locale.JAPANESE),
        )
        assertEquals(
            "\u5909\u5316\u3092\u5f85\u3063\u3066\u3044\u307e\u3059",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent, watch = watch()), now, ZoneOffset.UTC, Locale.JAPANESE),
        )
        assertEquals(
            "\u78ba\u8a8d\u5f85\u3061",
            res.naturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent, waitingOn = "\u78ba\u8a8d\u5f85\u3061"), now, ZoneOffset.UTC, Locale.JAPANESE),
        )
        for (kind in TodoWaitKind.ALL) {
            val fallback = res.naturalWaitSummary(TodoWait(kind = kind), now, ZoneOffset.UTC, Locale.JAPANESE)
            assertFalse("Bare Waiting violates #11090 for $kind", fallback == "\u5f85\u6a5f\u4e2d")
            for (bad in mechanicalPrefixes) assertFalse("Mechanical prefix $bad in $fallback", fallback.startsWith(bad))
        }
    }
}
