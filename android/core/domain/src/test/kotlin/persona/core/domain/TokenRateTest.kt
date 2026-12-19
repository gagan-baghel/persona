package persona.core.domain

import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Fold
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionLive
import persona.core.contracts.TokenUsage
import persona.core.contracts.TurnDuration

class TokenRateTest {
    @After fun tearDown() {
        SessionTokenRateCache.clear()
    }

    @Test fun formatsTokenRateAndCompactTokenCountsConsistentlyWithWeb() {
        assertEquals("0", TokenRate.formatTokenRate(0.0))
        assertEquals("<0.1", TokenRate.formatTokenRate(0.04))
        assertEquals("4.2", TokenRate.formatTokenRate(4.24))
        assertEquals("42", TokenRate.formatTokenRate(42.0))
        assertEquals("99.9", TokenRate.formatTokenRate(99.91))
        assertEquals("120", TokenRate.formatTokenRate(120.4))
        assertEquals("", TokenRate.formatTokenRate(-1.0))
        assertEquals("", TokenRate.formatTokenRate(Double.NaN))
        assertEquals("", TokenRate.formatTokenRate(Double.POSITIVE_INFINITY))

        assertEquals("0", TokenRate.formatCompactTokenCount(0))
        assertEquals("420", TokenRate.formatCompactTokenCount(420))
        assertEquals("1k", TokenRate.formatCompactTokenCount(1_000))
        assertEquals("1.2k", TokenRate.formatCompactTokenCount(1_240))
        assertEquals("125k", TokenRate.formatCompactTokenCount(125_400))
        assertEquals("1.5M", TokenRate.formatCompactTokenCount(1_500_000))
    }

    @Test fun measuresStreamingTokenRateAfterTwoRisesAndThreeSecondsAndDropsOnPauseOrToolCall() {
        val baseMs = 1_700_000_000_000L
        var h = TokenRate.RateHistory()

        // First reading sets unknown arrival baseline; rise at +1s starts measuring; two rises + 3s emits first sample.
        h = TokenRate.recordTokens(h, turn = "t1", tokens = 50, atMs = baseMs + 1_000L, nowMs = baseMs + 1_000L)
        assertNull(TokenRate.shownRate(h, baseMs + 1_000L))

        for (sec in 2..4) {
            val t = baseMs + sec * 1_000L
            h = TokenRate.recordTokens(h, turn = "t1", tokens = sec * 50, atMs = t, nowMs = t)
            assertNull("Sample requires 3s window after first known rise (at ${sec}s)", TokenRate.shownRate(h, t))
        }

        val t5 = baseMs + 5_000L
        h = TokenRate.recordTokens(h, turn = "t1", tokens = 250, atMs = t5, nowMs = t5)
        assertEquals(50.0, TokenRate.shownRate(h, t5) ?: -1.0, 0.01)
        assertEquals(50.0, TokenRate.turnAverage(h) ?: -1.0, 0.01)
        assertEquals(1, h.samples.size)

        // Holding count past pauseMs(250) = 3_000ms hides live shownRate.
        assertNull(TokenRate.shownRate(h, t5 + 3_500L))

        // Tool pause resets window until generation resumes.
        val t6 = baseMs + 6_000L
        h = TokenRate.recordTokens(h, turn = "t1", tokens = 300, atMs = t6, nowMs = t6, paused = true)
        assertNull(TokenRate.shownRate(h, t6))

        // New turn resets turn average & peak while keeping cross-turn sparkline history.
        val t10 = baseMs + 10_000L
        h = TokenRate.recordTokens(h, turn = "t2", tokens = 40, atMs = t10, nowMs = t10)
        assertEquals(1, h.samples.size)
        assertEquals(0.0, h.peak, 0.0)
        assertNull(TokenRate.turnAverage(h))
    }

    @Test fun summarizesTranscriptTurnSpeedsAndResolvesLiveAndSettledBreakdowns() {
        val items = listOf(
            Item(id = "u1", seq = 1, ts = "2026-12-12T02:00:00Z", role = "user", kind = "text", text = "First prompt"),
            Item(
                id = "f1",
                seq = 2,
                ts = "2026-12-12T02:00:02Z",
                role = "assistant",
                kind = "fold",
                fold = Fold(
                    items = 2,
                    until = "2026-12-12T02:00:03Z",
                    usage = listOf(
                        TokenUsage(output = 60),
                        TokenUsage(id = "agent:sub1", output = 900), // Subagent report excluded from parent turn rate
                    ),
                ),
            ),
            Item(
                id = "a1",
                seq = 3,
                ts = "2026-12-12T02:00:04Z",
                role = "assistant",
                kind = "text",
                text = "First answer",
                usage = listOf(TokenUsage(output = 100)),
            ),
            Item(id = "u2", seq = 4, ts = "2026-12-12T02:01:00Z", role = "user", kind = "text", text = "Second prompt"),
            Item(
                id = "d2",
                seq = 5,
                role = "assistant",
                kind = "turn_duration",
                turnDuration = TurnDuration(durationMs = 5_000L),
            ),
            Item(
                id = "a2",
                seq = 6,
                ts = "2026-12-12T02:01:05Z",
                role = "assistant",
                kind = "text",
                text = "Second answer",
                usage = listOf(TokenUsage(output = 250)),
            ),
        )

        val summary = TokenRate.summarizeTranscriptTurnSpeed(items)
        assertNotNull(summary)
        // Turn 1: (60 + 100) / 4s = 40 tok/s. Turn 2: 250 / 5s = 50 tok/s. Average: 410 / 9s = 45.55 tok/s.
        assertEquals(50.0, summary!!.rate, 0.01)
        assertEquals(50.0, summary.peak, 0.01)
        assertEquals(250, summary.outputTokens)
        assertEquals(45.55, summary.average ?: -1.0, 0.05)
        assertEquals(2, summary.recentTurns.size)

        // Idle session resolves settled latest-turn breakdown.
        val settled = TokenRate.resolveSpeedBreakdown(
            history = TokenRate.RateHistory(),
            live = null,
            working = false,
            nowMs = 1_700_000_050_000L,
            items = items,
        )
        assertNotNull(settled)
        assertEquals(false, settled!!.live)
        assertEquals(50.0, settled.rate, 0.01)
        assertEquals(250, settled.outputTokens)
        assertEquals(5L, settled.elapsedSeconds)

        // Working turn before a streaming sample is measured returns null (no placeholder or stale rate).
        val unmeasuredWorking = TokenRate.resolveSpeedBreakdown(
            history = TokenRate.RateHistory(),
            live = SessionLive(verb = "Thinking", elapsedSeconds = 1, tokensDown = 20),
            working = true,
            nowMs = 1_700_000_060_000L,
            items = items,
        )
        assertNull(unmeasuredWorking)

        // Offline hub returns null.
        val offline = TokenRate.resolveSpeedBreakdown(
            history = TokenRate.RateHistory(),
            live = null,
            working = false,
            offline = true,
            nowMs = 1_700_000_060_000L,
            items = items,
        )
        assertNull(offline)
    }

    @Test fun lruCacheEvictsLeastRecentlyUsedSessionBeyondCap() {
        val sampleHistory = TokenRate.RateHistory(samples = listOf(TokenRate.RateSample(3_000L, 42.0)), latestRate = 42.0)
        for (i in 0..24) {
            SessionTokenRateCache.save(SessionKey("m", "s-$i"), sampleHistory)
        }
        assertNull(SessionTokenRateCache.load(SessionKey("m", "s-0")))
        assertTrue(SessionTokenRateCache.load(SessionKey("m", "s-24")) != null)
    }

    @Test fun handlesDuplicateOutOfOrderZeroGapAndCancelledNextTurnWithoutNaNOrCrossTurnLeak() {
        val baseMs = 1_700_000_100_000L
        var h = TokenRate.RateHistory()

        // Negative or null readings are ignored cleanly.
        h = TokenRate.recordTokens(h, turn = "t1", tokens = -5, atMs = baseMs, nowMs = baseMs)
        assertNull(h.last)

        // Build a valid 50 tok/s sample on t1.
        for (sec in 1..5) {
            val t = baseMs + sec * 1_000L
            h = TokenRate.recordTokens(h, turn = "t1", tokens = sec * 50, atMs = t, nowMs = t)
        }
        assertEquals(50.0, TokenRate.shownRate(h, baseMs + 5_000L) ?: -1.0, 0.01)

        // Duplicate token frame and same-timestamp calibration jump never divide by zero or produce NaN.
        val t5 = baseMs + 5_000L
        val afterDup = TokenRate.recordTokens(h, turn = "t1", tokens = 250, atMs = t5 + 200L, nowMs = t5 + 200L)
        assertEquals(h, afterDup)
        val afterZeroGap = TokenRate.recordTokens(h, turn = "t1", tokens = 260, atMs = t5, nowMs = t5 + 300L)
        assertEquals(260, afterZeroGap.last?.tokens)
        assertEquals(50.0, TokenRate.shownRate(afterZeroGap, t5 + 300L) ?: -1.0, 0.01)

        // Out-of-order backward timestamp restarts baseline instead of moving last.atMs backward.
        val afterBackwardTs = TokenRate.recordTokens(afterZeroGap, turn = "t1", tokens = 280, atMs = t5 - 2_000L, nowMs = t5 + 400L)
        assertNull(afterBackwardTs.last?.atMs)
        assertNull(TokenRate.shownRate(afterBackwardTs, t5 + 400L))

        // Out-of-order backward token count also restarts baseline cleanly.
        val afterBackwardTokens = TokenRate.recordTokens(afterZeroGap, turn = "t1", tokens = 200, atMs = t5 + 500L, nowMs = t5 + 500L)
        assertNull(afterBackwardTokens.last?.atMs)
        assertNull(TokenRate.shownRate(afterBackwardTokens, t5 + 500L))

        // Cancelled Turn 2 (reset to t2 with only 10 tokens in <3s, so no t2 sample) falls back to Turn 1's transcript
        // summary rather than pairing Turn 1's 50 tok/s sample with Turn 2's partial 10-token reading.
        var t2 = TokenRate.recordTokens(h, turn = "2026-12-12T02:02:00Z", tokens = 10, atMs = t5 + 10_000L, nowMs = t5 + 10_000L)
        assertNull(t2.latestRate)
        val transcriptTurn1 = listOf(
            Item(id = "u1", seq = 1, ts = "2026-12-12T02:00:00Z", role = "user", kind = "text", text = "Prompt 1"),
            Item(
                id = "a1",
                seq = 2,
                ts = "2026-12-12T02:00:05Z",
                role = "assistant",
                kind = "text",
                text = "Reply 1",
                usage = listOf(TokenUsage(output = 250)),
            ),
        )
        val settledAfterCancel = TokenRate.resolveSpeedBreakdown(
            history = t2,
            live = null,
            working = false,
            nowMs = t5 + 11_000L,
            items = transcriptTurn1,
        )
        assertNotNull(settledAfterCancel)
        assertEquals(50.0, settledAfterCancel!!.rate, 0.01)
        assertEquals(250, settledAfterCancel.outputTokens)
        assertEquals(5L, settledAfterCancel.elapsedSeconds)
    }
}
