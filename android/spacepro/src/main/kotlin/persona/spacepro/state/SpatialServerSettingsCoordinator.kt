package persona.spacepro.state

import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.util.TimeZone
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerializationException
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import persona.core.contracts.CoreText
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.DeviceCredentialsUnavailable
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.DeviceSettings
import persona.core.contracts.api.DoneNotification
import persona.core.contracts.api.HubRelease
import persona.core.contracts.api.HubTranslatePrefs
import persona.core.contracts.api.HubUpdateActionUnsupportedException
import persona.core.contracts.api.HubUpdateConflictException
import persona.core.contracts.api.HubUpdateRecord
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.HubUpdates
import persona.core.contracts.api.HubUpdatesUnsupported
import persona.core.contracts.api.PairedDevice
import persona.core.contracts.api.PairedDevices
import persona.core.contracts.api.QuietHours
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.hub.HubRoute
import persona.core.hub.HttpDeviceSettings
import persona.core.hub.OkHttpHubConnection

/** Validation outcome for HH:MM quiet-hours input before persisting to the Persona server. */
sealed interface QuietHoursValidation {
    data class Valid(val start: String, val end: String) : QuietHoursValidation
    data object InvalidTimeFormat : QuietHoursValidation
    data object EmptyWindow : QuietHoursValidation
    data object Unsupported : QuietHoursValidation
}

/** Structured compatibility impact derived from a 409/preflight [HubUpdateStatus]. */
data class ClientCompatImpact(
    val newlyIncompatibleCount: Int,
    val previouslyIncompatibleCount: Int,
    val onlineNewlyIncompatibleCount: Int,
)

/** Identity, safety warnings, compatibility impact, and confirmation token of the displayed update candidate, revalidated before calling `api.start`. */
data class UpdateCandidateFingerprint(
    val version: String,
    val build: Long,
    val candidateId: String?,
    val bad: Boolean,
    val held: String?,
    val upgrade: persona.core.contracts.generated.HubUpgradeStatus? = null,
    val confirmClientCompat: String? = null,
) {
    /** Release identity ignoring compatibility impact and confirmation token. */
    fun releaseOnly(): UpdateCandidateFingerprint = copy(upgrade = null, confirmClientCompat = null)

    /** Release + compatibility impact ignoring confirmation token (for matching tokenless server pushes). */
    fun withoutToken(): UpdateCandidateFingerprint = copy(confirmClientCompat = null)
}

/** Identity of the active in-progress server update targeted by Cancel, revalidated before calling `api.cancel()`. */
data class UpdateCancelTarget(
    val version: String,
    val build: Long,
    val latestVersion: String?,
    val latestBuild: Long?,
    val candidateId: String?,
    val attemptId: String?,
    val epoch: String? = null,
)

/** Unsaved Quiet Hours editor draft persisted across LazyColumn disposal and Settings section switches. */
data class QuietHoursDraft(
    val enabled: Boolean,
    val start: String,
    val end: String,
    val validationError: QuietHoursValidation? = null,
)

/**
 * Immutable Wave 19 Settings state for native Persona Server Updates, Paired Devices,
 * and Notification / Quiet-Hours management.
 */
data class SpatialServerSettingsState(
    val hubGeneration: Long = 0L,
    // 1. Persona Server Updates
    val updatesLoaded: Boolean = false,
    val updatesLoading: Boolean = false,
    val updatesBusy: Boolean = false,
    val updatesChecking: Boolean = false,
    val updatesSupported: Boolean = true,
    val updateStatus: HubUpdateStatus? = null,
    val updatesStatusStale: Boolean = false,
    val updateHistory: List<HubUpdateRecord> = emptyList(),
    val updateHistoryStale: Boolean = false,
    val pendingCompatConfirmStatus: HubUpdateStatus? = null,
    val pendingCompatNow: Boolean = false,
    val updatesError: String? = null,
    val updatesHardBlocked: Boolean = false,
    // 2. Paired Devices
    val devicesLoaded: Boolean = false,
    val devicesLoading: Boolean = false,
    val devicesSupported: Boolean = true,
    val devicesTemporarilyUnavailable: Boolean = false,
    val devicesUnsupportedReason: String? = null,
    val pairedDevices: PairedDevices? = null,
    val localDeviceId: String? = null,
    val revokingDeviceIds: Set<String> = emptySet(),
    val pendingRevokeDeviceId: String? = null,
    val devicesError: String? = null,
    val deviceRevokeErrors: Map<String, String> = emptyMap(),
    // 3. Notifications & Quiet Hours
    val notificationsLoaded: Boolean = false,
    val notificationsLoading: Boolean = false,
    val notificationsBusy: Boolean = false,
    val notificationsRefreshVersion: Long = 0L,
    val devicePrefsAvailable: Boolean = true,
    val devicePrefs: DeviceNotificationPreferences? = null,
    val devicePrefsFetchFailed: Boolean = false,
    val devicePrefsFetchError: String? = null,
    val devicePrefsError: String? = null,
    val quietHoursSaveFailed: Boolean = false,
    val quietHoursError: String? = null,
    val quietHoursDraft: QuietHoursDraft? = null,
    val lowDistractionSupported: Boolean = false,
    val lowDistractionEnabled: Boolean = false,
    val lowDistractionFetchFailed: Boolean = false,
    val lowDistractionFetchError: String? = null,
    val lowDistractionError: String? = null,
) {
    val notificationsError: String?
        get() = devicePrefsFetchError ?: lowDistractionFetchError

    override fun toString(): String =
        "SpatialServerSettingsState(hubGeneration=$hubGeneration, updatesLoaded=$updatesLoaded, " +
            "updatesSupported=$updatesSupported, devicesLoaded=$devicesLoaded, devicesSupported=$devicesSupported, " +
            "notificationsLoaded=$notificationsLoaded, devicePrefsAvailable=$devicePrefsAvailable, " +
            "lowDistractionSupported=$lowDistractionSupported, hasPendingCompat=${pendingCompatConfirmStatus != null})"
}

/** Pure Kotlin validation, eligibility, and offline Demo helpers for Wave 19 Server Settings. */
object SpatialServerSettingsModel {
    internal const val DEMO_CURRENT_DEVICE_ID = "dev_pico_a1b2c3"
    internal const val DEMO_MAC_DEVICE_ID = "dev_mac_d4e5f6"
    internal const val DEMO_IPHONE_DEVICE_ID = "dev_ios_7890ab"
    internal const val DEMO_RELEASE_NOTES_SENTINEL = "__spacepro_demo_release_notes__"

    /**
     * Returns a compact distinguishing identifier for a paired device row and its revocation prompt.
     * Falls back to the full ID whenever two active devices share the same 6-character suffix.
     */
    fun shortDeviceId(deviceId: String, allDeviceIds: Collection<String> = emptyList()): String? {
        val clean = deviceId.trim()
        if (clean.isEmpty()) return null
        if (clean.length <= 8) return "#$clean"
        val suffix = clean.takeLast(6)
        val collides = allDeviceIds.count { it.trim().takeLast(6) == suffix } > 1
        return if (collides) "#$clean" else "#$suffix"
    }

    /** True when a write outcome is ambiguous (delivery uncertain, timeout, transport failure, or 5xx). */
    fun isAmbiguousWriteError(err: Throwable): Boolean = when (err) {
        is HubFailure -> err.delivered == "unknown" ||
            err.code == "assistant_in_doubt" ||
            err.status == null ||
            err.status == 408 ||
            (err.status ?: 0) >= 500
        else -> true
    }

    fun isCurrentDevice(
        devices: PairedDevices?,
        deviceId: String,
        localDeviceId: String? = null,
    ): Boolean {
        val cleanId = deviceId.trim()
        if (cleanId.isEmpty()) return false
        val serverCurrentId = devices?.currentId?.trim().orEmpty()
        if (serverCurrentId.isNotEmpty() && serverCurrentId == cleanId) return true
        val knownLocalId = localDeviceId?.trim().orEmpty()
        return knownLocalId.isNotEmpty() && knownLocalId == cleanId
    }

    fun hasResolvedCurrentDevice(
        devices: PairedDevices?,
        localDeviceId: String? = null,
    ): Boolean = !devices?.currentId.isNullOrBlank() || !localDeviceId.isNullOrBlank()

    fun canRevokeDevice(
        devices: PairedDevices?,
        device: PairedDevice,
        localDeviceId: String? = null,
    ): Boolean =
        hasResolvedCurrentDevice(devices, localDeviceId) &&
            device.id.isNotBlank() &&
            device.revokedAt.isNullOrBlank() &&
            !isCurrentDevice(devices, device.id, localDeviceId)

    fun isFailedStatus(status: HubUpdateStatus?): Boolean =
        status != null && (
            !status.error.isNullOrBlank() ||
                status.state.equals("failed", ignoreCase = true) ||
                status.state.equals("error", ignoreCase = true)
            )

    /** True when the server is actively checking for updates or executing an update phase. */
    fun isInProgress(status: HubUpdateStatus?): Boolean {
        if (status == null) return false
        if (status.working) return true
        val phase = status.state.trim().lowercase()
        return phase == "checking" || phase == "staging" || phase == "applying"
    }

    fun canStartUpdate(status: HubUpdateStatus?): Boolean =
        status != null &&
            status.canUpdate &&
            !isInProgress(status) &&
            !status.isHardBlocked &&
            !isFailedStatus(status) &&
            status.latest?.newer == true

    fun canCancelUpdate(status: HubUpdateStatus?): Boolean =
        status != null && status.working && status.canCancel && !status.cancelling

    /** Extracts the active update identity (including epoch, candidateId, latest release, and install attempt ID) targeted by Cancel. */
    fun cancelTarget(status: HubUpdateStatus?): UpdateCancelTarget? {
        if (status == null) return null
        return UpdateCancelTarget(
            version = status.version,
            build = status.build,
            latestVersion = status.latest?.version?.trim()?.takeIf(String::isNotEmpty),
            latestBuild = status.latest?.build,
            candidateId = status.upgrade?.candidateId?.raw?.trim()?.takeIf(String::isNotEmpty),
            attemptId = status.upgrade?.attempt?.id?.raw?.trim()?.takeIf(String::isNotEmpty),
            epoch = status.upgrade?.epoch?.raw?.trim()?.takeIf(String::isNotEmpty),
        )
    }

    /** True only when a 409/preflight conflict carries a scoped confirmation token for a newer release, canUpdate is true, and is NOT checking/working, hard-blocked, or failed. */
    fun canConfirmClientCompat(status: HubUpdateStatus?): Boolean =
        status != null &&
            status.canUpdate &&
            status.latest?.newer == true &&
            !isInProgress(status) &&
            !status.isHardBlocked &&
            !isFailedStatus(status) &&
            status.isClientCompatWarning &&
            !status.confirmClientCompat.isNullOrBlank()

    /** Extracts the displayed update candidate identity, warning flags, compatibility impact, and confirmation token so install can revalidate before starting. */
    fun candidateFingerprint(status: HubUpdateStatus?): UpdateCandidateFingerprint? {
        val latest = status?.latest?.takeIf { it.newer } ?: return null
        return UpdateCandidateFingerprint(
            version = latest.version,
            build = latest.build,
            candidateId = status.upgrade?.candidateId?.raw?.takeIf(String::isNotBlank),
            bad = latest.bad,
            held = latest.held?.trim()?.takeIf(String::isNotEmpty),
            upgrade = status.upgrade,
            confirmClientCompat = status.confirmClientCompat?.trim()?.takeIf(String::isNotEmpty),
        )
    }

    /**
     * Canonical token-protection key used identically for both recording and lookup, regardless of `latest.newer`,
     * broadcast-redacted fields (`affectedClients`, `checks`), revision bumps, compatibility counts, transient
     * install `attempt` metadata, or `bad`/`held` flags.
     */
    fun tokenRequirementKey(status: HubUpdateStatus?): UpdateCandidateFingerprint? {
        if (status == null) return null
        val latest = status.latest
        val candidateId = status.upgrade?.candidateId?.raw?.takeIf(String::isNotBlank)
        if (latest == null && candidateId == null) return null
        return UpdateCandidateFingerprint(
            version = latest?.version.orEmpty(),
            build = latest?.build ?: 0L,
            candidateId = candidateId,
            bad = false,
            held = null,
            upgrade = status.upgrade?.copy(
                revision = 0,
                newlyIncompatibleCount = null,
                previouslyIncompatibleCount = null,
                affectedClients = null,
                checks = null,
                attempt = null,
            ),
            confirmClientCompat = null,
        )
    }

    /**
     * True when [incoming] carries a strictly older [HubUpgradeStatus.revision] within the exact same
     * non-blank [HubUpgradeStatus.epoch] as [current], meaning [incoming] is a delayed out-of-order replay.
     */
    fun isOlderUpgradeRevision(
        current: HubUpdateStatus?,
        incoming: HubUpdateStatus?,
    ): Boolean {
        val curUpg = current?.upgrade ?: return false
        val incUpg = incoming?.upgrade ?: return false
        val curEpoch = curUpg.epoch.raw.trim()
        val incEpoch = incUpg.epoch.raw.trim()
        if (curEpoch.isEmpty() || curEpoch != incEpoch) return false
        return curUpg.revision > 0 && incUpg.revision < curUpg.revision
    }

    /**
     * True when [incoming] represents the same compatibility impact as [authorized], allowing redacted
     * WebSocket broadcasts (which carry no confirmation token and omit `affectedClients` / scrub check details)
     * to match the exact same `(epoch, revision, candidateId, risk, counts)` without discarding valid
     * confirmation state, while still failing closed on any genuine revision, risk, count, or unredacted detail change.
     */
    fun isMatchingCompatUpgrade(
        incoming: persona.core.contracts.generated.HubUpgradeStatus?,
        authorized: persona.core.contracts.generated.HubUpgradeStatus?,
        incomingHasToken: Boolean,
    ): Boolean {
        if (incoming == authorized) return true
        if (incoming == null || authorized == null) return false
        val incEpoch = incoming.epoch.raw.trim()
        val authEpoch = authorized.epoch.raw.trim()
        if (incEpoch != authEpoch) return false
        if (incoming.revision != authorized.revision) return false
        if (incoming.candidateId?.raw?.trim() != authorized.candidateId?.raw?.trim()) return false
        if (incoming.risk != authorized.risk) return false
        if (incoming.newlyIncompatibleCount != authorized.newlyIncompatibleCount) return false
        if (incoming.previouslyIncompatibleCount != authorized.previouslyIncompatibleCount) return false
        if (incoming.attempt?.phase != authorized.attempt?.phase) return false
        val sameVersionedSnapshot = incEpoch.isNotEmpty() && incoming.revision > 0
        val redactedBroadcast = !incomingHasToken && sameVersionedSnapshot
        val clientsMatch = incoming.affectedClients == authorized.affectedClients ||
            (redactedBroadcast && incoming.affectedClients.isNullOrEmpty())
        if (!clientsMatch) return false
        return incoming.checks == authorized.checks || redactedBroadcast
    }

    /** Preserves authorized detail fields (`affectedClients`, `checks`) when committing a matching versioned redacted broadcast. */
    fun mergeRedactedUpgrade(
        incoming: persona.core.contracts.generated.HubUpgradeStatus?,
        authorized: persona.core.contracts.generated.HubUpgradeStatus?,
    ): persona.core.contracts.generated.HubUpgradeStatus? {
        if (incoming == null || authorized == null) return incoming
        val sameVersionedSnapshot = incoming.epoch.raw.trim().isNotEmpty() &&
            incoming.epoch.raw.trim() == authorized.epoch.raw.trim() &&
            incoming.revision > 0 &&
            incoming.revision == authorized.revision
        if (!sameVersionedSnapshot) return incoming
        val nextClients = if (incoming.affectedClients.isNullOrEmpty() && !authorized.affectedClients.isNullOrEmpty()) {
            authorized.affectedClients
        } else {
            incoming.affectedClients
        }
        val nextChecks = if (!authorized.checks.isNullOrEmpty()) {
            authorized.checks
        } else {
            incoming.checks
        }
        return incoming.copy(
            affectedClients = nextClients,
            checks = nextChecks,
        )
    }

    /**
     * True when [push] carries no new update semantics compared to [baseline]: either verbatim equality
     * or a matching versioned redacted broadcast projection of the exact same `(epoch, revision)` snapshot.
     */
    fun isEquivalentPushToStatus(
        push: HubUpdateStatus,
        baseline: HubUpdateStatus,
    ): Boolean {
        if (push == baseline) return true
        if (!push.confirmClientCompat.isNullOrBlank()) return false
        if (push.version != baseline.version ||
            push.build != baseline.build ||
            push.channel != baseline.channel ||
            effectiveUpdateSource(push) != effectiveUpdateSource(baseline) ||
            (push.development?.configured == true) != (baseline.development?.configured == true) ||
            push.state != baseline.state ||
            push.canUpdate != baseline.canUpdate ||
            push.canCancel != baseline.canCancel ||
            push.cancelling != baseline.cancelling ||
            push.auto != baseline.auto ||
            push.autoNotice != baseline.autoNotice ||
            push.error != baseline.error
        ) {
            return false
        }
        val pLatest = push.latest
        val bLatest = baseline.latest
        if (pLatest?.version != bLatest?.version ||
            pLatest?.build != bLatest?.build ||
            pLatest?.newer != bLatest?.newer ||
            pLatest?.bad != bLatest?.bad ||
            pLatest?.held != bLatest?.held
        ) {
            return false
        }
        val pUpg = push.upgrade ?: return false
        val bUpg = baseline.upgrade ?: return false
        val pEpoch = pUpg.epoch.raw.trim()
        if (pEpoch.isEmpty() || pEpoch != bUpg.epoch.raw.trim() || pUpg.revision <= 0 || pUpg.revision != bUpg.revision) {
            return false
        }
        return isMatchingCompatUpgrade(pUpg, bUpg, incomingHasToken = false)
    }

    /** True when [incoming] targets the exact same candidate & compatibility impact as [authorized], allowing redacted broadcasts. */
    fun matchesCandidateCompatProjection(
        incoming: HubUpdateStatus,
        authorized: HubUpdateStatus,
    ): Boolean {
        val incFp = candidateFingerprint(incoming) ?: return false
        val authFp = candidateFingerprint(authorized) ?: return false
        return incFp.releaseOnly() == authFp.releaseOnly() &&
            incFp.bad == authFp.bad &&
            incFp.held == authFp.held &&
            isMatchingCompatUpgrade(
                incoming = incoming.upgrade,
                authorized = authorized.upgrade,
                incomingHasToken = !incoming.confirmClientCompat.isNullOrBlank(),
            )
    }

    /** Summarizes newly vs previously incompatible paired apps from [HubUpdateStatus.upgrade]. */
    fun clientCompatImpact(status: HubUpdateStatus): ClientCompatImpact {
        val upgrade = status.upgrade ?: return ClientCompatImpact(0, 0, 0)
        val clients = upgrade.affectedClients.orEmpty()
        val newly = upgrade.newlyIncompatibleCount
            ?: clients.count { !it.previouslyIncompatible }
        val previously = upgrade.previouslyIncompatibleCount
            ?: clients.count { it.previouslyIncompatible }
        val onlineNewly = clients.count { it.online && !it.previouslyIncompatible }
        return ClientCompatImpact(
            newlyIncompatibleCount = newly.coerceAtLeast(0),
            previouslyIncompatibleCount = previously.coerceAtLeast(0),
            onlineNewlyIncompatibleCount = onlineNewly.coerceAtLeast(0),
        )
    }

    /** Normalizes the hub's effective update source (`release`, `beta`, `web-dev`) matching server/internal/hub/selfupdate.go. */
    fun effectiveUpdateSource(status: HubUpdateStatus?): String? {
        if (status == null) return null
        val explicit = status.source?.trim()?.lowercase().orEmpty()
        if (explicit.isNotEmpty()) return explicit
        return when (status.channel.trim().lowercase()) {
            "beta" -> "beta"
            "web-dev" -> "web-dev"
            "release", "docker" -> "release"
            else -> "release"
        }
    }

    /** True when automatic updates on [status] control development automatic adoption (`web-dev`). */
    fun isDevelopmentUpdateSource(status: HubUpdateStatus?): Boolean =
        effectiveUpdateSource(status) == "web-dev"

    /** Builds a partial `PUT /api/v1/devices/{id}/prefs` JSON payload containing ONLY explicitly edited fields. */
    fun partialNotificationPrefsPayload(
        input: Boolean? = null,
        done: DoneNotification? = null,
    ): JsonObject = buildJsonObject {
        input?.let { put("input", it) }
        done?.let { put("done", it.wire) }
    }

    /** Validates and normalizes start/end clock inputs ("HH:MM"), rejecting empty windows when enabled. */
    fun validateQuietHours(
        enabled: Boolean,
        rawStart: String,
        rawEnd: String,
    ): QuietHoursValidation {
        val startMinutes = QuietHours.minutes(rawStart.trim()) ?: return QuietHoursValidation.InvalidTimeFormat
        val endMinutes = QuietHours.minutes(rawEnd.trim()) ?: return QuietHoursValidation.InvalidTimeFormat
        if (enabled && startMinutes == endMinutes) {
            return QuietHoursValidation.EmptyWindow
        }
        return QuietHoursValidation.Valid(
            start = QuietHours.clock(startMinutes),
            end = QuietHours.clock(endMinutes),
        )
    }

    fun demoUpdateStatus(): HubUpdateStatus = HubUpdateStatus(
        version = "1.14.0",
        build = 1400,
        channel = "release",
        canUpdate = true,
        latest = HubRelease(
            version = "1.14.2",
            build = 1402,
            released = "2026-12-17T08:00:00Z",
            notes = DEMO_RELEASE_NOTES_SENTINEL,
            newer = true,
        ),
        state = "available",
        auto = false,
        lastCheck = "2026-12-18T08:30:00Z",
    )

    fun demoUpdateHistory(): List<HubUpdateRecord> = listOf(
        HubUpdateRecord(
            fromVersion = "1.13.4",
            toVersion = "1.14.0",
            toBuild = 1400,
            started = "2026-12-10T03:00:00Z",
            ended = "2026-12-10T03:01:12Z",
            result = "updated",
            auto = true,
        ),
    )

    fun demoPairedDevices(): PairedDevices = PairedDevices(
        currentId = DEMO_CURRENT_DEVICE_ID,
        devices = listOf(
            PairedDevice(
                id = DEMO_CURRENT_DEVICE_ID,
                name = "PICO Space Pro",
                kind = "headset",
                role = "full",
                platform = "pico",
                lastSeen = "2026-12-18T10:00:00Z",
            ),
            PairedDevice(
                id = DEMO_MAC_DEVICE_ID,
                name = "Mac Studio Desktop",
                kind = "desktop",
                role = "full",
                platform = "macos",
                lastSeen = "2026-12-18T09:58:00Z",
            ),
            PairedDevice(
                id = DEMO_IPHONE_DEVICE_ID,
                name = "iPhone 16 Pro",
                kind = "phone",
                role = "full",
                platform = "ios",
                lastSeen = "2026-12-17T22:15:00Z",
            ),
        ),
        onlineIds = setOf(DEMO_CURRENT_DEVICE_ID, DEMO_MAC_DEVICE_ID),
    )

    fun demoNotificationPrefs(): DeviceNotificationPreferences = DeviceNotificationPreferences(
        input = true,
        done = DoneNotification.Long,
        quiet = QuietHours(
            enabled = true,
            start = QuietHours.DEFAULT_START,
            end = QuietHours.DEFAULT_END,
            tz = TimeZone.getDefault().id,
        ),
    )
}

/**
 * Generation-fenced coordinator backing Wave 19 native Settings sections:
 * Persona Server Updates ([HttpHubUpdates]), Paired Devices ([HttpDeviceSettings]),
 * and Notifications / Low-Distraction / Quiet Hours ([HttpDeviceSettings]).
 */
internal class SpatialServerSettingsCoordinator(
    private val hubStorageLock: Any,
    private val state: MutableStateFlow<SpatialUiState>,
    private val defaultScope: CoroutineScope,
    private val currentGenLocked: () -> Long,
    private val isCurrentHubGen: (Long) -> Boolean,
    private val activeLiveConnectionLocked: () -> OkHttpHubConnection?,
    private val activeTokenLocked: () -> String?,
    private val activeDeviceIdLocked: () -> String?,
    private val activeScopeLocked: () -> CoroutineScope?,
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
) {
    internal var hubUpdatesOverride: HubUpdates? = null
    internal var deviceSettingsOverride: DeviceSettings? = null
    internal var partialDevicePrefsSaveOverride: (suspend (input: Boolean?, done: DoneNotification?) -> DeviceNotificationPreferences)? = null
    internal var beforeStartDispatchHookForTest: (() -> Unit)? = null
    internal var beforeCancelDispatchHookForTest: (() -> Unit)? = null
    internal var beforeAutoDispatchHookForTest: (() -> Unit)? = null
    internal var beforeRefreshCommitLockHookForTest: (() -> Unit)? = null
    internal var updatesRouteCurrentOverrideForTest: (() -> Boolean)? = null

    private var updatesSeq: Long = 0L
    private var updateHistorySeq: Long = 0L
    private var devicesSeq: Long = 0L
    private var notificationsSeq: Long = 0L
    private var revokeEpoch: Long = 0L

    private enum class ActiveUpdatesOp { None, Refresh, Check, Start, Cancel, AutoWrite }
    private enum class ActiveNotifOp { None, Refresh, LowDistractionWrite, DevicePrefsWrite, QuietHoursWrite }

    private var updatesJob: Job? = null
    private var updateHistoryJob: Job? = null
    private var devicesJob: Job? = null
    private var notificationsJob: Job? = null
    private var activeUpdatesOp: ActiveUpdatesOp = ActiveUpdatesOp.None
    private var activeUpdatesDispatchedWrite: Boolean = false
    private var activeNotifOp: ActiveNotifOp = ActiveNotifOp.None
    private var quietHoursDraftRevision: Long = 0L
    private var failedQuietHoursDraftRevision: Long? = null
    /** Sticky draft revision protected across refreshes/pref writes after an ambiguous quiet-hours save. */
    private var protectedDraftRevisionAfterAmbiguousSave: Long? = null
    /** Active in-flight quiet-hours write target (`enabled, start, end`), recorded as ambiguous if interrupted by a route change. */
    private var inFlightQuietHoursTarget: Triple<Boolean, String, String>? = null
    /**
     * Targets (`enabled, start, end`) of unresolved ambiguous/timed-out quiet-hours writes within this hub
     * generation. Survives intermediate refreshes so a delayed server application landing later can NEVER
     * erase a newer unsaved draft edited after the refresh. Guarded by [hubStorageLock].
     */
    private val pendingAmbiguousQuietTargets = HashSet<Triple<Boolean, String, String>>()
    /**
     * Authoritative upgrade [HubUpgradeStatus.epoch] established by the most recent accepted HTTP read/write
     * in this hub generation, plus every previously superseded epoch. Cleared ONLY on hub teardown (`clearLocked()`).
     */
    private data class AutoWriteSnapshot(
        val epoch: String,
        val revision: Int,
        val auto: Boolean,
    )

    private data class HttpCausalSnapshot(
        val retireCandidates: Set<String> = emptySet(),
        val unfamiliarBlockSeq: Long = 0L,
        val retireCandidateObservationSeqs: Map<String, Long> = emptyMap(),
    )

    private var authoritativeUpgradeEpoch: String? = null
    private var observedControlledEpoch: String? = null
    private val unconfirmedBroadcastEpochs = HashSet<String>()
    private val supersededUpgradeEpochs = HashSet<String>()
    /**
     * Latest committed auto-update write snapshot, guarding against delayed same-revision pre-write broadcasts
     * on controlled-epoch hubs and against any opposite-polarity broadcast (redacted or unredacted) on
     * epochless hubs until authoritative HTTP confirms the new setting.
     */
    private var lastCommittedAutoWrite: AutoWriteSnapshot? = null
    /**
     * Source epochs that were active when an unfamiliar broadcast triggered HTTP reconciliation, mapped
     * to the monotonic [unfamiliarEpochBlockSeq] at which the block was established. Only an authoritative
     * HTTP request started AT OR AFTER that sequence can clear the block, so an overlapping older HTTP
     * response can never drop replay protection for an unfamiliar broadcast that arrived while it was in flight.
     */
    private var unfamiliarEpochBlockSeq: Long = 0L
    private val pendingUnfamiliarSourceEpochs = HashMap<String, Long>()
    /**
     * Sequence value in [unfamiliarEpochBlockSeq] when a dispatched auto-update PUT terminated with an
     * ambiguous error (`SocketTimeoutException` / `IOException`). While non-null, ANY WebSocket broadcast
     * (either polarity and any buffered revision) requires a causally subsequent authoritative HTTP status
     * confirmation before clearing stale state or permitting another mutation, without overwriting any prior
     * [lastCommittedAutoWrite] snapshot. Cleared only by authoritative confirmation or hub teardown (`clearLocked()`).
     */
    private var pendingAmbiguousAutoWriteBlockSeq: Long? = null
    /**
     * Monotonic per-hub-generation watermark of the highest observed [HubUpgradeStatus.revision] per non-blank
     * [HubUpgradeStatus.epoch] across ALL pushes, HTTP reads, preflights, and 409 conflicts. Cleared ONLY on
     * hub teardown (`clearLocked()`), so failed reconciliations or direct 409s can never regress to older revisions.
     */
    private val maxUpgradeRevisionByEpoch = HashMap<String, Int>()
    /** Monotonic observation sequence bumped whenever a non-superseded epoch is newly seen or advances revision; guarded by [hubStorageLock]. */
    private var epochObservationSeq: Long = 0L
    private val latestEpochObservationSeqByEpoch = HashMap<String, Long>()
    private var dismissedCompatToken: String? = null
    private var dismissedCompatCandidate: UpdateCandidateFingerprint? = null
    private var dismissedCompatUpgrade: persona.core.contracts.generated.HubUpgradeStatus? = null
    private var deferredHubUpdatePush: HubUpdateStatus? = null
    /** All upgrade epochs (including `""` for epochless) observed across buffered pushes in the current round; guarded by [hubStorageLock]. */
    private val deferredPushEpochs = HashSet<String>()
    private var deferredHubUpdateInvalidatesHistory: Boolean = false
    private var deferredSawInProgressPush: Boolean = false
    private var deferredRedactedCompatWarningNeedsRefresh: Boolean = false
    private var deferredPushArrivalCount: Int = 0
    private var receivedAnyHubUpdatePushDuringOp: Boolean = false
    /** True when any non-behind HTTP status observed during the current op disagreed with [lastCommittedAutoWrite].auto; guarded by [hubStorageLock]. */
    private var observedHttpAutoDisagreementDuringOp: Boolean = false
    /** Latest reconciled authoritative status while an update read/write is awaiting sequential history; guarded by [hubStorageLock]. */
    private var activeReconcileBaselineStatus: HubUpdateStatus? = null
    /** Highest causal block sequence confirmed by [activeReconcileBaselineStatus]; guarded by [hubStorageLock]. */
    private var activeReconcileConfirmedBlockSeq: Long = 0L
    /**
     * Monotonic per-hub-generation set of candidate fingerprints (`.tokenRequirementKey()`) for which
     * this hub session has ever observed a `confirmClientCompat` token. Cleared ONLY on hub teardown
     * (`clearLocked()`), so no intermediate status (`checking`, `staging`, `applying`, `latest.newer=false`,
     * `failed`, `canUpdate=false`, or another candidate) can strip token-loss protection for that candidate
     * + compatibility-warning impact within the same hub generation. Guarded by [hubStorageLock].
     */
    private val tokenRequiredCandidates = HashSet<UpdateCandidateFingerprint>()
    private var activePreflightExpectedCandidate: UpdateCandidateFingerprint? = null

    /** Caller MUST hold [hubStorageLock]. */
    private fun resetPushBufferLocked() {
        deferredHubUpdatePush = null
        deferredPushEpochs.clear()
        deferredHubUpdateInvalidatesHistory = false
        deferredSawInProgressPush = false
        deferredRedactedCompatWarningNeedsRefresh = false
        deferredPushArrivalCount = 0
        receivedAnyHubUpdatePushDuringOp = false
        observedHttpAutoDisagreementDuringOp = false
        activeReconcileBaselineStatus = null
        activeReconcileConfirmedBlockSeq = 0L
        activeUpdatesDispatchedWrite = false
    }

    /**
     * Caller MUST hold [hubStorageLock]. Captures known epochs and the unfamiliar-block sequence observed
     * BEFORE starting an HTTP call so only causally prior epochs and causally prior replay blocks (never
     * broadcasts arriving while the HTTP call is in flight) can be retired or cleared when it returns.
     */
    private fun snapshotHttpCausalStateLocked(): HttpCausalSnapshot {
        val candidates = buildSet {
            establishedUpgradeEpochLocked()?.let(::add)
            addAll(unconfirmedBroadcastEpochs)
        }
        val seqs = HashMap<String, Long>(candidates.size)
        for (candidate in candidates) {
            seqs[candidate] = latestEpochObservationSeqByEpoch[candidate] ?: 0L
        }
        return HttpCausalSnapshot(
            retireCandidates = candidates,
            unfamiliarBlockSeq = unfamiliarEpochBlockSeq,
            retireCandidateObservationSeqs = seqs,
        )
    }

    /** Caller MUST hold [hubStorageLock]. Clears unfamiliar-source replay blocks established at or before [maxBlockSeq]. */
    private fun clearCausallyPriorUnfamiliarBlocksLocked(epochs: Iterable<String>, maxBlockSeq: Long) {
        for (epoch in epochs) {
            val blockedAt = pendingUnfamiliarSourceEpochs[epoch] ?: continue
            if (blockedAt <= maxBlockSeq) {
                pendingUnfamiliarSourceEpochs.remove(epoch)
            }
        }
    }

    /** Caller MUST hold [hubStorageLock]. Establishes a sequenced replay block against the established controlled epoch when a non-authoritative unfamiliar response is withheld. */
    private fun recordUnfamiliarSourceReplayBlockLocked(status: HubUpdateStatus?) {
        if (status != null && isUnfamiliarBroadcastEpochLocked(status)) {
            establishedUpgradeEpochLocked()?.let { sourceEpoch ->
                unfamiliarEpochBlockSeq += 1L
                pendingUnfamiliarSourceEpochs[sourceEpoch] = unfamiliarEpochBlockSeq
            }
        }
    }

    /**
     * Immediately records controlled epoch/revision watermarks, compatibility-token requirements, and
     * auto-update disagreements for any returned HTTP [status] under [hubStorageLock] before sibling awaits
     * or cancellation. Superseded responses (`updatesSeq != expectedSeq`) record protective evidence without
     * establishing a new authoritative epoch, retiring epochs, or clearing replay blocks, and immediately
     * invalidate any currently displayed status that conflicts with the newly recorded evidence.
     */
    private fun observeHttpStatusForCurrentHubGen(
        hubGen: Long,
        expectedSeq: Long,
        status: HubUpdateStatus,
        causalSnapshot: HttpCausalSnapshot = HttpCausalSnapshot(),
        isAsyncCheckResponse: Boolean = false,
        isRouteCurrent: () -> Boolean = { true },
    ): HubUpdateStatus {
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && isRouteCurrent()) {
                val isCurrentOp = updatesSeq == expectedSeq
                val behindWatermark = isBehindObservedRevisionLocked(status)
                val activeAutoWrite = lastCommittedAutoWrite
                val observedAutoDisagreement = !behindWatermark &&
                    activeAutoWrite != null &&
                    status.auto != activeAutoWrite.auto
                // An async check can return a server-cached snapshot predating a recent auto-update PUT
                // (or an unresolved ambiguous-write barrier whose local anchor still reflects the pre-write polarity).
                val blockedByCachedCheckAuto = isAsyncCheckResponse &&
                    (observedAutoDisagreement || pendingAmbiguousAutoWriteBlockSeq != null)
                val blockedByNewerUnfamiliar = isCurrentOp && (
                    hasNewerUnfamiliarBlockForStatusLocked(status, causalSnapshot) ||
                        blockedByCachedCheckAuto
                    )
                if (!behindWatermark) {
                    if (blockedByNewerUnfamiliar) {
                        // Preserve higher revision and unfamiliar-epoch replay protection from a blocked HTTP
                        // response without establishing an authoritative epoch, retiring prior epochs, or clearing replay blocks.
                        recordUnfamiliarSourceReplayBlockLocked(status)
                        recordObservedUpgradeRevisionLocked(
                            status = status,
                            authoritativeHttp = false,
                            causalSnapshot = HttpCausalSnapshot(),
                        )
                    } else {
                        if (!isCurrentOp) {
                            recordUnfamiliarSourceReplayBlockLocked(status)
                        }
                        recordObservedUpgradeRevisionLocked(
                            status = status,
                            authoritativeHttp = isCurrentOp,
                            causalSnapshot = if (isCurrentOp) causalSnapshot else HttpCausalSnapshot(),
                        )
                    }
                }
                if (!status.confirmClientCompat.isNullOrBlank()) {
                    SpatialServerSettingsModel.tokenRequirementKey(status)?.let(tokenRequiredCandidates::add)
                }
                if (observedAutoDisagreement) {
                    if (isCurrentOp) {
                        observedHttpAutoDisagreementDuringOp = true
                    } else {
                        unfamiliarEpochBlockSeq += 1L
                        pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
                    }
                }
                if (!isCurrentOp) {
                    val displayed = state.value.serverSettings.updateStatus
                    val displayedEpoch = displayed?.upgrade?.epoch?.raw?.trim().orEmpty()
                    val displayedTokenKey = SpatialServerSettingsModel.tokenRequirementKey(displayed)
                    val contradictsDisplayed = displayed != null && (
                        observedAutoDisagreement ||
                            isBehindObservedRevisionLocked(displayed) ||
                            (displayedEpoch.isNotEmpty() && displayedEpoch in pendingUnfamiliarSourceEpochs) ||
                            (displayedEpoch.isEmpty() && hasUnresolvedControlledEpochLocked()) ||
                            unconfirmedBroadcastEpochs.any { ep -> ep != displayedEpoch && ep !in supersededUpgradeEpochs } ||
                            (displayedTokenKey != null &&
                                displayedTokenKey in tokenRequiredCandidates &&
                                displayed.confirmClientCompat.isNullOrBlank() &&
                                SpatialServerSettingsModel.canStartUpdate(displayed))
                        )
                    if (contradictsDisplayed) {
                        state.update { current ->
                            val curSs = current.serverSettings
                            current.copy(
                                serverSettings = curSs.copy(
                                    updatesStatusStale = true,
                                    pendingCompatConfirmStatus = null,
                                    pendingCompatNow = false,
                                    updatesError = curSs.updatesError ?: "server_update_sync_stale",
                                ),
                            )
                        }
                    }
                }
            }
        }
        return status
    }

    /** Caller MUST hold [hubStorageLock]. Records a committed (or provisional post-PUT) auto-update write. */
    private fun recordCommittedAutoWriteLocked(
        writtenStatus: HubUpdateStatus,
    ) {
        val epoch = writtenStatus.upgrade?.epoch?.raw?.trim().orEmpty()
        val rev = writtenStatus.upgrade?.revision ?: 0
        if (epoch.isNotEmpty() && rev > 0) {
            lastCommittedAutoWrite = AutoWriteSnapshot(
                epoch = epoch,
                revision = rev,
                auto = writtenStatus.auto,
            )
        } else if (epoch.isEmpty() && rev == 0) {
            lastCommittedAutoWrite = AutoWriteSnapshot(
                epoch = "",
                revision = 0,
                auto = writtenStatus.auto,
            )
        }
    }

    /** Caller MUST hold [hubStorageLock]. True when a same-revision or epochless opposite-polarity broadcast contradicts our active auto-update anchor. */
    private fun isConflictingSameRevisionAutoBroadcastLocked(update: HubUpdateStatus): Boolean {
        val lastWrite = lastCommittedAutoWrite ?: return false
        if (update.auto == lastWrite.auto) return false
        val upg = update.upgrade
        val epoch = upg?.epoch?.raw?.trim().orEmpty()
        val rev = upg?.revision ?: 0
        return if (lastWrite.epoch.isNotEmpty() && lastWrite.revision > 0) {
            epoch == lastWrite.epoch && rev == lastWrite.revision
        } else {
            lastWrite.epoch.isEmpty() && epoch.isEmpty() && rev == 0
        }
    }

    /** Caller MUST hold [hubStorageLock]. Updates auto-write replay guards once authoritative HTTP confirms [status]. */
    private fun reconcileAutoWriteSnapshotWithHttpLocked(
        status: HubUpdateStatus,
    ) {
        val epoch = status.upgrade?.epoch?.raw?.trim().orEmpty()
        val rev = status.upgrade?.revision ?: 0
        val lastWrite = lastCommittedAutoWrite
        if (epoch.isNotEmpty() && rev > 0) {
            // Preserve/re-anchor authoritative controlled auto-update state across revision and epoch
            // advances so a delayed same-revision opposite-polarity broadcast requires HTTP verification.
            lastCommittedAutoWrite = AutoWriteSnapshot(
                epoch = epoch,
                revision = rev,
                auto = status.auto,
            )
            return
        }
        if (lastWrite == null) return
        lastCommittedAutoWrite = AutoWriteSnapshot(
            epoch = "",
            revision = 0,
            auto = status.auto,
        )
    }

    /** Caller MUST hold [hubStorageLock]. Records an epoch/revision watermark from an HTTP or push payload. */
    private fun recordObservedUpgradeRevisionLocked(
        status: HubUpdateStatus?,
        authoritativeHttp: Boolean = false,
        causalSnapshot: HttpCausalSnapshot = HttpCausalSnapshot(),
    ) {
        if (status == null) return
        val upg = status.upgrade
        val epoch = upg?.epoch?.raw?.trim().orEmpty()
        val effectiveRetireCandidates = causalSnapshot.retireCandidates.filterTo(HashSet()) { candidate ->
            val observedSeq = latestEpochObservationSeqByEpoch[candidate] ?: 0L
            val snapshotSeq = causalSnapshot.retireCandidateObservationSeqs[candidate] ?: 0L
            observedSeq <= snapshotSeq
        }
        if (epoch.isEmpty()) {
            if (authoritativeHttp) {
                // Per docs/operations/hub-update.md: an authoritative read with no epoch / no `upgrade`
                // retires ONLY causally prior epochs observed before the HTTP call started (never a new
                // controlled epoch broadcast or higher revision that arrived while the HTTP call was still in flight).
                effectiveRetireCandidates.forEach { supersededUpgradeEpochs += it }
                unconfirmedBroadcastEpochs.removeAll(effectiveRetireCandidates)
                if (authoritativeUpgradeEpoch in effectiveRetireCandidates) {
                    authoritativeUpgradeEpoch = null
                }
                if (observedControlledEpoch in effectiveRetireCandidates) {
                    observedControlledEpoch = null
                }
                clearCausallyPriorUnfamiliarBlocksLocked(effectiveRetireCandidates, causalSnapshot.unfamiliarBlockSeq)
            }
            return
        }
        if (epoch in supersededUpgradeEpochs) return
        if (authoritativeHttp) {
            effectiveRetireCandidates.forEach { candidate ->
                if (candidate != epoch) {
                    supersededUpgradeEpochs += candidate
                }
            }
            unconfirmedBroadcastEpochs.removeAll(effectiveRetireCandidates)
            unconfirmedBroadcastEpochs.remove(epoch)
            authoritativeUpgradeEpoch = epoch
            if (observedControlledEpoch in effectiveRetireCandidates || observedControlledEpoch == epoch) {
                observedControlledEpoch = null
            }
            // Authoritative HTTP confirmed the live epoch: clear ONLY unfamiliar-epoch replay blocks
            // established before this HTTP call started so blocks from later in-flight broadcasts stay active.
            clearCausallyPriorUnfamiliarBlocksLocked(effectiveRetireCandidates + epoch, causalSnapshot.unfamiliarBlockSeq)
        } else {
            if (authoritativeUpgradeEpoch == null && observedControlledEpoch == null && !hasUnresolvedControlledEpochLocked()) {
                observedControlledEpoch = epoch
            }
            if (epoch != authoritativeUpgradeEpoch) {
                unconfirmedBroadcastEpochs += epoch
            }
        }
        val rev = upg?.revision ?: 0
        val prevRev = maxUpgradeRevisionByEpoch[epoch]
        if (rev > 0 && (prevRev == null || rev > prevRev)) {
            maxUpgradeRevisionByEpoch[epoch] = rev
            epochObservationSeq += 1L
            latestEpochObservationSeqByEpoch[epoch] = epochObservationSeq
        } else if (epoch !in latestEpochObservationSeqByEpoch) {
            epochObservationSeq += 1L
            latestEpochObservationSeqByEpoch[epoch] = epochObservationSeq
        }
    }

    /** Caller MUST hold [hubStorageLock]. True when a source-epoch replay block or unconfirmed epoch newer than [causalSnapshot] invalidates [status]. */
    private fun hasNewerUnfamiliarBlockForStatusLocked(
        status: HubUpdateStatus?,
        causalSnapshot: HttpCausalSnapshot,
    ): Boolean {
        if (status == null) return false
        val epoch = status.upgrade?.epoch?.raw?.trim().orEmpty()
        val hasNewerOtherEpoch = unconfirmedBroadcastEpochs.any { ep ->
            if (ep == epoch || ep in supersededUpgradeEpochs) return@any false
            if (ep !in causalSnapshot.retireCandidates) return@any true
            val observedSeq = latestEpochObservationSeqByEpoch[ep] ?: 0L
            val snapshotSeq = causalSnapshot.retireCandidateObservationSeqs[ep] ?: 0L
            observedSeq > snapshotSeq
        } || causalSnapshot.retireCandidates.any { ep ->
            if (ep == epoch || ep in supersededUpgradeEpochs) return@any false
            val observedSeq = latestEpochObservationSeqByEpoch[ep] ?: 0L
            val snapshotSeq = causalSnapshot.retireCandidateObservationSeqs[ep] ?: 0L
            observedSeq > snapshotSeq
        }
        if (hasNewerOtherEpoch) return true
        val ambigSeq = pendingAmbiguousAutoWriteBlockSeq
        if (ambigSeq != null && ambigSeq > causalSnapshot.unfamiliarBlockSeq) return true
        return pendingUnfamiliarSourceEpochs.values.any { blockSeq ->
            blockSeq > causalSnapshot.unfamiliarBlockSeq
        }
    }

    /** Caller MUST hold [hubStorageLock]. True when stale UI state, higher revision watermarks, or newer replay/epoch evidence invalidates dispatching a mutation against [baseline]. */
    private fun isMutationBaselineInvalidatedLocked(
        baseline: HubUpdateStatus?,
        causalSnapshot: HttpCausalSnapshot,
        requireMissingCompatTokenCheck: Boolean = false,
        providedConfirmClientCompat: String? = null,
    ): Boolean {
        if (state.value.serverSettings.updatesStatusStale) return true
        if (pendingAmbiguousAutoWriteBlockSeq != null) return true
        if (baseline == null) return false
        if (isBehindObservedRevisionLocked(baseline)) return true
        if (hasNewerUnfamiliarBlockForStatusLocked(baseline, causalSnapshot)) return true
        val epoch = baseline.upgrade?.epoch?.raw?.trim().orEmpty()
        if (epoch.isNotEmpty() && epoch in pendingUnfamiliarSourceEpochs) return true
        if (epoch.isEmpty() && hasUnresolvedControlledEpochLocked()) return true
        if (unconfirmedBroadcastEpochs.any { ep -> ep != epoch && ep !in supersededUpgradeEpochs }) return true
        if (requireMissingCompatTokenCheck && providedConfirmClientCompat.isNullOrBlank()) {
            val key = SpatialServerSettingsModel.tokenRequirementKey(baseline)
            if (key != null &&
                key in tokenRequiredCandidates &&
                baseline.confirmClientCompat.isNullOrBlank() &&
                SpatialServerSettingsModel.canStartUpdate(baseline)
            ) {
                return true
            }
        }
        return false
    }

    /** Caller MUST hold [hubStorageLock]. True when [status] belongs to a superseded epoch or an older same-epoch revision. */
    private fun isBehindObservedRevisionLocked(status: HubUpdateStatus?): Boolean {
        val upg = status?.upgrade ?: return false
        val epoch = upg.epoch.raw.trim()
        if (epoch.isEmpty()) return false
        if (epoch in supersededUpgradeEpochs) return true
        val maxRev = maxUpgradeRevisionByEpoch[epoch] ?: return false
        return maxRev > 0 && upg.revision < maxRev
    }

    /**
     * Caller MUST hold [hubStorageLock]. Returns the currently active controlled upgrade epoch, preferring
     * the HTTP-established [authoritativeUpgradeEpoch] and falling back to an accepted controlled broadcast's
     * epoch so a delayed epochless broadcast can never clear a broadcast-delivered controlled hard block.
     */
    private fun establishedUpgradeEpochLocked(): String? =
        authoritativeUpgradeEpoch
            ?: observedControlledEpoch
            ?: state.value.serverSettings.updateStatus?.upgrade?.epoch?.raw?.trim()?.takeIf(String::isNotEmpty)

    /** Caller MUST hold [hubStorageLock]. True when any non-superseded controlled broadcast epoch awaits HTTP confirmation. */
    private fun hasUnresolvedControlledEpochLocked(): Boolean =
        unconfirmedBroadcastEpochs.any { it !in supersededUpgradeEpochs }

    /**
     * Caller MUST hold [hubStorageLock]. True when a WebSocket broadcast drops an established epoch
     * (`upgrade == null` / blank epoch), carries a different non-superseded epoch from [establishedUpgradeEpochLocked],
     * or arrives while an unresolved controlled broadcast epoch awaits HTTP reconciliation after an epochless read.
     * Legacy hubs with no established or unresolved controlled epoch return false.
     */
    private fun isUnfamiliarBroadcastEpochLocked(status: HubUpdateStatus?): Boolean {
        if (status == null) return false
        val currentEpoch = establishedUpgradeEpochLocked()
        if (currentEpoch == null) return hasUnresolvedControlledEpochLocked()
        val epoch = status.upgrade?.epoch?.raw?.trim().orEmpty()
        if (epoch.isEmpty()) return true
        return epoch != currentEpoch && epoch !in supersededUpgradeEpochs
    }

    /** Caller MUST hold [hubStorageLock]. */
    private fun recordTokenRequirementLocked(
        status: HubUpdateStatus?,
        authoritativeHttp: Boolean = false,
        causalSnapshot: HttpCausalSnapshot = HttpCausalSnapshot(),
    ) {
        recordObservedUpgradeRevisionLocked(
            status = status,
            authoritativeHttp = authoritativeHttp,
            causalSnapshot = causalSnapshot,
        )
        if (status != null && !status.confirmClientCompat.isNullOrBlank()) {
            SpatialServerSettingsModel.tokenRequirementKey(status)?.let(tokenRequiredCandidates::add)
        }
    }
    private var activePreflightConfirmToken: String? = null
    private var activePreflightExpectedUpgrade: persona.core.contracts.generated.HubUpgradeStatus? = null
    private var activePreflightExpectedRawToken: String? = null
    private var preflightInvalidatedByPush: Boolean = false
    private var activeCancelExpectedTarget: UpdateCancelTarget? = null
    private var cancelInvalidatedByPush: Boolean = false
    private val revokingJobsByDevice = LinkedHashMap<String, Job>()

    /** Caller MUST hold [hubStorageLock]. */
    private fun clearActivePreflightLocked() {
        activePreflightExpectedCandidate = null
        activePreflightConfirmToken = null
        activePreflightExpectedUpgrade = null
        activePreflightExpectedRawToken = null
        preflightInvalidatedByPush = false
        activeCancelExpectedTarget = null
        cancelInvalidatedByPush = false
    }

    /** Caller MUST hold [hubStorageLock]. */
    private fun isStatusCompatibleWithActiveCancelLocked(status: HubUpdateStatus): Boolean {
        val target = activeCancelExpectedTarget ?: return true
        return SpatialServerSettingsModel.canCancelUpdate(status) &&
            SpatialServerSettingsModel.cancelTarget(status) == target
    }

    /** Caller MUST hold [hubStorageLock]. */
    private fun isStatusCompatibleWithActivePreflightLocked(status: HubUpdateStatus): Boolean {
        val expectedFp = activePreflightExpectedCandidate
        val confirmTok = activePreflightConfirmToken
        val statusFp = SpatialServerSettingsModel.candidateFingerprint(status)
        val statusTok = status.confirmClientCompat?.trim()?.takeIf(String::isNotEmpty)
        val sameReleaseMeta = statusFp != null &&
            expectedFp != null &&
            statusFp.releaseOnly() == expectedFp.releaseOnly() &&
            statusFp.bad == expectedFp.bad &&
            statusFp.held == expectedFp.held
        val compatMatch = SpatialServerSettingsModel.isMatchingCompatUpgrade(
            incoming = status.upgrade,
            authorized = activePreflightExpectedUpgrade,
            incomingHasToken = statusTok != null,
        )
        return if (confirmTok != null) {
            sameReleaseMeta &&
                status.canUpdate &&
                !status.isHardBlocked &&
                !SpatialServerSettingsModel.isInProgress(status) &&
                !SpatialServerSettingsModel.isFailedStatus(status) &&
                compatMatch &&
                (statusTok == null || statusTok == confirmTok)
        } else {
            sameReleaseMeta &&
                SpatialServerSettingsModel.canStartUpdate(status) &&
                compatMatch &&
                (statusTok == null || statusTok == activePreflightExpectedRawToken)
        }
    }

    private fun pendingCompatFromStatusLocked(status: HubUpdateStatus): HubUpdateStatus? {
        if (!SpatialServerSettingsModel.canConfirmClientCompat(status)) {
            if (status.confirmClientCompat.isNullOrBlank()) {
                val sameCandidate = dismissedCompatCandidate != null &&
                    SpatialServerSettingsModel.candidateFingerprint(status)?.releaseOnly() == dismissedCompatCandidate?.releaseOnly()
                val sameImpact = status.isClientCompatWarning &&
                    (status.upgrade == null ||
                        SpatialServerSettingsModel.isMatchingCompatUpgrade(
                            incoming = status.upgrade,
                            authorized = dismissedCompatUpgrade,
                            incomingHasToken = false,
                        ))
                // Preserve dismissal across tokenless status refreshes for the exact same candidate & compat impact
                // so a subsequent check returning the original dismissed token does not reopen the banner.
                if (!sameCandidate || !sameImpact) {
                    dismissedCompatToken = null
                    dismissedCompatCandidate = null
                    dismissedCompatUpgrade = null
                }
            }
            return null
        }
        val token = status.confirmClientCompat?.trim()?.takeIf(String::isNotEmpty) ?: return null
        val fp = SpatialServerSettingsModel.candidateFingerprint(status)
        if (token == dismissedCompatToken &&
            fp?.releaseOnly() == dismissedCompatCandidate?.releaseOnly() &&
            status.upgrade == dismissedCompatUpgrade
        ) {
            return null
        }
        dismissedCompatToken = null
        dismissedCompatCandidate = null
        dismissedCompatUpgrade = null
        return status
    }

    /** Caller MUST hold [hubStorageLock]. */
    fun clearLocked() {
        updatesSeq += 1L
        updateHistorySeq += 1L
        devicesSeq += 1L
        notificationsSeq += 1L
        revokeEpoch += 1L
        dismissedCompatToken = null
        dismissedCompatCandidate = null
        dismissedCompatUpgrade = null
        resetPushBufferLocked()
        tokenRequiredCandidates.clear()
        authoritativeUpgradeEpoch = null
        observedControlledEpoch = null
        unconfirmedBroadcastEpochs.clear()
        supersededUpgradeEpochs.clear()
        unfamiliarEpochBlockSeq = 0L
        pendingUnfamiliarSourceEpochs.clear()
        pendingAmbiguousAutoWriteBlockSeq = null
        maxUpgradeRevisionByEpoch.clear()
        epochObservationSeq = 0L
        latestEpochObservationSeqByEpoch.clear()
        lastCommittedAutoWrite = null
        clearActivePreflightLocked()
        updatesJob?.cancel()
        updatesJob = null
        updateHistoryJob?.cancel()
        updateHistoryJob = null
        devicesJob?.cancel()
        devicesJob = null
        notificationsJob?.cancel()
        notificationsJob = null
        activeUpdatesOp = ActiveUpdatesOp.None
        activeUpdatesDispatchedWrite = false
        activeNotifOp = ActiveNotifOp.None
        quietHoursDraftRevision = 0L
        failedQuietHoursDraftRevision = null
        protectedDraftRevisionAfterAmbiguousSave = null
        inFlightQuietHoursTarget = null
        pendingAmbiguousQuietTargets.clear()
        revokingJobsByDevice.values.forEach { it.cancel() }
        revokingJobsByDevice.clear()
    }

    /** Caller MUST hold [hubStorageLock]. Fences update, device, and notification operations whenever the verified route changes or drops. */
    fun onHubRouteChangedLocked(hubGen: Long) {
        if (currentGenLocked() != hubGen) return
        val currentSettings = state.value.serverSettings
        val hadActiveUpdateOp = updatesJob?.isActive == true ||
            activeUpdatesOp != ActiveUpdatesOp.None ||
            currentSettings.updatesLoading ||
            currentSettings.updatesBusy ||
            currentSettings.updatesChecking
        val hadActiveHistoryJob = updateHistoryJob?.isActive == true
        val interruptedUpdateOp = activeUpdatesOp
        val interruptedDispatchedWrite = activeUpdatesDispatchedWrite
        updatesSeq += 1L
        updateHistorySeq += 1L
        devicesSeq += 1L
        notificationsSeq += 1L
        revokeEpoch += 1L
        updatesJob?.cancel()
        updatesJob = null
        updateHistoryJob?.cancel()
        updateHistoryJob = null
        activeUpdatesOp = ActiveUpdatesOp.None
        activeUpdatesDispatchedWrite = false
        clearActivePreflightLocked()
        if (hadActiveUpdateOp) {
            consumeResidualPushConflictLocked(
                committedStatus = null,
                previousStatus = currentSettings.updateStatus,
            )
            if (interruptedUpdateOp == ActiveUpdatesOp.AutoWrite && interruptedDispatchedWrite) {
                unfamiliarEpochBlockSeq += 1L
                pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
            }
        }
        val interruptedDevicesRefresh = devicesJob?.isActive == true
        devicesJob?.cancel()
        devicesJob = null
        notificationsJob?.cancel()
        notificationsJob = null
        val interruptedNotifOp = activeNotifOp
        activeNotifOp = ActiveNotifOp.None
        revokingJobsByDevice.values.forEach { it.cancel() }
        revokingJobsByDevice.clear()
        val affectedQuietSave = interruptedNotifOp == ActiveNotifOp.QuietHoursWrite
        if (affectedQuietSave && state.value.serverSettings.hubGeneration == hubGen) {
            failedQuietHoursDraftRevision = quietHoursDraftRevision
            inFlightQuietHoursTarget?.let(pendingAmbiguousQuietTargets::add)
        }
        inFlightQuietHoursTarget = null
        state.update { current ->
            val ss = current.serverSettings
            if (ss.hubGeneration != hubGen) {
                current
            } else {
                // Only mark the subsystem(s) actually touched by the interrupted operation uncertain/failed
                // so a route change during an unrelated low-distraction write never wipes unsaved quiet-hours drafts.
                val affectedDevicePrefs = interruptedNotifOp == ActiveNotifOp.Refresh ||
                    interruptedNotifOp == ActiveNotifOp.DevicePrefsWrite ||
                    interruptedNotifOp == ActiveNotifOp.QuietHoursWrite
                val affectedLowDistraction = interruptedNotifOp == ActiveNotifOp.Refresh ||
                    interruptedNotifOp == ActiveNotifOp.LowDistractionWrite
                val interruptedDevices = interruptedDevicesRefresh || ss.devicesLoading
                val uncertainRevokes = ss.revokingDeviceIds.associateWith { "settings_err_uncertain" }
                current.copy(
                    serverSettings = ss.copy(
                        updatesLoading = if (hadActiveUpdateOp) false else ss.updatesLoading,
                        updatesBusy = if (hadActiveUpdateOp) false else ss.updatesBusy,
                        updatesChecking = if (hadActiveUpdateOp) false else ss.updatesChecking,
                        updatesStatusStale = if (hadActiveUpdateOp) true else ss.updatesStatusStale,
                        updateHistoryStale = if (hadActiveUpdateOp || hadActiveHistoryJob) true else ss.updateHistoryStale,
                        pendingCompatConfirmStatus = if (hadActiveUpdateOp) null else ss.pendingCompatConfirmStatus,
                        pendingCompatNow = if (hadActiveUpdateOp) false else ss.pendingCompatNow,
                        updatesError = if (hadActiveUpdateOp) {
                            if (interruptedDispatchedWrite) "settings_err_uncertain" else "hub_err_transport"
                        } else {
                            ss.updatesError
                        },
                        devicesLoading = false,
                        pendingRevokeDeviceId = null,
                        revokingDeviceIds = emptySet(),
                        devicesError = when {
                            uncertainRevokes.isNotEmpty() -> "settings_err_uncertain"
                            interruptedDevices -> "hub_err_transport"
                            else -> ss.devicesError
                        },
                        deviceRevokeErrors = ss.deviceRevokeErrors + uncertainRevokes,
                        notificationsLoading = false,
                        notificationsBusy = false,
                        devicePrefsFetchFailed = if (affectedDevicePrefs) true else ss.devicePrefsFetchFailed,
                        lowDistractionFetchFailed = if (affectedLowDistraction) true else ss.lowDistractionFetchFailed,
                        quietHoursSaveFailed = if (affectedQuietSave) true else ss.quietHoursSaveFailed,
                    ),
                )
            }
        }
    }

    private data class ResolvedUpdatesApi(
        val api: HubUpdates,
        val connection: OkHttpHubConnection?,
        val isRouteCurrent: () -> Boolean,
    )

    /**
     * Route-pinned [HubUpdates] client for SpacePro: pins every `/api/v1/hub/update*` request to the
     * verified [expectedRoute] captured before preflight so a dropped/replaced route never causes
     * `OkHttpHubConnection.awaitRoute()` to silently dispatch a reviewed Install/Cancel/Auto mutation
     * across a route change.
     */
    private class RouteBoundHttpHubUpdates(
        private val connection: OkHttpHubConnection,
        private val expectedRoute: HubRoute,
        private val isRouteCurrent: () -> Boolean,
    ) : HubUpdates {
        override suspend fun status(): HubUpdateStatus = try {
            read(call(BASE, "GET"), HubUpdateStatus.serializer())
        } catch (failure: HubFailure) {
            if (failure.status == 404) throw HubUpdatesUnsupported()
            throw failure
        }

        override suspend fun check(): HubUpdateStatus = check(preview = false)

        override suspend fun check(preview: Boolean): HubUpdateStatus {
            val body = buildJsonObject { if (preview) put("preview", true) }
            val response = read(call("$BASE/check?async=1", "POST", body), JsonObject.serializer())
            val id = checkId(response) ?: return checkStatus(response)
            if (!CHECK_ID.matches(id)) throw HubFailure(HubError.Protocol)
            return withTimeoutOrNull(CHECK_WAIT_MILLIS) { awaitCheck(id) } ?: throw HubFailure(HubError.Timeout)
        }

        private suspend fun awaitCheck(id: String): HubUpdateStatus {
            while (true) {
                delay(CHECK_POLL_MILLIS)
                val encodedId = URLEncoder.encode(id, StandardCharsets.UTF_8.name()).replace("+", "%20")
                val response = read(call("$BASE/check/$encodedId", "GET"), JsonObject.serializer())
                val pending = checkId(response) ?: return checkStatus(response)
                if (pending != id) throw HubFailure(HubError.Protocol)
            }
        }

        private fun checkId(response: JsonObject): String? =
            decode { response["check_id"]?.jsonPrimitive?.contentOrNull }

        private fun checkStatus(response: JsonObject): HubUpdateStatus =
            decode { JsonCodec.decodeFromJsonElement(HubUpdateStatus.serializer(), response) }

        override suspend fun start(now: Boolean): HubUpdateStatus = start(now, confirmClientCompat = null)

        override suspend fun start(now: Boolean, confirmClientCompat: String?): HubUpdateStatus = try {
            read(
                call(
                    BASE,
                    "POST",
                    buildJsonObject {
                        if (now) put("now", true)
                        confirmClientCompat?.takeIf { it.isNotBlank() }?.let { put("confirm_client_compat", it) }
                    },
                ),
                HubUpdateStatus.serializer(),
            )
        } catch (failure: HubFailure) {
            if (failure.status == 409) {
                decodeConflictStatus(failure.body)?.let { throw HubUpdateConflictException(it) }
            }
            throw failure
        }

        private fun decodeConflictStatus(raw: String?): HubUpdateStatus? {
            if (raw.isNullOrBlank()) return null
            val obj = runCatching { JsonCodec.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return null
            if ("upgrade" !in obj && "confirm_client_compat" !in obj && "can_update" !in obj) return null
            return runCatching { JsonCodec.decodeFromJsonElement(HubUpdateStatus.serializer(), obj) }.getOrNull()
        }

        override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?): HubUpdateStatus =
            settings(auto, noticeSeen, hideUpdateNotice = null, source = null)

        override suspend fun settings(
            auto: Boolean?,
            noticeSeen: Boolean?,
            hideUpdateNotice: Boolean?,
        ): HubUpdateStatus = settings(auto, noticeSeen, hideUpdateNotice, source = null)

        override suspend fun settings(
            auto: Boolean?,
            noticeSeen: Boolean?,
            hideUpdateNotice: Boolean?,
            source: String?,
        ): HubUpdateStatus = try {
            read(
                call(
                    "$BASE/settings",
                    "PUT",
                    buildJsonObject {
                        auto?.let { put("auto", it) }
                        noticeSeen?.let { put("auto_notice_seen", it) }
                        hideUpdateNotice?.let { put("hide_update_notice", it) }
                        source?.let { put("source", it) }
                    },
                ),
                HubUpdateStatus.serializer(),
            )
        } catch (failure: HubFailure) {
            if (failure.status in UNSUPPORTED_STATUSES) throw HubUpdateActionUnsupportedException()
            throw failure
        }

        override suspend fun cancel(): HubUpdateStatus = try {
            read(call("$BASE/cancel", "POST", JsonObject(emptyMap())), HubUpdateStatus.serializer())
        } catch (failure: HubFailure) {
            if (failure.status in UNSUPPORTED_STATUSES) throw HubUpdateActionUnsupportedException()
            throw failure
        }

        override suspend fun history(): List<HubUpdateRecord> {
            val list = read(call("$BASE/history", "GET"), JsonObject.serializer())["history"]
            return if (list == null || list is JsonNull) {
                emptyList()
            } else {
                decode { JsonCodec.decodeFromJsonElement(ListSerializer(HubUpdateRecord.serializer()), list) }
            }
        }

        private fun <T> read(body: String, serializer: KSerializer<T>): T =
            decode { JsonCodec.decodeFromString(serializer, body) }

        private inline fun <T> decode(block: () -> T): T = try {
            block()
        } catch (error: SerializationException) {
            throw HubFailure(HubError.Protocol, cause = error)
        } catch (error: IllegalArgumentException) {
            throw HubFailure(HubError.Protocol, cause = error)
        }

        private suspend fun call(path: String, method: String, body: JsonObject? = null): String {
            if (!isRouteCurrent()) throw HubFailure(HubError.NoNetwork)
            return connection.request(
                path = path,
                method = method,
                body = body?.toString()?.toRequestBody(JSON_MEDIA_TYPE),
                expectedRoute = expectedRoute,
            ).use { response ->
                if (!isRouteCurrent()) throw CancellationException("Hub route changed")
                if (!response.isSuccessful) throw HubFailure.from(response)
                response.body?.string().orEmpty()
            }
        }

        private companion object {
            const val BASE = "/api/v1/hub/update"
            val CHECK_ID = Regex("[0-9a-f]{32}")
            const val CHECK_POLL_MILLIS = 2_000L
            const val CHECK_WAIT_MILLIS = 13 * 60_000L
            val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()
            val UNSUPPORTED_STATUSES = setOf(404, 405, 501)
        }
    }

    private fun buildUpdatesApiLocked(hubGen: Long): ResolvedUpdatesApi? {
        hubUpdatesOverride?.let {
            val routeCheck = updatesRouteCurrentOverrideForTest
            return ResolvedUpdatesApi(
                api = it,
                connection = null,
                isRouteCurrent = { isCurrentHubGen(hubGen) && (routeCheck?.invoke() ?: true) },
            )
        }
        val conn = activeLiveConnectionLocked() ?: return null
        val route = conn.route.value ?: return null
        val isRouteCurrent: () -> Boolean = {
            isCurrentHubGen(hubGen) &&
                synchronized(hubStorageLock) { activeLiveConnectionLocked() === conn } &&
                conn.route.value === route
        }
        return ResolvedUpdatesApi(
            api = RouteBoundHttpHubUpdates(
                connection = conn,
                expectedRoute = route,
                isRouteCurrent = isRouteCurrent,
            ),
            connection = conn,
            isRouteCurrent = isRouteCurrent,
        )
    }

    private data class ResolvedDeviceApi(
        val api: DeviceSettings,
        val connection: OkHttpHubConnection?,
        val hasDeviceId: Boolean,
        val isRouteCurrent: () -> Boolean,
        val savePartialPreferences: (suspend (input: Boolean?, done: DoneNotification?) -> DeviceNotificationPreferences)? = null,
    )

    private fun decodeDeviceNotificationPreferences(data: JsonObject): DeviceNotificationPreferences {
        val doneWire = (data["done"] as? JsonPrimitive)?.contentOrNull
        val quietObj = data["quiet"] as? JsonObject
        val mutedValue = data["muted_managers"]
        return DeviceNotificationPreferences(
            input = (data["input"] as? JsonPrimitive)?.booleanOrNull ?: throw HubFailure(HubError.Protocol),
            done = DoneNotification.entries.firstOrNull { it.wire == doneWire } ?: throw HubFailure(HubError.Protocol),
            lockDetails = (data["lock_details"] as? JsonPrimitive)?.booleanOrNull ?: false,
            longTurnSeconds = (data["long_turn_seconds"] as? JsonPrimitive)?.intOrNull,
            doneDelaySeconds = (data["done_delay_seconds"] as? JsonPrimitive)?.intOrNull,
            liveActivity = (data["live_activity"] as? JsonPrimitive)?.booleanOrNull ?: true,
            muteWhileDesktop = (data["mute_while_desktop"] as? JsonPrimitive)?.booleanOrNull,
            mutedManagers = when (mutedValue) {
                is JsonArray -> mutedValue.mapNotNull { (it as? JsonPrimitive)?.contentOrNull?.takeIf(String::isNotBlank) }
                JsonNull -> emptyList()
                else -> null
            },
            quiet = quietObj?.let { q ->
                QuietHours(
                    enabled = (q["enabled"] as? JsonPrimitive)?.booleanOrNull ?: false,
                    start = (q["start"] as? JsonPrimitive)?.contentOrNull?.takeIf { QuietHours.minutes(it) != null }
                        ?: QuietHours.DEFAULT_START,
                    end = (q["end"] as? JsonPrimitive)?.contentOrNull?.takeIf { QuietHours.minutes(it) != null }
                        ?: QuietHours.DEFAULT_END,
                    tz = (q["tz"] as? JsonPrimitive)?.contentOrNull?.takeIf(String::isNotBlank),
                )
            },
            translate = (data["translate"] as? JsonObject)?.let {
                runCatching { JsonCodec.decodeFromJsonElement(HubTranslatePrefs.serializer(), it) }.getOrNull()
            },
        )
    }

    private fun buildDeviceApiLocked(hubGen: Long): ResolvedDeviceApi? {
        deviceSettingsOverride?.let {
            return ResolvedDeviceApi(
                api = it,
                connection = null,
                hasDeviceId = true,
                isRouteCurrent = { isCurrentHubGen(hubGen) },
                savePartialPreferences = partialDevicePrefsSaveOverride,
            )
        }
        val conn = activeLiveConnectionLocked() ?: return null
        // Require a verified connection route; never fall back to an unverified stored URL during reconnection or mismatch.
        val route = conn.route.value ?: return null
        val address = route.endpoint.url.takeIf(String::isNotBlank) ?: return null
        val token = activeTokenLocked()?.takeIf(String::isNotBlank) ?: return null
        val deviceId = activeDeviceIdLocked()?.trim().orEmpty()
        val isRouteCurrent: () -> Boolean = {
            isCurrentHubGen(hubGen) &&
                synchronized(hubStorageLock) { activeLiveConnectionLocked() === conn } &&
                conn.route.value === route
        }
        val api = HttpDeviceSettings(
            baseUrl = address,
            token = token,
            preferenceDeviceId = deviceId,
            client = conn.http.client,
            isCurrent = isRouteCurrent,
        )
        val partialSaver: (suspend (Boolean?, DoneNotification?) -> DeviceNotificationPreferences)? =
            if (deviceId.isEmpty()) {
                null
            } else {
                { input, done ->
                    if (!isRouteCurrent()) throw CancellationException("Pairing or route changed")
                    val path = HttpUrl.Builder()
                        .scheme("https")
                        .host("hub.local")
                        .addPathSegment("api")
                        .addPathSegment("v1")
                        .addPathSegment("devices")
                        .addPathSegment(deviceId)
                        .addPathSegment("prefs")
                        .build()
                        .encodedPath
                    val payload = SpatialServerSettingsModel.partialNotificationPrefsPayload(
                        input = input,
                        done = done,
                    )
                    val body = payload.toString().toRequestBody("application/json; charset=utf-8".toMediaType())
                    conn.request(
                        path = path,
                        method = "PUT",
                        body = body,
                        expectedRoute = route,
                    ).use { response ->
                        if (!isRouteCurrent()) throw CancellationException("Pairing or route changed")
                        if (!response.isSuccessful) throw HubFailure.from(response)
                        val text = response.body?.string().orEmpty()
                        val obj = try {
                            if (text.isBlank()) JsonObject(emptyMap()) else JsonCodec.parseToJsonElement(text).jsonObject
                        } catch (error: SerializationException) {
                            throw HubFailure(HubError.Protocol, cause = error)
                        } catch (error: IllegalArgumentException) {
                            throw HubFailure(HubError.Protocol, cause = error)
                        }
                        decodeDeviceNotificationPreferences(obj)
                    }
                }
            }
        return ResolvedDeviceApi(
            api = api,
            connection = conn,
            hasDeviceId = deviceId.isNotEmpty(),
            isRouteCurrent = isRouteCurrent,
            savePartialPreferences = partialSaver,
        )
    }

    private fun isUnavailableMode(mode: WorkspaceMode): Boolean =
        mode == WorkspaceMode.Unpaired || (mode as? WorkspaceMode.Live)?.connectionState == ConnectionState.Revoked

    private class HubUpdateSyncStaleException : IllegalStateException("server_update_sync_stale")

    private fun formatSettingsError(
        err: Throwable,
        languageTag: String,
        isWrite: Boolean = false,
    ): String {
        if (err is HubUpdateSyncStaleException) return "server_update_sync_stale"
        val formatted = SpatialErrorFormatting.formatUserFacingError(
            error = err,
            languageTag = languageTag,
            includeDeliveryDoubt = isWrite,
        )
        if (isWrite && formatted == "hub_err_unknown") {
            return "settings_err_uncertain"
        }
        return formatted
    }

    private fun handlePairingExpired(
        err: Throwable?,
        hubGen: Long,
        conn: OkHttpHubConnection?,
        isRouteCurrent: (() -> Boolean)? = null,
    ) {
        if (err is HubFailure && err.kind == HubError.PairingExpired && conn != null) {
            val stillCurrent = synchronized(hubStorageLock) {
                currentGenLocked() == hubGen && activeLiveConnectionLocked() === conn
            } && (isRouteCurrent == null || isRouteCurrent())
            if (stillCurrent) conn.revoke()
        }
    }

    private suspend fun <T> runNetworkCall(isOverride: Boolean, block: suspend () -> T): T =
        if (isOverride) block() else withContext(ioDispatcher) { block() }

    /** Caller MUST hold [hubStorageLock]. Cancels any in-flight background history refresh and returns its fenced sequence. */
    private fun invalidateUpdateHistoryLocked(): Long {
        updateHistorySeq += 1L
        updateHistoryJob?.cancel()
        updateHistoryJob = null
        return updateHistorySeq
    }

    private fun shouldInvalidateHistoryOnPush(
        prev: HubUpdateStatus?,
        next: HubUpdateStatus,
    ): Boolean {
        val prevInProgress = SpatialServerSettingsModel.isInProgress(prev)
        val nextInProgress = SpatialServerSettingsModel.isInProgress(next)
        if (prevInProgress && !nextInProgress) return true
        if (prev != null && (prev.version != next.version || prev.build != next.build)) return true
        val prevAttempt = prev?.upgrade?.attempt?.id?.raw?.trim()?.takeIf(String::isNotEmpty)
        val nextAttempt = next.upgrade?.attempt?.id?.raw?.trim()?.takeIf(String::isNotEmpty)
        val prevCand = prev?.upgrade?.candidateId?.raw?.trim()?.takeIf(String::isNotEmpty)
        val nextCand = next.upgrade?.candidateId?.raw?.trim()?.takeIf(String::isNotEmpty)
        val prevLatest = prev?.latest?.let { it.version to it.build }
        val nextLatest = next.latest?.let { it.version to it.build }
        // A replacement download/install attempt (e.g. attempt A canceled and attempt B started) invalidates
        // history even though both statuses are in-progress on the same running version/build.
        if (prevInProgress && nextInProgress && (
                (prevAttempt != null && nextAttempt != null && prevAttempt != nextAttempt) ||
                    (prevCand != null && nextCand != null && prevCand != nextCand) ||
                    (prevLatest != null && nextLatest != null && prevLatest != nextLatest)
                )
        ) {
            return true
        }
        val nextState = next.state.trim().lowercase()
        val prevState = prev?.state?.trim()?.lowercase()
        val isTerminalOutcome = nextState == "updated" || nextState == "rolled_back" || nextState == "failed" || nextState == "held"
        if (!isTerminalOutcome) return false
        if (nextState != prevState) return true
        return prevAttempt != nextAttempt ||
            prevCand != nextCand ||
            prevLatest != nextLatest ||
            prev.error != next.error
    }

    private fun needsAuthorizedCompatRefreshForPush(
        update: HubUpdateStatus,
        redacted: Boolean,
        resolvedPendingCompat: HubUpdateStatus? = null,
    ): Boolean = redacted &&
        update.isClientCompatWarning &&
        SpatialServerSettingsModel.canStartUpdate(update) &&
        (update.confirmClientCompat.isNullOrBlank() ||
            (resolvedPendingCompat == null && update.upgrade?.affectedClients.isNullOrEmpty()))

    /** Applies a live `hub_update` server push, queuing it if an update read/write is currently in flight. */
    fun onHubUpdateEvent(
        update: HubUpdateStatus,
        redacted: Boolean = false,
        expectedHubGen: Long,
    ) {
        var historyRefreshSeq: Long? = null
        var triggerAuthoritativeRefresh = false
        synchronized(hubStorageLock) {
            if (!isCurrentHubGen(expectedHubGen)) return
            val mode = state.value.workspaceMode
            if (mode !is WorkspaceMode.Live || isUnavailableMode(mode)) return
            val ss = state.value.serverSettings
            // Drop delayed replays from superseded epochs OR older same-epoch revisions so they can never
            // overwrite a newer hard block, clear stale protection, or arm a superseded confirmation.
            if (isBehindObservedRevisionLocked(update) ||
                SpatialServerSettingsModel.isOlderUpgradeRevision(ss.updateStatus, update) ||
                SpatialServerSettingsModel.isOlderUpgradeRevision(activeReconcileBaselineStatus, update) ||
                SpatialServerSettingsModel.isOlderUpgradeRevision(deferredHubUpdatePush, update)
            ) {
                return
            }
            val unfamiliarEpoch = isUnfamiliarBroadcastEpochLocked(update)
            val redactedNeedsCompatRefresh = needsAuthorizedCompatRefreshForPush(update, redacted)
            val updateEpoch = update.upgrade?.epoch?.raw?.trim().orEmpty()
            val sourceEpochBlocked = !unfamiliarEpoch &&
                updateEpoch.isNotEmpty() &&
                updateEpoch in pendingUnfamiliarSourceEpochs
            if (unfamiliarEpoch) {
                establishedUpgradeEpochLocked()?.let { sourceEpoch ->
                    unfamiliarEpochBlockSeq += 1L
                    pendingUnfamiliarSourceEpochs[sourceEpoch] = unfamiliarEpochBlockSeq
                }
                // Record the unfamiliar epoch's observed revision watermark (without establishing it as
                // authoritative or superseding the current epoch) so stale HTTP reads for that epoch are rejected.
                recordObservedUpgradeRevisionLocked(update, authoritativeHttp = false)
            } else if (sourceEpochBlocked) {
                // Always record any newer source-epoch revision watermark, opposite-auto conflict barrier,
                // and redacted compatibility-warning recovery need BEFORE suppressing replay application so
                // neither an active cached Check nor an active op loses conflict or compatibility evidence.
                recordObservedUpgradeRevisionLocked(update, authoritativeHttp = false)
                if (isConflictingSameRevisionAutoBroadcastLocked(update)) {
                    unfamiliarEpochBlockSeq += 1L
                    pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
                }
                if (ss.updatesBusy || ss.updatesLoading) {
                    if (redactedNeedsCompatRefresh) {
                        deferredRedactedCompatWarningNeedsRefresh = true
                    }
                    return
                }
                if (pendingAmbiguousAutoWriteBlockSeq == null && !redactedNeedsCompatRefresh) {
                    return
                }
            } else {
                recordObservedUpgradeRevisionLocked(update, authoritativeHttp = false)
            }
            if (ss.updatesBusy || ss.updatesLoading) {
                if (!unfamiliarEpoch) {
                    recordTokenRequirementLocked(update, authoritativeHttp = false)
                }
                val reconciledBaseline = activeReconcileBaselineStatus
                val activeAmbigSeq = pendingAmbiguousAutoWriteBlockSeq
                if (!unfamiliarEpoch &&
                    !redactedNeedsCompatRefresh &&
                    reconciledBaseline != null &&
                    (activeAmbigSeq == null || activeReconcileConfirmedBlockSeq >= activeAmbigSeq) &&
                    deferredHubUpdatePush == null &&
                    SpatialServerSettingsModel.isEquivalentPushToStatus(update, reconciledBaseline)
                ) {
                    return
                }
                if (!unfamiliarEpoch && isConflictingSameRevisionAutoBroadcastLocked(update)) {
                    // Establish the reconciliation barrier BEFORE the active op's reconciliation consumes
                    // the push buffer so a failed recovery GET never loses buffered opposite-auto evidence,
                    // without letting a same-polarity push invalidate an already-causal recovery GET.
                    unfamiliarEpochBlockSeq += 1L
                    pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
                }
                if (redactedNeedsCompatRefresh) {
                    deferredRedactedCompatWarningNeedsRefresh = true
                }
                receivedAnyHubUpdatePushDuringOp = true
                deferredPushArrivalCount += 1
                if (SpatialServerSettingsModel.isInProgress(update)) {
                    deferredSawInProgressPush = true
                }
                val comparisonPrev = deferredHubUpdatePush ?: activeReconcileBaselineStatus ?: ss.updateStatus
                if (unfamiliarEpoch || shouldInvalidateHistoryOnPush(comparisonPrev, update)) {
                    deferredHubUpdateInvalidatesHistory = true
                }
                if (activePreflightExpectedCandidate != null || activePreflightConfirmToken != null) {
                    if (unfamiliarEpoch || !isStatusCompatibleWithActivePreflightLocked(update)) {
                        preflightInvalidatedByPush = true
                    }
                }
                if (activeCancelExpectedTarget != null && (unfamiliarEpoch || !isStatusCompatibleWithActiveCancelLocked(update))) {
                    cancelInvalidatedByPush = true
                }
                deferredPushEpochs += updateEpoch
                deferredHubUpdatePush = update
                return
            }
            val idleConflictingAuto = !unfamiliarEpoch &&
                (pendingAmbiguousAutoWriteBlockSeq != null || isConflictingSameRevisionAutoBroadcastLocked(update))
            if (unfamiliarEpoch || idleConflictingAuto || (sourceEpochBlocked && redactedNeedsCompatRefresh)) {
                if (idleConflictingAuto) {
                    // Establish the reconciliation barrier BEFORE launching the recovery GET so if
                    // recovery fails (IOException / 404), replaying the older anchor cannot clear stale
                    // or re-enable mutations without authoritative HTTP confirmation.
                    unfamiliarEpochBlockSeq += 1L
                    pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
                }
                // Reconcile unfamiliar epochs or delayed same-revision preference broadcasts via authoritative
                // HTTP before clearing hard blocks, reverting settings writes, or permitting mutations.
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updatesStatusStale = true,
                            updateHistoryStale = if (unfamiliarEpoch) true else ui.serverSettings.updateHistoryStale,
                            pendingCompatConfirmStatus = null,
                            pendingCompatNow = false,
                            updatesError = "server_update_sync_stale",
                        ),
                    )
                }
                triggerAuthoritativeRefresh = true
            } else {
                val (histSeq, needsCompatRefresh) = applyHubUpdatePushLocked(
                    update = update,
                    redacted = redacted,
                    expectedHubGen = expectedHubGen,
                    forceInvalidateHistory = false,
                )
                historyRefreshSeq = histSeq
                triggerAuthoritativeRefresh = needsCompatRefresh
            }
        }
        if (triggerAuthoritativeRefresh) {
            refreshUpdates(expectedHubGen = expectedHubGen)
            return
        }
        historyRefreshSeq?.let { seq ->
            refreshUpdateHistoryAfterPush(expectedHubGen, seq)
        }
    }

    /** Caller MUST hold [hubStorageLock]. Returns `(historyRefreshSeq, needsAuthorizedCompatRefresh)`. */
    private fun applyHubUpdatePushLocked(
        update: HubUpdateStatus,
        redacted: Boolean,
        expectedHubGen: Long,
        forceInvalidateHistory: Boolean,
    ): Pair<Long?, Boolean> {
        var invalidateHistory = forceInvalidateHistory
        var needsAuthorizedCompatRefresh = false
        state.update { ui ->
            val ss = ui.serverSettings
            if (ss.updateStatus == null || !ss.updatesSupported || shouldInvalidateHistoryOnPush(ss.updateStatus, update)) {
                invalidateHistory = true
            }
            val nextPendingCompat = when {
                SpatialServerSettingsModel.canConfirmClientCompat(update) -> pendingCompatFromStatusLocked(update)
                ss.pendingCompatConfirmStatus != null &&
                    update.canUpdate &&
                    !update.isHardBlocked &&
                    !SpatialServerSettingsModel.isInProgress(update) &&
                    !SpatialServerSettingsModel.isFailedStatus(update) &&
                    update.isClientCompatWarning &&
                    SpatialServerSettingsModel.matchesCandidateCompatProjection(update, ss.pendingCompatConfirmStatus) ->
                    ss.pendingCompatConfirmStatus
                else -> null
            }
            val effectiveUpdate = if (nextPendingCompat != null && update.confirmClientCompat.isNullOrBlank()) {
                update.copy(
                    confirmClientCompat = nextPendingCompat.confirmClientCompat,
                    upgrade = SpatialServerSettingsModel.mergeRedactedUpgrade(update.upgrade, nextPendingCompat.upgrade),
                )
            } else {
                update
            }
            val incomingTokenKey = SpatialServerSettingsModel.tokenRequirementKey(effectiveUpdate)
            val incomingFailed = SpatialServerSettingsModel.isFailedStatus(effectiveUpdate)
            val matchesProtectedCandidate = incomingTokenKey != null && incomingTokenKey in tokenRequiredCandidates
            val keepsTokenLostStale = matchesProtectedCandidate &&
                effectiveUpdate.confirmClientCompat.isNullOrBlank() &&
                SpatialServerSettingsModel.canStartUpdate(effectiveUpdate)
            // When a redacted push introduces an actionable compatibility warning without usable
            // confirmation details (e.g. mid-install preflight stopped with client_compat_warning),
            // fetch full authorized status immediately so the confirmation banner & affected-client list appear.
            needsAuthorizedCompatRefresh = needsAuthorizedCompatRefreshForPush(
                update = effectiveUpdate,
                redacted = redacted,
                resolvedPendingCompat = nextPendingCompat,
            )
            val nextStatusStale = incomingFailed || keepsTokenLostStale || needsAuthorizedCompatRefresh
            val recoveringStaleStatus = ss.updatesStatusStale && !nextStatusStale
            val retryingIdleStaleHistory = ss.updateHistoryStale && updateHistoryJob?.isActive != true
            if (recoveringStaleStatus || retryingIdleStaleHistory || needsAuthorizedCompatRefresh) {
                invalidateHistory = true
            }
            recordTokenRequirementLocked(effectiveUpdate)
            val effEpoch = effectiveUpdate.upgrade?.epoch?.raw?.trim().orEmpty()
            val effRev = effectiveUpdate.upgrade?.revision ?: 0
            lastCommittedAutoWrite?.let { lastWrite ->
                if (effEpoch.isNotEmpty() && effRev > 0) {
                    if (effEpoch != lastWrite.epoch || effRev > lastWrite.revision) {
                        lastCommittedAutoWrite = AutoWriteSnapshot(
                            epoch = effEpoch,
                            revision = effRev,
                            auto = effectiveUpdate.auto,
                        )
                    }
                } else if (effEpoch != lastWrite.epoch || effRev > lastWrite.revision) {
                    lastCommittedAutoWrite = null
                }
            }
            val nextUpdatesError = when {
                keepsTokenLostStale -> "server_update_sync_stale"
                !incomingFailed -> null
                ss.updatesError == "server_update_candidate_changed" ||
                    ss.updatesError == "server_update_source_changed" -> null
                else -> ss.updatesError
            }
            val committedPendingCompat = if (keepsTokenLostStale) null else nextPendingCompat
            ui.copy(
                serverSettings = ss.copy(
                    hubGeneration = expectedHubGen,
                    updatesLoaded = true,
                    updatesSupported = true,
                    updateStatus = effectiveUpdate,
                    updatesStatusStale = nextStatusStale,
                    updateHistoryStale = if (invalidateHistory) true else ss.updateHistoryStale,
                    pendingCompatConfirmStatus = committedPendingCompat,
                    pendingCompatNow = if (committedPendingCompat != null) ss.pendingCompatNow else false,
                    updatesHardBlocked = effectiveUpdate.isHardBlocked,
                    updatesError = nextUpdatesError,
                ),
            )
        }
        val histSeq = if (invalidateHistory && !needsAuthorizedCompatRefresh) invalidateUpdateHistoryLocked() else null
        return histSeq to needsAuthorizedCompatRefresh
    }

    private data class ReconciledUpdateOutcome(
        val statusResult: Result<HubUpdateStatus>,
        val historyResult: Result<List<HubUpdateRecord>>?,
        val historyInvalidated: Boolean,
        val historyTrustworthy: Boolean,
        val confirmedUnfamiliarBlockSeq: Long = 0L,
    )

    /**
     * Reconciles a completed HTTP [initialStatus] whenever live `HubUpdateEvent` pushes arrived while the
     * operation was in flight and disagreed with [initialStatus] (or when [forceInitialRecheck] is set after
     * a multi-push preflight invalidation). When [fetchHistory] is true, also sequences post-transition
     * `api.history()` inside the bounded loop so late pushes arriving during history refetch are never dropped
     * and failed reconciliations never expose stale pre-completion parallel history.
     */
    private fun matchesTokenCarrier(
        candidate: HubUpdateStatus,
        carrier: HubUpdateStatus,
    ): Boolean = SpatialServerSettingsModel.canConfirmClientCompat(carrier) &&
        candidate.canUpdate &&
        !candidate.isHardBlocked &&
        !SpatialServerSettingsModel.isInProgress(candidate) &&
        !SpatialServerSettingsModel.isFailedStatus(candidate) &&
        candidate.isClientCompatWarning &&
        SpatialServerSettingsModel.matchesCandidateCompatProjection(candidate, carrier)

    private suspend fun reconcileStatusAgainstBufferedPushes(
        hubGen: Long,
        seq: Long,
        api: HubUpdates,
        conn: OkHttpHubConnection?,
        isOverride: Boolean,
        previousStatus: HubUpdateStatus?,
        initialStatus: HubUpdateStatus,
        initialHistoryRes: Result<List<HubUpdateRecord>>? = null,
        fetchHistory: Boolean = false,
        forceInitialRecheck: Boolean = false,
        forceFreshHistory: Boolean = false,
        preservedTokenStatus: HubUpdateStatus? = null,
        initialCausalSnapshot: HttpCausalSnapshot = HttpCausalSnapshot(),
        isRouteCurrent: () -> Boolean = { true },
    ): ReconciledUpdateOutcome? {
        var currentStatus = initialStatus
        var currentHistoryRes = initialHistoryRes
        var activeCausalSnapshot = initialCausalSnapshot
        var latestConfirmedBlockSeq = 0L
        var everInvalidatedHistory = forceFreshHistory || shouldInvalidateHistoryOnPush(previousStatus, initialStatus)
        var needFreshHistory = everInvalidatedHistory
        var historyTrustworthy = !everInvalidatedHistory && (initialHistoryRes?.isSuccess == true)
        var pendingForceRecheck = forceInitialRecheck ||
            SpatialServerSettingsModel.isOlderUpgradeRevision(previousStatus, initialStatus)
        var highestObservedStatus: HubUpdateStatus =
            if (previousStatus != null && SpatialServerSettingsModel.isOlderUpgradeRevision(previousStatus, initialStatus)) {
                previousStatus
            } else {
                initialStatus
            }
        var sawBufferedInProgress = false
        var latestValidTokenStatus: HubUpdateStatus? = when {
            SpatialServerSettingsModel.canConfirmClientCompat(initialStatus) -> initialStatus
            preservedTokenStatus != null && matchesTokenCarrier(initialStatus, preservedTokenStatus) -> preservedTokenStatus
            else -> null
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && updatesSeq == seq) {
                if (!isRouteCurrent()) {
                    return ReconciledUpdateOutcome(
                        statusResult = Result.failure(HubFailure(HubError.NoNetwork)),
                        historyResult = currentHistoryRes,
                        historyInvalidated = true,
                        historyTrustworthy = false,
                    )
                }
                val behindInitial = isBehindObservedRevisionLocked(initialStatus)
                val blockedInitial = hasNewerUnfamiliarBlockForStatusLocked(initialStatus, initialCausalSnapshot)
                if (forceInitialRecheck || behindInitial || blockedInitial) {
                    pendingForceRecheck = true
                    if (!forceInitialRecheck && !behindInitial) {
                        recordUnfamiliarSourceReplayBlockLocked(initialStatus)
                        recordObservedUpgradeRevisionLocked(
                            status = initialStatus,
                            authoritativeHttp = false,
                            causalSnapshot = HttpCausalSnapshot(),
                        )
                    }
                } else {
                    latestConfirmedBlockSeq = initialCausalSnapshot.unfamiliarBlockSeq
                    recordObservedUpgradeRevisionLocked(
                        status = initialStatus,
                        authoritativeHttp = true,
                        causalSnapshot = initialCausalSnapshot,
                    )
                }
                activeReconcileBaselineStatus = if (pendingForceRecheck) null else currentStatus
                activeReconcileConfirmedBlockSeq = latestConfirmedBlockSeq
                if (!initialStatus.confirmClientCompat.isNullOrBlank() ||
                    (preservedTokenStatus != null && !preservedTokenStatus.confirmClientCompat.isNullOrBlank())
                ) {
                    recordTokenRequirementLocked(
                        status = initialStatus,
                        authoritativeHttp = !pendingForceRecheck,
                        causalSnapshot = initialCausalSnapshot,
                    )
                    recordTokenRequirementLocked(preservedTokenStatus, authoritativeHttp = false)
                }
            }
        }
        try {
            for (round in 0..MAX_PUSH_RECONCILE_ROUNDS) {
                var recheckCausalSnapshot = HttpCausalSnapshot()
                var recheckCarriedRedactedCompat = false
                val (needsRecheck, bufferedForRecheck) = synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) {
                        return null
                    }
                    if (!isRouteCurrent()) {
                        return ReconciledUpdateOutcome(
                            statusResult = Result.failure(HubFailure(HubError.NoNetwork)),
                            historyResult = currentHistoryRes,
                            historyInvalidated = true,
                            historyTrustworthy = false,
                        )
                    }
                    val buffered = deferredHubUpdatePush
                    val establishedEpoch = establishedUpgradeEpochLocked()
                    val bufferedUnfamiliarEpoch = isUnfamiliarBroadcastEpochLocked(buffered) ||
                        if (establishedEpoch != null) {
                            deferredPushEpochs.any { ep ->
                                ep != establishedEpoch && (ep.isEmpty() || ep !in supersededUpgradeEpochs)
                            }
                        } else {
                            hasUnresolvedControlledEpochLocked() && deferredPushEpochs.isNotEmpty()
                        }
                    if (bufferedUnfamiliarEpoch) {
                        // A first-refresh conflict (including a multi-push burst whose later push overwrote
                        // deferredHubUpdatePush) still needs a sequenced source-epoch replay block before
                        // capturing the recheck snapshot so failed reconciliation never lets the older HTTP epoch replay.
                        establishedEpoch?.let { sourceEpoch ->
                            unfamiliarEpochBlockSeq += 1L
                            pendingUnfamiliarSourceEpochs[sourceEpoch] = unfamiliarEpochBlockSeq
                        }
                    } else {
                        recordObservedUpgradeRevisionLocked(buffered, authoritativeHttp = false)
                    }
                    if (buffered != null && !bufferedUnfamiliarEpoch && !SpatialServerSettingsModel.isOlderUpgradeRevision(highestObservedStatus, buffered)) {
                        highestObservedStatus = buffered
                    }
                    val bufferedInvalidates = deferredHubUpdateInvalidatesHistory
                    val bufferedSawInProgress = deferredSawInProgressPush || (buffered != null && SpatialServerSettingsModel.isInProgress(buffered))
                    val hasMultiPushBurst = deferredPushArrivalCount > 1
                    val bufferedAutoDisagrees = buffered != null && (
                        buffered.auto != currentStatus.auto ||
                            (lastCommittedAutoWrite != null && buffered.auto != lastCommittedAutoWrite!!.auto)
                        )
                    if (bufferedAutoDisagrees) {
                        unfamiliarEpochBlockSeq += 1L
                        pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
                    }
                    val hasConflict = hasMultiPushBurst ||
                        bufferedUnfamiliarEpoch ||
                        deferredRedactedCompatWarningNeedsRefresh ||
                        isBehindObservedRevisionLocked(currentStatus) ||
                        hasNewerUnfamiliarBlockForStatusLocked(currentStatus, activeCausalSnapshot) ||
                        SpatialServerSettingsModel.isOlderUpgradeRevision(highestObservedStatus, currentStatus) ||
                        (buffered != null && !SpatialServerSettingsModel.isEquivalentPushToStatus(buffered, currentStatus))
                    val forced = pendingForceRecheck
                    val willRecheck = (forced || hasConflict) && round < MAX_PUSH_RECONCILE_ROUNDS
                    if (willRecheck) {
                        recheckCausalSnapshot = snapshotHttpCausalStateLocked()
                    }
                    if (bufferedSawInProgress) {
                        sawBufferedInProgress = true
                    }
                    if (bufferedInvalidates) {
                        everInvalidatedHistory = true
                        needFreshHistory = true
                        historyTrustworthy = false
                    }
                    if (buffered != null && shouldInvalidateHistoryOnPush(currentStatus, buffered)) {
                        everInvalidatedHistory = true
                        needFreshHistory = true
                        historyTrustworthy = false
                    }
                    if (!willRecheck && hasConflict && sawBufferedInProgress) {
                        everInvalidatedHistory = true
                        historyTrustworthy = false
                    }
                    // Fail-closed token hygiene: a multi-push burst, a replacement token, or any incompatible
                    // push invalidates any previously carried confirmation token so reconciliation can never
                    // resurrect a superseded token when a subsequent authoritative status() is tokenless.
                    if (hasMultiPushBurst) {
                        latestValidTokenStatus = null
                    } else if (buffered != null) {
                        val carry = latestValidTokenStatus
                        if (carry != null) {
                            val bufferedToken = buffered.confirmClientCompat?.trim()?.takeIf(String::isNotEmpty)
                            val carryToken = carry.confirmClientCompat?.trim()?.takeIf(String::isNotEmpty)
                            val compatibleWithCarry = (bufferedToken == null || bufferedToken == carryToken) &&
                                matchesTokenCarrier(buffered, carry)
                            if (!compatibleWithCarry) {
                                latestValidTokenStatus = null
                            }
                        }
                    }
                    if (willRecheck || !hasConflict) {
                        // Only clear the buffer when we are about to reconcile it (or it matches currentStatus);
                        // at exhaustion, retain a conflicting push/burst so the final commit fails closed instead of discarding it.
                        if (willRecheck) {
                            // Clear any prior baseline while a live recheck GET is in flight so incoming pushes
                            // can never be deduplicated against an unconfirmed or superseded snapshot.
                            activeReconcileBaselineStatus = null
                            activeReconcileConfirmedBlockSeq = 0L
                        }
                        recheckCarriedRedactedCompat = willRecheck && deferredRedactedCompatWarningNeedsRefresh
                        deferredHubUpdatePush = null
                        deferredPushEpochs.clear()
                        deferredHubUpdateInvalidatesHistory = false
                        deferredSawInProgressPush = false
                        deferredRedactedCompatWarningNeedsRefresh = false
                        deferredPushArrivalCount = 0
                    }
                    pendingForceRecheck = false
                    willRecheck to buffered
                }
                if (!needsRecheck) {
                    if (fetchHistory && needFreshHistory) {
                        val postHistory = runCatching { runNetworkCall(isOverride) { api.history() } }
                        handlePairingExpired(postHistory.exceptionOrNull(), hubGen, conn, isRouteCurrent)
                        currentCoroutineContext().ensureActive()
                        currentHistoryRes = postHistory
                        needFreshHistory = false
                        historyTrustworthy = postHistory.isSuccess
                        if (round < MAX_PUSH_RECONCILE_ROUNDS) continue
                    }
                    break
                }
                val recheck = runCatching {
                    runNetworkCall(isOverride) {
                        observeHttpStatusForCurrentHubGen(
                            hubGen = hubGen,
                            expectedSeq = seq,
                            status = api.status(),
                            causalSnapshot = recheckCausalSnapshot,
                            isRouteCurrent = isRouteCurrent,
                        )
                    }
                }
                handlePairingExpired(recheck.exceptionOrNull(), hubGen, conn, isRouteCurrent)
                currentCoroutineContext().ensureActive()
                if (recheck.isFailure) {
                    if (recheckCarriedRedactedCompat && recheck.exceptionOrNull() !is HubUpdatesUnsupported) {
                        synchronized(hubStorageLock) {
                            if (isCurrentHubGen(hubGen) && updatesSeq == seq) {
                                deferredRedactedCompatWarningNeedsRefresh = true
                            }
                        }
                    }
                    val failInvalidated = everInvalidatedHistory || sawBufferedInProgress
                    return ReconciledUpdateOutcome(
                        statusResult = recheck,
                        historyResult = currentHistoryRes,
                        historyInvalidated = failInvalidated,
                        historyTrustworthy = if (failInvalidated) false else historyTrustworthy,
                    )
                }
                val refreshed = recheck.getOrThrow()
                val behindWatermark = synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || updatesSeq != seq) return null
                    if (!isRouteCurrent()) {
                        return ReconciledUpdateOutcome(
                            statusResult = Result.failure(HubFailure(HubError.NoNetwork)),
                            historyResult = currentHistoryRes,
                            historyInvalidated = true,
                            historyTrustworthy = false,
                        )
                    }
                    val behindRev = isBehindObservedRevisionLocked(refreshed)
                    val blockedRecheck = hasNewerUnfamiliarBlockForStatusLocked(refreshed, recheckCausalSnapshot)
                    val behind = behindRev || blockedRecheck
                    if (!behind) {
                        activeCausalSnapshot = recheckCausalSnapshot
                        latestConfirmedBlockSeq = recheckCausalSnapshot.unfamiliarBlockSeq
                        recordObservedUpgradeRevisionLocked(
                            status = refreshed,
                            authoritativeHttp = true,
                            causalSnapshot = recheckCausalSnapshot,
                        )
                    } else if (!behindRev) {
                        recordUnfamiliarSourceReplayBlockLocked(refreshed)
                        recordObservedUpgradeRevisionLocked(
                            status = refreshed,
                            authoritativeHttp = false,
                            causalSnapshot = HttpCausalSnapshot(),
                        )
                    }
                    behind
                }
                if (behindWatermark ||
                    SpatialServerSettingsModel.isOlderUpgradeRevision(highestObservedStatus, refreshed) ||
                    SpatialServerSettingsModel.isOlderUpgradeRevision(previousStatus, refreshed) ||
                    SpatialServerSettingsModel.isOlderUpgradeRevision(currentStatus, refreshed) ||
                    SpatialServerSettingsModel.isOlderUpgradeRevision(bufferedForRecheck, refreshed)
                ) {
                    if (recheckCarriedRedactedCompat) {
                        synchronized(hubStorageLock) {
                            if (isCurrentHubGen(hubGen) && updatesSeq == seq) {
                                deferredRedactedCompatWarningNeedsRefresh = true
                            }
                        }
                    }
                    if (round + 1 < MAX_PUSH_RECONCILE_ROUNDS) {
                        pendingForceRecheck = true
                        continue
                    }
                    val failInvalidated = everInvalidatedHistory || sawBufferedInProgress
                    return ReconciledUpdateOutcome(
                        statusResult = Result.failure(HubUpdateSyncStaleException()),
                        historyResult = currentHistoryRes,
                        historyInvalidated = failInvalidated,
                        historyTrustworthy = if (failInvalidated) false else historyTrustworthy,
                    )
                }
                highestObservedStatus = refreshed
                if ((!historyTrustworthy && shouldInvalidateHistoryOnPush(previousStatus, refreshed)) ||
                    shouldInvalidateHistoryOnPush(currentStatus, refreshed) ||
                    (bufferedForRecheck != null && shouldInvalidateHistoryOnPush(bufferedForRecheck, refreshed)) ||
                    (sawBufferedInProgress && !SpatialServerSettingsModel.isInProgress(refreshed))
                ) {
                    everInvalidatedHistory = true
                    needFreshHistory = true
                    historyTrustworthy = false
                }
                // Track the most recent matching authoritative confirmation token across rounds, clearing it
                // immediately if any round observes a candidate, eligibility, or compatibility-impact change.
                latestValidTokenStatus = when {
                    SpatialServerSettingsModel.canConfirmClientCompat(refreshed) -> refreshed
                    latestValidTokenStatus != null && matchesTokenCarrier(refreshed, latestValidTokenStatus) -> latestValidTokenStatus
                    else -> null
                }
                synchronized(hubStorageLock) {
                    if (isCurrentHubGen(hubGen) && updatesSeq == seq && isRouteCurrent()) {
                        activeReconcileBaselineStatus = refreshed
                        activeReconcileConfirmedBlockSeq = latestConfirmedBlockSeq
                        if (!refreshed.confirmClientCompat.isNullOrBlank()) {
                            recordTokenRequirementLocked(refreshed)
                        }
                    }
                }
                currentStatus = refreshed
            }
            val finalBehindWatermark = synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || updatesSeq != seq) return null
                if (!isRouteCurrent()) {
                    return ReconciledUpdateOutcome(
                        statusResult = Result.failure(HubFailure(HubError.NoNetwork)),
                        historyResult = currentHistoryRes,
                        historyInvalidated = true,
                        historyTrustworthy = false,
                    )
                }
                isBehindObservedRevisionLocked(currentStatus) ||
                    hasNewerUnfamiliarBlockForStatusLocked(currentStatus, activeCausalSnapshot)
            }
            if (finalBehindWatermark || SpatialServerSettingsModel.isOlderUpgradeRevision(highestObservedStatus, currentStatus)) {
                val failInvalidated = everInvalidatedHistory || sawBufferedInProgress
                return ReconciledUpdateOutcome(
                    statusResult = Result.failure(HubUpdateSyncStaleException()),
                    historyResult = currentHistoryRes,
                    historyInvalidated = failInvalidated,
                    historyTrustworthy = if (failInvalidated) false else historyTrustworthy,
                )
            }
            if (fetchHistory && needFreshHistory) {
                val postHistory = runCatching { runNetworkCall(isOverride) { api.history() } }
                handlePairingExpired(postHistory.exceptionOrNull(), hubGen, conn, isRouteCurrent)
                currentCoroutineContext().ensureActive()
                currentHistoryRes = postHistory
                historyTrustworthy = postHistory.isSuccess
            }
            val carryToken = latestValidTokenStatus
            if (carryToken != null &&
                currentStatus.confirmClientCompat.isNullOrBlank() &&
                matchesTokenCarrier(currentStatus, carryToken)
            ) {
                currentStatus = currentStatus.copy(
                    confirmClientCompat = carryToken.confirmClientCompat,
                    upgrade = SpatialServerSettingsModel.mergeRedactedUpgrade(currentStatus.upgrade, carryToken.upgrade),
                )
            }
            return ReconciledUpdateOutcome(
                statusResult = Result.success(currentStatus),
                historyResult = currentHistoryRes,
                historyInvalidated = everInvalidatedHistory,
                historyTrustworthy = historyTrustworthy,
                confirmedUnfamiliarBlockSeq = latestConfirmedBlockSeq,
            )
        } finally {
            synchronized(hubStorageLock) {
                if (updatesSeq == seq) {
                    activeReconcileBaselineStatus = null
                    activeReconcileConfirmedBlockSeq = 0L
                }
            }
        }
    }

    /** Caller MUST hold [hubStorageLock]. Checks & clears any residual un-reconciled push at commit time. */
    private fun consumeResidualPushConflictLocked(
        committedStatus: HubUpdateStatus?,
        previousStatus: HubUpdateStatus?,
        authoritativeCommitSucceeded: Boolean = false,
        recordAutoWrite: Boolean = false,
        provisionalAutoWriteStatus: HubUpdateStatus? = null,
        confirmedUnfamiliarBlockSeq: Long = 0L,
    ): Pair<Boolean, Boolean> {
        val remaining = deferredHubUpdatePush
        val bufferedEpochs = deferredPushEpochs.toSet()
        val establishedEpoch = establishedUpgradeEpochLocked()
        val remainingUnfamiliar = (remaining != null && isUnfamiliarBroadcastEpochLocked(remaining)) ||
            if (establishedEpoch != null) {
                bufferedEpochs.any { ep ->
                    ep != establishedEpoch && (ep.isEmpty() || ep !in supersededUpgradeEpochs)
                }
            } else {
                hasUnresolvedControlledEpochLocked() && bufferedEpochs.isNotEmpty()
            }
        val remainingInvalidates = deferredHubUpdateInvalidatesHistory
        val remainingSawInProgress = deferredSawInProgressPush || (remaining != null && SpatialServerSettingsModel.isInProgress(remaining))
        val remainingRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
        val remainingCount = deferredPushArrivalCount
        val hadHttpAutoDisagreement = observedHttpAutoDisagreementDuringOp
        resetPushBufferLocked()
        if (remainingUnfamiliar) {
            establishedEpoch?.let { sourceEpoch ->
                unfamiliarEpochBlockSeq += 1L
                pendingUnfamiliarSourceEpochs[sourceEpoch] = unfamiliarEpochBlockSeq
            }
        }
        val committedTokenKey = SpatialServerSettingsModel.tokenRequirementKey(committedStatus)
        val matchesProtectedCandidate = committedTokenKey != null && committedTokenKey in tokenRequiredCandidates
        val lostTokenOnActionableCandidate = matchesProtectedCandidate &&
            committedStatus != null &&
            committedStatus.confirmClientCompat.isNullOrBlank() &&
            SpatialServerSettingsModel.canStartUpdate(committedStatus)
        val committedEpoch = committedStatus?.upgrade?.epoch?.raw?.trim().orEmpty()
        val committedBehindWatermark = committedStatus != null && isBehindObservedRevisionLocked(committedStatus)
        val ambigSeq = pendingAmbiguousAutoWriteBlockSeq
        val committedBlockedByNewerUnfamiliar = committedStatus != null && (
            pendingUnfamiliarSourceEpochs.values.any { blockSeq -> blockSeq > confirmedUnfamiliarBlockSeq } ||
                (ambigSeq != null && ambigSeq > confirmedUnfamiliarBlockSeq) ||
                unconfirmedBroadcastEpochs.any { ep -> ep != committedEpoch && ep !in supersededUpgradeEpochs }
            )
        val statusConflict = remainingCount > 1 ||
            remainingUnfamiliar ||
            remainingRedactedCompat ||
            (remaining != null && remaining != committedStatus) ||
            lostTokenOnActionableCandidate ||
            committedBehindWatermark ||
            committedBlockedByNewerUnfamiliar
        if (authoritativeCommitSucceeded &&
            !statusConflict &&
            (committedStatus == null || !isBehindObservedRevisionLocked(committedStatus))
        ) {
            if (committedStatus != null) {
                pendingUnfamiliarSourceEpochs.entries.removeIf { it.value <= confirmedUnfamiliarBlockSeq }
                val resolvedAmbiguousAutoWrite = ambigSeq != null && ambigSeq <= confirmedUnfamiliarBlockSeq
                if (resolvedAmbiguousAutoWrite) {
                    pendingAmbiguousAutoWriteBlockSeq = null
                }
                if (recordAutoWrite || resolvedAmbiguousAutoWrite) {
                    recordCommittedAutoWriteLocked(writtenStatus = committedStatus)
                } else {
                    reconcileAutoWriteSnapshotWithHttpLocked(status = committedStatus)
                }
            } else {
                // Preserve pendingUnfamiliarSourceEpochs and lastCommittedAutoWrite across null-status
                // HubUpdatesUnsupported commits so a stale/overlapping 404 never unblocks replaying an older
                // source epoch or pre-write broadcast; also preserve any observed HTTP auto disagreement as
                // an explicit reconciliation barrier so replaying the old anchor cannot bypass HTTP recovery.
                val activeAutoWrite = lastCommittedAutoWrite
                val nullCommitAutoDisagreement = hadHttpAutoDisagreement ||
                    (activeAutoWrite != null && remaining != null && remaining.auto != activeAutoWrite.auto) ||
                    (provisionalAutoWriteStatus != null && remaining != null && remaining.auto != provisionalAutoWriteStatus.auto)
                if (nullCommitAutoDisagreement) {
                    unfamiliarEpochBlockSeq += 1L
                    pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
                }
            }
        } else {
            if (provisionalAutoWriteStatus != null) {
                // Reconciliation failed, hit a residual conflict, or a dispatched PUT terminated with an
                // ambiguous network error: record the provisional auto-write guard so pre-write replays
                // require authoritative HTTP confirmation.
                recordCommittedAutoWriteLocked(writtenStatus = provisionalAutoWriteStatus)
            }
            val activeAutoWrite = lastCommittedAutoWrite
            val autoDisagreement = hadHttpAutoDisagreement ||
                (committedStatus != null && remaining != null && remaining.auto != committedStatus.auto) ||
                (activeAutoWrite != null && (
                    (committedStatus != null && committedStatus.auto != activeAutoWrite.auto) ||
                        (remaining != null && remaining.auto != activeAutoWrite.auto)
                    ))
            if (autoDisagreement) {
                // Keep a reconciliation-required barrier whenever a residual conflict or failed
                // action/reconciliation disagrees with the guarded auto preference so an older replay
                // matching the stale guard can never silently clear stale or flip the displayed toggle.
                unfamiliarEpochBlockSeq += 1L
                pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
            }
        }
        recordTokenRequirementLocked(committedStatus)
        val historyConflict = remainingInvalidates ||
            remainingSawInProgress ||
            (remaining != null && (
                shouldInvalidateHistoryOnPush(previousStatus, remaining) ||
                    (committedStatus != null && shouldInvalidateHistoryOnPush(committedStatus, remaining))
                ))
        return statusConflict to historyConflict
    }

    private companion object {
        const val MAX_PUSH_RECONCILE_ROUNDS = 2
    }

    /** Refreshes server update history in the background after a terminal or version-changing live push. */
    private fun refreshUpdateHistoryAfterPush(hubGen: Long, expectedHistorySeq: Long) {
        val activeScope: CoroutineScope
        val resolvedApi: ResolvedUpdatesApi?
        val isOverride: Boolean
        synchronized(hubStorageLock) {
            if (!isCurrentHubGen(hubGen) || updateHistorySeq != expectedHistorySeq) return
            val mode = state.value.workspaceMode
            if (mode !is WorkspaceMode.Live || isUnavailableMode(mode)) return
            isOverride = hubUpdatesOverride != null
            resolvedApi = buildUpdatesApiLocked(hubGen)
            if (resolvedApi == null) return
            updateHistoryJob?.cancel()
            updateHistoryJob = null
            activeScope = activeScopeLocked() ?: defaultScope
        }
        val (api, conn, isRouteCurrent) = resolvedApi ?: return
        val job = activeScope.launch {
            val historyRes = runCatching { runNetworkCall(isOverride) { api.history() } }
            val historyErr = historyRes.exceptionOrNull()
            handlePairingExpired(historyErr, hubGen, conn, isRouteCurrent)
            currentCoroutineContext().ensureActive()
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || updateHistorySeq != expectedHistorySeq || !isRouteCurrent() || isUnavailableMode(state.value.workspaceMode)) {
                    return@launch
                }
                updateHistoryJob = null
                if (historyRes.isSuccess) {
                    val history = historyRes.getOrThrow()
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                updateHistory = history,
                                updateHistoryStale = false,
                            ),
                        )
                    }
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && updateHistorySeq == expectedHistorySeq) {
                if (job.isActive) updateHistoryJob = job
            } else {
                job.cancel()
            }
        }
    }

    // ---- 1. Persona Server Updates ----

    fun refreshUpdates(expectedHubGen: Long? = null) {
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolvedApi: ResolvedUpdatesApi?
        val isOverride: Boolean
        val previousStatus: HubUpdateStatus?
        val priorPendingCompat: HubUpdateStatus?
        val priorPendingCompatNow: Boolean
        val startedFromStale: Boolean
        val causalSnapshotAtStart: HttpCausalSnapshot
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (isUnavailableMode(mode)) return
            if (current.serverSettings.updatesLoading || current.serverSettings.updatesBusy) return
            previousStatus = current.serverSettings.updateStatus
            priorPendingCompat = current.serverSettings.pendingCompatConfirmStatus
            priorPendingCompatNow = current.serverSettings.pendingCompatNow
            startedFromStale = current.serverSettings.updatesStatusStale || current.serverSettings.updateHistoryStale
            hubGen = currentGenLocked()
            if (mode == WorkspaceMode.Demo) {
                updatesSeq += 1L
                updateHistorySeq += 1L
                resetPushBufferLocked()
                recordTokenRequirementLocked(priorPendingCompat)
                updatesJob?.cancel()
                updatesJob = null
                updateHistoryJob?.cancel()
                updateHistoryJob = null
                activeUpdatesOp = ActiveUpdatesOp.None
                state.update { ui ->
                    val existing = ui.serverSettings
                    val nextStatus = existing.updateStatus ?: SpatialServerSettingsModel.demoUpdateStatus()
                    val keptCompat = existing.pendingCompatConfirmStatus?.takeIf { matchesTokenCarrier(nextStatus, it) }
                    ui.copy(
                        serverSettings = existing.copy(
                            hubGeneration = hubGen,
                            updatesLoaded = true,
                            updatesLoading = false,
                            updatesBusy = false,
                            updatesSupported = true,
                            updateStatus = nextStatus,
                            updatesStatusStale = false,
                            updateHistory = existing.updateHistory.ifEmpty { SpatialServerSettingsModel.demoUpdateHistory() },
                            pendingCompatConfirmStatus = keptCompat,
                            pendingCompatNow = if (keptCompat != null) existing.pendingCompatNow else false,
                            updatesError = null,
                            updatesHardBlocked = nextStatus.isHardBlocked,
                        ),
                    )
                }
                return
            }
            isOverride = hubUpdatesOverride != null
            resolvedApi = buildUpdatesApiLocked(hubGen)
            if (resolvedApi == null) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updatesError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            updatesSeq += 1L
            updateHistorySeq += 1L
            seq = updatesSeq
            resetPushBufferLocked()
            recordTokenRequirementLocked(priorPendingCompat)
            updatesJob?.cancel()
            updatesJob = null
            updateHistoryJob?.cancel()
            updateHistoryJob = null
            activeUpdatesOp = ActiveUpdatesOp.Refresh
            val initialCausalSnapshot = snapshotHttpCausalStateLocked()
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        hubGeneration = hubGen,
                        updatesLoading = true,
                        updatesBusy = false,
                        pendingCompatConfirmStatus = null,
                        pendingCompatNow = false,
                        updatesError = null,
                    ),
                )
            }
            causalSnapshotAtStart = initialCausalSnapshot
        }
        val (api, conn, isRouteCurrent) = resolvedApi ?: return
        val job = activeScope.launch {
            val (statusRes, historyRes) = if (startedFromStale) {
                // When recovering from stale status or stale history, fetch status FIRST and let
                // reconciliation fetch history sequentially afterward so pre-transition parallel
                // history can never overtake a recovery/cancellation transition.
                val sRes = runCatching {
                    runNetworkCall(isOverride) {
                        observeHttpStatusForCurrentHubGen(
                            hubGen = hubGen,
                            expectedSeq = seq,
                            status = api.status(),
                            causalSnapshot = causalSnapshotAtStart,
                            isRouteCurrent = isRouteCurrent,
                        )
                    }
                }
                sRes to Result.failure<List<HubUpdateRecord>>(IllegalStateException("deferred_post_stale_history"))
            } else {
                runNetworkCall(isOverride) {
                    coroutineScope {
                        val statusDeferred = async {
                            runCatching {
                                observeHttpStatusForCurrentHubGen(
                                    hubGen = hubGen,
                                    expectedSeq = seq,
                                    status = api.status(),
                                    causalSnapshot = causalSnapshotAtStart,
                                    isRouteCurrent = isRouteCurrent,
                                )
                            }
                        }
                        val historyDeferred = async { runCatching { api.history() } }
                        val sRes = runCatching { statusDeferred.await() }.getOrElse { Result.failure(it) }
                        val hRes = runCatching { historyDeferred.await() }.getOrElse { Result.failure(it) }
                        sRes to hRes
                    }
                }
            }
            val statusErr = statusRes.exceptionOrNull()
            val historyErr = if (startedFromStale) null else historyRes.exceptionOrNull()
            handlePairingExpired(statusErr, hubGen, conn, isRouteCurrent)
            handlePairingExpired(historyErr, hubGen, conn, isRouteCurrent)
            currentCoroutineContext().ensureActive()
            var finalStatusRes = statusRes
            var finalHistoryRes = historyRes
            var historyTrustworthy = !startedFromStale && historyRes.isSuccess
            var confirmedBlockSeq = 0L
            if (statusRes.isSuccess) {
                val reconciled = reconcileStatusAgainstBufferedPushes(
                    hubGen = hubGen,
                    seq = seq,
                    api = api,
                    conn = conn,
                    isOverride = isOverride,
                    previousStatus = previousStatus,
                    initialStatus = statusRes.getOrThrow(),
                    initialHistoryRes = if (startedFromStale) null else historyRes,
                    fetchHistory = true,
                    forceFreshHistory = startedFromStale,
                    preservedTokenStatus = priorPendingCompat,
                    initialCausalSnapshot = causalSnapshotAtStart,
                    isRouteCurrent = isRouteCurrent,
                ) ?: return@launch
                finalStatusRes = reconciled.statusResult
                finalHistoryRes = reconciled.historyResult ?: historyRes
                historyTrustworthy = reconciled.historyTrustworthy
                confirmedBlockSeq = reconciled.confirmedUnfamiliarBlockSeq
            }
            val finalStatusErr = finalStatusRes.exceptionOrNull()
            beforeRefreshCommitLockHookForTest?.invoke()
            var triggerDeferredCompatRefresh = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                updatesJob = null
                activeUpdatesOp = ActiveUpdatesOp.None
                if (!isRouteCurrent()) {
                    consumeResidualPushConflictLocked(
                        committedStatus = null,
                        previousStatus = previousStatus,
                    )
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesStatusStale = true,
                                updateHistoryStale = true,
                                updatesError = "hub_err_transport",
                            ),
                        )
                    }
                    return@launch
                }
                val hadDeferredRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
                val (residualStatusConflict, residualHistoryConflict) = consumeResidualPushConflictLocked(
                    committedStatus = finalStatusRes.getOrNull(),
                    previousStatus = previousStatus,
                    authoritativeCommitSucceeded = finalStatusRes.isSuccess || finalStatusErr is HubUpdatesUnsupported,
                    confirmedUnfamiliarBlockSeq = confirmedBlockSeq,
                )
                triggerDeferredCompatRefresh = hadDeferredRedactedCompat &&
                    finalStatusErr !is HubUpdatesUnsupported &&
                    (finalStatusRes.isFailure || residualStatusConflict)
                val finalHistoryTrustworthy = historyTrustworthy && !residualHistoryConflict
                state.update { current ->
                    val ss = current.serverSettings
                    val next = when {
                        finalStatusRes.isSuccess -> {
                            val status = finalStatusRes.getOrThrow()
                            val history = if (finalHistoryTrustworthy && finalHistoryRes.isSuccess) {
                                finalHistoryRes.getOrThrow()
                            } else {
                                ss.updateHistory
                            }
                            val lateCompat = if (residualStatusConflict) null else pendingCompatFromStatusLocked(status)
                            val preservedCompatNow = lateCompat != null &&
                                priorPendingCompat != null &&
                                SpatialServerSettingsModel.candidateFingerprint(lateCompat)?.withoutToken() == SpatialServerSettingsModel.candidateFingerprint(priorPendingCompat)?.withoutToken() &&
                                lateCompat.upgrade == priorPendingCompat.upgrade &&
                                priorPendingCompatNow
                            ss.copy(
                                updatesLoaded = true,
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesSupported = true,
                                updateStatus = status,
                                updatesStatusStale = SpatialServerSettingsModel.isFailedStatus(status) || residualStatusConflict,
                                updateHistory = history,
                                updateHistoryStale = !finalHistoryTrustworthy,
                                pendingCompatConfirmStatus = lateCompat,
                                pendingCompatNow = preservedCompatNow,
                                updatesError = if (residualStatusConflict) "server_update_sync_stale" else null,
                                updatesHardBlocked = status.isHardBlocked,
                            )
                        }
                        finalStatusErr is HubUpdatesUnsupported -> ss.copy(
                            updatesLoaded = true,
                            updatesLoading = false,
                            updatesBusy = false,
                            updatesChecking = false,
                            updatesSupported = false,
                            updateStatus = null,
                            updatesStatusStale = false,
                            updateHistory = emptyList(),
                            updateHistoryStale = false,
                            pendingCompatConfirmStatus = null,
                            pendingCompatNow = false,
                            updatesError = null,
                            updatesHardBlocked = false,
                        )
                        else -> {
                            val history = if (finalHistoryTrustworthy && finalHistoryRes.isSuccess) {
                                finalHistoryRes.getOrThrow()
                            } else {
                                ss.updateHistory
                            }
                            ss.copy(
                                updatesLoaded = true,
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesStatusStale = true,
                                updateHistory = history,
                                updateHistoryStale = !finalHistoryTrustworthy,
                                updatesError = formatSettingsError(finalStatusErr!!, current.selectedLanguageTag),
                            )
                        }
                    }
                    current.copy(serverSettings = next)
                }
            }
            if (triggerDeferredCompatRefresh) {
                refreshUpdates(expectedHubGen = hubGen)
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && updatesSeq == seq) {
                if (job.isActive) updatesJob = job
            } else {
                job.cancel()
            }
        }
    }

    fun checkForUpdates(expectedHubGen: Long? = null) {
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolvedApi: ResolvedUpdatesApi?
        val isOverride: Boolean
        val previousStatus: HubUpdateStatus?
        val startedFromStale: Boolean
        val causalSnapshotAtStart: HttpCausalSnapshot
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (isUnavailableMode(mode)) return
            if (current.serverSettings.updatesLoading || current.serverSettings.updatesBusy) return
            previousStatus = current.serverSettings.updateStatus
            startedFromStale = current.serverSettings.updatesStatusStale || current.serverSettings.updateHistoryStale
            val priorPendingCompat = current.serverSettings.pendingCompatConfirmStatus
            hubGen = currentGenLocked()
            if (mode == WorkspaceMode.Demo) {
                updatesSeq += 1L
                updateHistorySeq += 1L
                resetPushBufferLocked()
                recordTokenRequirementLocked(priorPendingCompat)
                updatesJob?.cancel()
                updatesJob = null
                updateHistoryJob?.cancel()
                updateHistoryJob = null
                activeUpdatesOp = ActiveUpdatesOp.None
                state.update { ui ->
                    val base = ui.serverSettings.updateStatus ?: SpatialServerSettingsModel.demoUpdateStatus()
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            hubGeneration = hubGen,
                            updatesLoaded = true,
                            updatesLoading = false,
                            updatesBusy = false,
                            updatesSupported = true,
                            updateStatus = base,
                            updatesStatusStale = false,
                            updateHistoryStale = false,
                            pendingCompatConfirmStatus = null,
                            pendingCompatNow = false,
                            updatesError = null,
                            updatesHardBlocked = base.isHardBlocked,
                        ),
                    )
                }
                return
            }
            isOverride = hubUpdatesOverride != null
            resolvedApi = buildUpdatesApiLocked(hubGen)
            if (resolvedApi == null) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updatesError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            updatesSeq += 1L
            updateHistorySeq += 1L
            seq = updatesSeq
            resetPushBufferLocked()
            recordTokenRequirementLocked(priorPendingCompat)
            updatesJob?.cancel()
            updatesJob = null
            updateHistoryJob?.cancel()
            updateHistoryJob = null
            activeUpdatesOp = ActiveUpdatesOp.Check
            causalSnapshotAtStart = snapshotHttpCausalStateLocked()
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        hubGeneration = hubGen,
                        updatesLoading = false,
                        updatesBusy = true,
                        updatesChecking = true,
                        pendingCompatConfirmStatus = null,
                        pendingCompatNow = false,
                        updatesError = null,
                    ),
                )
            }
        }
        val (api, conn, isRouteCurrent) = resolvedApi ?: return
        val job = activeScope.launch {
            val (checkRes, historyRes) = if (startedFromStale) {
                val cRes = runCatching {
                    runNetworkCall(isOverride) {
                        observeHttpStatusForCurrentHubGen(
                            hubGen = hubGen,
                            expectedSeq = seq,
                            status = api.check(preview = true),
                            causalSnapshot = causalSnapshotAtStart,
                            isAsyncCheckResponse = true,
                            isRouteCurrent = isRouteCurrent,
                        )
                    }
                }
                cRes to Result.failure<List<HubUpdateRecord>>(IllegalStateException("deferred_post_stale_history"))
            } else {
                runNetworkCall(isOverride) {
                    coroutineScope {
                        val checkDeferred = async {
                            runCatching {
                                observeHttpStatusForCurrentHubGen(
                                    hubGen = hubGen,
                                    expectedSeq = seq,
                                    status = api.check(preview = true),
                                    causalSnapshot = causalSnapshotAtStart,
                                    isAsyncCheckResponse = true,
                                    isRouteCurrent = isRouteCurrent,
                                )
                            }
                        }
                        val historyDeferred = async { runCatching { api.history() } }
                        val cRes = runCatching { checkDeferred.await() }.getOrElse { Result.failure(it) }
                        val hRes = runCatching { historyDeferred.await() }.getOrElse { Result.failure(it) }
                        cRes to hRes
                    }
                }
            }
            val err = checkRes.exceptionOrNull()
            val historyErr = if (startedFromStale) null else historyRes.exceptionOrNull()
            handlePairingExpired(err, hubGen, conn, isRouteCurrent)
            handlePairingExpired(historyErr, hubGen, conn, isRouteCurrent)
            currentCoroutineContext().ensureActive()
            var finalCheckRes = checkRes
            var finalHistoryRes = historyRes
            var historyTrustworthy = !startedFromStale && historyRes.isSuccess
            var confirmedBlockSeq = 0L
            if (checkRes.isSuccess) {
                val checkedStatus = checkRes.getOrThrow()
                // An async check can return a recently cached server snapshot whose `auto` field predates
                // a newer successful or ambiguous PUT on this headset. Require a fresh live GET /api/v1/hub/update
                // whenever an ambiguity barrier is active or the async check's `auto` contradicts our anchor.
                val checkRequiresLiveAutoRecheck = synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                    val activeAutoWrite = lastCommittedAutoWrite
                    pendingAmbiguousAutoWriteBlockSeq != null ||
                        (activeAutoWrite != null && checkedStatus.auto != activeAutoWrite.auto)
                }
                val reconciled = reconcileStatusAgainstBufferedPushes(
                    hubGen = hubGen,
                    seq = seq,
                    api = api,
                    conn = conn,
                    isOverride = isOverride,
                    previousStatus = previousStatus,
                    initialStatus = checkedStatus,
                    initialHistoryRes = if (startedFromStale) null else historyRes,
                    fetchHistory = true,
                    forceInitialRecheck = checkRequiresLiveAutoRecheck,
                    forceFreshHistory = startedFromStale,
                    initialCausalSnapshot = causalSnapshotAtStart,
                    isRouteCurrent = isRouteCurrent,
                ) ?: return@launch
                finalCheckRes = reconciled.statusResult
                finalHistoryRes = reconciled.historyResult ?: historyRes
                historyTrustworthy = reconciled.historyTrustworthy
                confirmedBlockSeq = reconciled.confirmedUnfamiliarBlockSeq
            }
            val finalErr = finalCheckRes.exceptionOrNull()
            var triggerDeferredCompatRefresh = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                updatesJob = null
                activeUpdatesOp = ActiveUpdatesOp.None
                if (!isRouteCurrent()) {
                    consumeResidualPushConflictLocked(
                        committedStatus = null,
                        previousStatus = previousStatus,
                    )
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesStatusStale = true,
                                updateHistoryStale = true,
                                updatesError = "hub_err_transport",
                            ),
                        )
                    }
                    return@launch
                }
                val hadDeferredRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
                val (residualStatusConflict, residualHistoryConflict) = consumeResidualPushConflictLocked(
                    committedStatus = finalCheckRes.getOrNull(),
                    previousStatus = previousStatus,
                    authoritativeCommitSucceeded = finalCheckRes.isSuccess || finalErr is HubUpdatesUnsupported,
                    confirmedUnfamiliarBlockSeq = confirmedBlockSeq,
                )
                triggerDeferredCompatRefresh = hadDeferredRedactedCompat &&
                    finalErr !is HubUpdatesUnsupported &&
                    (finalCheckRes.isFailure || residualStatusConflict)
                val finalHistoryTrustworthy = historyTrustworthy && !residualHistoryConflict
                state.update { current ->
                    val ss = current.serverSettings
                    val next = when {
                        finalCheckRes.isSuccess -> {
                            val status = finalCheckRes.getOrThrow()
                            val history = if (finalHistoryTrustworthy && finalHistoryRes.isSuccess) {
                                finalHistoryRes.getOrThrow()
                            } else {
                                ss.updateHistory
                            }
                            val lateCompat = if (residualStatusConflict) null else pendingCompatFromStatusLocked(status)
                            ss.copy(
                                updatesLoaded = true,
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesSupported = true,
                                updateStatus = status,
                                updatesStatusStale = SpatialServerSettingsModel.isFailedStatus(status) || residualStatusConflict,
                                updateHistory = history,
                                updateHistoryStale = !finalHistoryTrustworthy,
                                pendingCompatConfirmStatus = lateCompat,
                                pendingCompatNow = false,
                                updatesError = if (residualStatusConflict) "server_update_sync_stale" else null,
                                updatesHardBlocked = status.isHardBlocked,
                            )
                        }
                        finalErr is HubUpdatesUnsupported -> ss.copy(
                            updatesLoaded = true,
                            updatesLoading = false,
                            updatesBusy = false,
                            updatesChecking = false,
                            updatesSupported = false,
                            updateStatus = null,
                            updatesStatusStale = false,
                            updateHistory = emptyList(),
                            updateHistoryStale = false,
                            pendingCompatConfirmStatus = null,
                            pendingCompatNow = false,
                            updatesError = null,
                            updatesHardBlocked = false,
                        )
                        else -> {
                            val history = if (finalHistoryTrustworthy && finalHistoryRes.isSuccess) {
                                finalHistoryRes.getOrThrow()
                            } else {
                                ss.updateHistory
                            }
                            ss.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesStatusStale = true,
                                updateHistory = history,
                                updateHistoryStale = !finalHistoryTrustworthy,
                                updatesError = formatSettingsError(finalErr!!, current.selectedLanguageTag),
                            )
                        }
                    }
                    current.copy(serverSettings = next)
                }
            }
            if (triggerDeferredCompatRefresh) {
                refreshUpdates(expectedHubGen = hubGen)
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && updatesSeq == seq) {
                if (job.isActive) updatesJob = job
            } else {
                job.cancel()
            }
        }
    }

    /**
     * Stops client-side polling of an active asynchronous update check when leaving the Server Updates page
     * (`docs/operations/hub-update.md#L1629`). The Hub continues the check within its own deadline; reopening
     * the page reconciles fresh status via authoritative HTTP.
     */
    fun stopActiveUpdateCheck(expectedHubGen: Long? = null) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val ss = state.value.serverSettings
            if (!ss.updatesChecking) return
            updatesSeq += 1L
            updatesJob?.cancel()
            updatesJob = null
            activeUpdatesOp = ActiveUpdatesOp.None
            consumeResidualPushConflictLocked(
                committedStatus = null,
                previousStatus = ss.updateStatus,
            )
            state.update { current ->
                current.copy(
                    serverSettings = current.serverSettings.copy(
                        updatesBusy = false,
                        updatesChecking = false,
                        updatesStatusStale = true,
                        updateHistoryStale = true,
                    ),
                )
            }
        }
    }

    fun startServerUpdate(
        now: Boolean = false,
        expectedHubGen: Long? = null,
        expectedCandidate: UpdateCandidateFingerprint? = null,
    ) {
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolvedApi: ResolvedUpdatesApi?
        val isOverride: Boolean
        val candidateToStart: UpdateCandidateFingerprint
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (isUnavailableMode(mode)) return
            if (current.serverSettings.updatesLoading || current.serverSettings.updatesBusy) return
            if (current.serverSettings.updatesStatusStale) return
            val existingStatus = current.serverSettings.updateStatus
            val currentFingerprint = SpatialServerSettingsModel.candidateFingerprint(existingStatus)
            if (expectedCandidate != null && currentFingerprint != expectedCandidate) {
                if (currentFingerprint != null && SpatialServerSettingsModel.canStartUpdate(existingStatus)) {
                    state.update { ui ->
                        ui.copy(
                            serverSettings = ui.serverSettings.copy(
                                updatesError = "server_update_candidate_changed",
                            ),
                        )
                    }
                }
                return
            }
            if (!SpatialServerSettingsModel.canStartUpdate(existingStatus)) return
            candidateToStart = currentFingerprint ?: return
            hubGen = currentGenLocked()
            if (mode == WorkspaceMode.Demo) {
                updatesSeq += 1L
                resetPushBufferLocked()
                clearActivePreflightLocked()
                updatesJob?.cancel()
                updatesJob = null
                activeUpdatesOp = ActiveUpdatesOp.None
                val nextVersion = existingStatus?.latest?.version?.takeIf(String::isNotBlank) ?: "1.14.2"
                val nextBuild = existingStatus?.latest?.build ?: 1402L
                val updated = existingStatus!!.copy(
                    version = nextVersion,
                    build = nextBuild,
                    latest = existingStatus.latest?.copy(newer = false),
                    state = "updated",
                    error = null,
                )
                val record = HubUpdateRecord(
                    fromVersion = existingStatus.version,
                    toVersion = nextVersion,
                    toBuild = nextBuild,
                    result = "updated",
                    auto = false,
                )
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updatesBusy = false,
                            updateStatus = updated,
                            updateHistory = listOf(record) + ui.serverSettings.updateHistory,
                            pendingCompatConfirmStatus = null,
                            pendingCompatNow = false,
                            updatesError = null,
                            updatesHardBlocked = false,
                        ),
                    )
                }
                return
            }
            isOverride = hubUpdatesOverride != null
            resolvedApi = buildUpdatesApiLocked(hubGen)
            if (resolvedApi == null) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updatesError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            updatesSeq += 1L
            seq = updatesSeq
            resetPushBufferLocked()
            clearActivePreflightLocked()
            updatesJob?.cancel()
            updatesJob = null
            activeUpdatesOp = ActiveUpdatesOp.Start
            dismissedCompatToken = null
            dismissedCompatCandidate = null
            dismissedCompatUpgrade = null
            activePreflightExpectedCandidate = candidateToStart
            activePreflightConfirmToken = null
            activePreflightExpectedUpgrade = existingStatus?.upgrade
            activePreflightExpectedRawToken = existingStatus?.confirmClientCompat?.trim()?.takeIf(String::isNotEmpty)
            preflightInvalidatedByPush = false
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        updatesLoading = false,
                        updatesBusy = true,
                        updatesChecking = false,
                        pendingCompatConfirmStatus = null,
                        pendingCompatNow = false,
                        updatesError = null,
                        updatesHardBlocked = false,
                    ),
                )
            }
        }
        val (api, conn, isRouteCurrent) = resolvedApi ?: return
        launchStartUpdate(
            hubGen = hubGen,
            seq = seq,
            activeScope = activeScope,
            api = api,
            conn = conn,
            isRouteCurrent = isRouteCurrent,
            isOverride = isOverride,
            now = now,
            confirmClientCompat = null,
            expectedCandidate = candidateToStart,
        )
    }

    fun confirmClientCompatUpdate(
        expectedConfirmToken: String,
        expectedHubGen: Long? = null,
        expectedCandidate: UpdateCandidateFingerprint? = null,
    ) {
        val requiredToken = expectedConfirmToken.trim()
        if (requiredToken.isEmpty()) return
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolvedApi: ResolvedUpdatesApi?
        val isOverride: Boolean
        val confirmToken: String
        val confirmPendingStatus: HubUpdateStatus
        val confirmCandidate: UpdateCandidateFingerprint?
        val now: Boolean
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (mode !is WorkspaceMode.Live || isUnavailableMode(mode)) return
            val ss = current.serverSettings
            if (ss.updatesLoading || ss.updatesBusy || ss.updatesStatusStale) return
            if (ss.updatesHardBlocked || ss.updateStatus?.isHardBlocked == true || ss.updateStatus?.canUpdate == false) return
            if (SpatialServerSettingsModel.isFailedStatus(ss.updateStatus)) return
            if (SpatialServerSettingsModel.isInProgress(ss.updateStatus)) return
            val pending = ss.pendingCompatConfirmStatus ?: return
            if (!SpatialServerSettingsModel.canConfirmClientCompat(pending)) return
            confirmToken = pending.confirmClientCompat ?: return
            if (confirmToken != requiredToken) return
            confirmPendingStatus = pending
            confirmCandidate = SpatialServerSettingsModel.candidateFingerprint(pending)
            if (expectedCandidate != null && expectedCandidate != confirmCandidate) return
            now = ss.pendingCompatNow
            hubGen = currentGenLocked()
            isOverride = hubUpdatesOverride != null
            resolvedApi = buildUpdatesApiLocked(hubGen)
            if (resolvedApi == null) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updatesError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            updatesSeq += 1L
            seq = updatesSeq
            resetPushBufferLocked()
            activePreflightExpectedCandidate = confirmCandidate
            activePreflightConfirmToken = confirmToken
            activePreflightExpectedUpgrade = pending.upgrade
            activePreflightExpectedRawToken = confirmToken
            preflightInvalidatedByPush = false
            updatesJob?.cancel()
            updatesJob = null
            activeUpdatesOp = ActiveUpdatesOp.Start
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        updatesLoading = false,
                        updatesBusy = true,
                        pendingCompatConfirmStatus = null,
                        pendingCompatNow = false,
                        updatesError = null,
                    ),
                )
            }
        }
        val (api, conn, isRouteCurrent) = resolvedApi ?: return
        launchStartUpdate(
            hubGen = hubGen,
            seq = seq,
            activeScope = activeScope,
            api = api,
            conn = conn,
            isRouteCurrent = isRouteCurrent,
            isOverride = isOverride,
            now = now,
            confirmClientCompat = confirmToken,
            expectedCandidate = confirmCandidate,
            confirmPendingStatus = confirmPendingStatus,
        )
    }

    fun dismissClientCompatConfirmation(
        expectedHubGen: Long? = null,
        expectedConfirmToken: String? = null,
        expectedCandidate: UpdateCandidateFingerprint? = null,
    ) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val pending = state.value.serverSettings.pendingCompatConfirmStatus ?: return
            val pendingToken = pending.confirmClientCompat?.trim()?.takeIf(String::isNotEmpty)
            if (expectedConfirmToken != null) {
                val requiredToken = expectedConfirmToken.trim()
                if (requiredToken.isEmpty() || pendingToken != requiredToken) return
            }
            val pendingFp = SpatialServerSettingsModel.candidateFingerprint(pending)
            if (expectedCandidate != null && expectedCandidate != pendingFp) return
            dismissedCompatToken = pendingToken
            dismissedCompatCandidate = if (dismissedCompatToken != null) pendingFp else null
            dismissedCompatUpgrade = if (dismissedCompatToken != null) pending.upgrade else null
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        pendingCompatConfirmStatus = null,
                        pendingCompatNow = false,
                    ),
                )
            }
        }
    }

    private fun launchStartUpdate(
        hubGen: Long,
        seq: Long,
        activeScope: CoroutineScope,
        api: HubUpdates,
        conn: OkHttpHubConnection?,
        isRouteCurrent: () -> Boolean,
        isOverride: Boolean,
        now: Boolean,
        confirmClientCompat: String?,
        expectedCandidate: UpdateCandidateFingerprint? = null,
        confirmPendingStatus: HubUpdateStatus? = null,
    ) {
        val job = activeScope.launch {
            val previousStatus = synchronized(hubStorageLock) { state.value.serverSettings.updateStatus }
            var preflightStatus: HubUpdateStatus? = null
            suspend fun abortBeforeStart(
                baselineStatus: HubUpdateStatus,
                forceRecheck: Boolean,
                baselineCausalSnapshot: HttpCausalSnapshot = HttpCausalSnapshot(),
            ) {
                val reconciled = reconcileStatusAgainstBufferedPushes(
                    hubGen = hubGen,
                    seq = seq,
                    api = api,
                    conn = conn,
                    isOverride = isOverride,
                    previousStatus = previousStatus,
                    initialStatus = baselineStatus,
                    forceInitialRecheck = forceRecheck,
                    initialCausalSnapshot = baselineCausalSnapshot,
                    isRouteCurrent = isRouteCurrent,
                ) ?: return
                var historyRefreshSeq: Long? = null
                var triggerDeferredCompatRefresh = false
                synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return
                    val dispatchedWrite = activeUpdatesDispatchedWrite
                    updatesJob = null
                    activeUpdatesOp = ActiveUpdatesOp.None
                    if (!isRouteCurrent()) {
                        consumeResidualPushConflictLocked(
                            committedStatus = null,
                            previousStatus = previousStatus,
                        )
                        state.update { current ->
                            current.copy(
                                serverSettings = current.serverSettings.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updatesChecking = false,
                                    updatesStatusStale = true,
                                    updateHistoryStale = true,
                                    pendingCompatConfirmStatus = null,
                                    pendingCompatNow = false,
                                    updatesError = if (dispatchedWrite) "settings_err_uncertain" else "hub_err_transport",
                                ),
                            )
                        }
                        return
                    }
                    val hadDeferredRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
                    val abortCommitted = when {
                        reconciled.statusResult.isSuccess -> reconciled.statusResult.getOrNull()
                        reconciled.statusResult.exceptionOrNull() is HubUpdatesUnsupported -> null
                        else -> baselineStatus.takeUnless(::isBehindObservedRevisionLocked)
                    }
                    val (residualStatusConflict, residualHistoryConflict) = consumeResidualPushConflictLocked(
                        committedStatus = abortCommitted,
                        previousStatus = previousStatus,
                        authoritativeCommitSucceeded = reconciled.statusResult.isSuccess ||
                            reconciled.statusResult.exceptionOrNull() is HubUpdatesUnsupported,
                        confirmedUnfamiliarBlockSeq = reconciled.confirmedUnfamiliarBlockSeq,
                    )
                    triggerDeferredCompatRefresh = hadDeferredRedactedCompat &&
                        reconciled.statusResult.exceptionOrNull() !is HubUpdatesUnsupported &&
                        (reconciled.statusResult.isFailure || residualStatusConflict)
                    if (reconciled.statusResult.isSuccess) {
                        val resolved = reconciled.statusResult.getOrThrow()
                        val actionableCandidate = SpatialServerSettingsModel.canStartUpdate(resolved) &&
                            SpatialServerSettingsModel.candidateFingerprint(resolved) != null
                        val needsHistoryRefresh = reconciled.historyInvalidated || residualHistoryConflict
                        if (needsHistoryRefresh) {
                            historyRefreshSeq = invalidateUpdateHistoryLocked()
                        }
                        state.update { current ->
                            val ss = current.serverSettings
                            val lateCompat = if (residualStatusConflict) null else pendingCompatFromStatusLocked(resolved)
                            current.copy(
                                serverSettings = ss.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updatesChecking = false,
                                    updateStatus = resolved,
                                    updatesStatusStale = SpatialServerSettingsModel.isFailedStatus(resolved) || residualStatusConflict,
                                    updateHistoryStale = if (needsHistoryRefresh) true else ss.updateHistoryStale,
                                    pendingCompatConfirmStatus = lateCompat,
                                    pendingCompatNow = false,
                                    updatesHardBlocked = resolved.isHardBlocked,
                                    updatesError = when {
                                        residualStatusConflict -> "server_update_sync_stale"
                                        actionableCandidate -> "server_update_candidate_changed"
                                        else -> null
                                    },
                                ),
                            )
                        }
                    } else {
                        val recErr = reconciled.statusResult.exceptionOrNull()!!
                        if (recErr is HubUpdatesUnsupported) {
                            val _ = invalidateUpdateHistoryLocked()
                            state.update { current ->
                                current.copy(
                                    serverSettings = current.serverSettings.copy(
                                        updatesLoading = false,
                                        updatesBusy = false,
                                        updatesChecking = false,
                                        updatesSupported = false,
                                        updateStatus = null,
                                        updatesStatusStale = false,
                                        updateHistory = emptyList(),
                                        updateHistoryStale = false,
                                        pendingCompatConfirmStatus = null,
                                        pendingCompatNow = false,
                                        updatesError = null,
                                        updatesHardBlocked = false,
                                    ),
                                )
                            }
                        } else {
                            val needsHistoryRefresh = reconciled.historyInvalidated || residualHistoryConflict
                            if (needsHistoryRefresh) {
                                historyRefreshSeq = invalidateUpdateHistoryLocked()
                            }
                            state.update { current ->
                                val ss = current.serverSettings
                                current.copy(
                                    serverSettings = ss.copy(
                                        updatesLoading = false,
                                        updatesBusy = false,
                                        updatesChecking = false,
                                        updatesStatusStale = true,
                                        updateHistoryStale = if (needsHistoryRefresh) true else ss.updateHistoryStale,
                                        pendingCompatConfirmStatus = null,
                                        pendingCompatNow = false,
                                        updatesError = formatSettingsError(recErr, current.selectedLanguageTag),
                                    ),
                                )
                            }
                        }
                    }
                }
                if (triggerDeferredCompatRefresh) {
                    refreshUpdates(expectedHubGen = hubGen)
                } else {
                    historyRefreshSeq?.let { hSeq ->
                        refreshUpdateHistoryAfterPush(hubGen, hSeq)
                    }
                }
            }
            var preflightCausalSnapshot = HttpCausalSnapshot()
            var startCausalSnapshot = HttpCausalSnapshot()
            val outcome: Result<HubUpdateStatus> = try {
                // Revalidate the live candidate before issuing any start request (both unscoped Install and
                // confirmed client-compat Install) so a release or compatibility impact changed on the server
                // before a live push arrives can never be installed without renewed user review.
                if (expectedCandidate != null || confirmClientCompat != null) {
                    preflightCausalSnapshot = synchronized(hubStorageLock) { snapshotHttpCausalStateLocked() }
                    val precheck = runCatching {
                        runNetworkCall(isOverride) {
                            observeHttpStatusForCurrentHubGen(
                                hubGen = hubGen,
                                expectedSeq = seq,
                                status = api.status(),
                                causalSnapshot = preflightCausalSnapshot,
                                isRouteCurrent = isRouteCurrent,
                            )
                        }
                    }
                    val preErr = precheck.exceptionOrNull()
                    handlePairingExpired(preErr, hubGen, conn, isRouteCurrent)
                    currentCoroutineContext().ensureActive()
                    if (precheck.isFailure) {
                        var historyRefreshSeq: Long? = null
                        var triggerPreflightCompatRefresh = false
                        synchronized(hubStorageLock) {
                            if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                            updatesJob = null
                            activeUpdatesOp = ActiveUpdatesOp.None
                            if (!isRouteCurrent()) {
                                consumeResidualPushConflictLocked(
                                    committedStatus = null,
                                    previousStatus = previousStatus,
                                )
                                clearActivePreflightLocked()
                                state.update { current ->
                                    current.copy(
                                        serverSettings = current.serverSettings.copy(
                                            updatesLoading = false,
                                            updatesBusy = false,
                                            updatesChecking = false,
                                            updatesStatusStale = true,
                                            updateHistoryStale = true,
                                            pendingCompatConfirmStatus = null,
                                            pendingCompatNow = false,
                                            updatesError = "hub_err_transport",
                                        ),
                                    )
                                }
                                return@launch
                            }
                            val hadDeferredRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
                            val (_, residualHistoryConflict) = consumeResidualPushConflictLocked(
                                committedStatus = null,
                                previousStatus = previousStatus,
                            )
                            triggerPreflightCompatRefresh = hadDeferredRedactedCompat && preErr !is HubUpdatesUnsupported
                            clearActivePreflightLocked()
                            if (preErr is HubUpdatesUnsupported) {
                                val _ = invalidateUpdateHistoryLocked()
                            } else if (residualHistoryConflict) {
                                historyRefreshSeq = invalidateUpdateHistoryLocked()
                            }
                            state.update { current ->
                                val ss = current.serverSettings
                                val next = if (preErr is HubUpdatesUnsupported) {
                                    ss.copy(
                                        updatesLoading = false,
                                        updatesBusy = false,
                                        updatesChecking = false,
                                        updatesSupported = false,
                                        updateStatus = null,
                                        updatesStatusStale = false,
                                        updateHistory = emptyList(),
                                        updateHistoryStale = false,
                                        pendingCompatConfirmStatus = null,
                                        pendingCompatNow = false,
                                        updatesError = null,
                                        updatesHardBlocked = false,
                                    )
                                } else {
                                    ss.copy(
                                        updatesLoading = false,
                                        updatesBusy = false,
                                        updatesChecking = false,
                                        updatesStatusStale = true,
                                        updateHistoryStale = ss.updateHistoryStale || residualHistoryConflict,
                                        pendingCompatConfirmStatus = null,
                                        pendingCompatNow = false,
                                        updatesError = formatSettingsError(preErr!!, current.selectedLanguageTag),
                                    )
                                }
                                current.copy(serverSettings = next)
                            }
                        }
                        if (triggerPreflightCompatRefresh) {
                            refreshUpdates(expectedHubGen = hubGen)
                        } else {
                            historyRefreshSeq?.let { hSeq ->
                                refreshUpdateHistoryAfterPush(hubGen, hSeq)
                            }
                        }
                        return@launch
                    }
                    val freshStatus = precheck.getOrThrow()
                    val (freshCompatible, invalidatedDuringPreflight) = synchronized(hubStorageLock) {
                        if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                        if (!isRouteCurrent()) {
                            updatesJob = null
                            activeUpdatesOp = ActiveUpdatesOp.None
                            consumeResidualPushConflictLocked(
                                committedStatus = null,
                                previousStatus = previousStatus,
                            )
                            clearActivePreflightLocked()
                            state.update { current ->
                                current.copy(
                                    serverSettings = current.serverSettings.copy(
                                        updatesLoading = false,
                                        updatesBusy = false,
                                        updatesChecking = false,
                                        updatesStatusStale = true,
                                        updateHistoryStale = true,
                                        pendingCompatConfirmStatus = null,
                                        pendingCompatNow = false,
                                        updatesError = "hub_err_transport",
                                    ),
                                )
                            }
                            return@launch
                        }
                        val behindWatermark = isBehindObservedRevisionLocked(freshStatus) ||
                            hasNewerUnfamiliarBlockForStatusLocked(freshStatus, preflightCausalSnapshot)
                        if (!behindWatermark) {
                            preflightStatus = freshStatus
                            recordTokenRequirementLocked(
                                status = freshStatus,
                                authoritativeHttp = true,
                                causalSnapshot = preflightCausalSnapshot,
                            )
                        }
                        val buffered = deferredHubUpdatePush
                        val freshOk = !behindWatermark &&
                            !state.value.serverSettings.updatesStatusStale &&
                            isStatusCompatibleWithActivePreflightLocked(freshStatus)
                        val invalidated = behindWatermark ||
                            state.value.serverSettings.updatesStatusStale ||
                            preflightInvalidatedByPush ||
                            (buffered != null && !isStatusCompatibleWithActivePreflightLocked(buffered))
                        if (!freshOk || invalidated) {
                            clearActivePreflightLocked()
                        } else {
                            // Keep any active auto-write replay guard aligned with the authoritative preflight
                            // status so if api.start() fails definitively and publishes safePreflight, both the
                            // auto anchor and visible stale state stay reconciled without leaving a hidden block.
                            reconcileAutoWriteSnapshotWithHttpLocked(status = freshStatus)
                            observedHttpAutoDisagreementDuringOp = false
                        }
                        // Keep activePreflightExpectedCandidate armed across the transition into runNetworkCall()
                        // until the final atomic pre-dispatch gate right before api.start().
                        freshOk to invalidated
                    }
                    if (!freshCompatible || invalidatedDuringPreflight) {
                        abortBeforeStart(
                            baselineStatus = freshStatus,
                            forceRecheck = invalidatedDuringPreflight,
                            baselineCausalSnapshot = preflightCausalSnapshot,
                        )
                        return@launch
                    }
                }

                var latePreflightAbort = false
                beforeStartDispatchHookForTest?.invoke()
                val dispatchResult = runCatching {
                    runNetworkCall(isOverride) {
                        synchronized(hubStorageLock) {
                            if (!isCurrentHubGen(hubGen) ||
                                updatesSeq != seq ||
                                !isRouteCurrent() ||
                                isUnavailableMode(state.value.workspaceMode)
                            ) {
                                throw CancellationException("Server update superseded before dispatch")
                            }
                            val dispatchBaseline = preflightStatus ?: confirmPendingStatus ?: previousStatus
                            val baselineInvalidated = isMutationBaselineInvalidatedLocked(
                                baseline = dispatchBaseline,
                                causalSnapshot = preflightCausalSnapshot,
                                requireMissingCompatTokenCheck = true,
                                providedConfirmClientCompat = confirmClientCompat,
                            )
                            val pushInvalidated = if (expectedCandidate != null || confirmClientCompat != null) {
                                val buffered = deferredHubUpdatePush
                                preflightInvalidatedByPush ||
                                    (buffered != null && !isStatusCompatibleWithActivePreflightLocked(buffered))
                            } else {
                                false
                            }
                            clearActivePreflightLocked()
                            if (baselineInvalidated || pushInvalidated) {
                                latePreflightAbort = true
                                return@runNetworkCall null
                            }
                            activeUpdatesDispatchedWrite = true
                            startCausalSnapshot = snapshotHttpCausalStateLocked()
                        }
                        observeHttpStatusForCurrentHubGen(
                            hubGen = hubGen,
                            expectedSeq = seq,
                            status = api.start(now = now, confirmClientCompat = confirmClientCompat),
                            causalSnapshot = startCausalSnapshot,
                            isRouteCurrent = isRouteCurrent,
                        )
                    }
                }
                if (latePreflightAbort) {
                    abortBeforeStart(
                        baselineStatus = preflightStatus ?: confirmPendingStatus ?: previousStatus!!,
                        forceRecheck = true,
                        baselineCausalSnapshot = preflightCausalSnapshot,
                    )
                    return@launch
                }
                dispatchResult.map { it!! }
            } finally {
                synchronized(hubStorageLock) {
                    if (updatesSeq == seq) {
                        clearActivePreflightLocked()
                    }
                }
            }
            val err = outcome.exceptionOrNull()
            handlePairingExpired(err, hubGen, conn, isRouteCurrent)
            currentCoroutineContext().ensureActive()
            var finalOutcome = outcome
            var historyInvalidated = preflightStatus != null && shouldInvalidateHistoryOnPush(previousStatus, preflightStatus)
            var conflictAbortedStart = false
            var reconciliationFailed = false
            var reconciledConflictStatus: HubUpdateStatus? = null
            var confirmedBlockSeq = 0L
            if (outcome.isSuccess) {
                val reconciled = reconcileStatusAgainstBufferedPushes(
                    hubGen = hubGen,
                    seq = seq,
                    api = api,
                    conn = conn,
                    isOverride = isOverride,
                    previousStatus = previousStatus,
                    initialStatus = outcome.getOrThrow(),
                    initialCausalSnapshot = startCausalSnapshot,
                    isRouteCurrent = isRouteCurrent,
                ) ?: return@launch
                finalOutcome = reconciled.statusResult
                reconciliationFailed = reconciled.statusResult.isFailure
                historyInvalidated = historyInvalidated || reconciled.historyInvalidated
                confirmedBlockSeq = reconciled.confirmedUnfamiliarBlockSeq
            } else if (err is HubUpdateConflictException) {
                val conflictStatus = err.status.copy(error = null, whyNot = null)
                historyInvalidated = historyInvalidated ||
                    shouldInvalidateHistoryOnPush(previousStatus, err.status) ||
                    shouldInvalidateHistoryOnPush(previousStatus, conflictStatus)
                var supersededConflict = false
                val conflictNeedsReconcile = synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || isUnavailableMode(state.value.workspaceMode)) return@launch
                    if (!isRouteCurrent()) {
                        false
                    } else if (updatesSeq != seq) {
                        supersededConflict = true
                        false
                    } else {
                        val behindWatermark = isBehindObservedRevisionLocked(conflictStatus) ||
                            SpatialServerSettingsModel.isOlderUpgradeRevision(previousStatus, conflictStatus)
                        val blockedByUnfamiliar = hasNewerUnfamiliarBlockForStatusLocked(conflictStatus, startCausalSnapshot)
                        val hasBufferedPush = receivedAnyHubUpdatePushDuringOp || deferredHubUpdatePush != null
                        if (!behindWatermark) {
                            val activeAutoWrite = lastCommittedAutoWrite
                            if (activeAutoWrite != null && conflictStatus.auto != activeAutoWrite.auto) {
                                observedHttpAutoDisagreementDuringOp = true
                            }
                        }
                        if (!behindWatermark && !blockedByUnfamiliar && !hasBufferedPush) {
                            confirmedBlockSeq = startCausalSnapshot.unfamiliarBlockSeq
                            recordTokenRequirementLocked(
                                status = conflictStatus,
                                authoritativeHttp = true,
                                causalSnapshot = startCausalSnapshot,
                            )
                        } else {
                            if (!behindWatermark) {
                                recordUnfamiliarSourceReplayBlockLocked(conflictStatus)
                            }
                            recordTokenRequirementLocked(conflictStatus, authoritativeHttp = false)
                        }
                        // Reconcile whenever ANY push arrived during start, a newer competing epoch/block arrived,
                        // or the 409 response predates the committed/observed revision watermark so a stale or
                        // blocked 409 can never prematurely retire epochs, regress revision, or arm a superseded banner.
                        hasBufferedPush || behindWatermark || blockedByUnfamiliar
                    }
                }
                if (supersededConflict) {
                    observeHttpStatusForCurrentHubGen(
                        hubGen = hubGen,
                        expectedSeq = seq,
                        status = conflictStatus,
                        causalSnapshot = startCausalSnapshot,
                        isRouteCurrent = isRouteCurrent,
                    )
                    return@launch
                }
                if (conflictNeedsReconcile) {
                    val reconciled = reconcileStatusAgainstBufferedPushes(
                        hubGen = hubGen,
                        seq = seq,
                        api = api,
                        conn = conn,
                        isOverride = isOverride,
                        previousStatus = previousStatus,
                        initialStatus = conflictStatus,
                        forceInitialRecheck = true,
                        initialCausalSnapshot = startCausalSnapshot,
                        isRouteCurrent = isRouteCurrent,
                    ) ?: return@launch
                    historyInvalidated = historyInvalidated || reconciled.historyInvalidated
                    confirmedBlockSeq = reconciled.confirmedUnfamiliarBlockSeq
                    if (reconciled.statusResult.isSuccess) {
                        val resolved = reconciled.statusResult.getOrThrow()
                        val conflictStillMatches =
                            SpatialServerSettingsModel.candidateFingerprint(resolved) == SpatialServerSettingsModel.candidateFingerprint(conflictStatus) &&
                                resolved.canUpdate &&
                                !resolved.isHardBlocked &&
                                !SpatialServerSettingsModel.isInProgress(resolved) &&
                                !SpatialServerSettingsModel.isFailedStatus(resolved) &&
                                resolved.upgrade == conflictStatus.upgrade &&
                                resolved.confirmClientCompat == conflictStatus.confirmClientCompat
                        if (conflictStillMatches) {
                            // Keep newer server settings (e.g. auto-update toggle) from the authoritative recheck
                            // while preserving the verified 409 confirmation token only when it survived every round.
                            reconciledConflictStatus = resolved
                        } else {
                            conflictAbortedStart = true
                            finalOutcome = Result.success(resolved)
                        }
                    } else {
                        reconciliationFailed = true
                        finalOutcome = reconciled.statusResult
                    }
                }
            }
            val finalErr = finalOutcome.exceptionOrNull()
            var historyRefreshSeq: Long? = null
            var triggerDeferredCompatRefresh = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                val dispatchedWrite = activeUpdatesDispatchedWrite
                updatesJob = null
                activeUpdatesOp = ActiveUpdatesOp.None
                if (!isRouteCurrent()) {
                    consumeResidualPushConflictLocked(
                        committedStatus = null,
                        previousStatus = previousStatus,
                    )
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesStatusStale = true,
                                updateHistoryStale = true,
                                pendingCompatConfirmStatus = null,
                                pendingCompatNow = false,
                                updatesError = if (dispatchedWrite) "settings_err_uncertain" else "hub_err_transport",
                            ),
                        )
                    }
                    return@launch
                }
                val hadDeferredRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
                val committedForConflict = when {
                    finalOutcome.isSuccess -> finalOutcome.getOrNull()
                    finalErr is HubUpdateConflictException -> reconciledConflictStatus ?: finalErr.status.copy(error = null, whyNot = null)
                    finalErr is HubUpdatesUnsupported -> null
                    else -> preflightStatus
                }
                val (residualStatusConflict, residualHistoryConflict) = consumeResidualPushConflictLocked(
                    committedStatus = committedForConflict,
                    previousStatus = previousStatus,
                    authoritativeCommitSucceeded = finalOutcome.isSuccess ||
                        finalErr is HubUpdatesUnsupported ||
                        (finalErr is HubUpdateConflictException &&
                            !reconciliationFailed &&
                            !isBehindObservedRevisionLocked(reconciledConflictStatus ?: finalErr.status)),
                    confirmedUnfamiliarBlockSeq = confirmedBlockSeq,
                )
                triggerDeferredCompatRefresh = hadDeferredRedactedCompat &&
                    finalErr !is HubUpdatesUnsupported &&
                    (finalOutcome.isFailure || residualStatusConflict) &&
                    !(finalErr is HubUpdateConflictException && !reconciliationFailed && !residualStatusConflict)
                val effectiveHistoryInvalidated = historyInvalidated || residualHistoryConflict
                if (finalErr is HubUpdatesUnsupported) {
                    val _ = invalidateUpdateHistoryLocked()
                } else if (effectiveHistoryInvalidated) {
                    historyRefreshSeq = invalidateUpdateHistoryLocked()
                }
                state.update { current ->
                    val ss = current.serverSettings
                    val next = when {
                        finalOutcome.isSuccess -> {
                            val status = finalOutcome.getOrThrow()
                            val lateCompat = if (residualStatusConflict) null else pendingCompatFromStatusLocked(status)
                            val silentConflictAbort = conflictAbortedStart &&
                                lateCompat == null &&
                                SpatialServerSettingsModel.canStartUpdate(status)
                            ss.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updateStatus = status,
                                updatesStatusStale = SpatialServerSettingsModel.isFailedStatus(status) || residualStatusConflict,
                                updateHistoryStale = if (effectiveHistoryInvalidated) true else ss.updateHistoryStale,
                                pendingCompatConfirmStatus = lateCompat,
                                pendingCompatNow = if (lateCompat != null) now else false,
                                updatesError = when {
                                    silentConflictAbort -> "server_update_candidate_changed"
                                    residualStatusConflict -> "server_update_sync_stale"
                                    else -> null
                                },
                                updatesHardBlocked = status.isHardBlocked,
                            )
                        }
                        finalErr is HubUpdateConflictException -> {
                            val rawFailed = SpatialServerSettingsModel.isFailedStatus(finalErr.status)
                            val conflictStatus = reconciledConflictStatus ?: finalErr.status.copy(error = null, whyNot = null)
                            when {
                                residualStatusConflict -> ss.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updateStatus = conflictStatus,
                                    updatesStatusStale = true,
                                    updateHistoryStale = if (effectiveHistoryInvalidated) true else ss.updateHistoryStale,
                                    pendingCompatConfirmStatus = null,
                                    pendingCompatNow = false,
                                    updatesHardBlocked = conflictStatus.isHardBlocked,
                                    updatesError = "server_update_sync_stale",
                                )
                                conflictStatus.isHardBlocked -> ss.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updateStatus = conflictStatus,
                                    updatesStatusStale = rawFailed,
                                    updateHistoryStale = if (effectiveHistoryInvalidated) true else ss.updateHistoryStale,
                                    pendingCompatConfirmStatus = null,
                                    pendingCompatNow = false,
                                    updatesHardBlocked = true,
                                    updatesError = null,
                                )
                                !rawFailed && SpatialServerSettingsModel.canConfirmClientCompat(conflictStatus) -> ss.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updateStatus = conflictStatus,
                                    updatesStatusStale = false,
                                    updateHistoryStale = if (effectiveHistoryInvalidated) true else ss.updateHistoryStale,
                                    pendingCompatConfirmStatus = conflictStatus,
                                    pendingCompatNow = now,
                                    updatesHardBlocked = false,
                                    updatesError = null,
                                )
                                else -> ss.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updateStatus = conflictStatus,
                                    updatesStatusStale = rawFailed,
                                    updateHistoryStale = if (effectiveHistoryInvalidated) true else ss.updateHistoryStale,
                                    pendingCompatConfirmStatus = null,
                                    pendingCompatNow = false,
                                    updatesHardBlocked = false,
                                    updatesError = "hub_err_server",
                                )
                            }
                        }
                        finalErr is HubUpdatesUnsupported -> ss.copy(
                            updatesLoading = false,
                            updatesBusy = false,
                            updatesSupported = false,
                            updateStatus = null,
                            updatesStatusStale = false,
                            updateHistory = emptyList(),
                            updateHistoryStale = false,
                            pendingCompatConfirmStatus = null,
                            pendingCompatNow = false,
                            updatesError = null,
                            updatesHardBlocked = false,
                        )
                        else -> {
                            val safePreflight = preflightStatus?.takeUnless(::isBehindObservedRevisionLocked)
                            val preflightBehindWatermark = preflightStatus != null && safePreflight == null
                            ss.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updateStatus = safePreflight ?: ss.updateStatus,
                                updatesStatusStale = ss.updatesStatusStale ||
                                    preflightBehindWatermark ||
                                    reconciliationFailed ||
                                    residualStatusConflict ||
                                    pendingAmbiguousAutoWriteBlockSeq != null ||
                                    SpatialServerSettingsModel.isAmbiguousWriteError(finalErr!!),
                                updateHistoryStale = ss.updateHistoryStale || effectiveHistoryInvalidated,
                                pendingCompatConfirmStatus = null,
                                pendingCompatNow = false,
                                updatesError = formatSettingsError(
                                    err = finalErr!!,
                                    languageTag = current.selectedLanguageTag,
                                    isWrite = !reconciliationFailed,
                                ),
                            )
                        }
                    }
                    current.copy(serverSettings = next)
                }
            }
            if (triggerDeferredCompatRefresh) {
                refreshUpdates(expectedHubGen = hubGen)
            } else {
                historyRefreshSeq?.let { hSeq ->
                    refreshUpdateHistoryAfterPush(hubGen, hSeq)
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && updatesSeq == seq) {
                if (job.isActive) updatesJob = job
            } else {
                job.cancel()
            }
        }
    }

    fun setAutoUpdateEnabled(
        enabled: Boolean,
        expectedHubGen: Long? = null,
        expectedSource: String? = null,
    ) {
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolvedApi: ResolvedUpdatesApi?
        val isOverride: Boolean
        val previousStatus: HubUpdateStatus?
        val priorPendingCompat: HubUpdateStatus?
        val priorPendingCompatNow: Boolean
        val boundSource: String?
        val preflightCausalSnapshot: HttpCausalSnapshot
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (isUnavailableMode(mode)) return
            if (current.serverSettings.updatesLoading || current.serverSettings.updatesBusy) return
            previousStatus = current.serverSettings.updateStatus
            priorPendingCompat = current.serverSettings.pendingCompatConfirmStatus
            priorPendingCompatNow = current.serverSettings.pendingCompatNow
            if (current.serverSettings.updatesStatusStale) return
            if (mode is WorkspaceMode.Live && current.serverSettings.updateStatus?.canUpdate != true) return
            val normalizedExpectedSource = expectedSource?.trim()?.lowercase()?.takeIf(String::isNotEmpty)
            val displayedSource = SpatialServerSettingsModel.effectiveUpdateSource(previousStatus)
            if (normalizedExpectedSource != null && displayedSource != null && normalizedExpectedSource != displayedSource) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updatesError = "server_update_source_changed",
                        ),
                    )
                }
                return
            }
            boundSource = normalizedExpectedSource ?: displayedSource
            hubGen = currentGenLocked()
            if (mode == WorkspaceMode.Demo) {
                val base = current.serverSettings.updateStatus ?: SpatialServerSettingsModel.demoUpdateStatus()
                if (!base.canUpdate) return
                updatesSeq += 1L
                resetPushBufferLocked()
                recordTokenRequirementLocked(priorPendingCompat)
                clearActivePreflightLocked()
                updatesJob?.cancel()
                updatesJob = null
                activeUpdatesOp = ActiveUpdatesOp.None
                state.update { ui ->
                    val status = base.copy(auto = enabled)
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updateStatus = status,
                            updatesStatusStale = false,
                            pendingCompatConfirmStatus = null,
                            pendingCompatNow = false,
                            updatesError = null,
                            updatesHardBlocked = status.isHardBlocked,
                        ),
                    )
                }
                return
            }
            isOverride = hubUpdatesOverride != null
            resolvedApi = buildUpdatesApiLocked(hubGen)
            if (resolvedApi == null) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updatesError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            updatesSeq += 1L
            seq = updatesSeq
            resetPushBufferLocked()
            recordTokenRequirementLocked(priorPendingCompat)
            clearActivePreflightLocked()
            updatesJob?.cancel()
            updatesJob = null
            activeUpdatesOp = ActiveUpdatesOp.AutoWrite
            preflightCausalSnapshot = snapshotHttpCausalStateLocked()
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        updatesLoading = false,
                        updatesBusy = true,
                        pendingCompatConfirmStatus = null,
                        pendingCompatNow = false,
                        updatesError = null,
                    ),
                )
            }
        }
        val (api, conn, isRouteCurrent) = resolvedApi ?: return
        val job = activeScope.launch {
            // Revalidate the live update source via route-pinned HTTP preflight before issuing
            // PUT /api/v1/hub/update/settings so a silent release -> web-dev channel switch by another
            // client can never enable development automatic adoption without user review.
            val precheck = runCatching {
                runNetworkCall(isOverride) {
                    observeHttpStatusForCurrentHubGen(
                        hubGen = hubGen,
                        expectedSeq = seq,
                        status = api.status(),
                        causalSnapshot = preflightCausalSnapshot,
                        isRouteCurrent = isRouteCurrent,
                    )
                }
            }
            val preErr = precheck.exceptionOrNull()
            handlePairingExpired(preErr, hubGen, conn, isRouteCurrent)
            currentCoroutineContext().ensureActive()
            if (precheck.isFailure) {
                var historyRefreshSeq: Long? = null
                var triggerPreflightCompatRefresh = false
                synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                    updatesJob = null
                    activeUpdatesOp = ActiveUpdatesOp.None
                    if (!isRouteCurrent()) {
                        consumeResidualPushConflictLocked(
                            committedStatus = null,
                            previousStatus = previousStatus,
                        )
                        state.update { current ->
                            current.copy(
                                serverSettings = current.serverSettings.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updatesChecking = false,
                                    updatesStatusStale = true,
                                    updateHistoryStale = true,
                                    pendingCompatConfirmStatus = null,
                                    pendingCompatNow = false,
                                    updatesError = "hub_err_transport",
                                ),
                            )
                        }
                        return@launch
                    }
                    val hadDeferredRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
                    val (_, residualHistoryConflict) = consumeResidualPushConflictLocked(
                        committedStatus = null,
                        previousStatus = previousStatus,
                    )
                    triggerPreflightCompatRefresh = hadDeferredRedactedCompat && preErr !is HubUpdatesUnsupported
                    if (preErr is HubUpdatesUnsupported) {
                        val _ = invalidateUpdateHistoryLocked()
                    } else if (residualHistoryConflict) {
                        historyRefreshSeq = invalidateUpdateHistoryLocked()
                    }
                    state.update { current ->
                        val ss = current.serverSettings
                        val next = if (preErr is HubUpdatesUnsupported) {
                            ss.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesSupported = false,
                                updateStatus = null,
                                updatesStatusStale = false,
                                updateHistory = emptyList(),
                                updateHistoryStale = false,
                                pendingCompatConfirmStatus = null,
                                pendingCompatNow = false,
                                updatesError = null,
                                updatesHardBlocked = false,
                            )
                        } else {
                            ss.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesStatusStale = true,
                                updateHistoryStale = ss.updateHistoryStale || residualHistoryConflict,
                                pendingCompatConfirmStatus = null,
                                pendingCompatNow = false,
                                updatesError = formatSettingsError(preErr!!, current.selectedLanguageTag, isWrite = false),
                            )
                        }
                        current.copy(serverSettings = next)
                    }
                }
                if (triggerPreflightCompatRefresh) {
                    refreshUpdates(expectedHubGen = hubGen)
                } else {
                    historyRefreshSeq?.let { hSeq ->
                        refreshUpdateHistoryAfterPush(hubGen, hSeq)
                    }
                }
                return@launch
            }
            val freshStatus = precheck.getOrThrow()
            var preflightStatus: HubUpdateStatus? = null
            var abortedBeforePut = false
            var abortedDueToSourceChange = false
            var abortedNeedsRecheck = false
            var abortedBaseline: HubUpdateStatus? = null
            var dispatchCausalSnapshot = preflightCausalSnapshot
            val preflightAccepted = synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                if (!isRouteCurrent()) {
                    updatesJob = null
                    activeUpdatesOp = ActiveUpdatesOp.None
                    consumeResidualPushConflictLocked(
                        committedStatus = null,
                        previousStatus = previousStatus,
                    )
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesStatusStale = true,
                                updateHistoryStale = true,
                                pendingCompatConfirmStatus = null,
                                pendingCompatNow = false,
                                updatesError = "hub_err_transport",
                            ),
                        )
                    }
                    return@launch
                }
                val behindWatermark = isBehindObservedRevisionLocked(freshStatus) ||
                    hasNewerUnfamiliarBlockForStatusLocked(freshStatus, preflightCausalSnapshot)
                if (!behindWatermark) {
                    preflightStatus = freshStatus
                    recordTokenRequirementLocked(
                        status = freshStatus,
                        authoritativeHttp = true,
                        causalSnapshot = preflightCausalSnapshot,
                    )
                }
                val sourceChanged = boundSource != null &&
                    SpatialServerSettingsModel.effectiveUpdateSource(freshStatus) != boundSource
                val buffered = deferredHubUpdatePush
                val bufferedSourceChanged = buffered != null &&
                    boundSource != null &&
                    SpatialServerSettingsModel.effectiveUpdateSource(buffered) != boundSource
                val pushInvalidated = deferredPushArrivalCount > 1 ||
                    (buffered != null && (
                        isUnfamiliarBroadcastEpochLocked(buffered) ||
                            bufferedSourceChanged ||
                            !buffered.canUpdate ||
                            !SpatialServerSettingsModel.isEquivalentPushToStatus(buffered, freshStatus)
                        ))
                val freshOk = !behindWatermark &&
                    !state.value.serverSettings.updatesStatusStale &&
                    freshStatus.canUpdate &&
                    !sourceChanged &&
                    isRouteCurrent()
                if (!freshOk || pushInvalidated) {
                    abortedBeforePut = true
                    abortedDueToSourceChange = sourceChanged || bufferedSourceChanged
                    abortedNeedsRecheck = behindWatermark || pushInvalidated
                    abortedBaseline = freshStatus
                    false
                } else {
                    reconcileAutoWriteSnapshotWithHttpLocked(status = freshStatus)
                    observedHttpAutoDisagreementDuringOp = false
                    true
                }
            }
            val outcome: Result<HubUpdateStatus?> = if (!preflightAccepted) {
                Result.success(abortedBaseline)
            } else {
                beforeAutoDispatchHookForTest?.invoke()
                runCatching {
                    runNetworkCall(isOverride) {
                        synchronized(hubStorageLock) {
                            if (!isCurrentHubGen(hubGen) ||
                                updatesSeq != seq ||
                                !isRouteCurrent() ||
                                isUnavailableMode(state.value.workspaceMode)
                            ) {
                                throw CancellationException("Server auto-update superseded before dispatch")
                            }
                            val baseline = preflightStatus ?: previousStatus ?: state.value.serverSettings.updateStatus
                            val buffered = deferredHubUpdatePush
                            val bufferedSourceChanged = buffered != null &&
                                boundSource != null &&
                                SpatialServerSettingsModel.effectiveUpdateSource(buffered) != boundSource
                            val invalidated = isMutationBaselineInvalidatedLocked(
                                baseline = baseline,
                                causalSnapshot = preflightCausalSnapshot,
                            ) || deferredPushArrivalCount > 1 ||
                                (buffered != null && (
                                    isUnfamiliarBroadcastEpochLocked(buffered) ||
                                        bufferedSourceChanged ||
                                        !buffered.canUpdate ||
                                        (baseline != null && !SpatialServerSettingsModel.isEquivalentPushToStatus(buffered, baseline))
                                    ))
                            if (invalidated) {
                                abortedBeforePut = true
                                abortedDueToSourceChange = bufferedSourceChanged
                                abortedNeedsRecheck = true
                                abortedBaseline = baseline
                                return@runNetworkCall null
                            }
                            activeUpdatesDispatchedWrite = true
                            dispatchCausalSnapshot = snapshotHttpCausalStateLocked()
                        }
                        observeHttpStatusForCurrentHubGen(
                            hubGen = hubGen,
                            expectedSeq = seq,
                            status = api.settings(auto = enabled),
                            causalSnapshot = dispatchCausalSnapshot,
                            isRouteCurrent = isRouteCurrent,
                        )
                    }
                }
            }
            val err = outcome.exceptionOrNull()
            handlePairingExpired(err, hubGen, conn, isRouteCurrent)
            currentCoroutineContext().ensureActive()
            var finalOutcome: Result<HubUpdateStatus> = if (abortedBeforePut) {
                abortedBaseline?.let { Result.success(it) } ?: Result.failure(HubUpdateSyncStaleException())
            } else {
                outcome.map { it!! }
            }
            var historyInvalidated = preflightStatus != null && shouldInvalidateHistoryOnPush(previousStatus, preflightStatus)
            var reconciliationFailed = abortedBeforePut && abortedBaseline == null
            var confirmedBlockSeq = 0L
            var committedPutStatus: HubUpdateStatus? = null
            var provisionalAutoStatus: HubUpdateStatus? = null
            if (abortedBeforePut) {
                val baseline = abortedBaseline
                if (baseline != null) {
                    val reconciled = reconcileStatusAgainstBufferedPushes(
                        hubGen = hubGen,
                        seq = seq,
                        api = api,
                        conn = conn,
                        isOverride = isOverride,
                        previousStatus = previousStatus,
                        initialStatus = baseline,
                        forceInitialRecheck = abortedNeedsRecheck,
                        preservedTokenStatus = priorPendingCompat,
                        initialCausalSnapshot = preflightCausalSnapshot,
                        isRouteCurrent = isRouteCurrent,
                    ) ?: return@launch
                    finalOutcome = reconciled.statusResult
                    reconciliationFailed = reconciled.statusResult.isFailure
                    historyInvalidated = historyInvalidated || reconciled.historyInvalidated
                    confirmedBlockSeq = reconciled.confirmedUnfamiliarBlockSeq
                }
            } else if (finalOutcome.isSuccess) {
                val putStatus = finalOutcome.getOrThrow()
                committedPutStatus = putStatus
                synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                    if (isRouteCurrent() && !isBehindObservedRevisionLocked(putStatus)) {
                        provisionalAutoStatus = putStatus
                        // Record a provisional auto-write guard immediately upon PUT success (independent of any
                        // concurrent unfamiliar-epoch block) so even if reconciliation returns 404 or fails and a
                        // later authoritative GET confirms this epoch/revision, pre-write replays still reconcile.
                        recordCommittedAutoWriteLocked(writtenStatus = putStatus)
                    }
                }
                val reconciled = reconcileStatusAgainstBufferedPushes(
                    hubGen = hubGen,
                    seq = seq,
                    api = api,
                    conn = conn,
                    isOverride = isOverride,
                    previousStatus = previousStatus,
                    initialStatus = putStatus,
                    preservedTokenStatus = priorPendingCompat,
                    initialCausalSnapshot = dispatchCausalSnapshot,
                    isRouteCurrent = isRouteCurrent,
                ) ?: return@launch
                finalOutcome = reconciled.statusResult
                reconciliationFailed = reconciled.statusResult.isFailure
                historyInvalidated = historyInvalidated || reconciled.historyInvalidated
                confirmedBlockSeq = reconciled.confirmedUnfamiliarBlockSeq
            }
            val finalErr = finalOutcome.exceptionOrNull()
            var historyRefreshSeq: Long? = null
            var triggerDeferredCompatRefresh = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                val dispatchedWrite = activeUpdatesDispatchedWrite
                updatesJob = null
                activeUpdatesOp = ActiveUpdatesOp.None
                if (!isRouteCurrent()) {
                    consumeResidualPushConflictLocked(
                        committedStatus = null,
                        previousStatus = previousStatus,
                    )
                    if (dispatchedWrite) {
                        unfamiliarEpochBlockSeq += 1L
                        pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
                    }
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesStatusStale = true,
                                updateHistoryStale = true,
                                pendingCompatConfirmStatus = null,
                                pendingCompatNow = false,
                                updatesError = if (dispatchedWrite) "settings_err_uncertain" else "hub_err_transport",
                            ),
                        )
                    }
                    return@launch
                }
                val hadDeferredRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
                val finalStatus = finalOutcome.getOrNull()
                if (!abortedBeforePut &&
                    provisionalAutoStatus == null &&
                    finalErr != null &&
                    SpatialServerSettingsModel.isAmbiguousWriteError(finalErr)
                ) {
                    // Record ambiguous-write uncertainty independently of prior snapshots and revision
                    // watermarks so neither polarity nor a buffered higher revision can clear stale without HTTP.
                    unfamiliarEpochBlockSeq += 1L
                    pendingAmbiguousAutoWriteBlockSeq = unfamiliarEpochBlockSeq
                }
                val committedForConflict = when {
                    finalOutcome.isSuccess -> finalStatus
                    finalErr is HubUpdatesUnsupported -> null
                    else -> preflightStatus
                }
                val (residualStatusConflict, residualHistoryConflict) = consumeResidualPushConflictLocked(
                    committedStatus = committedForConflict,
                    previousStatus = previousStatus,
                    authoritativeCommitSucceeded = finalOutcome.isSuccess || finalErr is HubUpdatesUnsupported,
                    recordAutoWrite = finalStatus != null && committedPutStatus != null,
                    provisionalAutoWriteStatus = provisionalAutoStatus,
                    confirmedUnfamiliarBlockSeq = confirmedBlockSeq,
                )
                triggerDeferredCompatRefresh = hadDeferredRedactedCompat &&
                    finalErr !is HubUpdatesUnsupported &&
                    (finalOutcome.isFailure || residualStatusConflict)
                val effectiveHistoryInvalidated = historyInvalidated || residualHistoryConflict
                if (finalErr is HubUpdatesUnsupported) {
                    val _ = invalidateUpdateHistoryLocked()
                } else if (effectiveHistoryInvalidated) {
                    historyRefreshSeq = invalidateUpdateHistoryLocked()
                }
                state.update { current ->
                    val ss = current.serverSettings
                    val next = when {
                        finalOutcome.isSuccess -> {
                            val status = finalOutcome.getOrThrow()
                            val lateCompat = if (residualStatusConflict) null else pendingCompatFromStatusLocked(status)
                            val preservedCompatNow = lateCompat != null &&
                                priorPendingCompat != null &&
                                SpatialServerSettingsModel.candidateFingerprint(lateCompat)?.withoutToken() == SpatialServerSettingsModel.candidateFingerprint(priorPendingCompat)?.withoutToken() &&
                                lateCompat.upgrade == priorPendingCompat.upgrade &&
                                priorPendingCompatNow
                            ss.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updateStatus = status,
                                updatesStatusStale = SpatialServerSettingsModel.isFailedStatus(status) || residualStatusConflict,
                                updateHistoryStale = if (effectiveHistoryInvalidated) true else ss.updateHistoryStale,
                                pendingCompatConfirmStatus = lateCompat,
                                pendingCompatNow = preservedCompatNow,
                                updatesError = when {
                                    residualStatusConflict -> "server_update_sync_stale"
                                    abortedDueToSourceChange -> "server_update_source_changed"
                                    else -> null
                                },
                                updatesHardBlocked = status.isHardBlocked,
                            )
                        }
                        finalErr is HubUpdatesUnsupported -> ss.copy(
                            updatesLoading = false,
                            updatesBusy = false,
                            updatesSupported = false,
                            updateStatus = null,
                            updatesStatusStale = false,
                            updateHistory = emptyList(),
                            updateHistoryStale = false,
                            pendingCompatConfirmStatus = null,
                            pendingCompatNow = false,
                            updatesError = null,
                            updatesHardBlocked = false,
                        )
                        finalErr is HubUpdateActionUnsupportedException -> {
                            val safePreflight = preflightStatus?.takeUnless(::isBehindObservedRevisionLocked)
                            val preflightBehindWatermark = preflightStatus != null && safePreflight == null
                            ss.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updateStatus = safePreflight ?: ss.updateStatus,
                                updatesStatusStale = ss.updatesStatusStale ||
                                    preflightBehindWatermark ||
                                    reconciliationFailed ||
                                    residualStatusConflict ||
                                    pendingAmbiguousAutoWriteBlockSeq != null,
                                updateHistoryStale = ss.updateHistoryStale || effectiveHistoryInvalidated,
                                pendingCompatConfirmStatus = null,
                                pendingCompatNow = false,
                                updatesError = formatSettingsError(finalErr, current.selectedLanguageTag),
                            )
                        }
                        else -> {
                            val safePreflight = preflightStatus?.takeUnless(::isBehindObservedRevisionLocked)
                            val preflightBehindWatermark = preflightStatus != null && safePreflight == null
                            ss.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updateStatus = safePreflight ?: ss.updateStatus,
                                updatesStatusStale = ss.updatesStatusStale ||
                                    preflightBehindWatermark ||
                                    reconciliationFailed ||
                                    residualStatusConflict ||
                                    pendingAmbiguousAutoWriteBlockSeq != null ||
                                    SpatialServerSettingsModel.isAmbiguousWriteError(finalErr!!),
                                updateHistoryStale = ss.updateHistoryStale || effectiveHistoryInvalidated,
                                pendingCompatConfirmStatus = null,
                                pendingCompatNow = false,
                                updatesError = formatSettingsError(
                                    err = finalErr!!,
                                    languageTag = current.selectedLanguageTag,
                                    isWrite = !reconciliationFailed,
                                ),
                            )
                        }
                    }
                    current.copy(serverSettings = next)
                }
            }
            if (triggerDeferredCompatRefresh) {
                refreshUpdates(expectedHubGen = hubGen)
            } else {
                historyRefreshSeq?.let { hSeq ->
                    refreshUpdateHistoryAfterPush(hubGen, hSeq)
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && updatesSeq == seq) {
                if (job.isActive) updatesJob = job
            } else {
                job.cancel()
            }
        }
    }

    fun cancelServerUpdate(
        expectedHubGen: Long? = null,
        expectedTarget: UpdateCancelTarget? = null,
    ) {
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolvedApi: ResolvedUpdatesApi?
        val isOverride: Boolean
        val previousStatus: HubUpdateStatus?
        val priorPendingCompat: HubUpdateStatus?
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (mode !is WorkspaceMode.Live || isUnavailableMode(mode)) return
            if (current.serverSettings.updatesLoading || current.serverSettings.updatesBusy) return
            if (current.serverSettings.updatesStatusStale) return
            if (!SpatialServerSettingsModel.canCancelUpdate(current.serverSettings.updateStatus)) return
            val liveTarget = SpatialServerSettingsModel.cancelTarget(current.serverSettings.updateStatus)
            if (expectedTarget != null && expectedTarget != liveTarget) return
            previousStatus = current.serverSettings.updateStatus
            priorPendingCompat = current.serverSettings.pendingCompatConfirmStatus
            hubGen = currentGenLocked()
            isOverride = hubUpdatesOverride != null
            resolvedApi = buildUpdatesApiLocked(hubGen)
            if (resolvedApi == null) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            updatesError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            updatesSeq += 1L
            seq = updatesSeq
            resetPushBufferLocked()
            recordTokenRequirementLocked(priorPendingCompat)
            clearActivePreflightLocked()
            activeCancelExpectedTarget = liveTarget
            cancelInvalidatedByPush = false
            updatesJob?.cancel()
            updatesJob = null
            activeUpdatesOp = ActiveUpdatesOp.Cancel
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        updatesLoading = false,
                        updatesBusy = true,
                        pendingCompatConfirmStatus = null,
                        pendingCompatNow = false,
                        updatesError = null,
                    ),
                )
            }
        }
        val (api, conn, isRouteCurrent) = resolvedApi ?: return
        val job = activeScope.launch {
            var abortedBeforeCancel = false
            var abortedNeedsRecheck = false
            var abortedBaseline: HubUpdateStatus? = null
            var preflightStatus: HubUpdateStatus? = null
            val cancelPreflightCausalSnapshot = synchronized(hubStorageLock) { snapshotHttpCausalStateLocked() }
            var cancelDispatchCausalSnapshot = cancelPreflightCausalSnapshot
            val outcome: Result<HubUpdateStatus> = try {
                // Revalidate the live in-progress update before issuing api.cancel() so a replacement release
                // or attempt started on the server before a push arrives is never canceled by a stale tap.
                val precheck = runCatching {
                    runNetworkCall(isOverride) {
                        observeHttpStatusForCurrentHubGen(
                            hubGen = hubGen,
                            expectedSeq = seq,
                            status = api.status(),
                            causalSnapshot = cancelPreflightCausalSnapshot,
                            isRouteCurrent = isRouteCurrent,
                        )
                    }
                }
                val preErr = precheck.exceptionOrNull()
                handlePairingExpired(preErr, hubGen, conn, isRouteCurrent)
                currentCoroutineContext().ensureActive()
                if (precheck.isFailure) {
                    var historyRefreshSeq: Long? = null
                    var triggerPreflightCompatRefresh = false
                    synchronized(hubStorageLock) {
                        if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                        updatesJob = null
                        activeUpdatesOp = ActiveUpdatesOp.None
                        if (!isRouteCurrent()) {
                            consumeResidualPushConflictLocked(
                                committedStatus = null,
                                previousStatus = previousStatus,
                            )
                            clearActivePreflightLocked()
                            state.update { current ->
                                current.copy(
                                    serverSettings = current.serverSettings.copy(
                                        updatesLoading = false,
                                        updatesBusy = false,
                                        updatesChecking = false,
                                        updatesStatusStale = true,
                                        updateHistoryStale = true,
                                        pendingCompatConfirmStatus = null,
                                        pendingCompatNow = false,
                                        updatesError = "hub_err_transport",
                                    ),
                                )
                            }
                            return@launch
                        }
                        val hadDeferredRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
                        val (_, residualHistoryConflict) = consumeResidualPushConflictLocked(
                            committedStatus = null,
                            previousStatus = previousStatus,
                        )
                        triggerPreflightCompatRefresh = hadDeferredRedactedCompat && preErr !is HubUpdatesUnsupported
                        clearActivePreflightLocked()
                        if (preErr is HubUpdatesUnsupported) {
                            val _ = invalidateUpdateHistoryLocked()
                        } else if (residualHistoryConflict) {
                            historyRefreshSeq = invalidateUpdateHistoryLocked()
                        }
                        state.update { current ->
                            val ss = current.serverSettings
                            val next = if (preErr is HubUpdatesUnsupported) {
                                ss.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updatesChecking = false,
                                    updatesSupported = false,
                                    updateStatus = null,
                                    updatesStatusStale = false,
                                    updateHistory = emptyList(),
                                    updateHistoryStale = false,
                                    pendingCompatConfirmStatus = null,
                                    pendingCompatNow = false,
                                    updatesError = null,
                                    updatesHardBlocked = false,
                                )
                            } else {
                                ss.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updatesChecking = false,
                                    updatesStatusStale = true,
                                    updateHistoryStale = ss.updateHistoryStale || residualHistoryConflict,
                                    updatesError = formatSettingsError(preErr!!, current.selectedLanguageTag),
                                )
                            }
                            current.copy(serverSettings = next)
                        }
                    }
                    if (triggerPreflightCompatRefresh) {
                        refreshUpdates(expectedHubGen = hubGen)
                    } else {
                        historyRefreshSeq?.let { hSeq ->
                            refreshUpdateHistoryAfterPush(hubGen, hSeq)
                        }
                    }
                    return@launch
                }
                val freshStatus = precheck.getOrThrow()
                val (freshCompatible, invalidatedDuringPreflight) = synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                    if (!isRouteCurrent()) {
                        updatesJob = null
                        activeUpdatesOp = ActiveUpdatesOp.None
                        consumeResidualPushConflictLocked(
                            committedStatus = null,
                            previousStatus = previousStatus,
                        )
                        clearActivePreflightLocked()
                        state.update { current ->
                            current.copy(
                                serverSettings = current.serverSettings.copy(
                                    updatesLoading = false,
                                    updatesBusy = false,
                                    updatesChecking = false,
                                    updatesStatusStale = true,
                                    updateHistoryStale = true,
                                    pendingCompatConfirmStatus = null,
                                    pendingCompatNow = false,
                                    updatesError = "hub_err_transport",
                                ),
                            )
                        }
                        return@launch
                    }
                    val behindWatermark = isBehindObservedRevisionLocked(freshStatus) ||
                        hasNewerUnfamiliarBlockForStatusLocked(freshStatus, cancelPreflightCausalSnapshot)
                    if (!behindWatermark) {
                        preflightStatus = freshStatus
                        recordTokenRequirementLocked(
                            status = freshStatus,
                            authoritativeHttp = true,
                            causalSnapshot = cancelPreflightCausalSnapshot,
                        )
                    }
                    val buffered = deferredHubUpdatePush
                    val freshOk = !behindWatermark &&
                        !state.value.serverSettings.updatesStatusStale &&
                        isStatusCompatibleWithActiveCancelLocked(freshStatus)
                    val invalidated = behindWatermark ||
                        state.value.serverSettings.updatesStatusStale ||
                        cancelInvalidatedByPush ||
                        (buffered != null && !isStatusCompatibleWithActiveCancelLocked(buffered))
                    if (!freshOk || invalidated) {
                        clearActivePreflightLocked()
                    } else {
                        // Keep any active auto-write replay guard aligned with the authoritative preflight
                        // status so if api.cancel() fails definitively and publishes safePreflight, both the
                        // auto anchor and visible stale state stay reconciled without leaving a hidden block.
                        reconcileAutoWriteSnapshotWithHttpLocked(status = freshStatus)
                        observedHttpAutoDisagreementDuringOp = false
                    }
                    freshOk to invalidated
                }
                if (!freshCompatible || invalidatedDuringPreflight) {
                    abortedBeforeCancel = true
                    abortedNeedsRecheck = invalidatedDuringPreflight
                    abortedBaseline = freshStatus
                    Result.success(freshStatus)
                } else {
                    beforeCancelDispatchHookForTest?.invoke()
                    runCatching {
                        runNetworkCall(isOverride) {
                            synchronized(hubStorageLock) {
                                if (!isCurrentHubGen(hubGen) ||
                                    updatesSeq != seq ||
                                    !isRouteCurrent() ||
                                    isUnavailableMode(state.value.workspaceMode)
                                ) {
                                    throw CancellationException("Server update cancel superseded before dispatch")
                                }
                                val buffered = deferredHubUpdatePush
                                val invalidated = cancelInvalidatedByPush ||
                                    isMutationBaselineInvalidatedLocked(
                                        baseline = freshStatus,
                                        causalSnapshot = cancelPreflightCausalSnapshot,
                                    ) ||
                                    (buffered != null && !isStatusCompatibleWithActiveCancelLocked(buffered))
                                clearActivePreflightLocked()
                                if (invalidated) {
                                    abortedBeforeCancel = true
                                    abortedNeedsRecheck = true
                                    // Keep the authoritative HTTP preflight response as baseline; retain the
                                    // broadcast strictly in the reconciliation buffer so it can never establish an epoch.
                                    abortedBaseline = freshStatus
                                    return@runNetworkCall null
                                }
                                activeUpdatesDispatchedWrite = true
                                cancelDispatchCausalSnapshot = snapshotHttpCausalStateLocked()
                            }
                            observeHttpStatusForCurrentHubGen(
                                hubGen = hubGen,
                                expectedSeq = seq,
                                status = api.cancel(),
                                causalSnapshot = cancelDispatchCausalSnapshot,
                                isRouteCurrent = isRouteCurrent,
                            )
                        }
                    }.mapCatching { it ?: abortedBaseline!! }
                }
            } finally {
                synchronized(hubStorageLock) {
                    if (updatesSeq == seq) {
                        clearActivePreflightLocked()
                    }
                }
            }
            val err = outcome.exceptionOrNull()
            handlePairingExpired(err, hubGen, conn, isRouteCurrent)
            currentCoroutineContext().ensureActive()
            var finalOutcome = outcome
            var historyInvalidated = preflightStatus != null && shouldInvalidateHistoryOnPush(previousStatus, preflightStatus)
            var reconciliationFailed = false
            var confirmedBlockSeq = 0L
            if (outcome.isSuccess) {
                val reconciled = reconcileStatusAgainstBufferedPushes(
                    hubGen = hubGen,
                    seq = seq,
                    api = api,
                    conn = conn,
                    isOverride = isOverride,
                    previousStatus = previousStatus,
                    initialStatus = outcome.getOrThrow(),
                    forceInitialRecheck = abortedNeedsRecheck,
                    preservedTokenStatus = priorPendingCompat,
                    initialCausalSnapshot = cancelDispatchCausalSnapshot,
                    isRouteCurrent = isRouteCurrent,
                ) ?: return@launch
                finalOutcome = reconciled.statusResult
                reconciliationFailed = reconciled.statusResult.isFailure
                historyInvalidated = historyInvalidated || reconciled.historyInvalidated
                confirmedBlockSeq = reconciled.confirmedUnfamiliarBlockSeq
            }
            val finalErr = finalOutcome.exceptionOrNull()
            var historyRefreshSeq: Long? = null
            var triggerDeferredCompatRefresh = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || updatesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                val dispatchedWrite = activeUpdatesDispatchedWrite
                updatesJob = null
                activeUpdatesOp = ActiveUpdatesOp.None
                if (!isRouteCurrent()) {
                    consumeResidualPushConflictLocked(
                        committedStatus = null,
                        previousStatus = previousStatus,
                    )
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                updatesLoading = false,
                                updatesBusy = false,
                                updatesChecking = false,
                                updatesStatusStale = true,
                                updateHistoryStale = true,
                                pendingCompatConfirmStatus = null,
                                pendingCompatNow = false,
                                updatesError = if (dispatchedWrite) "settings_err_uncertain" else "hub_err_transport",
                            ),
                        )
                    }
                    return@launch
                }
                val hadDeferredRedactedCompat = deferredRedactedCompatWarningNeedsRefresh
                val cancelCommitted = when {
                    finalOutcome.isSuccess -> finalOutcome.getOrNull()
                    finalErr is HubUpdatesUnsupported -> null
                    else -> preflightStatus
                }
                val (residualStatusConflict, residualHistoryConflict) = consumeResidualPushConflictLocked(
                    committedStatus = cancelCommitted,
                    previousStatus = previousStatus,
                    authoritativeCommitSucceeded = finalOutcome.isSuccess || finalErr is HubUpdatesUnsupported,
                    confirmedUnfamiliarBlockSeq = confirmedBlockSeq,
                )
                triggerDeferredCompatRefresh = hadDeferredRedactedCompat &&
                    finalErr !is HubUpdatesUnsupported &&
                    (finalOutcome.isFailure || residualStatusConflict)
                val effectiveHistoryInvalidated = historyInvalidated || residualHistoryConflict
                if (finalErr is HubUpdatesUnsupported) {
                    val _ = invalidateUpdateHistoryLocked()
                } else if (effectiveHistoryInvalidated) {
                    historyRefreshSeq = invalidateUpdateHistoryLocked()
                }
                state.update { current ->
                    val ss = current.serverSettings
                    val next = if (finalOutcome.isSuccess) {
                        val status = finalOutcome.getOrThrow()
                        val lateCompat = if (residualStatusConflict) null else pendingCompatFromStatusLocked(status)
                        ss.copy(
                            updatesLoading = false,
                            updatesBusy = false,
                            updatesChecking = false,
                            updateStatus = status,
                            updatesStatusStale = SpatialServerSettingsModel.isFailedStatus(status) || residualStatusConflict,
                            updateHistoryStale = if (effectiveHistoryInvalidated) true else ss.updateHistoryStale,
                            pendingCompatConfirmStatus = lateCompat,
                            pendingCompatNow = false,
                            updatesError = if (residualStatusConflict) "server_update_sync_stale" else null,
                            updatesHardBlocked = status.isHardBlocked,
                        )
                    } else if (finalErr is HubUpdatesUnsupported) {
                        ss.copy(
                            updatesLoading = false,
                            updatesBusy = false,
                            updatesChecking = false,
                            updatesSupported = false,
                            updateStatus = null,
                            updatesStatusStale = false,
                            updateHistory = emptyList(),
                            updateHistoryStale = false,
                            pendingCompatConfirmStatus = null,
                            pendingCompatNow = false,
                            updatesError = null,
                            updatesHardBlocked = false,
                        )
                    } else {
                        val safePreflight = preflightStatus?.takeUnless(::isBehindObservedRevisionLocked)
                        val preflightBehindWatermark = preflightStatus != null && safePreflight == null
                        ss.copy(
                            updatesLoading = false,
                            updatesBusy = false,
                            updateStatus = safePreflight ?: ss.updateStatus,
                            updatesStatusStale = ss.updatesStatusStale ||
                                preflightBehindWatermark ||
                                reconciliationFailed ||
                                residualStatusConflict ||
                                pendingAmbiguousAutoWriteBlockSeq != null ||
                                SpatialServerSettingsModel.isAmbiguousWriteError(finalErr!!),
                            updateHistoryStale = ss.updateHistoryStale || effectiveHistoryInvalidated,
                            updatesError = formatSettingsError(
                                err = finalErr!!,
                                languageTag = current.selectedLanguageTag,
                                isWrite = !reconciliationFailed,
                            ),
                        )
                    }
                    current.copy(serverSettings = next)
                }
            }
            if (triggerDeferredCompatRefresh) {
                refreshUpdates(expectedHubGen = hubGen)
            } else {
                historyRefreshSeq?.let { hSeq ->
                    refreshUpdateHistoryAfterPush(hubGen, hSeq)
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && updatesSeq == seq) {
                if (job.isActive) updatesJob = job
            } else {
                job.cancel()
            }
        }
    }

    // ---- 2. Paired Devices ----

    fun refreshPairedDevices(
        expectedHubGen: Long? = null,
        preserveRevokeErrors: Boolean = true,
    ) {
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolved: ResolvedDeviceApi?
        val isOverride: Boolean
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val mode = state.value.workspaceMode
            if (isUnavailableMode(mode)) return
            hubGen = currentGenLocked()
            devicesSeq += 1L
            seq = devicesSeq
            devicesJob?.cancel()
            devicesJob = null
            if (mode == WorkspaceMode.Demo) {
                state.update { current ->
                    val existing = current.serverSettings
                    current.copy(
                        serverSettings = existing.copy(
                            hubGeneration = hubGen,
                            devicesLoaded = true,
                            devicesLoading = false,
                            devicesSupported = true,
                            devicesTemporarilyUnavailable = false,
                            devicesUnsupportedReason = null,
                            pairedDevices = existing.pairedDevices ?: SpatialServerSettingsModel.demoPairedDevices(),
                            localDeviceId = SpatialServerSettingsModel.DEMO_CURRENT_DEVICE_ID,
                            devicesError = null,
                            deviceRevokeErrors = if (preserveRevokeErrors) existing.deviceRevokeErrors else emptyMap(),
                        ),
                    )
                }
                return
            }
            isOverride = deviceSettingsOverride != null
            resolved = buildDeviceApiLocked(hubGen)
            if (resolved == null) {
                state.update { current ->
                    current.copy(
                        serverSettings = current.serverSettings.copy(
                            hubGeneration = hubGen,
                            devicesLoading = false,
                            devicesError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { current ->
                current.copy(
                    serverSettings = current.serverSettings.copy(
                        hubGeneration = hubGen,
                        devicesLoading = true,
                        devicesError = null,
                        deviceRevokeErrors = if (preserveRevokeErrors) current.serverSettings.deviceRevokeErrors else emptyMap(),
                    ),
                )
            }
        }
        val apiBundle = resolved ?: return
        val job = activeScope.launch {
            val outcome = runCatching { runNetworkCall(isOverride) { apiBundle.api.devices() } }
            val err = outcome.exceptionOrNull()
            handlePairingExpired(err, hubGen, apiBundle.connection, apiBundle.isRouteCurrent)
            currentCoroutineContext().ensureActive()
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || devicesSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                devicesJob = null
                if (!apiBundle.isRouteCurrent()) {
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                devicesLoading = false,
                                devicesError = current.serverSettings.devicesError ?: "hub_err_transport",
                            ),
                        )
                    }
                    return@launch
                }
                state.update { current ->
                    val ss = current.serverSettings
                    val next = when {
                        outcome.isSuccess -> {
                            val loaded = outcome.getOrThrow()
                            val knownLocalId = activeDeviceIdLocked()?.trim()?.takeIf(String::isNotEmpty)
                                ?: loaded.currentId?.trim()?.takeIf(String::isNotEmpty)
                                ?: ss.localDeviceId
                            val activeIds = loaded.devices.mapTo(HashSet()) { it.id }
                            val keepPending = ss.pendingRevokeDeviceId?.takeIf { pendingId ->
                                loaded.devices.any {
                                    it.id == pendingId &&
                                        SpatialServerSettingsModel.canRevokeDevice(loaded, it, knownLocalId)
                                }
                            }
                            val retainedRevokeErrors = ss.deviceRevokeErrors.filterKeys { it in activeIds }
                            ss.copy(
                                devicesLoaded = true,
                                devicesLoading = false,
                                devicesSupported = true,
                                devicesTemporarilyUnavailable = false,
                                devicesUnsupportedReason = null,
                                pairedDevices = loaded,
                                localDeviceId = knownLocalId,
                                pendingRevokeDeviceId = keepPending,
                                devicesError = null,
                                deviceRevokeErrors = retainedRevokeErrors,
                            )
                        }
                        err is DeviceCredentialsUnavailable -> {
                            val isTemporaryNoDb = err.text.key == CoreText.Key.DeviceCredentialsNoDatabase
                            ss.copy(
                                devicesLoaded = true,
                                devicesLoading = false,
                                devicesSupported = isTemporaryNoDb,
                                devicesTemporarilyUnavailable = isTemporaryNoDb,
                                devicesUnsupportedReason = null,
                                pairedDevices = null,
                                pendingRevokeDeviceId = null,
                                devicesError = null,
                            )
                        }
                        else -> ss.copy(
                            devicesLoaded = true,
                            devicesLoading = false,
                            devicesTemporarilyUnavailable = false,
                            devicesError = formatSettingsError(err!!, current.selectedLanguageTag),
                        )
                    }
                    current.copy(serverSettings = next)
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && devicesSeq == seq) {
                if (job.isActive) devicesJob = job
            } else {
                job.cancel()
            }
        }
    }

    fun requestRevokeDevice(
        deviceId: String,
        expectedHubGen: Long? = null,
    ) {
        val cleanId = deviceId.trim()
        if (cleanId.isEmpty()) return
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            if (isUnavailableMode(state.value.workspaceMode)) return
            val ss = state.value.serverSettings
            val paired = ss.pairedDevices ?: return
            val target = paired.devices.firstOrNull { it.id == cleanId } ?: return
            val knownLocalId = activeDeviceIdLocked()?.trim()?.takeIf(String::isNotEmpty) ?: ss.localDeviceId
            if (!SpatialServerSettingsModel.canRevokeDevice(paired, target, knownLocalId)) return
            if (cleanId in ss.revokingDeviceIds) return
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        pendingRevokeDeviceId = cleanId,
                    ),
                )
            }
        }
    }

    fun dismissRevokeDeviceConfirmation(expectedHubGen: Long? = null) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            state.update { ui ->
                ui.copy(serverSettings = ui.serverSettings.copy(pendingRevokeDeviceId = null))
            }
        }
    }

    fun confirmRevokeDevice(
        deviceId: String,
        expectedHubGen: Long? = null,
    ) {
        val cleanId = deviceId.trim()
        if (cleanId.isEmpty()) return
        val hubGen: Long
        val capturedRevokeEpoch: Long
        val activeScope: CoroutineScope
        val resolved: ResolvedDeviceApi?
        val isOverride: Boolean
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (isUnavailableMode(mode)) return
            val ss = current.serverSettings
            if (ss.pendingRevokeDeviceId != cleanId) return
            val paired = ss.pairedDevices ?: return
            val target = paired.devices.firstOrNull { it.id == cleanId } ?: return
            val knownLocalId = activeDeviceIdLocked()?.trim()?.takeIf(String::isNotEmpty) ?: ss.localDeviceId
            if (!SpatialServerSettingsModel.canRevokeDevice(paired, target, knownLocalId)) return
            if (cleanId in ss.revokingDeviceIds) return
            hubGen = currentGenLocked()
            capturedRevokeEpoch = revokeEpoch
            if (mode == WorkspaceMode.Demo) {
                val revokedTarget = target.copy(revokedAt = "2026-12-18T10:05:00Z")
                val nextPaired = paired.copy(
                    devices = paired.devices.filterNot { it.id == cleanId },
                    revoked = listOf(revokedTarget) + paired.revoked,
                    onlineIds = paired.onlineIds - cleanId,
                )
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            pairedDevices = nextPaired,
                            pendingRevokeDeviceId = null,
                            deviceRevokeErrors = ui.serverSettings.deviceRevokeErrors - cleanId,
                        ),
                    )
                }
                return
            }
            isOverride = deviceSettingsOverride != null
            resolved = buildDeviceApiLocked(hubGen)
            if (resolved == null) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            pendingRevokeDeviceId = null,
                            deviceRevokeErrors = ui.serverSettings.deviceRevokeErrors + (cleanId to "hub_err_unreachable"),
                        ),
                    )
                }
                return
            }
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        revokingDeviceIds = ui.serverSettings.revokingDeviceIds + cleanId,
                        pendingRevokeDeviceId = null,
                        deviceRevokeErrors = ui.serverSettings.deviceRevokeErrors - cleanId,
                    ),
                )
            }
        }
        val apiBundle = resolved ?: return
        val job = activeScope.launch {
            val outcome = runCatching { runNetworkCall(isOverride) { apiBundle.api.revoke(cleanId) } }
            val err = outcome.exceptionOrNull()
            handlePairingExpired(err, hubGen, apiBundle.connection, apiBundle.isRouteCurrent)
            currentCoroutineContext().ensureActive()
            var shouldRefresh = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || revokeEpoch != capturedRevokeEpoch || isUnavailableMode(state.value.workspaceMode)) return@launch
                revokingJobsByDevice.remove(cleanId)
                if (!apiBundle.isRouteCurrent()) {
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                revokingDeviceIds = current.serverSettings.revokingDeviceIds - cleanId,
                                devicesError = "settings_err_uncertain",
                                deviceRevokeErrors = current.serverSettings.deviceRevokeErrors + (cleanId to "settings_err_uncertain"),
                            ),
                        )
                    }
                    return@launch
                }
                if (outcome.isSuccess) {
                    // Atomically invalidate any older in-flight paired-devices refresh before releasing the lock
                    // so a stale snapshot can never resurrect the device we just revoked.
                    devicesSeq += 1L
                    devicesJob?.cancel()
                    devicesJob = null
                }
                state.update { current ->
                    val ss = current.serverSettings
                    val remainingRevoking = ss.revokingDeviceIds - cleanId
                    val next = if (outcome.isSuccess) {
                        shouldRefresh = true
                        val updatedPaired = ss.pairedDevices?.let { p ->
                            p.copy(
                                devices = p.devices.filterNot { it.id == cleanId },
                                onlineIds = p.onlineIds - cleanId,
                            )
                        }
                        ss.copy(
                            pairedDevices = updatedPaired,
                            revokingDeviceIds = remainingRevoking,
                            deviceRevokeErrors = ss.deviceRevokeErrors - cleanId,
                        )
                    } else {
                        val formatted = formatSettingsError(
                            err = err!!,
                            languageTag = current.selectedLanguageTag,
                            isWrite = true,
                        )
                        ss.copy(
                            revokingDeviceIds = remainingRevoking,
                            deviceRevokeErrors = ss.deviceRevokeErrors + (cleanId to formatted),
                        )
                    }
                    current.copy(serverSettings = next)
                }
            }
            if (shouldRefresh) {
                refreshPairedDevices(expectedHubGen = hubGen, preserveRevokeErrors = true)
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && revokeEpoch == capturedRevokeEpoch && !isUnavailableMode(state.value.workspaceMode)) {
                if (job.isActive) revokingJobsByDevice[cleanId] = job
            } else {
                job.cancel()
            }
        }
    }

    // ---- 3. Notifications, Low-Distraction & Quiet Hours ----

    fun updateQuietHoursDraft(
        draft: QuietHoursDraft?,
        expectedHubGen: Long? = null,
    ) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val mode = state.value.workspaceMode
            if (isUnavailableMode(mode)) return
            quietHoursDraftRevision += 1L
            if (draft == null) {
                protectedDraftRevisionAfterAmbiguousSave = null
            } else if (state.value.serverSettings.quietHoursSaveFailed ||
                failedQuietHoursDraftRevision != null ||
                protectedDraftRevisionAfterAmbiguousSave != null
            ) {
                protectedDraftRevisionAfterAmbiguousSave = quietHoursDraftRevision
            }
            state.update { current ->
                current.copy(
                    serverSettings = current.serverSettings.copy(
                        quietHoursDraft = draft,
                    ),
                )
            }
        }
    }

    fun refreshNotifications(expectedHubGen: Long? = null) {
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolved: ResolvedDeviceApi?
        val isOverride: Boolean
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (isUnavailableMode(mode)) return
            if (current.serverSettings.notificationsBusy) return
            hubGen = currentGenLocked()
            notificationsSeq += 1L
            seq = notificationsSeq
            notificationsJob?.cancel()
            notificationsJob = null
            activeNotifOp = ActiveNotifOp.None
            if (mode == WorkspaceMode.Demo) {
                state.update { current ->
                    val existing = current.serverSettings
                    val nextPrefs = existing.devicePrefs ?: SpatialServerSettingsModel.demoNotificationPrefs()
                    val resetDemoQuietDrafts = existing.quietHoursSaveFailed ||
                        existing.devicePrefs == null
                    current.copy(
                        serverSettings = existing.copy(
                            hubGeneration = hubGen,
                            notificationsLoaded = true,
                            notificationsLoading = false,
                            notificationsBusy = false,
                            notificationsRefreshVersion = if (resetDemoQuietDrafts) {
                                existing.notificationsRefreshVersion + 1L
                            } else {
                                existing.notificationsRefreshVersion
                            },
                            devicePrefsAvailable = true,
                            devicePrefs = nextPrefs,
                            devicePrefsFetchFailed = false,
                            devicePrefsFetchError = null,
                            devicePrefsError = null,
                            quietHoursSaveFailed = false,
                            quietHoursError = null,
                            quietHoursDraft = if (resetDemoQuietDrafts) null else existing.quietHoursDraft,
                            lowDistractionSupported = true,
                            lowDistractionFetchFailed = false,
                            lowDistractionFetchError = null,
                            lowDistractionError = null,
                        ),
                    )
                }
                return
            }
            isOverride = deviceSettingsOverride != null
            resolved = buildDeviceApiLocked(hubGen)
            if (resolved == null) {
                state.update { current ->
                    current.copy(
                        serverSettings = current.serverSettings.copy(
                            hubGeneration = hubGen,
                            notificationsLoading = false,
                            devicePrefsFetchFailed = true,
                            lowDistractionFetchFailed = true,
                            devicePrefsFetchError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            activeScope = activeScopeLocked() ?: defaultScope
            activeNotifOp = ActiveNotifOp.Refresh
            state.update { current ->
                val ss = current.serverSettings
                val supersededWrite = ss.notificationsBusy
                current.copy(
                    serverSettings = ss.copy(
                        hubGeneration = hubGen,
                        notificationsLoading = true,
                        notificationsBusy = false,
                        devicePrefsFetchFailed = if (supersededWrite) true else ss.devicePrefsFetchFailed,
                        lowDistractionFetchFailed = if (supersededWrite) true else ss.lowDistractionFetchFailed,
                        devicePrefsFetchError = null,
                        lowDistractionFetchError = null,
                    ),
                )
            }
        }
        val apiBundle = resolved ?: return
        val job = activeScope.launch {
            val (prefsResult, lowDistResult) = runNetworkCall(isOverride) {
                coroutineScope {
                    val prefsDeferred = async {
                        if (!apiBundle.hasDeviceId) {
                            Result.success<DeviceNotificationPreferences?>(null)
                        } else {
                            runCatching { apiBundle.api.preferences() }
                        }
                    }
                    val lowDistDeferred = async { runCatching { apiBundle.api.lowDistraction() } }
                    val pRes = runCatching { prefsDeferred.await() }.getOrElse { Result.failure(it) }
                    val lRes = runCatching { lowDistDeferred.await() }.getOrElse { Result.failure(it) }
                    pRes to lRes
                }
            }
            val prefsErr = prefsResult.exceptionOrNull()
            val lowErr = lowDistResult.exceptionOrNull()
            handlePairingExpired(prefsErr, hubGen, apiBundle.connection, apiBundle.isRouteCurrent)
            handlePairingExpired(lowErr, hubGen, apiBundle.connection, apiBundle.isRouteCurrent)
            currentCoroutineContext().ensureActive()
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || notificationsSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                notificationsJob = null
                activeNotifOp = ActiveNotifOp.None
                if (!apiBundle.isRouteCurrent()) {
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                notificationsLoading = false,
                                notificationsBusy = false,
                                devicePrefsFetchFailed = true,
                                lowDistractionFetchFailed = true,
                            ),
                        )
                    }
                    return@launch
                }
                val capturedFailedDraftRev = failedQuietHoursDraftRevision
                val capturedCurrentDraftRev = quietHoursDraftRevision
                val capturedProtectedDraftRev = protectedDraftRevisionAfterAmbiguousSave
                var clearProtectedDraft = false
                val landedAmbiguousTarget = prefsResult.getOrNull()?.quiet?.let { q ->
                    Triple(q.enabled, q.start, q.end).takeIf { it in pendingAmbiguousQuietTargets }
                }
                state.update { current ->
                    val ss = current.serverSettings
                    val prefs = prefsResult.getOrNull()
                    val lowDist = lowDistResult.getOrNull()
                    val prefsAvailable = apiBundle.hasDeviceId
                    // Preserve newer unsaved drafts edited after an earlier failed/ambiguous quiet-hours save across
                    // any number of refreshes even if that timed-out save lands late on the server (whether edited
                    // before or after an intermediate refresh).
                    val failedDraftStillActive = ss.quietHoursSaveFailed &&
                        (capturedFailedDraftRev == null || capturedFailedDraftRev == capturedCurrentDraftRev)
                    val hasProtectedNewerDraft = ss.quietHoursDraft != null && (
                        landedAmbiguousTarget != null ||
                            (capturedProtectedDraftRev != null && capturedProtectedDraftRev == capturedCurrentDraftRev) ||
                            (ss.quietHoursSaveFailed &&
                                capturedFailedDraftRev != null &&
                                capturedCurrentDraftRev != capturedFailedDraftRev)
                        )
                    val authQuiet = prefs?.quiet
                    val draftMatchesAuthoritative = ss.quietHoursDraft != null &&
                        authQuiet != null &&
                        ss.quietHoursDraft.enabled == authQuiet.enabled &&
                        ss.quietHoursDraft.start == authQuiet.start &&
                        ss.quietHoursDraft.end == authQuiet.end &&
                        ss.quietHoursDraft.validationError == null
                    val resetQuietDrafts = prefsResult.isSuccess && (
                        failedDraftStillActive ||
                            draftMatchesAuthoritative ||
                            (!hasProtectedNewerDraft && prefs?.quiet != ss.devicePrefs?.quiet)
                        )
                    if (resetQuietDrafts) {
                        clearProtectedDraft = true
                    }
                    current.copy(
                        serverSettings = ss.copy(
                            notificationsLoaded = true,
                            notificationsLoading = false,
                            notificationsBusy = false,
                            notificationsRefreshVersion = if (resetQuietDrafts) {
                                ss.notificationsRefreshVersion + 1L
                            } else {
                                ss.notificationsRefreshVersion
                            },
                            devicePrefsAvailable = prefsAvailable,
                            devicePrefs = if (prefsResult.isSuccess) prefs else ss.devicePrefs,
                            devicePrefsFetchFailed = apiBundle.hasDeviceId && prefsResult.isFailure,
                            devicePrefsFetchError = if (prefsResult.isSuccess) {
                                null
                            } else {
                                prefsErr?.let { formatSettingsError(it, current.selectedLanguageTag) }
                            },
                            devicePrefsError = if (prefsResult.isSuccess) null else ss.devicePrefsError,
                            quietHoursSaveFailed = if (prefsResult.isSuccess) false else ss.quietHoursSaveFailed,
                            quietHoursError = if (prefsResult.isSuccess) null else ss.quietHoursError,
                            quietHoursDraft = if (resetQuietDrafts) null else ss.quietHoursDraft,
                            lowDistractionSupported = if (lowDistResult.isSuccess) lowDist != null else ss.lowDistractionSupported,
                            lowDistractionEnabled = if (lowDistResult.isSuccess) (lowDist ?: false) else ss.lowDistractionEnabled,
                            lowDistractionFetchFailed = lowDistResult.isFailure,
                            lowDistractionFetchError = if (lowDistResult.isSuccess) {
                                null
                            } else {
                                lowErr?.let { formatSettingsError(it, current.selectedLanguageTag) }
                            },
                            lowDistractionError = if (lowDistResult.isSuccess) null else ss.lowDistractionError,
                        ),
                    )
                }
                if (prefsResult.isSuccess) {
                    failedQuietHoursDraftRevision = null
                    if (clearProtectedDraft) {
                        protectedDraftRevisionAfterAmbiguousSave = null
                    }
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && notificationsSeq == seq) {
                if (job.isActive) notificationsJob = job
            } else {
                job.cancel()
            }
        }
    }

    fun setLowDistraction(
        enabled: Boolean,
        expectedHubGen: Long? = null,
    ) {
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolved: ResolvedDeviceApi?
        val isOverride: Boolean
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (isUnavailableMode(mode)) return
            if (!current.serverSettings.lowDistractionSupported) return
            if (current.serverSettings.notificationsBusy || current.serverSettings.notificationsLoading) return
            hubGen = currentGenLocked()
            notificationsSeq += 1L
            seq = notificationsSeq
            notificationsJob?.cancel()
            notificationsJob = null
            if (mode == WorkspaceMode.Demo) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            lowDistractionEnabled = enabled,
                            lowDistractionError = null,
                        ),
                    )
                }
                return
            }
            isOverride = deviceSettingsOverride != null
            resolved = buildDeviceApiLocked(hubGen)
            if (resolved == null) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            lowDistractionError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            activeScope = activeScopeLocked() ?: defaultScope
            activeNotifOp = ActiveNotifOp.LowDistractionWrite
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        notificationsLoading = false,
                        notificationsBusy = true,
                        lowDistractionError = null,
                    ),
                )
            }
        }
        val apiBundle = resolved ?: return
        val job = activeScope.launch {
            val outcome = runCatching { runNetworkCall(isOverride) { apiBundle.api.saveLowDistraction(enabled) } }
            val err = outcome.exceptionOrNull()
            handlePairingExpired(err, hubGen, apiBundle.connection, apiBundle.isRouteCurrent)
            currentCoroutineContext().ensureActive()
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || notificationsSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                notificationsJob = null
                activeNotifOp = ActiveNotifOp.None
                if (!apiBundle.isRouteCurrent()) {
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                notificationsBusy = false,
                                lowDistractionFetchFailed = true,
                            ),
                        )
                    }
                    return@launch
                }
                state.update { current ->
                    val ss = current.serverSettings
                    val next = if (outcome.isSuccess) {
                        ss.copy(
                            notificationsBusy = false,
                            lowDistractionSupported = true,
                            lowDistractionEnabled = outcome.getOrThrow(),
                            lowDistractionFetchFailed = false,
                            lowDistractionFetchError = null,
                            lowDistractionError = null,
                        )
                    } else {
                        val ambiguousWrite = SpatialServerSettingsModel.isAmbiguousWriteError(err!!)
                        ss.copy(
                            notificationsBusy = false,
                            lowDistractionFetchFailed = if (ambiguousWrite) true else ss.lowDistractionFetchFailed,
                            lowDistractionError = formatSettingsError(
                                err = err,
                                languageTag = current.selectedLanguageTag,
                                isWrite = true,
                            ),
                        )
                    }
                    current.copy(serverSettings = next)
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && notificationsSeq == seq) {
                if (job.isActive) notificationsJob = job
            } else {
                job.cancel()
            }
        }
    }

    fun saveQuietHours(
        enabled: Boolean,
        start: String,
        end: String,
        expectedHubGen: Long? = null,
    ): QuietHoursValidation {
        val validation = SpatialServerSettingsModel.validateQuietHours(enabled, start, end)
        if (validation !is QuietHoursValidation.Valid) return validation
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolved: ResolvedDeviceApi?
        val isOverride: Boolean
        val targetQuiet: QuietHours
        val saveDraftRevision: Long
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return validation
            val current = state.value
            val mode = current.workspaceMode
            if (isUnavailableMode(mode)) return validation
            if (current.serverSettings.notificationsBusy || current.serverSettings.notificationsLoading) return validation
            if (mode != WorkspaceMode.Demo && current.serverSettings.devicePrefs?.quiet == null) {
                return QuietHoursValidation.Unsupported
            }
            // Per docs/android/android.md: saving quiet hours always sends this headset's current time zone.
            val tz = TimeZone.getDefault().id
            targetQuiet = QuietHours(
                enabled = enabled,
                start = validation.start,
                end = validation.end,
                tz = tz,
            )
            hubGen = currentGenLocked()
            notificationsSeq += 1L
            seq = notificationsSeq
            notificationsJob?.cancel()
            notificationsJob = null
            if (mode == WorkspaceMode.Demo) {
                failedQuietHoursDraftRevision = null
                state.update { ui ->
                    val base = ui.serverSettings.devicePrefs ?: SpatialServerSettingsModel.demoNotificationPrefs()
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            devicePrefsAvailable = true,
                            devicePrefs = base.copy(quiet = targetQuiet),
                            quietHoursSaveFailed = false,
                            quietHoursError = null,
                            quietHoursDraft = null,
                        ),
                    )
                }
                return validation
            }
            val normalizedDraft = QuietHoursDraft(
                enabled = enabled,
                start = validation.start,
                end = validation.end,
                validationError = null,
            )
            quietHoursDraftRevision += 1L
            saveDraftRevision = quietHoursDraftRevision
            isOverride = deviceSettingsOverride != null
            resolved = buildDeviceApiLocked(hubGen)
            if (resolved == null) {
                failedQuietHoursDraftRevision = saveDraftRevision
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            quietHoursSaveFailed = true,
                            quietHoursError = "hub_err_unreachable",
                            quietHoursDraft = normalizedDraft,
                        ),
                    )
                }
                return validation
            }
            if (!resolved.hasDeviceId) {
                state.update { ui ->
                    ui.copy(serverSettings = ui.serverSettings.copy(devicePrefsAvailable = false))
                }
                return validation
            }
            activeScope = activeScopeLocked() ?: defaultScope
            activeNotifOp = ActiveNotifOp.QuietHoursWrite
            inFlightQuietHoursTarget = Triple(targetQuiet.enabled, targetQuiet.start, targetQuiet.end)
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        notificationsLoading = false,
                        notificationsBusy = true,
                        quietHoursError = null,
                        quietHoursDraft = normalizedDraft,
                    ),
                )
            }
        }
        val apiBundle = resolved ?: return validation
        val job = activeScope.launch {
            val outcome = runCatching { runNetworkCall(isOverride) { apiBundle.api.saveQuietHours(targetQuiet) } }
            val err = outcome.exceptionOrNull()
            handlePairingExpired(err, hubGen, apiBundle.connection, apiBundle.isRouteCurrent)
            currentCoroutineContext().ensureActive()
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || notificationsSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                notificationsJob = null
                activeNotifOp = ActiveNotifOp.None
                inFlightQuietHoursTarget = null
                val targetTriple = Triple(targetQuiet.enabled, targetQuiet.start, targetQuiet.end)
                if (!apiBundle.isRouteCurrent()) {
                    failedQuietHoursDraftRevision = saveDraftRevision
                    pendingAmbiguousQuietTargets += targetTriple
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                notificationsBusy = false,
                                quietHoursSaveFailed = true,
                            ),
                        )
                    }
                    return@launch
                }
                if (outcome.isSuccess) {
                    failedQuietHoursDraftRevision = null
                    protectedDraftRevisionAfterAmbiguousSave = null
                } else {
                    failedQuietHoursDraftRevision = saveDraftRevision
                    protectedDraftRevisionAfterAmbiguousSave = null
                    if (SpatialServerSettingsModel.isAmbiguousWriteError(err!!)) {
                        pendingAmbiguousQuietTargets += targetTriple
                    }
                }
                state.update { current ->
                    val ss = current.serverSettings
                    val next = if (outcome.isSuccess) {
                        val savedQuiet = outcome.getOrThrow()
                        val updatedPrefs = (ss.devicePrefs ?: DeviceNotificationPreferences()).copy(quiet = savedQuiet)
                        ss.copy(
                            notificationsBusy = false,
                            devicePrefsAvailable = true,
                            devicePrefs = updatedPrefs,
                            quietHoursSaveFailed = false,
                            quietHoursError = null,
                            quietHoursDraft = null,
                        )
                    } else {
                        ss.copy(
                            notificationsBusy = false,
                            quietHoursSaveFailed = true,
                            quietHoursError = formatSettingsError(
                                err = err!!,
                                languageTag = current.selectedLanguageTag,
                                isWrite = true,
                            ),
                        )
                    }
                    current.copy(serverSettings = next)
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && notificationsSeq == seq) {
                if (job.isActive) notificationsJob = job
            } else {
                job.cancel()
            }
        }
        return validation
    }

    fun updateNotificationPrefs(
        input: Boolean? = null,
        done: DoneNotification? = null,
        expectedHubGen: Long? = null,
    ) {
        if (input == null && done == null) return
        val hubGen: Long
        val seq: Long
        val activeScope: CoroutineScope
        val resolved: ResolvedDeviceApi?
        val isOverride: Boolean
        val nextPrefs: DeviceNotificationPreferences
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val current = state.value
            val mode = current.workspaceMode
            if (isUnavailableMode(mode)) return
            if (current.serverSettings.notificationsBusy || current.serverSettings.notificationsLoading) return
            if (current.serverSettings.devicePrefsFetchFailed) return
            val base = current.serverSettings.devicePrefs ?: if (mode == WorkspaceMode.Demo) {
                SpatialServerSettingsModel.demoNotificationPrefs()
            } else {
                return
            }
            nextPrefs = base.copy(
                input = input ?: base.input,
                done = done ?: base.done,
            )
            hubGen = currentGenLocked()
            notificationsSeq += 1L
            seq = notificationsSeq
            notificationsJob?.cancel()
            notificationsJob = null
            if (mode == WorkspaceMode.Demo) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            devicePrefs = nextPrefs,
                            devicePrefsError = null,
                        ),
                    )
                }
                return
            }
            isOverride = deviceSettingsOverride != null
            resolved = buildDeviceApiLocked(hubGen)
            if (resolved == null) {
                state.update { ui ->
                    ui.copy(
                        serverSettings = ui.serverSettings.copy(
                            devicePrefsError = "hub_err_unreachable",
                        ),
                    )
                }
                return
            }
            if (!resolved.hasDeviceId) {
                state.update { ui ->
                    ui.copy(serverSettings = ui.serverSettings.copy(devicePrefsAvailable = false))
                }
                return
            }
            activeScope = activeScopeLocked() ?: defaultScope
            activeNotifOp = ActiveNotifOp.DevicePrefsWrite
            state.update { ui ->
                ui.copy(
                    serverSettings = ui.serverSettings.copy(
                        notificationsLoading = false,
                        notificationsBusy = true,
                        devicePrefsError = null,
                    ),
                )
            }
        }
        val apiBundle = resolved ?: return
        val job = activeScope.launch {
            val outcome = runCatching {
                runNetworkCall(isOverride) {
                    apiBundle.savePartialPreferences?.invoke(input, done)
                        ?: apiBundle.api.savePreferences(nextPrefs)
                }
            }
            val err = outcome.exceptionOrNull()
            handlePairingExpired(err, hubGen, apiBundle.connection, apiBundle.isRouteCurrent)
            currentCoroutineContext().ensureActive()
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || notificationsSeq != seq || isUnavailableMode(state.value.workspaceMode)) return@launch
                notificationsJob = null
                activeNotifOp = ActiveNotifOp.None
                if (!apiBundle.isRouteCurrent()) {
                    state.update { current ->
                        current.copy(
                            serverSettings = current.serverSettings.copy(
                                notificationsBusy = false,
                                devicePrefsFetchFailed = true,
                            ),
                        )
                    }
                    return@launch
                }
                val capturedFailedDraftRev = failedQuietHoursDraftRevision
                val capturedCurrentDraftRev = quietHoursDraftRevision
                val capturedProtectedDraftRev = protectedDraftRevisionAfterAmbiguousSave
                var clearProtectedDraft = false
                val landedAmbiguousTarget = outcome.getOrNull()?.quiet?.let { q ->
                    Triple(q.enabled, q.start, q.end).takeIf { it in pendingAmbiguousQuietTargets }
                }
                state.update { current ->
                    val ss = current.serverSettings
                    val next = if (outcome.isSuccess) {
                        val saved = outcome.getOrThrow()
                        val hasProtectedNewerDraft = ss.quietHoursDraft != null && (
                            landedAmbiguousTarget != null ||
                                (capturedProtectedDraftRev != null && capturedProtectedDraftRev == capturedCurrentDraftRev) ||
                                (ss.quietHoursSaveFailed &&
                                    capturedFailedDraftRev != null &&
                                    capturedCurrentDraftRev != capturedFailedDraftRev)
                            )
                        val savedQuiet = saved.quiet
                        val draftMatchesSaved = ss.quietHoursDraft != null &&
                            savedQuiet != null &&
                            ss.quietHoursDraft.enabled == savedQuiet.enabled &&
                            ss.quietHoursDraft.start == savedQuiet.start &&
                            ss.quietHoursDraft.end == savedQuiet.end &&
                            ss.quietHoursDraft.validationError == null
                        val quietChanged = saved.quiet != null && saved.quiet != ss.devicePrefs?.quiet
                        val clearQuietDraft = draftMatchesSaved || (!hasProtectedNewerDraft && quietChanged)
                        if (clearQuietDraft) {
                            clearProtectedDraft = true
                        }
                        val nextDevicePrefsFailed = if (saved.quiet != null) false else ss.devicePrefsFetchFailed
                        ss.copy(
                            notificationsBusy = false,
                            notificationsRefreshVersion = if (clearQuietDraft) {
                                ss.notificationsRefreshVersion + 1L
                            } else {
                                ss.notificationsRefreshVersion
                            },
                            devicePrefs = saved.copy(quiet = saved.quiet ?: ss.devicePrefs?.quiet),
                            devicePrefsFetchFailed = nextDevicePrefsFailed,
                            devicePrefsFetchError = if (!nextDevicePrefsFailed) null else ss.devicePrefsFetchError,
                            devicePrefsError = null,
                            quietHoursDraft = if (clearQuietDraft) null else ss.quietHoursDraft,
                        )
                    } else {
                        val ambiguousWrite = SpatialServerSettingsModel.isAmbiguousWriteError(err!!)
                        ss.copy(
                            notificationsBusy = false,
                            devicePrefsFetchFailed = if (ambiguousWrite) true else ss.devicePrefsFetchFailed,
                            devicePrefsError = formatSettingsError(
                                err = err,
                                languageTag = current.selectedLanguageTag,
                                isWrite = true,
                            ),
                        )
                    }
                    current.copy(serverSettings = next)
                }
                if (outcome.isSuccess && clearProtectedDraft) {
                    protectedDraftRevisionAfterAmbiguousSave = null
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && notificationsSeq == seq) {
                if (job.isActive) notificationsJob = job
            } else {
                job.cancel()
            }
        }
    }
}
