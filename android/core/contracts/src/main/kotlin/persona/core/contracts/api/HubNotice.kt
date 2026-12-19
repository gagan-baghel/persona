package persona.core.contracts.api

import persona.core.contracts.CoreText.Key
import persona.core.contracts.CoreText

/**
 * Whether this app and the hub go together (docs/operations/hub-update.md "Compatibility", iOS `HubCompat`).
 */
enum class HubCompat {
    Ok,
    HubTooOld,
    AppTooOld;

    companion object {
        /** The protocol level this client implements. */
        const val ClientProtocol = 2
        /** The lowest hub protocol this client supports (kept at 1 for N-1 hub compatibility). */
        const val MinHubProtocol = 1
        const val ClientProtocolHeader = "X-Persona-Client-Protocol"
        const val MinHubProtocolHeader = "X-Persona-Min-Hub-Protocol"
        const val AppBuildHeader = "X-Persona-App-Build"
        const val CodeAppTooOld = "app_too_old"
        const val CodeHubTooOld = "hub_too_old"

        /** What a hub's hello says; no hello yet (it went by before the page was there, or none came) says nothing. */
        fun of(hello: persona.core.contracts.Hello?, appBuild: Long, connected: Boolean = true): HubCompat =
            if (hello == null) Ok else of(hello.protocol, hello.minAppBuild, appBuild, connected, hello.minClientProtocol)

        fun of(
            protocolVersion: Int?,
            minAppBuild: Long?,
            appBuild: Long,
            connected: Boolean = true,
            minClientProtocol: Int? = null,
        ): HubCompat {
            if (minClientProtocol != null && minClientProtocol > ClientProtocol) {
                return AppTooOld
            }
            if (minAppBuild != null && minAppBuild > 0L && appBuild > 0L && appBuild < minAppBuild) {
                return AppTooOld
            }
            if (protocolVersion != null && protocolVersion < MinHubProtocol) {
                return HubTooOld
            }
            if (connected && protocolVersion == null) {
                return HubTooOld
            }
            return Ok
        }

        fun fromErrorCode(code: String?): HubCompat? = when (code) {
            CodeAppTooOld -> AppTooOld
            CodeHubTooOld -> HubTooOld
            else -> null
        }
    }
}

/**
 * The one quiet line over the Agents list about the hub (docs/operations/hub-update.md "In the app", iOS `HubNotice`),
 * the most pressing first.
 */
sealed interface HubNotice {
    data object AppTooOld : HubNotice
    data object HubTooOld : HubNotice
    data class Updating(val what: CoreText) : HubNotice
    data class RolledBack(val why: String, val build: Long) : HubNotice
    data object AutoOn : HubNotice
    data class UpgradeBlocked(val version: String, val build: Long, val candidateId: String? = null) : HubNotice
    data class AutoPaused(val version: String, val build: Long) : HubNotice
    data class ClientCompatWarning(
        val version: String,
        val build: Long,
        val count: Int = 0,
        val candidateId: String? = null,
    ) : HubNotice
    data class Available(val version: String, val build: Long) : HubNotice
    data class NewImage(val version: String) : HubNotice

    /**
     * What closing the line remembers, so this one does not come back (null: cannot be closed).
     */
    val dismissKey: String?
        get() = when (this) {
            HubTooOld -> "hubTooOld"
            is RolledBack -> "rolledBack:$build"
            is UpgradeBlocked -> "upgradeBlocked:${candidateId?.takeIf { it.isNotBlank() } ?: build}"
            is AutoPaused -> "autoPaused:$build"
            is ClientCompatWarning -> "compatWarn:${candidateId?.takeIf { it.isNotBlank() } ?: build}:$count"
            is Available -> "build:$build"
            is NewImage -> "image:$version"
            AppTooOld, is Updating, AutoOn -> null
        }

    companion object {
        fun of(status: HubUpdateStatus?, compat: HubCompat = HubCompat.Ok, dismissed: Set<String> = emptySet()): HubNotice? {
            return candidates(status, compat).firstOrNull { notice ->
                val key = notice.dismissKey
                key == null || key !in dismissed
            }
        }

        fun candidates(status: HubUpdateStatus?, compat: HubCompat = HubCompat.Ok): List<HubNotice> {
            val out = mutableListOf<HubNotice>()
            when (compat) {
                HubCompat.AppTooOld -> return listOf(AppTooOld)
                HubCompat.HubTooOld -> out.add(HubTooOld)
                HubCompat.Ok -> Unit
            }
            if (status == null) return out

            if (status.working) {
                val what = when (status.state) {
                    "resolving" -> CoreText.of(Key.HubChecking)
                    "building" -> CoreText.of(Key.HubBuilding)
                    "backing_up" -> CoreText.of(Key.HubBackingUp)
                    "applying_backup" -> CoreText.of(Key.HubApplyingBackup)
                    "downloading" -> CoreText.of(Key.HubDownloading)
                    "waiting_idle" -> if (status.busy.isEmpty()) CoreText.of(Key.HubWaitingIdle) else CoreText.of(Key.HubWaitingBusy, status.busy.size)
                    "installing", "restarting" -> CoreText.of(Key.HubRestarting)
                    "confirming" -> CoreText.of(Key.HubConfirming)
                    else -> CoreText.plain(status.state)
                }
                out.add(Updating(what))
            }
            if (status.state == "rolled_back" && !status.error.isNullOrBlank() && status.latest?.build != null) {
                out.add(RolledBack(status.error, status.latest.build))
            }
            if (status.hideUpdateNotice == true) return out
            if (status.autoNotice) {
                out.add(AutoOn)
            }
            val latest = status.latest
            if (latest != null && latest.newer) {
                val candidateId = status.upgrade?.candidateId?.raw?.takeIf { it.isNotBlank() }
                if (status.channel == "docker") {
                    out.add(NewImage(latest.version))
                } else if (!latest.bad && status.isHardBlocked) {
                    out.add(UpgradeBlocked(latest.version, latest.build, candidateId))
                } else if (status.canUpdate && !latest.bad && status.isClientCompatWarning) {
                    if (status.auto) {
                        if (status.isAutoPausedForClientCompat) {
                            out.add(AutoPaused(latest.version, latest.build))
                        }
                    } else {
                        out.add(
                            ClientCompatWarning(
                                version = latest.version,
                                build = latest.build,
                                count = status.clientCompatAffectedCount,
                                candidateId = candidateId,
                            ),
                        )
                    }
                } else if (status.canUpdate && (!status.auto || latest.held != null) && !latest.bad) {
                    out.add(Available(latest.version, latest.build))
                }
            }
            return out
        }

        fun text(notice: HubNotice): CoreText = when (notice) {
            AppTooOld -> CoreText.of(Key.HubAppTooOld)
            HubTooOld -> CoreText.of(Key.HubTooOld)
            is Updating -> CoreText.of(Key.HubUpdating, notice.what)
            is RolledBack -> CoreText.plain(notice.why)
            AutoOn -> CoreText.of(Key.HubAutoOn)
            is UpgradeBlocked -> CoreText.of(Key.HubUpgradeBlocked, notice.version)
            is AutoPaused -> CoreText.of(Key.HubAutoPaused, notice.version)
            is ClientCompatWarning -> if (notice.count > 0) {
                CoreText.of(Key.HubClientCompatWarningCount, notice.count, notice.version)
            } else {
                CoreText.of(Key.HubClientCompatWarning, notice.version)
            }
            is Available -> CoreText.of(Key.HubAvailable, notice.version)
            is NewImage -> CoreText.of(Key.HubNewImage, notice.version)
        }
    }
}
