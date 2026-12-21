package persona.feature.inbox.collab

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.contracts.api.CollabDetail
import persona.core.contracts.generated.*
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.inbox.R

@Composable
internal fun CollabThreadScreen(model: CollabModel, state: CollabState, back: () -> Unit) {
    val detail = state.detail
    if (detail == null) {
        JListPage(stringResource(R.string.inbox_collab_title), onBack = back, onRefresh = model::refresh) {
            item {
                if (state.loading) JLoading()
                else CollabLoadNotice(state.problem ?: CollabProblem.Disabled, model::refresh)
            }
        }
        return
    }
    var members by rememberSaveable { mutableStateOf(false) }
    var confirmStop by rememberSaveable { mutableStateOf<String?>(null) }
    val run = detail.activeRun
    val runText = runLabel(detail)
    val focus = LocalFocusManager.current
    JPage(
        title = detail.group.name,
        subtitle = if (run?.activeTurn != null) stringResource(R.string.inbox_collab_running) else runText,
        onBack = back,
        titleBusy = state.loading,
        onTitleClick = { members = true },
        modifier = Modifier.imePadding().testTag("collab-thread"),
        actions = {
            JIconButton(PersonaIcons.info, stringResource(R.string.inbox_collab_members), { members = true })
            if (run != null) {
                JIconButton(PersonaIcons.stopLoop, stringResource(R.string.inbox_collab_stop), { confirmStop = run.id.raw },
                    enabled = state.writable)
            } else {
                JIconButton(PersonaIcons.groupChat, stringResource(R.string.inbox_collab_roundtable),
                    onClick = {
                        focus.clearFocus()
                        model.openTopic()
                    },
                    enabled = state.writable && detail.canStartRoundtable() && !state.awaitingReceipt,
                )
            }
        },
        bottomBar = {
            Column {
                if (state.draftError == CollabProblem.DraftChanged) DraftConflictNotice(model::useSavedDraft)
                else ThreadStatus(state, runText, model::refresh)
                CollabComposer(
                    text = state.draft, selected = state.selected,
                    members = if ("mentions" in state.source?.capabilities.orEmpty()) state.mentionable else emptyList(),
                    enabled = state.canSend, sending = state.action == CollabAction.Send,
                    showHint = !state.inRoundtable && state.canSend,
                    allowEdit = state.canSend || state.draftError == CollabProblem.DraftChanged ||
                        (state.problem == CollabProblem.Network && state.settings?.writable == true && state.action == null),
                    onText = { model.edit(it) }, onToggle = model::toggle, onSend = model::send,
                )
            }
        },
    ) { padding ->
        CollabMessages(detail, padding, model::read) {
            val you = stringResource(R.string.inbox_collab_chat_you)
            JRow(
                title = stringResource(R.string.inbox_collab_members),
                subtitle = detail.members.joinToString(" · ") { it.nameInRoom(you) },
                onClick = { members = true },
                leadingIcon = PersonaIcons.groupChat,
            )
            detail.group.topic?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = PersonaTheme.type.body, color = PersonaTheme.palette.ink2)
            }
            if (run == null && !detail.canStartRoundtable()) {
                JNotice(stringResource(R.string.inbox_collab_roundtable_requires))
            }
        }
    }
    if (members) MembersSheet(detail, model.workspace, onDismiss = { members = false })
    if (state.extraMentions.isNotEmpty()) {
        JDialog(
            onDismiss = { model.reviewRecipients(false) },
            title = stringResource(R.string.inbox_collab_review_mentions),
            text = stringResource(R.string.inbox_collab_extra_mentions, state.extraMentions.joinToString { it.displayName }),
            confirm = stringResource(R.string.inbox_collab_add_mentions) to { model.reviewRecipients(true) },
            confirmEnabled = state.writable,
        )
    }
    if (state.topic != null && !state.awaitingReceipt && run == null) RoundtableSheet(model, state, state.topic, detail)
    if (run != null && run.id.raw == confirmStop) {
        JDialog(
            onDismiss = { confirmStop = null },
            title = stringResource(R.string.inbox_collab_stop_question),
            text = stringResource(R.string.inbox_collab_stop_effect),
            confirm = stringResource(R.string.inbox_collab_stop) to { confirmStop = null; model.stop(run.id) },
            confirmEnabled = state.writable,
        )
    }
}

@Composable
private fun RoundtableSheet(model: CollabModel, state: CollabState, topic: String, detail: CollabDetail) {
    val busy = state.action == CollabAction.Roundtable
    val dismiss = { model.topic(null) }
    JSheet(dismiss, title = stringResource(R.string.inbox_collab_roundtable), dismissible = !busy, scrollable = true) {
        val focus = LocalFocusManager.current
        Column(Modifier.fillMaxWidth().imePadding()) {
            JTextField(topic, model::topic, label = stringResource(R.string.inbox_collab_topic),
                placeholder = stringResource(R.string.inbox_collab_topic_hint), enabled = !busy, maxLines = 4)
            JSectionHeader(stringResource(R.string.inbox_collab_members))
            detail.members.filter { it.kind != ParticipantKind.Human }.forEach { MemberRow(it, model.workspace) }
            state.actionProblem?.let { JNotice(it.description()) }
            Spacer(Modifier.height(Tokens.Space.m))
            JButton(stringResource(R.string.inbox_collab_start),
                onClick = { focus.clearFocus(); model.roundtable() }, modifier = Modifier.fillMaxWidth(),
                loading = busy, enabled = state.writable && topic.isNotBlank() && detail.canStartRoundtable())
            JButton(stringResource(persona.core.designsystem.R.string.designsystem_cancel), dismiss,
                Modifier.fillMaxWidth(), kind = JButtonKind.Quiet, enabled = !busy)
        }
    }
}

@Composable
private fun MembersSheet(detail: CollabDetail, workspace: CollabWorkspace, onDismiss: () -> Unit) {
    JSheet(onDismiss, title = stringResource(R.string.inbox_collab_members)) {
        LazyColumn(Modifier.weight(1f, fill = false)) {
            items(detail.members, key = { it.participantId.raw }) { MemberRow(it, workspace) }
        }
        JButton(stringResource(R.string.inbox_collab_chat_done), onDismiss,
            Modifier.fillMaxWidth().padding(top = Tokens.Space.m))
    }
}

private fun GroupMember.nameInRoom(you: String): String =
    if (kind == ParticipantKind.Human && participantId.raw == "owner") you else displayName

@Composable
private fun MemberRow(member: GroupMember, workspace: CollabWorkspace) {
    val role = stringResource(when (member.role) {
        GroupMemberRole.Owner -> R.string.inbox_collab_owner
        GroupMemberRole.Chair -> R.string.inbox_collab_chair
        GroupMemberRole.Reviewer -> R.string.inbox_collab_reviewer
        GroupMemberRole.Observer -> R.string.inbox_collab_observer
        GroupMemberRole.Member -> R.string.inbox_collab_member
        is GroupMemberRole.Unknown -> R.string.inbox_collab_other
    })
    val name = member.nameInRoom(stringResource(R.string.inbox_collab_chat_you))
    val endpoint = when (member.kind) {
        ParticipantKind.CodingAgent -> member.binding.agentRef?.machine?.raw?.let(workspace.computerName)
        ParticipantKind.PersonaAgent -> stringResource(R.string.inbox_collab_create_persona)
        else -> null
    }
    JRow(title = name, subtitle = listOfNotNull(role, endpoint).joinToString(" · "),
        titleLines = Int.MAX_VALUE, subtitleLines = Int.MAX_VALUE)
}

@Composable
private fun runLabel(detail: CollabDetail): String {
    val run = detail.activeRun ?: return stringResource(R.string.inbox_collab_idle)
    val speaker = detail.members.firstOrNull { it.participantId == run.activeTurn?.speakerId }
    return when {
        run.roundtablePhase == RoundtablePhase.FeedbackWindow -> stringResource(R.string.inbox_collab_feedback)
        run.status == GroupRunStatus.Queued -> stringResource(R.string.inbox_collab_queued)
        run.status == GroupRunStatus.Paused -> stringResource(R.string.inbox_collab_paused)
        run.status == GroupRunStatus.WaitingDecision -> stringResource(R.string.inbox_collab_waiting)
        speaker != null -> stringResource(R.string.inbox_collab_turn, speaker.displayName)
        else -> stringResource(R.string.inbox_collab_running)
    }
}

@Composable
private fun ThreadStatus(state: CollabState, runText: String, refresh: () -> Unit) {
    val error = state.draftError ?: state.actionProblem ?: state.problem ?:
        CollabProblem.SendUnknown.takeIf { state.awaitingReceipt && state.action == null }
    val modifier = Modifier.padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.xs)
    when {
        error != null -> JInlineStatus(error.description(), modifier, InlineTone.Failed, maxLines = 5) {
            JIconButton(PersonaIcons.retry, stringResource(R.string.inbox_collab_refresh), refresh)
        }
        state.action == CollabAction.Send -> JInlineStatus(stringResource(R.string.inbox_collab_sending), modifier)
        state.action == CollabAction.Stop -> JInlineStatus(stringResource(R.string.inbox_collab_stopping), modifier)
        state.stored -> JInlineStatus(stringResource(R.string.inbox_collab_stored), modifier, InlineTone.Done)
        state.inRoundtable && (state.selected.isNotEmpty() || state.draft.contains('@')) ->
            JInlineStatus(stringResource(R.string.inbox_collab_roundtable_mentions), modifier, InlineTone.Caution, maxLines = 4)
        state.detail?.activeRun?.roundtablePhase == RoundtablePhase.FeedbackWindow ->
            JInlineStatus(stringResource(R.string.inbox_collab_feedback_hint), modifier, icon = PersonaIcons.info, maxLines = 3)
        state.detail?.activeRun != null -> JInlineStatus(runText, modifier, InlineTone.Caution, icon = PersonaIcons.time)
        state.settings?.writable == false || state.source?.allowsSend == false ->
            JInlineStatus(stringResource(R.string.inbox_collab_read_only), modifier, InlineTone.Caution)
        // A failed read receipt is independent of delivery. Preserve its retry without masking an active turn.
        state.readFailed -> JInlineStatus(CollabProblem.ReadFailed.description(), modifier, InlineTone.Caution) {
            JIconButton(PersonaIcons.retry, stringResource(R.string.inbox_collab_refresh), refresh)
        }
    }
}
