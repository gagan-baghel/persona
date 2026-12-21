package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import java.time.Instant
import java.time.ZoneId

/**
 * Unified Share sheet for both Persona conversations and Agent sessions (#26554, DESIGN_SYSTEM.md §4.9).
 *
 * Reads links, catalog, and sharing site concurrently on open, lists every missing prerequisite with its fix,
 * shows active links as compact rows with Copy and Stop sharing, and keeps the form short with Link settings folded.
 */
@Composable
fun AgentShareSheet(
    session: SessionKey,
    api: AgentShares,
    onDismiss: () -> Unit,
    title: String = "",
    computerName: String = "",
) {
    val scope = rememberCoroutineScope()
    val latestTitle = rememberUpdatedState(title)
    val model = remember(api, session) { AgentShareModel(api, session, scope, shareTitle = { latestTitle.value }) }
    LaunchedEffect(model) { model.open() }
    DisposableEffect(model) { onDispose { model.close() } }
    AgentShareContent(model = model, onDismiss = onDismiss, title = title.trim(), computerName = computerName.trim())
}

@Composable
internal fun AgentShareContent(
    model: AgentShareModel,
    onDismiss: () -> Unit,
    title: String = "",
    computerName: String = "",
) {
    var previewOpen by remember { mutableStateOf(false) }
    var stoppingShare by remember { mutableStateOf<ShareMetadata?>(null) }
    var copiedKey by remember { mutableStateOf<String?>(null) }
    var copyFailedKey by remember { mutableStateOf<String?>(null) }
    val copy = rememberCopy()
    val feedback = LocalAppFeedback.current
    val stoppedMessage = stringResource(R.string.chat_agent_share_stopped)

    fun copyShareUrl(key: String, url: String) {
        copiedKey = null
        copyFailedKey = null
        val ok = model.copyUrl(url) { copy(it, "") }
        if (ok) copiedKey = key else copyFailedKey = key
    }

    // Auto-copy a newly created link immediately as it is made.
    LaunchedEffect(model.createdId) {
        val id = model.createdId ?: return@LaunchedEffect
        val made = model.shares.firstOrNull { it.shareId == id }
        val url = made?.publicUrl
        if (!url.isNullOrBlank()) copyShareUrl(id, url)
    }

    val safeDismiss = { if (!model.busy) onDismiss() }
    val computer = computerName.ifBlank { stringResource(R.string.chat_agent_share_computer_fallback) }
    val missing = model.missing
    val ready = model.phase == SharePhase.Ready

    JSheet(safeDismiss, title = stringResource(R.string.chat_agent_share_title), scrollable = false) {
        Column(
            Modifier.fillMaxWidth().testTag("agent-share-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Column(
                Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                Text(
                    stringResource(
                        if (model.targetKind == ShareTargetKind.Assistant) R.string.chat_agent_share_intro_conversation
                        else R.string.chat_agent_share_intro_agent,
                    ),
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink2,
                )

                if (!ready) {
                    Row(
                        Modifier.fillMaxWidth().testTag("agent-share-checking"),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JSpinner()
                        Text(
                            stringResource(R.string.chat_agent_share_checking),
                            style = PersonaTheme.type.callout,
                            color = PersonaTheme.palette.ink2,
                        )
                    }
                }

                if (ready) {
                    model.errorText?.let { err ->
                        JNotice(
                            err.text(),
                            Modifier.testTag("agent-share-error"),
                            status = Status.NeedsYou,
                            icon = PersonaIcons.error,
                            actionLabel = stringResource(R.string.chat_agent_share_check_again),
                            onAction = { if (!model.busy) model.open() },
                        )
                    }
                    model.notice?.let { info ->
                        JNotice(info.text(), Modifier.testTag("agent-share-notice"))
                    }
                    if (missing.isNotEmpty()) {
                        SharePrerequisitesSection(model = model, missing = missing, computer = computer)
                    }
                    if (model.shares.isNotEmpty()) {
                        ShareLinksSection(
                            model = model,
                            copiedKey = copiedKey,
                            copyFailedKey = copyFailedKey,
                            onCopy = ::copyShareUrl,
                            onStop = { stoppingShare = it },
                        )
                    }
                    if (!model.showForm && !model.editing && model.canCreate && model.activeShares.isNotEmpty()) {
                        JButton(
                            stringResource(R.string.chat_agent_share_new),
                            model::newLink,
                            Modifier.fillMaxWidth().testTag("agent-share-new-link"),
                            kind = JButtonKind.Secondary,
                            icon = PersonaIcons.add,
                            enabled = !model.busy,
                        )
                    }
                    if (model.showForm) {
                        ShareCreateForm(
                            model = model,
                            showHeading = model.activeShares.isNotEmpty(),
                            title = title,
                        )
                    }
                }
            }
            if (ready) {
                ShareSheetFooter(
                    model = model,
                    previewOpen = previewOpen,
                    onPreview = {
                        previewOpen = true
                        model.preparePreview()
                    },
                    onSave = {
                        previewOpen = false
                        model.save()
                    },
                    onDone = safeDismiss,
                )
            }
        }
    }

    stoppingShare?.let { target ->
        JDialog(
            onDismiss = { stoppingShare = null },
            title = stringResource(R.string.chat_agent_share_stop_title),
            text = stringResource(R.string.chat_agent_share_stop_body),
            destructive = true,
            confirm = stringResource(R.string.chat_agent_share_stop) to {
                stoppingShare = null
                model.revoke(target) { feedback?.notice(stoppedMessage) }
            },
            dismiss = stringResource(R.string.chat_agent_share_cancel) to { stoppingShare = null },
        )
    }

    if (previewOpen && model.preview != null) {
        ShareFullPreviewOverlay(
            model = model,
            onClose = { previewOpen = false },
            onSave = {
                previewOpen = false
                model.save()
            },
        )
    }
}

@Composable
private fun SharePrerequisitesSection(
    model: AgentShareModel,
    missing: List<ShareMissing>,
    computer: String,
) {
    val palette = PersonaTheme.palette
    val numbered = missing.size > 1
    JCard(Modifier.fillMaxWidth().testTag("agent-share-prerequisites"), padding = Tokens.Space.m) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            Text(
                stringResource(if (numbered) R.string.chat_agent_share_needs_title_steps else R.string.chat_agent_share_needs_title),
                style = PersonaTheme.type.headline,
                color = palette.ink,
            )
            missing.forEachIndexed { index, need ->
                if (index > 0) JDivider()
                Row(
                    Modifier.fillMaxWidth().testTag("agent-share-need-${need.code.name.lowercase()}"),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalAlignment = Alignment.Top,
                ) {
                    if (numbered) {
                        Box(
                            Modifier
                                .size(Tokens.Size.icon)
                                .clip(PersonaTheme.shapes.chipShape)
                                .background(palette.sunken),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                "${index + 1}",
                                style = PersonaTheme.type.labelSmall,
                                color = palette.ink2,
                            )
                        }
                    } else {
                        JIcon(PersonaIcons.error, null, size = Tokens.Size.iconS, tint = palette.cautionText, decorative = true)
                    }
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                        if (need.code == ShareMissingCode.Site) {
                            ShareSiteNeedBody(model)
                        } else {
                            ShareNeedBody(model = model, need = need, computer = computer)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ShareNeedBody(model: AgentShareModel, need: ShareMissing, computer: String) {
    val palette = PersonaTheme.palette
    @Composable
    fun heading(text: String) = Text(text, style = PersonaTheme.type.bodyStrong, color = palette.ink)
    @Composable
    fun body(text: String) = Text(text, style = PersonaTheme.type.callout, color = palette.ink2)
    @Composable
    fun checkAgain() = JButton(
        stringResource(R.string.chat_agent_share_check_again),
        model::open,
        kind = JButtonKind.Secondary,
        size = JButtonSize.Small,
        enabled = !model.busy,
        loading = model.busy,
    )

    when (need.code) {
        ShareMissingCode.Device -> {
            heading(stringResource(R.string.chat_agent_share_need_device))
            body(stringResource(R.string.chat_agent_share_need_device_body))
        }
        ShareMissingCode.Claim -> {
            heading(stringResource(R.string.chat_agent_share_need_claim))
            body(stringResource(R.string.chat_agent_share_need_claim_body))
            JButton(
                stringResource(R.string.chat_agent_share_claim_confirm),
                model::claim,
                Modifier.testTag("agent-share-claim"),
                size = JButtonSize.Small,
                enabled = !model.busy,
                loading = model.busy,
            )
        }
        ShareMissingCode.Ownership -> {
            heading(stringResource(R.string.chat_agent_share_need_ownership))
            body(stringResource(R.string.chat_agent_share_need_ownership_body))
        }
        ShareMissingCode.Assistant -> {
            heading(stringResource(R.string.chat_agent_share_need_assistant))
            body(stringResource(R.string.chat_agent_share_need_assistant_body))
        }
        ShareMissingCode.Offline -> {
            heading(stringResource(R.string.chat_agent_share_need_offline, computer))
            body(stringResource(R.string.chat_agent_share_need_offline_body, computer))
            checkAgain()
        }
        ShareMissingCode.Outdated -> {
            heading(stringResource(R.string.chat_agent_share_need_outdated, computer))
            body(stringResource(R.string.chat_agent_share_need_outdated_body))
            checkAgain()
        }
        ShareMissingCode.Mesh -> {
            heading(stringResource(R.string.chat_agent_share_need_unsupported))
            body(stringResource(R.string.chat_agent_share_mesh_machine_unsupported))
        }
        ShareMissingCode.Empty -> {
            heading(stringResource(R.string.chat_agent_share_need_empty))
            body(stringResource(R.string.chat_agent_share_need_empty_body))
            ShareOmissionLine(model.catalog?.omissions.orEmpty(), model.catalog?.omissionCounts.orEmpty(), showTools = false)
        }
        ShareMissingCode.NotOwner -> {
            heading(stringResource(R.string.chat_agent_share_need_unsupported))
            body(stringResource(R.string.chat_agent_share_not_owner))
        }
        ShareMissingCode.Unsupported -> {
            heading(stringResource(R.string.chat_agent_share_need_unsupported))
            body(stringResource(unsupportedReasonRes(need.reason)))
        }
        ShareMissingCode.Unavailable -> {
            heading(stringResource(R.string.chat_agent_share_need_unavailable))
            body(stringResource(if (need.reason == "member_hub") R.string.chat_agent_share_member_hub else R.string.chat_agent_share_need_unavailable_body))
            if (need.reason != "member_hub") checkAgain()
        }
        ShareMissingCode.Site -> Unit
    }
}

@Composable
private fun ShareSiteNeedBody(model: AgentShareModel) {
    val site = model.site
    val palette = PersonaTheme.palette
    when {
        site == null -> {
            Text(stringResource(R.string.chat_agent_share_site_setup_title), style = PersonaTheme.type.bodyStrong, color = palette.ink)
            Text(stringResource(R.string.chat_agent_share_site_needs_admin), style = PersonaTheme.type.callout, color = palette.ink2)
        }
        site.origin.isNotBlank() && !site.ready -> {
            Column(Modifier.testTag("agent-share-site-unready"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(stringResource(R.string.chat_agent_share_site_unready_title), style = PersonaTheme.type.bodyStrong, color = palette.ink)
                Text(stringResource(R.string.chat_agent_share_site_unready_body), style = PersonaTheme.type.callout, color = palette.ink2)
            }
        }
        site.reason == "private_network" -> {
            Column(Modifier.testTag("agent-share-site-private-off"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(stringResource(R.string.chat_agent_share_site_off_title), style = PersonaTheme.type.bodyStrong, color = palette.ink)
                Text(stringResource(R.string.chat_agent_share_site_private_network), style = PersonaTheme.type.callout, color = palette.ink2)
            }
        }
        !site.canEdit -> {
            val titleRes = if (site.privateNetwork) R.string.chat_agent_share_site_private_title else R.string.chat_agent_share_site_setup_title
            val bodyRes = when {
                site.reason == "member_hub" -> R.string.chat_agent_share_site_member_hub
                site.reason == "config" -> R.string.chat_agent_share_site_config
                site.privateNetwork -> R.string.chat_agent_share_site_private_needs_admin
                else -> R.string.chat_agent_share_site_needs_admin
            }
            Column(Modifier.testTag("agent-share-site-readonly"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(stringResource(titleRes), style = PersonaTheme.type.bodyStrong, color = palette.ink)
                Text(stringResource(bodyRes), style = PersonaTheme.type.callout, color = palette.ink2)
            }
        }
        else -> {
            val suggested = model.suggestedPublicOrigin
            Column(Modifier.fillMaxWidth().testTag("agent-share-site-setup"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                Text(
                    stringResource(
                        if (site.privateNetwork) R.string.chat_agent_share_site_private_title
                        else R.string.chat_agent_share_site_setup_title,
                    ),
                    style = PersonaTheme.type.bodyStrong,
                    color = palette.ink,
                )
                if (suggested != null && !model.manualSiteEntry) {
                    Text(stringResource(R.string.chat_agent_share_site_private_current), style = PersonaTheme.type.callout, color = palette.ink2)
                    JCodeBlock(suggested, Modifier.testTag("agent-share-site-suggested"), small = true)
                    JButton(
                        stringResource(R.string.chat_agent_share_site_use_current),
                        model::useSuggestedSite,
                        Modifier.fillMaxWidth().testTag("agent-share-site-use-current"),
                        enabled = !model.siteBusy && !model.busy,
                        loading = model.siteBusy,
                    )
                    JButton(
                        stringResource(R.string.chat_agent_share_site_use_other),
                        { model.useManualSiteEntry(true) },
                        Modifier.fillMaxWidth().testTag("agent-share-site-use-other"),
                        kind = JButtonKind.Quiet,
                        enabled = !model.siteBusy && !model.busy,
                    )
                } else {
                    Text(stringResource(R.string.chat_agent_share_site_private_body), style = PersonaTheme.type.callout, color = palette.ink2)
                    JTextField(
                        model.siteDraft,
                        model::updateSiteDraft,
                        Modifier.fillMaxWidth().testTag("agent-share-site-input"),
                        placeholder = stringResource(R.string.chat_agent_share_site_placeholder),
                        singleLine = true,
                        enabled = !model.siteBusy && !model.busy,
                    )
                    JButton(
                        stringResource(R.string.chat_agent_share_site_save),
                        model::saveDraftSite,
                        Modifier.fillMaxWidth().testTag("agent-share-site-save"),
                        enabled = model.canSaveSite && !model.busy,
                        loading = model.siteBusy,
                    )
                    if (model.siteError == null && !model.canSaveSite && !model.siteBusy) {
                        Text(
                            stringResource(R.string.chat_agent_share_site_save_missing),
                            Modifier.testTag("agent-share-site-save-hint"),
                            style = PersonaTheme.type.caption,
                            color = palette.ink3,
                        )
                    }
                    if (suggested != null) {
                        JButton(
                            stringResource(R.string.chat_agent_share_site_back_current),
                            { model.useManualSiteEntry(false) },
                            Modifier.fillMaxWidth().testTag("agent-share-site-back-current"),
                            kind = JButtonKind.Quiet,
                            enabled = !model.siteBusy && !model.busy,
                        )
                    }
                }
                model.siteError?.let { error ->
                    JInlineStatus(error.text(), Modifier.testTag("agent-share-site-error"), tone = InlineTone.Failed)
                }
            }
        }
    }
}

@Composable
private fun ShareLinksSection(
    model: AgentShareModel,
    copiedKey: String?,
    copyFailedKey: String?,
    onCopy: (String, String) -> Unit,
    onStop: (ShareMetadata) -> Unit,
) {
    val active = model.activeShares
    val past = model.pastShares
    var pastExpanded by remember { mutableStateOf(false) }

    Column(Modifier.fillMaxWidth().testTag("agent-share-links"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        if (active.isNotEmpty()) {
            Text(
                stringResource(if (active.size > 1) R.string.chat_agent_share_links else R.string.chat_agent_share_link),
                style = PersonaTheme.type.headline,
                color = PersonaTheme.palette.ink,
            )
            active.forEach { share ->
                ShareActiveLinkCard(
                    share = share,
                    model = model,
                    created = model.createdId == share.shareId,
                    copied = copiedKey == share.shareId,
                    copyFailed = copyFailedKey == share.shareId,
                    onCopy = onCopy,
                    onStop = onStop,
                )
            }
        }
        if (past.isNotEmpty()) {
            ShareFoldHeader(
                title = stringResource(R.string.chat_agent_share_past_links, past.size),
                subtitle = null,
                expanded = pastExpanded,
                onToggle = { pastExpanded = !pastExpanded },
                modifier = Modifier.testTag("agent-share-past-toggle"),
            )
            if (pastExpanded) {
                Column(Modifier.fillMaxWidth().testTag("agent-share-past-list"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    past.forEach { share ->
                        Row(
                            Modifier.fillMaxWidth().padding(vertical = Tokens.Space.xxs),
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                stringResource(
                                    if (share.status == "revoked") R.string.chat_agent_share_status_revoked
                                    else R.string.chat_agent_share_status_expired,
                                ),
                                style = PersonaTheme.type.labelSmall,
                                color = PersonaTheme.palette.ink2,
                            )
                            Text(
                                pluralStringResource(R.plurals.chat_agent_share_count, share.selection.count, share.selection.count) +
                                    " · " + formatShareTime(share.updatedAt),
                                style = PersonaTheme.type.caption,
                                color = PersonaTheme.palette.ink3,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ShareActiveLinkCard(
    share: ShareMetadata,
    model: AgentShareModel,
    created: Boolean,
    copied: Boolean,
    copyFailed: Boolean,
    onCopy: (String, String) -> Unit,
    onStop: (ShareMetadata) -> Unit,
) {
    val palette = PersonaTheme.palette
    val regular = LocalWindowLayout.current.regular
    val editingThis = model.editing && model.target?.shareId == share.shareId
    val url = share.publicUrl
    val meta = buildList {
        add(pluralStringResource(R.plurals.chat_agent_share_count, share.selection.count, share.selection.count))
        add(stringResource(R.string.chat_agent_share_expires_on, formatShareTime(share.expiresAt)))
        if (share.publicationStatus == "live") add(stringResource(R.string.chat_agent_share_live))
        else if (share.publicationStatus == "paused") add(stringResource(R.string.chat_agent_share_paused))
        if (share.showTools) add(stringResource(R.string.chat_agent_share_tools_on))
    }.joinToString(" · ")

    JCard(Modifier.fillMaxWidth().testTag("agent-share-row-${share.shareId}"), padding = Tokens.Space.m) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            if (created) {
                JInlineStatus(
                    stringResource(if (copyFailed) R.string.chat_agent_share_created_copy_failed else R.string.chat_agent_share_created),
                    Modifier.testTag("agent-share-created-banner"),
                    tone = InlineTone.Done,
                )
            }
            if (!url.isNullOrBlank()) {
                val urlBox: @Composable (Modifier) -> Unit = { mod ->
                    Row(
                        mod
                            .clip(PersonaTheme.shapes.controlShape)
                            .background(palette.sunken)
                            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.s),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        JIcon(PersonaIcons.link, null, size = Tokens.Size.iconS, tint = palette.ink3, decorative = true)
                        Text(
                            url,
                            style = PersonaTheme.type.code,
                            color = palette.ink,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
                if (regular) {
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        urlBox(Modifier.weight(1f))
                        JButton(
                            stringResource(if (copied) R.string.chat_agent_share_copied_short else R.string.chat_agent_share_copy),
                            { onCopy(share.shareId, url) },
                            Modifier.testTag("agent-share-copy-${share.shareId}"),
                            size = JButtonSize.Small,
                            icon = if (copied) PersonaIcons.done else PersonaIcons.copy,
                            enabled = !model.busy,
                        )
                        JButton(
                            stringResource(R.string.chat_agent_share_stop),
                            { onStop(share) },
                            Modifier.testTag("agent-share-stop-${share.shareId}"),
                            kind = JButtonKind.Destructive,
                            size = JButtonSize.Small,
                            enabled = !model.busy,
                        )
                    }
                } else {
                    urlBox(Modifier.fillMaxWidth())
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        JButton(
                            stringResource(if (copied) R.string.chat_agent_share_copied_short else R.string.chat_agent_share_copy),
                            { onCopy(share.shareId, url) },
                            Modifier.weight(1f).testTag("agent-share-copy-${share.shareId}"),
                            size = JButtonSize.Small,
                            icon = if (copied) PersonaIcons.done else PersonaIcons.copy,
                            enabled = !model.busy,
                        )
                        JButton(
                            stringResource(R.string.chat_agent_share_stop),
                            { onStop(share) },
                            Modifier.weight(1f).testTag("agent-share-stop-${share.shareId}"),
                            kind = JButtonKind.Destructive,
                            size = JButtonSize.Small,
                            enabled = !model.busy,
                        )
                    }
                }
            } else {
                Text(stringResource(R.string.chat_agent_share_legacy_link_help), style = PersonaTheme.type.callout, color = palette.ink2)
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    JButton(
                        stringResource(R.string.chat_agent_share_legacy_get_link),
                        { model.issueLink(share.shareId) },
                        Modifier.weight(1f).testTag("agent-share-issue-${share.shareId}"),
                        size = JButtonSize.Small,
                        enabled = !model.busy,
                        loading = model.issuingLinkId == share.shareId,
                    )
                    JButton(
                        stringResource(R.string.chat_agent_share_stop),
                        { onStop(share) },
                        Modifier.testTag("agent-share-stop-${share.shareId}"),
                        kind = JButtonKind.Destructive,
                        size = JButtonSize.Small,
                        enabled = !model.busy,
                    )
                }
            }
            if (copyFailed) {
                JInlineStatus(stringResource(R.string.chat_agent_share_copy_failed), tone = InlineTone.Failed)
            }
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Text(meta, Modifier.weight(1f), style = PersonaTheme.type.caption, color = palette.ink2)
                if (!editingThis) {
                    JButton(
                        stringResource(R.string.chat_agent_share_edit),
                        { model.edit(share.shareId) },
                        Modifier.testTag("agent-share-edit-${share.shareId}"),
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.options,
                        enabled = !model.busy,
                    )
                }
            }
            if (share.publicationStatus == "paused") {
                Text(pauseReasonHelp(share.pauseReason), style = PersonaTheme.type.caption, color = palette.ink2)
            }
            if (share.shareId in model.issuedLinks) {
                Text(stringResource(R.string.chat_agent_share_legacy_link_ready), style = PersonaTheme.type.caption, color = palette.ink2)
            }
            if (editingThis) {
                JDivider()
                ShareEditPanel(model)
            }
        }
    }
}

@Composable
private fun ShareEditPanel(model: AgentShareModel) {
    val palette = PersonaTheme.palette
    Column(Modifier.fillMaxWidth().testTag("agent-share-edit-panel"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        if (model.replacing) {
            ShareCatalogSelection(model = model, title = "")
        } else {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(stringResource(R.string.chat_agent_share_sealed), style = PersonaTheme.type.bodyStrong, color = palette.ink)
                    JButton(
                        stringResource(R.string.chat_agent_share_replace),
                        model::replaceSelection,
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        enabled = !model.busy && model.canWiden && model.removed.isEmpty(),
                    )
                }
                Text(stringResource(R.string.chat_agent_share_remove_help), style = PersonaTheme.type.caption, color = palette.ink2)
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    model.sealedMessages.forEach { message ->
                        ShareMessageChoiceRow(
                            message = message,
                            targetKind = model.sealedTargetKind,
                            assistantName = model.sealedAgentLabel,
                            radio = false,
                            checked = message.messageId !in model.removed,
                            enabled = !model.busy && model.editable,
                            onClick = { model.toggleRemove(message.messageId) },
                        )
                    }
                    if (model.sealedCursor != null) {
                        JButton(
                            stringResource(R.string.chat_agent_share_more),
                            model::moreSealed,
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            enabled = !model.busy && !model.loadingMoreSealed,
                            loading = model.loadingMoreSealed,
                        )
                    }
                }
                if (!model.canWiden) {
                    Text(
                        stringResource(
                            if (model.widenReason == "machine_offline") R.string.chat_agent_share_cannot_widen_offline
                            else R.string.chat_agent_share_cannot_widen,
                        ),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                }
            }
        }
        ShareOptionsSection(model)
    }
}

@Composable
private fun ShareCreateForm(model: AgentShareModel, showHeading: Boolean, title: String) {
    Column(Modifier.fillMaxWidth().testTag("agent-share-form"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        if (showHeading) {
            Text(stringResource(R.string.chat_agent_share_new), style = PersonaTheme.type.headline, color = PersonaTheme.palette.ink)
        }
        ShareCatalogSelection(model = model, title = title)
        ShareOptionsSection(model)
    }
}

@Composable
private fun ShareCatalogSelection(model: AgentShareModel, title: String) {
    val catalog = model.catalog ?: return
    if (!catalog.canShare) return
    val palette = PersonaTheme.palette
    val modeKeys = listOf("all", "from", "individual")
    val selectedIdx = when (model.selection) {
        ShareSelection.All -> 0
        is ShareSelection.From -> 1
        is ShareSelection.Individual -> 2
    }
    val segments = listOf(
        JSegment(stringResource(R.string.chat_agent_share_all)),
        JSegment(stringResource(R.string.chat_agent_share_from)),
        JSegment(stringResource(R.string.chat_agent_share_individual)),
    )
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        if (catalog.automatedSummaryWarning) {
            JNotice(stringResource(R.string.chat_agent_share_automated_summary_warning), status = Status.NeedsYou, icon = PersonaIcons.error)
        }
        Text(stringResource(R.string.chat_agent_share_selection), style = PersonaTheme.type.bodyStrong, color = palette.ink)
        JSegmented(
            options = segments,
            selected = selectedIdx,
            onSelect = { idx -> if (!model.busy) model.mode(modeKeys[idx]) },
            modifier = Modifier.testTag("agent-share-mode-segmented"),
            compact = true,
        )
        if (model.selection == ShareSelection.All) {
            val total = catalog.totalMessages.takeIf { it > 0 } ?: model.catalogMessages.size
            val range = formatShareTimeRange(catalog.firstMessageAt, catalog.lastMessageAt)
            val recent = (catalog.recentMessages.ifEmpty {
                model.catalogMessages.map { ShareMessage(it.messageId, it.role, it.text) }
            }).takeLast(3)
            JCard(Modifier.fillMaxWidth().testTag("agent-share-summary"), padding = Tokens.Space.m) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    if (title.isNotBlank()) {
                        Text(
                            title,
                            Modifier.testTag("agent-share-summary-title"),
                            style = PersonaTheme.type.bodyStrong,
                            color = palette.ink,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    val countText = pluralStringResource(R.plurals.chat_agent_share_summary_messages, total, total)
                    Text(
                        if (range.isNotBlank()) "$countText · $range" else countText,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                    if (recent.isNotEmpty()) {
                        Text(stringResource(R.string.chat_agent_share_recent_heading), style = PersonaTheme.type.labelSmall, color = palette.ink3)
                        recent.forEach { message ->
                            ShareMessageSnippet(
                                message = message,
                                targetKind = model.catalogTargetKind,
                                assistantName = catalog.agentLabel,
                            )
                        }
                    }
                }
            }
        } else {
            val count = model.selectedCount
            val hasSelection = count != null && when (val sel = model.selection) {
                is ShareSelection.From -> sel.fromMessageId.isNotBlank()
                is ShareSelection.Individual -> sel.messageIds.isNotEmpty()
                ShareSelection.All -> true
            }
            Text(
                if (hasSelection && count != null) {
                    pluralStringResource(R.plurals.chat_agent_share_selected_now, count, count)
                } else {
                    stringResource(
                        if (model.selection is ShareSelection.From) R.string.chat_agent_share_pick_from_help
                        else R.string.chat_agent_share_pick_help,
                    )
                },
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
            Column(Modifier.fillMaxWidth().testTag("agent-share-picker"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                model.catalogMessages.forEach { msg ->
                    val checked = when (val sel = model.selection) {
                        is ShareSelection.From -> sel.fromMessageId == msg.messageId
                        is ShareSelection.Individual -> msg.messageId in sel.messageIds
                        ShareSelection.All -> true
                    }
                    ShareMessageChoiceRow(
                        message = ShareMessage(msg.messageId, msg.role, msg.text),
                        targetKind = model.catalogTargetKind,
                        assistantName = catalog.agentLabel,
                        radio = model.selection is ShareSelection.From,
                        checked = checked,
                        enabled = !model.busy && msg.selectable,
                        onClick = { model.select(msg.messageId) },
                    )
                }
                if (catalog.nextCursor != null) {
                    JButton(
                        stringResource(R.string.chat_agent_share_more),
                        model::moreCatalog,
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        enabled = !model.busy && !model.loadingMoreCatalog,
                        loading = model.loadingMoreCatalog,
                    )
                }
            }
        }
        if (!catalog.complete) {
            Text(stringResource(R.string.chat_agent_share_coverage), style = PersonaTheme.type.caption, color = palette.cautionText)
        }
        ShareOmissionLine(catalog.omissions, catalog.omissionCounts, showTools = model.showTools)
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ShareOptionsSection(model: AgentShareModel) {
    val palette = PersonaTheme.palette
    val editing = model.editing
    val blocked = model.busy || (editing && !model.editable)
    val removing = model.removed.isNotEmpty()
    val futureUnavailable = if (!editing || model.replacing) model.catalog?.canIncludeFuture != true else !model.canWiden
    var settingsExpanded by remember { mutableStateOf(false) }

    val expirySummary = if (editing) {
        when (val choice = model.expiry) {
            ShareExpiryChoice.Keep -> stringResource(R.string.chat_agent_share_expires_on, formatShareTime(model.target?.expiresAt.orEmpty()))
            is ShareExpiryChoice.Days -> formatExpiresIn(choice.days)
        }
    } else {
        formatExpiresIn(model.days)
    }
    val openAtSummary = stringResource(
        if (model.openAt == ShareOpenAt.Latest) R.string.chat_agent_share_opens_latest
        else R.string.chat_agent_share_opens_start,
    )
    val summary = "$expirySummary · $openAtSummary"

    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JSwitchRow(
            stringResource(R.string.chat_agent_share_tools),
            model.showTools,
            model::toggleTools,
            Modifier.testTag("agent-share-tools-switch"),
            subtitle = stringResource(
                if (model.targetKind == ShareTargetKind.Assistant) R.string.chat_agent_share_tools_help_conversation
                else R.string.chat_agent_share_tools_help,
            ),
            subtitleLines = Int.MAX_VALUE,
            enabled = !blocked && (model.showTools || !editing || (model.canWiden && !removing)),
        )
        JSwitchRow(
            stringResource(R.string.chat_agent_share_future),
            model.includeFuture,
            model::toggleFuture,
            Modifier.testTag("agent-share-future-switch"),
            subtitle = stringResource(R.string.chat_agent_share_future_help),
            subtitleLines = Int.MAX_VALUE,
            enabled = !blocked && (model.includeFuture || (!futureUnavailable && !removing)),
        )

        ShareFoldHeader(
            title = stringResource(R.string.chat_agent_share_link_settings),
            subtitle = summary,
            expanded = settingsExpanded,
            onToggle = { settingsExpanded = !settingsExpanded },
            modifier = Modifier.testTag("agent-share-link-settings"),
        )
        if (settingsExpanded) {
            Column(
                Modifier.fillMaxWidth().padding(top = Tokens.Space.xs).testTag("agent-share-link-settings-body"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(stringResource(R.string.chat_agent_share_expires), style = PersonaTheme.type.label, color = palette.ink2)
                    FlowRow(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        if (editing) {
                            val choices: List<ShareExpiryChoice> = listOf(ShareExpiryChoice.Keep) + SHARE_EXPIRY_DAYS.map(ShareExpiryChoice::Days)
                            choices.forEach { choice ->
                                val label = when (choice) {
                                    ShareExpiryChoice.Keep -> stringResource(R.string.chat_agent_share_keep_expiry)
                                    is ShareExpiryChoice.Days -> formatDaysOption(choice.days)
                                }
                                val selected = model.expiry == choice
                                val allowed = model.expiryAllowed(choice)
                                JButton(
                                    label,
                                    { model.selectExpiry(choice) },
                                    Modifier.testTag(
                                        if (choice is ShareExpiryChoice.Keep) "agent-share-expiry-keep"
                                        else "agent-share-expiry-${(choice as ShareExpiryChoice.Days).days}",
                                    ),
                                    kind = if (selected) JButtonKind.Primary else JButtonKind.Secondary,
                                    size = JButtonSize.Small,
                                    enabled = !blocked && allowed,
                                )
                            }
                        } else {
                            SHARE_EXPIRY_DAYS.forEach { d ->
                                JButton(
                                    formatDaysOption(d),
                                    { model.selectDays(d) },
                                    Modifier.testTag("agent-share-expiry-$d"),
                                    kind = if (model.days == d) JButtonKind.Primary else JButtonKind.Secondary,
                                    size = JButtonSize.Small,
                                    enabled = !blocked,
                                )
                            }
                        }
                    }
                    Text(stringResource(R.string.chat_agent_share_cap), style = PersonaTheme.type.caption, color = palette.ink3)
                }

                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(stringResource(R.string.chat_agent_share_open_at), style = PersonaTheme.type.label, color = palette.ink2)
                    val openOptions = listOf(
                        JSegment(stringResource(R.string.chat_agent_share_open_at_start)),
                        JSegment(stringResource(R.string.chat_agent_share_open_at_latest)),
                    )
                    JSegmented(
                        options = openOptions,
                        selected = if (model.openAt == ShareOpenAt.Latest) 1 else 0,
                        onSelect = { idx -> if (!blocked) model.selectOpenAt(if (idx == 1) ShareOpenAt.Latest else ShareOpenAt.Start) },
                        modifier = Modifier.testTag("agent-share-open-at"),
                        compact = true,
                    )
                }
            }
        }
    }
}

@Composable
private fun ShareSheetFooter(
    model: AgentShareModel,
    previewOpen: Boolean,
    onPreview: () -> Unit,
    onSave: () -> Unit,
    onDone: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val formVisible = model.showForm || model.editing
    if (!formVisible) {
        JButton(
            stringResource(R.string.chat_agent_share_done),
            onDone,
            Modifier.fillMaxWidth().testTag("agent-share-done"),
            kind = JButtonKind.Secondary,
            enabled = !model.busy,
        )
        return
    }
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        val blocker = model.blocker
        if (blocker != null) {
            Text(
                stringResource(blockerTextRes(blocker)),
                Modifier.testTag("agent-share-blocker"),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
        } else if (model.requiresTransportAck) {
            JInlineStatus(
                text = model.effectiveTransportWarning ?: stringResource(R.string.chat_agent_share_transport_warning),
                modifier = Modifier.fillMaxWidth().testTag("agent-share-http-warning"),
                tone = InlineTone.Caution,
                icon = PersonaIcons.error,
            )
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            JButton(
                stringResource(R.string.chat_agent_share_preview),
                onPreview,
                Modifier.weight(1f).testTag("agent-share-preview"),
                kind = JButtonKind.Secondary,
                enabled = model.canPreview,
                loading = model.busy && previewOpen,
            )
            JButton(
                stringResource(if (model.editing) R.string.chat_agent_share_save else R.string.chat_agent_share_create),
                onSave,
                Modifier.weight(1f).testTag("agent-share-submit"),
                enabled = model.canSave,
                loading = model.busy && !previewOpen,
            )
        }
        if (model.editing || (model.showForm && model.creating)) {
            JButton(
                stringResource(R.string.chat_agent_share_cancel),
                { if (model.editing) model.closeEdit() else model.cancelNewLink() },
                Modifier.fillMaxWidth().testTag("agent-share-cancel"),
                kind = JButtonKind.Quiet,
                enabled = !model.busy,
            )
        }
    }
}

@Composable
private fun ShareFoldHeader(
    title: String,
    subtitle: String?,
    expanded: Boolean,
    onToggle: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    Row(
        modifier
            .fillMaxWidth()
            .heightIn(min = Tokens.MinTouch.android)
            .clip(PersonaTheme.shapes.controlShape)
            .clickable(role = Role.Button, onClick = onToggle)
            .padding(vertical = Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JIcon(
            if (expanded) PersonaIcons.expand else PersonaIcons.disclosure,
            null,
            size = Tokens.Size.iconS,
            tint = palette.ink3,
            decorative = true,
        )
        Column(Modifier.weight(1f)) {
            Text(title, style = PersonaTheme.type.bodyStrong, color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (!subtitle.isNullOrBlank()) {
                Text(subtitle, style = PersonaTheme.type.caption, color = palette.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

@Composable
private fun ShareMessageSnippet(
    message: ShareMessage,
    targetKind: ShareTargetKind,
    assistantName: String?,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(modifier.fillMaxWidth().testTag("agent-share-snippet"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
        Text(
            shareSpeakerLabel(targetKind, message.role, assistantName),
            Modifier.testTag("agent-share-speaker"),
            style = type.labelSmall,
            color = palette.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        if (message.role == "user") {
            // Owner's own messages stay plain text as typed, never rewriting characters.
            Text(
                message.text,
                Modifier.testTag("agent-share-snippet-plain"),
                style = type.callout,
                color = palette.ink,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )
        } else {
            val formatted = remember(message.text) { SharePreviewMarkdown.format(message.text) }
            val annotated = remember(formatted, palette, type) {
                SharePreviewMarkdown.toAnnotatedString(formatted, palette, type)
            }
            Text(
                annotated,
                Modifier.testTag("agent-share-snippet-markdown"),
                style = type.callout,
                color = palette.ink,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
private fun ShareMessageChoiceRow(
    message: ShareMessage,
    targetKind: ShareTargetKind,
    assistantName: String?,
    radio: Boolean,
    checked: Boolean,
    enabled: Boolean,
    onClick: () -> Unit,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = Tokens.MinTouch.android)
            .clip(PersonaTheme.shapes.controlShape)
            .clickable(enabled = enabled, role = if (radio) Role.RadioButton else Role.Checkbox, onClick = onClick)
            .padding(vertical = Tokens.Space.xs, horizontal = Tokens.Space.xs),
        verticalAlignment = Alignment.Top,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (radio) JRadio(checked, null, enabled = enabled) else JCheckbox(checked, null, enabled = enabled)
        ShareMessageSnippet(
            message = message,
            targetKind = targetKind,
            assistantName = assistantName,
            modifier = Modifier.weight(1f),
        )
    }
}

@Composable
private fun ShareFullPreviewOverlay(
    model: AgentShareModel,
    onClose: () -> Unit,
    onSave: () -> Unit,
) {
    val preview = model.preview ?: return
    val previewEmpty = preview.canCreate == false || preview.reason == "empty_after_filter"
    JFullScreen(onDismiss = onClose) {
        JPage(title = stringResource(R.string.chat_agent_share_preview_title), onBack = onClose) { padding ->
            LazyColumn(
                Modifier.fillMaxSize().padding(horizontal = Tokens.Space.l).testTag("agent-share-full-preview"),
                contentPadding = padding,
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                if (preview.automatedSummaryWarning) {
                    item {
                        JNotice(stringResource(R.string.chat_agent_share_automated_summary_warning), status = Status.NeedsYou, icon = PersonaIcons.error)
                    }
                }
                if (previewEmpty) {
                    item {
                        JCard(Modifier.fillMaxWidth(), padding = Tokens.Space.m) {
                            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                                Text(stringResource(R.string.chat_agent_share_need_empty), style = PersonaTheme.type.headline, color = PersonaTheme.palette.ink)
                                Text(stringResource(R.string.chat_agent_share_need_empty_body), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
                                ShareOmissionLine(preview.omissions, preview.omissionCounts, showTools = false)
                            }
                        }
                    }
                } else {
                    item {
                        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                            Text(stringResource(R.string.chat_agent_share_preview_note), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
                            Text(
                                pluralStringResource(R.plurals.chat_agent_share_selected_now, preview.selectedCount, preview.selectedCount),
                                style = PersonaTheme.type.caption,
                                color = PersonaTheme.palette.ink3,
                            )
                        }
                    }
                    if (preview.nextCursor != null) {
                        item {
                            JButton(
                                stringResource(if (model.loadingOlderPreview) R.string.chat_agent_share_loading_older else R.string.chat_agent_share_load_older),
                                model::morePreview,
                                Modifier.fillMaxWidth(),
                                kind = JButtonKind.Secondary,
                                enabled = !model.busy && !model.loadingOlderPreview,
                                loading = model.loadingOlderPreview,
                            )
                        }
                    }
                    items(model.previewMessages, key = { it.messageId }) { message ->
                        ShareFullPreviewMessage(
                            message = message,
                            targetKind = model.previewTargetKind,
                            assistantName = preview.agentLabel,
                        )
                    }
                }
                item {
                    Row(Modifier.fillMaxWidth().padding(bottom = Tokens.Space.l), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        JButton(
                            stringResource(R.string.chat_agent_share_close_preview),
                            onClose,
                            Modifier.weight(1f),
                            kind = JButtonKind.Secondary,
                            enabled = !model.busy,
                        )
                        JButton(
                            stringResource(if (model.editing) R.string.chat_agent_share_save else R.string.chat_agent_share_create),
                            onSave,
                            Modifier.weight(1f),
                            enabled = model.canSave,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun ShareFullPreviewMessage(
    message: ShareMessage,
    targetKind: ShareTargetKind,
    assistantName: String?,
) {
    var expanded by remember(message.messageId) { mutableStateOf(false) }
    val palette = PersonaTheme.palette
    JCard(Modifier.fillMaxWidth(), padding = Tokens.Space.m) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(
                shareSpeakerLabel(targetKind, message.role, assistantName),
                Modifier.testTag("agent-share-speaker"),
                style = PersonaTheme.type.label,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (message.role == "user") {
                Text(message.text, style = PersonaTheme.type.body, color = palette.ink)
            } else {
                DocumentMarkdown(
                    text = message.text,
                    id = "share-preview-${message.messageId}",
                    bodyStyle = PersonaTheme.type.body,
                    color = palette.ink,
                )
            }
            if (!message.execution.isNullOrEmpty()) {
                ShareFoldHeader(
                    title = stringResource(R.string.chat_agent_share_work),
                    subtitle = null,
                    expanded = expanded,
                    onToggle = { expanded = !expanded },
                )
                if (expanded) {
                    message.execution.orEmpty().forEachIndexed { index, execution ->
                        when (execution) {
                            is ShareExecution.Text -> DocumentMarkdown(
                                text = execution.text,
                                id = "share-exec-${message.messageId}-$index",
                                bodyStyle = PersonaTheme.type.callout,
                                color = palette.ink2,
                            )
                            is ShareExecution.Agent -> Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                                Text(stringResource(R.string.chat_agent_share_agent_work), style = PersonaTheme.type.label, color = palette.ink)
                                DocumentMarkdown(
                                    text = execution.text,
                                    id = "share-exec-agent-${message.messageId}-$index",
                                    bodyStyle = PersonaTheme.type.callout,
                                    color = palette.ink2,
                                )
                            }
                            is ShareExecution.Tool -> Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                                Text(execution.name, style = PersonaTheme.type.bodyStrong, color = palette.ink)
                                Text(stringResource(R.string.chat_agent_share_arguments), style = PersonaTheme.type.caption, color = palette.ink3)
                                JCodeBlock(execution.arguments, small = true)
                                val nonEmpty = execution.results.filter { it.text.isNotBlank() }
                                if (nonEmpty.isNotEmpty()) {
                                    Text(stringResource(R.string.chat_agent_share_results), style = PersonaTheme.type.caption, color = palette.ink3)
                                    nonEmpty.forEach { result -> JCodeBlock(result.text, small = true) }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ShareOmissionLine(omissions: List<String>, counts: Map<String, Int>, showTools: Boolean) {
    val filtered = omissions.distinct().filterNot { showTools && it == "tool_output" }
    if (filtered.isEmpty()) return
    val labels = filtered.map { code ->
        val base = omissionReason(code)
        val n = counts[code]
        if (n != null && n > 0) stringResource(R.string.chat_agent_share_omission_item_count, base, n) else base
    }
    Text(
        stringResource(R.string.chat_agent_share_not_included, labels.joinToString(", ")),
        style = PersonaTheme.type.caption,
        color = PersonaTheme.palette.ink3,
    )
}

/**
 * Resolves the visible speaker label for a shared message across recent messages, picker rows,
 * full preview, and sealed share edit lists (#27437, matching #27354 / #27744 / #30724):
 * - Owner messages always show the localized user label ("You").
 * - Agent sessions keep the generic Agent role word regardless of any runtime label.
 * - Assistant conversations show the frozen snapshot `agent_label`, falling back to untranslated "Persona".
 */
internal fun resolveShareSpeakerLabel(
    targetKind: ShareTargetKind,
    role: String,
    assistantName: String?,
    userLabel: String,
    agentLabel: String,
    brandLabel: String,
): String = when {
    role == "user" -> userLabel
    targetKind != ShareTargetKind.Assistant -> agentLabel
    else -> assistantName?.trim()?.takeIf { it.isNotEmpty() } ?: brandLabel
}

@Composable
private fun shareSpeakerLabel(targetKind: ShareTargetKind, role: String, assistantName: String?): String =
    resolveShareSpeakerLabel(
        targetKind = targetKind,
        role = role,
        assistantName = assistantName,
        userLabel = stringResource(R.string.chat_agent_share_user),
        agentLabel = stringResource(R.string.chat_agent_share_assistant),
        brandLabel = stringResource(R.string.chat_agent_share_brand),
    )

@Composable
private fun formatShareTime(raw: String): String {
    val instant = runCatching { Instant.parse(raw) }.getOrNull() ?: return "—"
    return LocalizedFormats.format(instant, LocalizedFormats.DATE_TIME, currentLocale)
}

@Composable
private fun formatShareTimeRange(first: String?, last: String?): String {
    val t1 = first?.let { runCatching { Instant.parse(it) }.getOrNull() }
    val t2 = last?.let { runCatching { Instant.parse(it) }.getOrNull() }
    if (t1 == null && t2 == null) return ""
    if (t1 == null || t2 == null) return LocalizedFormats.format(t1 ?: t2!!, LocalizedFormats.DATE_TIME, currentLocale)
    val zone = ZoneId.systemDefault()
    val d1 = t1.atZone(zone).toLocalDate()
    val d2 = t2.atZone(zone).toLocalDate()
    val locale = currentLocale
    return if (d1 == d2) {
        val start = LocalizedFormats.format(t1, LocalizedFormats.DATE_TIME, locale)
        val end = LocalizedFormats.format(t2, LocalizedFormats.TIME, locale)
        if (start.endsWith(end)) start else stringResource(R.string.chat_agent_share_time_range, start, end)
    } else {
        val start = LocalizedFormats.format(t1, LocalizedFormats.MONTH_DAY, locale)
        val end = LocalizedFormats.format(t2, LocalizedFormats.MONTH_DAY, locale)
        if (start == end) start else stringResource(R.string.chat_agent_share_time_range, start, end)
    }
}

@Composable
private fun formatDaysOption(days: Int): String =
    if (days == 1) stringResource(R.string.chat_agent_share_day)
    else stringResource(R.string.chat_agent_share_days, days)

@Composable
private fun formatExpiresIn(days: Int): String =
    if (days == 1) stringResource(R.string.chat_agent_share_expires_in_day)
    else stringResource(R.string.chat_agent_share_expires_in, days)

@Composable
private fun pauseReasonHelp(reason: String?): String = stringResource(when (reason) {
    "conversation_cleared" -> R.string.chat_agent_share_paused_cleared
    "conversation_archived" -> R.string.chat_agent_share_paused_archived
    "source_changed" -> R.string.chat_agent_share_paused_source_changed
    else -> R.string.chat_agent_share_paused_help
})

private fun unsupportedReasonRes(reason: String?): Int = when (reason) {
    "source_limit" -> R.string.chat_agent_share_source_limit
    "conversation_cleared" -> R.string.chat_agent_share_conversation_cleared
    "conversation_archived" -> R.string.chat_agent_share_conversation_archived
    else -> R.string.chat_agent_share_source
}

private fun blockerTextRes(blocker: ShareBlocker): Int = when (blocker) {
    ShareBlocker.Incomplete -> R.string.chat_agent_share_blocker_incomplete
    ShareBlocker.Stale -> R.string.chat_agent_share_blocker_stale
    ShareBlocker.Unselected -> R.string.chat_agent_share_blocker_unselected
    ShareBlocker.PickFrom -> R.string.chat_agent_share_blocker_pick_from
    ShareBlocker.Unchanged -> R.string.chat_agent_share_blocker_unchanged
    ShareBlocker.CannotWiden -> R.string.chat_agent_share_blocker_cannot_widen
    ShareBlocker.Empty -> R.string.chat_agent_share_blocker_empty
}

@Composable
private fun omissionReason(code: String): String = stringResource(when (code) {
    "unknown_provenance" -> R.string.chat_agent_share_omission_unknown_provenance
    "unfinished_turn" -> R.string.chat_agent_share_omission_unfinished_turn
    "unassociated_execution" -> R.string.chat_agent_share_omission_unassociated_execution
    "component_incomplete" -> R.string.chat_agent_share_omission_component_incomplete
    "component_limit" -> R.string.chat_agent_share_omission_component_limit
    "unsupported_content" -> R.string.chat_agent_share_omission_unsupported_content
    "context_snapshot" -> R.string.chat_agent_share_omission_context_snapshot
    "forwarded_content" -> R.string.chat_agent_share_omission_forwarded_content
    "relayed_turn" -> R.string.chat_agent_share_omission_relayed_turn
    "tool_output" -> R.string.chat_agent_share_omission_tool_output
    "unattended_turn" -> R.string.chat_agent_share_omission_unattended_turn
    "compaction_summary" -> R.string.chat_agent_share_omission_compaction_summary
    "card_or_approval" -> R.string.chat_agent_share_omission_card_or_approval
    "delegation_brief" -> R.string.chat_agent_share_omission_delegation_brief
    "incomplete_or_unclosed" -> R.string.chat_agent_share_omission_incomplete_or_unclosed
    else -> R.string.chat_agent_share_omission_other
})
