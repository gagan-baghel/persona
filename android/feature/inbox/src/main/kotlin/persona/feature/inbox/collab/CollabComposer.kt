package persona.feature.inbox.collab

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import persona.core.contracts.generated.GroupMember
import persona.core.contracts.generated.ParticipantID
import persona.core.designsystem.ComposerFrame
import persona.core.designsystem.ComposerTextField
import persona.core.designsystem.JAction
import persona.core.designsystem.JButton
import persona.core.designsystem.JCheckbox
import persona.core.designsystem.JChip
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JMenu
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.SendButton
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.moduleapi.SecondaryAction.CollaborationMentions
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.feature.inbox.R

/** The draft owns the selected seats separately from anything the user types, including literal @mentions. */
@Composable
internal fun CollabComposer(
    text: String,
    selected: List<ParticipantID>,
    members: List<GroupMember>,
    enabled: Boolean,
    sending: Boolean,
    onText: (String) -> Unit,
    onToggle: (ParticipantID) -> Unit,
    onSend: () -> Unit,
    showHint: Boolean = true,
    allowEdit: Boolean = enabled,
) {
    val focus = remember { FocusRequester() }
    val keyboard = LocalSoftwareKeyboardController.current
    val editable = allowEdit && !sending
    val placeholder = stringResource(R.string.inbox_collab_chat_placeholder)
    ComposerFrame(
        onBlankTap = { if (editable) { focus.requestFocus(); keyboard?.show() } },
        leading = { if (members.isNotEmpty()) MentionPicker(selected, members, editable, onToggle) },
        accessory = {
            // A hidden placement must never make an existing draft's recipients invisible or impossible to remove.
            if (selected.isNotEmpty()) SelectedMentions(selected, members, editable, onToggle)
            else if (showHint) Text(stringResource(R.string.inbox_collab_chat_hint), style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2, modifier = Modifier.padding(horizontal = Tokens.Space.s))
        },
        trailing = { SendButton(onClick = onSend, enabled = enabled && editable && text.isNotBlank(), loading = sending) },
    ) {
        ComposerTextField(text, onText, placeholder,
            Modifier.focusRequester(focus).semantics { contentDescription = placeholder }, enabled = editable, maxLines = 3)
    }
}

@Composable
private fun MentionPicker(
    selected: List<ParticipantID>,
    members: List<GroupMember>,
    editable: Boolean,
    onToggle: (ParticipantID) -> Unit,
) {
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.Messages)
    val label = stringResource(R.string.inbox_collab_chat_mention)
    val count = selected.size
    val recipients = pluralStringResource(R.plurals.inbox_collab_chat_selected, count, count)
    val badge = Modifier.semantics { if (count > 0) stateDescription = recipients }
    var choosing by remember(placement, editable) { mutableStateOf(false) }
    if (placement.pinned(CollaborationMentions)) {
        JIconButton(PersonaIcons.mention, label, onClick = { choosing = true }, modifier = badge, enabled = editable, count = count)
    } else if (placement.more(CollaborationMentions)) {
        var more by remember(editable) { mutableStateOf(false) }
        Box {
            JIconButton(PersonaIcons.more, stringResource(R.string.inbox_collab_chat_more),
                onClick = { more = true }, modifier = badge, enabled = editable, count = count)
            JMenu(expanded = more, onDismiss = { more = false },
                actions = listOf(JAction(label, PersonaIcons.mention) { choosing = true }))
        }
    }
    if (choosing) JSheet(onDismiss = { choosing = false }, title = label) {
        LazyColumn(Modifier.weight(1f, fill = false)) {
            items(members, key = { it.participantId.raw }) { member ->
                val id = member.participantId
                val checked = id in selected
                JRow(
                    title = member.displayName.ifBlank { id.raw },
                    subtitle = stringResource(R.string.inbox_collab_chat_handle, id.raw),
                    titleLines = 2,
                    role = Role.Checkbox,
                    trailing = { JCheckbox(checked, onCheckedChange = null) },
                    onClick = { onToggle(id) },
                )
            }
        }
        JButton(stringResource(R.string.inbox_collab_chat_done), onClick = { choosing = false },
            modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.m))
    }
}

@Composable
private fun SelectedMentions(
    selected: List<ParticipantID>,
    members: List<GroupMember>,
    editable: Boolean,
    onToggle: (ParticipantID) -> Unit,
) {
    BoxWithConstraints(Modifier.fillMaxWidth()) {
        val limit = if (selected.size > 1) (maxWidth - Tokens.MinTouch.android).coerceAtLeast(Tokens.MinTouch.android) else maxWidth
        LazyRow(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            items(selected.distinct(), key = { it.raw }) { id ->
                val name = members.firstOrNull { it.participantId == id }?.displayName?.takeIf(String::isNotBlank) ?: id.raw
                val remove = stringResource(R.string.inbox_collab_chat_remove, name)
                val short = NewGroupSeat.entries.firstOrNull { selected.size > 1 && it.id == id }?.label
                JChip(
                    text = if (short != null) stringResource(short) else name,
                    modifier = Modifier.widthIn(max = limit).heightIn(min = Tokens.MinTouch.android)
                        .semantics { if (editable) contentDescription = remove },
                    accent = true,
                    icon = if (short != null) null else PersonaIcons.mention,
                    trailingIcon = if (editable) PersonaIcons.close else null,
                    boundedLabel = true,
                    role = Role.Button,
                    onClick = if (editable) ({ onToggle(id) }) else null,
                )
            }
        }
    }
}
