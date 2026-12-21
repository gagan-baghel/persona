package persona.feature.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ConnectionState
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.answer.detectAutoClassifierFailure
import persona.core.domain.sort.canChangeModes
import persona.core.domain.sort.canConfigureStoppedClaudeModes
import persona.core.domain.sort.canSwitchListedModes

/**
 * Connects [detectAutoClassifierFailure] to [AutoClassifierBanner] for an active chat session.
 * Keeps dismissal scoped per session and failure ID so a newer classifier failure re-surfaces.
 */
@Composable
internal fun AutoClassifierBannerHost(
    session: Session?,
    items: List<Item>,
    controls: ChatChromeState,
    connection: ConnectionState?,
    readOnly: Boolean,
    modifier: Modifier = Modifier,
) {
    if (session == null || readOnly) return
    val failure = remember(session.key, session.assistant, session.permissionMode, session.turnError, items) {
        detectAutoClassifierFailure(session, items)
    } ?: return
    var dismissedId by remember(session.key) { mutableStateOf<String?>(null) }
    var switching by remember(session.key) { mutableStateOf(false) }
    if (dismissedId == failure.id) return
    val online = connection == null || connection == ConnectionState.Online
    val canSwitch = online && controls.available &&
        (session.canChangeModes || session.canConfigureStoppedClaudeModes || session.canSwitchListedModes)
    AutoClassifierBanner(
        canSwitch = canSwitch,
        switching = switching,
        onSwitchToAskFirst = {
            if (!canSwitch || switching) return@AutoClassifierBanner
            switching = true
            controls.run(session, ChatAction.Modes(permissionMode = "default")) {
                switching = false
            }
        },
        onDismiss = { dismissedId = failure.id },
        modifier = modifier,
    )
}

/**
 * Recovery banner shown at the top of a running Agent session when server-side auto-review
 * returns no verdict in `auto` mode (#26541, #26611).
 *
 * Offers a one-tap switch back to Ask first (`default`) when the session can change modes online,
 * or explains clearly why mode switching is currently unavailable.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun AutoClassifierBanner(
    canSwitch: Boolean,
    switching: Boolean,
    onSwitchToAskFirst: () -> Unit,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val askFirst = stringResource(R.string.chat_modes_default)
    val body = stringResource(
        if (canSwitch) R.string.chat_auto_classifier_body else R.string.chat_auto_classifier_body_offline,
        askFirst,
    )
    JCard(
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs)
            .semantics { liveRegion = LiveRegionMode.Polite }
            .testTag("chat-auto-classifier-banner"),
        padding = Tokens.Space.m,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalAlignment = Alignment.Top,
            ) {
                JIcon(
                    PersonaIcons.error,
                    contentDescription = null,
                    size = Tokens.Size.markS,
                    tint = palette.cautionText,
                    decorative = true,
                )
                Column(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    Text(
                        text = stringResource(R.string.chat_auto_classifier_title),
                        style = PersonaTheme.type.callout.copy(fontWeight = FontWeight.SemiBold),
                        color = palette.ink,
                    )
                    Text(
                        text = body,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                }
                JIconButton(
                    icon = PersonaIcons.close,
                    contentDescription = stringResource(R.string.chat_auto_classifier_dismiss),
                    onClick = onDismiss,
                    modifier = Modifier.testTag("chat-auto-classifier-dismiss"),
                    raised = false,
                    tint = palette.ink3,
                )
            }
            if (canSwitch) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JButton(
                        text = stringResource(R.string.chat_auto_classifier_switch, askFirst),
                        onClick = onSwitchToAskFirst,
                        modifier = Modifier.testTag("chat-auto-classifier-switch"),
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Small,
                        enabled = !switching,
                        loading = switching,
                    )
                }
            } else {
                Text(
                    text = stringResource(R.string.chat_auto_classifier_unavailable),
                    modifier = Modifier.testTag("chat-auto-classifier-unavailable"),
                    style = PersonaTheme.type.caption,
                    color = palette.cautionText,
                )
            }
        }
    }
}
