package persona.feature.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.ModelRole
import persona.core.contracts.api.SUPERVISE_ROLE
import persona.core.designsystem.JSelectableText
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.rememberOpenEdge
import persona.core.designsystem.unfolding
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.CollaborationCalls
import persona.core.domain.lines.ModelChanges
import persona.core.domain.lines.SubagentStatus
import persona.core.domain.lines.Subagents
import persona.core.domain.lines.ToolCall

/**
 * The owning Assistant's role catalog, when collaboration roles are on (a wrapper so an enabled chat with a catalog
 * still being read differs from a chat that has the feature off). Absent: the ordinary work step is drawn.
 */
internal class CollaborationRoles(val catalog: Map<String, ModelRole>?)

internal val LocalCollaborationRoles = staticCompositionLocalOf<CollaborationRoles?> { null }

/** The owning Assistant's roles, read once when collaboration roles are on; null while the catalog is still unread. */
@Composable
internal fun rememberCollaborationRoles(api: AssistantManagement?, enabled: Boolean): CollaborationRoles? {
    if (!enabled || api == null) return null
    var catalog by remember(api) { mutableStateOf<Map<String, ModelRole>?>(null) }
    LaunchedEffect(api) {
        catalog = try {
            api.modelRoles().roles
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Keep the last successful catalog (or null: unknown) when the manager cannot be reached.
            catalog
        }
    }
    return remember(catalog) { CollaborationRoles(catalog) }
}

/** A standalone role card (a successful task_spawn): its own disclosure beside supervision and the work summary. */
@Composable
internal fun CollaborationRoleRow(line: ChatLine.Collaboration, onToggle: (String) -> Unit) {
    val call = line.call
    val receipt = remember(call) { call.results.firstNotNullOfOrNull(CollaborationCalls::receipt) }
    val agents = LocalChatSubagents.current?.agents.orEmpty()
    val agent = call.use.item.toolUseId?.let(agents::get)
        ?: receipt?.sessionId?.let { found -> agents.values.firstOrNull { it.sessionId == found } }
    val status = if (receipt != null && agent?.running == true && !call.failed) SubagentStatus.Running
        else Subagents.status(call, agent, line.live)
    val onlyReceipt = remember(call) {
        call.results.none { it.task?.terminal == true } && CollaborationCalls.receipt(Subagents.result(call)) != null
    }
    val role = collaborationRoleName(line.role, receipt)
    val label = collaborationStatusLabel(role, status, onlyReceipt && agent == null)
    val edge = rememberOpenEdge(line.id).revealing(line.open)
    AssistantFoldLine(label, line.open, Modifier.heightIn(min = Tokens.MinTouch.android).testTag(line.id),
        onToggle = { onToggle(line.id) }, active = status == SubagentStatus.Running)
    if (line.open) {
        CollaborationDetails(call, receipt, agent?.model, Modifier.unfolding(edge))
    }
}

/**
 * A dispatch attempt (task_plan, agent_start, or a failed/retried task_spawn) inside the work summary: the same role
 * disclosure, opened in place. Its inputs and result stay inspectable under the fold (web #29768).
 */
@Composable
internal fun CollaborationAttemptRow(call: ToolCall, live: Boolean) {
    var open by remember(call.id) { mutableStateOf(false) }
    val line = remember(call, live, open) {
        ChatLine.Collaboration(call, CollaborationCalls.role(call).orEmpty(), live, open)
    }
    // The work step's host is a Box (its rail): the row and its details stack here, like an ordinary step's Column.
    Column(Modifier.fillMaxWidth()) {
        CollaborationRoleRow(line) { open = !open }
    }
}

@Composable
private fun CollaborationDetails(call: ToolCall, receipt: CollaborationCalls.Receipt?, fallbackModel: String?, modifier: Modifier = Modifier) {
    val agents = LocalChatSubagents.current?.agents.orEmpty()
    val agent = call.use.item.toolUseId?.let(agents::get)
        ?: receipt?.sessionId?.let { found -> agents.values.firstOrNull { it.sessionId == found } }
    Column(modifier.padding(start = Tokens.Space.l, bottom = Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Subagents.prompt(call).takeIf(String::isNotBlank)?.let { CollaborationText(it) }
        val model = receipt?.model ?: fallbackModel ?: agent?.model
        model?.takeIf(String::isNotBlank)?.let { CollaborationText(ModelChanges.replyModelName(it)) }
        val report = remember(call, agent) {
            Subagents.reports(call).lastOrNull { CollaborationCalls.receipt(it) == null }?.let { it.task?.detail ?: it.text }
                ?: agent?.lastText
        }
        report?.takeIf(String::isNotBlank)?.let { CollaborationText(it, maxLines = 6, onMore = true) }
        var trace by remember(call.id) { mutableStateOf(false) }
        AssistantFoldLine(stringResource(R.string.chat_collaboration_trace), trace,
            Modifier.heightIn(min = Tokens.MinTouch.android), onToggle = { trace = !trace })
        if (trace) {
            ToolInputDetail(call.use.item, call.result?.item)
            call.results.firstOrNull { CollaborationCalls.receipt(it) != null }?.text?.let {
                CollaborationText(it, maxLines = 6, onMore = true)
            }
        }
    }
}

/** The role's display name: recorded, then the catalog's, then its handle; "Collaboration" for an unnamed attempt. */
@Composable
internal fun collaborationRoleName(handle: String?, receipt: CollaborationCalls.Receipt?): String {
    val catalogs = LocalCollaborationRoles.current?.catalog
    val identity = receipt?.role?.copy(handle = receipt.role.handle ?: handle)
        ?: CollaborationCalls.RoleIdentity(handle?.takeIf(String::isNotBlank), null, null)
    val builtIn = stringResource(R.string.chat_supervision_activity_role)
        .takeIf { CollaborationCalls.normalizeHandle(identity.handle) == SUPERVISE_ROLE }
    val resolved = remember(identity, catalogs, builtIn) {
        CollaborationCalls.resolveRole(identity.copy(builtInName = builtIn), catalogs)
    }
    return resolved.name ?: stringResource(R.string.chat_collaboration_title)
}

@Composable
private fun collaborationStatusLabel(role: String, status: SubagentStatus, started: Boolean): String = stringResource(
    if (status == SubagentStatus.Completed && started) R.string.chat_collaboration_started
    else when (status) {
        SubagentStatus.Running -> R.string.chat_collaboration_running
        SubagentStatus.Completed -> R.string.chat_collaboration_done
        SubagentStatus.Failed -> R.string.chat_collaboration_failed
        SubagentStatus.Stopped -> R.string.chat_collaboration_stopped
    },
    role,
)

@Composable
private fun CollaborationText(text: String, maxLines: Int = Int.MAX_VALUE, onMore: Boolean = false) {
    var reading by remember { mutableStateOf(false) }
    JSelectableText(text, PersonaTheme.type.caption, PersonaTheme.palette.ink2, maxLines = maxLines)
    if (onMore) JTextButton(stringResource(R.string.chat_subagent_view_full), { reading = true })
    if (reading) FullTextReader(text, onDismiss = { reading = false }, plain = true)
}
