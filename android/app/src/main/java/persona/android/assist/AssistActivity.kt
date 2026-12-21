package persona.android.assist

import android.app.KeyguardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.view.View
import android.view.Window
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.launch
import persona.core.designsystem.AppLanguages
import persona.platform.phonetools.control.AssistOverlayHandoverBus

/**
 * Fallback entry point for launchers and OEM paths that dispatch `android.intent.action.ASSIST`
 * directly rather than binding a [android.service.voice.VoiceInteractionSession]. Renders the
 * same transparent bottom floating overlay card over the previous app.
 *
 * Security: because this Activity is exported for `ACTION_ASSIST`, caller-supplied Intent extras
 * are never trusted or converted into `<persona-context>`; only system `VoiceInteractionSession`
 * callbacks provide page context.
 *
 * Like the session, it steps aside in place during a fullscreen phone control handover
 * ([AssistOverlayHandoverBus]) and comes back with its draft when the person hands back.
 */
class AssistActivity : ComponentActivity() {
    override fun attachBaseContext(base: Context) = super.attachBaseContext(AppLanguages.wrap(base))

    private lateinit var bridge: AssistHubBridge
    private lateinit var controller: AssistOverlayController

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        configureOverlayWindow(window)

        bridge = AssistHubBridge(
            context = this,
            scope = lifecycleScope,
            onSnapshot = { snapshot -> controller.onHubUpdate(snapshot) },
            onModelChoice = { choice -> controller.onModelChoiceUpdated(choice) },
            onSelection = { selection -> controller.onSelectionUpdated(selection) },
            onRecentModels = { recent -> controller.onRecentModelsUpdated(recent) },
        )
        controller = createOverlayController(
            uiContext = this,
            scope = lifecycleScope,
            bridge = bridge,
            launchFullApp = { targetSession ->
                val _ = runCatching { startActivity(assistMainIntent(this, targetSession)) }
            },
            dismiss = { finish() },
        )

        val locked = isDeviceLocked(this)
        if (!locked) {
            bridge.start()
        }
        controller.beginSession(supportsScreenshot = false, deviceLocked = locked)

        setContent {
            val ui by controller.state.collectAsState()
            BackHandler {
                if (ui.modelPickerOpen) {
                    controller.closeModelPicker()
                } else {
                    controller.endSession()
                    finish()
                }
            }
            AssistOverlayEnvironment(
                onOpenExternalUri = ::openExternalUri,
                cardsHost = ui.cardsHost,
                visualSettings = ui.visualSettings,
                onOpenInApp = controller::openInPersona,
            ) {
                AssistOverlaySheet(
                    ui = ui,
                    onDraftChange = controller::updateDraftText,
                    onDictationHeard = controller::appendDictation,
                    onNotice = controller::showNotice,
                    onAttachScreen = controller::attachCurrentScreen,
                    onRemoveScreen = controller::removeAttachedScreen,
                    onOpenAssistantSettings = {
                        openSystemAssistSettings(this@AssistActivity)
                        controller.endSession()
                        finish()
                    },
                    onToggleModelPicker = controller::toggleModelPicker,
                    onCloseModelPicker = controller::closeModelPicker,
                    onRefreshModels = controller::refreshModelCatalog,
                    onSelectMainConversation = controller::selectMainConversation,
                    onSelectExistingConversation = controller::selectExistingConversation,
                    onSelectNewConversation = controller::selectNewConversation,
                    onSelectDefaultModel = controller::selectDefaultModel,
                    onSelectModel = controller::selectModel,
                    onSelectModelKeepOpen = controller::selectModelKeepingPickerOpen,
                    onSelectModelEffort = controller::selectModelEffort,
                    onRetryWithDefaultMain = controller::retryWithDefaultMain,
                    onUnlock = ::requestUnlock,
                    onSend = controller::send,
                    onOpenInPersona = controller::openInPersona,
                    onDismiss = {
                        controller.endSession()
                        finish()
                    },
                )
            }
        }
    }

    override fun onPostCreate(savedInstanceState: Bundle?) {
        super.onPostCreate(savedInstanceState)
        followAssistHandover(this, window, findViewById(android.R.id.content))
    }

    override fun onDestroy() {
        if (::controller.isInitialized) controller.endSession()
        if (::bridge.isInitialized) bridge.stop()
        super.onDestroy()
    }

    private fun requestUnlock() {
        val km = getSystemService(KeyguardManager::class.java)
        if (km != null && (km.isKeyguardLocked || km.isDeviceLocked)) {
            val _ = runCatching {
                km.requestDismissKeyguard(
                    this,
                    object : KeyguardManager.KeyguardDismissCallback() {
                        override fun onDismissSucceeded() {
                            bridge.start()
                            controller.onDeviceUnlocked()
                        }
                    },
                )
                return
            }
        }
        controller.openInPersona()
    }

    private fun openExternalUri(uri: String) {
        val target = Intent(Intent.ACTION_VIEW, Uri.parse(uri)).apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        val _ = runCatching { startActivity(target) }
        controller.endSession()
        finish()
    }
}

/**
 * Hides [root] and lets touches through [window] while a fullscreen phone control handover holds
 * [AssistOverlayHandoverBus], and restores them when it is released, for as long as [owner] lives.
 */
internal fun followAssistHandover(owner: LifecycleOwner, window: Window?, root: View?) {
    val _ = owner.lifecycleScope.launch {
        AssistOverlayHandoverBus.suspendedForFullscreen.collect { suspended ->
            applyAssistWindowSuspension(window, root, suspended)
        }
    }
}

