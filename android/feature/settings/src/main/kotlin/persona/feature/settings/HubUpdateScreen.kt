package persona.feature.settings

import android.content.res.Resources
import androidx.compose.ui.res.stringResource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.navigation3.runtime.NavKey
import persona.core.contracts.Machine
import persona.core.contracts.api.HubChangelogFeature
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.HubUpdateRecord
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.HubOpsApi
import persona.core.contracts.api.HubUpdates
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.MachineDetailRoute
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

/**
 * Settings › Hub version (docs/operations/hub-update.md "In the app", iOS `HubSettingsPage`, the web's `HubSettings`): the hub's version and
 * channel, checking for and installing a release, what an update waits for (with "Update now"), a Docker hub's commands,
 * auto-update, the personad on each computer, and the history. Follows the hub's `hub_update` pushes.
 */
@Composable
internal fun HubUpdatePage(
    updates: HubUpdates?, machines: List<Machine>, onBack: () -> Unit,
    /** The hub's connection is up: read again each time it comes back (after a restart the pushes may have been missed). */
    online: Boolean = true,
    /** Opens a computer's page ("Redeploy" lives there); null where there is no navigation host. */
    onMachine: ((NavKey) -> Unit)? = null,
    /** Hub backup explorer and extension download mirrors; null in demo mode or tests without wiring. */
    hubOps: HubOpsApi? = null,
    /** Selected hub identity for per-hub What's New seen persistence; falls back to a default key in standalone tests. */
    hubIdentity: String? = null,
    /** Hub-level read preference API used by allowlisted What's New Try-it toggles; null when unavailable. */
    readSettings: HubPreferences? = null,
    /** Injectable seen store for tests; null uses app SharedPreferences. */
    seenStore: WhatsNewSeenStore? = null,
    /** Whether the connected hub advertises `hub_changelog` in its hello features. */
    changelogSupported: Boolean = HubChangelogFeature in LocalHubFeatures.current,
) {
    if (updates == null) {
        JListPage(title = stringResource(R.string.settings_hub_update_title), onBack = onBack) {
            item { JNotice(stringResource(R.string.settings_hub_update_demo), Modifier.padding(top = Tokens.Space.m)) }
            if (hubOps != null) extensionDownloadMirrorsSection(hubOps)
        }
        return
    }
    val model = remember(updates) { HubUpdateModel(updates) }
    val state by model.state.collectAsState()
    val context = LocalContext.current
    val resolvedSeenStore = seenStore ?: remember(context) { SharedPreferencesWhatsNewSeenStore(context) }
    HubUpdateContent(
        state = state,
        machines = machines,
        onBack = onBack,
        onMachine = onMachine,
        model = model,
        hubOps = hubOps,
        updates = updates,
        hubIdentity = hubIdentity,
        readSettings = readSettings,
        seenStore = resolvedSeenStore,
        changelogSupported = changelogSupported,
    )
    LaunchedEffect(model, online) { if (online) model.load() }
    LaunchedEffect(model, online, changelogSupported) {
        if (online && changelogSupported) model.loadChangelogPreference()
    }
    LaunchedEffect(model) {
        var followUp: Job? = null
        updates.pushes.collect { push ->
            followUp?.cancel()
            val effect = model.applyPush(push.status, redacted = push.redacted)
            if (effect.reloadHistory || effect.refreshAuthorized) {
                followUp = launch {
                    if (effect.reloadHistory) model.reloadHistory()
                    if (effect.refreshAuthorized) model.refreshAuthorized(effect.revision)
                }
            }
        }
    }
}

@Composable
internal fun HubUpdateContent(
    state: HubUpdateState, machines: List<Machine>, onBack: () -> Unit, onMachine: ((NavKey) -> Unit)?, model: HubUpdateModel?,
    hubOps: HubOpsApi? = null,
    updates: HubUpdates? = null,
    hubIdentity: String? = null,
    readSettings: HubPreferences? = null,
    seenStore: WhatsNewSeenStore? = null,
    changelogSupported: Boolean = false,
) {
    val scope = rememberCoroutineScope()
    val resources = LocalResources.current
    var confirmNow by remember { mutableStateOf(false) }
    var confirmCancel by remember { mutableStateOf(false) }
    var pickingSource by remember { mutableStateOf(false) }
    var whatsNewOpen by remember { mutableStateOf(false) }
    var whatsNewPreviousSeen by remember { mutableStateOf<WhatsNewSeen?>(null) }
    val showChangelog = changelogSupported && updates != null
    val effectiveHubId = hubIdentity?.takeIf { it.isNotBlank() } ?: "default"
    val openWhatsNew: () -> Unit = {
        whatsNewPreviousSeen = seenStore?.load(effectiveHubId)
        whatsNewOpen = true
    }
    val loadable = state.loadable(state.error?.text())
    // The failed check or update is the list's first row: a list scrolled below it keeps its own first row in view, so show it.
    val listState = rememberLazyListState()
    LaunchedEffect(state.actionError) { if (state.actionError != null) listState.animateScrollToItem(0) }
    LaunchedEffect(state.status?.working, state.status?.isHardBlocked) {
        if (state.status?.working == true || state.status?.isHardBlocked == true) pickingSource = false
    }
    LaunchedEffect(state.status?.canCancel, state.status?.cancelling) {
        if (state.status?.canCancel != true || state.status?.cancelling == true) confirmCancel = false
    }
    JListPage(title = stringResource(R.string.settings_hub_update_title), onBack = onBack, state = listState, refreshing = loadable.isRefreshing,
        onRefresh = model?.let { m -> { scope.launch { m.check() } } }) {
        if (state.unsupported) {
            if (showChangelog) {
                changelogOnlySection(
                    state = state,
                    onOpenWhatsNew = openWhatsNew,
                    onToggleAutoPopup = { on -> model?.let { m -> scope.launch { m.setChangelogAutoPopup(on) } } },
                    onRetryAutoPopup = { model?.let { m -> scope.launch { m.loadChangelogPreference() } } },
                )
            }
            item("unsupported") { JNotice(stringResource(R.string.settings_hub_update_unsupported), Modifier.padding(top = Tokens.Space.m)) }
        }
        else jLoadableContent(loadable, onRetry = model?.let { m -> { scope.launch { m.load() } } }) { s ->
            state.actionError?.let { item("action-error") { JInlineStatus(it.text(), Modifier.padding(top = Tokens.Space.m), tone = InlineTone.Failed) } }
            // Told once that it updates itself (the hub forgets the line once seen or once auto-update was chosen).
            if (s.autoNotice && s.hideUpdateNotice != true) item("auto-notice") {
                // Like the web's line: "Turn off" turns auto-update off, "Got it" only hides this (both tell the hub it was seen).
                JCard(Modifier.padding(top = Tokens.Space.m)) {
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        Row(verticalAlignment = Alignment.Top, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                            JIcon(
                                PersonaIcons.info,
                                null,
                                tint = PersonaTheme.palette.accent,
                                decorative = true,
                                modifier = Modifier.padding(top = Tokens.Space.xxs),
                            )
                            Text(
                                stringResource(R.string.settings_hub_update_auto_notice),
                                Modifier.weight(1f),
                                style = PersonaTheme.type.callout,
                                color = PersonaTheme.palette.ink,
                            )
                        }
                        FlowRow(
                            Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            JButton(
                                stringResource(R.string.settings_hub_update_turn_off),
                                { model?.let { m -> scope.launch { m.setAuto(false) } } },
                                kind = JButtonKind.Quiet,
                                size = JButtonSize.Small,
                                enabled = !state.sending,
                            )
                            JButton(
                                stringResource(R.string.settings_hub_update_got_it),
                                { model?.let { m -> scope.launch { m.noticeSeen() } } },
                                kind = JButtonKind.Quiet,
                                size = JButtonSize.Small,
                                enabled = !state.sending,
                            )
                        }
                    }
                }
            }
            version(
                s = s,
                state = state,
                resources = resources,
                showChangelog = showChangelog,
                onOpenWhatsNew = openWhatsNew,
                onToggleAutoPopup = { on -> model?.let { m -> scope.launch { m.setChangelogAutoPopup(on) } } },
                onRetryAutoPopup = { model?.let { m -> scope.launch { m.loadChangelogPreference() } } },
                onPickSource = { pickingSource = true },
                onCheck = { model?.let { m -> scope.launch { m.check() } } },
            )
            update(
                s = s,
                state = state,
                resources = resources,
                onUpdate = { model?.let { m -> scope.launch { m.update(now = false) } } },
                onNow = { confirmNow = true },
                onCancel = { confirmCancel = true },
            )
            if (s.canUpdate) item("auto") {
                Column {
                    JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.section)) {
                        JSwitchRow(
                            stringResource(R.string.settings_hub_update_auto),
                            s.auto,
                            { on -> model?.let { m -> scope.launch { m.setAuto(on) } } },
                            enabled = !state.sending && !state.savingSource,
                        )
                    }
                    Note(stringResource(R.string.settings_hub_update_auto_footer))
                }
            }
            s.hideUpdateNotice?.let { hidden ->
                item("hide-update-notice") {
                    Column {
                        JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.section)) {
                            JSwitchRow(
                                stringResource(R.string.settings_hub_update_hide_notice),
                                hidden,
                                { on -> model?.let { m -> scope.launch { m.setHideUpdateNotice(on) } } },
                                enabled = !state.sending && !state.savingSource,
                            )
                        }
                        Note(stringResource(R.string.settings_hub_update_hide_notice_footer))
                    }
                }
            }
            if (hubOps != null && s.source == "web-dev" && s.development != null) {
                hubDevelopmentBackupSection(
                    status = s,
                    hubOps = hubOps,
                    onStatusUpdated = { updated -> model?.apply(updated) },
                )
            }
            nodes(machines, onMachine)
            if (state.history.isNotEmpty()) history(state.history)
        }
        // Independent of the hub's updater: older hubs and failed update reads must not hide download mirrors.
        if (hubOps != null) {
            extensionDownloadMirrorsSection(hubOps)
        }
    }
    if (confirmNow) JDialog(
        onDismiss = { confirmNow = false }, title = stringResource(R.string.settings_hub_update_now_title), text = stringResource(R.string.settings_hub_update_now_warning),
        confirm = stringResource(R.string.settings_hub_update_now) to { confirmNow = false; model?.let { m -> scope.launch { m.update(now = true) } }; Unit },
    )
    if (confirmCancel && state.status?.canCancel == true && state.status?.cancelling != true) JDialog(
        onDismiss = { confirmCancel = false },
        title = stringResource(R.string.settings_hub_update_cancel_title),
        text = stringResource(R.string.settings_hub_update_cancel_confirm),
        confirm = stringResource(R.string.settings_hub_update_cancel) to {
            confirmCancel = false
            model?.let { m -> scope.launch { m.cancel() } }
            Unit
        },
        dismiss = stringResource(R.string.settings_hub_update_keep_updating) to { confirmCancel = false },
        destructive = true,
    )
    val currentStatus = state.status
    if (pickingSource && currentStatus != null && HubUpdateText.canSwitchSource(currentStatus)) {
        HubUpdateChannelSheet(
            status = currentStatus,
            onDismiss = { pickingSource = false },
            onSelect = { nextSource ->
                pickingSource = false
                model?.let { m -> scope.launch { m.setSource(nextSource) } }
            },
        )
    }
    if (whatsNewOpen && updates != null) {
        WhatsNewSheet(
            updates = updates,
            onDismiss = { loaded ->
                if (loaded != null) {
                    seenStore?.acknowledge(effectiveHubId, loaded, whatsNewPreviousSeen)
                }
                whatsNewOpen = false
            },
            hubVersion = state.status?.version,
            since = whatsNewPreviousSeen?.since,
            readSettings = readSettings,
            initialAutoPopupEnabled = state.changelogAutoPopupEnabled,
            onAutoPopupChanged = { enabled -> model?.syncChangelogAutoPopup(enabled) },
            onNavigate = onMachine,
        )
    }
    state.compatConfirm?.let { pending ->
        HubUpdateCompatConfirmDialog(
            confirm = pending,
            sending = state.sending,
            onUpdateAppsFirst = { model?.dismissCompatConfirm() },
            onUpgradeAnyway = { model?.let { m -> scope.launch { m.confirmCompatUpdate() } } },
        )
    }
}

private fun LazyListScope.changelogOnlySection(
    state: HubUpdateState,
    onOpenWhatsNew: () -> Unit,
    onToggleAutoPopup: (Boolean) -> Unit,
    onRetryAutoPopup: () -> Unit,
) {
    val rows = buildChangelogRows(state, onOpenWhatsNew, onToggleAutoPopup, onRetryAutoPopup)
    item("changelog-only-header") { JSectionHeader(stringResource(R.string.settings_hub_update_version)) }
    itemsIndexed(rows, key = { index, _ -> "changelog-only-$index" }) { index, row ->
        JGroupItem(GroupPosition.of(index, rows.size)) { row() }
    }
}

private fun buildChangelogRows(
    state: HubUpdateState,
    onOpenWhatsNew: () -> Unit,
    onToggleAutoPopup: (Boolean) -> Unit,
    onRetryAutoPopup: () -> Unit,
): List<@Composable () -> Unit> = buildList {
    add {
        JRow(
            title = stringResource(R.string.settings_whats_new_open),
            modifier = Modifier.testTag("hub-changelog-open-row"),
            onClick = onOpenWhatsNew,
            chevron = true,
        )
    }
    if (state.changelogPreferenceStatus != HubChangelogPreferenceStatus.Unavailable) {
        add {
            val label = stringResource(R.string.settings_whats_new_auto_popup)
            val enabled = state.changelogAutoPopupEnabled
            when {
                enabled != null -> JSwitchRow(
                    title = label,
                    checked = enabled,
                    onCheckedChange = onToggleAutoPopup,
                    modifier = Modifier.testTag("hub-changelog-auto-popup-row"),
                    enabled = !state.savingChangelogAutoPopup,
                    titleLines = 2,
                )
                state.changelogPreferenceStatus == HubChangelogPreferenceStatus.Loading -> JRow(
                    title = label,
                    modifier = Modifier.testTag("hub-changelog-auto-popup-row"),
                    titleLines = 2,
                    trailing = { JSpinner() },
                )
                else -> JRow(
                    title = label,
                    modifier = Modifier.testTag("hub-changelog-auto-popup-row"),
                    titleLines = 2,
                    trailing = {
                        JButton(
                            text = stringResource(R.string.settings_whats_new_retry),
                            onClick = onRetryAutoPopup,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            modifier = Modifier.testTag("hub-changelog-auto-popup-retry"),
                        )
                    },
                )
            }
        }
    }
}

private fun LazyListScope.version(
    s: HubUpdateStatus,
    state: HubUpdateState,
    resources: Resources,
    showChangelog: Boolean,
    onOpenWhatsNew: () -> Unit,
    onToggleAutoPopup: (Boolean) -> Unit,
    onRetryAutoPopup: () -> Unit,
    onPickSource: () -> Unit,
    onCheck: () -> Unit,
) {
    val canSwitch = HubUpdateText.canSwitchSource(s)
    val runningChannel = s.runningChannel
    val source = s.effectiveSource
    val showRunningChannel = !canSwitch || runningChannel != source
    val canCheck = HubUpdateText.canCheck(s)
    val switchEnabled = !s.working && !state.sending && !state.savingSource && !s.isHardBlocked
    val rows = buildList<@Composable () -> Unit> {
        add { JRow(stringResource(R.string.settings_hub_update_version), value = s.version.ifBlank { stringResource(R.string.settings_hub_update_unknown) }) }
        if (showChangelog) {
            addAll(buildChangelogRows(state, onOpenWhatsNew, onToggleAutoPopup, onRetryAutoPopup))
        }
        if (showRunningChannel) {
            add {
                JRow(
                    stringResource(R.string.settings_hub_update_channel),
                    modifier = Modifier.testTag("hub-update-running-channel-row"),
                    value = HubUpdateText.channel(runningChannel, resources),
                )
            }
        }
        if (canSwitch) {
            val rowTitleRes = if (showRunningChannel) R.string.settings_hub_update_source else R.string.settings_hub_update_channel
            add {
                JRow(
                    title = stringResource(rowTitleRes),
                    modifier = Modifier.testTag("hub-update-channel-row"),
                    value = HubUpdateText.channel(source, resources),
                    onClick = onPickSource,
                    enabled = switchEnabled,
                    chevron = !state.savingSource,
                    trailing = if (state.savingSource) ({ JSpinner() }) else null,
                )
            }
        }
        HubUpdateText.lastCheck(s, resources)?.let { at -> add { JRow(stringResource(R.string.settings_hub_update_last_check), value = at) } }
        add {
            JRow(
                onClick = onCheck,
                enabled = canCheck && !state.checking && !state.savingSource && !s.working,
                chevron = false,
                trailing = if (state.checking) ({ JSpinner() }) else null,
            ) {
                Text(
                    stringResource(if (state.checking) R.string.settings_hub_update_checking_more else R.string.settings_hub_update_check),
                    style = PersonaTheme.type.body,
                    color = PersonaTheme.palette.accent,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
    item("version-header") { JSectionHeader(stringResource(R.string.settings_hub_update_version)) }
    itemsIndexed(rows, key = { index, _ -> "version-$index" }) { index, row -> JGroupItem(GroupPosition.of(index, rows.size)) { row() } }
    if (canSwitch && s.development?.configured == false) {
        item("version-dev-setup") {
            Note(s.development?.why?.takeIf { it.isNotBlank() } ?: stringResource(R.string.settings_hub_update_dev_setup))
        }
    }
    if (canSwitch && source == "beta") {
        item("version-beta-scope") { Note(stringResource(R.string.settings_hub_update_beta_scope)) }
    }
    if (canSwitch && source == "web-dev") {
        item("version-dev-scope") { Note(stringResource(R.string.settings_hub_update_dev_scope)) }
    }
    if (!canCheck && !s.isHardBlocked) {
        item("version-check-unavailable") { Note(stringResource(R.string.settings_hub_update_check_unavailable)) }
    }
}

private data class HubUpdateChannelOption(
    val id: String,
    val title: String,
    val description: String,
    val enabled: Boolean,
    val selected: Boolean,
)

@Composable
private fun HubUpdateChannelSheet(
    status: HubUpdateStatus,
    onDismiss: () -> Unit,
    onSelect: (String) -> Unit,
) {
    val currentSource = status.effectiveSource
    val devConfigured = status.development?.configured == true
    val devSubtitle = if (devConfigured) {
        stringResource(R.string.settings_hub_update_channel_web_dev_desc)
    } else {
        status.development?.why?.takeIf { it.isNotBlank() } ?: stringResource(R.string.settings_hub_update_dev_setup)
    }
    val options = listOf(
        HubUpdateChannelOption(
            id = "release",
            title = stringResource(R.string.settings_hub_update_channel_release),
            description = stringResource(R.string.settings_hub_update_channel_release_desc),
            enabled = true,
            selected = currentSource == "release",
        ),
        HubUpdateChannelOption(
            id = "beta",
            title = stringResource(R.string.settings_hub_update_channel_beta),
            description = stringResource(R.string.settings_hub_update_channel_beta_desc),
            enabled = true,
            selected = currentSource == "beta",
        ),
        HubUpdateChannelOption(
            id = "web-dev",
            title = stringResource(R.string.settings_hub_update_channel_web_dev),
            description = devSubtitle,
            enabled = devConfigured,
            selected = currentSource == "web-dev",
        ),
    )
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.settings_hub_update_channel_picker_title),
        scrollable = true,
    ) {
        Column(Modifier.fillMaxWidth().testTag("hub-update-channel-sheet")) {
            options.forEachIndexed { index, option ->
                JGroupItem(GroupPosition.of(index, options.size)) {
                    JRow(
                        title = option.title,
                        subtitle = option.description,
                        modifier = Modifier.testTag("hub-update-source-${option.id}"),
                        onClick = { onSelect(option.id) },
                        enabled = option.enabled,
                        selected = option.selected,
                        chevron = false,
                        titleLines = 2,
                        subtitleLines = 3,
                        trailing = if (option.selected) ({
                            JIcon(PersonaIcons.done, null, tint = PersonaTheme.palette.accent, decorative = true)
                        }) else null,
                    )
                }
            }
        }
    }
}

private fun LazyListScope.update(
    s: HubUpdateStatus,
    state: HubUpdateState,
    resources: Resources,
    onUpdate: () -> Unit,
    onNow: () -> Unit,
    onCancel: () -> Unit,
) {
    item("update-header") { JSectionHeader(stringResource(R.string.settings_hub_update_header)) }
    item("update") {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            val view = HubUpdateText.view(s, resources)
            when (view) {
                HubUpdateView.Docker -> DockerRows(s)
                is HubUpdateView.HardBlocked -> {
                    s.latest?.takeIf { it.newer }?.let { latest ->
                        JGroupItem(GroupPosition.Single) {
                            JRow {
                                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                                        Text(stringResource(R.string.settings_hub_update_newer, latest.version), Modifier.weight(1f, fill = false), style = PersonaTheme.type.bodyStrong,
                                            color = PersonaTheme.palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        HubUpdateText.released(s, resources)?.let { Text(it, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3, maxLines = 1) }
                                    }
                                    latest.notes?.takeIf { it.isNotBlank() }?.let { Callout(it) }
                                }
                            }
                        }
                    }
                    JInlineStatus(view.reason, tone = InlineTone.Failed)
                }
                is HubUpdateView.Cannot -> JGroupItem(GroupPosition.Single) { JRow { Callout(view.why) } }
                is HubUpdateView.Newer -> {
                    val latest = s.latest!!
                    JGroupItem(GroupPosition.Single) {
                        JRow {
                            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                                    Text(stringResource(R.string.settings_hub_update_newer, latest.version), Modifier.weight(1f, fill = false), style = PersonaTheme.type.bodyStrong,
                                        color = PersonaTheme.palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    HubUpdateText.released(s, resources)?.let { Text(it, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3, maxLines = 1) }
                                }
                                latest.notes?.takeIf { it.isNotBlank() }?.let { Callout(it) }
                            }
                        }
                    }
                    HubUpdateText.latestWarning(s, resources)?.let { JInlineStatus(it, tone = InlineTone.Caution) }
                    if (!view.working && s.isClientCompatWarning) {
                        HubUpdateAffectedClients(s.upgrade)
                    }
                    if (view.working) Progress(s, state, onNow, onCancel)
                    else JButton(
                        stringResource(R.string.settings_hub_update_update_hub),
                        onUpdate,
                        Modifier.fillMaxWidth(),
                        loading = state.sending,
                        loadingText = stringResource(R.string.settings_hub_update_starting),
                        enabled = !state.sending && !state.savingSource,
                    )
                }
                HubUpdateView.Working -> Progress(s, state, onNow, onCancel)
                HubUpdateView.Current -> JGroupItem(GroupPosition.Single) {
                    JRow {
                        JIcon(PersonaIcons.success, null, tint = PersonaTheme.palette.positive, decorative = true)
                        Spacer(Modifier.width(Tokens.Space.m))
                        Text(stringResource(R.string.settings_hub_update_state_current), style = PersonaTheme.type.body, color = PersonaTheme.palette.tone(Tone.Positive).text, maxLines = 1)
                    }
                }
            }
            if (view !is HubUpdateView.HardBlocked) {
                s.error?.takeIf { it.isNotBlank() && !s.working }?.let {
                    JInlineStatus(it, tone = if (s.state == "rolled_back") InlineTone.Caution else InlineTone.Failed)
                }
            }
        }
    }
    if (s.canUpdate) item("update-footer") { Note(stringResource(R.string.settings_hub_update_footer)) }
}

/** The update under way, and while it waits for idle what it waits for, with "Update now" and "Cancel update". */
@Composable
private fun Progress(s: HubUpdateStatus, state: HubUpdateState, onNow: () -> Unit, onCancel: () -> Unit) {
    val waiting = s.state == "waiting_idle" && s.busy.isNotEmpty()
    val rows = buildList<@Composable () -> Unit> {
        add {
            JRow {
                JSpinner()
                Spacer(Modifier.width(Tokens.Space.m))
                Text(
                    HubUpdateText.progressState(s, LocalResources.current),
                    Modifier.weight(1f, fill = false),
                    style = PersonaTheme.type.body,
                    color = PersonaTheme.palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                s.progress?.takeIf { s.state == "downloading" && !s.cancelling && it.isNotBlank() }?.let {
                    Spacer(Modifier.width(Tokens.Space.s))
                    Text(it, style = PersonaTheme.type.codeSmall, color = PersonaTheme.palette.ink3, maxLines = 1)
                }
            }
        }
        if (waiting) s.busy.forEach { b ->
            add {
                JRow(
                    b.title.ifBlank { stringResource(R.string.settings_hub_update_busy) },
                    subtitle = b.machine.ifBlank { null },
                    leadingIcon = PersonaIcons.voiceWorking,
                )
            }
        }
    }
    Column {
        rows.forEachIndexed { index, row -> JGroupItem(GroupPosition.of(index, rows.size)) { row() } }
    }
    if (waiting) {
        JButton(
            stringResource(R.string.settings_hub_update_now_more),
            onNow,
            Modifier.fillMaxWidth(),
            kind = JButtonKind.Secondary,
            enabled = !s.cancelling && !state.cancelling && !state.sending && !s.isHardBlocked,
        )
    }
    if (s.canCancel) {
        JButton(
            stringResource(R.string.settings_hub_update_cancel),
            onCancel,
            Modifier.fillMaxWidth().testTag("hub-update-cancel-button"),
            kind = JButtonKind.Destructive,
            loading = state.cancelling,
            loadingText = stringResource(R.string.settings_hub_update_cancelling),
            enabled = !s.cancelling && !state.cancelling,
        )
    }
}

/** A Docker hub updates by a new image: what to run where, each command with a copy button. */
@Composable
private fun DockerRows(s: HubUpdateStatus) {
    val (headline, steps) = HubUpdateText.dockerSteps(s, LocalResources.current)
    val copy = rememberCopy()
    headline?.let { Text(it, Modifier.padding(horizontal = rowPadding), style = PersonaTheme.type.bodyStrong, color = PersonaTheme.palette.ink, maxLines = 1) }
    steps.forEach { step ->
        Text(step.text, Modifier.padding(horizontal = rowPadding), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
        JGroupItem(GroupPosition.Single) {
            JRow(trailing = {
                JIconButton(PersonaIcons.copy, stringResource(R.string.settings_hub_update_copy), { copy(step.copy, null) })
            }) {
                Text(step.copy, style = PersonaTheme.type.codeSmall, color = PersonaTheme.palette.ink, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

private fun LazyListScope.nodes(machines: List<Machine>, onMachine: ((NavKey) -> Unit)?) {
    if (machines.isEmpty()) return
    item("nodes-header") { JSectionHeader(stringResource(R.string.settings_hub_update_nodes_header)) }
    itemsIndexed(machines, key = { _, m -> "node-${m.id}" }) { index, m ->
        JGroupItem(GroupPosition.of(index, machines.size)) {
            JRow(m.displayName, value = m.nodeVersion?.takeIf { it.isNotBlank() } ?: stringResource(if (m.online) R.string.settings_hub_update_unknown else R.string.settings_hub_update_offline),
                onClick = onMachine?.let { go -> { go(MachineDetailRoute(m.id)) } },
                trailing = if (m.nodeMismatch == true) ({ JChip(stringResource(R.string.settings_hub_update_node_mismatch), status = Status.Working) }) else null,
                chevron = onMachine != null)
        }
    }
    item("nodes-footer") { Note(stringResource(R.string.settings_hub_update_nodes_footer)) }
}

private fun LazyListScope.history(records: List<HubUpdateRecord>) {
    val shown = records.take(10)
    item("history-header") { JSectionHeader(stringResource(R.string.settings_hub_update_history_header)) }
    itemsIndexed(shown, key = { index, r -> "record-$index-${r.toBuild}" }) { index, r ->
        JGroupItem(GroupPosition.of(index, shown.size)) { RecordRow(r) }
    }
}

@Composable
private fun RecordRow(r: HubUpdateRecord) {
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val tone: Color = when (r.result) {
        "updated" -> palette.tone(Tone.Positive).text
        "rolled_back", "held" -> palette.cautionText
        "cancelled" -> palette.ink2
        else -> palette.danger.text
    }
    JRow {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                Text(HubUpdateText.record(r.result, resources), style = PersonaTheme.type.bodyStrong, color = tone, maxLines = 1)
                if (r.auto) JChip(stringResource(R.string.settings_hub_update_auto_chip))
                Spacer(Modifier.weight(1f))
                HubUpdateText.recordTime(r, resources)?.let { Text(it, style = PersonaTheme.type.caption, color = palette.ink3, maxLines = 1) }
            }
            Text("${r.fromVersion} → ${r.toVersion}", style = PersonaTheme.type.codeSmall, color = palette.ink2, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            r.reason?.takeIf { it.isNotBlank() }?.let { Text(it, style = PersonaTheme.type.caption, color = palette.ink3) }
        }
    }
}

@Composable
private fun Callout(text: String) = Text(text, style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)

@Composable
private fun Note(text: String) = SettingsCaption(text, Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s))
