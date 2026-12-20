package persona.core.contracts.api

import persona.core.contracts.CoreTextException
import persona.core.contracts.CoreText.Key
import persona.core.contracts.CoreText
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.flow.map
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import persona.core.contracts.generated.HubUpgradePhase
import persona.core.contracts.generated.HubUpgradeRisk
import persona.core.contracts.generated.HubUpgradeSeverity
import persona.core.contracts.generated.HubUpgradeStatus

/** One `hub_update` push received over the socket, preserving whether private fields were redacted. */
data class HubUpdatePush(
    val status: HubUpdateStatus,
    val redacted: Boolean = false,
)

/**
 * Settings › Hub version (docs/operations/hub-update.md "In the app"): the selected hub's version and channel, checking for and installing a
 * release, what an update waits for, auto-update and the history. The same API the web's `lib/hub-update.ts` and
 * iOS's `HubUpdate.swift` use. Bound to the active pairing's selected hub.
 */
interface HubUpdates {
    /** The hub's `hub_update` pushes: the status after every change, while the page is open too. */
    val events: Flow<HubUpdateStatus> get() = emptyFlow()

    /** The hub's `hub_update` pushes with their [HubUpdatePush.redacted] marker; defaults to unredacted [events]. */
    val pushes: Flow<HubUpdatePush> get() = events.map { HubUpdatePush(it) }

    /** `GET /api/v1/hub/update`; a hub from before updates in the app is a [HubUpdatesUnsupported]. */
    suspend fun status(): HubUpdateStatus

    /** `POST /api/v1/hub/update/check`. */
    suspend fun check(): HubUpdateStatus

    /** `POST /api/v1/hub/update/check` with optional read-only [preview] (skips auto-install on the hub). */
    suspend fun check(preview: Boolean): HubUpdateStatus = check()

    /** `POST /api/v1/hub/update`: [now] skips waiting for the assistant and the agents to be idle. */
    suspend fun start(now: Boolean): HubUpdateStatus

    /**
     * `POST /api/v1/hub/update` with an optional scoped [confirmClientCompat] token returned by a prior 409 conflict
     * when the candidate would disconnect incompatible apps.
     */
    suspend fun start(now: Boolean, confirmClientCompat: String?): HubUpdateStatus = start(now)

    /** `PUT /api/v1/hub/update/settings` with only the values given. */
    suspend fun settings(auto: Boolean? = null, noticeSeen: Boolean? = null): HubUpdateStatus

    /** `PUT /api/v1/hub/update/settings` with optional [hideUpdateNotice]. */
    suspend fun settings(auto: Boolean? = null, noticeSeen: Boolean? = null, hideUpdateNotice: Boolean?): HubUpdateStatus =
        settings(auto, noticeSeen)

    /** `PUT /api/v1/hub/update/settings` with optional [source] (`release` | `beta` | `web-dev`). */
    suspend fun settings(
        auto: Boolean? = null,
        noticeSeen: Boolean? = null,
        hideUpdateNotice: Boolean? = null,
        source: String?,
    ): HubUpdateStatus = if (source != null) throw HubUpdateActionUnsupportedException() else settings(auto, noticeSeen, hideUpdateNotice)

    /** `POST /api/v1/hub/update/cancel`: requests cancellation of an interruptible update in progress. */
    suspend fun cancel(): HubUpdateStatus = throw HubUpdateActionUnsupportedException()

    /** `GET /api/v1/hub/update/history`, newest first. */
    suspend fun history(): List<HubUpdateRecord>

    /**
     * `GET /api/v1/hub/changelog` with optional [since] commit SHA and BCP-47 [lang].
     * Returns `null` when an older hub responds `404` / `405` / `501`.
     */
    suspend fun changelog(since: String? = null, lang: String? = null): HubChangelog? = null

    /**
     * `GET /api/v1/hub/changelog/settings`.
     * Returns `null` when an older hub responds `404` / `405` / `501`.
     */
    suspend fun changelogSettings(): HubChangelogPreference? = null

    /**
     * `PUT /api/v1/hub/changelog/settings` with `{"auto_popup_enabled": enabled}`.
     * Maps older-hub `404` / `405` / `501` to [HubUpdateActionUnsupportedException].
     */
    suspend fun setChangelogAutoPopup(enabled: Boolean): HubChangelogPreference =
        throw HubUpdateActionUnsupportedException()
}

/** Hello feature advertised when the hub exposes `/api/v1/hub/changelog*`. */
const val HubChangelogFeature = "hub_changelog"

/** Server-owned setting key for automatic What's New presentation after upgrades. */
const val HubChangelogAutoPopupSetting = "hub.changelog_auto_popup"

/** Server-owned setting key for manual mark-as-read toggled from What's New highlights. */
const val HubChangelogManualReadSetting = "sessions.read_settings"

/** The hub has no `/api/v1/hub/update` (404): it predates updates in the app. */
class HubUpdatesUnsupported : CoreTextException(CoreText.of(Key.HubUpdatesUnsupported))

/** The hub does not support a newer hub-update control endpoint (404 / 405 / 501). */
class HubUpdateActionUnsupportedException : UnsupportedOperationException("Hub update action unavailable")

/** HTTP 409 from `POST /api/v1/hub/update` carrying an updated [HubUpdateStatus] (client warning or hard block). */
class HubUpdateConflictException(val status: HubUpdateStatus) :
    CoreTextException(CoreText.plain(status.error?.takeIf { it.isNotBlank() } ?: "Hub update conflict"))

/** GET /api/v1/hub/update and the `hub_update` event's `update`. */
@Serializable
data class HubUpdateStatus(
    val version: String = "",
    val build: Long = 0,
    /** release | beta | docker | dev */
    val channel: String = "dev",
    @SerialName("can_update") val canUpdate: Boolean = false,
    @SerialName("can_cancel") val canCancel: Boolean = false,
    val cancelling: Boolean = false,
    @SerialName("supports_preview") val supportsPreview: Boolean = false,
    @SerialName("why_not") val whyNot: String? = null,
    val latest: HubRelease? = null,
    /** idle | checking | available | resolving | building | applying_backup | backing_up | downloading | waiting_idle | installing | restarting | confirming | updated | rolled_back | failed */
    val state: String = "idle",
    val progress: String? = null,
    val busy: List<HubUpdateBusy> = emptyList(),
    val error: String? = null,
    val auto: Boolean = false,
    @SerialName("auto_notice") val autoNotice: Boolean = false,
    @SerialName("hide_update_notice") val hideUpdateNotice: Boolean? = null,
    @SerialName("last_check") val lastCheck: String? = null,
    val confirmed: Boolean = true,
    /** A Docker hub's image. */
    val image: HubImage? = null,
    /** release | beta | web-dev */
    val source: String? = null,
    /** Development update & backup configuration when the hub supports web-dev backups. */
    val development: HubUpdateDevelopment? = null,
    /** Latest backup snapshot summary created by the hub. */
    val backup: HubUpdateBackupSummary? = null,
    /** Controlled upgrade preflight risk, affected client list (authorized HTTP only), checks, and install attempt. */
    val upgrade: HubUpgradeStatus? = null,
    /** Scoped in-memory confirmation token for `client_compat_warning`; absent in broadcasts and hard blocks. */
    @SerialName("confirm_client_compat") val confirmClientCompat: String? = null,
) {
    /** Doing something the page shows progress for (no buttons meanwhile). */
    val working: Boolean get() = state in WorkingStates

    /** A hard block, recovery lock, blocking preflight check, or unrecognized future risk value forbids installation and can never be confirmed away. */
    val isHardBlocked: Boolean
        get() {
            if (upgrade?.attempt?.phase == HubUpgradePhase.RecoveryBlocked) return true
            return when (val risk = upgrade?.risk) {
                HubUpgradeRisk.HardBlock -> true
                is HubUpgradeRisk.Unknown -> if (risk.raw.isNotBlank()) true else hasBlockingUpgradeCheck
                HubUpgradeRisk.ClientCompatWarning -> false
                null -> hasBlockingUpgradeCheck
            }
        }

    private val hasBlockingUpgradeCheck: Boolean
        get() = upgrade?.checks.orEmpty().any { it.severity == HubUpgradeSeverity.Blocking }

    /** Candidate would disconnect incompatible apps: pauses auto-update and requires explicit manual confirmation. */
    val isClientCompatWarning: Boolean
        get() = !isHardBlocked && upgrade?.risk == HubUpgradeRisk.ClientCompatWarning

    /** Number of clients reported as incompatible for this candidate (newly incompatible count, falling back to the affected list size). */
    val clientCompatAffectedCount: Int
        get() {
            val newly = upgrade?.newlyIncompatibleCount ?: 0
            if (newly > 0) return newly
            return upgrade?.affectedClients?.size ?: 0
        }

    /** Auto-update is enabled but paused because this candidate would disconnect incompatible apps. */
    val isAutoPausedForClientCompat: Boolean
        get() = auto && isClientCompatWarning && latest?.newer == true && !working

    /** The channel of the currently running hub binary (`web-dev-*` builds report channel `release` on the wire). */
    val runningChannel: String
        get() = if (version.startsWith("web-dev-")) "web-dev" else channel

    /** The active update source (`release` | `beta` | `web-dev`), defaulting to `release` when omitted by older hubs. */
    val effectiveSource: String
        get() = source?.takeIf { it.isNotBlank() } ?: "release"

    /** Whether [event] carries an older upgrade revision within the same non-empty upgrade epoch. */
    fun isNewerEpochRevisionThan(event: HubUpdateStatus): Boolean {
        val prevUpgrade = upgrade ?: return false
        val nextUpgrade = event.upgrade ?: return false
        return prevUpgrade.epoch.raw.isNotEmpty() &&
            prevUpgrade.epoch == nextUpgrade.epoch &&
            nextUpgrade.revision > 0 &&
            nextUpgrade.revision < prevUpgrade.revision
    }

    /**
     * Applies a redacted `hub_update` broadcast while keeping matching authorized HTTP details
     * (`latest.notes`, `upgrade.affectedClients`, `confirmClientCompat`, `hideUpdateNotice`, and
     * development backup paths) and dropping older upgrade revisions within the same epoch
     * (aligns with iOS `HubUpdateStatus.mergingRedactedEvent` and Web `mergeRedactedHubUpdate`).
     */
    fun mergingRedactedEvent(event: HubUpdateStatus): HubUpdateStatus {
        if (isNewerEpochRevisionThan(event)) {
            return this
        }
        if (build != event.build || version != event.version || channel != event.channel) {
            return event
        }
        val sameSource = effectiveSource == event.effectiveSource
        val prevLatest = latest
        val nextLatest = event.latest
        val sameCandidate = sameSource &&
            prevLatest != null &&
            nextLatest != null &&
            prevLatest.version == nextLatest.version &&
            prevLatest.build == nextLatest.build &&
            upgrade?.candidateId == event.upgrade?.candidateId
        val mergedLatest = if (sameCandidate && nextLatest.notes == null) {
            nextLatest.copy(notes = prevLatest.notes)
        } else {
            nextLatest
        }
        val prevUpgrade = upgrade
        val nextUpgrade = event.upgrade
        val sameCompatUpgrade = sameCandidate &&
            prevUpgrade != null &&
            nextUpgrade != null &&
            prevUpgrade.epoch == nextUpgrade.epoch &&
            prevUpgrade.risk == nextUpgrade.risk &&
            prevUpgrade.newlyIncompatibleCount == nextUpgrade.newlyIncompatibleCount &&
            prevUpgrade.previouslyIncompatibleCount == nextUpgrade.previouslyIncompatibleCount
        val mergedUpgrade = if (
            sameCompatUpgrade &&
            nextUpgrade.affectedClients.isNullOrEmpty() &&
            !prevUpgrade.affectedClients.isNullOrEmpty()
        ) {
            nextUpgrade.copy(affectedClients = prevUpgrade.affectedClients)
        } else {
            nextUpgrade
        }
        val mergedConfirm = event.confirmClientCompat ?: if (
            sameCompatUpgrade &&
            nextUpgrade.risk == HubUpgradeRisk.ClientCompatWarning
        ) {
            confirmClientCompat
        } else {
            null
        }
        val prevDev = development
        val nextDev = event.development
        val mergedDev = if (prevDev != null && nextDev != null) {
            nextDev.copy(
                backupDirectory = nextDev.backupDirectory
                    ?: if (nextDev.backupDirectoryIsDefault == prevDev.backupDirectoryIsDefault) prevDev.backupDirectory else null,
                backupDefaultDirectory = nextDev.backupDefaultDirectory ?: prevDev.backupDefaultDirectory,
            )
        } else {
            nextDev
        }
        return event.copy(
            hideUpdateNotice = event.hideUpdateNotice ?: hideUpdateNotice,
            latest = mergedLatest,
            upgrade = mergedUpgrade,
            confirmClientCompat = mergedConfirm,
            development = mergedDev,
        )
    }

    companion object {
        /** Whether [state] represents an in-progress update phase. */
        fun isWorkingState(state: String): Boolean = state in WorkingStates
    }
}

private val WorkingStates = setOf(
    "resolving",
    "building",
    "applying_backup",
    "backing_up",
    "downloading",
    "waiting_idle",
    "installing",
    "restarting",
    "confirming",
)

/** Development update and pre-upgrade backup settings reported on `GET /api/v1/hub/update`. */
@Serializable
data class HubUpdateDevelopment(
    val configured: Boolean = false,
    val why: String? = null,
    val branch: String = "",
    @SerialName("current_commit") val currentCommit: String? = null,
    @SerialName("current_updated_at") val currentUpdatedAt: String? = null,
    @SerialName("backup_directory") val backupDirectory: String? = null,
    @SerialName("backup_default_directory") val backupDefaultDirectory: String? = null,
    @SerialName("backup_directory_is_default") val backupDirectoryIsDefault: Boolean? = null,
    @SerialName("backup_retain") val backupRetain: Int? = null,
    @SerialName("builtin_quiesce") val builtinQuiesce: Boolean = false,
)

/** Summary of the most recent backup snapshot recorded on [HubUpdateStatus]. */
@Serializable
data class HubUpdateBackupSummary(
    val id: String = "",
    val retained: Int = 0,
    val pruned: List<String>? = null,
)

/** The newest release (or a Docker hub's newest image tag). */
@Serializable
data class HubRelease(
    val version: String = "",
    val build: Long = 0,
    val released: String? = null,
    val notes: String? = null,
    val newer: Boolean = false,
    /** Went back before: not installed automatically. */
    val bad: Boolean = false,
    /** Why auto-update does not install this newer one by itself, for people. */
    val held: String? = null,
)

/** Something the restart would interrupt. */
@Serializable
data class HubUpdateBusy(
    @SerialName("machine_id") val machineId: String = "",
    val machine: String = "",
    @SerialName("session_id") val sessionId: String? = null,
    val title: String = "",
)

/** The image a Docker hub runs: a pinned tag has to be changed in .env to get a newer one. */
@Serializable
data class HubImage(val name: String = "", val tag: String = "", val pinned: Boolean = false)

/** One update in the hub's history. */
@Serializable
data class HubUpdateRecord(
    @SerialName("from_version") val fromVersion: String = "",
    @SerialName("to_version") val toVersion: String = "",
    @SerialName("to_build") val toBuild: Long = 0,
    val started: String? = null,
    val ended: String? = null,
    /** updated | rolled_back | failed | held */
    val result: String = "",
    val reason: String? = null,
    val auto: Boolean = false,
)

/** `GET /api/v1/hub/changelog` response (`server/internal/changelogwire/changelog.go`). */
@Serializable
data class HubChangelog(
    @SerialName("head_sha") val headSha: String = "",
    @SerialName("since_sha") val sinceSha: String = "",
    val locale: String = "",
    @SerialName("has_user_facing_changes") val hasUserFacingChanges: Boolean = false,
    /** `cached` | `fallback` | `empty` */
    @SerialName("summary_status") val summaryStatus: String = "empty",
    @SerialName("summary_pending") val summaryPending: Boolean = false,
    val truncated: Boolean = false,
    val highlights: List<HubChangelogHighlight> = emptyList(),
    val changes: List<HubChangelogChange> = emptyList(),
    @SerialName("auto_popup_enabled") val autoPopupEnabled: Boolean = false,
) {
    /** Highlights are shown only once the server marks the summary `cached` (matches Web `WhatsNewDialog`). */
    val cachedHighlights: List<HubChangelogHighlight>
        get() = if (summaryStatus == "cached") highlights else emptyList()
}

/** One summarized highlight card inside [HubChangelog]. */
@Serializable
data class HubChangelogHighlight(
    val title: String = "",
    val description: String = "",
    @SerialName("pr_number") val prNumber: Int? = null,
    @SerialName("pr_url") val prUrl: String? = null,
    @SerialName("try_it") val tryIt: HubChangelogTryIt? = null,
)

/** One raw categorized change row inside [HubChangelog]. */
@Serializable
data class HubChangelogChange(
    /** `feature` | `fix` | `performance` | `improvement` | `""` */
    val kind: String = "",
    val title: String = "",
    @SerialName("pr_number") val prNumber: Int? = null,
    @SerialName("pr_url") val prUrl: String? = null,
)

/** An optional safe Try-it action attached to a [HubChangelogHighlight]. */
@Serializable
data class HubChangelogTryIt(
    /** `toggle` | `open_settings` */
    val action: String = "",
    @SerialName("setting_key") val settingKey: String = "",
    @SerialName("settings_path") val settingsPath: String = "",
    val enabled: Boolean? = null,
)

/** `GET` / `PUT /api/v1/hub/changelog/settings` payload. */
@Serializable
data class HubChangelogPreference(
    @SerialName("auto_popup_enabled") val autoPopupEnabled: Boolean = true,
)
