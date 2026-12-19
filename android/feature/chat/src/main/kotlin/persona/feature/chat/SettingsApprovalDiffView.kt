package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import persona.core.contracts.SettingsApprovalDiff
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.PersonaTypography
import persona.core.designsystem.Tokens

@Composable
internal fun SettingsApprovalDiffView(diff: SettingsApprovalDiff) {
    val palette = PersonaTheme.palette
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        for (group in diff.groups) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(group.title, style = PersonaTypography.cardBody, fontWeight = FontWeight.SemiBold)
                if (group.candidates.isNotEmpty()) {
                    Column {
                        for (candidate in group.candidates) SettingsCandidateRow(candidate, diff.labels)
                    }
                }
                for (field in group.fields) {
                    Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        Text(field.label, Modifier.weight(1f), style = PersonaTypography.meta, color = palette.ink2)
                        Text(field.after?.let { "${field.before} → $it" } ?: field.before,
                            Modifier.weight(2f), style = PersonaTypography.meta)
                    }
                }
                group.note?.let { Text(it, style = PersonaTypography.meta, color = palette.ink2) }
                SettingsModelIDs(group.candidates, diff.labels.details)
            }
        }
        diff.context?.let { Text(it, style = PersonaTypography.meta, color = palette.ink2) }
    }
}

@Composable
private fun SettingsCandidateRow(row: SettingsApprovalDiff.Candidate, labels: SettingsApprovalDiff.Labels) {
    val palette = PersonaTheme.palette
    val background = when (row.change) {
        SettingsApprovalDiff.Change.Added -> Modifier.background(palette.diffAddFill)
        SettingsApprovalDiff.Change.Removed -> Modifier.background(palette.diffDelFill)
        else -> Modifier
    }
    val ink = if (row.change == SettingsApprovalDiff.Change.Unchanged) palette.ink2 else palette.ink
    Row(
        Modifier.fillMaxWidth().then(background).padding(Tokens.Space.xs),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text("${row.change.mark} ${row.order}",
            Modifier.weight(0.5f).semantics { contentDescription = "${row.changeLabel} · ${labels.order} ${row.order}" },
            style = PersonaTypography.meta, color = ink)
        Column(Modifier.weight(1.45f)) {
            Text(row.model, style = PersonaTypography.meta, fontWeight = FontWeight.SemiBold, color = ink)
            Text(row.launcher, style = PersonaTypography.meta, color = palette.ink2)
            row.options?.let { Text(it, style = PersonaTypography.meta, color = palette.ink2) }
        }
        Column(Modifier.weight(1f)) {
            Text("${labels.effort} ${row.effort}", style = PersonaTypography.meta, color = ink)
            Text("${labels.permission} ${row.permission}", style = PersonaTypography.meta, color = ink)
        }
    }
}

@Composable
private fun SettingsModelIDs(candidates: List<SettingsApprovalDiff.Candidate>, label: String) {
    val rows = remember(candidates) { candidates.filter { it.modelId != null && it.modelId != it.model } }
    if (rows.isEmpty()) return
    var open by remember(rows) { mutableStateOf(false) }
    JTextButton(label, { open = !open })
    if (open) {
        for (row in rows) {
            Text("${row.changeLabel} ${row.order} · ${row.modelId}", style = PersonaTypography.meta, fontFamily = FontFamily.Monospace)
        }
    }
}
