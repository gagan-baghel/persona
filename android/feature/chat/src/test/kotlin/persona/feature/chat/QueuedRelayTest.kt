package persona.feature.chat

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionCompaction
import persona.core.contracts.api.QuietRelayDeliveryResult
import persona.core.designsystem.QueueRelayFeedbackTone

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class QueuedRelayTest {
    private val res = ApplicationProvider.getApplicationContext<Context>().resources

    @Test fun parsesNormalQuietAndDeferredHubPrefixesAndKeepsBody() {
        val body = "来自「早报」（不唤醒）：第一行\n第二行"
        val quiet = QueuedRelay.parse("来自「  日报  」（不唤醒）：$body")
        assertEquals(QueuedRelay("日报", body, noWake = true, deferred = false), quiet)
        assertEquals(QueuedRelayKind.Quiet, quiet?.kind)
        assertTrue(quiet?.deliverableNow == true)

        val deferred = QueuedRelay.parse("来自「  定时提醒  」（稍后唤醒）：$body")
        assertEquals(QueuedRelay("定时提醒", body, noWake = true, deferred = true), deferred)
        assertEquals(QueuedRelayKind.Deferred, deferred?.kind)
        assertTrue(deferred?.deliverableNow == true)

        val normal = QueuedRelay.parse("来自「日报」：$body")
        assertEquals(QueuedRelay("日报", body, noWake = false, deferred = false), normal)
        assertEquals(QueuedRelayKind.Normal, normal?.kind)
        assertFalse(normal?.deliverableNow == true)
    }

    @Test fun parsesEnglishAndProtocolStyleQuietAndDeferredPrefixes() {
        val enQuiet = QueuedRelay.parse("""From "Daily Brief" (quiet): Review summary""")
        assertEquals(QueuedRelay("Daily Brief", "Review summary", noWake = true, deferred = false), enQuiet)
        assertEquals(QueuedRelayKind.Quiet, enQuiet?.kind)

        val enNoWake = QueuedRelay.parse("From Ops Watch (no_wake): Build finished")
        assertEquals(QueuedRelay("Ops Watch", "Build finished", noWake = true, deferred = false), enNoWake)
        assertEquals(QueuedRelayKind.Quiet, enNoWake?.kind)

        val enDeferred = QueuedRelay.parse("From Calendar Watch (deferred): Flight check-in opens soon")
        assertEquals(QueuedRelay("Calendar Watch", "Flight check-in opens soon", noWake = true, deferred = true), enDeferred)
        assertEquals(QueuedRelayKind.Deferred, enDeferred?.kind)

        val mixedProtocol = QueuedRelay.parse("来自「日报」(deferred_wake)：稍后提醒我")
        assertEquals(QueuedRelay("日报", "稍后提醒我", noWake = true, deferred = true), mixedProtocol)
        assertEquals(QueuedRelayKind.Deferred, mixedProtocol?.kind)

        val enQuotedNormal = QueuedRelay.parse("From 「Main Chat」: Please check schedule")
        assertEquals(QueuedRelay("Main Chat", "Please check schedule", noWake = false, deferred = false), enQuotedNormal)
        assertEquals(QueuedRelayKind.Normal, enQuotedNormal?.kind)
    }

    @Test fun keepsNoticesMidLinePrefixesAndMalformedLabelsUnparsed() {
        assertNull(QueuedRelay.parse("督办消息"))
        assertNull(QueuedRelay.parse("日报的通知"))
        assertNull(QueuedRelay.parse("请看 来自「主对话」：不在开头"))
        assertNull(QueuedRelay.parse("来自「」（不唤醒）：来自「日报」：内容"))
        assertNull(QueuedRelay.parse("来自「   」（稍后唤醒）：内容"))
        assertNull(QueuedRelay.parse("From yesterday: regular note without marker or quotes"))

        // Ends title at the first 」： so quoted bodies stay intact.
        assertEquals(
            QueuedRelay("主对话", "「甲」：乙", noWake = false, deferred = false),
            QueuedRelay.parse("来自「主对话」：「甲」：乙"),
        )
    }

    @Test fun summarizesRelayedTailOnlyAndIgnoresOwnQueueLookalikes() {
        val ownLookalike = "来自「日报」（不唤醒）：我自己输入的话"
        val session = Session(
            machineId = "box",
            sessionId = "conv-1",
            assistant = true,
            status = "idle",
            queued = listOf(
                ownLookalike,
                "来自「早报」：正常中继",
                "来自「日报」（不唤醒）：静默留存",
                "来自「日程」（稍后唤醒）：顺延留存",
                "督办消息",
            ),
            queuedRelayed = 4,
        )
        val summary = QueuedRelaysSummary.fromSession(session)
        assertEquals(4, summary.totalCount)
        assertEquals(1, summary.quietCount)
        assertEquals(1, summary.deferredCount)
        assertEquals(2, summary.normalCount)
        assertEquals(2, summary.deliverableCount)
        assertTrue(summary.hasDeliverable)
        assertTrue(summary.mixedTiming)

        // When only the owner's own row looks like a quiet relay, nothing is deliverable.
        val ownOnly = session.copy(queued = listOf(ownLookalike, "来自「早报」：正常中继"), queuedRelayed = 1)
        val ownSummary = QueuedRelaysSummary.fromSession(ownOnly)
        assertEquals(0, ownSummary.deliverableCount)
        assertFalse(ownSummary.hasDeliverable)
        assertFalse(ownSummary.mixedTiming)
    }

    @Test fun gatesDeliverNowOnWritableOnlineNonCompactingAssistantSession() {
        val base = Session(
            machineId = "box",
            sessionId = "conv-1",
            assistant = true,
            status = "idle",
            queued = listOf("来自「日程」（稍后唤醒）：顺延消息"),
            queuedRelayed = 1,
        )
        val summary = QueuedRelaysSummary.fromSession(base)
        assertTrue(canDeliverQuietRelays(base, summary, hasTransport = true, readOnly = false, online = true))

        assertFalse(canDeliverQuietRelays(base, summary, hasTransport = false))
        assertFalse(canDeliverQuietRelays(base, summary, hasTransport = true, readOnly = true))
        assertFalse(canDeliverQuietRelays(base, summary, hasTransport = true, online = false))
        assertFalse(canDeliverQuietRelays(base.copy(assistant = false), summary, hasTransport = true))
        assertFalse(canDeliverQuietRelays(base.copy(archived = true), summary, hasTransport = true))
        assertFalse(canDeliverQuietRelays(base.copy(deleted = true), summary, hasTransport = true))
        assertFalse(canDeliverQuietRelays(base.copy(guest = true), summary, hasTransport = true))
        assertFalse(canDeliverQuietRelays(base.copy(paneId = "p1"), summary, hasTransport = true))
        assertFalse(canDeliverQuietRelays(base.copy(origin = "aside"), summary, hasTransport = true))
        assertFalse(canDeliverQuietRelays(base.copy(compaction = SessionCompaction(state = "running")), summary, hasTransport = true))
        assertFalse(canDeliverQuietRelays(
            base.copy(sourceKind = "runtime", capabilities = SessionCapabilities(send = false)),
            summary,
            hasTransport = true,
        ))
    }

    @Test fun mapsDeliveryResultsAndFailuresToClearFeedback() {
        val admitted = quietRelayDeliveryFeedback(QuietRelayDeliveryResult.Admitted(2), res)
        assertEquals(QueueRelayFeedbackTone.Positive, admitted.tone)
        assertTrue(admitted.text.contains("2"))

        val empty = quietRelayDeliveryFeedback(QuietRelayDeliveryResult.NoneWaiting, res)
        assertEquals(QueueRelayFeedbackTone.Neutral, empty.tone)
        assertEquals(res.getString(R.string.chat_queue_deliver_empty), empty.text)

        val conflict = quietRelayDeliveryFeedback(QuietRelayDeliveryResult.AlreadyDelivering("conflict", "in flight"), res)
        assertEquals(QueueRelayFeedbackTone.Neutral, conflict.tone)
        assertEquals(res.getString(R.string.chat_queue_deliver_already_in_flight), conflict.text)

        val forbidden = quietRelayDeliveryFeedback(QuietRelayDeliveryResult.Forbidden("full_access_required", "denied"), res)
        assertEquals(QueueRelayFeedbackTone.Danger, forbidden.tone)
        assertEquals(res.getString(R.string.chat_queue_deliver_forbidden), forbidden.text)

        val unsupported = quietRelayDeliveryFeedback(QuietRelayDeliveryResult.Unsupported, res)
        assertEquals(QueueRelayFeedbackTone.Neutral, unsupported.tone)
        assertEquals(res.getString(R.string.chat_queue_deliver_unsupported), unsupported.text)

        val failed = quietRelayDeliveryFailureFeedback(res)
        assertEquals(QueueRelayFeedbackTone.Danger, failed.tone)
        assertEquals(res.getString(R.string.chat_queue_deliver_failed), failed.text)
    }
}
