package persona.core.designsystem

import android.content.res.Resources
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import java.time.Instant
import java.util.Locale
import persona.core.contracts.StandingAuthorization
import persona.core.contracts.parseTime
import persona.core.domain.answer.AgentCommunicationGrants

/**
 * Full-scope inspection card for an owner-confirmed Agent communication grant (`#22464`, `#22499`).
 * Exposes every scope dimension (topic, channel/sender identity, send+read capabilities, explicit recipients,
 * exact machine/session binding, optional task fence, expiry, group/everyone flags, and source) without
 * collapsing them into a vague summary.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun AgentCommunicationGrantCard(
    grant: StandingAuthorization,
    machineDisplayName: String? = null,
    busy: Boolean = false,
    revoking: Boolean = false,
    onRevokeClick: () -> Unit,
    modifier: Modifier = Modifier,
    onClick: (() -> Unit)? = null,
    now: Instant = Instant.now(),
) {
    val summary = AgentCommunicationGrants.summarize(grant, machineDisplayName, now) ?: return
    val resources = LocalContext.current.resources
    val palette = PersonaTheme.palette
    val channelLabel = agentCommChannelLabel(summary.channel, resources)
    val identityLabel = agentCommIdentityLabel(summary.identity, resources)
    val expiresText = agentCommFormatTimestamp(summary.expiresAt, resources)
    val sourceLabel = summary.source.takeIf(String::isNotBlank)?.let { agentCommSourceLabel(it, resources) }
    val agentText = listOf(summary.machineLabel, summary.sessionId).filter(String::isNotBlank).joinToString(" / ")

    JCard(
        modifier = modifier.fillMaxWidth().testTag("agent-comm-grant-card-${summary.grantId}"),
        onClick = onClick,
        status = if (summary.expired) Status.NeedsYou else null,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JTag(
                    text = identityLabel,
                    status = if (summary.identity == "user") Status.NeedsYou else Status.Unknown,
                )
                JTag(
                    text = stringResource(
                        if (summary.expired) R.string.designsystem_agent_comm_status_expired
                        else R.string.designsystem_agent_comm_status_active,
                    ),
                    status = if (summary.expired) Status.NeedsYou else Status.Unread,
                )
                summary.todoId?.let { todoId ->
                    JTag(
                        text = stringResource(R.string.designsystem_agent_comm_task_badge, todoId),
                        status = Status.Working,
                    )
                }
            }

            if (summary.topic.isNotEmpty()) {
                ScopeField(
                    label = stringResource(R.string.designsystem_agent_comm_label_topic),
                    value = summary.topic,
                    prominent = true,
                )
            }

            ScopeField(
                label = stringResource(R.string.designsystem_agent_comm_label_channel),
                value = if (channelLabel.isNotEmpty()) {
                    stringResource(R.string.designsystem_agent_comm_channel_sender, channelLabel, identityLabel)
                } else {
                    identityLabel
                },
            )

            ScopeField(
                label = stringResource(R.string.designsystem_agent_comm_label_capabilities),
                value = stringResource(
                    if (summary.canSend) R.string.designsystem_agent_comm_capabilities_send_read
                    else R.string.designsystem_agent_comm_capabilities_read_only,
                ),
            )

            if (summary.recipients.isNotEmpty()) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Text(
                        text = stringResource(R.string.designsystem_agent_comm_label_recipients),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        summary.recipients.forEach { recipient ->
                            JTag(text = recipient)
                        }
                    }
                }
            }

            if (agentText.isNotEmpty()) {
                ScopeField(
                    label = stringResource(R.string.designsystem_agent_comm_label_agent),
                    value = agentText,
                    code = true,
                )
            }

            summary.todoId?.let { todoId ->
                ScopeField(
                    label = stringResource(R.string.designsystem_agent_comm_label_task),
                    value = todoId,
                    code = true,
                    note = stringResource(R.string.designsystem_agent_comm_until_task_done),
                )
            }

            if (expiresText != null) {
                ScopeField(
                    label = stringResource(R.string.designsystem_agent_comm_label_expires),
                    value = expiresText,
                )
            }

            ScopeField(
                label = stringResource(R.string.designsystem_agent_comm_label_groups),
                value = stringResource(
                    if (summary.allowGroups) R.string.designsystem_agent_comm_yes
                    else R.string.designsystem_agent_comm_no,
                ),
            )

            ScopeField(
                label = stringResource(R.string.designsystem_agent_comm_label_everyone),
                value = stringResource(
                    if (summary.allowEveryone) R.string.designsystem_agent_comm_yes
                    else R.string.designsystem_agent_comm_no,
                ),
            )

            if (sourceLabel != null) {
                ScopeField(
                    label = stringResource(R.string.designsystem_agent_comm_label_source),
                    value = sourceLabel,
                )
            }

            Text(
                text = stringResource(R.string.designsystem_agent_comm_revoke_note),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )

            JButton(
                text = stringResource(R.string.designsystem_agent_comm_revoke_button),
                onClick = onRevokeClick,
                modifier = Modifier.fillMaxWidth().testTag("agent-comm-revoke-${summary.grantId}"),
                kind = JButtonKind.Destructive,
                size = JButtonSize.Medium,
                enabled = !busy,
                loading = revoking,
            )
        }
    }
}

/**
 * Owner confirmation dialog (`JDialog`) before permanently revoking a scoped Agent communication grant.
 * Repeats the key scope details so the owner confirms the exact grant being removed.
 */
@Composable
fun AgentCommunicationRevokeDialog(
    grant: StandingAuthorization,
    machineDisplayName: String? = null,
    busy: Boolean = false,
    errorText: String? = null,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
    now: Instant = Instant.now(),
) {
    val summary = AgentCommunicationGrants.summarize(grant, machineDisplayName, now) ?: return
    val resources = LocalContext.current.resources
    val channelLabel = agentCommChannelLabel(summary.channel, resources)
    val identityLabel = agentCommIdentityLabel(summary.identity, resources)
    val expiresText = agentCommFormatTimestamp(summary.expiresAt, resources)
    val agentText = listOf(summary.machineLabel, summary.sessionId).filter(String::isNotBlank).joinToString(" / ")

    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.designsystem_agent_comm_revoke_dialog_title),
        text = stringResource(R.string.designsystem_agent_comm_revoke_dialog_body),
        confirm = stringResource(R.string.designsystem_agent_comm_revoke_dialog_confirm) to onConfirm,
        destructive = true,
        confirmEnabled = !busy,
        confirmLoading = busy,
        dismissEnabled = !busy,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            if (summary.topic.isNotEmpty()) {
                ScopeField(
                    label = stringResource(R.string.designsystem_agent_comm_label_topic),
                    value = summary.topic,
                )
            }
            ScopeField(
                label = stringResource(R.string.designsystem_agent_comm_label_channel),
                value = if (channelLabel.isNotEmpty()) {
                    stringResource(R.string.designsystem_agent_comm_channel_sender, channelLabel, identityLabel)
                } else {
                    identityLabel
                },
            )
            if (summary.recipients.isNotEmpty()) {
                ScopeField(
                    label = stringResource(R.string.designsystem_agent_comm_label_recipients),
                    value = summary.recipients.joinToString(", "),
                    code = true,
                )
            }
            if (agentText.isNotEmpty()) {
                ScopeField(
                    label = stringResource(R.string.designsystem_agent_comm_label_agent),
                    value = agentText,
                    code = true,
                )
            }
            if (expiresText != null) {
                ScopeField(
                    label = stringResource(R.string.designsystem_agent_comm_label_expires),
                    value = expiresText,
                )
            }
            if (!errorText.isNullOrBlank()) {
                JNotice(
                    text = errorText,
                    status = Status.NeedsYou,
                    modifier = Modifier.testTag("agent-comm-revoke-dialog-error"),
                )
            }
        }
    }
}

@Composable
private fun ScopeField(
    label: String,
    value: String,
    prominent: Boolean = false,
    code: Boolean = false,
    note: String? = null,
) {
    val palette = PersonaTheme.palette
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
        Text(
            text = label,
            style = PersonaTheme.type.caption,
            color = palette.ink2,
        )
        Text(
            text = value,
            style = when {
                prominent -> PersonaTheme.type.headline
                code -> PersonaTheme.type.code
                else -> PersonaTheme.type.callout
            },
            color = palette.ink,
        )
        if (!note.isNullOrBlank()) {
            Text(
                text = note,
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
        }
    }
}

/** Formats a channel code (`larkcli`) into localized user-facing copy. */
fun agentCommChannelLabel(channel: String, resources: Resources): String = when (channel.trim().lowercase(Locale.ROOT)) {
    "larkcli" -> resources.getString(R.string.designsystem_agent_comm_channel_lark)
    else -> channel.trim()
}

/** Formats an identity code (`bot` / `user`) into localized user-facing copy. */
fun agentCommIdentityLabel(identity: String, resources: Resources): String = when (identity.trim().lowercase(Locale.ROOT)) {
    "user" -> resources.getString(R.string.designsystem_agent_comm_identity_user)
    else -> resources.getString(R.string.designsystem_agent_comm_identity_bot)
}

/** Formats a message scenario code (`inbox_reply` / `assistant_message`) into localized copy. */
fun agentCommScenarioLabel(scenario: String, resources: Resources): String = when (scenario.trim().lowercase(Locale.ROOT)) {
    "inbox_reply" -> resources.getString(R.string.designsystem_agent_comm_scenario_inbox_reply)
    "assistant_message" -> resources.getString(R.string.designsystem_agent_comm_scenario_assistant_message)
    else -> scenario.trim()
}

/** Formats an ISO-8601 timestamp using the locale's short date + time pattern. */
fun agentCommFormatTimestamp(raw: String?, resources: Resources): String? {
    val clean = raw?.trim()?.takeIf(String::isNotEmpty) ?: return null
    val instant = parseTime(clean) ?: return clean
    return LocalizedFormats.format(instant, LocalizedFormats.MONTH_DAY_TIME, resources.configuration.locales[0])
}

/** Maps well-known grant source labels across en/zh/ja into the active locale. */
fun agentCommSourceLabel(raw: String, resources: Resources): String {
    val text = raw.trim()
    val key = text.lowercase(Locale.ROOT).trimEnd('.', '。', ' ') // i18n-ignore: hub source wording normalization
    return when (key) {
        in AGENT_COMM_MAIN_CHAT -> resources.getString(R.string.designsystem_agent_comm_source_main)
        in AGENT_COMM_A_CHAT -> resources.getString(R.string.designsystem_agent_comm_source_chat)
        in AGENT_COMM_SETTINGS -> resources.getString(R.string.designsystem_agent_comm_source_settings)
        else -> text
    }
}

private val AGENT_COMM_MAIN_CHAT = setOf(
    "main conversation", "the main conversation", "main chat", "the main chat",
    "主对话", "主会话", "主聊天", "メインチャット", "メインの会話", "メイン会話", // i18n-ignore: hub source wording
)
private val AGENT_COMM_A_CHAT = setOf(
    "conversation", "a conversation", "chat", "a chat",
    "对话", "会话", "会話", "チャット", // i18n-ignore: hub source wording
)
private val AGENT_COMM_SETTINGS = setOf("settings", "设置", "設定") // i18n-ignore: hub source wording
