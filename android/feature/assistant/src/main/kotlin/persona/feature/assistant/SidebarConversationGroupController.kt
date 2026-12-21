package persona.feature.assistant

import android.content.res.Resources
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.CONVERSATION_GROUPS_MAX
import persona.core.contracts.api.CONVERSATION_GROUP_TAGS_MAX
import persona.core.contracts.api.ConversationGroup
import persona.core.contracts.api.ConversationGroupAnswer
import persona.core.contracts.api.ConversationGroupConflictException
import persona.core.contracts.api.ConversationGroupNotFoundException
import persona.core.contracts.api.ConversationGroupUnconfirmedException
import persona.core.contracts.api.ConversationGroupsSetting
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackNotice
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.Haptic
import persona.core.designsystem.JToastState
import persona.core.designsystem.operationFeedback
import persona.core.domain.effectiveConversationGroups
import persona.core.domain.moveConversationGroupTo
import persona.core.domain.movedConversationGroupTags
import persona.core.domain.nextConversationGroupColor
import persona.core.domain.renamedConversationGroupTags

/**
 * Coordinates sidebar conversation group mutations (#25988, aligned with web `conversation-groups-save.ts`):
 * - Keeps optimistic previews strictly in display state (`previewGroups` / `previewTags`), scoped to
 *   `previewManagerId` so manager switches never leak previews or pollute `RealAssistantRepository` before confirmation.
 * - Serializes writes under [lock] and re-reads the live [AssistantSnapshot] inside the lock so consecutive edits
 *   always compute `expected_conversation_groups` against the latest confirmed snapshot for the original manager.
 * - Requires both an acknowledged hub reply and a confirmed post-write `repository.refresh()` matching the target
 *   state before offering Undo on Ungroup or migrating per-device fold keys on Rename.
 */
@Stable
internal class SidebarConversationGroupController(
    private val management: AssistantManagement?,
    private val repository: AssistantRepository,
    private val scope: CoroutineScope,
    private val resources: Resources,
    private val haptics: (Haptic) -> Unit,
    private val feedback: AppFeedback?,
    private val toast: JToastState,
    private val onRenameFold: (from: String, to: String) -> Unit = { _, _ -> },
    private val onFailure: ((String) -> Unit)? = null,
) {
    private val lock = Mutex()

    /** Manager identity owning the active display preview; prevents cross-manager leakage. */
    var previewManagerId: String? by mutableStateOf(null)
        private set

    /** Optimistic ordered groups while a group write is in flight; null when idle. */
    var previewGroups: List<ConversationGroup>? by mutableStateOf(null)
        private set

    /** Optimistic per-chat tags while a move/rename write is in flight. */
    var previewTags: Map<SessionKey, List<String>> by mutableStateOf(emptyMap())
        private set

    var busy: Boolean by mutableStateOf(false)
        private set

    /** Applies any in-flight optimistic group list and chat tag overrides onto [snapshot] for its owning manager only. */
    fun applyPreview(snapshot: AssistantSnapshot): AssistantSnapshot {
        if (previewManagerId != snapshot.managerId) return snapshot
        val nextGroups = previewGroups
        val nextTags = previewTags
        if (nextGroups == null && nextTags.isEmpty()) return snapshot
        return snapshot.copy(
            conversationGroups = nextGroups?.let { ConversationGroupsSetting(it, supported = true) }
                ?: snapshot.conversationGroups,
            conversations = if (nextTags.isEmpty()) {
                snapshot.conversations
            } else {
                snapshot.conversations.map { session ->
                    nextTags[session.key]?.let { session.copy(tags = it) } ?: session
                }
            },
        )
    }

    private fun clearPreview() {
        previewManagerId = null
        previewGroups = null
        previewTags = emptyMap()
    }

    private fun currentExpected(snapshot: AssistantSnapshot): List<ConversationGroup> =
        effectiveConversationGroups(
            setting = snapshot.conversationGroups,
            tagFilters = snapshot.conversationTagFilters,
            conditional = snapshot.conversationGroupsConditional,
        )

    private fun showNotice(message: String, action: FeedbackAction? = null, style: FeedbackStyle = FeedbackStyle.Info) {
        val sent = if (action != null) {
            feedback?.notice(message, action) == true
        } else {
            feedback?.notice(message, style) == true
        }
        if (!sent) {
            toast.show(FeedbackNotice(message, action = action, style = style))
        }
    }

    private fun reportText(text: String) {
        onFailure?.invoke(text)
        showNotice(text, style = FeedbackStyle.Error)
    }

    private fun reportLimit(detail: String, isMove: Boolean) {
        val text = resources.getString(
            if (isMove) R.string.assistant_group_move_failed else R.string.assistant_group_save_failed,
            detail,
        )
        reportText(text)
    }

    private fun reportUnconfirmed() {
        reportText(resources.getString(R.string.assistant_group_unconfirmed))
    }

    private fun reportError(error: Exception, isMove: Boolean) {
        val text = when (error) {
            is ConversationGroupUnconfirmedException ->
                resources.getString(R.string.assistant_group_unconfirmed)
            is ConversationGroupConflictException -> {
                val detail = error.message?.takeIf(String::isNotBlank)
                    ?: resources.getString(R.string.assistant_group_name_taken)
                resources.getString(
                    if (isMove) R.string.assistant_group_move_failed else R.string.assistant_group_save_failed,
                    detail,
                )
            }
            is ConversationGroupNotFoundException -> {
                val detail = error.message?.takeIf(String::isNotBlank)
                    ?: resources.getString(R.string.assistant_group_not_found)
                resources.getString(
                    if (isMove) R.string.assistant_group_move_failed else R.string.assistant_group_save_failed,
                    detail,
                )
            }
            else -> {
                val detail = operationFeedback(error).text.resolve(resources)
                resources.getString(
                    if (isMove) R.string.assistant_group_move_failed else R.string.assistant_group_save_failed,
                    detail,
                )
            }
        }
        reportText(text)
    }

    private suspend fun refreshAuthoritative(): Boolean = try {
        repository.refresh()
        true
    } catch (cancelled: CancellationException) {
        throw cancelled
    } catch (_: Exception) {
        false
    }

    private fun matchesConfirmed(
        originManagerId: String,
        expectedGroups: List<ConversationGroup>,
        requireExplicitList: Boolean,
        expectedTags: Map<SessionKey, List<String>> = emptyMap(),
        extraCheck: (AssistantSnapshot) -> Boolean = { true },
    ): Boolean {
        val after = repository.assistant.value
        if (after.managerId != originManagerId || !after.conversationGroupsConditional) return false
        if (requireExplicitList && after.conversationGroups.entries == null) return false
        if (currentExpected(after) != expectedGroups) return false
        for ((key, tags) in expectedTags) {
            val row = after.conversations.firstOrNull { it.key == key } ?: return false
            if (row.tags.orEmpty() != tags) return false
        }
        return extraCheck(after)
    }

    /** Moves [session] into [destination] (or removes it from its group when [destination] is blank). */
    fun moveChatToGroup(session: Session, destination: String, color: String? = null) {
        val api = management ?: return
        val originManagerId = repository.assistant.value.managerId
        val target = destination.trim()
        haptics(Haptic.Tap)
        scope.launch {
            lock.withLock {
                val live = repository.assistant.value
                if (live.managerId != originManagerId || !live.conversationGroupsConditional) return@withLock
                val expected = currentExpected(live)
                val liveSession = live.conversations.firstOrNull { it.key == session.key } ?: session
                val isNew = target.isNotEmpty() && expected.none { it.tag == target }
                if (isNew && expected.size >= CONVERSATION_GROUPS_MAX) {
                    reportLimit(resources.getString(R.string.assistant_group_too_many, CONVERSATION_GROUPS_MAX), isMove = true)
                    return@withLock
                }
                val nextTags = movedConversationGroupTags(liveSession.tags, expected, target)
                if (nextTags == null) {
                    reportLimit(
                        resources.getString(R.string.assistant_group_tags_too_many, CONVERSATION_GROUP_TAGS_MAX),
                        isMove = true,
                    )
                    return@withLock
                }
                val chosenColor = color?.takeIf(String::isNotBlank) ?: nextConversationGroupColor(expected)
                val optimisticGroups = if (isNew) expected + ConversationGroup(target, chosenColor) else expected
                val expectedTagMap = mapOf(liveSession.key to nextTags)
                busy = true
                previewManagerId = originManagerId
                if (isNew) previewGroups = optimisticGroups
                previewTags = expectedTagMap
                var failure: Exception? = null
                var mayHaveCommitted = false
                try {
                    try {
                        val answer: ConversationGroupAnswer = api.setConversationGroup(
                            session = liveSession.key,
                            group = target,
                            color = if (isNew) chosenColor else null,
                            expected = expected,
                        )
                        mayHaveCommitted = answer.ok
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        failure = error
                        mayHaveCommitted = error is ConversationGroupUnconfirmedException
                    }
                    val refreshed = refreshAuthoritative()
                    val confirmed = mayHaveCommitted && refreshed && matchesConfirmed(
                        originManagerId = originManagerId,
                        expectedGroups = optimisticGroups,
                        requireExplicitList = isNew,
                        expectedTags = expectedTagMap,
                    )
                    if (!confirmed) {
                        if (failure != null && !mayHaveCommitted) {
                            reportError(failure, isMove = true)
                        } else {
                            reportUnconfirmed()
                        }
                    }
                } catch (cancelled: CancellationException) {
                    withContext(NonCancellable) { clearPreview() }
                    throw cancelled
                } finally {
                    clearPreview()
                    busy = false
                }
            }
        }
    }

    /** Reorders [tag] to [targetIndex] in the ordered group list. */
    fun moveGroup(tag: String, targetIndex: Int) {
        val originManagerId = repository.assistant.value.managerId
        runListMutation(
            originManagerId = originManagerId,
            computeNext = { expected ->
                val next = moveConversationGroupTo(expected, tag, targetIndex)
                if (next == expected) null else next
            },
        )
    }

    /** Updates [tag]'s color immediately. */
    fun recolorGroup(tag: String, color: String) {
        val originManagerId = repository.assistant.value.managerId
        runListMutation(
            originManagerId = originManagerId,
            computeNext = { expected ->
                val next = expected.map { if (it.tag == tag) it.copy(color = color) else it }
                if (next == expected) null else next
            },
        )
    }

    /**
     * Removes [tag] from the group list (chats keep their tag). Shows an Undo toast ONLY after both the hub write
     * and a fresh `repository.refresh()` confirm the post-ungroup list for the original manager.
     */
    fun ungroup(tag: String) {
        val originManagerId = repository.assistant.value.managerId
        runListMutation(
            originManagerId = originManagerId,
            computeNext = { expected ->
                val next = expected.filterNot { it.tag == tag }
                if (next.size == expected.size) null else next
            },
            onConfirmed = { previousExpected, confirmedNext ->
                val undo = FeedbackAction(resources.getString(R.string.assistant_group_undo)) {
                    undoUngroup(
                        originManagerId = originManagerId,
                        postUngroupExpected = confirmedNext,
                        restoreGroups = previousExpected,
                    )
                }
                showNotice(
                    message = resources.getString(R.string.assistant_group_ungrouped, tag),
                    action = undo,
                    style = FeedbackStyle.Info,
                )
            },
        )
    }

    private fun undoUngroup(
        originManagerId: String,
        postUngroupExpected: List<ConversationGroup>,
        restoreGroups: List<ConversationGroup>,
    ) {
        runListMutation(
            originManagerId = originManagerId,
            computeNext = { liveExpected ->
                if (liveExpected != postUngroupExpected) null else restoreGroups
            },
        )
    }

    private fun runListMutation(
        originManagerId: String,
        computeNext: (expected: List<ConversationGroup>) -> List<ConversationGroup>?,
        onConfirmed: ((expected: List<ConversationGroup>, next: List<ConversationGroup>) -> Unit)? = null,
    ) {
        val api = management ?: return
        haptics(Haptic.Tap)
        scope.launch {
            lock.withLock {
                val live = repository.assistant.value
                if (live.managerId != originManagerId || !live.conversationGroupsConditional) return@withLock
                val expected = currentExpected(live)
                val next = computeNext(expected) ?: return@withLock
                busy = true
                previewManagerId = originManagerId
                previewGroups = next
                var failure: Exception? = null
                var mayHaveCommitted = false
                try {
                    try {
                        val answer = api.saveConversationGroups(groups = next, expected = expected)
                        mayHaveCommitted = answer.ok
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        failure = error
                        mayHaveCommitted = error is ConversationGroupUnconfirmedException
                    }
                    val refreshed = refreshAuthoritative()
                    val confirmed = mayHaveCommitted && refreshed && matchesConfirmed(
                        originManagerId = originManagerId,
                        expectedGroups = next,
                        requireExplicitList = true,
                    )
                    if (confirmed) {
                        onConfirmed?.invoke(expected, next)
                    } else if (failure != null && !mayHaveCommitted) {
                        reportError(failure, isMove = false)
                    } else {
                        reportUnconfirmed()
                    }
                } catch (cancelled: CancellationException) {
                    withContext(NonCancellable) { clearPreview() }
                    throw cancelled
                } finally {
                    clearPreview()
                    busy = false
                }
            }
        }
    }

    /**
     * Renames [from] to [to] across the group list, tag filters, and every chat.
     * Per-device fold preference migration ([onRenameFold] + [onConfirmedRename]) runs ONLY after both hub write
     * and fresh `repository.refresh()` confirm the rename on the original manager.
     */
    fun renameGroup(
        from: String,
        to: String,
        onConfirmedRename: ((from: String, to: String) -> Unit)? = null,
    ) {
        val api = management ?: return
        val originManagerId = repository.assistant.value.managerId
        val trimmedTo = to.trim()
        if (trimmedTo.isEmpty() || trimmedTo == from) return
        haptics(Haptic.Tap)
        scope.launch {
            lock.withLock {
                val live = repository.assistant.value
                if (live.managerId != originManagerId || !live.conversationGroupsConditional) return@withLock
                val expected = currentExpected(live)
                if (expected.none { it.tag == from }) return@withLock
                val optimisticGroups = expected.map { if (it.tag == from) it.copy(tag = trimmedTo) else it }
                val optimisticTags = buildMap {
                    for (chat in live.conversations) {
                        renamedConversationGroupTags(chat.tags, from, trimmedTo)?.let { put(chat.key, it) }
                    }
                }
                busy = true
                previewManagerId = originManagerId
                previewGroups = optimisticGroups
                previewTags = optimisticTags
                var failure: Exception? = null
                var mayHaveCommitted = false
                try {
                    try {
                        val answer = api.renameConversationGroup(from = from, to = trimmedTo, expected = expected)
                        mayHaveCommitted = answer.ok
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        failure = error
                        mayHaveCommitted = error is ConversationGroupUnconfirmedException
                    }
                    val refreshed = refreshAuthoritative()
                    val confirmed = mayHaveCommitted && refreshed && matchesConfirmed(
                        originManagerId = originManagerId,
                        expectedGroups = optimisticGroups,
                        requireExplicitList = true,
                        expectedTags = optimisticTags,
                        extraCheck = { after -> after.conversations.none { it.tags?.contains(from) == true } },
                    )
                    if (confirmed) {
                        onRenameFold(from, trimmedTo)
                        onConfirmedRename?.invoke(from, trimmedTo)
                    } else if (failure != null && !mayHaveCommitted) {
                        reportError(failure, isMove = false)
                    } else {
                        reportUnconfirmed()
                    }
                } catch (cancelled: CancellationException) {
                    withContext(NonCancellable) { clearPreview() }
                    throw cancelled
                } finally {
                    clearPreview()
                    busy = false
                }
            }
        }
    }
}

@Composable
internal fun rememberSidebarConversationGroupController(
    management: AssistantManagement?,
    repository: AssistantRepository,
    scope: CoroutineScope,
    resources: Resources,
    haptics: (Haptic) -> Unit,
    feedback: AppFeedback?,
    toast: JToastState,
    onRenameFold: (from: String, to: String) -> Unit = { _, _ -> },
    onFailure: ((String) -> Unit)? = null,
): SidebarConversationGroupController = remember(management, repository, scope, resources, haptics, feedback, toast) {
    SidebarConversationGroupController(
        management = management,
        repository = repository,
        scope = scope,
        resources = resources,
        haptics = haptics,
        feedback = feedback,
        toast = toast,
        onRenameFold = onRenameFold,
        onFailure = onFailure,
    )
}
