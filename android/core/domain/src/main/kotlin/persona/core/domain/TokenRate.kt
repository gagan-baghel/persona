package persona.core.domain

import java.time.Instant
import java.util.Locale
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionLive

/**
 * Pure headless token generation speed (TPS / `tok/s`) tracker and transcript turn-rate calculator (#26174),
 * aligned with `web/src/lib/token-rate.ts` and `web/src/views/chat/RunningSpeedCard.tsx`.
 *
 * Every rate is measured output tokens divided by measured elapsed time; unavailable values return null so callers
 * omit chrome rather than displaying placeholders or guessed numbers (`docs/design/PRINCIPLES.md` Principle 5).
 */
object TokenRate {
    /** How long a `SessionLive` frame stays current without another push (`web/src/lib/live.ts` `LIVE_STALE_MS`). */
    const val LIVE_STALE_MS: Long = 15_000L

    /** How long a measured streaming sample stays fresh (`web/src/lib/token-rate.ts` `FRESH_MS`). */
    const val RATE_FRESH_MS: Long = 60_000L

    private const val SLOWEST_TOK_PER_SEC: Long = 10L
    private const val MIN_PAUSE_MS: Long = 3_000L
    private const val MAX_PAUSE_MS: Long = 10_000L
    private const val SAMPLE_MS: Long = 3_000L
    private const val STEPPED_SAMPLE_MS: Long = 5_000L
    private const val SAMPLE_RISES: Int = 2
    private const val MAX_SAMPLES: Int = 60
    private const val MAX_RECENT_TURNS: Int = 5
    private val FRACTIONAL_SECONDS = Regex("""\.\d""")

    data class RateSample(
        /** Cumulative measured generation time in milliseconds up to this sample (sparkline x-axis). */
        val durationMs: Long,
        /** Measured generation speed in `tok/s`. */
        val rate: Double,
    )

    data class RateWindow(
        val tokens: Int = 0,
        val ms: Long = 0L,
        val rises: Int = 0,
    )

    /** Last seen token count; [atMs] is null when the exact moment that count was reached is unknown (`-Infinity` on Web). */
    data class RateLastReading(
        val tokens: Int,
        val atMs: Long?,
    )

    data class RateHistory(
        val turn: String? = null,
        val last: RateLastReading? = null,
        val window: RateWindow = RateWindow(),
        val genTokens: Int = 0,
        val genMs: Long = 0L,
        val samples: List<RateSample> = emptyList(),
        val peak: Double = 0.0,
        val latestRate: Double? = null,
        val latestAtMs: Long? = null,
        val movedAtMs: Long? = null,
    )

    data class TurnSpeedPoint(
        /** 1-based index among timed turns in the loaded transcript. */
        val turnNumber: Int,
        val rate: Double,
        val outputTokens: Int,
        val durationMs: Long,
    )

    data class TranscriptTurnSpeedSummary(
        val startMs: Long?,
        val rate: Double,
        val average: Double?,
        val peak: Double,
        val outputTokens: Int,
        val durationMs: Long,
        val samples: List<RateSample>,
        val recentTurns: List<TurnSpeedPoint>,
    )

    data class SpeedBreakdown(
        val rate: Double,
        val average: Double?,
        val peak: Double?,
        val outputTokens: Int,
        val elapsedSeconds: Long?,
        val samples: List<RateSample>,
        val recentTurns: List<TurnSpeedPoint>,
        val live: Boolean,
    )

    /** Token step granularity matching Claude status line rounding: exact < 1k, 100s >= 1k, 100ks >= 1M. */
    fun countStep(tokens: Int): Int = when {
        tokens >= 1_000_000 -> 100_000
        tokens >= 1_000 -> 100
        else -> 1
    }

    /** Maximum gap between rises at [tokens] that still counts as continuous generation. */
    fun pauseMs(tokens: Int): Long =
        ((countStep(tokens) * 1_000L) / SLOWEST_TOK_PER_SEC).coerceIn(MIN_PAUSE_MS, MAX_PAUSE_MS)

    /** Uses node [at] only when it carries sub-second precision; whole-second timestamps fall back to [arrivalMs]. */
    fun parseLiveReadingAtMs(at: String?, arrivalMs: Long): Long {
        if (at.isNullOrBlank() || !FRACTIONAL_SECONDS.containsMatchIn(at)) return arrivalMs
        return parseIsoMs(at) ?: arrivalMs
    }

    private fun restart(history: RateHistory, tokens: Int): RateHistory {
        val quiet = history.last?.tokens == tokens &&
            history.last.atMs == null &&
            history.latestRate == null &&
            history.window == RateWindow()
        return if (quiet) {
            history
        } else {
            history.copy(
                last = RateLastReading(tokens, null),
                window = RateWindow(),
                latestRate = null,
                latestAtMs = null,
            )
        }
    }

    /** Records one `SessionLive.tokensDown` reading while a foreground turn is working. */
    fun recordTokens(
        history: RateHistory,
        turn: String?,
        tokens: Int?,
        atMs: Long,
        nowMs: Long,
        paused: Boolean = false,
    ): RateHistory {
        val effectiveTurn = turn ?: history.turn
        val cur = if (effectiveTurn == history.turn) {
            history
        } else {
            history.copy(
                turn = effectiveTurn,
                last = null,
                window = RateWindow(),
                genTokens = 0,
                genMs = 0L,
                peak = 0.0,
                latestRate = null,
                latestAtMs = null,
                movedAtMs = null,
            )
        }
        if (tokens == null || tokens < 0) return cur
        val last = cur.last
        if (last == null || tokens < last.tokens || paused) return restart(cur, tokens)
        if (tokens == last.tokens) return cur
        val prevAt = last.atMs
        if (prevAt == null) {
            return cur.copy(
                last = RateLastReading(tokens, atMs),
                movedAtMs = nowMs,
                window = RateWindow(),
                latestRate = null,
                latestAtMs = null,
            )
        }
        val gap = atMs - prevAt
        if (gap < 0L) return restart(cur, tokens)
        val moved = cur.copy(last = RateLastReading(tokens, atMs), movedAtMs = nowMs)
        if (gap == 0L) return moved.copy(window = RateWindow())
        if (gap > pauseMs(last.tokens)) return moved.copy(window = RateWindow(), latestRate = null, latestAtMs = null)
        val delta = tokens - last.tokens
        val window = RateWindow(
            tokens = cur.window.tokens + delta,
            ms = cur.window.ms + gap,
            rises = cur.window.rises + 1,
        )
        val next = moved.copy(
            genTokens = cur.genTokens + delta,
            genMs = cur.genMs + gap,
        )
        val minSampleMs = if (countStep(last.tokens) > 1) STEPPED_SAMPLE_MS else SAMPLE_MS
        if (window.rises < SAMPLE_RISES || window.ms < minSampleMs) {
            return next.copy(window = window)
        }
        val rate = (window.tokens * 1_000.0) / window.ms.toDouble()
        val cumulativeDuration = (cur.samples.lastOrNull()?.durationMs ?: 0L) + window.ms
        val samples = (cur.samples + RateSample(durationMs = cumulativeDuration, rate = rate)).takeLast(MAX_SAMPLES)
        return next.copy(
            window = RateWindow(),
            samples = samples,
            peak = maxOf(cur.peak, rate),
            latestRate = rate,
            latestAtMs = nowMs,
        )
    }

    /** Current streaming speed to display at [nowMs], or null when paused, stale, or not yet measured. */
    fun shownRate(history: RateHistory, nowMs: Long, paused: Boolean = false): Double? {
        val latestRate = history.latestRate?.takeIf { it.isFinite() && it > 0.0 } ?: return null
        val latestAt = history.latestAtMs ?: return null
        val movedAt = history.movedAtMs ?: return null
        if (paused) return null
        val fresh = nowMs - latestAt < RATE_FRESH_MS
        val moving = nowMs - movedAt <= pauseMs(history.last?.tokens ?: 0)
        return if (fresh && moving) latestRate else null
    }

    /** Measured turn average `tok/s` once at least one sample window of generation has been observed. */
    fun turnAverage(history: RateHistory): Double? =
        if (history.genMs >= SAMPLE_MS && history.genTokens > 0) {
            (history.genTokens * 1_000.0) / history.genMs.toDouble()
        } else {
            null
        }

    /** Formats a rate matching Web `formatRate`: `0`, `<0.1`, `4.2`, `42`, `120`. */
    fun formatTokenRate(rate: Double): String {
        if (rate == 0.0) return "0"
        if (!rate.isFinite() || rate < 0.0) return ""
        if (rate < 0.1) return "<0.1"
        return if (rate >= 100.0) {
            String.format(Locale.US, "%.0f", rate)
        } else {
            String.format(Locale.US, "%.1f", rate).removeSuffix(".0")
        }
    }

    /** Compact token count formatter (`420`, `1.2k`, `25k`, `1.4M`) matching Web `formatTokens`. */
    fun formatCompactTokenCount(tokens: Int): String {
        val n = tokens.coerceAtLeast(0)
        return when {
            n < 1_000 -> n.toString()
            n < 100_000 -> "${String.format(Locale.US, "%.1f", n / 1_000.0).removeSuffix(".0")}k"
            n < 1_000_000 -> String.format(Locale.US, "%.0fk", n / 1_000.0)
            else -> {
                val formatted = String.format(Locale.US, "%.1f", n / 1_000_000.0).removeSuffix(".0")
                "${formatted}M"
            }
        }
    }

    private fun sampleWeightedAverage(samples: List<RateSample>): Double? {
        if (samples.isEmpty()) return null
        var weightedSum = 0.0
        var weightTotal = 0.0
        var prevDuration = 0L
        for (sample in samples) {
            if (!sample.rate.isFinite() || sample.rate <= 0.0) continue
            val delta = sample.durationMs - prevDuration
            val weight = if (delta > 0L) delta.toDouble() else 1.0
            weightedSum += sample.rate * weight
            weightTotal += weight
            prevDuration = sample.durationMs
        }
        return if (weightTotal > 0.0) weightedSum / weightTotal else null
    }

    private fun parseIsoMs(ts: String?): Long? {
        if (ts.isNullOrBlank() || ts == "0001-01-01T00:00:00Z") return null
        return runCatching { Instant.parse(ts).toEpochMilli() }.getOrNull()
    }

    private fun isTurnStartUserItem(item: Item): Boolean =
        item.wake == true || (item.role == "user" && item.queued != true && item.kind != "tool_result")

    private fun isInterruptNotice(item: Item): Boolean {
        if (item.kind != "notice") return false
        val t = item.text?.trim().orEmpty()
        return t.contains("interrupted", ignoreCase = true) || t.contains("stopped", ignoreCase = true)
    }

    /**
     * Summarizes latest-turn and recent-turn `tok/s` from loaded transcript [items] and optional
     * [recordedTurnDurationsSeconds] (keyed by the turn's user item id).
     */
    fun summarizeTranscriptTurnSpeed(
        items: List<Item>,
        recordedTurnDurationsSeconds: Map<String, Long> = emptyMap(),
    ): TranscriptTurnSpeedSummary? {
        if (items.isEmpty()) return null
        val ordered = items.withIndex()
            .sortedWith(compareBy<IndexedValue<Item>> { it.value.seq }.thenBy { it.index })
            .map { it.value }

        data class TurnBucket(
            val userIds: MutableList<String> = mutableListOf(),
            var startMs: Long? = null,
            val body: MutableList<Item> = mutableListOf(),
        )

        val turns = mutableListOf<TurnBucket>()
        var current: TurnBucket? = null
        for (item in ordered) {
            if (isTurnStartUserItem(item)) {
                val prev = current
                if (prev != null && prev.body.isEmpty() && item.wake != true) {
                    prev.userIds += item.id
                    if (prev.startMs == null) prev.startMs = parseIsoMs(item.ts)
                } else {
                    current = TurnBucket(
                        userIds = mutableListOf(item.id),
                        startMs = parseIsoMs(item.ts),
                    ).also { turns += it }
                }
            } else {
                current?.body?.add(item)
            }
        }

        var timedOutput = 0L
        var totalElapsedMs = 0L
        var peak = 0.0
        val samples = mutableListOf<RateSample>()
        val points = mutableListOf<TurnSpeedPoint>()
        var latestStartMs: Long? = null
        var latestRate = 0.0
        var latestOutput = 0
        var latestDurationMs = 0L

        for (turn in turns) {
            if (turn.body.isEmpty()) continue
            var output = 0L
            var explicitDurationMs: Long? = null
            var endMs: Long? = null
            var missingTime = false

            for (item in turn.body) {
                if (item.wake == true) continue
                if (item.kind == "turn_duration") {
                    val d = item.turnDuration?.durationMs
                    if (d != null && d > 0L) explicitDurationMs = maxOf(explicitDurationMs ?: 0L, d)
                }
                for (u in item.usage) {
                    if (!u.report && u.output > 0L) output += u.output
                }
                for (u in item.fold?.usage.orEmpty()) {
                    if (!u.report && u.output > 0L) output += u.output
                }
                if (item.kind == "notice" && !isInterruptNotice(item)) continue
                if (item.kind == "turn_duration") continue
                val at = parseIsoMs(item.ts)
                val until = parseIsoMs(item.fold?.until)
                val itemEnd = when {
                    until != null && (at == null || until > at) -> until
                    else -> at
                }
                val start = turn.startMs
                if (itemEnd == null || (start != null && itemEnd < start)) {
                    missingTime = true
                } else if (endMs == null || itemEnd > endMs) {
                    endMs = itemEnd
                }
            }

            if (output <= 0L) continue
            val recordedMs = turn.userIds.firstNotNullOfOrNull { id ->
                recordedTurnDurationsSeconds[id]?.takeIf { it > 0L }?.times(1_000L)
            }
            val timestampDurationMs = if (!missingTime && turn.startMs != null && endMs != null && endMs > turn.startMs!!) {
                endMs - turn.startMs!!
            } else {
                null
            }
            val durationMs = explicitDurationMs ?: timestampDurationMs ?: recordedMs ?: continue
            if (durationMs <= 0L) continue
            val rate = (output * 1_000.0) / durationMs.toDouble()
            if (!rate.isFinite() || rate <= 0.0) continue

            val clampedOutput = output.coerceAtMost(Int.MAX_VALUE.toLong()).toInt()
            timedOutput += output
            totalElapsedMs += durationMs
            peak = maxOf(peak, rate)
            samples += RateSample(durationMs = totalElapsedMs, rate = rate)
            points += TurnSpeedPoint(
                turnNumber = points.size + 1,
                rate = rate,
                outputTokens = clampedOutput,
                durationMs = durationMs,
            )
            latestStartMs = turn.startMs
            latestRate = rate
            latestOutput = clampedOutput
            latestDurationMs = durationMs
        }

        if (points.isEmpty() || latestRate <= 0.0) return null
        val avg = if (totalElapsedMs > 0L) (timedOutput * 1_000.0) / totalElapsedMs.toDouble() else latestRate
        return TranscriptTurnSpeedSummary(
            startMs = latestStartMs,
            rate = latestRate,
            average = avg.takeIf { it.isFinite() && it > 0.0 },
            peak = peak,
            outputTokens = latestOutput,
            durationMs = latestDurationMs,
            samples = samples.takeLast(MAX_SAMPLES),
            recentTurns = points.takeLast(MAX_RECENT_TURNS),
        )
    }

    /**
     * Resolves the speed pill & detail sheet state for a session:
     * - While [working]: returns live measured streaming speed (`live = true`) once measured; returns null before a
     *   measurement exists so no placeholder or stale rate flickers during the start of a turn.
     * - While idle (`!working`): returns the settled latest-turn speed (`live = false`) from in-memory [history] or
     *   transcript [items] fallback.
     */
    fun resolveSpeedBreakdown(
        history: RateHistory,
        live: SessionLive?,
        working: Boolean,
        paused: Boolean = false,
        offline: Boolean = false,
        nowMs: Long,
        elapsedSeconds: Long? = null,
        items: List<Item> = emptyList(),
        recordedTurnDurationsSeconds: Map<String, Long> = emptyMap(),
    ): SpeedBreakdown? {
        if (offline) return null
        val transcript = summarizeTranscriptTurnSpeed(items, recordedTurnDurationsSeconds)
        if (working) {
            val isPaused = paused || live?.paused == true
            val currentRate = shownRate(history, nowMs, isPaused) ?: return null
            val avg = turnAverage(history) ?: sampleWeightedAverage(history.samples) ?: currentRate
            val output = live?.tokensDown?.takeIf { it > 0 }
                ?: history.last?.tokens?.takeIf { it > 0 }
                ?: history.genTokens
            val elapsed = elapsedSeconds?.takeIf { it >= 0L } ?: live?.elapsedSeconds?.toLong()?.takeIf { it >= 0L }
            return SpeedBreakdown(
                rate = currentRate,
                average = avg,
                peak = history.peak.takeIf { it > 0.0 } ?: currentRate,
                outputTokens = output,
                elapsedSeconds = elapsed,
                samples = history.samples,
                recentTurns = transcript?.recentTurns.orEmpty(),
                live = true,
            )
        }

        val streamRate = history.latestRate?.takeIf { it.isFinite() && it > 0.0 }
            ?: turnAverage(history)?.takeIf { it.isFinite() && it > 0.0 }
        val historyTurnMs = parseIsoMs(history.turn)
        val transcriptNewer = transcript != null &&
            transcript.startMs != null &&
            historyTurnMs != null &&
            transcript.startMs > historyTurnMs + 5_000L

        if (streamRate != null && !transcriptNewer) {
            val output = live?.tokensDown?.takeIf { it > 0 }
                ?: history.last?.tokens?.takeIf { it > 0 }
                ?: transcript?.outputTokens
                ?: history.genTokens
            val avg = turnAverage(history)
                ?: sampleWeightedAverage(history.samples)
                ?: transcript?.average
                ?: streamRate
            val elapsed = elapsedSeconds?.takeIf { it > 0L }
                ?: live?.elapsedSeconds?.toLong()?.takeIf { it > 0L }
                ?: transcript?.let { (it.durationMs / 1_000L).coerceAtLeast(1L) }
            return SpeedBreakdown(
                rate = streamRate,
                average = avg,
                peak = maxOf(history.peak, streamRate),
                outputTokens = output,
                elapsedSeconds = elapsed,
                samples = history.samples,
                recentTurns = transcript?.recentTurns.orEmpty(),
                live = false,
            )
        }

        if (transcript != null) {
            val mergedSamples = history.samples.ifEmpty { transcript.samples }
            val mergedPeak = maxOf(history.peak, transcript.peak)
            return SpeedBreakdown(
                rate = transcript.rate,
                average = transcript.average,
                peak = mergedPeak.takeIf { it > 0.0 },
                outputTokens = transcript.outputTokens,
                elapsedSeconds = (transcript.durationMs / 1_000L).coerceAtLeast(1L),
                samples = mergedSamples,
                recentTurns = transcript.recentTurns,
                live = false,
            )
        }

        return null
    }
}

/** Process-wide bounded LRU cache of per-session streaming [TokenRate.RateHistory], surviving screen switches. */
object SessionTokenRateCache {
    private const val MAX_CACHED = 20
    private val lock = Any()
    private val map = object : LinkedHashMap<SessionKey, TokenRate.RateHistory>(MAX_CACHED, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<SessionKey, TokenRate.RateHistory>?): Boolean =
            size > MAX_CACHED
    }

    fun load(key: SessionKey): TokenRate.RateHistory? = synchronized(lock) { map[key] }

    fun save(key: SessionKey, history: TokenRate.RateHistory) {
        if (history.samples.isEmpty()) return
        synchronized(lock) { map[key] = history }
    }

    fun clear() = synchronized(lock) { map.clear() }
}
