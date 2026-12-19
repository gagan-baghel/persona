package persona.feature.assistant

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.stringResource
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.designsystem.JDialog

/** Whether [session] is an active leader conversation whose menu archive needs explicit confirmation. */
internal fun isLeaderArchiveTarget(session: Session, snapshot: AssistantSnapshot): Boolean =
    !session.archived &&
        session.sessionId != snapshot.backgroundSupervisor?.takeIf(String::isNotBlank) &&
        session.sessionId in snapshot.leaders

/** Whether a pending leader-archive confirmation [pending] is still valid in [snapshot] and not already archiving. */
internal fun isPendingLeaderArchiveStillValid(
    pending: Session,
    snapshot: AssistantSnapshot,
    archiving: Set<SessionKey>,
): Boolean = pending.key !in archiving &&
    snapshot.conversations.any { it.key == pending.key && !it.archived } &&
    isLeaderArchiveTarget(pending, snapshot)

/**
 * Confirmation dialog before archiving a leader conversation from its menu.
 *
 * Archiving a leader conversation also ends its direction role on the hub and unarchiving later does not restore it
 * automatically, so menu-triggered archive asks once before calling the archive API.
 */
@Composable
internal fun LeaderArchiveConfirmDialog(
    pending: Session?,
    snapshot: AssistantSnapshot,
    archiving: Set<SessionKey>,
    words: ConversationWords,
    enabled: Boolean,
    active: SessionKey?,
    scopeKey: Any? = null,
    drawerOpen: Boolean? = null,
    sidebarVisible: Boolean? = null,
    onDismiss: () -> Unit,
    onConfirm: (Session) -> Unit,
) {
    val latestPending = rememberUpdatedState(pending)
    val latestDismiss = rememberUpdatedState(onDismiss)
    var lastActive by remember { mutableStateOf(active) }
    var lastScopeKey by remember { mutableStateOf(scopeKey) }
    var wasDrawerOpen by remember { mutableStateOf(drawerOpen) }
    var wasSidebarVisible by remember { mutableStateOf(sidebarVisible) }
    LaunchedEffect(active, scopeKey, drawerOpen, sidebarVisible) {
        val activeChanged = lastActive != active
        val scopeChanged = lastScopeKey != scopeKey
        val drawerClosed = wasDrawerOpen == true && drawerOpen == false
        val sidebarHidden = wasSidebarVisible == true && sidebarVisible == false
        lastActive = active
        lastScopeKey = scopeKey
        wasDrawerOpen = drawerOpen
        wasSidebarVisible = sidebarVisible
        if ((activeChanged || scopeChanged || drawerClosed || sidebarHidden) && latestPending.value != null) {
            latestDismiss.value()
        }
    }
    val valid = pending?.takeIf { enabled && isPendingLeaderArchiveStillValid(it, snapshot, archiving) }
    LaunchedEffect(pending, valid) {
        if (pending != null && valid == null) latestDismiss.value()
    }
    val target = valid ?: return
    val title = snapshot.directionNames[target.sessionId]?.takeIf { it.isNotBlank() } ?: target.conversationTitle(words)
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.assistant_archive_leader_title),
        text = stringResource(R.string.assistant_archive_leader_text, title),
        confirmEnabled = target.key !in archiving,
        confirm = stringResource(R.string.assistant_archive) to { onConfirm(target) },
        dismiss = stringResource(R.string.assistant_cancel) to onDismiss,
    )
}

/** Pending explicit direction-role transition awaiting user confirmation (#31269). */
internal sealed interface DirectionActionConfirm {
    val session: Session

    data class Make(override val session: Session) : DirectionActionConfirm
    data class End(override val session: Session) : DirectionActionConfirm
    data class EndAndPin(override val session: Session) : DirectionActionConfirm
}

/** Shared confirmation dialog for direction transitions: make direction, end direction, or convert direction to pinned. */
@Composable
internal fun DirectionActionConfirmDialog(
    pending: DirectionActionConfirm?,
    directionNames: Map<String, String>,
    words: ConversationWords,
    busy: Boolean,
    onDismiss: () -> Unit,
    onConfirm: (DirectionActionConfirm) -> Unit,
) {
    val target = pending ?: return
    val title = directionNames[target.session.sessionId]?.takeIf(String::isNotBlank)
        ?: target.session.conversationTitle(words)
    val (dialogTitle, dialogText, confirmLabel) = when (target) {
        is DirectionActionConfirm.Make -> Triple(
            stringResource(R.string.assistant_make_leader_title),
            stringResource(R.string.assistant_make_leader_text),
            stringResource(R.string.assistant_make_leader_confirm),
        )
        is DirectionActionConfirm.End -> Triple(
            stringResource(R.string.assistant_end_leader_title),
            stringResource(R.string.assistant_end_leader_text, title),
            stringResource(R.string.assistant_end_leader_confirm),
        )
        is DirectionActionConfirm.EndAndPin -> Triple(
            stringResource(R.string.assistant_convert_direction_to_pin_title),
            stringResource(R.string.assistant_convert_direction_to_pin_text, title),
            stringResource(R.string.assistant_convert_direction_to_pin_confirm),
        )
    }
    JDialog(
        onDismiss = { if (!busy) onDismiss() },
        title = dialogTitle,
        text = dialogText,
        confirmEnabled = !busy,
        confirm = confirmLabel to { onConfirm(target) },
        dismiss = stringResource(R.string.assistant_cancel) to { if (!busy) onDismiss() },
    )
}
