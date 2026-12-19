package persona.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.launch
import persona.core.contracts.api.SharingSite
import persona.core.contracts.api.SharingSiteApi
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons

/**
 * Settings › Hub › Sharing links (#26752, #26768): shows the active sharing address (hub default or optional
 * separate address), offers a one-click revert to the hub default when overridden, and guides private-network hubs
 * with a one-click "Use this address" shortcut when connected through a public reverse-proxy URL.
 */
@Composable
internal fun SharingSiteSettingsPage(
    api: SharingSiteApi?,
    onBack: () -> Unit,
    online: Boolean = true,
    hubIdentity: String? = null,
) {
    if (api == null) {
        JListPage(title = stringResource(R.string.settings_sharing_links_title), onBack = onBack) {
            item("sharing-demo") {
                JNotice(stringResource(R.string.settings_sharing_demo), Modifier.padding(top = Tokens.Space.m))
            }
        }
        return
    }
    val model = remember(api, hubIdentity) { SharingSiteSettingsModel(api) }
    val state by model.state.collectAsState()
    val scope = rememberCoroutineScope()
    LaunchedEffect(model, online) {
        if (online) model.load()
    }
    SharingSiteSettingsContent(
        state = state,
        onBack = onBack,
        onReload = { scope.launch { model.load() } },
        onDraftChange = model::updateDraft,
        onUseSuggested = { scope.launch { model.useSuggestedOrigin() } },
        onSaveDraft = { scope.launch { model.saveDraft() } },
        onUseHubAddress = { scope.launch { model.useHubAddress() } },
    )
}

@Composable
internal fun SharingSiteSettingsContent(
    state: SharingSiteSettingsUiState,
    onBack: () -> Unit,
    onReload: () -> Unit,
    onDraftChange: (String) -> Unit,
    onUseSuggested: () -> Unit,
    onSaveDraft: () -> Unit,
    onUseHubAddress: () -> Unit,
) {
    JListPage(title = stringResource(R.string.settings_sharing_links_title), onBack = onBack) {
        when {
            state.loading && state.site == null -> {
                item("sharing-loading") {
                    Row(
                        Modifier.padding(top = Tokens.Space.m),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JSpinner()
                        Text(
                            stringResource(R.string.settings_sharing_loading),
                            style = PersonaTheme.type.callout,
                            color = PersonaTheme.palette.ink2,
                        )
                    }
                }
            }
            state.olderHub -> {
                item("sharing-older-hub") {
                    JNotice(
                        stringResource(R.string.settings_sharing_older_hub),
                        Modifier.padding(top = Tokens.Space.m).testTag("sharing-site-older-hub"),
                        icon = PersonaIcons.info,
                    )
                }
            }
            state.site != null -> {
                val site = state.site
                sharingCurrentAddressSection(site, state.savedNotice)
                if (site.canEdit) {
                    val suggested = state.suggestedPublicOrigin
                    if (!state.hasOrigin && suggested != null) {
                        sharingQuickAddressSection(
                            suggested = suggested,
                            busy = state.saving || state.loading,
                            saving = state.saving,
                            onUseSuggested = onUseSuggested,
                        )
                    }
                    sharingEditorSection(
                        site = site,
                        state = state,
                        onDraftChange = onDraftChange,
                        onSaveDraft = onSaveDraft,
                        onUseHubAddress = onUseHubAddress,
                    )
                } else if (state.hasOrigin || !site.privateNetwork) {
                    item("sharing-readonly") {
                        SettingsCaption(
                            sharingSiteReadOnlyText(site).text(),
                            Modifier.padding(top = Tokens.Space.m).testTag("sharing-site-readonly"),
                        )
                    }
                }
            }
            state.errorCode != null -> {
                item("sharing-load-error") {
                    Column(
                        Modifier.padding(top = Tokens.Space.m),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JInlineStatus(sharingSiteErrorText(state.errorCode).text(), tone = InlineTone.Failed)
                        JButton(
                            stringResource(R.string.settings_sharing_check_again),
                            onReload,
                            Modifier.fillMaxWidth().testTag("sharing-site-retry"),
                            kind = JButtonKind.Secondary,
                            icon = PersonaIcons.retry,
                        )
                    }
                }
            }
        }
    }
}

private fun LazyListScope.sharingCurrentAddressSection(
    site: SharingSite,
    savedNotice: SharingSiteSavedNotice?,
) {
    if (site.origin.isNotBlank()) {
        item("sharing-current-header") {
            JSectionHeader(stringResource(R.string.settings_sharing_current_address))
        }
        item("sharing-current-card") {
            JCard(Modifier.fillMaxWidth().testTag("sharing-site-current"), padding = Tokens.Space.m) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    JCodeBlock(site.origin, Modifier.testTag("sharing-site-current-origin"), small = true)
                    val sourceLabel = when (site.source) {
                        SharingSite.SOURCE_DEFAULT -> stringResource(R.string.settings_sharing_using_default)
                        SharingSite.SOURCE_SETTINGS -> stringResource(R.string.settings_sharing_using_custom)
                        SharingSite.SOURCE_CONFIG -> stringResource(R.string.settings_sharing_from_config)
                        else -> null
                    }
                    sourceLabel?.let { label ->
                        Text(
                            label,
                            Modifier.testTag("sharing-site-source"),
                            style = PersonaTheme.type.callout,
                            color = PersonaTheme.palette.ink2,
                        )
                    }
                    if (site.defaultOrigin.isNotBlank() && site.defaultOrigin != site.origin) {
                        Text(
                            stringResource(R.string.settings_sharing_default_address),
                            style = PersonaTheme.type.label,
                            color = PersonaTheme.palette.ink3,
                        )
                        JCodeBlock(site.defaultOrigin, Modifier.testTag("sharing-site-default-origin"), small = true)
                    }
                    if (!site.ready) {
                        JNotice(
                            stringResource(R.string.settings_sharing_unready),
                            Modifier.testTag("sharing-site-unready"),
                            status = Status.Working,
                            icon = PersonaIcons.info,
                        )
                    } else if (site.http) {
                        JNotice(
                            stringResource(R.string.settings_sharing_http_note),
                            Modifier.testTag("sharing-site-http"),
                            status = Status.Working,
                            icon = PersonaIcons.error,
                        )
                    }
                }
            }
        }
    } else if (site.privateNetwork) {
        item("sharing-private-notice") {
            val isPrivateOnly = site.reason == "private_network"
            val titleRes = if (isPrivateOnly) R.string.settings_sharing_off_title else R.string.settings_sharing_private_title
            val bodyRes = when {
                isPrivateOnly -> R.string.settings_sharing_site_private_network
                site.canEdit -> R.string.settings_sharing_private_hint
                else -> R.string.settings_sharing_private_needs_admin
            }
            JNotice(
                stringResource(bodyRes),
                Modifier.padding(top = Tokens.Space.m).testTag("sharing-site-private-notice"),
                title = stringResource(titleRes),
                status = if (isPrivateOnly) Status.Unknown else Status.Working,
                icon = PersonaIcons.info,
            )
        }
    } else {
        item("sharing-not-set") {
            JNotice(
                stringResource(R.string.settings_sharing_not_set),
                Modifier.padding(top = Tokens.Space.m).testTag("sharing-site-not-set"),
                icon = PersonaIcons.info,
            )
        }
    }
    savedNotice?.let { notice ->
        item("sharing-saved-notice") {
            val textRes = when (notice) {
                SharingSiteSavedNotice.Saved -> R.string.settings_sharing_saved
                SharingSiteSavedNotice.RestoredDefault -> R.string.settings_sharing_restored_default
                SharingSiteSavedNotice.Cleared -> R.string.settings_sharing_cleared
            }
            JInlineStatus(
                stringResource(textRes),
                Modifier.padding(top = Tokens.Space.s).testTag("sharing-site-saved-notice"),
                tone = InlineTone.Done,
            )
        }
    }
}

private fun LazyListScope.sharingQuickAddressSection(
    suggested: String,
    busy: Boolean,
    saving: Boolean,
    onUseSuggested: () -> Unit,
) {
    item("sharing-detected-header") {
        JSectionHeader(stringResource(R.string.settings_sharing_detected_header))
    }
    item("sharing-detected-card") {
        JCard(Modifier.fillMaxWidth().testTag("sharing-site-detected"), padding = Tokens.Space.m) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                Text(
                    stringResource(R.string.settings_sharing_detected_hint),
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink2,
                )
                JCodeBlock(suggested, Modifier.testTag("sharing-site-suggested-origin"), small = true)
                JButton(
                    stringResource(R.string.settings_sharing_use_current),
                    onUseSuggested,
                    Modifier.fillMaxWidth().testTag("sharing-site-use-current"),
                    enabled = !busy,
                    loading = saving,
                )
            }
        }
    }
}

private fun LazyListScope.sharingEditorSection(
    site: SharingSite,
    state: SharingSiteSettingsUiState,
    onDraftChange: (String) -> Unit,
    onSaveDraft: () -> Unit,
    onUseHubAddress: () -> Unit,
) {
    item("sharing-editor-header") {
        JSectionHeader(
            stringResource(
                if (state.hasOrigin) R.string.settings_sharing_separate_header
                else R.string.settings_sharing_address_header,
            ),
        )
    }
    item("sharing-editor-card") {
        JCard(Modifier.fillMaxWidth().testTag("sharing-site-editor"), padding = Tokens.Space.m) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                if (state.hasOrigin) {
                    Text(
                        stringResource(R.string.settings_sharing_separate_hint),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink2,
                    )
                }
                JTextField(
                    state.draftOrigin,
                    onDraftChange,
                    Modifier.fillMaxWidth().testTag("sharing-site-input"),
                    placeholder = stringResource(
                        if (state.hasOrigin) R.string.settings_sharing_separate_placeholder
                        else R.string.settings_sharing_address_placeholder,
                    ),
                    singleLine = true,
                    enabled = !state.saving && !state.loading,
                )
                JButton(
                    stringResource(R.string.settings_sharing_save),
                    onSaveDraft,
                    Modifier.fillMaxWidth().testTag("sharing-site-save"),
                    kind = if (!state.hasOrigin && state.suggestedPublicOrigin != null) JButtonKind.Secondary else JButtonKind.Primary,
                    enabled = state.canSaveDraft,
                    loading = state.saving,
                )
                state.errorCode?.let { code ->
                    JInlineStatus(
                        sharingSiteErrorText(code).text(),
                        Modifier.testTag("sharing-site-error"),
                        tone = InlineTone.Failed,
                    )
                }
                if (state.errorCode == null) {
                    state.saveDisabledReason?.let { reason ->
                        val hintRes = when (reason) {
                            SharingSiteSaveDisabledReason.EmptyOptional -> R.string.settings_sharing_save_hint_empty
                            SharingSiteSaveDisabledReason.EmptyPrivate -> R.string.settings_sharing_save_hint_private
                            SharingSiteSaveDisabledReason.Unchanged -> R.string.settings_sharing_save_hint_unchanged
                        }
                        SettingsCaption(
                            stringResource(hintRes),
                            Modifier.testTag("sharing-site-save-hint"),
                        )
                    }
                }
                if (state.isCustomOrigin) {
                    JButton(
                        stringResource(
                            if (site.defaultOrigin.isNotBlank()) R.string.settings_sharing_use_default
                            else R.string.settings_sharing_clear,
                        ),
                        onUseHubAddress,
                        Modifier.fillMaxWidth().testTag("sharing-site-use-default"),
                        kind = JButtonKind.Secondary,
                        enabled = state.canRevertToHubAddress,
                    )
                }
            }
        }
    }
    item("sharing-editor-footer") {
        SettingsCaption(
            stringResource(
                if (state.hasOrigin) R.string.settings_sharing_footer_change
                else R.string.settings_sharing_footer_private,
            ),
            Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
        )
    }
}
