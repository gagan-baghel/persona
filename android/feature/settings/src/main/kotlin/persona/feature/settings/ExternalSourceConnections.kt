package persona.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.isExternalSourcesUnsupported
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JDialog
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

internal class ExternalSourceConnectionsState {
    var loading by mutableStateOf(true)
    var unsupported by mutableStateOf(false)
    var error by mutableStateOf<String?>(null)
    var bindings by mutableStateOf<List<ExternalBinding>?>(null)
    var editing by mutableStateOf<ExternalBinding?>(null)
    var creating by mutableStateOf(false)
    var disconnecting by mutableStateOf<ExternalBinding?>(null)
    var disconnectBusy by mutableStateOf(false)
    var disconnectError by mutableStateOf<String?>(null)
    var attempt by mutableIntStateOf(0)

    fun reload() {
        attempt++
    }
}

@Composable
internal fun rememberExternalSourceConnectionsState(
    api: ExternalSourcesApi,
    targetKind: String,
    targetId: String,
): ExternalSourceConnectionsState {
    val res = LocalResources.current
    val state = remember(api, targetKind, targetId) { ExternalSourceConnectionsState() }
    LaunchedEffect(api, targetKind, targetId, state.attempt) {
        state.loading = true
        state.error = null
        state.unsupported = false
        try {
            state.bindings = api.listBindings(targetKind = targetKind, targetId = targetId)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (isExternalSourcesUnsupported(e)) {
                state.unsupported = true
            } else {
                state.error = ExternalSourcesText.writeErrorText(res, e)
            }
        } finally {
            state.loading = false
        }
    }
    return state
}

internal fun LazyListScope.externalSourceConnectionsItems(
    state: ExternalSourceConnectionsState,
) {
    if (state.unsupported) return
    item("ext-src-conn-header") {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JSectionHeader(
                title = stringResource(R.string.settings_ext_src_section),
                modifier = Modifier.weight(1f),
            )
            if (state.bindings != null) {
                JTextButton(
                    text = stringResource(R.string.settings_ext_src_add_binding),
                    onClick = { state.creating = true },
                    modifier = Modifier.testTag("ext-src-conn-add"),
                    icon = PersonaIcons.add,
                )
            }
        }
    }
    if (state.loading && state.bindings == null) {
        item("ext-src-conn-loading") { JLoading() }
    }
    state.error?.let { err ->
        item("ext-src-conn-error") {
            JNotice(
                text = err,
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.settings_ext_src_retry),
                onAction = { state.reload() },
            )
        }
    }
    val rows = state.bindings
    if (rows != null && rows.isEmpty()) {
        item("ext-src-conn-empty") {
            JGroupItem(GroupPosition.Single) {
                JRow(title = stringResource(R.string.settings_ext_src_no_bindings))
            }
        }
    } else if (!rows.isNullOrEmpty()) {
        itemsIndexed(rows, key = { _, b -> "ext-conn-${b.id}" }) { index, binding ->
            val res = LocalResources.current
            val label = ExternalSourcesText.externalRefLabel(res, binding.externalRef)
            val summary = ExternalSourcesText.formatPolicySummary(res, binding.policy)
            JGroupItem(GroupPosition.of(index, rows.size)) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.s)
                        .testTag("ext-src-conn-row-${binding.id}"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Text(text = label, style = PersonaTheme.type.bodyStrong, color = PersonaTheme.palette.ink)
                    Text(text = summary, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs, Alignment.End),
                    ) {
                        JButton(
                            text = stringResource(R.string.settings_ext_src_edit),
                            onClick = { state.editing = binding },
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.edit,
                        )
                        JButton(
                            text = stringResource(R.string.settings_ext_src_disconnect),
                            onClick = {
                                state.disconnectError = null
                                state.disconnecting = binding
                            },
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.delete,
                        )
                    }
                }
            }
        }
    }
}

@Composable
internal fun ExternalSourceConnectionsOverlays(
    api: ExternalSourcesApi,
    targetKind: String,
    targetId: String,
    targetTitle: String,
    state: ExternalSourceConnectionsState,
    onChanged: (() -> Unit)? = null,
) {
    val res = LocalResources.current
    val feedback = LocalAppFeedback.current
    val scope = rememberCoroutineScope()

    if (state.creating || state.editing != null) {
        BindingDialog(
            api = api,
            binding = state.editing,
            target = ExternalBindingTargetPreset(targetKind, targetId, targetTitle),
            onClose = {
                state.creating = false
                state.editing = null
            },
            onSaved = {
                state.reload()
                onChanged?.invoke()
            },
        )
    }

    state.disconnecting?.let { binding ->
        val refLabel = ExternalSourcesText.externalRefLabel(res, binding.externalRef)
        JDialog(
            onDismiss = { if (!state.disconnectBusy) state.disconnecting = null },
            title = stringResource(R.string.settings_ext_src_disconnect_title),
            destructive = true,
            confirmEnabled = !state.disconnectBusy,
            confirmLoading = state.disconnectBusy,
            confirm = stringResource(R.string.settings_ext_src_disconnect) to {
                state.disconnectBusy = true
                state.disconnectError = null
                scope.launch {
                    try {
                        api.deleteBinding(binding.id)
                        state.disconnecting = null
                        state.reload()
                        onChanged?.invoke()
                        feedback?.notice(res.getString(R.string.settings_ext_src_disconnected), FeedbackStyle.Success)
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        state.disconnectError = ExternalSourcesText.writeErrorText(res, e)
                    } finally {
                        state.disconnectBusy = false
                    }
                }
            },
            content = {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    Text(text = refLabel, style = PersonaTheme.type.bodyStrong, color = PersonaTheme.palette.ink)
                    Text(
                        text = stringResource(R.string.settings_ext_src_disconnect_body),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink2,
                    )
                    state.disconnectError?.let { err ->
                        JInlineStatus(text = err, tone = InlineTone.Failed)
                    }
                }
            },
        )
    }
}
