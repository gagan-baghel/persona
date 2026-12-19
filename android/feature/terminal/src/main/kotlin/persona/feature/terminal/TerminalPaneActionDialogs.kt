package persona.feature.terminal

import android.content.res.Resources
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.MAX_TAB_LABEL_LENGTH
import persona.core.contracts.api.PaneGitOp
import persona.core.contracts.api.PaneGitResult
import persona.core.contracts.api.normalizeTabLabel
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTextField
import persona.core.designsystem.JDialog
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

private val KNOWN_HOST_PREFIXES = setOf("herdr", "herdr-core", "orca", "tern", "rex", "botmux", "tmux")

/** Host kind inferred from a pane id prefix (`orca:tab1:leaf1` -> `orca`), defaulting to `herdr`. */
internal fun paneHostKind(paneId: String?): String {
    val raw = paneId?.trim().orEmpty()
    if (raw.isEmpty()) return "herdr"
    val prefix = raw.substringBefore(':', "")
    return if (prefix in KNOWN_HOST_PREFIXES) prefix else "herdr"
}

/** Localized feedback summary for a completed `panes/git` call, matching Web `gitOutcomeText`. */
internal fun formatGitOutcome(resources: Resources, op: PaneGitOp, result: PaneGitResult): String {
    val detail = when (result.outcome) {
        PaneGitResult.OUTCOME_FETCHED -> resources.getString(R.string.terminal_git_outcome_fetched)
        PaneGitResult.OUTCOME_UP_TO_DATE -> resources.getString(R.string.terminal_git_outcome_up_to_date)
        PaneGitResult.OUTCOME_PULLED -> resources.getString(R.string.terminal_git_outcome_pulled)
        PaneGitResult.OUTCOME_NOTHING_TO_PUSH -> resources.getString(R.string.terminal_git_outcome_nothing_to_push)
        PaneGitResult.OUTCOME_PUSHED -> resources.getString(R.string.terminal_git_outcome_pushed)
        else -> result.message.trim()
            .ifEmpty { result.output.lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty() }
            .ifEmpty { resources.getString(R.string.terminal_git_done_fallback) }
    }
    val template = when (op) {
        PaneGitOp.Fetch -> R.string.terminal_git_fetch_done
        PaneGitOp.Pull -> R.string.terminal_git_pull_done
        PaneGitOp.Push -> R.string.terminal_git_push_done
    }
    return resources.getString(template, detail)
}

/** Localized error notice for a failed `panes/git` call. */
internal fun formatGitFailure(resources: Resources, op: PaneGitOp, error: String): String {
    val template = when (op) {
        PaneGitOp.Fetch -> R.string.terminal_git_fetch_failed
        PaneGitOp.Pull -> R.string.terminal_git_pull_failed
        PaneGitOp.Push -> R.string.terminal_git_push_failed
    }
    return resources.getString(template, error)
}

/**
 * Sheet to rename a terminal tab (`POST /api/v1/machines/{mid}/tabs/rename`), prefilled with its current label,
 * with non-empty and 80-character validation and IME padding.
 */
@Composable
internal fun RenameTabSheet(
    initialLabel: String,
    busy: Boolean,
    onDismiss: () -> Unit,
    onSave: (String) -> Unit,
) {
    var text by rememberSaveable(initialLabel) { mutableStateOf(initialLabel) }
    val normalized = normalizeTabLabel(text)
    val initialNormalized = normalizeTabLabel(initialLabel)
    val tooLong = normalized.codePointCount(0, normalized.length) > MAX_TAB_LABEL_LENGTH
    val valid = normalized.isNotEmpty() && !tooLong && normalized != initialNormalized
    JSheet(
        onDismiss = onDismiss,
        modifier = Modifier.imePadding(),
        title = stringResource(R.string.terminal_panes_rename_tab_title),
        dismissible = !busy,
    ) {
        JTextField(
            value = text,
            onValueChange = { text = it },
            label = stringResource(R.string.terminal_panes_tab_name_label),
            placeholder = stringResource(R.string.terminal_panes_tab_name_placeholder),
            supportingText = if (tooLong) stringResource(R.string.terminal_panes_tab_name_too_long, MAX_TAB_LABEL_LENGTH) else null,
            singleLine = true,
            enabled = !busy,
            isError = tooLong,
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
                enabled = !busy,
            )
            JButton(
                text = stringResource(R.string.terminal_panes_save),
                onClick = { onSave(normalized) },
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                enabled = valid && !busy,
                loading = busy,
            )
        }
    }
}

/** Destructive confirmation dialog before closing a whole tab and all of its panes (`tabs/close`). */
@Composable
internal fun CloseTabDialog(
    tabLabel: String,
    paneCount: Int,
    busy: Boolean,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
) {
    val count = paneCount.coerceAtLeast(1)
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.terminal_panes_close_tab_title, tabLabel),
        text = pluralStringResource(R.plurals.terminal_panes_close_tab_detail, count, count),
        destructive = true,
        confirmEnabled = !busy,
        confirmLoading = busy,
        confirm = stringResource(R.string.terminal_panes_close_tab) to onConfirm,
    )
}

/** Confirmation dialog before running Git Push (`panes/git {op: "push"}`), matching Web #1883. */
@Composable
internal fun GitPushConfirmDialog(
    branch: String,
    busy: Boolean,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
) {
    val text = if (branch.isNotBlank()) {
        stringResource(R.string.terminal_git_push_confirm_detail, branch)
    } else {
        stringResource(R.string.terminal_git_push_confirm_detail_current)
    }
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.terminal_git_push_confirm_title),
        text = text,
        confirmEnabled = !busy,
        confirmLoading = busy,
        confirm = stringResource(R.string.terminal_git_push_confirm_action) to onConfirm,
    )
}

/**
 * Sheet to pick an eligible launcher for "Run agent here…" (`POST /api/v1/machines/{mid}/panes/agent`), with
 * manual launcher input fallback when launcher listing is unavailable or empty.
 */
@Composable
internal fun RunAgentHereSheet(
    state: RunHereLaunchersState,
    busy: Boolean,
    onDismiss: () -> Unit,
    onRun: (launcher: String, displayName: String) -> Unit,
) {
    var manualLauncher by rememberSaveable(state.machineId) { mutableStateOf("") }
    JSheet(
        onDismiss = onDismiss,
        modifier = Modifier.imePadding(),
        title = stringResource(R.string.terminal_panes_run_agent_title),
        dismissible = !busy,
        scrollable = true,
    ) {
        when {
            state.loading -> {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JSpinner(Modifier.size(Tokens.Space.l))
                    Text(
                        stringResource(R.string.terminal_panes_run_agent_loading),
                        style = PersonaTheme.type.body,
                        color = PersonaTheme.palette.ink2,
                    )
                }
            }
            state.launchers.isNotEmpty() -> {
                Column {
                    state.launchers.forEachIndexed { index, launcher ->
                        JGroupItem(GroupPosition.of(index, state.launchers.size)) {
                            JRow(
                                title = launcher.title,
                                subtitle = runHereLauncherSubtitle(launcher),
                                enabled = !busy,
                                onClick = { onRun(launcher.name, launcher.title) },
                                leading = {
                                    JIcon(
                                        PersonaIcons.agents,
                                        null,
                                        size = Tokens.Space.l,
                                        tint = PersonaTheme.palette.ink2,
                                        decorative = true,
                                    )
                                },
                                trailing = if (busy) ({ JSpinner(Modifier.size(Tokens.Space.l)) }) else null,
                            )
                        }
                    }
                }
            }
            else -> {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                    state.error?.let { err ->
                        JNotice(err, status = Status.NeedsYou)
                    }
                    Text(
                        stringResource(R.string.terminal_panes_run_agent_empty),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink2,
                    )
                    JTextField(
                        value = manualLauncher,
                        onValueChange = { manualLauncher = it },
                        label = stringResource(R.string.terminal_panes_run_agent_launcher_label),
                        placeholder = stringResource(R.string.terminal_panes_run_agent_launcher_placeholder),
                        singleLine = true,
                        enabled = !busy,
                        autofill = false,
                    )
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
                            enabled = !busy,
                        )
                        JButton(
                            text = stringResource(R.string.terminal_panes_run_agent_start),
                            onClick = {
                                val trimmed = manualLauncher.trim()
                                if (trimmed.isNotEmpty()) onRun(trimmed, trimmed)
                            },
                            kind = JButtonKind.Primary,
                            size = JButtonSize.Medium,
                            enabled = manualLauncher.trim().isNotEmpty() && !busy,
                            loading = busy,
                        )
                    }
                }
            }
        }
    }
}

private fun runHereLauncherSubtitle(launcher: AgentLauncher): String? {
    val displayName = launcher.displayName?.trim()
    val health = launcher.health
    val parts = buildList {
        if (!displayName.isNullOrEmpty() && displayName != launcher.name) {
            add(launcher.name)
        }
        launcher.model?.trim()?.takeIf(String::isNotEmpty)?.let(::add)
        if (health?.state == "blocked") {
            health.error?.trim()?.takeIf(String::isNotEmpty)?.let(::add)
        }
    }
    return parts.joinToString(" · ").ifEmpty { null }
}
