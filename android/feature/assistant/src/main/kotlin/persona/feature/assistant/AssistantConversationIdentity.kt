package persona.feature.assistant

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.designsystem.AppStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JIcon
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.pagePadding

/**
 * The three-tier identity of an open Assistant conversation:
 * - [Main]: the main conversation (minimal chrome: no top banner, default composer placeholder).
 * - [PinnedLeader]: a pinned direction lead (accented top banner with Pinned badge, direction title,
 *   back-to-main shortcut, targeted composer placeholder, and synced wide top-bar title).
 * - [SideChat]: an ordinary non-main conversation (quiet top banner with title and back-to-main shortcut).
 * - [None]: blank, demo, Health, Space, or built-in background supervisor contexts that keep their own chrome.
 */
internal sealed interface AssistantConversationIdentity {
    data object None : AssistantConversationIdentity
    data object Main : AssistantConversationIdentity

    sealed interface Banner : AssistantConversationIdentity {
        val title: String
    }

    data class PinnedLeader(override val title: String) : Banner
    data class SideChat(override val title: String) : Banner
}

/**
 * Resolves the active conversation's identity from the same snapshot fields used by [conversationGroups]:
 * main chat first, then pinned leaders (excluding [AssistantSnapshot.backgroundSupervisor] and archived chats),
 * then ordinary side chats. Demo, Health, Space, and built-in background supervisor chats return [AssistantConversationIdentity.None].
 */
internal fun resolveAssistantConversationIdentity(
    active: SessionKey?,
    snapshot: AssistantSnapshot,
    words: ConversationWords,
    onHealthChat: Boolean = false,
    onSpaceChat: String? = null,
    demo: Boolean = false,
): AssistantConversationIdentity {
    if (active == null || demo) return AssistantConversationIdentity.None
    val session = snapshot.conversations.firstOrNull { it.key == active }
    if (onHealthChat || session?.isHealth == true) return AssistantConversationIdentity.None
    if (onSpaceChat != null || !session?.space.isNullOrBlank()) return AssistantConversationIdentity.None
    if (active == snapshot.mainSession) return AssistantConversationIdentity.Main
    val background = snapshot.backgroundSupervisor?.takeIf(String::isNotBlank)
    if (active.sessionId == background) return AssistantConversationIdentity.None
    val isLeader = active.sessionId in snapshot.leaders && session?.archived != true
    if (isLeader) {
        val title = snapshot.directionNames[active.sessionId]?.trim()?.takeIf(String::isNotEmpty)
            ?: session?.conversationTitle(words)
            ?: words.untitled
        return AssistantConversationIdentity.PinnedLeader(title)
    }
    val title = session?.conversationTitle(words) ?: words.untitled
    return AssistantConversationIdentity.SideChat(title)
}

/** Whether the top identity bar can offer a one-tap shortcut back to the main conversation. */
internal fun canReturnToMainConversation(
    active: SessionKey?,
    mainSession: SessionKey?,
    hasPendingMainMessages: Boolean = false,
): Boolean = active != null && ((mainSession != null && active != mainSession) || hasPendingMainMessages)

/** Top bar title shown when [LocalHomeChrome] is absent or hides the tab switcher (wide/merged chrome). */
internal fun assistantTopBarTitle(
    identity: AssistantConversationIdentity,
    assistantName: String,
): String = when (identity) {
    is AssistantConversationIdentity.PinnedLeader -> identity.title
    else -> assistantName
}

/**
 * The conversation's own name for titling a share link (#27823):
 * - Main chat: the main chat's shown name ([mainTitle]).
 * - Pinned direction leader: the direction's shown name (`directionNames[sessionId]`).
 * - Ordinary / other assistant conversation: its shown [conversationTitle] (formatting handoff/forward tags),
 *   or empty when it falls back to the untitled placeholder ([ConversationWords.untitled]).
 */
internal fun assistantShareTitle(
    active: SessionKey,
    onMain: Boolean,
    snapshot: AssistantSnapshot,
    words: ConversationWords,
    mainTitle: String,
): String {
    if (onMain) return mainTitle.trim()
    val directionName = snapshot.directionNames[active.sessionId]?.trim()?.takeIf(String::isNotEmpty)
    if (directionName != null) return directionName
    val shown = snapshot.conversations.firstOrNull { it.key == active } ?: return ""
    val conversationName = shown.conversationTitle(words).trim()
    return if (conversationName.isEmpty() || conversationName == words.untitled) "" else conversationName
}

private const val PinnedBorderAlpha = 0.24f

/**
 * Compact conversation identity strip placed directly below the top bar for non-main conversations.
 * [AssistantConversationIdentity.PinnedLeader] receives an accented Pinned badge and prominent title;
 * [AssistantConversationIdentity.SideChat] stays visually quieter so the three tiers remain distinct.
 */
@Composable
internal fun AssistantConversationIdentityBar(
    identity: AssistantConversationIdentity.Banner,
    onBackToMain: (() -> Unit)?,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val style = PersonaTheme.style
    val shape = PersonaTheme.shapes.controlShape
    val pinned = identity is AssistantConversationIdentity.PinnedLeader
    val containerFill = if (pinned) palette.accentSoft else palette.statusSurface
    val borderColor = if (pinned && style != AppStyle.Brief) palette.accent.copy(alpha = PinnedBorderAlpha) else palette.line
    val badgeTint = if (style == AppStyle.Brief) palette.ink else palette.accent
    Row(
        modifier
            .fillMaxWidth()
            .padding(horizontal = pagePadding, vertical = Tokens.Space.xs)
            .clip(shape)
            .background(containerFill)
            .border(Tokens.Size.hairline, borderColor, shape)
            .heightIn(min = Tokens.Size.slimBar)
            .padding(
                start = Tokens.Space.m,
                end = if (onBackToMain != null) Tokens.Space.xs else Tokens.Space.m,
                top = Tokens.Space.xxs,
                bottom = Tokens.Space.xxs,
            )
            .testTag("assistant-conversation-identity-bar"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (pinned) {
            Row(
                Modifier
                    .clip(PersonaTheme.shapes.chipShape)
                    .background(palette.surface)
                    .border(Tokens.Size.hairline, borderColor, PersonaTheme.shapes.chipShape)
                    .padding(horizontal = Tokens.Space.sm, vertical = Tokens.Space.xxs)
                    .testTag("assistant-identity-pinned-badge"),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JIcon(
                    PersonaIcons.goal,
                    contentDescription = null,
                    size = Tokens.Size.markXS,
                    tint = badgeTint,
                    selected = true,
                )
                Text(
                    stringResource(R.string.assistant_direction_badge),
                    style = PersonaTheme.type.micro,
                    fontWeight = FontWeight.SemiBold,
                    color = badgeTint,
                    maxLines = 1,
                )
            }
        } else {
            JIcon(
                PersonaIcons.conversation,
                contentDescription = null,
                modifier = Modifier.testTag("assistant-identity-side-icon"),
                size = Tokens.Size.markS,
                tint = palette.ink3,
                decorative = true,
            )
        }
        Text(
            identity.title,
            modifier = Modifier.weight(1f).testTag("assistant-identity-title"),
            style = if (pinned) PersonaTheme.type.callout else PersonaTheme.type.caption,
            fontWeight = if (pinned) FontWeight.SemiBold else FontWeight.Medium,
            color = if (pinned) palette.ink else palette.ink2,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        if (onBackToMain != null) {
            JButton(
                text = stringResource(R.string.assistant_identity_back_to_main),
                onClick = onBackToMain,
                modifier = Modifier.testTag("assistant-identity-back-main"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                icon = PersonaIcons.home,
            )
        }
    }
}
