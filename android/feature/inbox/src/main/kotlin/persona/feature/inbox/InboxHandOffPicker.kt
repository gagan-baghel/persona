package persona.feature.inbox

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import persona.core.contracts.api.AssistantSearchAnswer
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.sort.AgentQuery
import persona.core.domain.sort.admits
import persona.core.inbox.*
import java.time.Instant

internal const val INBOX_HAND_OFF_MENU_TARGETS = 5

internal val HandOffBlock.label get() = when (this) {
    HandOffBlock.Archived -> R.string.inbox_handoff_archived
    HandOffBlock.Stopped -> R.string.inbox_handoff_stopped
    HandOffBlock.ReadOnly -> R.string.inbox_handoff_readonly
    HandOffBlock.Unavailable -> R.string.inbox_handoff_unavailable
}

/** Search can annotate or narrow an offer, never create one. */
internal fun handOffRows(rows: List<HandOffRow>, more: Boolean, query: String, answer: AssistantSearchAnswer?): List<HandOffRow> {
    val q = query.trim()
    if (q.isEmpty()) {
        val visible = rows.filter { it.pinned || it.blocked == null }
        return if (more) visible.drop(INBOX_HAND_OFF_MENU_TARGETS) else visible.take(INBOX_HAND_OFF_MENU_TARGETS)
    }
    val hits = answer?.results?.filterNot { it.main }?.associateBy { it.machineId to it.sessionId }
    val filter = AgentQuery.parse(q)
    val now = Instant.now()
    return rows.mapNotNull { row ->
        val to = row.target
        val session = row.session
        if (session != null) return@mapNotNull row.takeIf { filter.admits(session, row.pinned, to.machine, now) }
        val hit = hits?.get(to.machineId to to.sessionId)
        if (hit == null && !to.title.contains(q, ignoreCase = true)) return@mapNotNull null
        row.copy(snippet = hit?.hits?.firstOrNull()?.snippet, blocked = if (hit?.archived == true) HandOffBlock.Archived else row.blocked)
    }
}

@Composable
internal fun InboxHandOffPicker(
    repository: InboxRepository,
    record: InboxRecord,
    selected: HandOffTarget?,
    unavailable: Boolean = false,
    onSelect: (HandOffTarget?) -> Unit,
    dismiss: () -> Unit,
    newAgent: (() -> Unit)?,
    footer: @Composable () -> Unit = {},
) {
    val directory = repository.handOffDirectory
    var agents by rememberSaveable(record.item.id) { mutableStateOf(selected?.kind == HandOffKind.Agent) }
    var more by rememberSaveable { mutableStateOf(false) }
    var query by rememberSaveable { mutableStateOf("") }
    var retry by remember { mutableIntStateOf(0) }
    var rows by remember(record.item.id, directory, agents, retry) { mutableStateOf<List<HandOffRow>?>(null) }
    var failed by remember(record.item.id, directory, agents, retry) { mutableStateOf(false) }
    LaunchedEffect(record.item.id, directory, agents, retry) {
        try {
            rows = directory?.list(record, agents) ?: if (agents) repository.localAgents().map { HandOffRow(it) } else emptyList()
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) { failed = true }
    }
    val q = query.trim()
    val searching = more && !agents && q.isNotEmpty() && directory != null
    var answer by remember(record.item.id, q, searching, directory, retry) { mutableStateOf<AssistantSearchAnswer?>(null) }
    LaunchedEffect(record.item.id, q, searching, directory, retry) {
        if (searching) {
            delay(250)
            answer = try { checkNotNull(directory).search(record, q) }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) { AssistantSearchAnswer(partial = true) }
        }
    }
    val shown = remember(rows, more, q, answer) { handOffRows(rows.orEmpty(), more, q, answer) }
    val chats = stringResource(R.string.inbox_handoff_chats)
    val agent = stringResource(R.string.inbox_handoff_agent_tab)
    val fresh = stringResource(R.string.inbox_handoff_new)
    val back = { query = ""; more = false }
    @Composable fun Content(modifier: Modifier) {
        LazyColumn(modifier.testTag("handoff-list")) {
            if (!more) {
                if (!agents) {
                    item { JRow(stringResource(R.string.inbox_handoff_main_chat), leadingIcon = PersonaIcons.ai,
                        onClick = { onSelect(null) }, chevron = false, selected = !unavailable && selected == null) }
                    if (directory != null) item {
                        JRow(fresh, leadingIcon = PersonaIcons.add, chevron = false, selected = selected?.kind == HandOffKind.New,
                            onClick = { onSelect(HandOffTarget("", "", fresh, "", HandOffKind.New, record.handOffOwner())) })
                    }
                } else if (newAgent != null) item {
                    JRow(stringResource(R.string.inbox_handoff_new_agent), leadingIcon = PersonaIcons.add, onClick = newAgent)
                }
            }
            when {
                failed -> item {
                    JNotice(stringResource(R.string.inbox_handoff_load_failed), status = Status.NeedsYou,
                        actionLabel = stringResource(R.string.inbox_retry), onAction = { retry++ })
                }
                rows == null || searching && answer == null -> item { Text(stringResource(R.string.inbox_loading_older)) }
                answer?.partial == true -> item { Text(stringResource(R.string.inbox_handoff_partial), style = PersonaTheme.type.caption) }
                shown.isEmpty() && more -> item {
                    Text(stringResource(if (q.isEmpty()) R.string.inbox_handoff_no_more else R.string.inbox_handoff_empty))
                }
            }
            items(shown, key = { it.target.stored }) { row ->
                val to = row.target
                val disabled = row.blocked?.let { stringResource(it.label) }
                JRow(to.title.ifBlank { stringResource(R.string.inbox_handoff_untitled) },
                    subtitle = disabled ?: row.snippet ?: to.machine.takeIf { agents },
                    leadingIcon = if (row.pinned) PersonaIcons.pin else if (agents) PersonaIcons.agents else PersonaIcons.message,
                    enabled = disabled == null, selected = selected?.stored == to.stored, chevron = false,
                    onClick = { if (disabled == null) onSelect(to) })
            }
        }
    }
    if (more) {
        JFullScreen(onDismiss = back) {
            Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding().padding(horizontal = Tokens.Space.page).testTag("handoff-search")) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    JBackButton(onClick = back)
                    Text(if (agents) agent else chats, style = PersonaTheme.type.title, color = PersonaTheme.palette.ink)
                }
                JSearchField(query, { query = it }, stringResource(if (agents) R.string.inbox_handoff_agent_search else R.string.inbox_handoff_chat_search),
                    Modifier.fillMaxWidth().testTag("handoff-query"))
                key(q) { Content(Modifier.weight(1f)) }
            }
        }
    } else {
        JSheet(onDismiss = dismiss) {
            Column(Modifier.fillMaxWidth().fillMaxHeight(0.5f).navigationBarsPadding().testTag("handoff-picker")) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    JSegmented(listOf(JSegment(chats), JSegment(agent)), if (agents) 1 else 0, { agents = it == 1 }, Modifier.weight(1f, fill = false))
                    JChip(stringResource(R.string.inbox_handoff_more), Modifier.testTag("handoff-more"),
                        onClick = { more = true }, icon = PersonaIcons.search, role = Role.Button)
                }
                key(agents) { Content(Modifier.weight(1f)) }
                footer()
            }
        }
    }
}
