package persona.android.quota

import android.appwidget.AppWidgetManager
import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import java.time.Instant
import kotlinx.coroutines.launch
import persona.android.PersonaApp
import persona.android.R
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JCheckbox
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JPage
import persona.core.designsystem.JRow
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens

class QuotaConfigureActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val id = intent.getIntExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, AppWidgetManager.INVALID_APPWIDGET_ID)
        val result = Intent().putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, id)
        setResult(RESULT_CANCELED, result)
        if (intent.action != AppWidgetManager.ACTION_APPWIDGET_CONFIGURE || id <= 0 || id !in QuotaWidget.ids(this)) {
            finish()
            return
        }

        enableEdgeToEdge()
        val app = application as PersonaApp
        val initial = QuotaStore(this).selection(id)
        lifecycleScope.launch { app.quota.openEditor() }
        setContent {
            val style by app.appearance.style.collectAsStateWithLifecycle()
            val display by app.quota.available.collectAsStateWithLifecycle()
            PersonaTheme(style = style) {
                QuotaEditor(display, initial, cancel = ::finish, refresh = {
                    app.scope.launch { app.quota.request(manual = true, resize = false) }
                }) { keys ->
                    lifecycleScope.launch {
                        if (app.quota.configure(id, keys)) setResult(RESULT_OK, result)
                        finish()
                    }
                }
            }
        }
    }
}

@Composable
internal fun QuotaEditor(
    display: QuotaDisplay?,
    initial: Set<String>,
    cancel: () -> Unit,
    refresh: () -> Unit,
    save: (Set<String>) -> Unit,
) {
    var manual by rememberSaveable { mutableStateOf(initial.isNotEmpty()) }
    var picks by rememberSaveable { mutableStateOf(initial.toList()) }
    var saving by remember { mutableStateOf(false) }
    val rows = remember(display?.rows) {
        display?.rows.orEmpty().filter { it.identity.isNotEmpty() }.distinctBy { it.identity }
            .sortedWith(compareBy({ it.provider }, { it.label }, { it.identity }))
    }
    val live = remember(rows) { rows.map { it.identity }.toSet() }
    val missing = picks.any { it !in live }
    val status = if (manual) display?.select(picks.toSet()) else display
    val space = Tokens.Space
    JPage(stringResource(R.string.app_quota_name), bottomBar = {
        Row(Modifier.navigationBarsPadding().padding(space.page), horizontalArrangement = Arrangement.spacedBy(space.m)) {
            JButton(stringResource(R.string.app_cancel), cancel, Modifier.weight(1f), kind = JButtonKind.Secondary, enabled = !saving)
            JButton(stringResource(R.string.app_quota_save), {
                saving = true
                save(if (manual) picks.toSet() else emptySet())
            }, Modifier.weight(1f), enabled = !saving && (!manual || picks.isNotEmpty()))
        }
    }) { insets ->
        LazyColumn(Modifier.padding(horizontal = space.page), contentPadding = insets) {
            item {
                Column(Modifier.padding(vertical = space.l), verticalArrangement = Arrangement.spacedBy(space.m)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(space.s)) {
                        listOf(R.string.app_quota_auto, R.string.app_quota_manual).forEachIndexed { index, label ->
                            val active = manual == (index == 1)
                            JButton(stringResource(label), { manual = index == 1 },
                                Modifier.weight(1f).semantics { selected = active },
                                kind = if (active) JButtonKind.Primary else JButtonKind.Secondary)
                        }
                    }
                    val hint = when {
                        !manual -> R.string.app_quota_auto_hint
                        picks.isEmpty() -> R.string.app_quota_pick
                        else -> R.string.app_quota_manual_hint
                    }
                    Text(stringResource(hint), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
                    if (manual && missing) {
                        Text(stringResource(R.string.app_quota_missing), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
                        JButton(stringResource(R.string.app_quota_forget), { picks = picks.filter { it in live } },
                            kind = JButtonKind.Secondary)
                    }
                }
            }
            itemsIndexed(rows, key = { _, row -> row.identity }) { index, row ->
                val checked = manual && row.identity in picks
                val title = listOf(row.provider, row.label).filter(String::isNotBlank).joinToString(" · ")
                    .ifBlank { stringResource(R.string.app_quota_name) }
                JGroupItem(GroupPosition.of(index, rows.size), grouped = true) {
                    JRow(title, subtitle = resetText(LocalContext.current, row.reset, Instant.now()), titleLines = 3,
                        value = row.left?.let { stringResource(R.string.app_quota_percent, it) } ?: "—",
                        trailing = { JCheckbox(checked, null) }, role = Role.Checkbox, onClick = {
                            picks = when {
                                !manual -> listOf(row.identity)
                                checked -> picks - row.identity
                                else -> picks + row.identity
                            }
                            manual = true
                        })
                }
            }
            item {
                Column(Modifier.padding(vertical = space.l), verticalArrangement = Arrangement.spacedBy(space.s)) {
                    val notice = when {
                        status == null || status.loading -> R.string.app_quota_loading
                        status.failed -> R.string.app_quota_failed
                        !status.paired && !status.demo -> R.string.app_quota_pair
                        rows.isEmpty() -> R.string.app_quota_empty
                        status.stale -> R.string.app_quota_stale
                        else -> null
                    }
                    if (notice != null) Text(stringResource(notice), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
                    if (status != null && (status.paired || status.demo)) {
                        JButton(stringResource(R.string.app_quota_refresh), refresh, Modifier.fillMaxWidth(),
                            kind = JButtonKind.Quiet, enabled = !status.loading)
                    }
                }
            }
        }
    }
}
