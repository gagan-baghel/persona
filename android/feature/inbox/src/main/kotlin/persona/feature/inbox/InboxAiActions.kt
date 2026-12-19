package persona.feature.inbox

import androidx.compose.ui.res.stringResource

import androidx.compose.foundation.layout.Box
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JMenu
import persona.core.designsystem.JTextButton
import persona.core.moduleapi.SecondaryAction.InboxHandOff
import persona.core.moduleapi.SecondaryAction.InboxStatus
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.tooling.preview.Preview

/**
 * What can be done with an item besides replying by hand (iOS `InboxActionBar`, the old app's detail): "AI draft" — a
 * reply in the user's voice, edited and confirmed here — and "Hand to AI", the item handed to Persona or an Agent with a
 * request ([InboxHandOffSheet]). With [primaryAction] (the mail page's "Reply") they sit beside it as decision buttons.
 */
@Composable
internal fun InboxAiActions(
    onDraft: () -> Unit,
    onHandOff: () -> Unit,
    modifier: Modifier = Modifier,
    primaryAction: JAction? = null,
    draftEnabled: Boolean = true,
    showHandOff: Boolean = true,
) {
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.InboxDetail)
    val handOff = JAction(stringResource(R.string.inbox_hand_to_ai), PhIcons.Robot, onClick = onHandOff)
    val pinned = showHandOff && placement.pinned(InboxHandOff)
    val moved = if (showHandOff && placement.more(InboxHandOff)) listOf(handOff) else emptyList()
    if (primaryAction == null) Row(
        modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JChip(stringResource(R.string.inbox_ai_draft), icon = PhIcons.Sparkle, onClick = { if (draftEnabled) onDraft() })
        if (pinned) JChip(handOff.label, icon = handOff.icon, onClick = onHandOff)
        InboxDetailMore(moved)
    } else {
        DecisionButtons(primary = primaryAction, modifier = modifier,
            secondary = handOff.takeIf { pinned },
            more = listOf(JAction(stringResource(R.string.inbox_ai_draft), PhIcons.Sparkle, enabled = draftEnabled, onClick = onDraft)))
        InboxDetailMore(moved)
    }
}

@Composable
internal fun InboxDetailMore(actions: List<JAction>) {
    if (actions.isEmpty()) return
    var open by remember { mutableStateOf(false) }
    Box {
        JIconButton(PersonaIcons.moreMenu, stringResource(R.string.inbox_more), { open = true })
        JMenu(open, { open = false }, actions)
    }
}

@Composable
internal fun InboxStatusAction(label: String, enabled: Boolean, asText: Boolean = false, onClick: () -> Unit) {
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.InboxDetail)
    if (placement.pinned(InboxStatus)) {
        if (asText) JTextButton(label, onClick, enabled = enabled)
        else JIconButton(PersonaIcons.success, label, onClick, enabled = enabled)
    }
    if (placement.more(InboxStatus)) InboxDetailMore(listOf(JAction(label, PersonaIcons.success, enabled = enabled, onClick = onClick)))
}

@Preview(showBackground = true, widthDp = 320)
@Preview(showBackground = true, widthDp = 320, fontScale = 1.5f)
@Composable
private fun InboxAiActionsPreview() {
    PersonaTheme(dynamicColor = false) {
        InboxAiActions({}, {}, Modifier.padding(Tokens.Space.m))
    }
}
