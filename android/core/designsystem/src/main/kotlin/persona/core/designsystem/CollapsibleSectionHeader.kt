package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.sizeIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import persona.core.designsystem.icons.PersonaIcons

/**
 * A collapsible section heading whose title, optional count and trailing disclosure chevron sit on one vertically
 * centered, full-row clickable bar (>= 48dp touch height). Top breathing room is kept outside the clickable row so the
 * text and chevron share one horizontal centerline across Glass, Brief and Board without nested clickables or
 * duplicate TalkBack focus stops.
 */
@Composable
fun JCollapsibleSectionHeader(
    title: String,
    open: Boolean,
    onToggle: () -> Unit,
    modifier: Modifier = Modifier,
    count: Int? = null,
    countTone: Status? = null,
    muted: Boolean = false,
    topSpacing: Dp? = null,
    toggleTestTag: String? = null,
    iconTestTag: String? = null,
) {
    val palette = PersonaTheme.palette
    val style = PersonaTheme.style
    val titleStyle = if (style == AppStyle.Glass) {
        PersonaTheme.type.caption.copy(
            fontWeight = FontWeight.SemiBold,
            fontSize = Tokens.TypeGlass.Secondary.size,
        )
    } else {
        PersonaTheme.type.headline.copy(fontSize = Tokens.Type.Secondary.size)
    }
    val titleColor = if (muted) palette.ink3 else if (style == AppStyle.Glass) palette.ink2 else palette.ink
    val outerTop = topSpacing ?: if (style == AppStyle.Board) Tokens.Space.s else Tokens.Space.m
    val startInset = if (style == AppStyle.Brief) Tokens.Space.flush else Tokens.Space.xs

    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(top = outerTop),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .clip(PersonaTheme.shapes.controlShape)
                .foldToggle(open = open, onToggle = onToggle)
                .semantics { heading() }
                .then(if (toggleTestTag != null) Modifier.testTag(toggleTestTag) else Modifier)
                .padding(start = startInset),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                modifier = Modifier
                    .weight(1f)
                    .padding(vertical = Tokens.Space.xs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = title,
                    style = titleStyle,
                    color = titleColor,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                count?.let {
                    Spacer(Modifier.width(Tokens.Space.sm))
                    if (countTone == null) {
                        Text(
                            text = "$it",
                            style = PersonaTheme.type.micro,
                            color = palette.ink3,
                            maxLines = 1,
                        )
                    } else {
                        val tone = palette.status(countTone)
                        Text(
                            text = "$it",
                            style = PersonaTheme.type.micro.copy(fontWeight = FontWeight.SemiBold),
                            color = tone.text,
                            maxLines = 1,
                            modifier = Modifier
                                .clip(CircleShape)
                                .background(tone.tint)
                                .padding(
                                    horizontal = SectionHeaderTokens.countPadding,
                                    vertical = SectionHeaderTokens.countPaddingVertical,
                                ),
                        )
                    }
                }
            }
            Spacer(Modifier.width(Tokens.Space.xs))
            Box(
                modifier = Modifier.sizeIn(
                    minWidth = Tokens.MinTouch.android,
                    minHeight = Tokens.MinTouch.android,
                ),
                contentAlignment = Alignment.Center,
            ) {
                JIcon(
                    icon = PersonaIcons.disclosure,
                    contentDescription = null,
                    modifier = Modifier
                        .then(if (iconTestTag != null) Modifier.testTag(iconTestTag) else Modifier)
                        .rotate(if (open) 90f else 0f),
                    size = Tokens.Space.l,
                    tint = palette.ink3,
                    decorative = true,
                )
            }
        }
    }
}
