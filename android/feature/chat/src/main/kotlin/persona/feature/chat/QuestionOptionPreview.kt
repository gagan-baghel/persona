package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.designsystem.DecisionOption
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.ReadingContent
import persona.core.designsystem.RichTextTokens
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.answer.AnswerBuilder
import persona.core.domain.answer.AnswerDraft
import persona.core.domain.answer.OptionPreview
import persona.core.domain.answer.hasOptionPreview
import persona.core.domain.answer.normalizedPreview

/** Renders the option rows and optional preview wells of an active question step. */
@Composable
internal fun ActiveQuestionOptions(
    interaction: Interaction,
    question: Question,
    draft: AnswerDraft,
    recommendations: List<List<String>>,
    editable: Boolean,
    stoppedWork: Boolean,
    full: Boolean,
    onPickOption: (Int) -> Unit,
) {
    val hasOptionPreview = question.hasOptionPreview
    val recommendedText = stringResource(R.string.chat_delegate_recommended)
    question.options.forEachIndexed { index, option ->
        val display = AnswerBuilder.display(option.label)
        val assistantPick = option.label in recommendations.getOrNull(draft.page).orEmpty()
        val preview = option.normalizedPreview
        val optionControl: @Composable () -> Unit = {
            DecisionOption(
                numberedOption("${index + 1}", display.text),
                { onPickOption(index) },
                detail = option.description,
                recommended = display.recommended || assistantPick,
                recommendedText = if (assistantPick) recommendedText else null,
                selected = option.label in draft.picks[question.question].orEmpty(),
                enabled = editable && (!stoppedWork || question.isDeferChoice(option.label)),
                multiSelect = question.multiSelect,
                position = index + 1 to question.options.size,
                fullText = full,
            )
        }
        if (!hasOptionPreview) {
            optionControl()
        } else {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(bottom = if (index < question.options.lastIndex) Tokens.Space.s else Tokens.Space.flush),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                optionControl()
                if (preview != null) {
                    QuestionOptionPreview(
                        preview = preview,
                        optionLabel = display.text,
                        identity = "${interaction.id}:${interaction.createdAt.orEmpty()}:${draft.page}:$index",
                        modifier = Modifier.padding(start = Tokens.Space.s),
                    )
                }
            }
        }
    }
}

/** Renders the option labels, descriptions, and optional preview wells of a read-only question. */
@Composable
internal fun ReadOnlyQuestionOptions(
    interaction: Interaction,
    questionIndex: Int,
    question: Question,
) {
    question.options.forEachIndexed { optionIndex, option ->
        val display = AnswerBuilder.display(option.label)
        CardLinkText(display.text, style = PersonaTheme.type.callout.copy(color = PersonaTheme.palette.ink))
        option.description?.let { CardLinkText(it, style = PersonaTheme.type.caption.copy(color = PersonaTheme.palette.ink2)) }
        option.normalizedPreview?.let { preview ->
            QuestionOptionPreview(
                preview = preview,
                optionLabel = display.text,
                identity = "ro:${interaction.id}:${interaction.createdAt.orEmpty()}:$questionIndex:$optionIndex",
                modifier = Modifier.padding(top = Tokens.Space.xs, bottom = Tokens.Space.s),
            )
        }
    }
}

/**
 * Renders a normalized `AskUserQuestion` option preview in an inset monospace well outside its
 * choice's click target, so reading, horizontally scrolling, or expanding/collapsing never selects
 * or submits an answer.
 */
@Composable
internal fun QuestionOptionPreview(
    preview: String,
    optionLabel: String,
    identity: String,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val shape = PersonaTheme.shapes.controlShape
    val canFold = remember(preview) { OptionPreview.shouldFold(preview) }
    var expanded by rememberSaveable(identity, preview) { mutableStateOf(false) }
    val visibleText = remember(preview, canFold, expanded) {
        if (canFold && !expanded) OptionPreview.collapsedText(preview) else preview
    }
    val horizontalScroll = rememberScrollState()
    val ink = palette.ink
    val borderWidth = if (palette.codeBorder.alpha > 0f) RichTextTokens.codeBorder else Tokens.Size.hairline
    val borderColor = if (palette.codeBorder.alpha > 0f) palette.codeBorder else palette.line

    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(shape)
            .background(palette.codeSurface)
            .border(borderWidth, borderColor, shape)
            .padding(
                start = Tokens.Space.m,
                end = Tokens.Space.m,
                top = if (canFold) Tokens.Space.xxs else Tokens.Space.s,
                bottom = Tokens.Space.s,
            )
            .testTag("question-option-preview"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        if (canFold) {
            val buttonLabel = stringResource(
                if (expanded) R.string.chat_option_preview_show_less else R.string.chat_option_preview_show_full,
            )
            val spokenAction = stringResource(
                if (expanded) R.string.chat_option_preview_collapse_for else R.string.chat_option_preview_expand_for,
                optionLabel,
            )
            val state = stringResource(
                if (expanded) R.string.chat_option_preview_expanded else R.string.chat_option_preview_collapsed,
            )
            // Keep the toggle above the preview text so it stays anchored under the user's finger when expanding.
            JButton(
                text = buttonLabel,
                onClick = { expanded = !expanded },
                modifier = Modifier
                    .heightIn(min = Tokens.MinTouch.android)
                    .testTag("question-option-preview-toggle")
                    .semantics {
                        contentDescription = spokenAction
                        stateDescription = state
                    },
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                icon = if (expanded) PersonaIcons.expand else PersonaIcons.disclosure,
            )
        }
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .graphicsLayer {
                    compositingStrategy = if (canFold && !expanded) {
                        CompositingStrategy.Offscreen
                    } else {
                        CompositingStrategy.Auto
                    }
                }
                .drawWithContent {
                    drawContent()
                    if (canFold && !expanded) {
                        val fadeStart = (size.height - Tokens.Space.l.toPx()).coerceAtLeast(0f)
                        drawRect(
                            Brush.verticalGradient(
                                listOf(ink, ink.copy(alpha = 0f)),
                                startY = fadeStart,
                                endY = size.height,
                            ),
                            blendMode = BlendMode.DstIn,
                        )
                    }
                }
                .horizontalScroll(horizontalScroll)
                .testTag("question-option-preview-content"),
        ) {
            ReadingContent {
                CompositionLocalProvider(LocalChatLinkMenu provides null) {
                    CardLinkText(
                        text = visibleText,
                        style = PersonaTheme.type.codeSmall.copy(color = ink),
                        softWrap = false,
                    )
                }
            }
        }
    }
}
