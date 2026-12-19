package persona.spacepro.hooks

/**
 * Pure routing for the Android App Functions Persona Space Pro registers (#21529).
 *
 * The system calls a function by its identifier, `<entry-point class FQN>#<method>` (for example
 * `persona.spacepro.hooks.BasePersonaAppFunctionService#enterDemo`); [methodNames] ties each
 * [PicoOsHooks.declaredFunctions] id to that method, [resolve] turns a call into a
 * [PicoOsHooks.ResolvedIntentCommand], and [launch] turns that command into the intent action and extras the service
 * starts `LaunchActivity` with, which [PicoOsHooks.commandForAction] reads back into the same command. No `android.*`
 * here so it stays unit-testable.
 */
object AppFunctionDispatcher {
    /** Fully qualified name of the KSP entry point; part of every public function identifier. */
    const val ENTRY_POINT_CLASS = "persona.spacepro.hooks.BasePersonaAppFunctionService"

    /**
     * Detail sent back when Android refused to start the cockpit outright (no such activity, or a security refusal). A
     * blocked background start is not reported, so it gets [DETAIL_SHOWN] instead.
     */
    const val DETAIL_NOT_SHOWN = "open Persona first"

    /**
     * Detail sent back when the cockpit accepted the request. Android does not report a blocked background
     * activity start to the caller, so this says "requested", never that a window is on screen.
     */
    const val DETAIL_SHOWN = "requested"

    /** PicoOsHooks function id -> method name the App Functions compiler publishes. Renaming a method is a public change. */
    val methodNames: Map<String, String> = linkedMapOf(
        "persona.open_assistant" to "openAssistant",
        "persona.open_agents" to "openAgents",
        "persona.review_needs_you" to "reviewNeedsYou",
        "persona.open_agent_window" to "openAgentWindow",
        "persona.open_remote_screen" to "openRemoteScreen",
        "persona.start_qr_pairing" to "startQrPairing",
        "persona.start_voice_input" to "startVoiceInput",
        "persona.enter_demo" to "enterDemo",
    )

    sealed interface Outcome {
        val functionId: String

        data class Dispatch(
            override val functionId: String,
            val command: PicoOsHooks.ResolvedIntentCommand,
        ) : Outcome

        data class Rejected(override val functionId: String, val reason: Reason) : Outcome
    }

    enum class Reason { UnknownFunction, PartialAgentTarget, ConnectedToHub }

    /** Detail sent back when enterDemo is refused because Persona is connected to the person's hub. */
    const val DETAIL_CONNECTED = "connected to a hub: the person switches to the demo in Persona"

    /** What `LaunchActivity` is started with for one call: its intent action and string extras. */
    data class Launch(val action: String, val extras: Map<String, String>)

    /** What the caller gets back: [accepted] only when the request reached the cockpit. */
    data class Result(val functionId: String, val accepted: Boolean, val detail: String)

    /** The device-wide identifier of [functionId], or null when it is not a declared function. */
    fun identifier(functionId: String): String? = methodNames[functionId]?.let { "$ENTRY_POINT_CLASS#$it" }

    /**
     * Maps one call to a command. The entry functions give their optional ids `= null` defaults, which the App
     * Functions compiler publishes as not required, so a caller can leave them out; they arrive null, and blank
     * strings count as absent too. An agent window needs both ids or neither; an external caller
     * never gets the controller's "first session" fallback for a half-specified target.
     *
     * enterDemo is refused while [connectedToHub]: switching would drop the hub connection and the unsent draft and
     * photos, which only the person decides.
     */
    fun resolve(
        functionId: String,
        machineId: String? = null,
        sessionId: String? = null,
        connectedToHub: Boolean = false,
    ): Outcome {
        val machine = machineId?.takeIf { it.isNotBlank() }
        val session = sessionId?.takeIf { it.isNotBlank() }
        val command = when (functionId) {
            "persona.open_assistant" -> PicoOsHooks.ResolvedIntentCommand.OpenAssistant
            "persona.open_agents" -> PicoOsHooks.ResolvedIntentCommand.OpenAgents
            "persona.review_needs_you" -> PicoOsHooks.ResolvedIntentCommand.ReviewNeedsYou
            "persona.open_agent_window" -> {
                if ((machine == null) != (session == null)) {
                    return Outcome.Rejected(functionId, Reason.PartialAgentTarget)
                }
                PicoOsHooks.ResolvedIntentCommand.OpenAgentWindow(machine, session)
            }
            "persona.open_remote_screen" -> PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen(machine)
            "persona.start_qr_pairing" -> PicoOsHooks.ResolvedIntentCommand.StartQrPairing
            "persona.start_voice_input" -> PicoOsHooks.ResolvedIntentCommand.StartVoiceInput
            "persona.enter_demo" -> {
                if (connectedToHub) return Outcome.Rejected(functionId, Reason.ConnectedToHub)
                PicoOsHooks.ResolvedIntentCommand.EnterDemo
            }
            else -> return Outcome.Rejected(functionId, Reason.UnknownFunction)
        }
        return Outcome.Dispatch(functionId, command)
    }

    /**
     * The intent action and extras that carry [outcome]'s command to `LaunchActivity`; null when no declared function
     * has that id. Extras come from the resolved command, so blank ids never travel.
     */
    fun launch(outcome: Outcome.Dispatch): Launch? {
        val action = PicoOsHooks.declaredFunctions.firstOrNull { it.id == outcome.functionId }?.action ?: return null
        val extras = when (val command = outcome.command) {
            is PicoOsHooks.ResolvedIntentCommand.OpenAgentWindow -> listOfNotNull(
                command.machineId?.let { PicoOsHooks.EXTRA_MACHINE_ID to it },
                command.sessionId?.let { PicoOsHooks.EXTRA_SESSION_ID to it },
            ).toMap()
            is PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen ->
                command.machineId?.let { mapOf(PicoOsHooks.EXTRA_MACHINE_ID to it) }.orEmpty()
            else -> emptyMap()
        }
        return Launch(action, extras)
    }

    /** A rejected call is never reported as accepted, whatever [shown] says. */
    fun result(outcome: Outcome, shown: Boolean): Result = when (outcome) {
        is Outcome.Dispatch -> Result(outcome.functionId, shown, if (shown) DETAIL_SHOWN else DETAIL_NOT_SHOWN)
        is Outcome.Rejected -> Result(
            outcome.functionId,
            accepted = false,
            detail = when (outcome.reason) {
                Reason.UnknownFunction -> "unknown function"
                Reason.PartialAgentTarget -> "machineId and sessionId go together"
                Reason.ConnectedToHub -> DETAIL_CONNECTED
            },
        )
    }
}
