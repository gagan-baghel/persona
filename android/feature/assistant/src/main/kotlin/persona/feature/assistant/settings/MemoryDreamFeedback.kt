package persona.feature.assistant.settings

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import persona.core.contracts.GroupKeys
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.generated.MemoryDreamKind
import persona.core.contracts.generated.MemoryDreamPhase
import persona.core.contracts.generated.MemoryDreamReason
import persona.core.contracts.generated.MemoryDreamRun
import persona.core.contracts.generated.MemoryDreamSourceKind
import persona.core.contracts.generated.MemoryDreamState
import persona.core.contracts.generated.MemoryDreamStatus
import persona.core.contracts.generated.MemoryDreamUndo
import persona.core.contracts.parseTime
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JDialog
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JListPage
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.navigation.HubLinks
import persona.core.navigation.HubPage
import persona.core.navigation.MessageJumps
import persona.feature.assistant.R
import persona.feature.assistant.conversationTime
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlin.time.Duration.Companion.seconds

internal data class MemoryDreamFeedbackState(
    val status: MemoryDreamStatus? = null,
    val readFailed: Boolean = false,
    val undoing: String? = null,
    val undoFailed: String? = null,
) {
    fun run(id: String?): MemoryDreamRun? = status?.history?.find { it.id.raw == id }
        ?: status?.last?.takeIf { it.id.raw == id }
}

internal class MemoryDreamFeedbackModel(private val management: AssistantManagement) {
    private val mutable = MutableStateFlow(MemoryDreamFeedbackState())
    val state = mutable.asStateFlow()
    private val requests = Mutex()

    suspend fun watch() {
        while (load()) delay(5.seconds)
    }

    suspend fun load(): Boolean = requests.withLock {
        try {
            val status = management.memoryDreams()
            currentCoroutineContext().ensureActive()
            mutable.update { it.copy(status = status, readFailed = false) }
            status != null
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            mutable.update { it.copy(readFailed = true) }
            true
        }
    }

    suspend fun undo(id: String) {
        if (state.value.undoing != null || state.value.run(id)?.change?.undo != MemoryDreamUndo.Available) return
        mutable.update { it.copy(undoing = id, undoFailed = null) }
        try {
            requests.withLock {
                val status = management.undoMemoryDream(id)
                currentCoroutineContext().ensureActive()
                mutable.update { it.copy(status = status, readFailed = false) }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            mutable.update { it.copy(undoFailed = id) }
        } finally {
            mutable.update { it.copy(undoing = null) }
        }
    }
}

internal fun memoryDreamConversation(href: String): HubPage.Conversation? {
    if (!href.startsWith("/persona/")) return null
    val page = HubLinks.page("persona://open$href", emptyList()) as? HubPage.Conversation ?: return null
    return page.takeIf { !it.machineId.isNullOrBlank() && !it.sessionId.isNullOrBlank() }
}

internal fun openMemoryDreamConversation(page: HubPage.Conversation, group: String?, open: (SessionKey) -> Unit) {
    val machine = GroupKeys.machine(page.machineId ?: return, group)
    val session = page.sessionId ?: return
    page.managerId?.let { AssistantManagerChoice.noteItem(listOf("assistant", "conversations", session), it) }
    page.itemId?.let { MessageJumps.request(machine, session, it) }
    open(SessionKey(machine, session))
}

internal fun LazyListScope.memoryDreamOverview(
    feedback: MemoryDreamFeedbackState,
    refresh: () -> Unit,
    openHistory: () -> Unit,
    openRun: (String) -> Unit,
) {
    if (feedback.readFailed) item("memory-dream-read-failed") {
        JNotice(stringResource(R.string.assistant_memory_dream_unavailable), actionLabel = stringResource(R.string.assistant_settings_retry), onAction = refresh)
    }
    val status = feedback.status ?: return
    item("memory-dream-current") {
        val current = status.current
        val title = when (current.state) {
            MemoryDreamPhase.Off -> R.string.assistant_memory_dream_off
            MemoryDreamPhase.Waiting -> R.string.assistant_memory_dream_waiting
            MemoryDreamPhase.Running -> R.string.assistant_memory_dream_running
            is MemoryDreamPhase.Unknown -> R.string.assistant_memory_dream_unknown
        }
        val reason = memoryDreamReason(current.reason)
        val next = conversationTime(parseTime(current.nextAt), currentLocale)
        JGroupItem(GroupPosition.Single, modifier = Modifier.padding(top = Tokens.Space.s)) {
            JRow(stringResource(title), modifier = Modifier.testTag("memory-dream-current").semantics { liveRegion = LiveRegionMode.Polite },
                subtitle = if (next != null) stringResource(R.string.assistant_memory_dream_next, reason.orEmpty(), next) else reason,
                subtitleLines = Int.MAX_VALUE, titleLines = Int.MAX_VALUE)
        }
    }
    item("memory-dream-last-heading") { JSectionHeader(stringResource(R.string.assistant_memory_dream_last)) }
    item("memory-dream-last-run") {
        JGroupItem(GroupPosition.Single) {
            if (status.last == null) JRow(stringResource(R.string.assistant_memory_dream_empty))
            else status.last?.let { MemoryDreamRunRow(it, openRun) }
        }
    }
    if (status.history.isNotEmpty()) item("memory-dream-history") {
        JGroupItem(GroupPosition.Single, modifier = Modifier.padding(top = Tokens.Space.s)) {
            JRow(stringResource(R.string.assistant_memory_dream_history), onClick = openHistory)
        }
    }
}

@Composable
internal fun MemoryDreamHistoryPage(feedback: MemoryDreamFeedbackState, onBack: () -> Unit, onOpenRun: (String) -> Unit) {
    val history = feedback.status?.history.orEmpty()
    JListPage(title = stringResource(R.string.assistant_memory_dream_history), onBack = onBack) {
        itemsIndexed(history, key = { _, run -> run.id.raw }) { index, run ->
            JGroupItem(GroupPosition.of(index, history.size)) { MemoryDreamRunRow(run, onOpenRun) }
        }
    }
}

@Composable
private fun MemoryDreamRunRow(run: MemoryDreamRun, open: (String) -> Unit) {
    val title = stringResource(memoryDreamStateLabel(run.state))
    val kind = when (run.kind) {
        MemoryDreamKind.Preferences -> R.string.assistant_memory_dream_preferences
        MemoryDreamKind.CommunicationStyle -> R.string.assistant_memory_dream_communication_style
        is MemoryDreamKind.Unknown -> null
    }?.let { stringResource(it) }
    val date = conversationTime(parseTime(run.finishedAt ?: run.startedAt), currentLocale)
    val summary = if (run.change?.sourceDeleted == true) stringResource(R.string.assistant_memory_dream_source_deleted)
    else run.change?.summary
    JRow(title, subtitle = listOfNotNull(kind, date, summary, memoryDreamReason(run.reason)).joinToString("\n"),
        subtitleLines = Int.MAX_VALUE, titleLines = Int.MAX_VALUE, onClick = run.change?.let { { open(run.id.raw) } })
}

@Composable
internal fun MemoryDreamRunPage(
    feedback: MemoryDreamFeedbackState,
    id: String?,
    onBack: () -> Unit,
    onOpenSource: (HubPage.Conversation) -> Unit,
    onUndo: (String) -> Unit,
) {
    val run = feedback.run(id)
    val change = run?.change
    var confirmUndo by remember(id) { mutableStateOf(false) }
    JListPage(title = stringResource(R.string.assistant_memory_dream_details), onBack = onBack) {
        if (run == null || change == null) {
            item("missing") { Caption(stringResource(R.string.assistant_memory_dream_missing)) }
            return@JListPage
        }
        if (change.sourceDeleted == true) {
            item("source-deleted") { Caption(stringResource(R.string.assistant_memory_dream_source_deleted)) }
        } else {
            change.summary?.takeIf(String::isNotBlank)?.let { summary -> item("summary") { Caption(summary) } }
            item("before") { MemoryDreamDiff(stringResource(R.string.assistant_memory_dream_before), change.before) }
            item("after") { MemoryDreamDiff(stringResource(R.string.assistant_memory_dream_after), change.after) }
        }
        val sources = change.sources.orEmpty().mapNotNull { source ->
            memoryDreamConversation(source.href)?.let { source to it }
        }
        if (sources.isNotEmpty()) {
            item("sources") { JSectionHeader(stringResource(R.string.assistant_memory_dream_sources)) }
            itemsIndexed(sources) { index, (source, page) ->
                JGroupItem(GroupPosition.of(index, sources.size)) {
                    val label = if (source.kind == MemoryDreamSourceKind.Message) R.string.assistant_memory_dream_source_message
                    else R.string.assistant_memory_dream_source_conversation
                    JRow(source.label?.takeIf(String::isNotBlank) ?: stringResource(label, index + 1), onClick = { onOpenSource(page) })
                }
            }
        }
        item("undo") {
            Column(Modifier.padding(top = Tokens.Space.m).semantics { liveRegion = LiveRegionMode.Polite }) {
                val undo = change.undo
                val feedbackLabel = when (undo) {
                    MemoryDreamUndo.Available -> when {
                        feedback.undoing == run.id.raw -> R.string.assistant_memory_dream_undo_pending
                        feedback.undoFailed == run.id.raw -> R.string.assistant_memory_dream_undo_failed
                        else -> null
                    }
                    MemoryDreamUndo.Undone -> R.string.assistant_memory_dream_undone
                    MemoryDreamUndo.Conflict -> R.string.assistant_memory_dream_undo_conflict
                    MemoryDreamUndo.Pending -> R.string.assistant_memory_dream_undo_pending
                    MemoryDreamUndo.Expired -> R.string.assistant_memory_dream_undo_expired
                    is MemoryDreamUndo.Unknown -> null
                }
                feedbackLabel?.let { Caption(stringResource(it)) }
                if (undo == MemoryDreamUndo.Available) {
                    JButton(stringResource(R.string.assistant_memory_dream_undo), { confirmUndo = true },
                        enabled = feedback.undoing == null, kind = JButtonKind.Secondary)
                }
            }
        }
    }
    if (confirmUndo && run != null && change?.undo == MemoryDreamUndo.Available) {
        JDialog(onDismiss = { confirmUndo = false }, title = stringResource(R.string.assistant_memory_dream_undo),
            text = stringResource(R.string.assistant_memory_dream_undo_confirm),
            confirm = stringResource(R.string.assistant_memory_dream_undo) to { confirmUndo = false; onUndo(run.id.raw) })
    }
}

@Composable
private fun MemoryDreamDiff(label: String, body: String?) {
    Column {
        JSectionHeader(label)
        SelectionContainer {
            Text(body?.takeIf(String::isNotBlank) ?: stringResource(R.string.assistant_memory_dream_no_text),
                modifier = Modifier.padding(horizontal = Tokens.Space.xs), style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
        }
    }
}

private fun memoryDreamStateLabel(state: MemoryDreamState) = when (state) {
    MemoryDreamState.NoChange -> R.string.assistant_memory_dream_no_change
    MemoryDreamState.Changed -> R.string.assistant_memory_dream_changed
    MemoryDreamState.Failed -> R.string.assistant_memory_dream_failed
    is MemoryDreamState.Unknown -> R.string.assistant_memory_dream_unknown
}

@Composable
private fun memoryDreamReason(reason: MemoryDreamReason?): String? = when (reason) {
    MemoryDreamReason.Disabled -> R.string.assistant_memory_dream_disabled
    MemoryDreamReason.NoConversation -> R.string.assistant_memory_dream_no_conversation
    MemoryDreamReason.ConversationBusy -> R.string.assistant_memory_dream_conversation_busy
    MemoryDreamReason.ComputerOffline -> R.string.assistant_memory_dream_computer_offline
    MemoryDreamReason.DailyLimit -> R.string.assistant_memory_dream_daily_limit
    MemoryDreamReason.NoInput -> R.string.assistant_memory_dream_no_input
    MemoryDreamReason.Checking -> R.string.assistant_memory_dream_checking
    MemoryDreamReason.Model -> R.string.assistant_memory_dream_model_failure
    MemoryDreamReason.Memory -> R.string.assistant_memory_dream_memory_failure
    MemoryDreamReason.Interrupted -> R.string.assistant_memory_dream_interrupted
    MemoryDreamReason.ComputerUpdate -> R.string.assistant_memory_dream_computer_update
    MemoryDreamReason.ChangedElsewhere -> R.string.assistant_memory_dream_changed_elsewhere
    is MemoryDreamReason.Unknown, null -> null
}?.let { stringResource(it) }
