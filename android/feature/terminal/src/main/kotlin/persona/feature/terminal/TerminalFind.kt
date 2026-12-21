package persona.feature.terminal

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.pagePadding
import persona.core.terminal.TermRow

/** Cap on distinct matches reported in the find bar (matches Web `FIND_LIMIT`: `999+` past this). */
internal const val TERMINAL_FIND_LIMIT = 999

/** One literal match inside the terminal grid buffer, mapped back to cell columns `[startCol, endColExclusive)`. */
internal data class TerminalFindMatch(
    val row: Int,
    val startCol: Int,
    val endColExclusive: Int,
)

/** Snapshot passed into [TerminalCanvasView] for cell highlighting and auto-scrolling to the active match. */
internal data class TerminalFindHighlights(
    val matches: List<TerminalFindMatch> = emptyList(),
    val activeIndex: Int = -1,
    val revision: Int = 0,
) {
    val activeMatch: TerminalFindMatch? get() = matches.getOrNull(activeIndex)
    val isEmpty: Boolean get() = matches.isEmpty()

    companion object {
        val EMPTY = TerminalFindHighlights()
    }
}

/** Result of searching a terminal buffer. */
internal data class TerminalFindResult(
    val matches: List<TerminalFindMatch> = emptyList(),
    val truncated: Boolean = false,
)

/** Pure search state for the terminal's inline find bar (aligned with Web `lib/terminal-search.ts`). */
internal data class TerminalFindState(
    val open: Boolean = false,
    val query: String = "",
    val caseSensitive: Boolean = false,
    val matches: List<TerminalFindMatch> = emptyList(),
    val truncated: Boolean = false,
    val activeIndex: Int = -1,
    val scrollRevision: Int = 0,
) {
    val hasQuery: Boolean get() = query.isNotEmpty()
    val hasMatches: Boolean get() = matches.isNotEmpty()
    val activeMatch: TerminalFindMatch? get() = matches.getOrNull(activeIndex)

    fun toHighlights(): TerminalFindHighlights = if (!open || matches.isEmpty()) {
        TerminalFindHighlights.EMPTY
    } else {
        TerminalFindHighlights(matches = matches, activeIndex = activeIndex, revision = scrollRevision)
    }

    /** Formats the counter shown in the find bar: blank without a query, [noResultsLabel] at 0, or `2/8` / `1/999+`. */
    fun countLabel(noResultsLabel: String): String {
        if (query.isEmpty()) return ""
        if (matches.isEmpty()) return noResultsLabel
        val total = if (truncated) "${TERMINAL_FIND_LIMIT}+" else matches.size.toString()
        val current = (activeIndex + 1).coerceIn(1, matches.size)
        return "$current/$total"
    }

    fun opened(lines: List<TermRow>): TerminalFindState {
        if (query.isEmpty()) return copy(open = true)
        return copy(open = true).recompute(lines, preserveActive = false)
    }

    fun closed(): TerminalFindState =
        if (!open && query.isEmpty() && matches.isEmpty()) this
        else copy(open = false, query = "", matches = emptyList(), truncated = false, activeIndex = -1)

    fun withQuery(nextQuery: String, lines: List<TermRow>): TerminalFindState {
        if (nextQuery == query) return this
        return copy(query = nextQuery).recompute(lines, preserveActive = false)
    }

    fun cleared(): TerminalFindState =
        if (query.isEmpty() && matches.isEmpty()) this
        else copy(query = "", matches = emptyList(), truncated = false, activeIndex = -1)

    fun toggledCaseSensitive(lines: List<TermRow>): TerminalFindState =
        copy(caseSensitive = !caseSensitive).recompute(lines, preserveActive = false)

    fun refreshed(lines: List<TermRow>): TerminalFindState =
        if (!open || query.isEmpty()) this else recompute(lines, preserveActive = true)

    fun stepped(delta: Int): TerminalFindState {
        if (matches.isEmpty()) return this
        val total = matches.size
        val base = if (activeIndex in 0 until total) activeIndex else if (delta >= 0) -1 else 0
        val next = ((base + delta) % total + total) % total
        return copy(activeIndex = next, scrollRevision = scrollRevision + 1)
    }

    private fun recompute(lines: List<TermRow>, preserveActive: Boolean): TerminalFindState {
        if (query.isEmpty()) {
            return copy(matches = emptyList(), truncated = false, activeIndex = -1)
        }
        val previousMatch = activeMatch
        val result = findTerminalMatches(lines, query, caseSensitive)
        val nextIndex = when {
            result.matches.isEmpty() -> -1
            preserveActive && previousMatch != null -> {
                val exact = result.matches.indexOf(previousMatch)
                when {
                    exact >= 0 -> exact
                    activeIndex in result.matches.indices -> activeIndex
                    else -> result.matches.lastIndex
                }
            }
            else -> 0
        }
        val nextRevision = if (!preserveActive && nextIndex >= 0) scrollRevision + 1 else scrollRevision
        return copy(
            matches = result.matches,
            truncated = result.truncated,
            activeIndex = nextIndex,
            scrollRevision = nextRevision,
        )
    }
}

/**
 * Finds all non-overlapping literal occurrences of [query] across [lines] from top to bottom, mapping each match back
 * to cell columns (including double-width CJK cells). Caps collected matches at [limit] and sets `truncated = true`
 * when more matches exist.
 */
internal fun findTerminalMatches(
    lines: List<TermRow>,
    query: String,
    caseSensitive: Boolean,
    limit: Int = TERMINAL_FIND_LIMIT,
): TerminalFindResult {
    if (query.isEmpty() || lines.isEmpty() || limit <= 0) return TerminalFindResult()
    val out = ArrayList<TerminalFindMatch>()
    var truncated = false
    val textBuilder = StringBuilder()
    val startCols = ArrayList<Int>()
    val endCols = ArrayList<Int>()

    for (rowIndex in lines.indices) {
        val row = lines[rowIndex]
        if (row.isEmpty()) continue
        textBuilder.setLength(0)
        startCols.clear()
        endCols.clear()

        // Trim trailing blank spaces for match speed while keeping exact column offsets.
        var lastNonBlank = row.size
        while (lastNonBlank > 0 && row[lastNonBlank - 1].isBlank) lastNonBlank--
        for (col in 0 until lastNonBlank) {
            val cell = row[col]
            if (cell.width <= 0) continue
            val cellText = cell.text
            if (cellText.isEmpty()) continue
            val endCol = col + cell.width
            for (chIdx in cellText.indices) {
                textBuilder.append(cellText[chIdx])
                startCols.add(col)
                endCols.add(endCol)
            }
        }
        if (textBuilder.isEmpty()) continue
        val rowText = textBuilder.toString()
        var searchFrom = 0
        while (searchFrom <= rowText.length - query.length) {
            val found = rowText.indexOf(query, startIndex = searchFrom, ignoreCase = !caseSensitive)
            if (found < 0) break
            val matchEndChar = found + query.length - 1
            if (out.size >= limit) {
                truncated = true
                return TerminalFindResult(matches = out, truncated = true)
            }
            out.add(
                TerminalFindMatch(
                    row = rowIndex,
                    startCol = startCols[found],
                    endColExclusive = endCols[matchEndChar],
                ),
            )
            searchFrom = found + query.length
        }
    }
    return TerminalFindResult(matches = out, truncated = truncated)
}

/**
 * Compact inline search bar anchored above the terminal canvas, designed to stay readable with full touch targets
 * down to 360dp narrow phone screens across `en`, `zh-Hans`, and `ja`.
 */
@Composable
internal fun TerminalFindBar(
    state: TerminalFindState,
    onQueryChange: (String) -> Unit,
    onClear: () -> Unit,
    onToggleCaseSensitive: () -> Unit,
    onPrevious: () -> Unit,
    onNext: () -> Unit,
    onClose: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val shapes = PersonaTheme.shapes
    val focusRequester = remember { FocusRequester() }
    val noResults = stringResource(R.string.terminal_find_no_results)
    val countText = state.countLabel(noResults)
    val noMatches = state.hasQuery && !state.hasMatches
    val caseLabel = stringResource(R.string.terminal_find_match_case)
    val placeholder = stringResource(R.string.terminal_find_placeholder)

    LaunchedEffect(Unit) {
        try {
            focusRequester.requestFocus()
        } catch (_: IllegalStateException) {
            // Ignored when the requester is not yet attached in headless/test layouts.
        }
    }

    Column(
        modifier = modifier
            .fillMaxWidth()
            .background(palette.surfaceOpaque)
            .testTag("terminal-find-bar"),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = pagePadding, end = Tokens.Space.xs, top = Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Row(
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = Tokens.MinTouch.android)
                    .clip(shapes.controlShape)
                    .background(palette.sunken)
                    .border(Tokens.Size.hairline, palette.line, shapes.controlShape)
                    .padding(start = Tokens.Space.m, end = Tokens.Space.xxs),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JIcon(
                    PersonaIcons.search,
                    contentDescription = null,
                    size = Tokens.Size.iconS,
                    tint = palette.ink3,
                    decorative = true,
                )
                Box(modifier = Modifier.weight(1f), contentAlignment = Alignment.CenterStart) {
                    if (state.query.isEmpty()) {
                        Text(
                            text = placeholder,
                            style = PersonaTheme.type.callout,
                            color = palette.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    BasicTextField(
                        value = state.query,
                        onValueChange = onQueryChange,
                        singleLine = true,
                        textStyle = PersonaTheme.type.callout.copy(color = palette.ink),
                        cursorBrush = SolidColor(palette.accent),
                        keyboardOptions = KeyboardOptions(
                            autoCorrectEnabled = false,
                            imeAction = ImeAction.Search,
                        ),
                        keyboardActions = KeyboardActions(onSearch = { if (state.hasMatches) onNext() }),
                        modifier = Modifier
                            .fillMaxWidth()
                            .focusRequester(focusRequester)
                            .semantics { contentDescription = placeholder }
                            .testTag("terminal-find-input"),
                    )
                }
                if (state.hasQuery) {
                    JIconButton(
                        icon = PersonaIcons.clear,
                        contentDescription = stringResource(R.string.terminal_find_clear),
                        onClick = onClear,
                        tint = palette.ink3,
                        modifier = Modifier.testTag("terminal-find-clear"),
                    )
                }
            }
            JIconButton(
                icon = PersonaIcons.close,
                contentDescription = stringResource(R.string.terminal_find_close),
                onClick = onClose,
                modifier = Modifier.testTag("terminal-find-close"),
            )
        }

        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = pagePadding, end = Tokens.Space.xs, bottom = Tokens.Space.xxs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = countText,
                style = PersonaTheme.type.micro,
                color = if (noMatches) palette.danger.text else palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier
                    .weight(1f)
                    .semantics { liveRegion = LiveRegionMode.Polite }
                    .testTag("terminal-find-count"),
            )
            Box(
                modifier = Modifier
                    .heightIn(min = Tokens.MinTouch.android)
                    .widthIn(min = Tokens.MinTouch.android)
                    .clip(shapes.controlShape)
                    .clickable(role = Role.Switch, onClick = onToggleCaseSensitive)
                    .semantics {
                        role = Role.Switch
                        contentDescription = caseLabel
                        selected = state.caseSensitive
                        toggleableState = ToggleableState(state.caseSensitive)
                    }
                    .testTag("terminal-find-case"),
                contentAlignment = Alignment.Center,
            ) {
                Box(
                    modifier = Modifier
                        .clip(shapes.chipShape)
                        .background(if (state.caseSensitive) palette.accentSoft else palette.sunken)
                        .border(
                            Tokens.Size.hairline,
                            if (state.caseSensitive) palette.accent else palette.line,
                            shapes.chipShape,
                        )
                        .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        text = stringResource(R.string.terminal_find_case_symbol),
                        style = PersonaTheme.type.code.copy(fontWeight = FontWeight.SemiBold),
                        color = if (state.caseSensitive) palette.accent else palette.ink2,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }
            JIconButton(
                icon = PersonaIcons.collapse,
                contentDescription = stringResource(R.string.terminal_find_previous),
                onClick = onPrevious,
                enabled = state.hasMatches,
                modifier = Modifier.testTag("terminal-find-prev"),
            )
            JIconButton(
                icon = PersonaIcons.expand,
                contentDescription = stringResource(R.string.terminal_find_next),
                onClick = onNext,
                enabled = state.hasMatches,
                modifier = Modifier.testTag("terminal-find-next"),
            )
        }
        JDivider()
    }
}
