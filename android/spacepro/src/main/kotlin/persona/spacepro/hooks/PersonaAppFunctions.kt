package persona.spacepro.hooks

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.os.Build
import androidx.annotation.RequiresApi
import androidx.appfunctions.AppFunctionDeclaration
import androidx.appfunctions.AppFunctionFunctionNotFoundException
import androidx.appfunctions.AppFunctionInvalidArgumentException
import androidx.appfunctions.AppFunctionManager
import androidx.appfunctions.AppFunctionSerializable
import androidx.appfunctions.AppFunctionService
import androidx.appfunctions.AppFunctionServiceEntryPoint
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import persona.spacepro.platform.LaunchActivity
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.WorkspaceMode

/**
 * The result of a Persona navigation function.
 *
 * @property functionId The Persona entry function that ran, for example persona.open_assistant.
 * @property accepted True when Android received the request to show the destination. While Persona is in the
 *   background Android may still keep it from showing without saying so; false when Android refused the start, or
 *   when enterDemo was refused because Persona is connected to a hub.
 * @property detail A short note: "requested" (the screen may not be showing yet), "open Persona first" when Android
 *   refused to start Persona, or "connected to a hub…" when enterDemo was refused.
 */
@AppFunctionSerializable(isDescribedByKDoc = true)
data class HookResult(val functionId: String, val accepted: Boolean, val detail: String)

/**
 * Persona's Android App Functions (#21529). The App Functions compiler generates the bound service
 * `PersonaAppFunctionService` and the function XML from this class; identifiers are
 * `persona.spacepro.hooks.BasePersonaAppFunctionService#<method>`, so renaming a method is a public change.
 *
 * Every function starts `LaunchActivity` with the same intent action adb's `am start` uses ([AppFunctionDispatcher.launch]),
 * which goes through [PicoOsHooks.resolveIntent] to the controller. All but enterDemo only navigate; enterDemo replaces
 * the workspace, so it is refused while Persona is connected to a hub. The service never opens a spatial window itself. Function KDoc ships to callers as metadata, so it stays plain English.
 */
@RequiresApi(36)
@AppFunctionServiceEntryPoint(
    serviceName = "PersonaAppFunctionService",
    appFunctionXmlFileName = "persona_app_functions",
)
abstract class BasePersonaAppFunctionService : AppFunctionService() {
    /** Shows Persona's Assistant conversation. Navigation only; reads or changes no data. */
    @AppFunctionDeclaration(isDescribedByKDoc = true)
    suspend fun openAssistant(): HookResult = run("persona.open_assistant")

    /** Shows the list of Persona's coding agents. Navigation only; reads or changes no data. */
    @AppFunctionDeclaration(isDescribedByKDoc = true)
    suspend fun openAgents(): HookResult = run("persona.open_agents")

    /** Shows the agent requests that are waiting for the person. Navigation only; answers nothing. */
    @AppFunctionDeclaration(isDescribedByKDoc = true)
    suspend fun reviewNeedsYou(): HookResult = run("persona.review_needs_you")

    /**
     * Opens one agent conversation in its own window. Navigation only; sends nothing.
     *
     * @param machineId The computer the agent runs on. Give it together with sessionId, or leave both out.
     * @param sessionId The agent conversation to open. Give it together with machineId, or leave both out.
     */
    @AppFunctionDeclaration(isDescribedByKDoc = true)
    suspend fun openAgentWindow(machineId: String? = null, sessionId: String? = null): HookResult =
        run("persona.open_agent_window", machineId, sessionId)

    /**
     * Opens the remote screen of one of the person's computers, view only until the person takes control.
     *
     * @param machineId The computer to show; leave it out to use the one already chosen, or else an online computer.
     */
    @AppFunctionDeclaration(isDescribedByKDoc = true)
    suspend fun openRemoteScreen(machineId: String? = null): HookResult = run("persona.open_remote_screen", machineId)

    /** Opens the QR scanner that pairs the headset with a Persona hub. The person scans and confirms. */
    @AppFunctionDeclaration(isDescribedByKDoc = true)
    suspend fun startQrPairing(): HookResult = run("persona.start_qr_pairing")

    /** Opens Persona's spatial voice input control so the person can dictate to their assistant or active agent. */
    @AppFunctionDeclaration(isDescribedByKDoc = true)
    suspend fun startVoiceInput(): HookResult = run("persona.start_voice_input")

    /**
     * Switches Persona to its local demo with sample data. Nothing is sent anywhere. Refused (accepted=false) while
     * Persona is connected to the person's hub, since switching would disconnect it and drop the unsent draft and photos.
     */
    @AppFunctionDeclaration(isDescribedByKDoc = true)
    suspend fun enterDemo(): HookResult = run("persona.enter_demo")

    private suspend fun run(functionId: String, machineId: String? = null, sessionId: String? = null): HookResult {
        val connected = SpatialAppController.shared.state.value.workspaceMode is WorkspaceMode.Live
        val outcome = AppFunctionDispatcher.resolve(functionId, machineId, sessionId, connectedToHub = connected)
        val dispatch = when (outcome) {
            is AppFunctionDispatcher.Outcome.Dispatch -> outcome
            is AppFunctionDispatcher.Outcome.Rejected -> {
                val result = AppFunctionDispatcher.result(outcome, shown = false)
                when (outcome.reason) {
                    AppFunctionDispatcher.Reason.UnknownFunction -> throw AppFunctionFunctionNotFoundException(result.detail)
                    AppFunctionDispatcher.Reason.PartialAgentTarget -> throw AppFunctionInvalidArgumentException(result.detail)
                    AppFunctionDispatcher.Reason.ConnectedToHub -> return HookResult(result.functionId, result.accepted, result.detail)
                }
            }
        }
        val shown = withContext(Dispatchers.Main) { bringCockpitForward(this@BasePersonaAppFunctionService, dispatch) }
        val result = AppFunctionDispatcher.result(dispatch, shown)
        return HookResult(result.functionId, result.accepted, result.detail)
    }
}

/** Starts `LaunchActivity` with the call's intent action and extras; false when Android refuses the start. */
private fun bringCockpitForward(context: Context, dispatch: AppFunctionDispatcher.Outcome.Dispatch): Boolean {
    val launch = AppFunctionDispatcher.launch(dispatch) ?: return false
    val intent = Intent(context, LaunchActivity::class.java)
        .setAction(launch.action)
        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    launch.extras.forEach { (key, value) -> val _ = intent.putExtra(key, value) }
    return try {
        context.startActivity(intent)
        true
    } catch (_: ActivityNotFoundException) {
        false
    } catch (_: SecurityException) {
        false
    }
}

/**
 * Whether this system can bind Persona's App Functions service: API 36+ with the App Functions manager present.
 * Reads system services, so call it off the main thread.
 */
fun appFunctionsAvailable(context: Context): Boolean =
    Build.VERSION.SDK_INT >= 36 && AppFunctionManager.getInstance(context) != null
