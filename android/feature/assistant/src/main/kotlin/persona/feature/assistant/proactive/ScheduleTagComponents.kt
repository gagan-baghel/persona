package persona.feature.assistant.proactive

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import persona.core.contracts.api.ScheduleTagProblem
import persona.core.contracts.api.ScheduleTags
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JChip
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.assistant.R

/** Maximum tag badges displayed inline on one task list row before collapsing excess into "+N". */
private const val MaxRowTagsShown = 4

/**
 * Compact tag badges on a scheduled-task row, wrapping cleanly on 360dp widths without crowding the title or schedule.
 * [leading] hosts a status badge (such as "Skipping next") inline ahead of user tags when present.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ScheduleTaskTagBadges(
    tags: List<String>,
    taskId: String,
    modifier: Modifier = Modifier,
    leading: (@Composable () -> Unit)? = null,
) {
    if (leading == null && tags.isEmpty()) return
    val visible = tags.take(MaxRowTagsShown)
    val overflow = tags.size - visible.size
    FlowRow(
        modifier = modifier.fillMaxWidth().testTag("task-tags-$taskId"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        leading?.invoke()
        visible.forEach { tag ->
            JTag(
                text = tag,
                modifier = Modifier.testTag("task-tag-badge-$taskId-$tag"),
            )
        }
        if (overflow > 0) {
            JTag(
                text = stringResource(R.string.assistant_proactive_tags_overflow, overflow),
                modifier = Modifier.testTag("task-tag-overflow-$taskId"),
            )
        }
    }
}

/**
 * Progressive-disclosure horizontal tag filter bar ("All" + each existing tag).
 * Tapping an active tag clears the filter back to "All".
 */
@Composable
internal fun ScheduleTagFilterBar(
    tags: List<String>,
    selectedTag: String?,
    onSelect: (String?) -> Unit,
    modifier: Modifier = Modifier,
) {
    val label = stringResource(R.string.assistant_proactive_tags_filter)
    val listState = rememberLazyListState()
    LaunchedEffect(selectedTag, tags) {
        val targetIndex = selectedTag?.let { tags.indexOf(it) }?.takeIf { it >= 0 }?.plus(1) ?: return@LaunchedEffect
        val info = listState.layoutInfo
        val item = info.visibleItemsInfo.firstOrNull { it.index == targetIndex }
        val fullyVisible = item != null && item.offset >= info.viewportStartOffset &&
            item.offset + item.size <= info.viewportEndOffset
        if (!fullyVisible) {
            listState.scrollToItem(targetIndex)
        }
    }
    LazyRow(
        state = listState,
        modifier = modifier
            .fillMaxWidth()
            .testTag("proactive-tag-filter")
            .semantics { contentDescription = label },
        contentPadding = PaddingValues(vertical = Tokens.Space.xs),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        item(key = "all") {
            JChip(
                text = stringResource(R.string.assistant_proactive_tags_all),
                modifier = Modifier.testTag("proactive-tag-filter-all"),
                selected = selectedTag == null,
                onClick = { onSelect(null) },
            )
        }
        items(tags, key = { "tag-$it" }) { tag ->
            val selected = selectedTag == tag
            JChip(
                text = tag,
                modifier = Modifier.testTag("proactive-tag-filter-$tag"),
                selected = selected,
                onClick = { onSelect(if (selected) null else tag) },
            )
        }
    }
}

/** Lazy-list section for editing a scheduled task's tags inside [TaskEditorPage]. */
internal fun LazyListScope.taskTagsSection(
    tags: List<String>,
    tagInput: String,
    problem: ScheduleTagProblem?,
    suggestions: List<String>,
    busy: Boolean,
    onTagInputChange: (String) -> Unit,
    onAddInput: () -> Unit,
    onAddSuggestion: (String) -> Unit,
    onRemoveTag: (String) -> Unit,
    onClearAll: () -> Unit,
) {
    item("tags-header") {
        JSectionHeader(
            stringResource(R.string.assistant_proactive_tags),
            modifier = Modifier.testTag("task-editor-tags-header"),
        )
    }
    item("tags") {
        TaskTagsCard(
            tags = tags,
            tagInput = tagInput,
            problem = problem,
            suggestions = suggestions,
            busy = busy,
            onTagInputChange = onTagInputChange,
            onAddInput = onAddInput,
            onAddSuggestion = onAddSuggestion,
            onRemoveTag = onRemoveTag,
            onClearAll = onClearAll,
        )
    }
}

/**
 * Tag editor card for creating and updating scheduled-task tags: input + add button, friendly limit feedback,
 * removable tag chips, clear-all button, and one-tap suggestions from existing tasks' tags.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun TaskTagsCard(
    tags: List<String>,
    tagInput: String,
    problem: ScheduleTagProblem?,
    suggestions: List<String>,
    busy: Boolean,
    onTagInputChange: (String) -> Unit,
    onAddInput: () -> Unit,
    onAddSuggestion: (String) -> Unit,
    onRemoveTag: (String) -> Unit,
    onClearAll: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val canAdd = !busy && ScheduleTags.trim(tagInput).isNotEmpty()
    val offered = suggestions.filterNot { it in tags }
    val errorText = when (problem) {
        ScheduleTagProblem.TooLong -> stringResource(R.string.assistant_proactive_tags_too_long, ScheduleTags.MAX_LENGTH)
        ScheduleTagProblem.TooMany -> stringResource(R.string.assistant_proactive_tags_too_many, ScheduleTags.MAX_COUNT)
        null -> null
    }
    JCard(modifier.testTag("task-editor-tags-card")) {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JTextField(
                    value = tagInput,
                    onValueChange = onTagInputChange,
                    modifier = Modifier.weight(1f).testTag("task-editor-tag-input"),
                    placeholder = stringResource(R.string.assistant_proactive_tags_placeholder),
                    singleLine = true,
                    enabled = !busy,
                    isError = problem != null,
                    autofill = false,
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                    keyboardActions = KeyboardActions(onDone = { if (canAdd) onAddInput() }),
                )
                JIconButton(
                    icon = PersonaIcons.add,
                    contentDescription = stringResource(R.string.assistant_proactive_tags_add),
                    onClick = onAddInput,
                    modifier = Modifier.testTag("task-editor-tag-add"),
                    enabled = canAdd,
                )
            }
            if (errorText != null) {
                Text(
                    text = errorText,
                    modifier = Modifier.testTag("task-editor-tag-error"),
                    style = PersonaTheme.type.caption,
                    color = palette.danger.text,
                )
            } else {
                Text(
                    text = stringResource(
                        R.string.assistant_proactive_tags_hint,
                        ScheduleTags.MAX_COUNT,
                        ScheduleTags.MAX_LENGTH,
                    ),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }
            if (tags.isNotEmpty()) {
                FlowRow(
                    modifier = Modifier.fillMaxWidth().testTag("task-editor-tags-list"),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    tags.forEach { tag ->
                        JChip(
                            text = tag,
                            modifier = Modifier.testTag("task-editor-tag-$tag"),
                            accent = true,
                            onRemove = if (busy) null else ({ onRemoveTag(tag) }),
                            removeLabel = stringResource(R.string.assistant_proactive_tags_remove, tag),
                        )
                    }
                }
                JButton(
                    text = stringResource(R.string.assistant_proactive_tags_clear_all),
                    onClick = onClearAll,
                    modifier = Modifier.testTag("task-editor-tags-clear"),
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.clear,
                    enabled = !busy,
                )
            }
            if (offered.isNotEmpty()) {
                Column(
                    modifier = Modifier.fillMaxWidth(),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Text(
                        text = stringResource(R.string.assistant_proactive_tags_suggestions),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                    FlowRow(
                        modifier = Modifier.fillMaxWidth().testTag("task-editor-tag-suggestions"),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        offered.forEach { suggestion ->
                            JChip(
                                text = suggestion,
                                modifier = Modifier.testTag("task-editor-tag-suggestion-$suggestion"),
                                icon = PersonaIcons.add,
                                role = Role.Button,
                                onClick = if (busy) null else ({ onAddSuggestion(suggestion) }),
                            )
                        }
                    }
                }
            }
        }
    }
}
