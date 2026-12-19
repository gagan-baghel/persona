package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.sizeIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.CoreText
import persona.core.contracts.Direction
import persona.core.contracts.DirectionTaskState
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon

// The direction tree's words and colours (#4352), one place for the drawer, the To-dos page and the Agents page: the
// hub decides a task's state, these only say it. Needs you takes the needs-you colour, Working the working one, Stuck and
// To verify the caution colour, Not started the quiet idle grey (#5860); the words always go with the colour
// (docs/design/DESIGN_SYSTEM.md §6.3).

/** The colours of a task's [state]. */
fun PersonaPalette.directionTone(state: DirectionTaskState): StatusColors = when (state) {
    DirectionTaskState.NeedsYou -> status(Status.NeedsYou)
    DirectionTaskState.Working -> status(Status.Working)
    DirectionTaskState.Stuck, DirectionTaskState.Review -> tone(Tone.Caution)
    // Not started: the quiet idle grey, the web's text-ink-3 (#5860), so it never shouts beside the active states.
    DirectionTaskState.Planned -> tone(Tone.Neutral)
}

/** A task's state word ("Needs you", "To verify", "Stuck", "Working") in the page's language. */
val DirectionTaskState.localizedLabel: String @Composable get() = CoreText.of(label).text()

/** What a direction's heading says: its name, 书记官 for the secretary group, an untitled chat's word without a name. */
val Direction.localizedTitle: String @Composable get() = title.text()

/** A task's state in words, in its colour, for the end of a task row. */
@Composable
fun JDirectionStateLabel(state: DirectionTaskState, modifier: Modifier = Modifier) {
    Text(state.localizedLabel, modifier, style = PersonaTheme.type.caption, color = PersonaTheme.palette.directionTone(state).text,
        maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
}

/**
 * What a direction has going, as the drawer's 常驻 row shows it (#6626): the working spinner while anything under it
 * runs ([Direction.running], the hub's one rule), then its tasks waiting on you in the needs-you colour ("1 need you",
 * the words of leaderCountsLabel); nothing at all when neither. Never "N working" beside the spinner: one meaning, one
 * expression.
 */
@Composable
fun JDirectionCounts(direction: Direction, modifier: Modifier = Modifier) {
    val needsYou = direction.counts.needsYou.takeIf { it > 0 }?.let { CoreText.of(CoreText.Key.DirectionCountNeedsYou, it).text() }
    if (!direction.running && needsYou == null) return
    Row(modifier, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        if (direction.running) JStatusDot(Status.Working, spinning = true, breathes = false)
        needsYou?.let {
            Text(it, style = PersonaTheme.type.caption, color = PersonaTheme.palette.status(Status.NeedsYou).text, maxLines = 1,
                softWrap = false, overflow = TextOverflow.Ellipsis)
        }
    }
}

/**
 * The caret that folds a tree row open or shut, a button of its own (48dp) beside the row's own tap: TalkBack hears
 * [label] (what it folds), whether it is open and what a tap does ([foldToggle]). [compact] uses a sleeker height and
 * glyph for subordinate task/Agent tree rows while keeping the same trailing width and interactive reach.
 */
@Composable
fun JDisclosureButton(
    open: Boolean,
    onToggle: () -> Unit,
    label: String,
    modifier: Modifier = Modifier,
    compact: Boolean = false,
) {
    val minHeight = if (compact) Tokens.Size.slimBar else Tokens.MinTouch.android
    val iconSize = if (compact) Tokens.Size.markS else Tokens.Space.l
    Box(
        modifier
            .sizeIn(minWidth = Tokens.MinTouch.android, minHeight = minHeight)
            .foldToggle(open, onToggle)
            .semantics { contentDescription = label },
        contentAlignment = Alignment.Center,
    ) {
        JIcon(
            PersonaIcons.disclosure, null,
            size = iconSize,
            tint = PersonaTheme.palette.ink3,
            modifier = Modifier.rotate(if (open) 90f else 0f),
            decorative = true,
        )
    }
}

/** One vertical guide spine passing through a direction-tree child row ([level] 0 = direction, 1 = task, 2+ = agent). */
@Immutable
data class JDirectionTreeGuide(
    val level: Int,
    val first: Boolean,
    val last: Boolean,
)

/**
 * A child row under an open direction lead (`TaskRow` at [depth] 0, `AgentRow` at `1 + agentDepth`):
 * starts level 0 at [rowTitleStart] (or one step inside the compact drawer's title), indents deeper levels by
 * [Tokens.Space.l] per step, draws vertical tree guide spines along ancestor icon axes above any selection plate,
 * and pairs a small semantic icon with subordinate typography and compact height.
 */
@Composable
fun JDirectionTreeRow(
    title: String,
    icon: PhIcon,
    depth: Int,
    guides: List<JDirectionTreeGuide>,
    modifier: Modifier = Modifier,
    onClick: (() -> Unit)? = null,
    selected: Boolean = false,
    isAgent: Boolean = false,
    trailing: (@Composable () -> Unit)? = null,
) {
    val palette = PersonaTheme.palette
    val style = PersonaTheme.style
    val homeDrawer = LocalHomeDrawer.current
    val glassDrawer = homeDrawer && style == AppStyle.Glass
    val treeStep = maxOf(Tokens.Space.l, Tokens.Space.Standard.l)
    val taskIconSize = Tokens.Space.Standard.l
    val agentIconSize = Tokens.Size.markS
    val iconSize = if (isAgent) agentIconSize else taskIconSize
    val parentStart = if (glassDrawer) Tokens.Space.m else rowPadding
    val baseTaskStart = if (homeDrawer) parentStart + treeStep else rowTitleStart
    val contentStart = baseTaskStart + treeStep * depth
    val endPadding = if (glassDrawer) Tokens.Space.m else rowPadding
    val spineZeroX = if (homeDrawer) parentStart + Tokens.Space.xs else rowPadding + JIconDefaultSize / 2
    val minHeight = if (isAgent) Tokens.Size.slimBar else Tokens.MinTouch.ios
    val rowSelection = when {
        glassDrawer && selected -> Modifier
            .clip(RoundedCornerShape(Tokens.Radius.control))
            .background(palette.sunken)
            .semantics { this.selected = true }
        glassDrawer -> Modifier
        else -> Modifier.selectedRow(selected)
    }
    val click = when {
        onClick != null -> Modifier.clickable(role = Role.Button, onClick = onClick)
        selected -> Modifier.semantics(mergeDescendants = true) {}
        else -> Modifier
    }
    val selectedTint = if (style == AppStyle.Brief) palette.ink else palette.accent
    val iconTint = when {
        selected -> selectedTint
        isAgent -> palette.ink3
        else -> palette.ink2
    }
    val textStyle = if (isAgent) {
        PersonaTheme.type.caption.copy(fontWeight = if (selected) FontWeight.Medium else FontWeight.Normal)
    } else {
        PersonaTheme.type.callout
    }
    val textColor = when {
        !isAgent -> palette.ink
        selected -> palette.ink
        else -> palette.ink2
    }
    Row(
        modifier
            .fillMaxWidth()
            .heightIn(min = minHeight)
            .then(rowSelection)
            .drawWithContent {
                drawContent()
                val cap = Tokens.Space.Standard.xs.toPx()
                val stroke = Tokens.Size.line.toPx()
                for (guide in guides) {
                    val x = when (guide.level) {
                        0 -> spineZeroX.toPx()
                        1 -> (baseTaskStart + taskIconSize / 2).toPx()
                        else -> (baseTaskStart + treeStep * (guide.level - 1) + agentIconSize / 2).toPx()
                    }
                    val yStart = if (guide.first) cap else Tokens.Space.Standard.flush.toPx()
                    val yEnd = if (guide.last) (size.height - cap).coerceAtLeast(yStart) else size.height
                    val color = if (guide.level == 0) palette.idle.dot else palette.offline.dot
                    drawLine(color, Offset(x, yStart), Offset(x, yEnd), stroke)
                }
            }
            .then(click)
            .padding(start = contentStart, end = endPadding, top = Tokens.Space.xxs, bottom = Tokens.Space.xxs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        JIcon(icon, null, size = iconSize, tint = iconTint, selected = selected, decorative = true)
        Spacer(Modifier.width(if (isAgent) Tokens.Space.sm else Tokens.Space.s))
        Text(
            title,
            Modifier.weight(1f),
            style = textStyle,
            color = textColor,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        trailing?.let {
            Spacer(Modifier.width(Tokens.Space.s))
            it()
        }
    }
}
