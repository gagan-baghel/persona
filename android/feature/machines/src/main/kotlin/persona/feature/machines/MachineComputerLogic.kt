package persona.feature.machines

import androidx.annotation.StringRes
import persona.core.contracts.GroupKeys
import persona.core.contracts.Machine
import persona.core.contracts.MachineComputer
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.hubCodedFailure
import persona.core.designsystem.UiText
import persona.core.designsystem.failureReasonText

/** macOS permissions required by Cua Driver, matching Web `lib/computer.ts` and iOS `GrantGuide`. */
internal enum class ComputerPermission(@param:StringRes val labelRes: Int) {
    Accessibility(R.string.machines_computer_permission_accessibility),
    ScreenRecording(R.string.machines_computer_permission_screen_recording),
}

/** The macOS permissions Cua Driver still lacks on that Mac. */
internal fun missingComputerPermissions(c: MachineComputer): List<ComputerPermission> = buildList {
    if (c.accessibility == "missing") add(ComputerPermission.Accessibility)
    if (c.screenRecording == "missing") add(ComputerPermission.ScreenRecording)
}

/** Whether [c] uses the LCU backend rather than Cua Driver. */
internal fun MachineComputer.isLcuBackend(): Boolean = backend == "lcu"

/** What the Computer control section renders below its switch (nothing while off). */
internal sealed interface ComputerViewState {
    data object Off : ComputerViewState
    data object Offline : ComputerViewState
    data class Installing(val step: String?, val canCancel: Boolean) : ComputerViewState
    data class Granting(val missing: List<ComputerPermission>) : ComputerViewState
    data class NotInstalled(val failed: Boolean, val error: String?, val isLcu: Boolean) : ComputerViewState
    data object Locked : ComputerViewState
    data class GrantedWaiting(val missing: List<ComputerPermission>) : ComputerViewState
    data class MissingPermissions(val missing: List<ComputerPermission>, val error: String?) : ComputerViewState
    data class Ready(val version: String?, val isLcu: Boolean) : ComputerViewState
    data class Unknown(val note: String?) : ComputerViewState
}

/** Pure state derivation matching Web `computerView` and iOS `ComputerSection.state`. */
internal fun computerViewState(c: MachineComputer, online: Boolean): ComputerViewState {
    if (!c.enabled) return ComputerViewState.Off
    if (!online) return ComputerViewState.Offline
    val job = c.job
    val missing = missingComputerPermissions(c)
    if (job?.running == true) {
        return if (job.kind == "grant") ComputerViewState.Granting(missing)
        else ComputerViewState.Installing(step = job.step?.takeIf { it.isNotBlank() }, canCancel = job.kind == "install")
    }
    if (!c.installed) {
        val failed = job?.kind == "install" && job.state == "failed"
        return ComputerViewState.NotInstalled(
            failed = failed,
            error = if (failed) job?.error?.takeIf { it.isNotBlank() } else null,
            isLcu = c.isLcuBackend(),
        )
    }
    if (c.desktop == "locked") return ComputerViewState.Locked
    if (c.daemon && missing.isNotEmpty()) {
        if (job?.kind == "grant" && job.state == "done") return ComputerViewState.GrantedWaiting(missing)
        val grantError = if (job?.kind == "grant" && job.state == "failed") job.error?.takeIf { it.isNotBlank() } else null
        return ComputerViewState.MissingPermissions(missing = missing, error = grantError)
    }
    if (c.ready) return ComputerViewState.Ready(version = c.version?.takeIf { it.isNotBlank() }, isLcu = c.isLcuBackend())
    return ComputerViewState.Unknown(note = c.note?.takeIf { it.isNotBlank() })
}

/** Polled every 2 seconds while a job runs, or macOS permission dialogs wait on that Mac after a grant. */
internal fun watchesComputer(c: MachineComputer?, online: Boolean): Boolean {
    if (c == null || !online || !c.enabled) return false
    val job = c.job ?: return false
    return job.running || (job.kind == "grant" && job.state == "done" && missingComputerPermissions(c).isNotEmpty())
}

/** One step in the macOS permission setup checklist (aligned with iOS `GrantGuide.steps`). */
internal data class ComputerGrantStep(
    val id: String,
    val done: Boolean,
    @param:StringRes val textRes: Int,
)

/** Approved permissions first (checked), then remaining steps in System Settings order, ending with Check again. */
internal fun computerGrantSteps(c: MachineComputer): List<ComputerGrantStep> {
    val accessibility = c.accessibility == "granted"
    val screen = c.screenRecording == "granted"
    val done = mutableListOf<ComputerGrantStep>()
    val todo = mutableListOf<ComputerGrantStep>()
    if (accessibility) {
        done += ComputerGrantStep("accessibility", done = true, textRes = R.string.machines_computer_step_accessibility_done)
    } else {
        todo += ComputerGrantStep("accessibility", done = false, textRes = R.string.machines_computer_step_accessibility_todo)
    }
    if (screen) {
        done += ComputerGrantStep("screen", done = true, textRes = R.string.machines_computer_step_screen_done)
    } else {
        todo += ComputerGrantStep(
            "screen",
            done = false,
            textRes = if (accessibility) R.string.machines_computer_step_screen_todo else R.string.machines_computer_step_screen_todo_same_place,
        )
        todo += ComputerGrantStep("prompt", done = false, textRes = R.string.machines_computer_step_prompt)
    }
    todo += ComputerGrantStep("recheck", done = false, textRes = R.string.machines_computer_step_recheck)
    return done + todo
}

/**
 * The manager id that owns persisted computer-app approvals for [machine]: the machine's own stamp when present, else
 * the selected hub's default manager when [machine] belongs to [managerGroup], else the hub's default assistant id.
 */
internal fun computerAppsOwner(machine: Machine, roster: ManagerRoster?, managerGroup: String?): String =
    machine.manager?.takeIf { it.isNotBlank() }
        ?: if (GroupKeys.namespaceOf(machine.id) == managerGroup) roster?.defaultManagerId ?: ManagerRoster.ASSISTANT_MANAGER
        else ManagerRoster.ASSISTANT_MANAGER

/** Classified error states for AllowedComputerApps (matching Web `AllowedComputerApps.tsx`). */
internal sealed interface ComputerAppsFailure {
    data object OwnerChanged : ComputerAppsFailure
    data object Denied : ComputerAppsFailure
    data object Unsupported : ComputerAppsFailure
    data object InvalidResponse : ComputerAppsFailure
    data object RevokeUnsupported : ComputerAppsFailure
    data class Other(val reason: UiText) : ComputerAppsFailure
}

internal fun classifyComputerAppsFailure(error: Throwable): ComputerAppsFailure {
    val coded = hubCodedFailure(error)
    return when {
        coded?.code == "machine_owner_changed" -> ComputerAppsFailure.OwnerChanged
        coded?.code == "invalid_computer_apps_response" -> ComputerAppsFailure.InvalidResponse
        coded?.status == 403 -> ComputerAppsFailure.Denied
        coded?.status == 404 -> ComputerAppsFailure.Unsupported
        else -> ComputerAppsFailure.Other(failureReasonText(error))
    }
}
