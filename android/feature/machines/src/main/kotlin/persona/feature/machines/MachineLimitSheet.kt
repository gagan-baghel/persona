package persona.feature.machines

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.contracts.MetricSample
import persona.core.designsystem.JIcon
import persona.core.designsystem.JLinearProgress
import persona.core.designsystem.JSheet
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons

/** Which limit sheet is up: the computer and the alert its row showed when tapped. */
internal data class LimitSheetRequest(val machineId: String, val machineName: String, val alert: MetricAlert)

/** The same alert in the computer's latest sample while the sheet is open, or the one tapped once the problem has gone. */
internal fun liveLimitAlert(tapped: MetricAlert, sample: MetricSample?, cores: Int?): MetricAlert =
    alerts(sample, cores).firstOrNull { it.kind == tapped.kind && it.problem != null } ?: tapped

/** What the user can do about a limit: restart Persona for open files; quit the named program, or programs, for processes. */
@StringRes
internal fun limitAdvice(alert: MetricAlert): Int = when {
    alert.kind == MetricAlertKind.OpenFiles -> R.string.machines_limit_open_files_do
    limitCulprit(alert) != null -> R.string.machines_limit_processes_do_culprit
    else -> R.string.machines_limit_processes_do
}

/** The program holding ended processes the node named, if any. */
internal fun limitCulprit(alert: MetricAlert): String? = alert.problem?.culprit?.trim()?.takeIf { it.isNotEmpty() }

/**
 * What a Too many processes or Too many open files row opens (#20496, docs/server/machines.md "Health problems"), the
 * web's `AlertLimits.tsx` in three parts: what is wrong (the count against its limit, the program holding ended
 * processes when the node names one), why it matters (and that Persona starts no new Agents there while it is
 * critical), and what to do.
 */
@Composable
internal fun MachineLimitSheet(machineName: String, alert: MetricAlert, onDismiss: () -> Unit) {
    JSheet(onDismiss, Modifier.testTag("machine-limit-sheet"), title = machineName, scrollable = true) { MachineLimitBody(alert) }
}

/** The sheet's content under its title (the computer's name): the alert, then what is wrong, why, and what to do. */
@Composable
internal fun ColumnScope.MachineLimitBody(alert: MetricAlert) {
    val locale = currentLocale
    val palette = PersonaTheme.palette
    val problem = alert.problem
    val files = alert.kind == MetricAlertKind.OpenFiles
    val tone = if (alert.critical) palette.danger.dot else palette.working.dot
    val culprit = limitCulprit(alert)
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JIcon(PersonaIcons.errorFilled, null, size = Tokens.Size.iconXS, tint = tone)
        Text(stringResource(alert.label), style = PersonaTheme.type.headline, color = palette.ink)
    }
    LimitPart(R.string.machines_limit_part_what) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(stringResource(if (files) R.string.machines_limit_open_files_figure else R.string.machines_limit_processes_figure),
                Modifier.weight(1f), style = PersonaTheme.type.callout, color = palette.ink2)
            Text(problem?.let { ofLimitText(it, locale) } ?: "—", Modifier.testTag("machine-limit-count"),
                style = PersonaTheme.type.bodyStrong, color = palette.ink)
        }
        JLinearProgress(problem?.share ?: 0f, Modifier.padding(top = Tokens.Space.xs), color = tone)
        if (culprit != null) {
            Text(stringResource(R.string.machines_limit_culprit, culprit, LocalizedFormats.number(problem?.culpritCount ?: 0, locale)),
                Modifier.padding(top = Tokens.Space.s).testTag("machine-limit-culprit"), style = PersonaTheme.type.callout, color = palette.ink2)
        }
    }
    LimitPart(R.string.machines_limit_part_why) {
        Text(stringResource(if (files) R.string.machines_limit_open_files_why else R.string.machines_limit_processes_why),
            style = PersonaTheme.type.callout, color = palette.ink2)
        if (alert.critical) {
            Text(stringResource(R.string.machines_limit_refused), Modifier.padding(top = Tokens.Space.s).testTag("machine-limit-refused"),
                style = PersonaTheme.type.bodyStrong, color = palette.ink)
        }
    }
    LimitPart(R.string.machines_limit_part_do) {
        Text(if (culprit != null && !files) stringResource(limitAdvice(alert), culprit) else stringResource(limitAdvice(alert)),
            style = PersonaTheme.type.callout, color = palette.ink2)
    }
}

/** One of the sheet's three parts under its caption. */
@Composable
private fun ColumnScope.LimitPart(@StringRes title: Int, content: @Composable ColumnScope.() -> Unit) {
    Text(stringResource(title), Modifier.padding(top = Tokens.Space.l, bottom = Tokens.Space.xs), style = PersonaTheme.type.caption,
        color = PersonaTheme.palette.ink3)
    content()
}
