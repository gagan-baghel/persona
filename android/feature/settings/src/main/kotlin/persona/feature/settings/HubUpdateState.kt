package persona.feature.settings

import android.content.res.Resources
import androidx.annotation.StringRes
import androidx.compose.runtime.Composable
import androidx.compose.ui.platform.LocalResources
import persona.core.contracts.api.HubUpdateActionUnsupportedException
import persona.core.contracts.api.HubUpdateConflictException
import persona.core.contracts.api.HubUpdateRecord
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.HubUpdates
import persona.core.contracts.api.HubUpdatesUnsupported
import persona.core.contracts.generated.HubUpgradeClient
import persona.core.contracts.parseTime
import persona.core.designsystem.JLoadable
import persona.core.designsystem.failureReasonText
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import java.time.Instant

internal data class HubUpdateCompatConfirm(
    val now: Boolean,
    val token: String,
    val status: HubUpdateStatus,
)

internal data class PartitionedAffectedClients(
    val primary: List<HubUpgradeClient>,
    val longOffline: List<HubUpgradeClient>,
)

internal data class HubUpdateState(
    val status: HubUpdateStatus? = null,
    val history: List<HubUpdateRecord> = emptyList(),
    /** The hub predates updates in the app (no /api/v1/hub/update). */
    val unsupported: Boolean = false,
    val checking: Boolean = false,
    /** A start or settings call is on its way: its buttons wait. */
    val sending: Boolean = false,
    /** A channel/source switch is on its way. */
    val savingSource: Boolean = false,
    /** A cancel request is on its way. */
    val cancelling: Boolean = false,
    /** The status is being read (the first load, a retry, or the connection coming back). */
    val loading: Boolean = false,
    /** Reading the status failed: the page's whole error when it has no status, a line over the stale one when it has. */
    val error: SettingsUiText? = null,
    /** The last action that failed, for a notice over the groups. */
    val actionError: SettingsUiText? = null,
    /** Pending client-compatibility confirmation from a 409 conflict on `POST /api/v1/hub/update`. */
    val compatConfirm: HubUpdateCompatConfirm? = null,
    /** Load state for `GET /api/v1/hub/changelog/settings` (hidden when `Unavailable`). */
    val changelogPreferenceStatus: HubChangelogPreferenceStatus = HubChangelogPreferenceStatus.Loading,
    /** Server-owned `auto_popup_enabled` preference when loaded. */
    val changelogAutoPopupEnabled: Boolean? = null,
    /** A `PUT /api/v1/hub/changelog/settings` request is in flight. */
    val savingChangelogAutoPopup: Boolean = false,
)

internal data class HubUpdatePushEffect(
    val reloadHistory: Boolean = false,
    val refreshAuthorized: Boolean = false,
    val revision: Int = 0,
)

/**
 * Settings › Hub version (iOS `HubUpdateModel`, the web's `HubSettings`): reads the status and the history, applies every newer
 * status (an answer here or a `hub_update` push), and reads the history again when an update ends.
 */
internal class HubUpdateModel(private val api: HubUpdates) {
    private val mutable = MutableStateFlow(HubUpdateState())
    val state = mutable.asStateFlow()
    private var statusRevision = 0
    private var checkSeq = 0
    private var changelogPrefRevision = 0
    private var changelogPrefAccepted = 0

    suspend fun load() {
        mutable.update { it.copy(loading = true) }
        try {
            read()
        } finally {
            mutable.update { it.copy(loading = false) }
        }
    }

    private suspend fun read() {
        try {
            val beforeRevision = statusRevision
            val read = api.status()
            // A push that came while asking is newer than the answer: keep it.
            if (statusRevision == beforeRevision) apply(read)
            val history = try { api.history() } catch (cancelled: CancellationException) { throw cancelled } catch (_: Exception) { state.value.history }
            mutable.update { it.copy(history = history, error = null, unsupported = false) }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: HubUpdatesUnsupported) {
            mutable.update { it.copy(unsupported = true) }
        } catch (error: Exception) {
            mutable.update { it.copy(error = SettingsUiText.Res(R.string.settings_hub_update_read_failed, listOf(failureReasonText(error)))) }
        }
    }

    /** A newer status; true when it ends an update (the history has a new line). */
    fun apply(status: HubUpdateStatus): Boolean = applyPush(status, redacted = false).reloadHistory

    /**
     * Applies a full or redacted `hub_update` status immediately so release notes, affected devices, and
     * confirmation state do not flicker away on redacted WS broadcasts. Returns whether history or an
     * authorized HTTP `status()` refresh should follow.
     */
    internal fun applyPush(status: HubUpdateStatus, redacted: Boolean = false): HubUpdatePushEffect {
        val previous = state.value.status
        if (redacted && previous != null && previous.isNewerEpochRevisionThan(status)) {
            return HubUpdatePushEffect(revision = statusRevision)
        }
        val next = if (redacted && previous != null) previous.mergingRedactedEvent(status) else status
        val finished = HubUpdateText.finished(previous?.state, next.state)
        val revision = ++statusRevision
        mutable.update { current ->
            val keepConfirm = current.compatConfirm?.takeIf { !next.isHardBlocked && !next.working && next.isClientCompatWarning }
            current.copy(
                status = next,
                unsupported = false,
                error = null,
                compatConfirm = keepConfirm,
            )
        }
        return HubUpdatePushEffect(
            reloadHistory = finished,
            refreshAuthorized = redacted,
            revision = revision,
        )
    }

    /** [applyPush], then reloads history on completion and refreshes authorized HTTP details on redacted pushes. */
    suspend fun receive(status: HubUpdateStatus, redacted: Boolean = false) {
        val effect = applyPush(status, redacted = redacted)
        if (effect.reloadHistory) reloadHistory()
        if (effect.refreshAuthorized) refreshAuthorized(effect.revision)
    }

    internal suspend fun reloadHistory() {
        try { mutable.update { it.copy(history = api.history()) } }
        catch (cancelled: CancellationException) { throw cancelled } catch (_: Exception) { }
    }

    internal suspend fun refreshAuthorized(expectedRevision: Int) {
        try {
            val refreshed = api.status()
            if (statusRevision == expectedRevision && apply(refreshed)) {
                reloadHistory()
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Keep the already-merged redacted status if the authorized refresh fails.
        }
    }

    suspend fun check() {
        val current = state.value
        val currentStatus = current.status
        if (current.checking || current.savingSource || currentStatus?.working == true) return
        if (currentStatus != null && !HubUpdateText.canCheck(currentStatus)) return
        runCheck(preview = false, expectedSource = currentStatus?.effectiveSource)
    }

    private suspend fun runCheck(preview: Boolean, expectedSource: String?) {
        val seq = ++checkSeq
        mutable.update { it.copy(checking = true, actionError = null) }
        try {
            val next = if (preview) api.check(preview = true) else api.check()
            if (checkSeq != seq) return
            if (expectedSource != null && (state.value.status?.effectiveSource != expectedSource || next.effectiveSource != expectedSource)) return
            if (state.value.status?.working == true && !next.working) return
            receive(next)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (checkSeq == seq && (expectedSource == null || state.value.status?.effectiveSource == expectedSource)) {
                mutable.update { it.copy(actionError = SettingsUiText.Res(R.string.settings_hub_update_check_failed, listOf(failureReasonText(error)))) }
            }
        } finally {
            if (checkSeq == seq) mutable.update { it.copy(checking = false) }
        }
    }

    /** Starts the update; [now] is the confirmation's "Update now" (it does not wait for idle). */
    suspend fun update(now: Boolean, confirmClientCompat: String? = null) {
        if (state.value.sending || state.value.savingSource || state.value.status?.isHardBlocked == true) return
        checkSeq++
        mutable.update { it.copy(checking = false, sending = true, actionError = null) }
        try {
            val updated = if (confirmClientCompat.isNullOrBlank()) api.start(now) else api.start(now, confirmClientCompat)
            mutable.update { it.copy(compatConfirm = null) }
            receive(updated)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (conflict: HubUpdateConflictException) {
            val status = conflict.status
            apply(status)
            val token = status.confirmClientCompat?.takeIf { it.isNotBlank() }
            if (!status.isHardBlocked && status.isClientCompatWarning && token != null) {
                mutable.update {
                    it.copy(
                        compatConfirm = HubUpdateCompatConfirm(now = now, token = token, status = status),
                        actionError = null,
                    )
                }
            } else {
                mutable.update {
                    it.copy(
                        compatConfirm = null,
                        actionError = if (status.isHardBlocked) null
                            else SettingsUiText.Res(R.string.settings_hub_update_start_failed, listOf(failureReasonText(conflict))),
                    )
                }
            }
        } catch (error: Exception) {
            mutable.update {
                it.copy(actionError = SettingsUiText.Res(R.string.settings_hub_update_start_failed, listOf(failureReasonText(error))))
            }
        } finally {
            mutable.update { it.copy(sending = false) }
        }
    }

    fun dismissCompatConfirm() {
        mutable.update { it.copy(compatConfirm = null) }
    }

    suspend fun confirmCompatUpdate() {
        val pending = state.value.compatConfirm ?: return
        update(now = pending.now, confirmClientCompat = pending.token)
    }

    suspend fun setAuto(on: Boolean) = send(R.string.settings_hub_update_save_failed) { api.settings(auto = on) }

    suspend fun setHideUpdateNotice(hide: Boolean) =
        send(R.string.settings_hub_update_save_failed) { api.settings(hideUpdateNotice = hide) }

    /** Loads `GET /api/v1/hub/changelog/settings`; older hubs (404/405/501) resolve to [HubChangelogPreferenceStatus.Unavailable]. */
    suspend fun loadChangelogPreference() {
        if (state.value.savingChangelogAutoPopup) return
        val read = ++changelogPrefRevision
        mutable.update {
            if (it.changelogAutoPopupEnabled == null) {
                it.copy(changelogPreferenceStatus = HubChangelogPreferenceStatus.Loading)
            } else {
                it
            }
        }
        try {
            val pref = api.changelogSettings()
            if (read < changelogPrefAccepted) return
            changelogPrefAccepted = read
            if (pref == null) {
                mutable.update {
                    it.copy(
                        changelogPreferenceStatus = HubChangelogPreferenceStatus.Unavailable,
                        changelogAutoPopupEnabled = null,
                    )
                }
            } else {
                mutable.update {
                    it.copy(
                        changelogPreferenceStatus = HubChangelogPreferenceStatus.Ready,
                        changelogAutoPopupEnabled = pref.autoPopupEnabled,
                    )
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            if (read < changelogPrefAccepted) return
            mutable.update {
                it.copy(
                    changelogPreferenceStatus = if (it.changelogAutoPopupEnabled != null) {
                        HubChangelogPreferenceStatus.Ready
                    } else {
                        HubChangelogPreferenceStatus.Failed
                    },
                )
            }
        }
    }

    /** Updates `PUT /api/v1/hub/changelog/settings` with optimistic toggle and rollback on failure. */
    suspend fun setChangelogAutoPopup(enabled: Boolean) {
        if (state.value.savingChangelogAutoPopup) return
        val before = state.value.changelogAutoPopupEnabled
        changelogPrefAccepted = ++changelogPrefRevision
        mutable.update {
            it.copy(
                changelogAutoPopupEnabled = enabled,
                savingChangelogAutoPopup = true,
                actionError = null,
            )
        }
        try {
            val saved = api.setChangelogAutoPopup(enabled)
            mutable.update {
                it.copy(
                    changelogPreferenceStatus = HubChangelogPreferenceStatus.Ready,
                    changelogAutoPopupEnabled = saved.autoPopupEnabled,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: HubUpdateActionUnsupportedException) {
            mutable.update {
                it.copy(
                    changelogPreferenceStatus = HubChangelogPreferenceStatus.Unavailable,
                    changelogAutoPopupEnabled = null,
                )
            }
        } catch (_: Exception) {
            mutable.update {
                it.copy(
                    changelogAutoPopupEnabled = before,
                    actionError = SettingsUiText.Res(R.string.settings_whats_new_save_failed),
                )
            }
        } finally {
            mutable.update { it.copy(savingChangelogAutoPopup = false) }
        }
    }

    /** Synchronizes the auto-popup switch when [WhatsNewSheet] reads or toggles it directly. */
    fun syncChangelogAutoPopup(enabled: Boolean) {
        if (state.value.savingChangelogAutoPopup) return
        changelogPrefAccepted = ++changelogPrefRevision
        mutable.update {
            it.copy(
                changelogPreferenceStatus = HubChangelogPreferenceStatus.Ready,
                changelogAutoPopupEnabled = enabled,
            )
        }
    }

    /** "Auto-update is on" seen: not shown again. */
    suspend fun noticeSeen() = send(R.string.settings_hub_update_save_failed) { api.settings(noticeSeen = true) }

    /** Switches the hub's update source (`release` | `beta` | `web-dev`) and runs a read-only check when applicable. */
    suspend fun setSource(nextSource: String) {
        val current = state.value
        val currentStatus = current.status ?: return
        if (current.savingSource || current.sending || currentStatus.working || currentStatus.isHardBlocked) return
        if (!HubUpdateText.canSwitchSource(currentStatus)) return
        if (nextSource !in ValidUpdateSources) return
        if (nextSource == "web-dev" && currentStatus.development?.configured != true) return
        if (currentStatus.effectiveSource == nextSource) return

        val seq = ++checkSeq
        mutable.update { it.copy(checking = false, savingSource = true, actionError = null) }
        val updated = try {
            val saved = api.settings(source = nextSource)
            if (checkSeq != seq) return
            receive(saved)
            saved
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: HubUpdateActionUnsupportedException) {
            if (checkSeq == seq) {
                mutable.update { it.copy(actionError = SettingsUiText.Res(R.string.settings_hub_update_source_unsupported)) }
            }
            return
        } catch (error: Exception) {
            if (checkSeq == seq) {
                mutable.update { it.copy(actionError = SettingsUiText.Res(R.string.settings_hub_update_save_failed, listOf(failureReasonText(error)))) }
            }
            return
        } finally {
            if (checkSeq == seq) mutable.update { it.copy(savingSource = false) }
        }
        if (HubUpdateText.shouldAutoCheckAfterSourceSwitch(updated)) {
            runCheck(preview = true, expectedSource = updated.effectiveSource)
        }
    }

    /** Requests cancellation of a cancellable update in progress (`POST /api/v1/hub/update/cancel`). */
    suspend fun cancel() {
        val current = state.value
        val currentStatus = current.status ?: return
        if (current.cancelling || !currentStatus.canCancel || currentStatus.cancelling) return
        val before = currentStatus
        mutable.update { it.copy(cancelling = true, actionError = null) }
        try {
            val next = api.cancel()
            if (state.value.status === before) receive(next)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: HubUpdateActionUnsupportedException) {
            mutable.update { it.copy(actionError = SettingsUiText.Res(R.string.settings_hub_update_cancel_unsupported)) }
        } catch (error: Exception) {
            mutable.update { it.copy(actionError = SettingsUiText.Res(R.string.settings_hub_update_cancel_failed, listOf(failureReasonText(error)))) }
            refreshStatusAfterError()
        } finally {
            mutable.update { it.copy(cancelling = false) }
        }
    }

    private suspend fun refreshStatusAfterError() {
        val before = state.value.status
        try {
            val refreshed = api.status()
            if (state.value.status === before) receive(refreshed)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Keep the actionError and current status if the reconciliation read fails.
        }
    }

    /** [failed] is a string resource taking the reason. */
    private suspend fun send(@StringRes failed: Int, call: suspend () -> HubUpdateStatus) {
        if (state.value.sending || state.value.savingSource) return
        mutable.update { it.copy(sending = true, actionError = null) }
        try { receive(call()) } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) { mutable.update { it.copy(actionError = SettingsUiText.Res(failed, listOf(failureReasonText(error)))) } }
        finally { mutable.update { it.copy(sending = false) } }
    }

    private companion object {
        val ValidUpdateSources = setOf("release", "beta", "web-dev")
    }
}

/**
 * The page's [JLoadable]: the status with the checking flag and a failed read over it, the failure when there is no status,
 * or loading. A read in progress hides the failure it is retrying (a retry shows the spinner, not the old error);
 * [error] is that failure's words in the page's language.
 */
internal fun HubUpdateState.loadable(error: String?): JLoadable<HubUpdateStatus> = when {
    status != null -> JLoadable.Loaded(status, refreshing = checking, failure = error.takeUnless { loading })
    error != null && !loading -> JLoadable.Failed(error)
    else -> JLoadable.Loading
}

/** What the "Update" group shows (the web's `updateView`). */
internal sealed interface HubUpdateView {
    data object Docker : HubUpdateView
    data class HardBlocked(val reason: String) : HubUpdateView
    data class Cannot(val why: String) : HubUpdateView
    data class Newer(val working: Boolean) : HubUpdateView
    data object Working : HubUpdateView
    data object Current : HubUpdateView
}

/** A line to read and, under it, what to copy (a Docker hub's steps). */
internal data class CopyStep(val text: String, val copy: String)

/**
 * The page's words, the same as iOS `HubUpdateStatus` / `HubSettingsPage` and the web's `lib/hub-update.ts`, in the
 * language of [Resources] (the page passes its own).
 */
internal object HubUpdateText {
    const val DockerCommand = "docker compose pull && docker compose up -d"

    fun finished(previous: String?, next: String): Boolean =
        previous != next && (next in setOf("updated", "rolled_back", "failed") ||
            (next == "idle" && previous != null && HubUpdateStatus.isWorkingState(previous)))

    fun canSwitchSource(s: HubUpdateStatus): Boolean = s.development != null && s.channel != "docker"

    fun canCheck(s: HubUpdateStatus): Boolean =
        s.canUpdate || s.channel == "docker" ||
            (s.latest?.newer == true && s.upgrade?.attempt == null && s.isHardBlocked)

    fun shouldAutoCheckAfterSourceSwitch(s: HubUpdateStatus): Boolean {
        if (!s.canUpdate || s.latest != null || s.state == "checking" || s.working) return false
        if (s.effectiveSource == "web-dev" && !s.supportsPreview) return false
        return true
    }

    fun channel(channel: String, resources: Resources): String = when (channel) {
        "release" -> resources.getString(R.string.settings_hub_update_channel_release)
        "beta" -> resources.getString(R.string.settings_hub_update_channel_beta)
        "web-dev" -> resources.getString(R.string.settings_hub_update_channel_web_dev)
        "docker" -> "Docker"
        else -> resources.getString(R.string.settings_hub_update_channel_dev)
    }

    fun progressState(s: HubUpdateStatus, resources: Resources): String = when {
        s.cancelling && s.state == "backing_up" -> resources.getString(R.string.settings_hub_update_stop_after_backup)
        s.cancelling -> resources.getString(R.string.settings_hub_update_cancelling)
        else -> state(s, resources)
    }

    fun state(s: HubUpdateStatus, resources: Resources): String = when (s.state) {
        "resolving", "checking" -> resources.getString(R.string.settings_hub_update_state_checking)
        "building" -> resources.getString(R.string.settings_hub_ops_state_building)
        "backing_up" -> resources.getString(R.string.settings_hub_ops_state_backing_up)
        "applying_backup" -> resources.getString(R.string.settings_hub_ops_state_applying_backup)
        "downloading" -> resources.getString(R.string.settings_hub_update_state_downloading)
        "waiting_idle" -> if (s.busy.isEmpty()) resources.getString(R.string.settings_hub_update_state_waiting_idle)
            else resources.getQuantityString(R.plurals.settings_hub_update_state_waiting_busy, s.busy.size, s.busy.size)
        "installing", "restarting" -> resources.getString(R.string.settings_hub_update_state_restarting)
        "confirming" -> resources.getString(R.string.settings_hub_update_state_confirming)
        "updated" -> resources.getString(R.string.settings_hub_update_state_updated)
        "rolled_back" -> resources.getString(R.string.settings_hub_update_state_rolled_back)
        "failed" -> resources.getString(R.string.settings_hub_update_state_failed)
        "available" -> resources.getString(R.string.settings_hub_update_state_available)
        else -> resources.getString(R.string.settings_hub_update_state_current)
    }

    /** The settings row's value (iOS `hubSummary`). */
    fun summary(s: HubUpdateStatus?, resources: Resources): String? = when {
        s == null -> null
        s.working -> state(s, resources)
        s.latest?.newer == true -> resources.getString(
            if (s.channel == "docker") R.string.settings_hub_update_new_image else R.string.settings_hub_update_state_available)
        else -> s.version.ifBlank { null }
    }

    @Composable
    fun summary(s: HubUpdateStatus?): String? = summary(s, LocalResources.current)

    fun view(s: HubUpdateStatus, resources: Resources): HubUpdateView = when {
        s.channel == "docker" -> HubUpdateView.Docker
        s.isHardBlocked -> HubUpdateView.HardBlocked(
            s.error?.takeIf { it.isNotBlank() } ?: resources.getString(R.string.settings_hub_update_hard_blocked),
        )
        s.canUpdate && s.latest?.newer == true -> HubUpdateView.Newer(s.working)
        s.working -> HubUpdateView.Working
        !s.canUpdate -> HubUpdateView.Cannot(s.whyNot?.takeIf { it.isNotBlank() }
            ?.let { resources.getString(R.string.settings_hub_update_cannot_why, it) }
            ?: resources.getString(R.string.settings_hub_update_cannot))
        else -> HubUpdateView.Current
    }

    /** The warning under a newer release: it went back before, or auto-update holds it back. */
    fun latestWarning(s: HubUpdateStatus, resources: Resources): String? {
        val l = s.latest?.takeIf { it.newer } ?: return null
        if (l.bad) return resources.getString(R.string.settings_hub_update_warning_bad)
        if (s.isAutoPausedForClientCompat) return resources.getString(R.string.settings_hub_update_auto_paused_compat)
        if (!l.held.isNullOrBlank() && s.auto) return resources.getString(R.string.settings_hub_update_warning_held, l.held)
        return null
    }

    /** Orders online devices before recent offline ones, and isolates long-offline (`collapsed`) devices for default folding. */
    fun partitionAffectedClients(clients: List<HubUpgradeClient>): PartitionedAffectedClients {
        val (longOffline, activeOrRecent) = clients.partition { it.collapsed }
        val primary = activeOrRecent.sortedByDescending { it.online }
        return PartitionedAffectedClients(primary = primary, longOffline = longOffline)
    }

    fun clientPlatformLabel(platform: String): String = when (platform.trim().lowercase()) {
        "ios" -> "iOS"
        "macos", "mac" -> "macOS"
        "android" -> "Android"
        "harmony", "harmonyos" -> "HarmonyOS"
        "web" -> "Web"
        "watchos" -> "watchOS"
        "visionos" -> "visionOS"
        else -> platform.trim()
    }

    fun clientTitle(client: HubUpgradeClient, resources: Resources): String {
        val name = client.name.orEmpty().trim()
        val platform = clientPlatformLabel(client.platform.orEmpty())
        return when {
            name.isNotEmpty() && platform.isNotEmpty() -> "$name · $platform"
            name.isNotEmpty() -> name
            platform.isNotEmpty() -> platform
            else -> resources.getString(R.string.settings_hub_update_unknown)
        }
    }

    fun clientVersionLabel(client: HubUpgradeClient, resources: Resources): String =
        client.version.orEmpty().trim()
            .ifEmpty { client.build.orEmpty().trim() }
            .ifEmpty { resources.getString(R.string.settings_hub_update_unknown) }

    fun clientStatusLine(client: HubUpgradeClient, resources: Resources, now: Instant = Instant.now()): String = when {
        client.online -> resources.getString(R.string.settings_hub_update_client_online)
        else -> parseTime(client.lastSeen)?.let { seen ->
            resources.getString(R.string.settings_hub_update_client_offline_seen, ChannelText.ago(resources, seen, now))
        } ?: resources.getString(R.string.settings_hub_update_offline)
    }

    /** A Docker hub's lines: what to say and what to copy. */
    fun dockerSteps(s: HubUpdateStatus, resources: Resources): Pair<String?, List<CopyStep>> {
        val l = s.latest?.takeIf { it.newer }
            ?: return null to listOf(CopyStep(resources.getString(R.string.settings_hub_update_docker_plain), DockerCommand))
        val image = s.image
        val steps = if (image?.pinned == true) listOf(
            // `pull` alone keeps the version the tag names: the tag changes first.
            CopyStep(resources.getString(R.string.settings_hub_update_docker_env), "${image.name}:${l.version}"),
            CopyStep(resources.getString(R.string.settings_hub_update_docker_then), DockerCommand),
        ) else listOf(CopyStep(resources.getString(R.string.settings_hub_update_docker_run), DockerCommand))
        return resources.getString(R.string.settings_hub_update_docker_new_image, l.version) to steps
    }

    fun record(result: String, resources: Resources): String = resources.getString(when (result) {
        "updated" -> R.string.settings_hub_update_state_updated
        "rolled_back" -> R.string.settings_hub_update_state_rolled_back
        "held" -> R.string.settings_hub_update_record_held
        "cancelled" -> R.string.settings_hub_update_record_cancelled
        else -> R.string.settings_hub_update_state_failed
    })

    fun recordTime(r: HubUpdateRecord, resources: Resources, now: Instant = Instant.now()): String? =
        parseTime(r.ended ?: r.started)?.let { ChannelText.ago(resources, it, now) }

    /** "Released 3 hours ago" under a newer release. */
    fun released(s: HubUpdateStatus, resources: Resources, now: Instant = Instant.now()): String? =
        parseTime(s.latest?.released)?.let { resources.getString(R.string.settings_hub_update_released, ChannelText.ago(resources, it, now)) }

    fun lastCheck(s: HubUpdateStatus, resources: Resources, now: Instant = Instant.now()): String? =
        parseTime(s.lastCheck)?.let { ChannelText.ago(resources, it, now) }
}
