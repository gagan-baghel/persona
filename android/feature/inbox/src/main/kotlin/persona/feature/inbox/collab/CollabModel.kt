package persona.feature.inbox.collab

import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.util.UUID
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.api.DraftKey
import persona.core.contracts.api.CollabCreate
import persona.core.contracts.generated.*
import persona.core.hub.HubFailure

/** Each navigation entry owns a main-thread model. Only a visible entry consumes hints or reports reads. */
internal class CollabModel(
    val workspace: CollabWorkspace,
    private val group: GroupID?,
    private val saved: SavedStateHandle,
) : ViewModel() {
    private val api = workspace.api
    private val key = DraftKey.Collab(workspace.pairing, workspace.storage, workspace.manager, group)
    private val journal = CollabDraftJournal(workspace.drafts, key, saved)
    private val draft get() = journal.current
    private val pending get() = draft.pending
    private fun restoredState() = CollabState(
        draft = draft.text, selected = draft.selected, topic = draft.topic.takeIf { pending == null },
        awaitingReceipt = pending != null,
        created = saved.get<String>("created")?.let(::GroupID),
        actionProblem = when {
            pending != null -> CollabProblem.SendUnknown
            draft.creating -> CollabProblem.CreateUnknown
            else -> null
        },
    )
    private val mutable = MutableStateFlow(restoredState())
    val state = mutable.asStateFlow()
    private var saveJob: Job? = null
    private var readJob: Job? = null
    private val refreshes = Channel<Unit>(Channel.CONFLATED)
    private val reads = Channel<Unit>(Channel.CONFLATED)
    private var seen = 0L
    private var reported = 0L
    private var visible = false
    private var checkAccess = true
    private var revision = 0L
    private var readMore = false
    private var proposedRoundtable: Pair<List<GroupMember>, RunPolicy>? = null

    /** Re-entering also covers pushes missed while the view was stopped. */
    suspend fun observe() {
        workspace.compatibility.collectLatest { access ->
            if (!workspace.isCurrent()) return@collectLatest
            val blocked = access.collabRestriction()
            if (blocked == null) observeAdmitted()
            else {
                // The socket retains its verdict after disconnect. Keep the draft until access returns.
                revision++
                mutable.update { it.withoutAccess(blocked) }
            }
        }
    }

    private fun CollabState.withoutAccess(reason: CollabProblem) = copy(
        settings = null, source = null, groups = emptyList(), nextCursor = null, detail = null,
        loading = false, problem = reason, verifyingSource = false,
    )

    private suspend fun observeAdmitted() = coroutineScope {
        if (!workspace.isCurrent()) return@coroutineScope
        visible = true
        try {
            launch(start = CoroutineStart.UNDISPATCHED) {
                workspace.events.collect { event ->
                    val hint = workspace.invalidation(event, group) ?: return@collect
                    if (hint == Invalidation.Access) {
                        // A provider can be removed or replaced. Never send through the last discovery during this read.
                        revision++
                        mutable.update { it.copy(source = null, loading = true) }
                    }
                    invalidate(hint == Invalidation.Access)
                }
            }
            if (group != null) launch {
                for (signal in reads) reportRead(group, seen)
            }
            refresh()
            for (signal in refreshes) {
                if (!workspace.isCurrent()) break
                if (state.value.action == null) {
                    readJob = launch { reload() }
                    readJob?.join()
                }
                // Collapse a burst without cancelling a useful in-flight read on every hint.
                delay(250)
            }
        } finally {
            visible = false
            saveDraft()
        }
    }

    private fun invalidate(access: Boolean) {
        if (access) mutable.update { it.copy(verifyingSource = true) }
        checkAccess = checkAccess || access
        refreshes.trySend(Unit)
    }

    fun refresh() = invalidate(true)

    private suspend fun saveDraft(claim: Boolean = false): Boolean {
        try {
            val saved = journal.flush(claim)
            val error = if (saved) null else CollabProblem.DraftChanged
            if (state.value.draftError != error) mutable.update { it.copy(draftError = error) }
            return saved
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            mutable.update { it.copy(draftError = CollabProblem.DraftStorage, actionProblem = CollabProblem.DraftStorage) }
            return false
        }
    }

    fun useSavedDraft() {
        if (state.value.draftError != CollabProblem.DraftChanged || state.value.action != null || !workspace.isCurrent()) return
        revision++
        saveJob?.cancel()
        readJob?.cancel()
        proposedRoundtable = null
        journal.useSavedVersion()
        mutable.value = CollabState()
        refresh()
    }

    private fun saveAfterEdit() {
        if (workspace.drafts == null) return
        saveJob?.cancel()
        saveJob = viewModelScope.launch { delay(250); saveDraft() }
    }

    fun more() {
        if (group != null || state.value.nextCursor.isNullOrBlank() || state.value.loading) return
        readMore = true
        invalidate(false)
    }

    private suspend fun reload() {
        if (!journal.loaded) {
            try {
                journal.restore()
                if (!workspace.isCurrent()) return
                mutable.value = restoredState()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                mutable.update { it.copy(loading = false, problem = CollabProblem.DraftStorage) }
                return
            }
        }
        val start = revision
        val previous = state.value
        val discover = checkAccess || previous.verifyingSource || !previous.ready
        val cursor = if (readMore && !discover) previous.nextCursor else null
        checkAccess = false
        readMore = false
        mutable.update { it.copy(loading = true) }
        var readingSetting = discover
        fun current() = workspace.isCurrent() && start == revision
        try {
            val settings = if (discover) api.settings() else requireNotNull(previous.settings)
            readingSetting = false
            if (!current()) return
            val source = when {
                !settings.enabled -> null
                !discover -> previous.source
                else -> firstParty()
            }
            if (!current()) return
            mutable.update { it.copy(verifyingSource = checkAccess, settings = settings, source = source) }
            if (source == null) {
                val problem = if (settings.enabled) CollabProblem.WrongSource else null
                mutable.update { it.copy(settings = settings, source = null, groups = emptyList(), nextCursor = null,
                    detail = null, loading = false, problem = problem) }
                return
            }
            if (group == null) {
                val rows = linkedMapOf<String, ExtensionMessagingConversation>()
                if (cursor != null) previous.groups.forEach { rows[it.id] = it }
                val cursors = mutableSetOf<String>()
                var next = cursor
                do {
                    next?.let { cursors.add(it) }
                    val page = api.conversations(next)
                    if (!current()) return
                    page.conversations.forEach { rows[it.id] = it }
                    next = page.nextCursor?.takeIf { it.isNotBlank() && it !in cursors }
                } while (cursor == null && rows.size < previous.groups.size && next != null && cursors.size < previous.groups.size)
                mutable.update { it.copy(groups = rows.values.toList(), nextCursor = next, loading = false, problem = null,
                    actionProblem = if (draft.creating) CollabProblem.CreateUnknown else it.actionProblem) }
            } else {
                val detail = api.detail(group)
                if (!current()) return
                val sent = pending?.let { message -> detail.messages.any { it.echoes(message) } } == true
                if (sent) clearDraft()
                // A settings push may have invalidated this read while the acknowledgement was saved.
                if (!current()) return
                mutable.update { it.copy(settings = settings, source = source, detail = detail,
                    loading = false, problem = null, stored = false) }
                if (discover && seen > reported) read(seen)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (!current()) return
            val problem = error.collabProblem(readingSetting)
            val withdrawn = problem in listOf(CollabProblem.Unsupported, CollabProblem.NoAccess, CollabProblem.Gone, CollabProblem.Disabled)
            mutable.update {
                if (withdrawn || problem.requiresUpdate) it.withoutAccess(problem)
                else it.copy(loading = false, problem = problem, source = if (discover) null else it.source)
            }
        }
    }

    private suspend fun firstParty() =
        api.sources().sources.singleOrNull { it.id == Source }?.takeIf { it.extension == Source }

    /** Writes never wait behind a list read. No snapshot captured before a write can overwrite its result. */
    private fun write(action: CollabAction, block: suspend () -> Unit) {
        if (!workspace.isCurrent() || state.value.action != null || workspace.compatibility.value.collabRestriction() != null) return
        val retrying = pending != null
        revision++
        readJob?.cancel()
        mutable.update { it.copy(action = action, actionProblem = null, loading = false, stored = false) }
        viewModelScope.launch {
            try {
                block()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (!workspace.isCurrent()) return@launch
                val failure = error as? HubFailure
                val uncertain = failure?.status == null || failure.status == 408 || (failure.status ?: 0) >= 500
                val problem = when {
                    action == CollabAction.Create && uncertain -> CollabProblem.CreateUnknown
                    action == CollabAction.Send && pending != null && (uncertain || retrying) -> CollabProblem.SendUnknown
                    else -> error.collabProblem()
                }
                if (action == CollabAction.Create && !uncertain) journal.current = draft.copy(creating = false)
                if (action == CollabAction.Send && !uncertain && !retrying) {
                    journal.current = draft.copy(pending = null)
                }
                mutable.update { it.copy(actionProblem = problem,
                    loading = problem == CollabProblem.CreateUnknown || problem == CollabProblem.SendUnknown) }
            } finally {
                saveDraft()
                if (workspace.isCurrent()) {
                    mutable.update { it.copy(action = null, awaitingReceipt = pending != null,
                        topic = it.topic.takeIf { pending == null }) }
                    invalidate(action == CollabAction.Setting || state.value.actionProblem != null || state.value.verifyingSource)
                }
            }
        }
    }

    fun setEnabled(enabled: Boolean) {
        val setting = state.value.settings ?: return
        if (!setting.writable || setting.enabled == enabled || state.value.verifyingSource) return
        val unresolved = draft.creating
        if (unresolved && !enabled) return
        write(CollabAction.Setting) {
            val next = api.setEnabled(enabled)
            if (workspace.isCurrent()) mutable.update {
                it.copy(settings = next, source = null, groups = emptyList(), nextCursor = null, loading = true,
                    actionProblem = CollabProblem.CreateUnknown.takeIf { unresolved })
            }
        }
    }

    fun create(input: CollabCreate) {
        if (!state.value.writable || state.value.created != null || draft.creating || state.value.draftError == CollabProblem.DraftChanged) return
        write(CollabAction.Create) {
            journal.current = draft.copy(creating = true)
            if (!saveDraft(claim = true)) { journal.current = draft.copy(creating = false); return@write }
            if (!workspace.isCurrent() || state.value.verifyingSource) {
                journal.current = draft.copy(creating = false)
                return@write
            }
            val result = api.create(input)
            if (!workspace.isCurrent()) return@write
            journal.current = draft.copy(creating = false)
            saved["created"] = result.group.id.raw
            mutable.update { it.copy(created = result.group.id) }
        }
    }

    fun opened() {
        saved.remove<String>("created")
        mutable.update { it.copy(created = null) }
    }

    /** Only after returning to the refreshed list may the user explicitly try a new creation. */
    fun acknowledgeCreation() {
        if (state.value.loading || state.value.problem != null || state.value.action != null || !state.value.ready ||
            state.value.actionProblem != CollabProblem.CreateUnknown) return
        journal.current = draft.copy(creating = false)
        saveAfterEdit()
        mutable.update { it.copy(actionProblem = null) }
    }

    fun edit(text: String, members: List<ParticipantID> = state.value.selected) {
        if (state.value.action == CollabAction.Send || (state.value.draft == text && state.value.selected == members)) return
        if (text.codePointCount(0, text.length) > 20_000) {
            mutable.update { it.copy(actionProblem = CollabProblem.TooLong) }
            return
        }
        val distinct = members.distinct()
        val observed = state.value.mentionable.associate { it.participantId.raw to it.binding }
        val bindings = distinct.mapNotNull { id ->
            (draft.bindings[id.raw] ?: observed[id.raw])?.let { id.raw to it }
        }.toMap()
        journal.current = draft.copy(text = text, selected = distinct, bindings = bindings, pending = null)
        saveAfterEdit()
        mutable.update { it.copy(draft = text, selected = distinct, awaitingReceipt = false,
            actionProblem = null, stored = false, extraMentions = emptyList()) }
    }

    fun toggle(id: ParticipantID) {
        val current = state.value
        if (id in current.selected) edit(current.draft, current.selected - id)
        else if (current.mentionable.any { it.participantId == id }) edit(current.draft, current.selected + id)
    }

    private suspend fun clearDraft() {
        journal.current = CollabDraft(topic = draft.topic)
        mutable.update { it.copy(draft = "", selected = emptyList(), awaitingReceipt = false,
            actionProblem = null, extraMentions = emptyList()) }
        saveDraft()
    }

    fun reviewRecipients(accept: Boolean) {
        val current = state.value
        if (accept && current.extraMentions.isNotEmpty()) {
            // The confirmation describes a particular set of endpoints, not just reusable seat ids.
            if (!current.writable || !current.mentionable.containsAll(current.extraMentions)) {
                mutable.update { it.copy(extraMentions = emptyList(), actionProblem = CollabProblem.MembershipChanged) }
                return
            }
            edit(current.draft, current.selected + current.extraMentions.map { it.participantId })
        }
        mutable.update { it.copy(extraMentions = emptyList()) }
    }

    private fun GroupMessage.echoes(message: ExtensionMessagingOutgoing) =
        senderId.raw == "owner" && senderKind == ParticipantKind.Human && clientId?.raw == message.clientId

    fun send() {
        val current = state.value
        if (group == null || !current.canSend || current.draft.isBlank() || current.detail == null) return
        if (current.loading && current.actionProblem == CollabProblem.SendUnknown) return
        if (current.selected.isNotEmpty() && "mentions" !in current.source?.capabilities.orEmpty()) {
            mutable.update { it.copy(actionProblem = CollabProblem.MembershipChanged) }
            return
        }
        val byId = current.mentionable.associateBy { it.participantId }
        val targets = current.selected.map { id ->
            val member = byId[id] ?: run {
                mutable.update { it.copy(actionProblem = CollabProblem.MembershipChanged) }
                return
            }
            ExtensionMessagingMention(id.raw, member.displayName)
        }
        // Keep recipients visible on clients which render just the text. The separate ids drive scheduling.
        val body = current.draft.trim()
        val typed = body.mentionTokens()
        val prefix = targets.mapNotNull { target ->
            val id = target.userId
            if (id in typed || id.any(Char::isWhitespace) || "@$id".mentionTokens() != setOf(id) ||
                current.additionalRecipients(setOf(id)).isNotEmpty()) null else "@$id"
        }
        val message = pending ?: ExtensionMessagingOutgoing(
            clientId = UUID.randomUUID().toString(),
            text = (prefix + body).joinToString(" "),
            mentions = targets.takeIf { it.isNotEmpty() },
        )
        if (message.text.codePointCount(0, message.text.length) > 20_000) {
            mutable.update { it.copy(actionProblem = CollabProblem.TooLong) }
            return
        }
        write(CollabAction.Send) {
            // Member updates can replace a seat without a membership push. Check the actual endpoints, not just ids.
            if (targets.isNotEmpty() || typed.isNotEmpty() || pending != null) {
                val fresh = api.detail(group)
                if (!workspace.isCurrent()) return@write
                mutable.update { it.copy(detail = fresh) }
                if (fresh.messages.any { it.echoes(message) }) {
                    clearDraft()
                    return@write
                }
                val extras = state.value.additionalRecipients(message.text.mentionTokens())
                if (extras.isNotEmpty()) {
                    mutable.update { it.copy(extraMentions = extras) }
                    return@write
                }
                val available = state.value.mentionable.associateBy { it.participantId.raw }
                if (targets.any { available[it.userId]?.binding == null || available[it.userId]?.binding != draft.bindings[it.userId] }) {
                    mutable.update { it.copy(actionProblem = CollabProblem.MembershipChanged) }
                    return@write
                }
            }
            // An extension can acquire the same source id while the screen is open.
            val provider = firstParty()
            if (state.value.source == null || state.value.verifyingSource || !workspace.isCurrent()) return@write
            if (provider == null || !provider.allowsSend || (targets.isNotEmpty() && "mentions" !in provider.capabilities.orEmpty())) {
                val issue = if (provider == null) CollabProblem.WrongSource else CollabProblem.NoAccess
                mutable.update { it.copy(source = provider, actionProblem = issue) }
                return@write
            }
            val before = draft
            journal.current = draft.copy(pending = message)
            if (!saveDraft(claim = true)) { journal.current = before; return@write }
            if (!workspace.isCurrent() || state.value.verifyingSource) {
                journal.current = before
                return@write
            }
            api.send(group, message)
            if (!workspace.isCurrent()) return@write
            clearDraft()
            mutable.update { it.copy(stored = true) }
        }
    }

    /** A turn started elsewhere may interrupt this editor. Reopen its saved topic after resolving a pending send. */
    fun openTopic() {
        val detail = state.value.detail ?: return
        if (!state.value.writable || !detail.canStartRoundtable() || pending != null) return
        proposedRoundtable = null
        topic(draft.topic ?: detail.group.topic.orEmpty())
    }

    fun topic(value: String?) {
        if (state.value.action != null || pending != null || state.value.actionProblem == CollabProblem.SendUnknown) return
        if (value != null && value.codePointCount(0, value.length) > 2_000) {
            mutable.update { it.copy(actionProblem = CollabProblem.TooLong) }
            return
        }
        if (value == null) proposedRoundtable = null
        else if (proposedRoundtable == null) proposedRoundtable = state.value.detail?.let { it.members to it.group.defaultPolicy }
        journal.current = draft.copy(topic = value)
        saveAfterEdit()
        mutable.update { it.copy(topic = value, actionProblem = null) }
    }

    fun roundtable() {
        val current = state.value
        val subject = current.topic?.trim().orEmpty()
        if (group == null || pending != null || !current.writable || current.detail?.canStartRoundtable() != true || subject.isEmpty()) return
        val expected = proposedRoundtable ?: (current.detail.members to current.detail.group.defaultPolicy)
        write(CollabAction.Roundtable) {
            val fresh = api.detail(group)
            if (!workspace.isCurrent() || state.value.verifyingSource) return@write
            val participants = fresh.members to fresh.group.defaultPolicy
            if (participants != expected || !fresh.canStartRoundtable()) {
                // Show the changed roster and require a fresh confirmation without losing the topic.
                proposedRoundtable = participants
                mutable.update { it.copy(detail = fresh, actionProblem = CollabProblem.MembershipChanged) }
                return@write
            }
            val run = api.roundtable(group, subject)
            if (!workspace.isCurrent()) return@write
            proposedRoundtable = null
            journal.current = draft.copy(topic = null)
            mutable.update { it.copy(topic = null, detail = it.detail?.copy(activeRun = run)) }
        }
    }

    fun stop(expected: GroupRunID? = state.value.detail?.activeRun?.id) {
        val run = state.value.detail?.activeRun ?: return
        if (group == null || !state.value.writable || expected != run.id) return
        write(CollabAction.Stop) {
            api.stop(group, run.id)
            if (workspace.isCurrent()) mutable.update { it.copy(detail = it.detail?.copy(activeRun = null)) }
        }
    }

    fun read(position: Long) {
        if (!visible || position <= reported) return
        seen = maxOf(seen, position)
        reads.trySend(Unit)
    }

    private suspend fun reportRead(group: GroupID, position: Long) {
        if (!workspace.isCurrent() || position <= reported || state.value.verifyingSource || state.value.settings?.writable != true ||
            "read" !in state.value.source?.capabilities.orEmpty()) return
        try {
            val provider = firstParty()
            if (state.value.verifyingSource || !workspace.isCurrent()) return
            if (provider == null || "read" !in provider.capabilities.orEmpty()) {
                mutable.update { it.copy(source = provider, readFailed = true) }
                invalidate(true)
                return
            }
            api.markRead(group, position)
            reported = position
            mutable.update { it.copy(readFailed = false) }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            mutable.update { it.copy(readFailed = true) }
        }
    }
}
