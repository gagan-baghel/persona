package persona.feature.assistant

import android.content.res.Resources
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.contracts.Session
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.ConversationPin
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.FeedbackNotice
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.Haptic
import persona.core.designsystem.JToastState
import persona.core.designsystem.operationFeedback

/** Existing hub conversation mutations, with the page's optimistic state and feedback callbacks. */
internal class AssistantConversationMutations(
    private val management: AssistantManagement?,
    private val repository: AssistantRepository,
    private val scope: CoroutineScope,
    private val haptics: (Haptic) -> Unit,
    private val feedback: AppFeedback?,
    private val toast: JToastState,
    private val resources: Resources,
    private val onFailure: ((Exception) -> Unit)? = null,
) {
    private fun failed(error: Exception) {
        onFailure?.invoke(error)
        if (feedback?.failure(error) != true) toast.show(FeedbackNotice(
            operationFeedback(error).text.resolve(resources), style = FeedbackStyle.Error))
    }

    fun archive(session: Session, archivedWords: String, hide: () -> Unit, restore: () -> Unit) {
        val api = management ?: return
        hide()
        haptics(Haptic.Tap)
        scope.launch {
            var finishArchive: suspend (Boolean) -> Unit = {}
            val wrote = try {
                finishArchive = repository.beginConversationArchive(session.key, archived = true)
                api.archiveConversation(session.key)
                finishArchive(true)
                if (feedback?.notice(archivedWords, FeedbackStyle.Success) != true)
                    toast.show(FeedbackNotice(archivedWords, style = FeedbackStyle.Success))
                true
            } catch (cancelled: CancellationException) {
                withContext(NonCancellable) { finishArchive(false) }
                restore()
                throw cancelled
            } catch (error: Exception) {
                finishArchive(false)
                restore()
                failed(error)
                false
            }
            if (wrote) {
                assistantAttempt { repository.refresh() }
                if (repository.assistant.value.conversations.none { it.key == session.key && !it.archived }) {
                    restore()
                } else {
                    repository.assistant.first { snap ->
                        snap.conversations.none { it.key == session.key && !it.archived }
                    }
                    restore()
                }
            }
        }
    }

    private fun notifySuccess(message: String) {
        if (feedback?.notice(message, FeedbackStyle.Success) != true) {
            toast.show(FeedbackNotice(message, style = FeedbackStyle.Success))
        }
    }

    fun togglePin(session: Session, currentlyPinned: Boolean, currentPins: List<ConversationPin>) {
        val api = management ?: return
        val nextPins = if (currentlyPinned) {
            currentPins.filterNot { it.conversationId == session.sessionId }
        } else {
            listOf(ConversationPin(session.sessionId, session.machineId)) +
                currentPins.filterNot { it.conversationId == session.sessionId }
        }
        haptics(Haptic.Tap)
        scope.launch {
            var updatePins: suspend (List<ConversationPin>) -> Unit = {}
            try {
                updatePins = repository.conversationPinsUpdater()
                updatePins(nextPins)
                if (currentlyPinned) api.unpinConversation(session.key) else api.pinConversation(session.key)
                notifySuccess(resources.getString(
                    if (currentlyPinned) R.string.assistant_unpinned_notice else R.string.assistant_pinned_notice,
                ))
                assistantAttempt { repository.refresh() }
            } catch (cancelled: CancellationException) {
                withContext(NonCancellable) { updatePins(currentPins) }
                throw cancelled
            } catch (error: Exception) {
                updatePins(currentPins)
                assistantAttempt { repository.refresh() }
                failed(error)
            }
        }
    }

    fun setLeader(session: Session, leaders: List<String>) {
        val api = management ?: return
        val leader = session.sessionId in leaders
        scope.launch {
            try {
                if (leader) api.endDirection(session.key) else api.makeDirection(session.key)
                notifySuccess(resources.getString(
                    if (leader) R.string.assistant_ended_direction_notice else R.string.assistant_made_direction_notice,
                ))
                assistantAttempt { repository.refresh() }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                failed(error)
            }
        }
    }

    fun endDirectionAndPin(session: Session) {
        val api = management ?: return
        scope.launch {
            try {
                api.endDirectionAndPin(session.key)
                notifySuccess(resources.getString(R.string.assistant_converted_to_pin_notice))
                assistantAttempt { repository.refresh() }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                assistantAttempt { repository.refresh() }
                failed(error)
            }
        }
    }

    fun fileToDirection(session: Session, directionId: String, directionName: String?) {
        val api = management ?: return
        scope.launch {
            try {
                api.fileSessionToDirection(session.key, directionId)
                notifySuccess(
                    if (directionId.isBlank()) {
                        resources.getString(R.string.assistant_direction_removed_notice)
                    } else {
                        resources.getString(R.string.assistant_direction_filed_notice, directionName ?: directionId)
                    },
                )
                assistantAttempt { repository.refresh() }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                assistantAttempt { repository.refresh() }
                failed(error)
            }
        }
    }
}
