package persona.feature.inbox.collab

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.mapSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import persona.core.contracts.api.CollabCandidate
import persona.core.contracts.api.CollabCandidates
import persona.core.contracts.api.CollabCreate
import persona.core.contracts.api.CollabMemberInput
import persona.core.contracts.generated.AgentRef
import persona.core.contracts.generated.BindingEndpointKind
import persona.core.contracts.generated.ConversationID
import persona.core.contracts.generated.GroupMemberRole
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.ParticipantBinding
import persona.core.contracts.generated.ParticipantID
import persona.core.contracts.generated.ParticipantKind
import persona.core.contracts.generated.SessionID
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.inbox.R

/** The four optional seats shared with the web client's group editor. */
internal enum class NewGroupSeat(val id: ParticipantID, @StringRes val label: Int, val role: GroupMemberRole) {
    Architect(ParticipantID("architect"), R.string.inbox_collab_create_architect, GroupMemberRole.Chair),
    Implementer(ParticipantID("implementer"), R.string.inbox_collab_create_implementer, GroupMemberRole.Member),
    Reviewer(ParticipantID("reviewer"), R.string.inbox_collab_create_reviewer, GroupMemberRole.Reviewer),
    Verifier(ParticipantID("verifier"), R.string.inbox_collab_create_verifier, GroupMemberRole.Reviewer),
}

// Keep the selected machine through refresh and restoration, even for a Persona wire binding that sends only its conversation.
internal val CollabCandidate.selectionId: String
    get() = (if (persona) "p:" else "c:") + "${key.machineId.length}:${key.path}"

// The Go checks count Unicode code points, including the seat label in a member's display name.
private const val MaxName = 200
private const val MaxTopic = 2_000

private fun String.exceeds(limit: Int) = length > limit && codePointCount(0, length) > limit

internal data class CollabGroupDraft(
    val name: String = "",
    val topic: String = "",
    val seats: Map<NewGroupSeat, String> = emptyMap(),
) {
    val nameTooLong get() = name.trim().exceeds(MaxName)
    val topicTooLong get() = topic.trim().exceeds(MaxTopic)

    /** Resolve saved ids against fresh rows. A missing or offline member must never silently drop out. */
    fun input(
        rows: Map<String, CollabCandidate>,
        label: (NewGroupSeat, CollabCandidate) -> String,
    ): CollabCreate? {
        if (name.isBlank() || nameTooLong || topicTooLong || seats.isEmpty() || seats.values.toSet().size != seats.size) return null
        val members = NewGroupSeat.entries.mapNotNull { seat ->
            val id = seats[seat] ?: return@mapNotNull null
            val row = rows[id]?.takeIf { it.available } ?: return null
            val display = label(seat, row).let {
                if (it.exceeds(MaxName)) it.substring(0, it.offsetByCodePoints(0, MaxName)) else it
            }
            val binding = if (row.persona) ParticipantBinding(
                BindingEndpointKind.PersonaConversation, conversationId = ConversationID(row.key.sessionId),
            ) else ParticipantBinding(
                BindingEndpointKind.CodingA2a, agentRef = AgentRef(MachineID(row.key.machineId), SessionID(row.key.sessionId)),
            )
            val kind = if (row.persona) ParticipantKind.PersonaAgent else ParticipantKind.CodingAgent
            CollabMemberInput(seat.id, display, kind, seat.role, binding)
        }
        return CollabCreate(name.trim(), topic.trim().ifEmpty { null }, members)
    }

    companion object {
        val Saver = mapSaver(
            save = { draft: CollabGroupDraft ->
                buildMap {
                    put("name", draft.name)
                    put("topic", draft.topic)
                    draft.seats.forEach { (seat, id) -> put(seat.id.raw, id) }
                }
            },
            restore = { saved ->
                CollabGroupDraft(
                    (saved["name"] as? String).orEmpty(), (saved["topic"] as? String).orEmpty(),
                    NewGroupSeat.entries.mapNotNull { seat -> (saved[seat.id.raw] as? String)?.let { seat to it } }.toMap(),
                )
            },
        )
    }
}

@Composable
internal fun NewCollabGroupSheet(
    candidates: CollabCandidates,
    posting: Boolean,
    error: String?,
    // Keep a restored editor usable while the manager's source and permission are checked again.
    onSubmit: ((CollabCreate) -> Unit)?,
    onDismiss: () -> Unit,
) {
    val resources = LocalResources.current
    val scope = rememberCoroutineScope()
    val submit by rememberUpdatedState(onSubmit)
    var checking by remember(candidates) { mutableStateOf(false) }
    val busy = posting || checking
    var changed by remember(candidates) { mutableStateOf(false) }
    var draft by rememberSaveable(candidates, stateSaver = CollabGroupDraft.Saver) { mutableStateOf(CollabGroupDraft()) }
    var picking by rememberSaveable(candidates) { mutableStateOf<NewGroupSeat?>(null) }
    var attempt by remember(candidates) { mutableIntStateOf(0) }
    var rejectedName by remember { mutableStateOf(false) }
    var rejectedTopic by remember { mutableStateOf(false) }
    var roster by remember(candidates, attempt) {
        mutableStateOf<JLoadable<Map<String, CollabCandidate>>>(JLoadable.Loading)
    }
    suspend fun readRoster(): Map<String, CollabCandidate>? {
        val fresh = try {
            // Read one snapshot for all seats. Searching it never invalidates another selection.
            candidates.list("").associateBy { it.selectionId }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }
        currentCoroutineContext().ensureActive()
        roster = if (fresh == null) JLoadable.Failed(resources.getString(R.string.inbox_collab_create_load_failed))
            else JLoadable.Loaded(fresh)
        return fresh
    }
    LaunchedEffect(candidates, attempt) { readRoster() }
    val rows = (roster as? JLoadable.Loaded)?.value
    val input = rows?.let { choices ->
        draft.input(choices) { seat, row ->
            resources.getString(R.string.inbox_collab_create_display, resources.getString(seat.label), row.title)
        }
    }

    JSheet(onDismiss, title = stringResource(R.string.inbox_collab_create_title), dismissible = !busy, scrollable = true) {
        val focus = LocalFocusManager.current
        Column(Modifier.fillMaxWidth().imePadding()) {
            JTextField(
                draft.name, { rejectedName = it.exceeds(MaxName); if (!rejectedName) draft = draft.copy(name = it) },
                Modifier.testTag("collab-create-name"),
                label = stringResource(R.string.inbox_collab_create_name), singleLine = true, enabled = !busy,
                isError = rejectedName, supportingText = lengthError(rejectedName, MaxName),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Next),
            )
            Spacer(Modifier.height(Tokens.Space.m))
            JTextField(
                draft.topic, { rejectedTopic = it.exceeds(MaxTopic); if (!rejectedTopic) draft = draft.copy(topic = it) },
                Modifier.testTag("collab-create-topic"),
                label = stringResource(R.string.inbox_collab_create_topic), maxLines = 4, enabled = !busy,
                isError = rejectedTopic, supportingText = lengthError(rejectedTopic, MaxTopic),
            )
            SeatAssignments(roster, draft.seats, busy, onRefresh = { attempt++ }) {
                focus.clearFocus()
                picking = it
            }
            if (changed) JNotice(stringResource(R.string.inbox_collab_create_changed))
            if (!error.isNullOrBlank()) {
                JNotice(error, Modifier.padding(top = Tokens.Space.m).semantics { liveRegion = LiveRegionMode.Polite }, status = Status.Error)
            }
            Spacer(Modifier.height(Tokens.Space.section))
            JButton(
                stringResource(R.string.inbox_collab_create_submit),
                onClick = {
                    if (submit != null && !checking && !posting && input != null) {
                        focus.clearFocus()
                        checking = true
                        changed = false
                        scope.launch {
                            try {
                                // Creating a group is not idempotent. Finish discovery before any POST or retry marker.
                                val fresh = readRoster() ?: return@launch
                                changed = draft.seats.values.any { fresh[it] != rows[it] }
                                if (!changed) submit?.invoke(input)
                            } finally {
                                checking = false
                            }
                        }
                    }
                },
                modifier = Modifier.fillMaxWidth().testTag("collab-create-submit"),
                enabled = onSubmit != null && !busy && !rejectedName && !rejectedTopic && input != null, loading = busy,
                loadingText = stringResource(R.string.inbox_collab_create_busy),
            )
            JButton(stringResource(persona.core.designsystem.R.string.designsystem_cancel), onDismiss,
                Modifier.fillMaxWidth(), kind = JButtonKind.Quiet, enabled = !busy)
        }
    }
    val seat = picking
    if (seat != null && rows != null && !busy) {
        CollabSeatPicker(seat, rows, draft.seats, onDismiss = { picking = null }) { id ->
            changed = false
            draft = draft.copy(seats = if (id == null) draft.seats - seat else draft.seats + (seat to id))
            picking = null
        }
    }
}

@Composable
private fun lengthError(tooLong: Boolean, limit: Int): String? =
    if (tooLong) pluralStringResource(R.plurals.inbox_collab_create_limit, limit, limit) else null

@Composable
private fun SeatAssignments(
    roster: JLoadable<Map<String, CollabCandidate>>,
    seats: Map<NewGroupSeat, String>,
    busy: Boolean,
    onRefresh: () -> Unit,
    onPick: (NewGroupSeat) -> Unit,
) {
    JSectionHeader(stringResource(R.string.inbox_collab_create_members)) {
        JIconButton(PersonaIcons.retry, stringResource(R.string.inbox_collab_create_refresh), onRefresh,
            enabled = !busy && roster != JLoadable.Loading)
    }
    when (roster) {
        JLoadable.Loading -> JLoading(text = stringResource(R.string.inbox_collab_create_loading))
        is JLoadable.Failed -> JNotice(roster.message, status = Status.Error, actionLabel = stringResource(R.string.inbox_retry), onAction = onRefresh)
        is JLoadable.Loaded -> {
            val rows = roster.value
            Text(
                stringResource(if (rows.isEmpty()) R.string.inbox_collab_create_empty else R.string.inbox_collab_create_hint),
                style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2,
            )
            Spacer(Modifier.height(Tokens.Space.s))
            NewGroupSeat.entries.forEachIndexed { index, seat ->
                val id = seats[seat]
                val target = id?.let(rows::get)
                val text = when {
                    id == null -> stringResource(R.string.inbox_collab_create_choose)
                    target == null -> stringResource(R.string.inbox_collab_create_missing)
                    else -> stringResource(
                        if (target.available) R.string.inbox_collab_create_target else R.string.inbox_collab_create_unavailable_target,
                        target.title, target.machineName,
                    )
                }
                JGroupItem(GroupPosition.of(index, NewGroupSeat.entries.size)) {
                    JRow(
                        stringResource(seat.label), subtitle = text, titleLines = Int.MAX_VALUE, subtitleLines = Int.MAX_VALUE,
                        enabled = !busy && (rows.isNotEmpty() || id != null), onClick = { onPick(seat) },
                    )
                }
            }
        }
    }
}
