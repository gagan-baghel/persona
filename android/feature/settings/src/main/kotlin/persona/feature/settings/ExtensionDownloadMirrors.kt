package persona.feature.settings

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.KeyboardType
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.api.ExtensionMarketSettings
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.HubOpsApi
import persona.core.contracts.api.validExtensionMirrorUrl
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JChip
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentAssistant
import persona.core.designsystem.UiText
import persona.core.designsystem.failureReasonText
import persona.core.designsystem.text

/**
 * Settings › Hub › Extension download mirrors, aligned with `web/src/views/settings/ExtensionDownloadMirrors.tsx`.
 *
 * Independent of the hub's updater: older hubs and failed update reads must not hide download settings.
 */
internal fun LazyListScope.extensionDownloadMirrorsSection(hubOps: HubOpsApi) {
    item("extension-mirrors-header") {
        JSectionHeader(stringResource(R.string.settings_hub_ops_mirrors))
    }
    item("extension-mirrors-body") {
        ExtensionDownloadMirrorsPanel(hubOps = hubOps)
    }
    item("extension-mirrors-footer") {
        SettingsCaption(
            stringResource(R.string.settings_hub_ops_mirror_security),
            Modifier.padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.s),
        )
    }
}

@Composable
internal fun ExtensionDownloadMirrorsPanel(
    hubOps: HubOpsApi,
    modifier: Modifier = Modifier,
) {
    val assistant = currentAssistant()
    val installed: List<HubManager> = remember(assistant.roster) {
        assistant.roster?.installed.orEmpty()
    }
    val defaultId = remember(assistant.id, assistant.roster) {
        assistant.id.ifBlank { assistant.roster?.defaultManagerId ?: "assistant" }
    }
    var selectedManager by remember(defaultId) { mutableStateOf(defaultId) }
    val effectiveManager = remember(selectedManager, installed, defaultId) {
        when {
            installed.isEmpty() -> selectedManager.ifBlank { "assistant" }
            installed.any { it.id == selectedManager } -> selectedManager
            else -> installed.first().id
        }
    }

    Column(
        modifier = modifier.testTag("extension-download-mirrors"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (installed.size > 1) {
            JGroupItem(GroupPosition.Single) {
                JRow {
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        Text(
                            text = stringResource(R.string.settings_hub_ops_mirror_manager_row),
                            style = PersonaTheme.type.bodyStrong,
                            color = PersonaTheme.palette.ink,
                        )
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .horizontalScroll(rememberScrollState()),
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            installed.forEach { manager ->
                                val label = manager.name.ifBlank { manager.id }
                                JChip(
                                    text = label,
                                    selected = manager.id == effectiveManager,
                                    onClick = { selectedManager = manager.id },
                                    modifier = Modifier.testTag("mirror-manager-${manager.id}"),
                                )
                            }
                        }
                        Text(
                            text = stringResource(R.string.settings_hub_ops_mirror_manager_hint),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                        )
                    }
                }
            }
        }

        key(effectiveManager) {
            ExtensionMirrorEditor(
                hubOps = hubOps,
                manager = effectiveManager,
            )
        }
    }
}

@Composable
private fun ExtensionMirrorEditor(
    hubOps: HubOpsApi,
    manager: String,
) {
    val scope = rememberCoroutineScope()
    var saved by remember { mutableStateOf<ExtensionMarketSettings?>(null) }
    var draft by remember { mutableStateOf<ExtensionMarketSettings?>(null) }
    var loading by remember { mutableStateOf(true) }
    var saving by remember { mutableStateOf(false) }
    var readError by remember { mutableStateOf<UiText?>(null) }
    var writeError by remember { mutableStateOf<UiText?>(null) }
    var confirmed by remember { mutableStateOf(false) }
    var reloadTick by remember { mutableIntStateOf(0) }
    val sequence = remember { intArrayOf(0) }

    LaunchedEffect(hubOps, manager, reloadTick) {
        val seq = ++sequence[0]
        loading = true
        readError = null
        try {
            val loaded = hubOps.getExtensionMarketSettings(manager)
            if (sequence[0] != seq) return@LaunchedEffect
            saved = loaded
            draft = loaded
            readError = null
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (sequence[0] == seq) {
                readError = failureReasonText(error)
            }
        } finally {
            if (sequence[0] == seq) {
                loading = false
            }
        }
    }

    fun submit(next: ExtensionMarketSettings) {
        if (saved == null || loading || saving || readError != null) return
        val seq = ++sequence[0]
        saving = true
        confirmed = false
        writeError = null
        scope.launch {
            try {
                val result = hubOps.setExtensionMarketSettings(manager, next)
                if (sequence[0] != seq) return@launch
                saved = result
                draft = result
                confirmed = true
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (sequence[0] == seq) {
                    writeError = failureReasonText(error)
                }
            } finally {
                if (sequence[0] == seq) {
                    saving = false
                }
            }
        }
    }

    val normalized = draft?.let {
        ExtensionMarketSettings(
            registryMirror = it.registryMirror.trim(),
            catalogMirror = it.catalogMirror.trim(),
        )
    }
    val invalid = normalized != null && (
        !validExtensionMirrorUrl(normalized.registryMirror) ||
            !validExtensionMirrorUrl(normalized.catalogMirror)
        )
    val dirty = saved != null && normalized != null && (
        normalized.registryMirror != saved?.registryMirror ||
            normalized.catalogMirror != saved?.catalogMirror
        )
    val disabled = loading || saving || saved == null || readError != null
    val hasSavedMirrors = !saved?.registryMirror.isNullOrEmpty() || !saved?.catalogMirror.isNullOrEmpty()

    JGroupItem(GroupPosition.Single) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(Tokens.Space.l),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Text(
                text = stringResource(R.string.settings_hub_ops_mirror_scope),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink3,
            )

            if (loading) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.Center,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JSpinner()
                }
            }

            readError?.let { err ->
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    JInlineStatus(
                        text = stringResource(R.string.settings_hub_ops_mirror_read_failed, err.text()),
                        tone = InlineTone.Failed,
                    )
                    JButton(
                        text = stringResource(R.string.settings_hub_ops_retry),
                        onClick = { reloadTick++ },
                        kind = JButtonKind.Secondary,
                    )
                }
            }

            draft?.let { currentDraft ->
                JTextField(
                    value = currentDraft.registryMirror,
                    onValueChange = { value ->
                        draft = currentDraft.copy(registryMirror = value)
                        confirmed = false
                        writeError = null
                    },
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("mirror-registry-input"),
                    label = stringResource(R.string.settings_hub_ops_registry_mirror),
                    supportingText = stringResource(R.string.settings_hub_ops_registry_mirror_hint),
                    singleLine = true,
                    enabled = !disabled,
                    isError = !validExtensionMirrorUrl(currentDraft.registryMirror.trim()),
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri),
                )

                JTextField(
                    value = currentDraft.catalogMirror,
                    onValueChange = { value ->
                        draft = currentDraft.copy(catalogMirror = value)
                        confirmed = false
                        writeError = null
                    },
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("mirror-catalog-input"),
                    label = stringResource(R.string.settings_hub_ops_catalog_mirror),
                    supportingText = stringResource(R.string.settings_hub_ops_catalog_mirror_hint),
                    singleLine = true,
                    enabled = !disabled,
                    isError = !validExtensionMirrorUrl(currentDraft.catalogMirror.trim()),
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri),
                )

                if (invalid) {
                    JInlineStatus(
                        text = stringResource(R.string.settings_hub_ops_mirror_invalid),
                        tone = InlineTone.Failed,
                    )
                }

                writeError?.let { err ->
                    JInlineStatus(
                        text = stringResource(R.string.settings_hub_ops_mirror_write_failed, err.text()),
                        tone = InlineTone.Failed,
                    )
                }

                if (confirmed) {
                    JInlineStatus(
                        text = stringResource(R.string.settings_hub_ops_mirror_saved),
                        tone = InlineTone.Done,
                    )
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Spacer(Modifier.weight(1f))
                    JButton(
                        text = stringResource(R.string.settings_hub_ops_mirror_clear),
                        onClick = { submit(ExtensionMarketSettings(registryMirror = "", catalogMirror = "")) },
                        kind = JButtonKind.Secondary,
                        enabled = !disabled && hasSavedMirrors,
                        modifier = Modifier.testTag("mirror-clear-button"),
                    )
                    JButton(
                        text = stringResource(R.string.settings_hub_ops_mirror_save),
                        onClick = { normalized?.let(::submit) },
                        enabled = !disabled && !invalid && dirty,
                        loading = saving,
                        modifier = Modifier.testTag("mirror-save-button"),
                    )
                }
            }
        }
    }
}
