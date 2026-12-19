package persona.spacepro.hooks

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import com.pico.spatial.ui.platform.containers.closeWindowContainer
import com.pico.spatial.ui.platform.containers.openWindowContainer
import persona.spacepro.AGENT_WINDOW_ID
import persona.spacepro.OVERVIEW_WINDOW_ID
import persona.spacepro.REMOTE_SCREEN_WINDOW_ID
import persona.spacepro.VOICE_ORB_WINDOW_ID

/**
 * Navigation hooks bridging Persona with PICO OS 6 system intents,
 * system QR controls and spatial multi-window routing. [declaredFunctions] is the public entry contract: each id has
 * an intent action on `LaunchActivity` (adb `am start`) and an Android App Function on
 * [BasePersonaAppFunctionService] (identifier `<entry point>#<methodName>`, routed by [AppFunctionDispatcher]).
 * Only callers holding `EXECUTE_APP_FUNCTIONS` (system assistants), adb and Persona itself can run the App Functions;
 * no PICO assistant that calls them is documented yet.
 */
object PicoOsHooks {
    const val ACTION_OPEN_ASSISTANT = "persona.spacepro.ACTION_OPEN_ASSISTANT"
    const val ACTION_OPEN_AGENTS = "persona.spacepro.ACTION_OPEN_AGENTS"
    const val ACTION_REVIEW_NEEDS_YOU = "persona.spacepro.ACTION_REVIEW_NEEDS_YOU"
    const val ACTION_OPEN_AGENT_WINDOW = "persona.spacepro.ACTION_OPEN_AGENT_WINDOW"
    const val ACTION_OPEN_REMOTE_SCREEN = "persona.spacepro.ACTION_OPEN_REMOTE_SCREEN"
    const val ACTION_START_QR_PAIRING = "persona.spacepro.ACTION_START_QR_PAIRING"
    const val ACTION_START_VOICE = "persona.spacepro.ACTION_START_VOICE"
    const val ACTION_ENTER_DEMO = "persona.spacepro.ACTION_ENTER_DEMO"

    const val EXTRA_MACHINE_ID = "machine_id"
    const val EXTRA_SESSION_ID = "session_id"
    const val EXTRA_HUB_GEN = "hub_gen"
    const val EXTRA_FOCUS_EPOCH = "focus_epoch"
    const val EXTRA_LAYOUT_VERSION = "layout_version"
    const val EXTRA_LAUNCH_TOKEN = "launch_token"

    private const val PICO_QR_PACKAGE = "com.picoxr.qrcode"

    data class AppFunctionSpec(
        val id: String,
        val action: String,
        val safetyTier: String,
        /** Method on [BasePersonaAppFunctionService]; the App Function identifier is `<entry point>#<methodName>`. */
        val methodName: String = AppFunctionDispatcher.methodNames.getValue(id),
    )

    /**
     * Declared App Functions exposed by Persona Space Pro. All only open a screen, except `persona.enter_demo`, which
     * replaces the workspace (disconnecting the hub and dropping the unsent draft and photos) and is refused while
     * connected to a hub.
     */
    val declaredFunctions: List<AppFunctionSpec> = listOf(
        AppFunctionSpec("persona.open_assistant", ACTION_OPEN_ASSISTANT, "navigation"),
        AppFunctionSpec("persona.open_agents", ACTION_OPEN_AGENTS, "navigation"),
        AppFunctionSpec("persona.review_needs_you", ACTION_REVIEW_NEEDS_YOU, "navigation"),
        AppFunctionSpec("persona.open_agent_window", ACTION_OPEN_AGENT_WINDOW, "navigation"),
        AppFunctionSpec("persona.open_remote_screen", ACTION_OPEN_REMOTE_SCREEN, "navigation"),
        AppFunctionSpec("persona.start_qr_pairing", ACTION_START_QR_PAIRING, "navigation"),
        AppFunctionSpec("persona.start_voice_input", ACTION_START_VOICE, "navigation"),
        AppFunctionSpec("persona.enter_demo", ACTION_ENTER_DEMO, "local_demo"),
    )

    sealed interface ResolvedIntentCommand {
        data object OpenAssistant : ResolvedIntentCommand
        data object OpenAgents : ResolvedIntentCommand
        data object ReviewNeedsYou : ResolvedIntentCommand
        data class OpenAgentWindow(val machineId: String?, val sessionId: String?) : ResolvedIntentCommand
        data class OpenRemoteScreen(val machineId: String?) : ResolvedIntentCommand
        data object StartQrPairing : ResolvedIntentCommand
        data object StartVoiceInput : ResolvedIntentCommand
        data object EnterDemo : ResolvedIntentCommand
        data class PairLink(val link: String) : ResolvedIntentCommand
    }

    fun resolveIntent(intent: Intent?): ResolvedIntentCommand? {
        if (intent == null) return null
        val dataUri: Uri? = intent.data
        if (dataUri != null && dataUri.scheme.equals("persona", ignoreCase = true)) {
            val full = dataUri.toString()
            return when (dataUri.host?.lowercase()) {
                "pair" -> ResolvedIntentCommand.PairLink(full)
                "agents" -> ResolvedIntentCommand.OpenAgents
                "needs-you" -> ResolvedIntentCommand.ReviewNeedsYou
                "voice" -> ResolvedIntentCommand.StartVoiceInput
                "demo" -> ResolvedIntentCommand.EnterDemo
                "screen" -> ResolvedIntentCommand.OpenRemoteScreen(dataUri.pathSegments.firstOrNull())
                else -> ResolvedIntentCommand.OpenAssistant
            }
        }
        return commandForAction(intent.action, intent.getStringExtra(EXTRA_MACHINE_ID), intent.getStringExtra(EXTRA_SESSION_ID))
    }

    /** The command an intent [action] with its [EXTRA_MACHINE_ID] / [EXTRA_SESSION_ID] extras asks for; null when unknown. */
    fun commandForAction(action: String?, machineId: String?, sessionId: String?): ResolvedIntentCommand? = when (action) {
        ACTION_OPEN_ASSISTANT -> ResolvedIntentCommand.OpenAssistant
        ACTION_OPEN_AGENTS -> ResolvedIntentCommand.OpenAgents
        ACTION_REVIEW_NEEDS_YOU -> ResolvedIntentCommand.ReviewNeedsYou
        ACTION_OPEN_AGENT_WINDOW -> ResolvedIntentCommand.OpenAgentWindow(machineId = machineId, sessionId = sessionId)
        ACTION_OPEN_REMOTE_SCREEN -> ResolvedIntentCommand.OpenRemoteScreen(machineId = machineId)
        ACTION_START_QR_PAIRING -> ResolvedIntentCommand.StartQrPairing
        ACTION_START_VOICE -> ResolvedIntentCommand.StartVoiceInput
        ACTION_ENTER_DEMO -> ResolvedIntentCommand.EnterDemo
        else -> null
    }

    internal var openDetachedAgentWindowHookForTest: ((machineId: String, sessionId: String, expectedHubGen: Long?, focusEpoch: Long?) -> Boolean)? = null
    internal var openDetachedRemoteScreenWindowHookForTest: ((machineId: String, expectedHubGen: Long?, focusEpoch: Long?) -> Boolean)? = null
    internal var lastLaunchedDetachedAgentLayoutVersionForTest: Long? = null
    internal var lastLaunchedRemoteScreenLayoutVersionForTest: Long? = null
    internal var lastLaunchedDetachedAgentTokenForTest: Long? = null
    internal var lastLaunchedRemoteScreenTokenForTest: Long? = null

    fun openDetachedAgentWindow(
        context: Context,
        machineId: String,
        sessionId: String,
        expectedHubGen: Long? = null,
        focusEpoch: Long? = null,
        expectedLayoutVersion: Long? = null,
        launchToken: Long? = null,
    ): Boolean {
        lastLaunchedDetachedAgentLayoutVersionForTest = expectedLayoutVersion
        lastLaunchedDetachedAgentTokenForTest = launchToken
        openDetachedAgentWindowHookForTest?.let { hook ->
            return hook(machineId, sessionId, expectedHubGen, focusEpoch)
        }
        val bundle = Bundle().apply {
            putString(EXTRA_MACHINE_ID, machineId)
            putString(EXTRA_SESSION_ID, sessionId)
            if (expectedHubGen != null && expectedHubGen > 0L) {
                putLong(EXTRA_HUB_GEN, expectedHubGen)
            }
            if (focusEpoch != null && focusEpoch >= 0L) {
                putLong(EXTRA_FOCUS_EPOCH, focusEpoch)
            }
            if (expectedLayoutVersion != null && expectedLayoutVersion > 0L) {
                putLong(EXTRA_LAYOUT_VERSION, expectedLayoutVersion)
            }
            if (launchToken != null && launchToken > 0L) {
                putLong(EXTRA_LAUNCH_TOKEN, launchToken)
            }
        }
        return try {
            context.openWindowContainer(
                id = AGENT_WINDOW_ID,
                tag = "${machineId}_$sessionId",
                bundle = bundle,
            )
            true
        } catch (_: RuntimeException) {
            // Non-spatial Android preview environments do not host the PICO window container manager.
            false
        }
    }

    fun openDetachedRemoteScreenWindow(
        context: Context,
        machineId: String,
        expectedHubGen: Long? = null,
        focusEpoch: Long? = null,
        expectedLayoutVersion: Long? = null,
        launchToken: Long? = null,
    ): Boolean {
        lastLaunchedRemoteScreenLayoutVersionForTest = expectedLayoutVersion
        lastLaunchedRemoteScreenTokenForTest = launchToken
        openDetachedRemoteScreenWindowHookForTest?.let { hook ->
            return hook(machineId, expectedHubGen, focusEpoch)
        }
        val bundle = Bundle().apply {
            putString(EXTRA_MACHINE_ID, machineId)
            if (expectedHubGen != null && expectedHubGen > 0L) {
                putLong(EXTRA_HUB_GEN, expectedHubGen)
            }
            if (focusEpoch != null && focusEpoch >= 0L) {
                putLong(EXTRA_FOCUS_EPOCH, focusEpoch)
            }
            if (expectedLayoutVersion != null && expectedLayoutVersion > 0L) {
                putLong(EXTRA_LAYOUT_VERSION, expectedLayoutVersion)
            }
            if (launchToken != null && launchToken > 0L) {
                putLong(EXTRA_LAUNCH_TOKEN, launchToken)
            }
        }
        return try {
            context.openWindowContainer(
                id = REMOTE_SCREEN_WINDOW_ID,
                tag = "screen_$machineId",
                bundle = bundle,
            )
            true
        } catch (_: RuntimeException) {
            // Non-spatial Android preview environments do not host the PICO window container manager.
            false
        }
    }

    fun openVoiceOrbWindow(context: Context) {
        try {
            context.openWindowContainer(
                id = VOICE_ORB_WINDOW_ID,
                tag = "voice_orb",
            )
        } catch (_: RuntimeException) {
            // Non-spatial Android preview environments do not host the PICO window container manager.
        }
    }

    const val OVERVIEW_WINDOW_TAG = "overview"

    /** How long a recall waits between closing the Overview window and opening it again, so the close lands first. */
    const val OVERVIEW_RECALL_REOPEN_DELAY_MS = 280L

    internal var openOverviewWindowHookForTest: ((focusEpoch: Long?) -> Boolean)? = null
    internal var recallOverviewWindowHookForTest: ((focusEpoch: Long?, reopen: () -> Unit) -> Unit)? = null

    /** Opens the Overview glance window; PICO OS 6 brings an already open one forward rather than opening a second. */
    fun openOverviewWindow(context: Context, focusEpoch: Long? = null): Boolean {
        openOverviewWindowHookForTest?.let { hook ->
            return hook(focusEpoch)
        }
        return try {
            val bundle = focusEpoch?.takeIf { it >= 0L }?.let { epoch ->
                Bundle().apply { putLong(EXTRA_FOCUS_EPOCH, epoch) }
            }
            if (bundle != null) {
                context.openWindowContainer(id = OVERVIEW_WINDOW_ID, tag = OVERVIEW_WINDOW_TAG, bundle = bundle)
            } else {
                context.openWindowContainer(id = OVERVIEW_WINDOW_ID, tag = OVERVIEW_WINDOW_TAG)
            }
            true
        } catch (_: RuntimeException) {
            // Non-spatial Android preview environments do not host the PICO window container manager.
            false
        }
    }

    internal var closeOverviewWindowHookForTest: (() -> Unit)? = null
    internal var closeDetachedAgentWindowHookForTest: ((machineId: String, sessionId: String) -> Unit)? = null
    internal var closeDetachedRemoteScreenWindowHookForTest: ((machineId: String) -> Unit)? = null

    /** Closes the Overview glance window when Focus hides companion surfaces. */
    fun closeOverviewWindow(context: Context) {
        closeOverviewWindowHookForTest?.let { hook ->
            hook()
            return
        }
        try {
            context.closeWindowContainer(id = OVERVIEW_WINDOW_ID, tag = OVERVIEW_WINDOW_TAG)
        } catch (_: RuntimeException) {
            // Not open, or no window container manager here.
        }
    }

    /** Closes a Detached Agent window when Focus hides companion surfaces. */
    fun closeDetachedAgentWindow(context: Context, machineId: String, sessionId: String) {
        closeDetachedAgentWindowHookForTest?.let { hook ->
            hook(machineId, sessionId)
            return
        }
        try {
            context.closeWindowContainer(
                id = AGENT_WINDOW_ID,
                tag = "${machineId}_$sessionId",
            )
        } catch (_: RuntimeException) {
            // Not open, or no window container manager here.
        }
    }

    /** Closes a Detached Remote Screen window when Focus hides companion surfaces. */
    fun closeDetachedRemoteScreenWindow(context: Context, machineId: String) {
        closeDetachedRemoteScreenWindowHookForTest?.let { hook ->
            hook(machineId)
            return
        }
        try {
            context.closeWindowContainer(
                id = REMOTE_SCREEN_WINDOW_ID,
                tag = "screen_$machineId",
            )
        } catch (_: RuntimeException) {
            // Not open, or no window container manager here.
        }
    }

    /**
     * Brings the Overview window back in front of the user. PICO Spatial SDK 6.3.4 has no head-locked or follow window
     * and no call that moves an open WindowContainer (`openWindowContainer`, `closeWindowContainer`,
     * `minimizeWindowContainer` and `restoreWindowContainer` are all it offers), so a recall closes the window and opens
     * it again, which lets the system place it anew where the user is looking. System Recenter (holding the Home button)
     * moves every window back too.
     */
    fun recallOverviewWindow(
        context: Context,
        focusEpoch: Long? = null,
        shouldReopen: () -> Boolean = { true },
        onReopenFinished: (opened: Boolean) -> Unit = {},
    ) {
        closeOverviewWindow(context)
        val reopenAction: () -> Unit = {
            val opened = if (shouldReopen()) openOverviewWindow(context, focusEpoch = focusEpoch) else false
            onReopenFinished(opened)
        }
        recallOverviewWindowHookForTest?.let { hook ->
            hook(focusEpoch, reopenAction)
            return
        }
        // The calling window's context, as every other open here uses; held only for the short delay.
        Handler(Looper.getMainLooper()).postDelayed(
            reopenAction,
            OVERVIEW_RECALL_REOPEN_DELAY_MS,
        )
    }

    /** Safely invokes PICO OS 6's system QR launcher when installed; returns false on non-PICO hosts. */
    fun launchPicoSystemQrCenter(context: Context): Boolean {
        val launchIntent = context.packageManager.getLaunchIntentForPackage(PICO_QR_PACKAGE) ?: return false
        launchIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        return runCatching {
            context.startActivity(launchIntent)
            true
        }.getOrDefault(false)
    }
}
