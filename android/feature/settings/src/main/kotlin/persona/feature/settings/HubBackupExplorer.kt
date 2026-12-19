package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.rememberScrollState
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.api.HubBackupBrowseEntry
import persona.core.contracts.api.HubBackupEntriesResponse
import persona.core.contracts.api.HubBackupScopeResponse
import persona.core.contracts.api.HubOpsApi
import persona.core.contracts.api.HubUpdateBackup
import persona.core.contracts.api.HubUpdateDevelopment
import persona.core.contracts.api.HubUpdateStatus
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JChip
import persona.core.designsystem.JDialog
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.UiText
import persona.core.designsystem.failureReasonText
import persona.core.designsystem.text
import persona.core.designsystem.icons.PhIcon
import persona.core.designsystem.icons.PersonaIcons

internal enum class HubBackupExplorerMode { Scope, Snapshot }

internal enum class HubBackupScopeFilter { All, Included, Excluded }

internal data class HubBackupExplorerRequest(
    val mode: HubBackupExplorerMode,
    val snapshotId: String? = null,
    val nonce: Int,
)

private val SafePurposeKeyRegex = Regex("^[a-z0-9_]+$")
private val RetainOptions = listOf(1, 2, 3, 5, 10, 20, 50)
private val BackupDateFormatter: DateTimeFormatter =
    DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm:ss", Locale.US)

internal fun formatBackupDate(iso: String?, fallback: String, zone: ZoneId = ZoneId.systemDefault()): String {
    if (iso.isNullOrBlank()) return fallback
    val instant = runCatching { Instant.parse(iso) }.getOrNull() ?: return fallback
    return BackupDateFormatter.withZone(zone).format(instant)
}

internal fun formatBackupBytes(size: Long): String {
    if (size < 0) return "0 B"
    if (size < 1024L) return "$size B"
    val units = arrayOf("KB", "MB", "GB", "TB")
    var value = size.toDouble()
    var unitIndex = -1
    while (value >= 1024.0 && unitIndex < units.lastIndex) {
        value /= 1024.0
        unitIndex++
    }
    return if (value >= 100.0) {
        String.format(Locale.US, "%.0f %s", value, units[unitIndex])
    } else if (value >= 10.0) {
        String.format(Locale.US, "%.1f %s", value, units[unitIndex])
    } else {
        String.format(Locale.US, "%.2f %s", value, units[unitIndex])
    }
}

internal fun savedBackupFolder(dev: HubUpdateDevelopment): String {
    val recommended = dev.backupDefaultDirectory.orEmpty()
    val effective = dev.backupDirectory ?: recommended
    val isDefault = dev.backupDirectoryIsDefault ?: (effective == recommended)
    return if (isDefault) "" else effective
}

/**
 * Resolves the localized plain-language purpose for a backup entry, falling back to the hub's
 * English [HubBackupBrowseEntry.purpose] text for unknown keys (matching Web `backupEntryPurpose`).
 */
internal fun backupEntryPurpose(
    entry: HubBackupBrowseEntry,
    resources: Resources,
    packageName: String,
): String {
    if (entry.purposeKey == "undeclared" && entry.included) {
        return resources.getString(R.string.settings_hub_ops_backup_purpose_undeclared_saved)
    }
    if (SafePurposeKeyRegex.matches(entry.purposeKey)) {
        val resId = resources.getIdentifier(
            "settings_hub_ops_backup_purpose_${entry.purposeKey}",
            "string",
            packageName,
        )
        if (resId != 0) {
            return resources.getString(resId)
        }
    }
    return entry.purpose
}

internal fun backupEntryIcon(kind: String): PhIcon = when (kind) {
    "dir" -> PersonaIcons.folder
    "symlink" -> PersonaIcons.link
    "program" -> PersonaIcons.archive
    "database" -> PersonaIcons.server
    else -> PersonaIcons.file
}

internal fun backupEntryMetric(entry: HubBackupBrowseEntry, resources: Resources): String {
    val parts = buildList {
        entry.fileCount?.let { count ->
            val res = if (count == 1L) {
                R.string.settings_hub_ops_backup_file_count_one
            } else {
                R.string.settings_hub_ops_backup_file_count_other
            }
            add(resources.getString(res, count.toInt()))
        }
        entry.size?.let { bytes ->
            add(formatBackupBytes(bytes))
        }
    }
    return parts.joinToString(" · ")
}

internal fun snapshotOptionLabel(backup: HubUpdateBackup, resources: Resources): String {
    val unknown = resources.getString(R.string.settings_hub_ops_unknown)
    val commitPart = if (backup.commit.isNotBlank()) {
        "${formatBackupDate(backup.updatedAt, unknown)} · ${backup.commit.take(12)}"
    } else {
        unknown
    }
    return "${resources.getString(R.string.settings_hub_ops_backup_version)} · $commitPart"
}

/**
 * Settings › Hub › Development backup & read-only backup explorer, aligned with
 * `web/src/views/settings/HubSettings.tsx` (`DevelopmentBackup`) and `HubBackupExplorer.tsx`.
 */
internal fun LazyListScope.hubDevelopmentBackupSection(
    status: HubUpdateStatus,
    hubOps: HubOpsApi,
    onStatusUpdated: (HubUpdateStatus) -> Unit,
) {
    val dev = status.development ?: return
    item("dev-backup-header") {
        JSectionHeader(stringResource(R.string.settings_hub_ops_dev_backup))
    }
    item("dev-backup-panel") {
        HubDevelopmentBackupPanel(
            status = status,
            development = dev,
            hubOps = hubOps,
            onStatusUpdated = onStatusUpdated,
        )
    }
    item("dev-backup-footer") {
        SettingsCaption(
            stringResource(R.string.settings_hub_ops_dev_backup_footer),
            Modifier.padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.s),
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HubDevelopmentBackupPanel(
    status: HubUpdateStatus,
    development: HubUpdateDevelopment,
    hubOps: HubOpsApi,
    onStatusUpdated: (HubUpdateStatus) -> Unit,
    modifier: Modifier = Modifier,
) {
    val scope = rememberCoroutineScope()
    val resources = LocalResources.current

    val recommended = development.backupDefaultDirectory.orEmpty()
    val savedDir = remember(development) { savedBackupFolder(development) }
    val savedRetain = development.backupRetain ?: 3

    var dirDraft by remember(savedDir) { mutableStateOf(savedDir) }
    var retainDraft by remember(savedRetain) { mutableIntStateOf(savedRetain) }
    var savingSettings by remember { mutableStateOf(false) }
    var settingsSaved by remember { mutableStateOf(false) }
    var settingsError by remember { mutableStateOf<UiText?>(null) }

    var backups by remember { mutableStateOf<List<HubUpdateBackup>>(emptyList()) }
    var loadingBackups by remember { mutableStateOf(true) }
    var backupListError by remember { mutableStateOf<UiText?>(null) }
    var backupReloadTick by remember { mutableIntStateOf(0) }
    var selectedBackupId by remember { mutableStateOf("") }
    var confirmApplyBackup by remember { mutableStateOf<HubUpdateBackup?>(null) }
    var applyingBackup by remember { mutableStateOf(false) }
    var applyError by remember { mutableStateOf<UiText?>(null) }

    var explorerOpen by remember { mutableStateOf(false) }
    var explorerRequest by remember { mutableStateOf<HubBackupExplorerRequest?>(null) }
    var explorerNonce by remember { mutableIntStateOf(0) }

    LaunchedEffect(hubOps, development.backupDirectory, status.backup?.id, backupReloadTick) {
        loadingBackups = true
        backupListError = null
        try {
            val loaded = hubOps.listBackups()
            backups = loaded
            if (loaded.none { it.id == selectedBackupId }) {
                selectedBackupId = loaded.firstOrNull()?.id.orEmpty()
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            backupListError = failureReasonText(error)
        } finally {
            loadingBackups = false
        }
    }

    val trimmedDir = dirDraft.trim()
    val customDir = trimmedDir.isNotEmpty() && trimmedDir != recommended
    val nextDir = if (customDir) trimmedDir else ""
    val settingsDirty = nextDir != savedDir || retainDraft != savedRetain
    val retainChoices = remember(savedRetain) { (RetainOptions + savedRetain).distinct().sorted() }
    val selectedBackup = backups.firstOrNull { it.id == selectedBackupId }

    Column(
        modifier = modifier.testTag("hub-development-backup"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        // 1. Backup folder & retain settings
        JGroupItem(GroupPosition.Single) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(Tokens.Space.l),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                JTextField(
                    value = dirDraft,
                    onValueChange = {
                        dirDraft = it
                        settingsSaved = false
                        settingsError = null
                    },
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("backup-folder-input"),
                    label = stringResource(R.string.settings_hub_ops_backup_folder),
                    placeholder = recommended.ifBlank { null },
                    supportingText = stringResource(R.string.settings_hub_ops_backup_folder_hint),
                    singleLine = true,
                    enabled = !savingSettings,
                )

                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(
                        text = stringResource(R.string.settings_hub_ops_backup_retain),
                        style = PersonaTheme.type.bodyStrong,
                        color = PersonaTheme.palette.ink,
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        retainChoices.forEach { count ->
                            JChip(
                                text = count.toString(),
                                selected = retainDraft == count,
                                onClick = {
                                    if (!savingSettings) {
                                        retainDraft = count
                                        settingsSaved = false
                                        settingsError = null
                                    }
                                },
                                modifier = Modifier.testTag("backup-retain-$count"),
                            )
                        }
                    }
                    Text(
                        text = stringResource(
                            if (development.builtinQuiesce) {
                                R.string.settings_hub_ops_backup_builtin
                            } else {
                                R.string.settings_hub_ops_backup_external
                            },
                        ),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink3,
                    )
                }

                settingsError?.let { err ->
                    JInlineStatus(
                        text = stringResource(R.string.settings_hub_ops_save_failed, err.text()),
                        tone = InlineTone.Failed,
                    )
                }
                if (settingsSaved) {
                    JInlineStatus(
                        text = stringResource(R.string.settings_hub_ops_backup_saved),
                        tone = InlineTone.Done,
                    )
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Spacer(Modifier.weight(1f))
                    if (customDir) {
                        JButton(
                            text = stringResource(R.string.settings_hub_ops_use_recommended),
                            onClick = {
                                dirDraft = ""
                                settingsSaved = false
                                settingsError = null
                            },
                            kind = JButtonKind.Secondary,
                            enabled = !savingSettings,
                        )
                    }
                    JButton(
                        text = stringResource(R.string.settings_hub_ops_save_backup),
                        onClick = {
                            if (!settingsDirty || savingSettings) return@JButton
                            savingSettings = true
                            settingsSaved = false
                            settingsError = null
                            scope.launch {
                                try {
                                    val updated = hubOps.saveBackupSettings(
                                        directory = if (nextDir != savedDir) nextDir else null,
                                        retain = retainDraft,
                                    )
                                    onStatusUpdated(updated)
                                    settingsSaved = true
                                } catch (cancelled: CancellationException) {
                                    throw cancelled
                                } catch (error: Exception) {
                                    settingsError = failureReasonText(error)
                                } finally {
                                    savingSettings = false
                                }
                            }
                        },
                        enabled = settingsDirty && !savingSettings,
                        loading = savingSettings,
                        modifier = Modifier.testTag("backup-settings-save"),
                    )
                }
            }
        }

        // 2. Saved snapshots discovery & controlled program restore
        JGroupItem(GroupPosition.Single) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(Tokens.Space.l),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Text(
                        text = stringResource(R.string.settings_hub_ops_backup_select_snapshot),
                        style = PersonaTheme.type.bodyStrong,
                        color = PersonaTheme.palette.ink,
                        modifier = Modifier.weight(1f),
                    )
                    JIconButton(
                        icon = PersonaIcons.retry,
                        contentDescription = stringResource(R.string.settings_hub_ops_backup_refresh),
                        onClick = { backupReloadTick++ },
                        enabled = !loadingBackups,
                    )
                }

                if (loadingBackups && backups.isEmpty()) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.Center,
                    ) {
                        JSpinner()
                    }
                } else if (backupListError != null) {
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        JInlineStatus(
                            text = stringResource(R.string.settings_hub_ops_backup_error, backupListError!!.text()),
                            tone = InlineTone.Failed,
                        )
                        JButton(
                            text = stringResource(R.string.settings_hub_ops_retry),
                            onClick = { backupReloadTick++ },
                            kind = JButtonKind.Secondary,
                        )
                    }
                } else if (backups.isEmpty()) {
                    Text(
                        text = stringResource(R.string.settings_hub_ops_backup_no_snapshots),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink3,
                    )
                } else {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        backups.forEach { backup ->
                            JChip(
                                text = snapshotOptionLabel(backup, resources),
                                selected = backup.id == selectedBackup?.id,
                                onClick = { selectedBackupId = backup.id },
                                modifier = Modifier.testTag("backup-snapshot-chip-${backup.id}"),
                            )
                        }
                    }

                    selectedBackup?.let { chosen ->
                        val unknown = stringResource(R.string.settings_hub_ops_unknown)
                        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                            Text(
                                text = "${stringResource(R.string.settings_hub_ops_target_commit)}: ${
                                    if (chosen.commit.isNotBlank()) {
                                        "${formatBackupDate(chosen.updatedAt, unknown)} · ${chosen.commit.take(12)}"
                                    } else {
                                        unknown
                                    }
                                }",
                                style = PersonaTheme.type.codeSmall,
                                color = PersonaTheme.palette.ink2,
                            )
                            Text(
                                text = "${stringResource(R.string.settings_hub_ops_backup_created_at)}: ${
                                    formatBackupDate(chosen.createdAt, unknown)
                                }",
                                style = PersonaTheme.type.caption,
                                color = PersonaTheme.palette.ink3,
                            )
                            Text(
                                text = stringResource(R.string.settings_hub_ops_program_backup_hint),
                                style = PersonaTheme.type.caption,
                                color = PersonaTheme.palette.ink3,
                            )
                        }

                        applyError?.let { err ->
                            JInlineStatus(
                                text = stringResource(R.string.settings_hub_ops_start_failed, err.text()),
                                tone = InlineTone.Failed,
                            )
                        }

                        if (!status.working) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                            ) {
                                JButton(
                                    text = stringResource(R.string.settings_hub_ops_inspect_backup_contents),
                                    onClick = {
                                        explorerNonce++
                                        explorerRequest = HubBackupExplorerRequest(
                                            mode = HubBackupExplorerMode.Snapshot,
                                            snapshotId = chosen.id,
                                            nonce = explorerNonce,
                                        )
                                        explorerOpen = true
                                    },
                                    kind = JButtonKind.Secondary,
                                    enabled = !loadingBackups,
                                    modifier = Modifier.testTag("inspect-backup-button"),
                                )
                                JButton(
                                    text = stringResource(R.string.settings_hub_ops_apply_backup),
                                    onClick = {
                                        applyError = null
                                        confirmApplyBackup = chosen
                                    },
                                    enabled = !applyingBackup && !loadingBackups,
                                    loading = applyingBackup,
                                    modifier = Modifier.testTag("apply-backup-button"),
                                )
                            }
                        }
                    }
                }
            }
        }

        // 3. Read-only Backup contents explorer toggle + body
        JGroupItem(GroupPosition.Single) {
            Column(modifier = Modifier.fillMaxWidth()) {
                JRow(
                    title = stringResource(R.string.settings_hub_ops_backup_contents),
                    subtitle = stringResource(R.string.settings_hub_ops_backup_contents_hint),
                    trailing = {
                        JButton(
                            text = stringResource(
                                if (explorerOpen) {
                                    R.string.settings_hub_ops_backup_contents_hide
                                } else {
                                    R.string.settings_hub_ops_backup_contents_browse
                                },
                            ),
                            onClick = { explorerOpen = !explorerOpen },
                            kind = JButtonKind.Secondary,
                            modifier = Modifier.testTag("toggle-backup-explorer"),
                        )
                    },
                )
                if (explorerOpen) {
                    HubBackupExplorerPanel(
                        hubOps = hubOps,
                        backups = backups,
                        request = explorerRequest,
                        backupDirectory = development.backupDirectory,
                        latestBackupId = status.backup?.id,
                        modifier = Modifier.padding(
                            start = Tokens.Space.l,
                            end = Tokens.Space.l,
                            bottom = Tokens.Space.l,
                        ),
                    )
                }
            }
        }
    }

    confirmApplyBackup?.let { target ->
        JDialog(
            onDismiss = { if (!applyingBackup) confirmApplyBackup = null },
            title = stringResource(R.string.settings_hub_ops_apply_backup),
            text = stringResource(R.string.settings_hub_ops_apply_backup_confirm),
            destructive = true,
            confirmLoading = applyingBackup,
            confirm = stringResource(R.string.settings_hub_ops_apply_backup) to {
                if (!applyingBackup) {
                    applyingBackup = true
                    applyError = null
                    scope.launch {
                        try {
                            val updated = hubOps.applyBackup(target.id)
                            confirmApplyBackup = null
                            onStatusUpdated(updated)
                        } catch (cancelled: CancellationException) {
                            throw cancelled
                        } catch (error: Exception) {
                            applyError = failureReasonText(error)
                            confirmApplyBackup = null
                        } finally {
                            applyingBackup = false
                        }
                    }
                }
            },
        )
    }
}

/**
 * Read-only hierarchical backup content explorer for Settings › Hub › Development backup.
 * Mirrors `web/src/views/settings/HubBackupExplorer.tsx`:
 * - Next update (`Scope` via `GET /api/v1/hub/update/backup-scope`)
 * - Saved snapshot (`Snapshot` via `GET /api/v1/hub/update/backups/{id}/entries`)
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HubBackupExplorerPanel(
    hubOps: HubOpsApi,
    backups: List<HubUpdateBackup>,
    request: HubBackupExplorerRequest? = null,
    backupDirectory: String? = null,
    latestBackupId: String? = null,
    modifier: Modifier = Modifier,
) {
    val resources = LocalResources.current
    val packageName = LocalContext.current.packageName

    var mode by remember { mutableStateOf(request?.mode ?: HubBackupExplorerMode.Scope) }
    var selectedSnapshotId by remember { mutableStateOf(request?.snapshotId ?: backups.firstOrNull()?.id.orEmpty()) }
    var path by remember { mutableStateOf("") }
    var filter by remember { mutableStateOf(HubBackupScopeFilter.All) }
    var reloadTick by remember { mutableIntStateOf(0) }
    var scopeData by remember { mutableStateOf<HubBackupScopeResponse?>(null) }
    var snapshotData by remember { mutableStateOf<HubBackupEntriesResponse?>(null) }
    var loading by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<UiText?>(null) }

    var appliedNonce by remember { mutableStateOf(request?.nonce) }
    var prevDirectory by remember { mutableStateOf(backupDirectory) }
    val seqRef = remember { intArrayOf(0) }

    // Honor explicit external open requests (e.g. "Inspect backup contents").
    LaunchedEffect(request) {
        if (request != null && request.nonce != appliedNonce) {
            appliedNonce = request.nonce
            mode = request.mode
            if (request.snapshotId != null) {
                selectedSnapshotId = request.snapshotId
            }
            path = ""
            filter = HubBackupScopeFilter.All
            error = null
        }
    }

    // Reset to root when backupDirectory changes so stale paths are never requested.
    LaunchedEffect(backupDirectory) {
        if (prevDirectory != backupDirectory) {
            prevDirectory = backupDirectory
            path = ""
            scopeData = null
            snapshotData = null
            error = null
        }
    }

    val effectiveSnapshotId = remember(backups, selectedSnapshotId) {
        when {
            backups.isEmpty() -> ""
            backups.any { it.id == selectedSnapshotId } -> selectedSnapshotId
            else -> backups.first().id
        }
    }

    LaunchedEffect(hubOps, mode, effectiveSnapshotId, path, reloadTick, backupDirectory, latestBackupId) {
        val seq = ++seqRef[0]
        if (mode == HubBackupExplorerMode.Snapshot && effectiveSnapshotId.isEmpty()) {
            snapshotData = null
            error = null
            loading = false
            return@LaunchedEffect
        }
        loading = true
        error = null
        val targetPath = path.takeIf { it.isNotEmpty() }
        try {
            if (mode == HubBackupExplorerMode.Scope) {
                val res = hubOps.backupScope(targetPath)
                if (seqRef[0] == seq) {
                    scopeData = res
                    error = null
                }
            } else {
                val res = hubOps.backupEntries(effectiveSnapshotId, targetPath)
                if (seqRef[0] == seq) {
                    snapshotData = res
                    error = null
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (err: Exception) {
            if (seqRef[0] == seq) {
                error = failureReasonText(err)
            }
        } finally {
            if (seqRef[0] == seq) {
                loading = false
            }
        }
    }

    val activePath = if (mode == HubBackupExplorerMode.Scope) scopeData?.path else snapshotData?.path
    val activeParent = if (mode == HubBackupExplorerMode.Scope) scopeData?.parent else snapshotData?.parent
    val activeBreadcrumbs = if (mode == HubBackupExplorerMode.Scope) scopeData?.breadcrumbs else snapshotData?.breadcrumbs
    val activeEntries = if (mode == HubBackupExplorerMode.Scope) scopeData?.entries else snapshotData?.entries
    val hasActiveTree = if (mode == HubBackupExplorerMode.Scope) scopeData != null else snapshotData != null

    val entries = activeEntries.orEmpty()
    val includedCount = remember(entries) { entries.count { it.included } }
    val excludedCount = entries.size - includedCount
    val visibleEntries = remember(entries, mode, filter) {
        if (mode != HubBackupExplorerMode.Scope || filter == HubBackupScopeFilter.All) {
            entries
        } else {
            entries.filter { if (filter == HubBackupScopeFilter.Included) it.included else !it.included }
        }
    }

    val snapshotMeta = if (mode == HubBackupExplorerMode.Snapshot) snapshotData?.backup else null
    val isLegacySnapshot = snapshotMeta != null && snapshotMeta.policyVersion == null
    val canGoUp = hasActiveTree && !activePath.isNullOrEmpty()
    val showEmptySnapshots = mode == HubBackupExplorerMode.Snapshot && backups.isEmpty()

    Column(
        modifier = modifier
            .fillMaxWidth()
            .testTag("hub-backup-explorer"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        // Mode switcher & refresh bar
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JSegmented(
                options = listOf(
                    JSegment(stringResource(R.string.settings_hub_ops_backup_mode_scope)),
                    JSegment(stringResource(R.string.settings_hub_ops_backup_mode_snapshot)),
                ),
                selected = if (mode == HubBackupExplorerMode.Scope) 0 else 1,
                onSelect = { index ->
                    val nextMode = if (index == 0) HubBackupExplorerMode.Scope else HubBackupExplorerMode.Snapshot
                    if (nextMode != mode) {
                        mode = nextMode
                        path = ""
                        filter = HubBackupScopeFilter.All
                        error = null
                    }
                },
                compact = true,
                modifier = Modifier.weight(1f),
            )
            if (mode == HubBackupExplorerMode.Scope && scopeData != null) {
                JChip(
                    text = stringResource(R.string.settings_hub_ops_backup_policy_version, scopeData!!.policyVersion),
                )
            }
            JIconButton(
                icon = PersonaIcons.retry,
                contentDescription = stringResource(R.string.settings_hub_ops_backup_refresh),
                onClick = { reloadTick++ },
                enabled = !loading && !showEmptySnapshots,
            )
        }

        // Snapshot selector & policy metadata in Snapshot mode
        if (mode == HubBackupExplorerMode.Snapshot && backups.isNotEmpty()) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    backups.forEach { backup ->
                        JChip(
                            text = snapshotOptionLabel(backup, resources),
                            selected = backup.id == effectiveSnapshotId,
                            onClick = {
                                selectedSnapshotId = backup.id
                                path = ""
                                error = null
                            },
                            modifier = Modifier.testTag("explorer-snapshot-${backup.id}"),
                        )
                    }
                }
                snapshotMeta?.let { meta ->
                    val unknown = stringResource(R.string.settings_hub_ops_unknown)
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        val pv = meta.policyVersion
                        if (pv != null) {
                            JChip(
                                text = stringResource(
                                    R.string.settings_hub_ops_backup_policy_version,
                                    pv,
                                ),
                            )
                        } else {
                            JChip(
                                text = stringResource(R.string.settings_hub_ops_backup_legacy_snapshot),
                                status = Status.Working,
                            )
                        }
                        Text(
                            text = stringResource(
                                R.string.settings_hub_ops_backup_snapshot_created_at,
                                formatBackupDate(meta.createdAt, unknown),
                            ),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                    }
                    if (isLegacySnapshot) {
                        Text(
                            text = stringResource(R.string.settings_hub_ops_backup_legacy_snapshot_hint),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                        )
                    }
                }
            }
        }

        // Scope filter chips
        if (mode == HubBackupExplorerMode.Scope) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JChip(
                    text = stringResource(R.string.settings_hub_ops_backup_filter_all, entries.size),
                    selected = filter == HubBackupScopeFilter.All,
                    onClick = { filter = HubBackupScopeFilter.All },
                    modifier = Modifier.testTag("backup-filter-all"),
                )
                JChip(
                    text = stringResource(R.string.settings_hub_ops_backup_filter_included, includedCount),
                    selected = filter == HubBackupScopeFilter.Included,
                    onClick = { filter = HubBackupScopeFilter.Included },
                    modifier = Modifier.testTag("backup-filter-included"),
                )
                JChip(
                    text = stringResource(R.string.settings_hub_ops_backup_filter_excluded, excludedCount),
                    selected = filter == HubBackupScopeFilter.Excluded,
                    onClick = { filter = HubBackupScopeFilter.Excluded },
                    modifier = Modifier.testTag("backup-filter-excluded"),
                )
            }
        }

        // Breadcrumbs & Up navigation
        if (!showEmptySnapshots) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JButton(
                    text = stringResource(R.string.settings_hub_ops_backup_up),
                    onClick = {
                        path = activeParent.orEmpty()
                        filter = HubBackupScopeFilter.All
                        error = null
                    },
                    kind = JButtonKind.Secondary,
                    enabled = canGoUp,
                    modifier = Modifier.testTag("backup-up-button"),
                )
                Row(
                    modifier = Modifier
                        .weight(1f)
                        .horizontalScroll(rememberScrollState()),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    JChip(
                        text = stringResource(R.string.settings_hub_ops_backup_root),
                        selected = path.isEmpty(),
                        onClick = {
                            path = ""
                            filter = HubBackupScopeFilter.All
                            error = null
                        },
                        modifier = Modifier.testTag("backup-crumb-root"),
                    )
                    activeBreadcrumbs.orEmpty().forEachIndexed { index, crumb ->
                        Text(
                            text = "›",
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                        )
                        JChip(
                            text = crumb.name,
                            selected = index == activeBreadcrumbs.orEmpty().lastIndex,
                            onClick = {
                                path = crumb.path
                                filter = HubBackupScopeFilter.All
                                error = null
                            },
                            modifier = Modifier.testTag("backup-crumb-${crumb.path}"),
                        )
                    }
                }
            }
        }

        // Error banner
        error?.let { err ->
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                JInlineStatus(
                    text = stringResource(R.string.settings_hub_ops_backup_load_error, err.text()),
                    tone = InlineTone.Failed,
                )
                JButton(
                    text = stringResource(R.string.settings_hub_ops_backup_retry),
                    onClick = { reloadTick++ },
                    kind = JButtonKind.Secondary,
                    enabled = !loading,
                )
            }
        }

        // Body
        when {
            showEmptySnapshots -> {
                Text(
                    text = stringResource(R.string.settings_hub_ops_backup_no_snapshots),
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink3,
                )
            }
            loading && !hasActiveTree -> {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.Center,
                ) {
                    JSpinner()
                }
            }
            !hasActiveTree -> Unit
            entries.isEmpty() -> {
                Text(
                    text = stringResource(R.string.settings_hub_ops_backup_empty_dir),
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink3,
                )
            }
            visibleEntries.isEmpty() -> {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    Text(
                        text = stringResource(R.string.settings_hub_ops_backup_filter_empty),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink3,
                    )
                    JButton(
                        text = stringResource(R.string.settings_hub_ops_backup_filter_show_all),
                        onClick = { filter = HubBackupScopeFilter.All },
                        kind = JButtonKind.Secondary,
                    )
                }
            }
            else -> {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    visibleEntries.forEach { entry ->
                        BackupEntryRow(
                            entry = entry,
                            mode = mode,
                            purpose = backupEntryPurpose(entry, resources, packageName),
                            metric = backupEntryMetric(entry, resources),
                            onOpen = if (entry.kind == "dir" || entry.hasChildren) {
                                {
                                    path = entry.path
                                    filter = HubBackupScopeFilter.All
                                    error = null
                                }
                            } else {
                                null
                            },
                        )
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun BackupEntryRow(
    entry: HubBackupBrowseEntry,
    mode: HubBackupExplorerMode,
    purpose: String,
    metric: String,
    onOpen: (() -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val iconTint = when {
        entry.kind == "dir" && entry.included -> palette.accent
        entry.included -> palette.ink2
        else -> palette.ink3
    }
    val monoName = entry.kind == "dir" || entry.kind == "file" || entry.kind == "symlink"
    val rowModifier = Modifier
        .fillMaxWidth()
        .testTag("backup-entry-${entry.path}")
        .then(if (onOpen != null) Modifier.clickable(onClick = onOpen) else Modifier)
        .padding(vertical = Tokens.Space.s)

    Row(
        modifier = rowModifier,
        verticalAlignment = Alignment.Top,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JIcon(
            icon = backupEntryIcon(entry.kind),
            contentDescription = null,
            tint = iconTint,
            decorative = true,
        )
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = entry.name,
                    style = if (monoName) PersonaTheme.type.codeSmall else PersonaTheme.type.bodyStrong,
                    color = palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (metric.isNotEmpty()) {
                    Text(
                        text = metric,
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                        maxLines = 1,
                    )
                }
                if (onOpen != null) {
                    Spacer(Modifier.width(Tokens.Space.xxs))
                    JIcon(
                        icon = PersonaIcons.disclosure,
                        contentDescription = null,
                        tint = palette.ink3,
                        decorative = true,
                    )
                }
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                if (mode == HubBackupExplorerMode.Scope) {
                    if (entry.included) {
                        JChip(
                            text = stringResource(R.string.settings_hub_ops_backup_status_included),
                            status = Status.Idle,
                        )
                        if (entry.hasNestedExclusions) {
                            JChip(
                                text = stringResource(R.string.settings_hub_ops_backup_status_nested_exclusions),
                            )
                        }
                    } else {
                        JChip(
                            text = stringResource(R.string.settings_hub_ops_backup_status_excluded),
                            muted = true,
                        )
                        if (entry.purposeKey == "undeclared") {
                            JChip(
                                text = stringResource(R.string.settings_hub_ops_backup_status_undeclared),
                                muted = true,
                            )
                        }
                    }
                } else {
                    JChip(
                        text = stringResource(R.string.settings_hub_ops_backup_status_saved),
                        status = Status.Idle,
                    )
                    if (entry.purposeKey == "undeclared") {
                        JChip(
                            text = stringResource(R.string.settings_hub_ops_backup_status_undeclared),
                            muted = true,
                        )
                    }
                }
            }
            val coupling = if (mode == HubBackupExplorerMode.Scope) {
                stringResource(
                    if (entry.hubVersionCoupled) {
                        R.string.settings_hub_ops_backup_version_coupled
                    } else {
                        R.string.settings_hub_ops_backup_version_independent
                    },
                )
            } else {
                null
            }
            val subtitle = listOfNotNull(purpose.takeIf { it.isNotBlank() }, coupling).joinToString(" · ")
            if (subtitle.isNotEmpty()) {
                Text(
                    text = subtitle,
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }
        }
    }
}
