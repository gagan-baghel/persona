package persona.feature.chat

import android.content.res.Resources
import androidx.annotation.StringRes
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
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import persona.core.contracts.CoreText
import persona.core.contracts.Interaction
import persona.core.designsystem.DecisionButtons
import persona.core.designsystem.JAction
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JIcon
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.text
import persona.core.domain.answer.ActionImpact
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerDraft
import persona.core.domain.answer.ApprovalActionSummary
import persona.core.domain.answer.ApprovalImpact
import persona.core.domain.answer.OutboundDraftHash
import persona.core.domain.answer.alwaysActionLabel
import persona.core.domain.answer.alwaysScopeDetail
import persona.core.domain.answer.approvalAction
import persona.core.domain.answer.confirmationImpact
import persona.core.domain.answer.hasEditableText
import persona.core.domain.answer.isDangerousConfirmImpact
import persona.core.domain.answer.offersAlways
import persona.core.domain.answer.sentenceCaseActions

/**
 * Semantic permission card title derived from [approvalAction] (#26541, #26611).
 *
 * Recognized commands and tools are titled by what they do (for example, "Inspect local files." or
 * "Run tests or checks.") instead of a generic unknown-effects label. Falls back to the hub's
 * explicit [Interaction.headline] when the tool has no parsed input or stays an ordinary local tool.
 */
@Composable
internal fun semanticPermissionTitle(interaction: Interaction): String {
    val fallback = interaction.headline.text()
    if (interaction.kind != "permission" || interaction.isSecretRun || interaction.isSecretHandoff || interaction.isCommandInputPermission) {
        return fallback
    }
    return formatSemanticPermissionTitle(interaction, fallback, LocalResources.current)
}

internal fun formatSemanticPermissionTitle(
    interaction: Interaction,
    fallback: String,
    resources: Resources,
): String {
    val action = approvalAction(interaction)
    if (interaction.toolName == "persona_settings" && action.verbs.size == 1) {
        return resources.getString(R.string.chat_approval_action_settings)
    }
    val gated = interaction.gatedCommand
    val fallsBackToHeadline = action.verbs.firstOrNull() == "unknown" && gated == null
    if (fallsBackToHeadline || action.verbs.isEmpty()) return fallback
    val labels = sentenceCaseActions(action.verbs.map { verb -> resources.getString(verbLabelRes(verb)) })
    val joined = formatActionList(labels, resources)
    return resources.getString(R.string.chat_approval_action_sentence, joined)
}

private fun formatActionList(items: List<String>, resources: Resources): String = when (items.size) {
    0 -> ""
    1 -> items[0]
    2 -> items[0] + resources.getString(R.string.chat_approval_action_list_and) + items[1]
    else -> items.dropLast(1).joinToString(resources.getString(R.string.chat_approval_action_list_separator)) +
        resources.getString(R.string.chat_approval_action_list_and) + items.last()
}

@StringRes
internal fun verbLabelRes(verb: String): Int = when (verb) {
    "read_files" -> R.string.chat_approval_action_read_files
    "edit_files" -> R.string.chat_approval_action_edit_files
    "write_files" -> R.string.chat_approval_action_write_files
    "delete_files" -> R.string.chat_approval_action_delete_files
    "move_files" -> R.string.chat_approval_action_move_files
    "file_access" -> R.string.chat_approval_action_file_access
    "run_tests" -> R.string.chat_approval_action_run_tests
    "elevated_command" -> R.string.chat_approval_action_elevated_command
    "display_text" -> R.string.chat_approval_action_display_text
    "change_directory" -> R.string.chat_approval_action_change_directory
    "remote_command" -> R.string.chat_approval_action_remote_command
    "remote_read" -> R.string.chat_approval_action_remote_read
    "remote_request" -> R.string.chat_approval_action_remote_request
    "remote_change" -> R.string.chat_approval_action_remote_change
    "download" -> R.string.chat_approval_action_download
    "git_reset" -> R.string.chat_approval_action_git_reset
    "git_rebase" -> R.string.chat_approval_action_git_rebase
    "git_checkout" -> R.string.chat_approval_action_git_checkout
    "git_read" -> R.string.chat_approval_action_git_read
    "git_edit" -> R.string.chat_approval_action_git_edit
    "git_pull" -> R.string.chat_approval_action_git_pull
    "push" -> R.string.chat_approval_action_push
    "publish" -> R.string.chat_approval_action_publish
    "deploy" -> R.string.chat_approval_action_deploy
    "send" -> R.string.chat_approval_action_send
    "external" -> R.string.chat_approval_action_external
    "money" -> R.string.chat_approval_action_money
    "in_person" -> R.string.chat_approval_action_in_person
    "irreversible" -> R.string.chat_approval_action_irreversible
    "settings" -> R.string.chat_approval_action_settings
    "create_todo" -> R.string.chat_approval_action_create_todo
    "edit_todo" -> R.string.chat_approval_action_edit_todo
    "delete_todo" -> R.string.chat_approval_action_delete_todo
    "calendar" -> R.string.chat_approval_action_calendar
    "calendar_delete" -> R.string.chat_approval_action_calendar_delete
    "reminder" -> R.string.chat_approval_action_reminder
    "move_mail" -> R.string.chat_approval_action_move_mail
    "transfer" -> R.string.chat_approval_action_transfer
    else -> R.string.chat_approval_action_unknown
}

@StringRes
internal fun actionImpactRes(impact: ActionImpact): Int = when (impact) {
    ActionImpact.LocalRead -> R.string.chat_approval_action_local_read
    ActionImpact.LocalChange -> R.string.chat_approval_action_local_change
    ActionImpact.Push -> R.string.chat_approval_impact_push
    ActionImpact.Publish -> R.string.chat_approval_impact_publish
    ActionImpact.Deploy -> R.string.chat_approval_impact_deploy
    ActionImpact.RemoteRead -> R.string.chat_approval_impact_remote_read
    ActionImpact.Send -> R.string.chat_approval_impact_send
    ActionImpact.External -> R.string.chat_approval_impact_external
    ActionImpact.Money -> R.string.chat_approval_impact_money
    ActionImpact.Irreversible -> R.string.chat_approval_impact_irreversible
    ActionImpact.InPerson -> R.string.chat_approval_impact_in_person
    ActionImpact.Unknown -> R.string.chat_approval_impact_unknown
}

@StringRes
internal fun approvalImpactRes(impact: ApprovalImpact): Int = when (impact) {
    ApprovalImpact.Push -> R.string.chat_approval_impact_push
    ApprovalImpact.Publish -> R.string.chat_approval_impact_publish
    ApprovalImpact.Deploy -> R.string.chat_approval_impact_deploy
    ApprovalImpact.RemoteRead -> R.string.chat_approval_impact_remote_read
    ApprovalImpact.Send -> R.string.chat_approval_impact_send
    ApprovalImpact.External -> R.string.chat_approval_impact_external
    ApprovalImpact.Money -> R.string.chat_approval_impact_money
    ApprovalImpact.Irreversible -> R.string.chat_approval_impact_irreversible
    ApprovalImpact.InPerson -> R.string.chat_approval_impact_in_person
    ApprovalImpact.Unknown -> R.string.chat_approval_impact_unknown
}

/**
 * Identity key that invalidates any open two-tap confirmation immediately when the request,
 * dialog revision, selected sender, or edited text changes.
 */
internal fun approvalConfirmKey(interaction: Interaction, draft: AnswerDraft): String = listOf(
    interaction.id,
    interaction.createdAt.orEmpty(),
    interaction.toolName.orEmpty(),
    interaction.toolInput?.toString().orEmpty(),
    interaction.summary.orEmpty(),
    interaction.editableText.orEmpty(),
    interaction.outwardWrite.toString(),
    interaction.decisionClass.orEmpty(),
    interaction.defaultSender.orEmpty(),
    draft.selectedSender.orEmpty(),
    draft.editedText.orEmpty(),
    interaction.dialog?.rev?.toString().orEmpty(),
).joinToString("\u001f")

/** Displays the calm local summary or attention risk warning on a tool permission card. */
@Composable
internal fun PermissionApprovalImpactLine(
    interaction: Interaction,
    action: ApprovalActionSummary,
    confirmImpact: ApprovalImpact?,
    modifier: Modifier = Modifier,
) {
    if (interaction.toolName == "persona_settings" && action.impact == ActionImpact.LocalChange) return
    val palette = PersonaTheme.palette
    val text = stringResource(
        confirmImpact?.let(::approvalImpactRes) ?: actionImpactRes(action.impact),
    )
    if (confirmImpact != null) {
        Row(
            modifier = modifier
                .fillMaxWidth()
                .padding(bottom = Tokens.Space.xs)
                .testTag("permission-impact-warning"),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalAlignment = Alignment.Top,
        ) {
            JIcon(
                PersonaIcons.error,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.cautionText,
                decorative = true,
            )
            Text(
                text = text,
                style = PersonaTheme.type.caption.copy(fontWeight = FontWeight.Medium),
                color = palette.cautionText,
            )
        }
    } else {
        Text(
            text = text,
            modifier = modifier
                .padding(bottom = Tokens.Space.xs)
                .testTag("permission-impact-local"),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
        )
    }
}

/** Inline two-tap confirmation bar shown before approving dangerous or opaque permission requests. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PermissionApprovalConfirmBar(
    pendingAction: AnswerAction,
    impact: ApprovalImpact,
    enabled: Boolean,
    onConfirm: () -> Unit,
    onCancel: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val confirmLabel = stringResource(
        if (pendingAction == AnswerAction.Always) R.string.chat_approval_impact_confirm_always
        else R.string.chat_approval_impact_confirm,
    )
    Column(
        modifier = modifier
            .fillMaxWidth()
            .testTag("permission-confirm-bar"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalAlignment = Alignment.Top,
        ) {
            JIcon(
                PersonaIcons.error,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.danger.text,
                decorative = true,
            )
            Text(
                text = stringResource(approvalImpactRes(impact)),
                style = PersonaTheme.type.caption.copy(fontWeight = FontWeight.Medium),
                color = palette.danger.text,
            )
        }
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JButton(
                text = confirmLabel,
                onClick = onConfirm,
                modifier = Modifier.testTag("permission-confirm-submit"),
                kind = JButtonKind.Destructive,
                size = JButtonSize.Small,
                enabled = enabled,
            )
            JButton(
                text = stringResource(R.string.chat_approval_impact_cancel),
                onClick = onCancel,
                modifier = Modifier.testTag("permission-confirm-cancel"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                enabled = true,
            )
        }
    }
}

/**
 * Regular tool permission action footer with proportional two-tap confirmation (#26541, #26611).
 *
 * Recognized local/read-only commands approve in one tap. Dangerous or opaque commands require a
 * second tap on [PermissionApprovalConfirmBar], and dangerous impacts hide "Always allow".
 */
@Composable
internal fun PermissionDecisionFooter(
    interaction: Interaction,
    draft: AnswerDraft,
    enabled: (AnswerAction) -> Boolean,
    onAct: (AnswerAction) -> Unit,
) {
    val confirmImpact = remember(interaction) { confirmationImpact(interaction) }
    val confirmKey = approvalConfirmKey(interaction, draft)
    var pendingConfirm by remember(confirmKey) { mutableStateOf<AnswerAction?>(null) }
    val textEdited = interaction.hasEditableText && OutboundDraftHash.isTextChanged(interaction.editableText, draft.editedText)
    val showAlways = interaction.offersAlways && !textEdited && !isDangerousConfirmImpact(confirmImpact)

    fun trigger(action: AnswerAction) {
        if (confirmImpact != null) {
            pendingConfirm = action
        } else {
            onAct(action)
        }
    }

    val pending = pendingConfirm
    if (pending != null && confirmImpact != null) {
        PermissionApprovalConfirmBar(
            pendingAction = pending,
            impact = confirmImpact,
            enabled = enabled(pending),
            onConfirm = {
                pendingConfirm = null
                onAct(pending)
            },
            onCancel = { pendingConfirm = null },
        )
        return
    }

    DecisionButtons(
        primary = JAction(stringResource(R.string.chat_request_allow), enabled = enabled(AnswerAction.Allow)) {
            trigger(AnswerAction.Allow)
        },
        secondary = JAction(stringResource(R.string.chat_request_deny), enabled = enabled(AnswerAction.Deny)) {
            onAct(AnswerAction.Deny)
        },
        more = buildList {
            interaction.ownerApprovalPhrase?.let { phrase ->
                add(
                    JAction(
                        stringResource(R.string.chat_request_owner_reply, phrase),
                        enabled = enabled(AnswerAction.OwnerReply),
                    ) { trigger(AnswerAction.OwnerReply) },
                )
            }
            if (showAlways) {
                add(
                    JAction(
                        interaction.alwaysActionLabel.text(),
                        enabled = enabled(AnswerAction.Always),
                    ) { trigger(AnswerAction.Always) },
                )
            }
        },
    )
    interaction.alwaysScopeDetail?.takeIf { showAlways }?.let { detail ->
        val caption = if (detail.key == CoreText.Key.AlwaysScopeCommands) {
            detail.text()
        } else {
            stringResource(R.string.chat_request_always_allows, detail.text())
        }
        Text(
            caption,
            modifier = Modifier.testTag("permission-always-scope"),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
        )
    }
}

/** Displays the semantic impact line for a regular tool permission interaction. */
@Composable
internal fun PermissionApprovalSummaryLine(interaction: Interaction, modifier: Modifier = Modifier) {
    val action = remember(interaction) { approvalAction(interaction) }
    val confirmImpact = remember(interaction) { confirmationImpact(interaction) }
    PermissionApprovalImpactLine(interaction, action, confirmImpact, modifier)
}

/**
 * Secondary button replacing muted text for handing a card back to the computer's terminal
 * (#26541, #26611), with a monitor icon and accessible explanation.
 */
@Composable
internal fun LeaveToComputerButton(
    enabled: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val hint = stringResource(R.string.chat_request_dismiss_hint)
    JButton(
        text = stringResource(R.string.chat_request_dismiss),
        onClick = onClick,
        modifier = modifier
            .testTag("approval-leave-to-computer")
            .semantics { stateDescription = hint },
        kind = JButtonKind.Secondary,
        size = JButtonSize.Small,
        icon = PersonaIcons.screen,
        enabled = enabled,
    )
}
