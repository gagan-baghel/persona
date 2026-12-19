package persona.feature.terminal

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTextButton
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/**
 * Reusable horizontal **My terminals** shell strip (docs/integrations/terminal.md "Home space").
 * Shows each plain shell of the computer's home space (`role == "home"`) with optional tab number and label.
 * Tapping an inactive shell opens it; tapping the active shell or long-pressing any shell opens its tab actions menu.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun MyTerminalsStrip(
    shells: List<HomeShell>,
    selectedId: String? = null,
    opening: Boolean = false,
    closingTabIds: Set<String> = emptySet(),
    hasTabActions: Boolean = false,
    onSelect: (HomeShell) -> Unit,
    onTabMenu: ((HomeShell) -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val shapes = PersonaTheme.shapes
    val fallbackLabel = stringResource(R.string.terminal_home_title)
    val stripLabel = stringResource(R.string.terminal_my_terminals)
    Row(
        modifier = modifier
            .horizontalScroll(rememberScrollState())
            .semantics { contentDescription = stripLabel }
            .testTag("my-terminals-strip"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        for (shell in shells) {
            val active = shell.id == selectedId
            val isClosing = shell.tabId in closingTabIds
            val displayLabel = shell.label.trim().ifEmpty { fallbackLabel }
            val container = if (active) palette.surface else palette.sunken
            val textColor = if (active) palette.ink else palette.ink2
            val tabMenu = onTabMenu?.takeIf { hasTabActions && !isClosing }
            val clickModifier = if (tabMenu != null) {
                Modifier.combinedClickable(
                    enabled = !isClosing,
                    role = Role.Tab,
                    onClick = {
                        if (active) tabMenu(shell) else onSelect(shell)
                    },
                    onLongClick = { tabMenu(shell) },
                )
            } else {
                Modifier.combinedClickable(
                    enabled = !isClosing,
                    role = Role.Tab,
                    onClick = { onSelect(shell) },
                )
            }
            Row(
                modifier = Modifier
                    .heightIn(min = Tokens.MinTouch.android)
                    .clip(shapes.controlShape)
                    .background(container)
                    .then(
                        if (active) Modifier.border(Tokens.Size.hairline, palette.accent, shapes.controlShape)
                        else Modifier.border(Tokens.Size.hairline, palette.line, shapes.controlShape),
                    )
                    .then(clickModifier)
                    .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs)
                    .semantics {
                        selected = active
                        contentDescription = displayLabel
                    }
                    .testTag("my-terminals-shell-${shell.tabId}"),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                shell.number?.let { number ->
                    Text(
                        text = number.toString(),
                        style = PersonaTheme.type.code,
                        color = palette.ink3,
                        maxLines = 1,
                    )
                }
                Text(
                    text = displayLabel,
                    style = PersonaTheme.type.caption,
                    color = textColor,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.widthIn(max = Tokens.Size.cardColumn / 2),
                )
                if (isClosing) {
                    JSpinner(Modifier.size(Tokens.Space.Standard.m))
                } else if (active && tabMenu != null) {
                    JIcon(
                        PersonaIcons.more,
                        contentDescription = stringResource(R.string.terminal_home_tab_actions, displayLabel),
                        size = Tokens.Space.l,
                        tint = palette.ink2,
                        decorative = true,
                    )
                }
            }
        }
        if (opening) {
            Row(
                modifier = Modifier
                    .heightIn(min = Tokens.MinTouch.android)
                    .padding(horizontal = Tokens.Space.s),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JSpinner(Modifier.size(Tokens.Space.Standard.m))
                Text(
                    text = stringResource(R.string.terminal_home_opening_tab),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                    maxLines = 1,
                )
            }
        }
    }
}

/**
 * Device-local saved commands sheet (aligned with Web `Shortcuts.tsx`).
 * Shows shell defaults until edited, allows adding, editing, reordering, deleting, and resetting commands locally
 * (never uploaded to the hub). Tapping a command types it without pressing Enter; its trailing Run button sends it
 * with Enter (both respect read-only / driver protection).
 */
@Composable
internal fun SavedCommandsSheet(
    commands: List<String>,
    canType: Boolean,
    onDismiss: () -> Unit,
    onPick: (String) -> Unit,
    onRun: ((String) -> Unit)? = null,
    onAdd: (String) -> Unit,
    onUpdate: (index: Int, command: String) -> Unit,
    onRemove: (index: Int) -> Unit,
    onMove: ((index: Int, delta: Int) -> Unit)? = null,
    onReset: () -> Unit,
) {
    var editing by rememberSaveable { mutableStateOf(false) }
    var editorTarget by remember { mutableStateOf<SavedCommandEditTarget?>(null) }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.terminal_saved_commands_title),
        scrollable = true,
        modifier = Modifier.testTag("saved-commands-sheet"),
    ) {
        Text(
            text = stringResource(
                when {
                    editing -> R.string.terminal_saved_commands_edit_note
                    canType -> R.string.terminal_saved_commands_note
                    else -> R.string.terminal_saved_commands_readonly_note
                },
            ),
            style = PersonaTheme.type.caption,
            color = if (canType || editing) PersonaTheme.palette.ink2 else PersonaTheme.palette.cautionText,
        )
        Spacer(Modifier.height(Tokens.Space.m))
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JTextButton(
                text = stringResource(R.string.terminal_saved_commands_add),
                onClick = { editorTarget = SavedCommandEditTarget(index = null, initial = "") },
                icon = PersonaIcons.add,
            )
            Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs), verticalAlignment = Alignment.CenterVertically) {
                if (editing) {
                    JTextButton(
                        text = stringResource(R.string.terminal_saved_commands_reset),
                        onClick = onReset,
                    )
                }
                JTextButton(
                    text = stringResource(if (editing) R.string.terminal_saved_commands_done else R.string.terminal_saved_commands_manage),
                    onClick = { editing = !editing },
                    modifier = Modifier.testTag("saved-commands-manage-toggle"),
                )
            }
        }
        Spacer(Modifier.height(Tokens.Space.s))
        if (commands.isEmpty()) {
            Text(
                text = stringResource(R.string.terminal_saved_commands_empty),
                style = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink3,
                modifier = Modifier.padding(vertical = Tokens.Space.m),
            )
        } else {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                commands.forEachIndexed { index, command ->
                    JGroupItem(GroupPosition.of(index, commands.size)) {
                        JRow(
                            title = command,
                            enabled = editing || canType,
                            onClick = {
                                if (editing) {
                                    editorTarget = SavedCommandEditTarget(index = index, initial = command)
                                } else {
                                    onPick(command)
                                    onDismiss()
                                }
                            },
                            leading = if (editing) null else {
                                {
                                    JIcon(
                                        PersonaIcons.terminal,
                                        contentDescription = null,
                                        size = Tokens.Space.l,
                                        tint = PersonaTheme.palette.ink2,
                                        decorative = true,
                                    )
                                }
                            },
                            trailing = if (editing) {
                                {
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        JIconButton(
                                            icon = PersonaIcons.edit,
                                            contentDescription = stringResource(R.string.terminal_saved_commands_edit),
                                            onClick = { editorTarget = SavedCommandEditTarget(index = index, initial = command) },
                                        )
                                        if (onMove != null) {
                                            JIconButton(
                                                icon = PersonaIcons.collapse,
                                                contentDescription = stringResource(R.string.terminal_saved_commands_move_up),
                                                enabled = index > 0,
                                                onClick = { onMove(index, -1) },
                                            )
                                            JIconButton(
                                                icon = PersonaIcons.expand,
                                                contentDescription = stringResource(R.string.terminal_saved_commands_move_down),
                                                enabled = index < commands.lastIndex,
                                                onClick = { onMove(index, 1) },
                                            )
                                        }
                                        JIconButton(
                                            icon = PersonaIcons.delete,
                                            contentDescription = stringResource(R.string.terminal_saved_commands_delete),
                                            onClick = { onRemove(index) },
                                        )
                                    }
                                }
                            } else if (onRun != null) {
                                {
                                    JIconButton(
                                        icon = PersonaIcons.run,
                                        contentDescription = stringResource(R.string.terminal_saved_commands_run, command),
                                        enabled = canType,
                                        tint = PersonaTheme.palette.accent,
                                        onClick = {
                                            onRun(command)
                                            onDismiss()
                                        },
                                    )
                                }
                            } else null,
                        )
                    }
                }
            }
        }
    }

    editorTarget?.let { target ->
        SavedCommandEditorSheet(
            initial = target.initial,
            isEdit = target.index != null,
            onDismiss = { editorTarget = null },
            onSave = { value ->
                if (target.index == null) onAdd(value) else onUpdate(target.index, value)
                editorTarget = null
            },
        )
    }
}

private data class SavedCommandEditTarget(val index: Int?, val initial: String)

@Composable
private fun SavedCommandEditorSheet(
    initial: String,
    isEdit: Boolean,
    onDismiss: () -> Unit,
    onSave: (String) -> Unit,
) {
    var text by rememberSaveable(initial) { mutableStateOf(initial) }
    val valid = text.trim().isNotEmpty()
    JSheet(
        onDismiss = onDismiss,
        modifier = Modifier.imePadding(),
        title = stringResource(if (isEdit) R.string.terminal_saved_commands_edit else R.string.terminal_saved_commands_add),
    ) {
        JTextField(
            value = text,
            onValueChange = { text = it },
            label = stringResource(R.string.terminal_saved_commands_label),
            placeholder = stringResource(R.string.terminal_saved_commands_placeholder),
            singleLine = true,
            autofill = false,
        )
        Spacer(Modifier.height(Tokens.Space.l))
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JButton(
                text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                onClick = onDismiss,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
            )
            JButton(
                text = stringResource(R.string.terminal_panes_save),
                onClick = { if (valid) onSave(text.trim()) },
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                enabled = valid,
            )
        }
    }
}
