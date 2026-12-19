package persona.feature.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.GroupKeys
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.HandoffDeliveryStatus
import persona.core.contracts.api.HandoffSourceRange
import persona.core.contracts.api.TodoContextHandoff
import persona.core.contracts.parseTime
import persona.core.designsystem.JFullScreen
import persona.core.designsystem.JLoading
import persona.core.designsystem.JPage
import persona.core.designsystem.JSelectableText
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.pagePadding
import persona.core.domain.lines.CompactHandoffReference
import persona.core.domain.lines.EngineChange
import persona.core.domain.lines.ModelChanges
import persona.core.domain.tasks.TasksStore

internal data class CompactHandoffHost(
    val tasks: TasksStore,
    val repository: ChatRepository,
    val management: AssistantManagement?,
    val session: SessionKey,
    val manager: String,
    val canAct: Boolean,
) {
    private val namespace get() = GroupKeys.namespaceOf(session.machineId)
    fun machine(raw: String) = GroupKeys.machine(raw, namespace)
    fun source(range: HandoffSourceRange) = SessionKey(machine(range.machineId), range.sessionId)
}

internal val LocalCompactHandoffHost = compositionLocalOf<CompactHandoffHost?> { null }

@Composable
internal fun CompactHandoffReader(change: EngineChange, reference: CompactHandoffReference, host: CompactHandoffHost, onDismiss: () -> Unit) {
    var record by remember(change, host) { mutableStateOf<TodoContextHandoff?>(null) }
    var loading by remember(change, host) { mutableStateOf(true) }
    var revision by remember(change, host) { mutableIntStateOf(0) }
    LaunchedEffect(reference, host, revision) {
        loading = true
        try {
            record = host.tasks.readHandoff(reference.todoId, reference.id, host.manager)
        } catch (error: CancellationException) {
            throw error
        } catch (_: Exception) {
            record = null
        } finally {
            loading = false
        }
    }
    val saved = record
    val ranges = remember(saved) {
        saved?.sourceRanges.orEmpty().filter {
            it.machineId.isNotBlank() && it.sessionId.isNotBlank() && it.fromSeq >= 0 && it.toSeq >= it.fromSeq
        }.distinct().sortedByDescending { it.omitted || it.truncated }
    }
    JFullScreen(onDismiss) {
        JPage(stringResource(R.string.chat_engine_switch_handoff_summary), onBack = onDismiss) { padding ->
            LazyColumn(
                contentPadding = PaddingValues(start = pagePadding, end = pagePadding,
                    top = padding.calculateTopPadding(), bottom = padding.calculateBottomPadding()),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                item { CompactHandoffDetails(change, reference, saved) }
                if (loading) item { JLoading() }
                if (!loading && saved == null) item {
                    HandoffText(stringResource(R.string.chat_handoff_unavailable))
                    JTextButton(stringResource(R.string.chat_failure_retry), { revision++ })
                }
                if (!loading && (saved?.deliveryStatus == HandoffDeliveryStatus.Pending || saved?.deliveryStatus == HandoffDeliveryStatus.Unknown)) {
                    item { JTextButton(stringResource(R.string.chat_handoff_refresh), { revision++ }) }
                }
                if (ranges.isNotEmpty()) {
                    item { Text(stringResource(R.string.chat_handoff_sources), style = PersonaTheme.type.label) }
                    items(ranges) { range -> HandoffRange(range, host) }
                }
                if (saved != null && host.canAct && host.management != null) {
                    item(key = reference.id) { CompactHandoffActions(reference.todoId, saved.targetMachine, host) }
                }
            }
        }
    }
}

@Composable
internal fun CompactHandoffDetails(change: EngineChange, reference: CompactHandoffReference, saved: TodoContextHandoff?) {
    val locale = currentLocale
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        HandoffText(stringResource(R.string.chat_handoff_from,
            handoffEndpoint(change.from, saved?.sourceTier ?: reference.fromTier, saved?.sourceModel)))
        HandoffText(stringResource(R.string.chat_handoff_to,
            handoffEndpoint(change.to, saved?.targetTier ?: reference.toTier, saved?.targetModel ?: change.model)))
        (saved?.summary?.takeIf(String::isNotBlank) ?: change.handoff).takeIf(String::isNotBlank)?.let {
            JSelectableText(it, PersonaTheme.type.body, PersonaTheme.palette.ink)
        }
        saved?.budget?.takeIf { it.limitTokens > 0 }?.let { budget ->
            HandoffText(stringResource(
                R.string.chat_handoff_budget,
                LocalizedFormats.number(budget.keptTokens, locale),
                LocalizedFormats.number(budget.limitTokens, locale),
                LocalizedFormats.number(budget.reservedTokens, locale),
            ))
            if (budget.omittedItems > 0) HandoffText(androidx.compose.ui.res.pluralStringResource(
                R.plurals.chat_handoff_omitted, budget.omittedItems, LocalizedFormats.number(budget.omittedItems, locale)))
        }
        saved?.let { HandoffDelivery(it) }
    }
}

@Composable
internal fun HandoffDelivery(record: TodoContextHandoff) {
    record.deliveryStatus?.let {
        HandoffText(stringResource(when (it) {
            HandoffDeliveryStatus.Pending -> R.string.chat_handoff_pending
            HandoffDeliveryStatus.Accepted -> R.string.chat_handoff_accepted
            HandoffDeliveryStatus.Rejected -> R.string.chat_handoff_rejected
            HandoffDeliveryStatus.Unknown -> R.string.chat_handoff_unknown
        }))
    }
    parseTime(record.deliveredAt)?.let {
        HandoffText(stringResource(R.string.chat_handoff_delivered_at, LocalizedFormats.format(it, LocalizedFormats.DATE_TIME, currentLocale)))
    }
    record.deliveryError?.takeIf(String::isNotBlank)?.let { HandoffText(it) }
}

@Composable
private fun handoffEndpoint(engine: String, tier: String?, model: String?): String {
    val label = tier?.takeIf(String::isNotBlank)?.let { stringResource(R.string.chat_source_label, it.removePrefix("@")) }
        ?: engineMark(engine).name
    return listOfNotNull(label, model?.takeIf(String::isNotBlank)?.let(ModelChanges::replyModelName)).joinToString(" · ")
}

@Composable
private fun HandoffRange(range: HandoffSourceRange, host: CompactHandoffHost) {
    var open by remember(range) { mutableStateOf(false) }
    var loading by remember(range) { mutableStateOf(false) }
    var failed by remember(range) { mutableStateOf(false) }
    var next by remember(range) { mutableStateOf<Int?>(range.fromSeq) }
    var entries by remember(range) { mutableStateOf(emptyList<Item>()) }
    val scope = rememberCoroutineScope()
    val label = stringResource(when {
        range.omitted -> R.string.chat_handoff_range_omitted
        range.truncated -> R.string.chat_handoff_range_truncated
        else -> R.string.chat_handoff_range
    }, range.fromSeq, range.toSeq)
    fun load() {
        val start = next ?: return
        if (loading) return
        loading = true
        failed = false
        scope.launch {
            try {
                val history = range.history?.takeIf(String::isNotBlank)
                val page = host.repository.handoffRangePage(host.source(range), start, range.toSeq, history)
                check(!page.fallback && (history == null || page.history == history))
                val visible = page.items.filter { it.seq in start..range.toSeq }
                entries = (entries + visible).distinctBy(Item::id)
                val last = visible.maxOfOrNull(Item::seq)
                next = last?.takeIf { (page.more || page.hasMore) && it < range.toSeq }?.plus(1)
            } catch (error: CancellationException) {
                throw error
            } catch (_: Exception) {
                failed = true
            } finally {
                loading = false
            }
        }
    }
    Column {
        AssistantFoldLine(label, open, Modifier.heightIn(min = Tokens.MinTouch.android), onToggle = {
            open = !open
            if (open && entries.isEmpty() && !failed) load()
        })
        if (open) Column(Modifier.padding(start = Tokens.Space.m), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            entries.forEach { item ->
                val text = item.text?.takeIf(String::isNotBlank) ?: item.toolName
                text?.let { JSelectableText(it, PersonaTheme.type.caption, PersonaTheme.palette.ink2, maxLines = 8) }
            }
            if (loading) JLoading()
            if (failed || (!loading && next == null && entries.isEmpty())) HandoffText(stringResource(R.string.chat_handoff_source_unavailable))
            if (!loading && next != null) JTextButton(
                stringResource(if (failed) R.string.chat_failure_retry else R.string.chat_handoff_more), ::load)
        }
    }
}

@Composable
internal fun HandoffText(text: String) {
    Text(text, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
}
