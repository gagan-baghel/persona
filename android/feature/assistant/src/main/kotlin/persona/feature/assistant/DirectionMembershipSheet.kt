package persona.feature.assistant

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.Session
import persona.core.contracts.api.AssistantSnapshot
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/** Active direction target shown in [DirectionMembershipSheet]. */
internal data class DirectionChoice(
    val id: String,
    val name: String,
)

/** Finds which active direction currently holds [session] as a filed session in [snapshot.directionTree], if any. */
internal fun filedDirectionIdOf(snapshot: AssistantSnapshot, session: Session): String? {
    val tree = snapshot.directionTree ?: return null
    return tree.leaders.firstOrNull { direction ->
        direction.id != session.sessionId &&
            direction.sessions.any { filed ->
                filed.sessionId == session.sessionId &&
                    (filed.machineId.isBlank() || session.machineId.isBlank() || filed.machineId == session.machineId)
            }
    }?.id
}

/** Active non-external directions that [session] may be filed under. */
internal fun directionChoicesFor(
    snapshot: AssistantSnapshot,
    session: Session,
    words: ConversationWords,
): List<DirectionChoice> {
    val background = snapshot.backgroundSupervisor?.takeIf(String::isNotBlank)
    val byId = snapshot.conversations.associateBy { it.sessionId }
    return snapshot.leaders.asSequence()
        .filter { it.isNotBlank() && it != background && it != session.sessionId && snapshot.externalDirection(it) == null }
        .distinct()
        .map { id ->
            val name = snapshot.directionNames[id]?.takeIf(String::isNotBlank)
                ?: byId[id]?.conversationTitle(words)
                ?: words.untitled
            DirectionChoice(id = id, name = name)
        }
        .toList()
}

private enum class MembershipConfirm { Make, End }

/**
 * Unified 3-state Direction membership sheet for orthogonal pins mode (#32533):
 * 1. Standalone chat (ordinary chat, neither a direction nor filed under one).
 * 2. File under an existing direction (searchable list of active directions).
 * 3. Standalone direction (promote with inline confirmation, or view active direction and end with inline confirmation).
 */
@Composable
internal fun DirectionMembershipSheet(
    session: Session?,
    snapshot: AssistantSnapshot,
    words: ConversationWords,
    onDismiss: () -> Unit,
    onMakeDirection: (Session) -> Unit,
    onEndDirection: (Session) -> Unit,
    onFileToDirection: (Session, String, String?) -> Unit,
) {
    val target = session ?: return
    val isLeader = target.sessionId in snapshot.leaders
    val currentFiledId = remember(snapshot, target) { filedDirectionIdOf(snapshot, target) }
    val choices = remember(snapshot, target, words) { directionChoicesFor(snapshot, target, words) }
    var search by remember(target.key) { mutableStateOf("") }
    var confirming by remember(target.key) { mutableStateOf<MembershipConfirm?>(null) }
    val filteredChoices = remember(choices, search) {
        val q = search.trim()
        if (q.isEmpty()) choices else choices.filter { it.name.contains(q, ignoreCase = true) }
    }
    val sessionTitle = snapshot.directionNames[target.sessionId]?.takeIf(String::isNotBlank)
        ?: target.conversationTitle(words)

    val onConfirm: () -> Unit = {
        when (confirming) {
            MembershipConfirm.Make -> {
                confirming = null
                onDismiss()
                onMakeDirection(target)
            }
            MembershipConfirm.End -> {
                confirming = null
                onDismiss()
                onEndDirection(target)
            }
            null -> Unit
        }
    }
    val onCancel: () -> Unit = { confirming = null }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.assistant_direction_membership_title),
        scrollable = true,
        modifier = Modifier.testTag("direction-membership-sheet"),
    ) {
        Text(
            text = sessionTitle,
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Spacer(Modifier.height(Tokens.Space.m))

        // 1. Standalone chat
        val isStandalone = !isLeader && currentFiledId == null
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(R.string.assistant_direction_assign_standalone),
                subtitle = stringResource(R.string.assistant_direction_assign_standalone_desc),
                leadingIcon = PersonaIcons.conversation,
                trailing = if (isStandalone) ({
                    JIcon(PersonaIcons.done, null, tint = PersonaTheme.palette.accent, decorative = true)
                }) else null,
                chevron = false,
                selected = isStandalone,
                onClick = {
                    when {
                        isLeader -> confirming = MembershipConfirm.End
                        currentFiledId != null -> {
                            onDismiss()
                            onFileToDirection(target, "", null)
                        }
                        else -> onDismiss()
                    }
                },
                modifier = Modifier.testTag("direction-membership-standalone"),
            )
        }

        // 2. File under an existing direction (for non-leader conversations)
        if (!isLeader) {
            Spacer(Modifier.height(Tokens.Space.m))
            Text(
                text = stringResource(R.string.assistant_direction_assign_filed),
                style = PersonaTheme.type.label,
                color = PersonaTheme.palette.ink,
            )
            Text(
                text = stringResource(R.string.assistant_direction_assign_filed_desc),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
                modifier = Modifier.padding(top = Tokens.Space.xxs),
            )
            if (choices.size > 3) {
                Spacer(Modifier.height(Tokens.Space.s))
                JTextField(
                    value = search,
                    onValueChange = { search = it },
                    placeholder = stringResource(R.string.assistant_direction_assign_search),
                    modifier = Modifier.fillMaxWidth().testTag("direction-membership-search"),
                )
            }
            Spacer(Modifier.height(Tokens.Space.s))
            if (filteredChoices.isEmpty()) {
                Text(
                    text = stringResource(R.string.assistant_direction_none_available),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                    modifier = Modifier.padding(vertical = Tokens.Space.xs),
                )
            } else {
                Column {
                    filteredChoices.forEachIndexed { index, choice ->
                        val isCurrent = choice.id == currentFiledId
                        JGroupItem(GroupPosition.of(index, filteredChoices.size)) {
                            JRow(
                                title = choice.name,
                                leadingIcon = PersonaIcons.goal,
                                trailing = if (isCurrent) ({
                                    JIcon(PersonaIcons.done, null, tint = PersonaTheme.palette.accent, decorative = true)
                                }) else null,
                                chevron = false,
                                selected = isCurrent,
                                onClick = {
                                    onDismiss()
                                    if (!isCurrent) onFileToDirection(target, choice.id, choice.name)
                                },
                                modifier = Modifier.testTag("direction-membership-file-${choice.id}"),
                            )
                        }
                    }
                }
            }
        }

        // 3. Standalone direction / Active direction
        Spacer(Modifier.height(Tokens.Space.m))
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(
                    if (isLeader) R.string.assistant_direction_assign_active_title
                    else R.string.assistant_direction_assign_direction,
                ),
                subtitle = stringResource(
                    if (isLeader) R.string.assistant_direction_assign_active_desc
                    else R.string.assistant_direction_assign_direction_desc,
                ),
                leadingIcon = PersonaIcons.goal,
                trailing = if (isLeader) ({
                    JIcon(PersonaIcons.done, null, tint = PersonaTheme.palette.accent, decorative = true)
                }) else null,
                chevron = false,
                selected = isLeader,
                onClick = {
                    confirming = if (isLeader) MembershipConfirm.End else MembershipConfirm.Make
                },
                modifier = Modifier.testTag("direction-membership-leader"),
            )
        }

        // Inline confirmation for Make / End direction
        confirming?.let { pending ->
            Spacer(Modifier.height(Tokens.Space.m))
            Text(
                text = stringResource(
                    if (pending == MembershipConfirm.Make) R.string.assistant_direction_assign_direction_confirm_detail
                    else R.string.assistant_direction_assign_end_confirm_detail,
                ),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
                modifier = Modifier.testTag("direction-membership-confirm-detail"),
            )
            Spacer(Modifier.height(Tokens.Space.s))
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.assistant_cancel),
                    onClick = onCancel,
                    kind = JButtonKind.Secondary,
                    modifier = Modifier.weight(1f).testTag("direction-membership-confirm-cancel"),
                )
                JButton(
                    text = stringResource(
                        if (pending == MembershipConfirm.Make) R.string.assistant_make_leader_confirm
                        else R.string.assistant_end_leader_confirm,
                    ),
                    onClick = onConfirm,
                    kind = JButtonKind.Primary,
                    modifier = Modifier.weight(1f).testTag("direction-membership-confirm-submit"),
                )
            }
        }

        if (isLeader && confirming == null) {
            Spacer(Modifier.height(Tokens.Space.s))
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(R.string.assistant_end_leader),
                    leadingIcon = PersonaIcons.close,
                    chevron = false,
                    onClick = { confirming = MembershipConfirm.End },
                    modifier = Modifier.testTag("direction-membership-end-trigger"),
                )
            }
        }

        Spacer(Modifier.height(Tokens.Space.m))
        JButton(
            text = stringResource(R.string.assistant_cancel),
            onClick = onDismiss,
            kind = JButtonKind.Secondary,
            modifier = Modifier.fillMaxWidth().testTag("direction-membership-close"),
        )
    }
}
