package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.state.ToggleableState
import persona.core.contracts.Interaction
import persona.core.contracts.generated.VoiceAutoFixCode
import persona.core.contracts.generated.VoiceLintEditReason
import persona.core.contracts.generated.VoiceLintHardBlock
import persona.core.contracts.generated.VoiceLintSoftHint
import persona.core.designsystem.JCheckMark
import persona.core.designsystem.JIcon
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.stableAlpha
import persona.core.domain.answer.AnswerDraft
import persona.core.domain.answer.OutboundDraftHash
import persona.core.domain.answer.hasEditableText
import persona.core.domain.answer.hasVoiceGateMetadata

/**
 * Deterministic outbound voice-gate diagnostics rendered at the top of a permission card:
 * prominent danger callout for blocking fact/polarity/commitment alerts with source vs draft clauses
 * and an explicit acknowledgement toggle, plus a collapsed secondary section for style notes and auto-fixes.
 */
@Composable
internal fun PermissionVoiceLintBanner(
    interaction: Interaction,
    draft: AnswerDraft,
    update: (AnswerDraft) -> Unit,
    editable: Boolean,
    modifier: Modifier = Modifier,
) {
    val report = interaction.lintReport ?: return
    val hardBlocks = report.hardBlocks.orEmpty()
    val softHints = report.softHints.orEmpty()
    val autoFixes = report.autoFixes.orEmpty()
    if (hardBlocks.isEmpty() && softHints.isEmpty() && autoFixes.isEmpty()) return

    val edited = interaction.hasEditableText &&
        OutboundDraftHash.isTextChanged(interaction.editableText, draft.editedText)
    val occurrenceKey = listOf(
        interaction.machineId,
        interaction.sessionId,
        interaction.id,
        interaction.createdAt,
        interaction.lintReport,
        interaction.draftSha256,
    )
    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(bottom = Tokens.Space.s)
            .testTag("permission-voice-lint-banner"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (hardBlocks.isNotEmpty()) {
            VoiceLintHardBlocksCard(
                hardBlocks = hardBlocks,
                acked = draft.ackHardBlocks,
                edited = edited,
                editable = editable,
                onAckChange = { next -> update(draft.copy(ackHardBlocks = next)) },
            )
        }
        if (softHints.isNotEmpty() || autoFixes.isNotEmpty()) {
            VoiceLintSoftHintsDisclosure(
                occurrenceKey = occurrenceKey,
                softHints = softHints,
                autoFixes = autoFixes,
            )
        }
    }
}

@Composable
private fun VoiceLintHardBlocksCard(
    hardBlocks: List<VoiceLintHardBlock>,
    acked: Boolean,
    edited: Boolean,
    editable: Boolean,
    onAckChange: (Boolean) -> Unit,
) {
    val palette = PersonaTheme.palette
    val cardShape = RoundedCornerShape(Tokens.Radius.control)
    val ackShape = RoundedCornerShape(Tokens.Radius.badge)
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(cardShape)
            .background(palette.danger.tint)
            .border(Tokens.Size.hairline, palette.danger.dot, cardShape)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("permission-voice-lint-hard-blocks"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Text(
            text = stringResource(R.string.chat_voice_lint_hard_block_title, hardBlocks.size),
            style = PersonaTheme.type.label,
            color = palette.danger.text,
        )
        hardBlocks.forEach { block ->
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = block.msg.ifBlank { block.code.raw },
                    style = PersonaTheme.type.caption,
                    color = palette.ink,
                )
                val source = block.sourceClause?.takeIf { it.isNotBlank() }
                val out = block.outClause?.takeIf { it.isNotBlank() }
                if (source != null || out != null) {
                    VoiceLintClauseComparison(sourceClause = source, outClause = out)
                }
            }
        }
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .clip(ackShape)
                .background(palette.surface)
                .border(Tokens.Size.hairline, if (acked) palette.danger.dot else palette.line, ackShape)
                .stableAlpha(if (editable) 1f else 0.6f)
                .toggleable(
                    value = acked,
                    enabled = editable,
                    role = Role.Checkbox,
                    onValueChange = onAckChange,
                )
                .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                .testTag("permission-voice-lint-ack"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JCheckMark(if (acked) ToggleableState.On else ToggleableState.Off)
            Text(
                text = stringResource(R.string.chat_voice_lint_ack_checkbox),
                style = PersonaTheme.type.caption,
                color = palette.ink,
                modifier = Modifier.weight(1f),
            )
        }
        if (edited) {
            Text(
                text = stringResource(R.string.chat_voice_lint_edit_unlocks_note),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
                modifier = Modifier.testTag("permission-voice-lint-edit-note"),
            )
        }
    }
}

@Composable
private fun VoiceLintClauseComparison(
    sourceClause: String?,
    outClause: String?,
) {
    val palette = PersonaTheme.palette
    val largeText = LocalDensity.current.fontScale >= 1.5f
    if (sourceClause != null && outClause != null && !largeText) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            VoiceLintClauseBox(
                label = stringResource(R.string.chat_voice_lint_source_label),
                text = sourceClause,
                labelColor = palette.ink2,
                tag = "permission-voice-lint-source-clause",
                modifier = Modifier.weight(1f),
            )
            VoiceLintClauseBox(
                label = stringResource(R.string.chat_voice_lint_draft_label),
                text = outClause,
                labelColor = palette.danger.text,
                tag = "permission-voice-lint-out-clause",
                modifier = Modifier.weight(1f),
            )
        }
    } else {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            if (sourceClause != null) {
                VoiceLintClauseBox(
                    label = stringResource(R.string.chat_voice_lint_source_label),
                    text = sourceClause,
                    labelColor = palette.ink2,
                    tag = "permission-voice-lint-source-clause",
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            if (outClause != null) {
                VoiceLintClauseBox(
                    label = stringResource(R.string.chat_voice_lint_draft_label),
                    text = outClause,
                    labelColor = palette.danger.text,
                    tag = "permission-voice-lint-out-clause",
                    modifier = Modifier.fillMaxWidth(),
                )
            }
        }
    }
}

@Composable
private fun VoiceLintClauseBox(
    label: String,
    text: String,
    labelColor: Color,
    tag: String,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val shape = RoundedCornerShape(Tokens.Radius.badge)
    Column(
        modifier = modifier
            .clip(shape)
            .background(palette.surface)
            .border(Tokens.Size.hairline, palette.line, shape)
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
            .testTag(tag),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        Text(
            text = label,
            style = PersonaTheme.type.micro,
            color = labelColor,
        )
        Text(
            text = text,
            style = PersonaTheme.type.caption,
            color = palette.ink,
        )
    }
}

@Composable
private fun VoiceLintSoftHintsDisclosure(
    occurrenceKey: Any,
    softHints: List<VoiceLintSoftHint>,
    autoFixes: List<VoiceAutoFixCode>,
) {
    var expanded by remember(occurrenceKey) { mutableStateOf(false) }
    val palette = PersonaTheme.palette
    val shape = RoundedCornerShape(Tokens.Radius.control)
    val header = if (softHints.isNotEmpty()) {
        stringResource(R.string.chat_voice_lint_soft_hints_title, softHints.size)
    } else {
        stringResource(R.string.chat_voice_lint_auto_fixes_title)
    }
    val stateText = stringResource(if (expanded) R.string.chat_tray_expanded else R.string.chat_tray_collapsed)
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(palette.sunken)
            .border(Tokens.Size.hairline, palette.line, shape)
            .testTag("permission-voice-lint-soft-hints"),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .toggleable(
                    value = expanded,
                    role = Role.Button,
                    onValueChange = { expanded = it },
                )
                .semantics { stateDescription = stateText }
                .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs)
                .testTag("permission-voice-lint-soft-hints-toggle"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = header,
                style = PersonaTheme.type.caption,
                color = palette.ink2,
                modifier = Modifier.weight(1f),
            )
            JIcon(
                icon = if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.ink3,
            )
        }
        if (expanded) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = Tokens.Space.m, end = Tokens.Space.m, bottom = Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                softHints.forEach { hint ->
                    Text(
                        text = "\u2022 ${hint.msg.ifBlank { hint.code.raw }}",
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                }
                if (autoFixes.isNotEmpty()) {
                    if (softHints.isNotEmpty()) {
                        Text(
                            text = stringResource(R.string.chat_voice_lint_auto_fixes_title),
                            style = PersonaTheme.type.labelSmall,
                            color = palette.ink2,
                        )
                    }
                    autoFixes.forEach { fix ->
                        Text(
                            text = "\u2022 ${voiceAutoFixLabel(fix)}",
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                        )
                    }
                }
            }
        }
    }
}

/** Optional owner-selected edit/decline reason chips shown only while text is edited or a deny note is active. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PermissionEditReasonChips(
    interaction: Interaction,
    draft: AnswerDraft,
    update: (AnswerDraft) -> Unit,
    editable: Boolean,
    modifier: Modifier = Modifier,
) {
    if (!interaction.hasEditableText && !interaction.hasVoiceGateMetadata) return
    val textEdited = interaction.hasEditableText &&
        OutboundDraftHash.isTextChanged(interaction.editableText, draft.editedText)
    if (!textEdited && draft.message.isBlank()) return
    val palette = PersonaTheme.palette
    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(top = Tokens.Space.xs)
            .testTag("permission-edit-reason-chips"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Text(
            text = stringResource(R.string.chat_voice_lint_edit_reason_label),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
        )
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            VoiceLintEditReason.ALL.forEach { reason ->
                val picked = draft.editReason == reason
                VoiceLintReasonChip(
                    label = voiceEditReasonLabel(reason),
                    selected = picked,
                    enabled = editable,
                    tag = "permission-edit-reason-${reason.raw}",
                    onClick = { update(draft.copy(editReason = if (picked) null else reason)) },
                )
            }
        }
    }
}

@Composable
private fun VoiceLintReasonChip(
    label: String,
    selected: Boolean,
    enabled: Boolean,
    tag: String,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val shape = PersonaTheme.shapes.chipShape
    val bg = if (selected) palette.accentSoft else palette.surface
    val border = if (selected) palette.accent else palette.line
    val textColor = if (selected) palette.accent else palette.ink2
    Row(
        modifier = Modifier
            .heightIn(min = Tokens.MinTouch.android)
            .clip(shape)
            .background(bg)
            .border(Tokens.Size.hairline, border, shape)
            .stableAlpha(if (enabled) 1f else 0.6f)
            .toggleable(
                value = selected,
                enabled = enabled,
                role = Role.Checkbox,
                onValueChange = { onClick() },
            )
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs)
            .testTag(tag),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = label,
            style = PersonaTheme.type.caption,
            color = textColor,
        )
    }
}

@Composable
private fun voiceAutoFixLabel(code: VoiceAutoFixCode): String = when (code) {
    VoiceAutoFixCode.CjkLatinSpace -> stringResource(R.string.chat_voice_lint_auto_fix_cjk_latin_space)
    VoiceAutoFixCode.TrailingPeriod -> stringResource(R.string.chat_voice_lint_auto_fix_trailing_period)
    is VoiceAutoFixCode.Unknown -> code.raw
}

@Composable
private fun voiceEditReasonLabel(reason: VoiceLintEditReason): String = when (reason) {
    VoiceLintEditReason.TooLong -> stringResource(R.string.chat_voice_lint_edit_reason_too_long)
    VoiceLintEditReason.Tone -> stringResource(R.string.chat_voice_lint_edit_reason_tone)
    VoiceLintEditReason.FactError -> stringResource(R.string.chat_voice_lint_edit_reason_fact_error)
    VoiceLintEditReason.Overstepped -> stringResource(R.string.chat_voice_lint_edit_reason_overstepped)
    VoiceLintEditReason.Other -> stringResource(R.string.chat_voice_lint_edit_reason_other)
    is VoiceLintEditReason.Unknown -> reason.raw
}
