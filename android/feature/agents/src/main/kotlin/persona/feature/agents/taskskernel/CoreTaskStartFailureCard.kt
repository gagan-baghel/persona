package persona.feature.agents.taskskernel

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.contracts.api.CoreTaskStartFailure
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JCodeBlock
import persona.core.designsystem.JIcon
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.startFailureCodeLine
import persona.core.domain.tasks.StartFailurePlain
import persona.feature.agents.R

/**
 * Diagnostic card for a Core Task whose Agent failed to start (`startFailure` / `startError` / `retryWith`).
 * Aligned with Web `TaskStartFailureCard.tsx` and `DESIGN_SYSTEM.md` §3.10.1:
 * neutral card with the red error mark only (never a red fill or ring), coded plain-language cause first,
 * actionable guidance, alternative launcher retry buttons, and collapsible raw details.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun CoreTaskStartFailureCard(
    startError: String?,
    failure: CoreTaskStartFailure?,
    retryWith: List<String>,
    canWrite: Boolean,
    busy: Boolean,
    onRetry: (launcher: String?) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val trimmedError = startError?.trim().orEmpty()
    val signedInAgain = CoreTaskDetailFormat.isSignedInAgain(failure)
    val why = resolveStartFailureHeadline(trimmedError, failure, signedInAgain)
    val help = resolveStartFailureHelp(failure, signedInAgain)
    val launchers = remember(retryWith) { CoreTaskDetailFormat.retryLaunchers(retryWith) }
    val canRetry = CoreTaskDetailFormat.canPlainRetry(failure)
    val facts = remember(failure) {
        buildList {
            failure?.machine?.trim()?.takeIf(String::isNotEmpty)?.let {
                add(R.string.agents_tasks_kernel_start_detail_computer to it)
            }
            failure?.args?.get("launcher")?.trim()?.takeIf(String::isNotEmpty)?.let {
                add(R.string.agents_tasks_kernel_start_detail_launcher to it)
            }
            failure?.args?.get("directory")?.trim()?.takeIf(String::isNotEmpty)?.let {
                add(R.string.agents_tasks_kernel_start_detail_folder to it)
            }
        }
    }
    val rawDetails = trimmedError.takeIf { it.isNotEmpty() && it != why }
    val hasDetails = facts.isNotEmpty() || rawDetails != null
    var detailsExpanded by remember(trimmedError, failure) { mutableStateOf(false) }

    val headline = if (why != null) {
        stringResource(R.string.agents_tasks_kernel_start_failed_with_reason, why)
    } else {
        stringResource(R.string.agents_tasks_kernel_start_failed_title)
    }

    JCard(
        modifier = modifier.fillMaxWidth().testTag("core-detail-start-failure-card"),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(verticalAlignment = Alignment.Top) {
                JIcon(
                    icon = PersonaIcons.error,
                    contentDescription = null,
                    size = Tokens.Size.iconS,
                    tint = palette.danger.dot,
                )
                Spacer(Modifier.width(Tokens.Space.s))
                Column(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Text(
                        text = headline,
                        style = PersonaTheme.type.bodyStrong,
                        color = palette.ink,
                        modifier = Modifier.testTag("core-detail-start-failure-headline"),
                    )
                    if (!help.isNullOrBlank()) {
                        Text(
                            text = help,
                            style = PersonaTheme.type.callout,
                            color = palette.ink2,
                            modifier = Modifier.testTag("core-detail-start-failure-help"),
                        )
                    }
                }
            }

            if (canWrite && (launchers.isNotEmpty() || canRetry)) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    launchers.forEachIndexed { idx, launcher ->
                        JButton(
                            text = stringResource(
                                persona.core.designsystem.R.string.designsystem_use_launcher_instead,
                                launcher,
                            ),
                            onClick = { onRetry(launcher) },
                            kind = if (idx == 0) JButtonKind.Primary else JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.retry,
                            enabled = !busy,
                            modifier = Modifier.testTag("core-detail-retry-launcher-$launcher"),
                        )
                    }
                    if (canRetry) {
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_start_retry_action),
                            onClick = { onRetry(null) },
                            kind = if (launchers.isEmpty()) JButtonKind.Primary else JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.retry,
                            enabled = !busy,
                            modifier = Modifier.testTag("core-detail-retry"),
                        )
                    }
                }
            }

            if (hasDetails) {
                JTextButton(
                    text = stringResource(
                        if (detailsExpanded) persona.core.designsystem.R.string.designsystem_details_collapse
                        else persona.core.designsystem.R.string.designsystem_details_expand,
                    ),
                    onClick = { detailsExpanded = !detailsExpanded },
                    modifier = Modifier.testTag("core-detail-start-failure-details-toggle"),
                )
                if (detailsExpanded) {
                    Column(
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        modifier = Modifier.testTag("core-detail-start-failure-details"),
                    ) {
                        facts.forEach { (labelRes, value) ->
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                            ) {
                                Text(
                                    text = stringResource(labelRes),
                                    style = PersonaTheme.type.caption,
                                    color = palette.ink3,
                                )
                                Text(
                                    text = value,
                                    style = PersonaTheme.type.caption,
                                    color = palette.ink2,
                                    modifier = Modifier.weight(1f),
                                )
                            }
                        }
                        if (rawDetails != null) {
                            JCodeBlock(code = rawDetails, small = true)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun resolveStartFailureHeadline(
    trimmedError: String,
    failure: CoreTaskStartFailure?,
    signedInAgain: Boolean,
): String? {
    val machine = failure?.machine?.trim()?.takeIf(String::isNotEmpty)
    if (signedInAgain) {
        val agent = CoreTaskDetailFormat.signedOutAgentName(failure?.code)
        return if (machine != null) {
            stringResource(R.string.agents_tasks_kernel_start_signed_in_again, agent, machine)
        } else {
            stringResource(R.string.agents_tasks_kernel_start_signed_in_again_unnamed, agent)
        }
    }
    startFailureCodeLine(failure?.code, failure?.args)?.let { return it }
    when (failure?.code) {
        "directory_missing" -> return if (machine != null) {
            stringResource(R.string.agents_tasks_kernel_start_code_directory_missing, machine)
        } else {
            stringResource(R.string.agents_tasks_kernel_start_code_directory_missing_unnamed)
        }
        "claude_not_logged_in", "codex_not_logged_in" -> {
            val agent = CoreTaskDetailFormat.signedOutAgentName(failure.code)
            return if (machine != null) {
                stringResource(R.string.agents_tasks_kernel_start_code_signed_out, agent, machine)
            } else {
                stringResource(R.string.agents_tasks_kernel_start_code_signed_out_unnamed, agent)
            }
        }
    }
    return when (val plain = CoreTaskDetailFormat.plainStartError(trimmedError)) {
        is StartFailurePlain.Known -> stringResource(CoreTaskDetailFormat.startCauseLabelRes(plain.cause))
        is StartFailurePlain.Sentence -> plain.text
        StartFailurePlain.Details -> null
    }
}

@Composable
private fun resolveStartFailureHelp(
    failure: CoreTaskStartFailure?,
    signedInAgain: Boolean,
): String? {
    if (signedInAgain) return stringResource(R.string.agents_tasks_kernel_start_signed_in_again_help)
    return when (failure?.code) {
        "directory_missing" -> stringResource(R.string.agents_tasks_kernel_start_help_directory_missing)
        "claude_not_logged_in", "codex_not_logged_in" -> stringResource(R.string.agents_tasks_kernel_start_help_signed_out)
        "launcher_missing" -> if (failure.args["where"] == "terminal") {
            stringResource(R.string.agents_tasks_kernel_start_help_launcher_missing)
        } else {
            null
        }
        else -> null
    }
}
