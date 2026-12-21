package persona.feature.assistant

import android.content.res.Resources
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import persona.core.contracts.ModelPick
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantConversations
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.AssistantSnapshot
import persona.core.designsystem.JNotice
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.operationFeedback
import persona.core.designsystem.pagePadding
import persona.core.designsystem.readinessAction
import persona.core.moduleapi.ComposerStarterAction
import persona.core.moduleapi.LocalStarterComposerSlot

/** Why opening an empty conversation for a starter action failed: coded setup reason or readable hub failure. */
internal suspend fun assistantStarterCallRefused(
    error: Exception,
    readinessOn: Boolean,
    readiness: MainReadiness,
    resources: Resources,
): String {
    val feedback = operationFeedback(error)
    if (feedback.action.readinessAction() != null && readinessOn) readiness.refresh()
    return feedback.text.resolve(resources).takeIf(String::isNotBlank)
        ?: resources.getString(R.string.assistant_open_conversation_failed)
}

/**
 * Opens an empty conversation (`prompt: ""`, no images) using the starter page's current picks (launcher, model,
 * effort, service tier, and `main: true` when [startsMain]). Does not send a first message. When [wanted] returns
 * false by the time the hub responds (for example after Cancel), the page stays put and reports nothing.
 */
internal suspend fun openStarterEmptyConversation(
    startsMain: Boolean,
    launcher: String?,
    model: String?,
    effort: String?,
    serviceTier: String?,
    fresh: NewChatStart?,
    shownManager: String,
    snapshot: AssistantSnapshot,
    submittedChoice: AssistantManagerChoice.Choice,
    conversations: AssistantConversations?,
    startConversation: suspend () -> SessionKey,
    startConversationWith: (suspend (String) -> SessionKey)?,
    startConversationPicked: (suspend (ModelPick) -> SessionKey)?,
    startConversationWithServiceTier: (suspend (ModelPick, String?) -> SessionKey)?,
    onClearStarterPicks: () -> Unit,
    onOpenConversation: (SessionKey) -> Unit,
    onFailure: suspend (Exception) -> String,
    onError: (String?) -> Unit,
    onRefreshAsync: () -> Unit,
    wanted: () -> Boolean,
): SessionKey? {
    onError(null)
    val target = try {
        when {
            launcher != null && startConversationWith != null -> {
                val picked = ModelPick(launcher, model, effort)
                val tier = serviceTier?.takeIf(String::isNotBlank)
                when {
                    tier != null && startConversationWithServiceTier != null ->
                        startConversationWithServiceTier(picked, tier)
                    (picked.model != null || picked.effort != null) && startConversationPicked != null ->
                        startConversationPicked(picked)
                    else -> startConversationWith(launcher)
                }
            }
            !startsMain -> fresh?.started ?: startConversation()
            conversations != null -> managerMainTarget(shownManager, snapshot, conversations::mainConversationOf)
            else -> startConversation()
        }
    } catch (cancelled: CancellationException) {
        throw cancelled
    } catch (error: Exception) {
        if (wanted() && AssistantManagerChoice.current.value == submittedChoice) {
            onError(onFailure(error))
        }
        return null
    }
    if (!wanted() || AssistantManagerChoice.current.value != submittedChoice) return null
    onClearStarterPicks()
    onError(null)
    onOpenConversation(target)
    onRefreshAsync()
    return target
}

/**
 * Queries [LocalStarterComposerSlot] for the new-conversation composer, draws any inline status banners or
 * start-failure notice directly above the composer, updates [onHeldChanged], and returns the trailing action
 * button (if any) to hand to the composer.
 */
@Composable
internal fun rememberAndRenderStarterSlot(
    activeStarter: Boolean,
    canStart: Boolean,
    assistantName: String,
    startsMain: Boolean,
    callError: String?,
    onDismissError: () -> Unit,
    onHeldChanged: (Boolean) -> Unit,
    openConversation: suspend (wanted: () -> Boolean) -> SessionKey?,
): ComposerStarterAction? {
    if (!activeStarter) {
        LaunchedEffect(Unit) { onHeldChanged(false) }
        return null
    }
    val contributions = LocalStarterComposerSlot.current.contributions(
        canStart = canStart,
        assistantName = assistantName,
        startsMain = startsMain,
        openConversation = openConversation,
    )
    val held = contributions.any { it.holdComposer }
    LaunchedEffect(held) { onHeldChanged(held) }
    DisposableEffect(Unit) { onDispose { onHeldChanged(false) } }

    val banners = contributions.mapNotNull { it.banner }
    if (banners.isNotEmpty() || callError != null) {
        Column {
            banners.forEach { banner ->
                Column(Modifier.padding(horizontal = pagePadding).padding(bottom = Tokens.Space.s)) {
                    banner()
                }
            }
            callError?.let { message ->
                JNotice(
                    text = message,
                    modifier = Modifier
                        .padding(horizontal = pagePadding)
                        .padding(bottom = Tokens.Space.s)
                        .testTag("starter-call-error"),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.assistant_close),
                    onAction = onDismissError,
                    inlineAction = true,
                )
            }
        }
    }
    return contributions.firstNotNullOfOrNull { it.action }
}
