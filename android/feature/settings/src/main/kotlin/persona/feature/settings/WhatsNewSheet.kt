package persona.feature.settings

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextDecoration
import androidx.navigation3.runtime.NavKey
import kotlinx.coroutines.launch
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubChangelog
import persona.core.contracts.api.HubChangelogAutoPopupSetting
import persona.core.contracts.api.HubChangelogChange
import persona.core.contracts.api.HubChangelogFeature
import persona.core.contracts.api.HubChangelogHighlight
import persona.core.contracts.api.HubChangelogManualReadSetting
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.HubUpdates
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDivider
import persona.core.designsystem.JHue
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JLoading
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons

/**
 * Modal sheet displaying the Hub's What's New release highlights and categorized changes (`GET /api/v1/hub/changelog`),
 * aligned with Web `WhatsNewDialog.tsx`.
 */
@Composable
internal fun WhatsNewSheet(
    updates: HubUpdates,
    onDismiss: (HubChangelog?) -> Unit,
    hubVersion: String? = null,
    initial: HubChangelog? = null,
    since: String? = null,
    lang: String = WhatsNewLinks.languageTag(),
    readSettings: HubPreferences? = null,
    initialAutoPopupEnabled: Boolean? = null,
    onAutoPopupChanged: (Boolean) -> Unit = {},
    onNavigate: ((NavKey) -> Unit)? = null,
    pollDelaysMs: List<Long> = HubWhatsNewModel.DefaultPollDelaysMs,
) {
    val model = remember(updates, initial, since, lang) {
        HubWhatsNewModel(
            api = updates,
            readSettings = readSettings,
            initial = initial,
            since = since,
            lang = lang,
            initialAutoPopupEnabled = initialAutoPopupEnabled,
            pollDelaysMs = pollDelaysMs,
            onAutoPopupChanged = onAutoPopupChanged,
        )
    }
    LaunchedEffect(model) { model.load() }
    val state by model.state.collectAsState()
    val scope = rememberCoroutineScope()
    val uriHandler = LocalUriHandler.current
    val feedback = LocalAppFeedback.current
    val autoDisabledNotice = stringResource(R.string.settings_whats_new_auto_disabled)
    val close = { onDismiss(state.data) }

    JSheet(
        onDismiss = close,
        title = stringResource(R.string.settings_whats_new_title),
        scrollable = true,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .testTag("whats-new-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            WhatsNewLinks.versionBadge(hubVersion, state.data?.headSha)?.let { badge ->
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JTag(
                        text = badge,
                        tone = Tone.Neutral,
                        modifier = Modifier.testTag("whats-new-version-tag"),
                    )
                }
            }

            if (state.saveFailedNotice) {
                JInlineStatus(
                    text = stringResource(R.string.settings_whats_new_save_failed),
                    tone = InlineTone.Failed,
                    modifier = Modifier.testTag("whats-new-save-error"),
                )
            }
            if (state.autoPopupDisabledNotice) {
                JInlineStatus(
                    text = autoDisabledNotice,
                    tone = InlineTone.Done,
                    modifier = Modifier.testTag("whats-new-auto-disabled-notice"),
                )
            }

            when {
                state.loading -> {
                    JLoading(modifier = Modifier.testTag("whats-new-loading"))
                }
                state.failed -> {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .testTag("whats-new-error"),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JInlineStatus(
                            text = stringResource(R.string.settings_whats_new_load_failed),
                            tone = InlineTone.Failed,
                        )
                        JButton(
                            text = stringResource(R.string.settings_whats_new_retry),
                            onClick = { scope.launch { model.load() } },
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Medium,
                            modifier = Modifier.testTag("whats-new-retry"),
                        )
                    }
                }
                state.isEmpty -> {
                    Text(
                        text = stringResource(R.string.settings_whats_new_empty),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink2,
                        modifier = Modifier.testTag("whats-new-empty"),
                    )
                }
                else -> {
                    if (state.polling) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .testTag("whats-new-pending"),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            JSpinner()
                            Text(
                                text = stringResource(R.string.settings_whats_new_summary_pending),
                                style = PersonaTheme.type.callout,
                                color = PersonaTheme.palette.ink2,
                            )
                        }
                    }

                    if (state.highlights.isNotEmpty()) {
                        WhatsNewHighlightsSection(
                            highlights = state.highlights,
                            state = state,
                            hasReadSettings = readSettings != null,
                            onOpenPr = { url -> val _ = runCatching { uriHandler.openUri(url) } },
                            onToggleSetting = { key, enable -> scope.launch { model.toggleSetting(key, enable) } },
                            onOpenSettings = onNavigate?.let { navigate ->
                                { route ->
                                    close()
                                    navigate(route)
                                }
                            },
                        )
                    }

                    if (state.changes.isNotEmpty()) {
                        WhatsNewChangesSection(
                            changes = state.changes,
                            previewMode = state.highlights.isEmpty(),
                            onOpenPr = { url -> val _ = runCatching { uriHandler.openUri(url) } },
                        )
                    }

                    if (state.data?.truncated == true) {
                        Text(
                            text = stringResource(R.string.settings_whats_new_recent_only),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                            modifier = Modifier.testTag("whats-new-recent-only"),
                        )
                    }
                }
            }

            JDivider()

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (state.showOptOut) {
                    JButton(
                        text = stringResource(R.string.settings_whats_new_disable_auto),
                        onClick = {
                            scope.launch {
                                if (model.disableAutoPopup()) {
                                    feedback?.notice(autoDisabledNotice)
                                }
                            }
                        },
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Medium,
                        loading = state.savingAutoPopup,
                        enabled = !state.savingAutoPopup,
                        modifier = Modifier.testTag("whats-new-disable-auto"),
                    )
                }
                JButton(
                    text = stringResource(R.string.settings_hub_update_got_it),
                    onClick = close,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    modifier = Modifier.testTag("whats-new-got-it"),
                )
            }
        }
    }
}

@Composable
private fun WhatsNewHighlightsSection(
    highlights: List<HubChangelogHighlight>,
    state: HubWhatsNewState,
    hasReadSettings: Boolean,
    onOpenPr: (String) -> Unit,
    onToggleSetting: (String, Boolean) -> Unit,
    onOpenSettings: ((NavKey) -> Unit)?,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("whats-new-highlights"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        highlights.forEachIndexed { index, item ->
            JCard(padding = Tokens.Space.l) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.Top,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        Text(
                            text = item.title,
                            style = PersonaTheme.type.bodyStrong,
                            color = PersonaTheme.palette.ink,
                            modifier = Modifier.weight(1f),
                        )
                        PrLinkText(
                            prNumber = item.prNumber,
                            prUrl = item.prUrl,
                            onOpenPr = onOpenPr,
                        )
                    }
                    if (item.description.isNotBlank()) {
                        Text(
                            text = item.description,
                            style = PersonaTheme.type.callout,
                            color = PersonaTheme.palette.ink2,
                        )
                    }
                    HighlightTryItControl(
                        index = index,
                        item = item,
                        state = state,
                        hasReadSettings = hasReadSettings,
                        onToggleSetting = onToggleSetting,
                        onOpenSettings = onOpenSettings,
                    )
                }
            }
        }
    }
}

@Composable
private fun HighlightTryItControl(
    index: Int,
    item: HubChangelogHighlight,
    state: HubWhatsNewState,
    hasReadSettings: Boolean,
    onToggleSetting: (String, Boolean) -> Unit,
    onOpenSettings: ((NavKey) -> Unit)?,
) {
    val action = item.tryIt ?: return
    val toggleKey = WhatsNewLinks.safeToggleKey(action)
    val route = WhatsNewLinks.resolveSettingsRoute(action)
    if (toggleKey != null) {
        if (toggleKey == HubChangelogManualReadSetting && !hasReadSettings) return
        val enabled = when (toggleKey) {
            HubChangelogAutoPopupSetting -> state.autoPopupEnabled ?: (action.enabled == true)
            else -> state.undoableToggles[toggleKey] ?: (action.enabled == true)
        }
        val busy = state.workingToggleKey == toggleKey
        val undo = if (busy) !state.workingToggleEnabling else enabled && state.undoableToggles[toggleKey] == true
        Spacer(Modifier.height(Tokens.Space.xs))
        if (enabled && !undo && !busy) {
            Text(
                text = stringResource(R.string.settings_whats_new_enabled),
                style = PersonaTheme.type.labelSmall,
                color = PersonaTheme.palette.ink2,
                modifier = Modifier.testTag("whats-new-try-it-$index"),
            )
        } else {
            val disabled = state.workingToggleKey != null ||
                (toggleKey == HubChangelogAutoPopupSetting && state.savingAutoPopup)
            JButton(
                text = stringResource(if (undo) R.string.settings_whats_new_undo else R.string.settings_whats_new_try_it),
                onClick = { onToggleSetting(toggleKey, !undo) },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                loading = busy,
                enabled = !disabled,
                modifier = Modifier.testTag("whats-new-try-it-$index"),
            )
        }
    } else if (route != null && onOpenSettings != null) {
        Spacer(Modifier.height(Tokens.Space.xs))
        JButton(
            text = stringResource(R.string.settings_whats_new_open_settings),
            onClick = { onOpenSettings(route) },
            kind = JButtonKind.Secondary,
            size = JButtonSize.Small,
            modifier = Modifier.testTag("whats-new-try-it-$index"),
        )
    }
}

@Composable
private fun WhatsNewChangesSection(
    changes: List<HubChangelogChange>,
    previewMode: Boolean,
    onOpenPr: (String) -> Unit,
) {
    var expanded by remember(changes, previewMode) { mutableStateOf(false) }
    val groups = remember(changes) { WhatsNewLinks.groupChanges(changes) }
    val disclosureButton: @Composable () -> Unit = {
        JButton(
            text = if (expanded) {
                stringResource(R.string.settings_whats_new_hide_all)
            } else {
                stringResource(R.string.settings_whats_new_show_all, changes.size)
            },
            onClick = { expanded = !expanded },
            kind = JButtonKind.Quiet,
            size = JButtonSize.Small,
            icon = if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
            modifier = Modifier.testTag("whats-new-toggle-all"),
        )
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("whats-new-changes"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (previewMode) {
            GroupedChangeList(
                groups = groups,
                preview = !expanded,
                onOpenPr = onOpenPr,
            )
            disclosureButton()
        } else {
            disclosureButton()
            if (expanded) {
                GroupedChangeList(
                    groups = groups,
                    preview = false,
                    onOpenPr = onOpenPr,
                )
            }
        }
    }
}

@Composable
private fun GroupedChangeList(
    groups: List<HubChangelogGroup>,
    preview: Boolean,
    onOpenPr: (String) -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        groups.forEachIndexed { groupIndex, group ->
            if (groupIndex > 0) JDivider()
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("whats-new-group-${group.category.wire}"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                CategoryTag(group.category)
                val visible = if (preview) group.entries.take(PREVIEW_ITEMS_PER_GROUP) else group.entries
                visible.forEach { entry ->
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(vertical = Tokens.Space.xxs),
                        verticalAlignment = Alignment.Top,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        Text(
                            text = entry.title,
                            style = PersonaTheme.type.callout,
                            color = PersonaTheme.palette.ink2,
                            modifier = Modifier.weight(1f),
                        )
                        if (!preview) {
                            PrLinkText(
                                prNumber = entry.prNumber,
                                prUrl = entry.prUrl,
                                onOpenPr = onOpenPr,
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun CategoryTag(category: HubChangelogCategory) {
    val label = stringResource(
        when (category) {
            HubChangelogCategory.Feature -> R.string.settings_whats_new_features
            HubChangelogCategory.Fix -> R.string.settings_whats_new_fixes
            HubChangelogCategory.Performance -> R.string.settings_whats_new_performance
            HubChangelogCategory.Improvement -> R.string.settings_whats_new_improvements
            HubChangelogCategory.Other -> R.string.settings_whats_new_other_changes
        },
    )
    when (category) {
        HubChangelogCategory.Feature -> JTag(label, JHue.Blue)
        HubChangelogCategory.Fix -> JTag(label, Tone.Positive)
        HubChangelogCategory.Performance -> JTag(label, Tone.Caution)
        HubChangelogCategory.Improvement -> JTag(label, JHue.Indigo)
        HubChangelogCategory.Other -> JTag(label, Tone.Neutral)
    }
}

@Composable
private fun PrLinkText(
    prNumber: Int?,
    prUrl: String?,
    onOpenPr: (String) -> Unit,
) {
    val safeUrl = WhatsNewLinks.safePrUrl(prUrl, prNumber) ?: return
    val number = prNumber ?: return
    val description = stringResource(R.string.settings_whats_new_pull_request, number)
    Text(
        text = "#$number",
        style = PersonaTheme.type.labelSmall.copy(textDecoration = TextDecoration.Underline),
        color = PersonaTheme.palette.accent,
        maxLines = 1,
        modifier = Modifier
            .semantics { contentDescription = description }
            .clickable(role = Role.Button) { onOpenPr(safeUrl) }
            .testTag("whats-new-pr-$number"),
    )
}

/**
 * Shell-level host for automatic post-upgrade What's New presentation, aligned with Web `open-whats-new.ts`
 * and `WhatsNewOverlay.tsx`. Quietly baselines the current Hub head on a fresh device, never fires in demo or
 * automation mode, and opens at most once per Hub upgrade when `auto_popup_enabled` is true.
 */
@Composable
fun HubWhatsNewAutoPopupHost(
    hubUpdates: HubUpdates?,
    hubIdentity: String?,
    connectionState: ConnectionState,
    enabled: Boolean,
    readSettings: HubPreferences? = null,
    onNavigate: ((NavKey) -> Unit)? = null,
) {
    val features = LocalHubFeatures.current
    val supported = enabled &&
        hubUpdates != null &&
        !hubIdentity.isNullOrBlank() &&
        connectionState == ConnectionState.Online &&
        HubChangelogFeature in features
    val context = LocalContext.current
    val seenStore = remember(context) { SharedPreferencesWhatsNewSeenStore(context) }
    var pending by remember(hubIdentity) { mutableStateOf<WhatsNewAutoCheckResult.Show?>(null) }
    val lang = WhatsNewLinks.languageTag()

    LaunchedEffect(supported, hubUpdates, hubIdentity, lang) {
        if (!supported || hubUpdates == null || hubIdentity.isNullOrBlank()) return@LaunchedEffect
        val result = checkForAutoWhatsNew(hubUpdates, seenStore, hubIdentity, lang)
        if (result is WhatsNewAutoCheckResult.Show) {
            pending = result
        }
    }

    val active = pending
    if (active != null && hubUpdates != null && !hubIdentity.isNullOrBlank()) {
        WhatsNewSheet(
            updates = hubUpdates,
            onDismiss = { finalData ->
                seenStore.acknowledge(hubIdentity, finalData ?: active.changelog, active.previous)
                pending = null
            },
            initial = active.changelog,
            since = active.previous.head,
            lang = lang,
            readSettings = readSettings,
            onNavigate = onNavigate,
        )
    }
}

private const val PREVIEW_ITEMS_PER_GROUP = 2
