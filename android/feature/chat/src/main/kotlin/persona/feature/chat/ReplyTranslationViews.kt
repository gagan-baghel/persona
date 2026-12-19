package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import persona.core.contracts.api.ReplyTranslationMode
import persona.core.designsystem.AssistantAnswerFrame
import persona.core.designsystem.JAction
import persona.core.designsystem.JIcon
import persona.core.designsystem.JMenu
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.clipDrawing
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.translate.ReplyBilingualPart
import persona.core.domain.translate.ReplyTranslationAssembler
import persona.core.domain.translate.ReplyTranslationBlockState

/**
 * Renders a reply while its translation is visible: either in place (Translation only / legacy whole reply)
 * or block-by-block Bilingual ("Original and translation"), with a quiet placeholder bar while a block streams.
 */
@Composable
internal fun ReplyTranslationBody(
    state: ReplyTranslationUiState,
    itemId: String,
    boxed: Boolean,
    ownReply: Boolean,
) {
    AssistantAnswerFrame(boxed) {
        if (state.inPlace) {
            ReplyMarkdown(
                text = state.translatedMarkdown(),
                id = "$itemId/tr-in/${state.target}",
                ownReply = ownReply,
                streaming = state.running,
            )
        } else {
            val blocks = state.blocks.orEmpty()
            val parts = remember(blocks, state.suffix) {
                ReplyTranslationAssembler.bilingualParts(blocks, state.suffix)
            }
            Column(
                Modifier.fillMaxWidth().testTag("reply-translation-bilingual-$itemId"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                for (part in parts) {
                    when (part) {
                        is ReplyBilingualPart.Block -> BilingualBlockRow(
                            itemId = itemId,
                            part = part,
                            blockState = state.blockStates[part.id],
                            running = state.running,
                            ownReply = ownReply,
                            target = state.target,
                        )
                        is ReplyBilingualPart.Table -> {
                            val tableMd = remember(part, state.blockStates) {
                                ReplyTranslationAssembler.bilingualTableMarkdown(part, state.blockStates)
                            }
                            ReplyMarkdown(
                                text = tableMd,
                                id = "$itemId/tr-table/${part.blocks.firstOrNull()?.id.orEmpty()}",
                                ownReply = ownReply,
                                streaming = state.running,
                            )
                        }
                        is ReplyBilingualPart.Suffix -> ReplyMarkdown(
                            text = part.markdown,
                            id = "$itemId/tr-suffix",
                            ownReply = ownReply,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun BilingualBlockRow(
    itemId: String,
    part: ReplyBilingualPart.Block,
    blockState: ReplyTranslationBlockState?,
    running: Boolean,
    ownReply: Boolean,
    target: String,
) {
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
        ReplyMarkdown(
            text = part.markdown,
            id = "$itemId/tr-orig/${part.id}",
            ownReply = ownReply,
        )
        val kept = blockState?.kept == true
        val translated = blockState?.text.orEmpty()
        when {
            kept || (translated.isEmpty() && !running) -> Unit
            translated.isEmpty() -> ReplyTranslationPlaceholder(part.id)
            else -> Box(Modifier.fillMaxWidth().testTag("reply-translation-slot-${part.id}")) {
                ChatMarkdown(
                    text = translated,
                    id = "$itemId/tr-slot/$target/${part.id}",
                    bodyStyle = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink2,
                    selectable = false,
                    streaming = running && blockState?.ended != true,
                )
            }
        }
    }
}

@Composable
private fun ReplyTranslationPlaceholder(blockId: String) {
    Box(
        Modifier
            .fillMaxWidth(0.55f)
            .padding(vertical = Tokens.Space.xs)
            .height(Tokens.Space.s)
            .clip(CircleShape)
            .background(PersonaTheme.palette.sunken)
            .testTag("reply-translation-waiting-$blockId"),
    )
}

/** Quiet status/error line below the reply when translation fails, waits for a busy model, or finds nothing to translate. */
@Composable
internal fun ReplyTranslationStatus(state: ReplyTranslationUiState, itemId: String) {
    if (!state.shown) return
    when {
        state.phase == ReplyTranslationPhase.Failed && !state.error.isNullOrBlank() -> Text(
            text = state.error,
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.danger.text,
            modifier = Modifier
                .fillMaxWidth()
                .padding(top = Tokens.Space.xs)
                .testTag("reply-translation-error-$itemId"),
        )
        !state.notice.isNullOrBlank() -> Text(
            text = state.notice,
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink3,
            modifier = Modifier
                .fillMaxWidth()
                .padding(top = Tokens.Space.xs)
                .testTag("reply-translation-notice-$itemId"),
        )
        state.nothingToTranslate -> Text(
            text = stringResource(R.string.chat_translation_same),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink3,
            modifier = Modifier
                .fillMaxWidth()
                .padding(top = Tokens.Space.xs)
                .testTag("reply-translation-same-$itemId"),
        )
    }
}

/** Compact display-mode chooser beside the Translate button while a switchable translation is visible. */
@Composable
internal fun ReplyTranslationModeButton(
    itemId: String,
    mode: ReplyTranslationMode,
    onSelectMode: (ReplyTranslationMode) -> Unit,
) {
    var open by remember(itemId) { mutableStateOf(false) }
    val title = stringResource(R.string.chat_translation_display)
    val bilingualLabel = stringResource(R.string.chat_translation_bilingual)
    val onlyLabel = stringResource(R.string.chat_translation_only)
    Box(contentAlignment = Alignment.Center) {
        Box(
            Modifier
                .width(Tokens.MinTouch.android)
                .height(Tokens.Space.Standard.xxl)
                .clickable(role = Role.Button, onClickLabel = title) { open = true }
                .semantics { contentDescription = title }
                .testTag("reply-action-$itemId-translate-mode"),
            contentAlignment = Alignment.Center,
        ) {
            Box(
                Modifier
                    .size(Tokens.Space.Standard.xxl)
                    .clipDrawing(CircleShape),
                contentAlignment = Alignment.Center,
            ) {
                JIcon(
                    icon = PersonaIcons.expand,
                    contentDescription = null,
                    size = Tokens.Size.markS,
                    tint = PersonaTheme.palette.accent,
                    decorative = true,
                )
            }
        }
        JMenu(
            expanded = open,
            onDismiss = { open = false },
            actions = listOf(
                JAction(
                    label = bilingualLabel,
                    checked = mode == ReplyTranslationMode.Bilingual,
                    section = title,
                ) {
                    open = false
                    onSelectMode(ReplyTranslationMode.Bilingual)
                },
                JAction(
                    label = onlyLabel,
                    checked = mode == ReplyTranslationMode.Translation,
                ) {
                    open = false
                    onSelectMode(ReplyTranslationMode.Translation)
                },
            ),
        )
    }
}
