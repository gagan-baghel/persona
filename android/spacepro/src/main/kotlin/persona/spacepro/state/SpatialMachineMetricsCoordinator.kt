package persona.spacepro.state

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.Machine
import persona.core.contracts.MachineMetrics
import persona.core.contracts.MachineProblem
import persona.core.contracts.MachineProblemKind
import persona.core.contracts.MachineProblemSeverity
import persona.core.contracts.MachineUsageCard
import persona.core.contracts.MetricPoint
import persona.core.contracts.MetricRange
import persona.core.contracts.MetricSample
import persona.core.contracts.UsageTokens
import persona.core.contracts.api.MachineMetricsApi
import persona.core.contracts.api.MetricsUnavailable
import persona.core.demo.DemoHub
import persona.core.hub.HttpMachineMetricsApi
import persona.core.hub.OkHttpHubConnection
import java.time.Instant
import java.util.Locale
import kotlin.math.roundToInt
import kotlin.math.sin

/** Per-machine expanded telemetry history state (`1h` / `6h` / `24h`). */
data class SpatialMachineHistoryState(
    val selectedRange: MetricRange = MetricRange.Hour,
    val points: List<MetricPoint> = emptyList(),
    val loading: Boolean = false,
    val unsupported: Boolean = false,
    val error: String? = null,
)

/** Spatial telemetry state hydrated alongside Hub parity snapshots and on-demand history drills. */
data class SpatialMachineTelemetryState(
    val hubGeneration: Long = 0L,
    val historyByMachine: Map<String, SpatialMachineHistoryState> = emptyMap(),
    val metricsUnsupported: Boolean = false,
)

/** Accessible summary of a normalized CPU sparkline series (`0f..1f` points with `null` gaps). */
data class CpuTrendSummary(
    val latestPercent: Int,
    val minPercent: Int,
    val maxPercent: Int,
    val gapCount: Int,
)

/**
 * Pure Kotlin projections and Demo fixtures for Wave 18 Overview Glance v2 & Machines telemetry.
 * Strictly consumes canonical [MachineMetrics], [MetricSample], [MetricPoint], and [MachineProblem] contracts.
 */
object SpatialMachineTelemetryModel {
    const val MAX_SPARKLINE_POINTS = 28

    /**
     * Computes exact latest, min, max CPU percentages and contiguous monitoring gap runs directly from
     * the complete undownsampled [Double] [points] history (matching [cpuPercent] rounding without Float loss).
     */
    fun summarizeCpuHistoryPoints(points: List<MetricPoint>): CpuTrendSummary? {
        if (points.isEmpty()) return null
        var minPct = 100
        var maxPct = 0
        var latestPct: Int? = null
        var gapCount = 0
        var inGap = false
        var seenPoint = false
        for (pt in points) {
            val cpu = if (pt.gap) null else pt.cpu?.takeIf(Double::isFinite)
            if (cpu == null) {
                if (seenPoint && !inGap) {
                    inGap = true
                }
            } else {
                if (inGap) {
                    gapCount += 1
                    inGap = false
                }
                seenPoint = true
                val pct = cpu.roundToInt().coerceIn(0, 100)
                if (pct < minPct) minPct = pct
                if (pct > maxPct) maxPct = pct
                latestPct = pct
            }
        }
        val latest = latestPct ?: return null
        return CpuTrendSummary(
            latestPercent = latest,
            minPercent = minPct,
            maxPercent = maxPct,
            gapCount = gapCount,
        )
    }

    /** Computes latest/min/max CPU percentages and contiguous monitoring gap runs for screen-reader summaries. */
    fun summarizeCpuTrend(values: List<Float?>): CpuTrendSummary? {
        var minPct = 100
        var maxPct = 0
        var latestPct: Int? = null
        var gapCount = 0
        var inGap = false
        var seenPoint = false
        for (v in values) {
            if (v == null || !v.isFinite()) {
                if (seenPoint && !inGap) {
                    inGap = true
                }
            } else {
                if (inGap) {
                    gapCount += 1
                    inGap = false
                }
                seenPoint = true
                val pct = (v.coerceIn(0f, 1f) * 100f).roundToInt().coerceIn(0, 100)
                if (pct < minPct) minPct = pct
                if (pct > maxPct) maxPct = pct
                latestPct = pct
            }
        }
        val latest = latestPct ?: return null
        return CpuTrendSummary(
            latestPercent = latest,
            minPercent = minPct,
            maxPercent = maxPct,
            gapCount = gapCount,
        )
    }

    /**
     * Unified presentation state for a machine's CPU history range. History availability ([hasValidHistory])
     * and the accessible [summary] are derived from the full undownsampled samples independently of sparkline
     * bucket downsampling, so dense intermittent monitoring gaps never collapse valid history into
     * "Metrics unavailable".
     */
    data class CpuHistoryPresentation(
        val summary: CpuTrendSummary?,
        val sparkValues: List<Float?>,
    ) {
        val nonGapSparkPointCount: Int get() = sparkValues.count { it != null }
        val hasSparkline: Boolean get() = nonGapSparkPointCount >= 2
        val hasValidHistory: Boolean get() = summary != null
    }

    fun buildCpuHistoryPresentation(
        points: List<MetricPoint>,
        maxPoints: Int = MAX_SPARKLINE_POINTS,
    ): CpuHistoryPresentation = CpuHistoryPresentation(
        summary = summarizeCpuHistoryPoints(points),
        sparkValues = cpuSparklineValues(points, maxPoints = maxPoints),
    )

    fun cpuPercent(sample: MetricSample?): Int? {
        val raw = sample?.cpu ?: return null
        if (!raw.isFinite()) return null
        return raw.roundToInt().coerceIn(0, 100)
    }

    fun memoryPercent(sample: MetricSample?): Int? =
        ratioPercent(sample?.memUsed, sample?.memTotal)

    fun diskPercent(sample: MetricSample?): Int? =
        ratioPercent(sample?.diskUsed, sample?.diskTotal)

    fun swapPercent(sample: MetricSample?): Int? =
        ratioPercent(sample?.swapUsed, sample?.swapTotal)

    fun batteryPercent(sample: MetricSample?): Int? {
        val raw = sample?.batteryPercent ?: return null
        if (!raw.isFinite()) return null
        return raw.roundToInt().coerceIn(0, 100)
    }

    fun tempCelsius(sample: MetricSample?): Int? {
        val raw = sample?.tempC ?: return null
        if (!raw.isFinite() || raw < -40.0 || raw > 150.0) return null
        return raw.roundToInt()
    }

    fun loadAverage(sample: MetricSample?): Double? {
        val raw = sample?.load ?: return null
        if (!raw.isFinite() || raw < 0.0) return null
        return raw
    }

    /** Active known problems ordered Critical-first; ignores unknown future kinds/severities per wire contract. */
    fun activeProblems(sample: MetricSample?): List<MachineProblem> =
        sample?.problems.orEmpty()
            .filter { it.kind != MachineProblemKind.Unknown && it.severity != MachineProblemSeverity.Unknown }
            .sortedWith(
                compareBy<MachineProblem>(
                    { if (it.severity == MachineProblemSeverity.Critical) 0 else 1 },
                    { it.kind.ordinal },
                ),
            )

    fun highestProblemSeverity(sample: MetricSample?): MachineProblemSeverity? =
        activeProblems(sample).firstOrNull()?.severity

    /**
     * Extracts a bounded normalized CPU series (`0f..1f`) for Cloud Crystal sparklines, preserving monitoring
     * outage gaps as `null` entries per `docs/protocol/protocol.md` so rendered paths break across outages.
     */
    fun cpuSparklineValues(
        points: List<MetricPoint>,
        maxPoints: Int = MAX_SPARKLINE_POINTS,
    ): List<Float?> {
        if (points.isEmpty() || maxPoints <= 0) return emptyList()
        val raw: List<Float?> = points.map { pt ->
            if (pt.gap) {
                null
            } else {
                val cpu = pt.cpu
                if (cpu == null || !cpu.isFinite()) null else (cpu / 100.0).coerceIn(0.0, 1.0).toFloat()
            }
        }
        if (raw.none { it != null }) return emptyList()
        if (raw.size <= maxPoints) return raw
        val bucketCount = maxPoints.coerceAtLeast(1)
        val result = List(bucketCount) { idx ->
            val start = (idx * raw.size) / bucketCount
            val end = (((idx + 1) * raw.size) / bucketCount).coerceAtLeast(start + 1).coerceAtMost(raw.size)
            val slice = raw.subList(start, end)
            if (slice.any { it == null }) {
                null
            } else {
                slice[slice.size / 2]
            }
        }
        return if (result.none { it != null }) emptyList() else result
    }

    /** Monotonically merges two point series for the same range by trailing sample timestamp `t`. */
    fun mergeFreshPoints(
        existing: List<MetricPoint>,
        incoming: List<MetricPoint>,
    ): List<MetricPoint> {
        if (incoming.isEmpty()) return existing
        if (existing.isEmpty()) return incoming
        val existingT = existing.lastOrNull()?.t ?: Long.MIN_VALUE
        val incomingT = incoming.lastOrNull()?.t ?: Long.MIN_VALUE
        return if (incomingT >= existingT) incoming else existing
    }

    /**
     * Returns true iff both point series are non-empty and [incoming]'s trailing timestamp `t` is
     * strictly newer than [existing]'s (never resurrecting an authoritatively cleared empty series).
     */
    fun hasStrictlyFresherPoints(
        existing: List<MetricPoint>,
        incoming: List<MetricPoint>,
    ): Boolean {
        if (existing.isEmpty() || incoming.isEmpty()) return false
        val existingT = existing.lastOrNull()?.t ?: return false
        val incomingT = incoming.lastOrNull()?.t ?: return false
        return incomingT > existingT
    }

    /**
     * Merges [incoming] metrics with [existing] monotonically by sample timestamp `t` so a delayed
     * dashboard refresh never regresses a newer history result (and vice versa).
     */
    fun mergeFreshMetrics(
        existing: MachineMetrics?,
        incoming: MachineMetrics,
        incomingPointsAreHour: Boolean,
        authoritativeDashboard: Boolean = false,
    ): MachineMetrics {
        if (existing == null) {
            return if (incomingPointsAreHour) incoming else incoming.copy(points = emptyList())
        }
        val existingT = existing.latest?.t ?: Long.MIN_VALUE
        val incomingT = incoming.latest?.t ?: Long.MIN_VALUE
        val incomingIsFresher = incoming.latest != null && incomingT >= existingT
        val mergedLatest = when {
            authoritativeDashboard && incoming.latest == null -> null
            incomingIsFresher -> incoming.latest
            else -> existing.latest ?: incoming.latest
        }
        val mergedUsage = when {
            incoming.usage != null && (existing.usage == null || incomingIsFresher || incoming.latest == null) -> incoming.usage
            else -> existing.usage ?: incoming.usage
        }
        val mergedPoints = when {
            authoritativeDashboard && incomingPointsAreHour && incoming.points.isEmpty() -> emptyList()
            incomingPointsAreHour && incoming.points.isNotEmpty() -> mergeFreshPoints(existing.points, incoming.points)
            else -> existing.points
        }
        return existing.copy(
            online = incoming.online,
            latest = mergedLatest,
            points = mergedPoints,
            usage = mergedUsage,
        )
    }

    /** Keeps whichever [MetricSample] has the newer (or equal) epoch timestamp `t`. */
    fun mergeFreshLoad(existing: MetricSample?, incoming: MetricSample): MetricSample =
        if (existing == null || incoming.t >= existing.t) incoming else existing

    /** Formats a finite non-negative byte count compactly (e.g. `18.0 GB`, `420 MB`). */
    fun formatBytes(bytes: Long?): String? {
        if (bytes == null || bytes < 0L) return null
        val kb = 1024.0
        val mb = kb * 1024.0
        val gb = mb * 1024.0
        val tb = gb * 1024.0
        return when {
            bytes >= tb -> String.format(Locale.US, "%.1f TB", bytes / tb)
            bytes >= gb -> String.format(Locale.US, "%.1f GB", bytes / gb)
            bytes >= mb -> String.format(Locale.US, "%.0f MB", bytes / mb)
            bytes >= kb -> String.format(Locale.US, "%.0f KB", bytes / kb)
            else -> "$bytes B"
        }
    }

    /** Formats a finite non-negative byte/sec throughput compactly (e.g. `4.2 MB/s`, `180 KB/s`). */
    fun formatByteRate(bytesPerSec: Double?): String? {
        if (bytesPerSec == null || !bytesPerSec.isFinite() || bytesPerSec < 0.0) return null
        val kb = 1024.0
        val mb = kb * 1024.0
        val gb = mb * 1024.0
        return when {
            bytesPerSec >= gb -> String.format(Locale.US, "%.1f GB/s", bytesPerSec / gb)
            bytesPerSec >= mb -> String.format(Locale.US, "%.1f MB/s", bytesPerSec / mb)
            bytesPerSec >= kb -> String.format(Locale.US, "%.0f KB/s", bytesPerSec / kb)
            else -> "${bytesPerSec.roundToInt()} B/s"
        }
    }

    /** Deterministic offline Demo telemetry fixtures for rich Light & Dark Cloud Crystal preview. */
    fun demoMetrics(machines: List<Machine>, now: Instant = Instant.now()): Map<String, MachineMetrics> {
        val onlineMachines = machines.filter { it.online }
        return onlineMachines.mapIndexed { index, machine ->
            val primary = index == 0
            val diskTotal = if (primary) 1000L * 1024L * 1024L * 1024L else 512L * 1024L * 1024L * 1024L
            val diskUsed = if (primary) 540L * 1024L * 1024L * 1024L else 451L * 1024L * 1024L * 1024L
            val problems = if (primary) {
                emptyList()
            } else {
                listOf(
                    MachineProblem(
                        kind = MachineProblemKind.Disk,
                        severity = MachineProblemSeverity.Warning,
                        used = diskUsed,
                        limit = diskTotal,
                        mount = "/workspace",
                        holds = listOf("workspace"),
                    ),
                )
            }
            val sample = MetricSample(
                t = now.epochSecond,
                cpu = if (primary) 34.0 else 78.0,
                load = if (primary) 2.4 else 6.1,
                memUsed = if (primary) 18L * 1024L * 1024L * 1024L else 25L * 1024L * 1024L * 1024L,
                memTotal = 32L * 1024L * 1024L * 1024L,
                diskUsed = diskUsed,
                diskTotal = diskTotal,
                netRx = if (primary) 2_450_000.0 else 920_000.0,
                netTx = if (primary) 640_000.0 else 1_850_000.0,
                tempC = if (primary) 52.0 else 71.0,
                problems = problems.takeIf { it.isNotEmpty() },
            )
            val points = demoHistoryPoints(primary = primary, range = MetricRange.Hour, now = now)
            val usage = MachineUsageCard(
                today = UsageTokens(
                    input = if (primary) 220_000L else 140_000L,
                    cacheRead = if (primary) 980_000L else 510_000L,
                    output = if (primary) 96_000L else 64_000L,
                    requests = if (primary) 142L else 88L,
                ),
                perMinute = if (primary) 18_400L else 11_200L,
            )
            machine.id to MachineMetrics(
                machineId = machine.id,
                online = true,
                latest = sample,
                points = points,
                usage = usage,
            )
        }.toMap()
    }

    fun demoHistoryPoints(
        primary: Boolean,
        range: MetricRange,
        now: Instant = Instant.now(),
    ): List<MetricPoint> {
        val count = 24
        val stepSec = (range.seconds / count).coerceAtLeast(10L)
        val baseCpu = if (primary) 32.0 else 72.0
        val amp = if (primary) 14.0 else 18.0
        val phase = when (range) {
            MetricRange.Hour -> 0.0
            MetricRange.SixHours -> 1.1
            MetricRange.Day -> 2.3
        }
        return List(count) { idx ->
            val t = now.epochSecond - ((count - 1 - idx) * stepSec)
            val wave = sin(idx * 0.45 + phase) * amp + (idx % 3) * 2.5
            MetricPoint(
                t = t,
                cpu = (baseCpu + wave).coerceIn(5.0, 98.0),
                load = ((baseCpu + wave) / 14.0).coerceAtLeast(0.4),
            )
        }
    }

    private fun ratioPercent(used: Long?, total: Long?): Int? {
        if (used == null || total == null || total <= 0L || used < 0L) return null
        return ((used * 100.0) / total).roundToInt().coerceIn(0, 100)
    }
}

/**
 * Coordinates on-demand machine telemetry history queries (`1h` / `6h` / `24h`) with strict hub-generation
 * fencing, per-machine request superseding, graceful 404 (`MetricsUnavailable`) handling, and Demo parity.
 */
internal class SpatialMachineMetricsCoordinator(
    private val hubStorageLock: Any,
    private val state: MutableStateFlow<SpatialUiState>,
    private val defaultScope: CoroutineScope,
    private val currentGenLocked: () -> Long,
    private val activeScopeLocked: () -> CoroutineScope?,
    private val activeLiveConnectionLocked: () -> OkHttpHubConnection?,
    private val activeDemoHubLocked: () -> DemoHub?,
    private val activeTokenLocked: () -> String?,
    private val activeHubUrlLocked: () -> String?,
    private val isCurrentHubGen: (Long) -> Boolean,
    private val isCurrentLiveConnection: (Long, OkHttpHubConnection) -> Boolean,
    private val onResetDashboardMetricsCacheLocked: () -> Unit = {},
) {
    internal var metricsApiOverride: MachineMetricsApi? = null

    private val historyJobsByMachine = HashMap<String, Job>()
    /** Reserved seq per machine from lock acquisition until completion so concurrent automatic refreshes coalesce atomically. */
    private val historyInFlightSeqByMachine = HashMap<String, Long>()
    private val historySeqByMachine = HashMap<String, Long>()
    private val historyOrderSeqByMachine = HashMap<String, Long>()
    private val historyRangeByMachine = HashMap<String, MetricRange>()
    /** Active mounted & expanded telemetry trend consumers per machine; guarded by [hubStorageLock]. */
    private val visibleHistoryConsumersByMachine = HashMap<String, MutableSet<Long>>()
    private var nextHistoryConsumerId: Long = 0L
    /** Request-start order seq of the newest authoritative 1h series (dashboard or 1h history) applied per machine. */
    private val latestAppliedHourOrderSeqByMachine = HashMap<String, Long>()
    /** Request-start order seq of the newest authoritative sample (`latest`/loads) applied per machine. */
    private val latestAppliedSampleOrderSeqByMachine = HashMap<String, Long>()
    /** Request-start order seq of the newest authoritative daily `usage` card applied per machine. */
    private val latestAppliedUsageOrderSeqByMachine = HashMap<String, Long>()
    /** Request-start order seq of the newest telemetry presence (dashboard, 1h, 6h, or 24h) applied per machine. */
    private val latestAppliedPresenceOrderSeqByMachine = HashMap<String, Long>()
    /**
     * Order seq of an authoritative empty-1h dashboard whose sparkline clear was deferred ONLY because
     * a newer 1h history request was in flight. Applied if that 1h load fails or is superseded by 6h/24h.
     */
    private val pendingEmptyHourClearOrderSeqByMachine = HashMap<String, Long>()
    /**
     * Order seq of an authoritative dashboard omission that was deferred ONLY because a newer history
     * request (any range) was in flight for that machine. Applied if that history request later fails.
     */
    private val pendingOmissionOrderSeqByMachine = HashMap<String, Long>()
    /** Globally monotonic across clears/recoveries so no stale non-cooperative history job can reuse a sequence number. */
    private var nextHistorySeq: Long = 0L
    /** Globally monotonic telemetry request ordering counter shared with dashboard parity refreshes under [hubStorageLock]. */
    private var nextTelemetryOrderSeq: Long = 0L
    /** Order seq of the newest successful telemetry response (dashboard or any history range) in this hub generation. */
    private var latestAnySuccessTelemetryOrderSeq: Long = 0L
    /**
     * Order seq of an authoritative dashboard `MetricsUnavailable` (404) suppressed ONLY because newer history
     * request(s) were in flight. Applied once all newer history requests fail without any telemetry success.
     */
    private var pendingGlobalUnsupportedOrderSeq: Long? = null

    /** Allocates a monotonic telemetry request order sequence number. Caller MUST hold [hubStorageLock]. */
    fun nextTelemetryOrderSeqLocked(): Long {
        nextTelemetryOrderSeq += 1L
        return nextTelemetryOrderSeq
    }

    /** Returns true iff no newer telemetry request succeeded or is in flight after [dashboardOrderSeq]. Caller MUST hold [hubStorageLock]. */
    fun canApplyGlobalMetricsUnsupportedLocked(dashboardOrderSeq: Long): Boolean =
        dashboardOrderSeq >= latestAnySuccessTelemetryOrderSeq &&
            historyOrderSeqByMachine.values.none { it > dashboardOrderSeq }

    /**
     * Records an authoritative dashboard 404 deferred solely due to newer in-flight history request(s).
     * Caller MUST hold [hubStorageLock].
     */
    fun deferGlobalMetricsUnsupportedLocked(dashboardOrderSeq: Long) {
        if (dashboardOrderSeq >= latestAnySuccessTelemetryOrderSeq &&
            historyOrderSeqByMachine.values.any { it > dashboardOrderSeq }
        ) {
            val prev = pendingGlobalUnsupportedOrderSeq ?: 0L
            if (dashboardOrderSeq >= prev) {
                pendingGlobalUnsupportedOrderSeq = dashboardOrderSeq
            }
        }
    }

    /** Returns true iff no newer authoritative 1h series has already applied for [machineId]. Caller MUST hold [hubStorageLock]. */
    fun canApplyDashboardHourForMachineLocked(machineId: String, dashboardOrderSeq: Long): Boolean =
        dashboardOrderSeq >= (latestAppliedHourOrderSeqByMachine[machineId] ?: 0L)

    /** Returns true iff no newer authoritative sample (`latest`/loads) has already applied for [machineId]. Caller MUST hold [hubStorageLock]. */
    fun canApplyDashboardSampleForMachineLocked(machineId: String, dashboardOrderSeq: Long): Boolean =
        dashboardOrderSeq >= (latestAppliedSampleOrderSeqByMachine[machineId] ?: 0L)

    /** Returns true iff no newer authoritative daily `usage` card has already applied for [machineId]. Caller MUST hold [hubStorageLock]. */
    fun canApplyDashboardUsageForMachineLocked(machineId: String, dashboardOrderSeq: Long): Boolean =
        dashboardOrderSeq >= (latestAppliedUsageOrderSeqByMachine[machineId] ?: 0L)

    /** Returns true iff no newer telemetry presence (1h, 6h, or 24h) has already applied for [machineId]. Caller MUST hold [hubStorageLock]. */
    fun canOmitMachineInDashboardLocked(machineId: String, dashboardOrderSeq: Long): Boolean =
        dashboardOrderSeq >= (latestAppliedPresenceOrderSeqByMachine[machineId] ?: 0L) &&
            dashboardOrderSeq >= (latestAppliedSampleOrderSeqByMachine[machineId] ?: 0L) &&
            dashboardOrderSeq >= (latestAppliedHourOrderSeqByMachine[machineId] ?: 0L) &&
            dashboardOrderSeq >= (latestAppliedUsageOrderSeqByMachine[machineId] ?: 0L) &&
            !hasNewerInFlightHistoryForMachineLocked(machineId, dashboardOrderSeq)

    /** Returns true iff an in-flight history request (any range) started AFTER [dashboardOrderSeq] is active for [machineId]. Caller MUST hold [hubStorageLock]. */
    fun hasNewerInFlightHistoryForMachineLocked(machineId: String, dashboardOrderSeq: Long): Boolean =
        (historyOrderSeqByMachine[machineId] ?: 0L) > dashboardOrderSeq

    /** Returns true iff an in-flight 1h history request started AFTER [dashboardOrderSeq] is active for [machineId]. Caller MUST hold [hubStorageLock]. */
    fun hasNewerInFlightHourHistoryForMachineLocked(machineId: String, dashboardOrderSeq: Long): Boolean =
        (historyOrderSeqByMachine[machineId] ?: 0L) > dashboardOrderSeq &&
            historyRangeByMachine[machineId] == MetricRange.Hour

    /** Cancels all active history loads and invalidates per-machine sequence tracking. Caller MUST hold [hubStorageLock]. */
    fun clearLocked() {
        nextHistorySeq += 1L
        historyJobsByMachine.values.forEach { it.cancel() }
        historyJobsByMachine.clear()
        historyInFlightSeqByMachine.clear()
        historySeqByMachine.clear()
        historyOrderSeqByMachine.clear()
        historyRangeByMachine.clear()
        latestAppliedHourOrderSeqByMachine.clear()
        latestAppliedSampleOrderSeqByMachine.clear()
        latestAppliedUsageOrderSeqByMachine.clear()
        latestAppliedPresenceOrderSeqByMachine.clear()
        pendingEmptyHourClearOrderSeqByMachine.clear()
        pendingOmissionOrderSeqByMachine.clear()
        visibleHistoryConsumersByMachine.clear()
        latestAnySuccessTelemetryOrderSeq = 0L
        pendingGlobalUnsupportedOrderSeq = null
    }

    /** Registers a mounted & expanded CPU history trend view so periodic parity refreshes only poll visible non-1h charts. */
    fun attachHistoryTrendConsumer(machineId: String): Long {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return 0L
        return synchronized(hubStorageLock) {
            nextHistoryConsumerId += 1L
            val id = nextHistoryConsumerId
            visibleHistoryConsumersByMachine.getOrPut(cleanId) { LinkedHashSet() }.add(id)
            id
        }
    }

    /** Unregisters a previously attached CPU history trend consumer (on collapse or leaving Machines). */
    fun detachHistoryTrendConsumer(machineId: String, consumerId: Long) {
        if (consumerId <= 0L) return
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        synchronized(hubStorageLock) {
            val consumers = visibleHistoryConsumersByMachine[cleanId] ?: return
            consumers.remove(consumerId)
            if (consumers.isEmpty()) {
                visibleHistoryConsumersByMachine.remove(cleanId)
            }
        }
    }

    /**
     * Records applied authoritative dashboard machines and (when [invalidateOmitted] is true) invalidates
     * older in-flight history loads for machines omitted from an authoritative dashboard refresh.
     * Caller MUST hold [hubStorageLock].
     */
    fun recordDashboardMetricsAppliedLocked(
        presentMachineIds: Set<String>,
        authoritativeHourIds: Set<String>,
        authoritativeSampleIds: Set<String>,
        authoritativeUsageIds: Set<String> = emptySet(),
        dashboardOrderSeq: Long,
        invalidateOmitted: Boolean,
        deferredEmptyHourClearIds: Set<String> = emptySet(),
        nonEmptyHourUpdatedIds: Set<String> = emptySet(),
        omittedKnownIds: Set<String> = emptySet(),
    ) {
        if (authoritativeHourIds.isNotEmpty() || authoritativeSampleIds.isNotEmpty() || authoritativeUsageIds.isNotEmpty() || invalidateOmitted) {
            if (dashboardOrderSeq > latestAnySuccessTelemetryOrderSeq) {
                latestAnySuccessTelemetryOrderSeq = dashboardOrderSeq
            }
            val pendingGlobal = pendingGlobalUnsupportedOrderSeq
            if (pendingGlobal != null && dashboardOrderSeq >= pendingGlobal) {
                pendingGlobalUnsupportedOrderSeq = null
            }
        }
        presentMachineIds.forEach { id ->
            val pendingOmit = pendingOmissionOrderSeqByMachine[id]
            if (pendingOmit != null && dashboardOrderSeq >= pendingOmit) {
                pendingOmissionOrderSeqByMachine.remove(id)
            }
        }
        authoritativeHourIds.forEach { id ->
            val prev = latestAppliedHourOrderSeqByMachine[id] ?: 0L
            if (dashboardOrderSeq >= prev) {
                latestAppliedHourOrderSeqByMachine[id] = dashboardOrderSeq
            }
            if (id in deferredEmptyHourClearIds) {
                val prevDeferred = pendingEmptyHourClearOrderSeqByMachine[id] ?: 0L
                if (dashboardOrderSeq >= prevDeferred) {
                    pendingEmptyHourClearOrderSeqByMachine[id] = dashboardOrderSeq
                }
            } else {
                pendingEmptyHourClearOrderSeqByMachine.remove(id)
            }
        }
        nonEmptyHourUpdatedIds.forEach { id ->
            pendingEmptyHourClearOrderSeqByMachine.remove(id)
        }
        authoritativeSampleIds.forEach { id ->
            val prev = latestAppliedSampleOrderSeqByMachine[id] ?: 0L
            if (dashboardOrderSeq >= prev) {
                latestAppliedSampleOrderSeqByMachine[id] = dashboardOrderSeq
            }
            val prevPres = latestAppliedPresenceOrderSeqByMachine[id] ?: 0L
            if (dashboardOrderSeq >= prevPres) {
                latestAppliedPresenceOrderSeqByMachine[id] = dashboardOrderSeq
            }
        }
        authoritativeUsageIds.forEach { id ->
            val prev = latestAppliedUsageOrderSeqByMachine[id] ?: 0L
            if (dashboardOrderSeq >= prev) {
                latestAppliedUsageOrderSeqByMachine[id] = dashboardOrderSeq
            }
        }
        if (!invalidateOmitted) return
        omittedKnownIds.forEach { id ->
            if (id !in presentMachineIds &&
                hasNewerInFlightHistoryForMachineLocked(id, dashboardOrderSeq) &&
                dashboardOrderSeq >= (latestAppliedPresenceOrderSeqByMachine[id] ?: 0L) &&
                dashboardOrderSeq >= (latestAppliedSampleOrderSeqByMachine[id] ?: 0L) &&
                dashboardOrderSeq >= (latestAppliedHourOrderSeqByMachine[id] ?: 0L)
            ) {
                val prevDeferredOmit = pendingOmissionOrderSeqByMachine[id] ?: 0L
                if (dashboardOrderSeq >= prevDeferredOmit) {
                    pendingOmissionOrderSeqByMachine[id] = dashboardOrderSeq
                }
            }
        }
        val toInvalidate = historySeqByMachine.keys.filter { id ->
            id !in presentMachineIds && (historyOrderSeqByMachine[id] ?: 0L) < dashboardOrderSeq
        }
        toInvalidate.forEach { id ->
            nextHistorySeq += 1L
            historyJobsByMachine.remove(id)?.cancel()
            historySeqByMachine.remove(id)
            historyOrderSeqByMachine.remove(id)
            historyRangeByMachine.remove(id)
            pendingEmptyHourClearOrderSeqByMachine.remove(id)
            pendingOmissionOrderSeqByMachine.remove(id)
        }
    }

    /**
     * Refreshes any online machine whose telemetry trend chart is currently mounted & expanded on a non-1h
     * range (`6h` or `24h`), since dashboard parity refreshes only hydrate the `1h` sparkline series.
     */
    fun refreshNonHourHistories(
        expectedHubGen: Long? = null,
        coalesceIfActive: Boolean = false,
    ) {
        val targets: List<Pair<String, MetricRange>>
        val capturedHubGen: Long
        synchronized(hubStorageLock) {
            val hubGen = currentGenLocked()
            if (expectedHubGen != null && hubGen != expectedHubGen) return
            val current = state.value
            if (current.workspaceMode == WorkspaceMode.Unpaired ||
                current.machineTelemetry.metricsUnsupported ||
                current.settingsOpen ||
                current.activeWebDestination != HubWebDestination.Machines ||
                current.forceWebParity
            ) {
                return
            }
            val isDemo = (activeDemoHubLocked() != null || current.workspaceMode == WorkspaceMode.Demo) &&
                activeLiveConnectionLocked() == null &&
                metricsApiOverride == null
            if (!isDemo && activeApiLocked(hubGen) == null) return
            capturedHubGen = hubGen
            val onlineIds = current.machines.asSequence().filter { it.online }.map { it.id }.toHashSet()
            targets = current.machineTelemetry.historyByMachine
                .asSequence()
                .filter { (machineId, hist) ->
                    machineId in onlineIds &&
                        !visibleHistoryConsumersByMachine[machineId].isNullOrEmpty() &&
                        hist.selectedRange != MetricRange.Hour &&
                        !hist.unsupported
                }
                .map { (machineId, hist) -> machineId to hist.selectedRange }
                .toList()
        }
        targets.forEach { (machineId, range) ->
            loadMachineHistory(
                machineId = machineId,
                range = range,
                expectedHubGen = capturedHubGen,
                coalesceIfActive = coalesceIfActive,
            )
        }
    }

    /** Loads metric history for [machineId] and [range], superseding any prior load for that machine unless coalesced. */
    fun loadMachineHistory(
        machineId: String,
        range: MetricRange,
        expectedHubGen: Long? = null,
        coalesceIfActive: Boolean = false,
    ) {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        val hubGen: Long
        val seq: Long
        val orderSeq: Long
        val api: MachineMetricsApi?
        val activeScope: CoroutineScope
        val demoPrimary: Boolean
        val isDemo: Boolean
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && !isCurrentHubGen(expectedHubGen)) return
            val ui = state.value
            if (ui.workspaceMode == WorkspaceMode.Unpaired) return
            if (ui.machineTelemetry.metricsUnsupported) return
            val machine = ui.machines.firstOrNull { it.id == cleanId } ?: return
            hubGen = expectedHubGen ?: currentGenLocked()
            if (coalesceIfActive) {
                val stillVisible = !ui.settingsOpen &&
                    ui.activeWebDestination == HubWebDestination.Machines &&
                    !ui.forceWebParity &&
                    machine.online &&
                    !visibleHistoryConsumersByMachine[cleanId].isNullOrEmpty()
                val currentHist = ui.machineTelemetry.historyByMachine[cleanId]
                val sameSelectedRange = currentHist != null &&
                    currentHist.selectedRange == range &&
                    !currentHist.unsupported
                if (!stillVisible || !sameSelectedRange) return
                val alreadyActiveForRange = (cleanId in historyInFlightSeqByMachine || historyJobsByMachine[cleanId]?.isActive == true) &&
                    historyRangeByMachine[cleanId] == range
                if (alreadyActiveForRange) return
            }
            historyJobsByMachine.remove(cleanId)?.cancel()
            nextHistorySeq += 1L
            seq = nextHistorySeq
            historySeqByMachine[cleanId] = seq
            orderSeq = nextTelemetryOrderSeqLocked()
            historyOrderSeqByMachine[cleanId] = orderSeq
            historyRangeByMachine[cleanId] = range
            // If switching away from an in-flight 1h request to 6h/24h, apply any deferred empty-1h dashboard
            // clear immediately so Overview Glance does not keep expired 1h sparkline points.
            val applyDeferredEmptyClearOnSwitch = if (range != MetricRange.Hour) {
                val deferredSeq = pendingEmptyHourClearOrderSeqByMachine.remove(cleanId)
                deferredSeq != null && deferredSeq >= (latestAppliedHourOrderSeqByMachine[cleanId] ?: 0L)
            } else {
                false
            }

            isDemo = (activeDemoHubLocked() != null || ui.workspaceMode == WorkspaceMode.Demo) &&
                activeLiveConnectionLocked() == null &&
                metricsApiOverride == null
            if (isDemo) {
                demoPrimary = ui.machines.filter { it.online }.firstOrNull()?.id == machine.id
                val points = SpatialMachineTelemetryModel.demoHistoryPoints(primary = demoPrimary, range = range)
                state.update { current ->
                    current.copy(
                        machineTelemetry = current.machineTelemetry.copy(
                            historyByMachine = current.machineTelemetry.historyByMachine + (
                                cleanId to SpatialMachineHistoryState(
                                    selectedRange = range,
                                    points = points,
                                    loading = false,
                                    unsupported = false,
                                    error = null,
                                )
                                ),
                        ),
                    )
                }
                return
            }

            api = activeApiLocked(hubGen) ?: run {
                historyOrderSeqByMachine.remove(cleanId)
                historyRangeByMachine.remove(cleanId)
                state.update { current ->
                    val updatedParityMetrics = if (applyDeferredEmptyClearOnSwitch) {
                        current.hubParity.machineMetrics[cleanId]?.let {
                            current.hubParity.machineMetrics + (cleanId to it.copy(points = emptyList()))
                        } ?: current.hubParity.machineMetrics
                    } else {
                        current.hubParity.machineMetrics
                    }
                    current.copy(
                        hubParity = current.hubParity.copy(machineMetrics = updatedParityMetrics),
                        machineTelemetry = current.machineTelemetry.copy(
                            historyByMachine = current.machineTelemetry.historyByMachine + (
                                cleanId to SpatialMachineHistoryState(
                                    selectedRange = range,
                                    points = emptyList(),
                                    loading = false,
                                    unsupported = true,
                                    error = null,
                                )
                                ),
                        ),
                    )
                }
                return
            }
            historyInFlightSeqByMachine[cleanId] = seq
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { current ->
                val prev = current.machineTelemetry.historyByMachine[cleanId]
                val sameRangePoints = if (prev != null && prev.selectedRange == range && !prev.unsupported) {
                    prev.points
                } else if (range == MetricRange.Hour) {
                    current.hubParity.machineMetrics[cleanId]?.points.orEmpty()
                } else {
                    emptyList()
                }
                val updatedParityMetrics = if (applyDeferredEmptyClearOnSwitch) {
                    current.hubParity.machineMetrics[cleanId]?.let {
                        current.hubParity.machineMetrics + (cleanId to it.copy(points = emptyList()))
                    } ?: current.hubParity.machineMetrics
                } else {
                    current.hubParity.machineMetrics
                }
                current.copy(
                    hubParity = current.hubParity.copy(machineMetrics = updatedParityMetrics),
                    machineTelemetry = current.machineTelemetry.copy(
                        historyByMachine = current.machineTelemetry.historyByMachine + (
                            cleanId to SpatialMachineHistoryState(
                                selectedRange = range,
                                points = sameRangePoints,
                                loading = true,
                                unsupported = false,
                                error = null,
                            )
                            ),
                    ),
                )
            }
        }
        val liveApi = api ?: return
        val job = activeScope.launch(start = CoroutineStart.LAZY) {
            try {
                val outcome = runCatching { liveApi.history(cleanId, range) }
                val err = outcome.exceptionOrNull()
                if (err is CancellationException) throw err
                synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) ||
                        historySeqByMachine[cleanId] != seq ||
                        state.value.machineTelemetry.metricsUnsupported
                    ) return@launch
                    historyJobsByMachine.remove(cleanId)
                    historyInFlightSeqByMachine.remove(cleanId)
                    historyOrderSeqByMachine.remove(cleanId)
                    historyRangeByMachine.remove(cleanId)
                val hourFresher = orderSeq >= (latestAppliedHourOrderSeqByMachine[cleanId] ?: 0L)
                val sampleFresher = orderSeq >= (latestAppliedSampleOrderSeqByMachine[cleanId] ?: 0L)
                val usageFresher = orderSeq >= (latestAppliedUsageOrderSeqByMachine[cleanId] ?: 0L)
                var applyDeferredEmptyHourClear = false
                var applyDeferredOmission = false
                var applyDeferredGlobalUnsupported = false
                if (outcome.isSuccess) {
                    val fetchedMetrics = outcome.getOrThrow().metrics
                    pendingOmissionOrderSeqByMachine.remove(cleanId)
                    if (orderSeq > latestAnySuccessTelemetryOrderSeq) {
                        latestAnySuccessTelemetryOrderSeq = orderSeq
                    }
                    val pendingGlobal = pendingGlobalUnsupportedOrderSeq
                    if (pendingGlobal != null && orderSeq >= pendingGlobal) {
                        pendingGlobalUnsupportedOrderSeq = null
                    }
                    val prevPres = latestAppliedPresenceOrderSeqByMachine[cleanId] ?: 0L
                    if (orderSeq >= prevPres) {
                        latestAppliedPresenceOrderSeqByMachine[cleanId] = orderSeq
                    }
                    if (range == MetricRange.Hour && hourFresher) {
                        latestAppliedHourOrderSeqByMachine[cleanId] = orderSeq
                        pendingEmptyHourClearOrderSeqByMachine.remove(cleanId)
                    } else if (range == MetricRange.Hour && fetchedMetrics.points.isNotEmpty()) {
                        pendingEmptyHourClearOrderSeqByMachine.remove(cleanId)
                    }
                    // Only advance sample authority when this history response actually supplies `latest`
                    // (or is an authoritative 1h response), so a 6h/24h response without `latest` never
                    // blocks a fresher dashboard sample from updating Overview loads.
                    if (sampleFresher && (range == MetricRange.Hour || fetchedMetrics.latest != null)) {
                        latestAppliedSampleOrderSeqByMachine[cleanId] = orderSeq
                    }
                    // Track daily usage freshness independently so a history response with `usage == null`
                    // never suppresses a freshly decoded dashboard daily token card.
                    if (usageFresher && fetchedMetrics.usage != null) {
                        latestAppliedUsageOrderSeqByMachine[cleanId] = orderSeq
                    }
                } else {
                    val deferredGlobalSeq = pendingGlobalUnsupportedOrderSeq
                    applyDeferredGlobalUnsupported = deferredGlobalSeq != null &&
                        deferredGlobalSeq >= latestAnySuccessTelemetryOrderSeq &&
                        historyOrderSeqByMachine.values.none { it > deferredGlobalSeq }
                    if (applyDeferredGlobalUnsupported) {
                        onResetDashboardMetricsCacheLocked()
                        clearLocked()
                    } else {
                        val deferredOmissionSeq = pendingOmissionOrderSeqByMachine.remove(cleanId)
                        applyDeferredOmission = deferredOmissionSeq != null &&
                            deferredOmissionSeq >= (latestAppliedPresenceOrderSeqByMachine[cleanId] ?: 0L) &&
                            deferredOmissionSeq >= (latestAppliedSampleOrderSeqByMachine[cleanId] ?: 0L) &&
                            deferredOmissionSeq >= (latestAppliedHourOrderSeqByMachine[cleanId] ?: 0L)
                        if (applyDeferredOmission) {
                            pendingEmptyHourClearOrderSeqByMachine.remove(cleanId)
                        } else if (range == MetricRange.Hour && hourFresher) {
                            val deferredSeq = pendingEmptyHourClearOrderSeqByMachine.remove(cleanId)
                            applyDeferredEmptyHourClear = deferredSeq != null &&
                                deferredSeq >= (latestAppliedHourOrderSeqByMachine[cleanId] ?: 0L)
                        }
                    }
                }
                if (applyDeferredGlobalUnsupported) {
                    state.update { current ->
                        current.copy(
                            hubParity = current.hubParity.copy(
                                machineLoads = emptyMap(),
                                machineMetrics = emptyMap(),
                            ),
                            machineTelemetry = current.machineTelemetry.copy(
                                metricsUnsupported = true,
                                historyByMachine = emptyMap(),
                            ),
                        )
                    }
                    return@launch
                }
                state.update { current ->
                    val prev = current.machineTelemetry.historyByMachine[cleanId]
                        ?: SpatialMachineHistoryState(selectedRange = range)
                    val mergedParity = if (outcome.isSuccess) {
                        val fetched = outcome.getOrThrow().metrics
                        val existing = current.hubParity.machineMetrics[cleanId]
                        val fetchedLatest = fetched.latest
                        val existingLatest = existing?.latest
                        val timestampFresherSample = fetchedLatest != null &&
                            existingLatest != null &&
                            fetchedLatest.t > existingLatest.t
                        val timestampFresherHour = range == MetricRange.Hour &&
                            SpatialMachineTelemetryModel.hasStrictlyFresherPoints(
                                existing?.points.orEmpty(),
                                fetched.points,
                            )
                        when {
                            range == MetricRange.Hour && hourFresher && sampleFresher ->
                                SpatialMachineTelemetryModel.mergeFreshMetrics(
                                    existing = existing,
                                    incoming = fetched,
                                    incomingPointsAreHour = true,
                                    authoritativeDashboard = true,
                                )
                            range == MetricRange.Hour && hourFresher && timestampFresherSample -> {
                                val merged = SpatialMachineTelemetryModel.mergeFreshMetrics(
                                    existing = existing,
                                    incoming = fetched,
                                    incomingPointsAreHour = true,
                                    authoritativeDashboard = false,
                                )
                                if (fetched.points.isEmpty()) merged.copy(points = emptyList()) else merged
                            }
                            range == MetricRange.Hour && hourFresher -> {
                                // A newer 6h/24h query already updated latest/loads; update only the 1h series.
                                val base = existing ?: fetched.copy(points = emptyList())
                                val nextPoints = if (fetched.points.isEmpty()) {
                                    emptyList()
                                } else {
                                    SpatialMachineTelemetryModel.mergeFreshPoints(base.points, fetched.points)
                                }
                                base.copy(points = nextPoints)
                            }
                            range != MetricRange.Hour && (sampleFresher || timestampFresherSample) ->
                                SpatialMachineTelemetryModel.mergeFreshMetrics(
                                    existing = existing,
                                    incoming = fetched,
                                    incomingPointsAreHour = false,
                                    authoritativeDashboard = false,
                                )
                            timestampFresherSample ->
                                SpatialMachineTelemetryModel.mergeFreshMetrics(
                                    existing = existing,
                                    incoming = fetched,
                                    incomingPointsAreHour = timestampFresherHour,
                                    authoritativeDashboard = false,
                                )
                            timestampFresherHour ->
                                // Only 1h sparkline points qualify as fresher: update points alone so an
                                // authoritatively cleared latest=null sample is never resurrected.
                                existing?.copy(
                                    points = SpatialMachineTelemetryModel.mergeFreshPoints(existing.points, fetched.points),
                                )
                            else -> null
                        }?.let { merged ->
                            when {
                                usageFresher && fetched.usage != null -> merged.copy(usage = fetched.usage)
                                !usageFresher -> merged.copy(usage = existing?.usage)
                                else -> merged
                            }
                        } ?: if (usageFresher && fetched.usage != null) {
                            existing?.copy(usage = fetched.usage)
                        } else {
                            null
                        }
                    } else {
                        null
                    }
                    val next = when {
                        outcome.isSuccess -> {
                            val history = outcome.getOrThrow()
                            val displayedPoints = when {
                                range != MetricRange.Hour -> when {
                                    history.metrics.points.isEmpty() -> emptyList()
                                    prev.selectedRange == range && !prev.unsupported ->
                                        SpatialMachineTelemetryModel.mergeFreshPoints(prev.points, history.metrics.points)
                                    else -> history.metrics.points
                                }
                                !hourFresher -> {
                                    val basePoints = if (prev.selectedRange == MetricRange.Hour && !prev.unsupported) {
                                        prev.points
                                    } else {
                                        current.hubParity.machineMetrics[cleanId]?.points.orEmpty()
                                    }
                                    if (!prev.unsupported && SpatialMachineTelemetryModel.hasStrictlyFresherPoints(basePoints, history.metrics.points)) {
                                        SpatialMachineTelemetryModel.mergeFreshPoints(basePoints, history.metrics.points)
                                    } else {
                                        basePoints
                                    }
                                }
                                history.metrics.points.isEmpty() -> emptyList()
                                else -> {
                                    val existingHour = if (prev.selectedRange == MetricRange.Hour && !prev.unsupported) {
                                        SpatialMachineTelemetryModel.mergeFreshPoints(prev.points, mergedParity?.points.orEmpty())
                                    } else {
                                        mergedParity?.points.orEmpty()
                                    }
                                    SpatialMachineTelemetryModel.mergeFreshPoints(existingHour, history.metrics.points)
                                }
                            }
                            SpatialMachineHistoryState(
                                selectedRange = range,
                                points = displayedPoints,
                                loading = false,
                                unsupported = false,
                                error = null,
                            )
                        }
                        // A stale 1h history failure (including MetricsUnavailable) must never hide or poison
                        // valid 1h points already supplied by a newer authoritative dashboard refresh.
                        range == MetricRange.Hour && !hourFresher -> {
                            val preservedPoints = if (prev.selectedRange == MetricRange.Hour && !prev.unsupported) {
                                prev.points
                            } else {
                                current.hubParity.machineMetrics[cleanId]?.points.orEmpty()
                            }
                            SpatialMachineHistoryState(
                                selectedRange = range,
                                points = preservedPoints,
                                loading = false,
                                unsupported = false,
                                error = null,
                            )
                        }
                        err is MetricsUnavailable -> SpatialMachineHistoryState(
                            selectedRange = range,
                            points = emptyList(),
                            loading = false,
                            unsupported = true,
                            error = null,
                        )
                        else -> SpatialMachineHistoryState(
                            selectedRange = range,
                            points = if (applyDeferredEmptyHourClear) {
                                emptyList()
                            } else if (prev.selectedRange == range) {
                                prev.points
                            } else {
                                emptyList()
                            },
                            loading = false,
                            unsupported = false,
                            error = SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                        )
                    }
                    val updatedMetrics = when {
                        applyDeferredOmission -> current.hubParity.machineMetrics - cleanId
                        mergedParity != null -> current.hubParity.machineMetrics + (cleanId to mergedParity)
                        applyDeferredEmptyHourClear -> current.hubParity.machineMetrics[cleanId]?.let {
                            current.hubParity.machineMetrics + (cleanId to it.copy(points = emptyList()))
                        } ?: current.hubParity.machineMetrics
                        else -> current.hubParity.machineMetrics
                    }
                    val updatedLoads = if (applyDeferredOmission) {
                        current.hubParity.machineLoads - cleanId
                    } else if (outcome.isSuccess) {
                        val latest = outcome.getOrThrow().metrics.latest
                        val existingLoad = current.hubParity.machineLoads[cleanId]
                        val timestampFresherLoad = latest != null && existingLoad != null && latest.t > existingLoad.t
                        when {
                            latest != null && (sampleFresher || timestampFresherLoad) ->
                                current.hubParity.machineLoads + (
                                    cleanId to SpatialMachineTelemetryModel.mergeFreshLoad(existingLoad, latest)
                                    )
                            latest == null && sampleFresher && range == MetricRange.Hour && hourFresher ->
                                // Authoritative 1h history with latest=null clears stale load fallback in Overview Glance.
                                current.hubParity.machineLoads - cleanId
                            else -> current.hubParity.machineLoads
                        }
                    } else {
                        current.hubParity.machineLoads
                    }
                    val updatedHistory = if (applyDeferredOmission) {
                        current.machineTelemetry.historyByMachine - cleanId
                    } else {
                        current.machineTelemetry.historyByMachine + (cleanId to next)
                    }
                    current.copy(
                        hubParity = current.hubParity.copy(
                            machineLoads = updatedLoads,
                            machineMetrics = updatedMetrics,
                        ),
                        machineTelemetry = current.machineTelemetry.copy(
                            historyByMachine = updatedHistory,
                        ),
                    )
                }
            }
            } finally {
                synchronized(hubStorageLock) {
                    if (historyInFlightSeqByMachine[cleanId] == seq) {
                        historyInFlightSeqByMachine.remove(cleanId)
                    }
                    if (historySeqByMachine[cleanId] == seq) {
                        historyJobsByMachine.remove(cleanId)
                    }
                }
            }
        }
        val shouldStart = synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && historySeqByMachine[cleanId] == seq) {
                historyJobsByMachine[cleanId] = job
                true
            } else {
                if (historyInFlightSeqByMachine[cleanId] == seq) {
                    historyInFlightSeqByMachine.remove(cleanId)
                }
                job.cancel()
                false
            }
        }
        if (shouldStart) {
            job.start()
        }
    }

    private fun activeApiLocked(hubGen: Long): MachineMetricsApi? {
        metricsApiOverride?.let { return it }
        val conn = activeLiveConnectionLocked() ?: return null
        val token = activeTokenLocked()?.takeIf(String::isNotBlank) ?: return null
        val baseUrl = (conn.route.value?.endpoint?.url ?: activeHubUrlLocked())?.takeIf(String::isNotBlank) ?: return null
        return HttpMachineMetricsApi(
            baseUrl = baseUrl,
            token = token,
            client = conn.http.client,
            isCurrent = { isCurrentLiveConnection(hubGen, conn) },
            dispatcher = Dispatchers.IO,
        )
    }
}
