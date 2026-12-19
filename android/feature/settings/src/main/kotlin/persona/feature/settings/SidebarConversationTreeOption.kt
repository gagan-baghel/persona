package persona.feature.settings

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JCard
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.PersonaFace
import persona.core.designsystem.PersonaState
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.SpinnerTokens
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon

@Composable
internal fun SidebarConversationTreeOption(store: AppStyleStore) {
    val enabled by store.sidebarConversationTreeEnabled.collectAsState()
    Column(Modifier.testTag("settings-sidebar-conversation-tree-option")) {
        JGroupItem(GroupPosition.Single) {
            JSwitchRow(
                title = stringResource(R.string.settings_sidebar_conversation_tree),
                checked = enabled,
                onCheckedChange = store::setSidebarConversationTreeEnabled,
                modifier = Modifier.testTag("settings-sidebar-conversation-tree"),
                subtitle = stringResource(R.string.settings_sidebar_conversation_tree_hint),
                subtitleLines = Int.MAX_VALUE,
                titleLines = Int.MAX_VALUE,
            )
        }
        SidebarConversationTreePreview(enabled)
    }
}

/** A miniature using the same sample chats in both modes, without needing a paired server. */
@Composable
private fun SidebarConversationTreePreview(enabled: Boolean) {
    val palette = PersonaTheme.palette
    val workColor = palette.status(Status.Working).dot
    JCard(modifier = Modifier.padding(top = Tokens.Space.s), padding = Tokens.Space.s) {
        Text(
            stringResource(
                if (enabled) R.string.settings_sidebar_conversation_preview_after
                else R.string.settings_sidebar_conversation_preview_before,
            ),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
        )
        Column(
            Modifier.padding(top = Tokens.Space.xs).clearAndSetSemantics {},
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            PreviewRow(stringResource(R.string.settings_src_model_overview_main_chat), disclosure = enabled) {
                Box(Modifier.size(Tokens.Size.wellXS), contentAlignment = Alignment.Center) {
                    PersonaFace(PersonaState.Idle, size = Tokens.Size.iconXS, pack = null)
                    if (enabled) JSpinner(Modifier.size(Tokens.Size.wellXS), workColor, SpinnerTokens.compactStroke)
                }
            }
            if (enabled) PreviewChild(R.string.settings_sidebar_conversation_preview_task, PersonaIcons.taskPlan)
            PreviewRow(stringResource(R.string.settings_sidebar_conversation_preview_recent), disclosure = enabled) {
                Box(Modifier.size(Tokens.Size.wellXS), contentAlignment = Alignment.Center) {
                    JStatusDot(if (enabled) Status.Working else Status.Idle, breathes = false)
                }
            }
            if (enabled) PreviewChild(R.string.settings_sidebar_conversation_preview_agent, PersonaIcons.agents)
        }
    }
}

@Composable
private fun PreviewRow(title: String, disclosure: Boolean, mark: @Composable () -> Unit) {
    Row(
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (disclosure) JIcon(PersonaIcons.expand, size = Tokens.Size.markXS, tint = PersonaTheme.palette.ink3)
        mark()
        Text(title, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun PreviewChild(@StringRes titleRes: Int, icon: PhIcon) {
    Row(
        Modifier.padding(start = Tokens.Space.xl),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        JIcon(icon, size = Tokens.Size.markS, tint = PersonaTheme.palette.ink3)
        Text(stringResource(titleRes), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}
