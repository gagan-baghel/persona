package persona.feature.chat

import android.content.res.Resources
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.selection.DisableSelection
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.ModelNames
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InterfaceContent
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JSheet
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberCopy
import persona.core.designsystem.rowPadding
import persona.core.domain.lines.ModelChanges
import persona.core.domain.lines.ReplyModel

/** Per-reply model attribution keyed by answer item ID (or non-live work line ID for work-only replies). */
internal val LocalReplyModels = staticCompositionLocalOf<Map<String, ReplyModel>> { emptyMap() }

/** What a reply's model label says: quiet name, `"Switched to …"`, or mismatch warning (#26575 / #26534). */
internal fun replyModelText(model: ReplyModel, res: Resources): String {
    val answered = ModelChanges.replyModelName(model.answered)
    val picked = model.picked?.takeIf(String::isNotBlank)
    if (model.off && picked != null) {
        return res.getString(R.string.chat_reply_off, answered, ModelChanges.replyModelName(picked))
    }
    val switched = model.switched?.takeIf(String::isNotBlank)
    if (switched != null) {
        return res.getString(R.string.chat_reply_switched, ModelChanges.replyModelName(switched))
    }
    return answered
}

/**
 * Quiet answering-model label beneath every finished reply (`DESIGN_SYSTEM.md` "Reply model label", #26575 / #26534):
 * - Quiet state: friendly name in secondary ink with a tiny sparkle (or switch) icon.
 * - Mismatch (`model.off`): caution-tinted container saying `"Answered by X (you picked Y)"` with a `Details` button.
 * - Tapping opens [ReplyModelDetailSheet] with the exact provider-reported ID, copy button, and picked model.
 */
@Composable
internal fun ReplyModelLabel(
    model: ReplyModel,
    anchorId: String,
    modifier: Modifier = Modifier,
) {
    val res = LocalResources.current
    val palette = PersonaTheme.palette
    var open by remember(anchorId, model) { mutableStateOf(false) }
    val text = remember(model, res) { replyModelText(model, res) }
    val aria = stringResource(R.string.chat_reply_model_aria, text)
    DisableSelection {
        InterfaceContent {
            if (model.off) {
                val cautionBg = palette.cautionRole?.tint ?: palette.statusSurface
                val cautionFg = palette.cautionText
                Row(
                    modifier = modifier
                        .padding(top = Tokens.Space.xs)
                        .clip(PersonaTheme.shapes.controlShape)
                        .background(cautionBg)
                        .clickable(role = Role.Button) { open = true }
                        .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                        .semantics { contentDescription = aria }
                        .testTag("reply-model-off-$anchorId"),
                    verticalAlignment = Alignment.Top,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JIcon(
                        PersonaIcons.error,
                        contentDescription = null,
                        size = Tokens.Size.markS,
                        tint = cautionFg,
                    )
                    Text(
                        text = text,
                        modifier = Modifier.weight(1f, fill = false),
                        style = PersonaTheme.type.caption,
                        color = cautionFg,
                    )
                    Text(
                        text = stringResource(R.string.chat_reply_model_details),
                        style = PersonaTheme.type.caption.copy(fontWeight = FontWeight.Medium),
                        color = cautionFg,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            } else {
                val tag = if (model.switched != null) "reply-model-switched-$anchorId" else "reply-model-$anchorId"
                Row(
                    modifier = modifier
                        .padding(top = Tokens.Space.xs)
                        .clip(PersonaTheme.shapes.chipShape)
                        .clickable(role = Role.Button) { open = true }
                        .padding(vertical = Tokens.Space.xxs)
                        .semantics { contentDescription = aria }
                        .testTag(tag),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JIcon(
                        if (model.switched != null) PersonaIcons.inProgress else PersonaIcons.ai,
                        contentDescription = null,
                        size = Tokens.Size.markXS,
                        tint = palette.ink3,
                    )
                    Text(
                        text = text,
                        style = PersonaTheme.type.micro,
                        color = palette.ink3,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
    if (open) {
        ReplyModelDetailSheet(model = model, onDismiss = { open = false })
    }
}

/**
 * Bottom sheet showing a reply's exact provider-reported model ID (with one-tap copy),
 * the picked model when known and different, and a mismatch explanation when `model.off` is true.
 */
@Composable
internal fun ReplyModelDetailSheet(
    model: ReplyModel,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val copyText = rememberCopy()
    val copiedToast = stringResource(R.string.chat_reply_model_copied)
    val cleanPick = remember(model.picked) { ModelNames.clean(model.picked) }
    val picked = cleanPick.takeIf { it.isNotEmpty() && it != model.answered }
    val rowCount = if (picked != null) 2 else 1

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.chat_reply_model_title),
        modifier = Modifier.testTag("reply-model-detail-sheet"),
        scrollable = true,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Column(modifier = Modifier.fillMaxWidth()) {
                JGroupItem(GroupPosition.of(0, rowCount)) {
                    ReplyModelDetailRow(
                        label = stringResource(R.string.chat_reply_model_answered),
                        id = model.answered,
                        onCopy = { copyText(model.answered, copiedToast) },
                    )
                }
                if (picked != null) {
                    JGroupItem(GroupPosition.of(1, rowCount)) {
                        ReplyModelDetailRow(
                            label = stringResource(R.string.chat_reply_model_picked),
                            id = picked,
                            onCopy = null,
                        )
                    }
                }
            }
            if (model.off) {
                val cautionBg = palette.cautionRole?.tint ?: palette.statusSurface
                Text(
                    text = stringResource(R.string.chat_reply_model_off_note),
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PersonaTheme.shapes.controlShape)
                        .background(cautionBg)
                        .padding(Tokens.Space.m)
                        .testTag("reply-model-detail-off-note"),
                    style = PersonaTheme.type.caption,
                    color = palette.cautionText,
                )
            }
        }
    }
}

@Composable
private fun ReplyModelDetailRow(
    label: String,
    id: String,
    onCopy: (() -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val friendly = remember(id) { ModelChanges.replyModelName(id).ifEmpty { id } }
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = rowPadding, vertical = Tokens.Space.m),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Text(label, style = PersonaTheme.type.micro, color = palette.ink3)
            Text(friendly, style = PersonaTheme.type.bodyStrong, color = palette.ink)
            Text(
                text = id,
                style = PersonaTheme.type.codeSmall,
                color = palette.ink2,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (onCopy != null) {
            JIconButton(
                icon = PersonaIcons.copy,
                contentDescription = stringResource(R.string.chat_reply_model_copy),
                onClick = onCopy,
                modifier = Modifier.testTag("reply-model-copy"),
                tint = palette.ink2,
            )
        }
    }
}
