package persona.feature.inbox.collab

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import persona.core.contracts.api.CollabCandidate
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.inbox.R

/** Search the whole snapshot, keeping Persona chats first and the manager's order within each section. */
internal fun collabSeatChoices(rows: Collection<CollabCandidate>, query: String): Pair<List<CollabCandidate>, List<CollabCandidate>> {
    val text = query.trim()
    return rows.filter {
        it.title.contains(text, ignoreCase = true) || it.machineName.contains(text, ignoreCase = true)
    }.partition { it.persona }
}

@Composable
internal fun CollabSeatPicker(
    seat: NewGroupSeat,
    rows: Map<String, CollabCandidate>,
    seats: Map<NewGroupSeat, String>,
    onDismiss: () -> Unit,
    onSelect: (String?) -> Unit,
) {
    var query by rememberSaveable(seat) { mutableStateOf("") }
    val (chats, coding) = remember(rows, query) { collabSeatChoices(rows.values, query) }
    val selected = seats[seat]
    val taken = remember(seats, seat) { (seats - seat).entries.associate { it.value to it.key } }
    JSheet(onDismiss, title = stringResource(R.string.inbox_collab_create_pick_for, stringResource(seat.label))) {
        Column(Modifier.fillMaxWidth().imePadding()) {
            Row(
                Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JIconButton(PersonaIcons.back, stringResource(persona.core.designsystem.R.string.designsystem_back), onDismiss)
                JSearchField(query, { query = it }, stringResource(R.string.inbox_collab_create_search),
                    Modifier.weight(1f).testTag("collab-create-search"))
            }
            LazyColumn(Modifier.weight(1f, fill = false).fillMaxWidth()) {
                if (selected != null && query.isBlank()) item {
                    JRow(stringResource(R.string.inbox_collab_create_leave_empty), leadingIcon = PersonaIcons.clear,
                        titleLines = Int.MAX_VALUE, chevron = false, onClick = { onSelect(null) })
                }
                if (chats.isEmpty() && coding.isEmpty()) item {
                    JNotice(stringResource(if (query.isBlank()) R.string.inbox_collab_create_empty else R.string.inbox_collab_create_no_match),
                        Modifier.padding(top = Tokens.Space.m))
                }
                seatChoices(chats, R.string.inbox_collab_create_persona, selected, taken, onSelect)
                seatChoices(coding, R.string.inbox_collab_create_coding, selected, taken, onSelect)
            }
        }
    }
}

private fun LazyListScope.seatChoices(
    rows: List<CollabCandidate>,
    @androidx.annotation.StringRes heading: Int,
    selected: String?,
    taken: Map<String, NewGroupSeat>,
    onSelect: (String) -> Unit,
) {
    if (rows.isEmpty()) return
    item { JSectionHeader(stringResource(heading)) }
    itemsIndexed(rows, key = { _, agent -> agent.selectionId }) { index, agent ->
        val id = agent.selectionId
        val used = taken[id]
        val enabled = agent.available && used == null
        val subtitle = when {
            used != null -> stringResource(R.string.inbox_collab_create_taken, agent.machineName, stringResource(used.label))
            !agent.available -> stringResource(R.string.inbox_collab_create_unavailable, agent.machineName)
            else -> agent.machineName
        }
        JGroupItem(GroupPosition.of(index, rows.size)) {
            JRow(
                agent.title, subtitle = subtitle, titleLines = Int.MAX_VALUE, subtitleLines = Int.MAX_VALUE,
                role = Role.RadioButton, enabled = enabled, selected = selected == id,
                trailing = { JRadio(selected == id, null, enabled = enabled) },
                onClick = { if (enabled) onSelect(id) },
            )
        }
    }
}
