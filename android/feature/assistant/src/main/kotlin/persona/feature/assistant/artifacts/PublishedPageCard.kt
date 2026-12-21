package persona.feature.assistant.artifacts

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import persona.core.moduleapi.SecondaryPlacementActions
import persona.core.moduleapi.SecondaryAction.PageData
import persona.core.moduleapi.SecondaryAction.PageDelete
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.contracts.Artifact
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JIcon
import persona.core.designsystem.JNotice
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.artifacts.ArtifactEffectiveStatus
import persona.core.domain.artifacts.effectiveStatusOf
import persona.core.domain.artifacts.formatArtifactBytes
import persona.feature.chat.ArtifactNetworkTag
import persona.feature.chat.ArtifactOriginLine
import persona.feature.chat.formatArtifactTimestamp
import persona.core.designsystem.R as DesignR

/** Actions dispatched from one [PublishedPageCard]. */
data class PublishedPageCardActions(
    val onOpenPage: (Artifact) -> Unit,
    val onCopyLink: (Artifact) -> Unit,
    val onShareLink: (Artifact) -> Unit,
    val onOpenPreview: (Artifact) -> Unit,
    val onOpenData: (Artifact) -> Unit = {},
    val onUploadNewVersion: (Artifact) -> Unit = {},
    val onExtendExpiry: (Artifact) -> Unit,
    val onDisableAutoUpdate: (Artifact) -> Unit,
    val onOpenVersions: (Artifact) -> Unit,
    val onRevoke: (Artifact) -> Unit,
    val onRepublish: (Artifact) -> Unit,
    val onPermanentDelete: (Artifact) -> Unit = {},
    val onCopyUrl: (String) -> Unit,
    val onShareUrl: (String, String) -> Unit,
)

/**
 * Card representing one published page on [PublishedPagesScreen].
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PublishedPageCard(
    artifact: Artifact,
    busy: Boolean,
    republishedUrl: String?,
    actions: PublishedPageCardActions,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val status = effectiveStatusOf(artifact)
    val isActive = status == ArtifactEffectiveStatus.Active
    val isRevoked = status == ArtifactEffectiveStatus.Revoked ||
        status == ArtifactEffectiveStatus.ForcedOffline ||
        status == ArtifactEffectiveStatus.RevokedByAssistant

    JCard(
        modifier = modifier.testTag("published-page-card-${artifact.artifactId}"),
        padding = Tokens.Space.m,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = artifact.title.ifBlank { stringResource(DesignR.string.designsystem_web_publishing_untitled_page) },
                    style = PersonaTheme.type.headline,
                    color = palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    PublishedStatusTag(status)
                    JTag(
                        text = stringResource(DesignR.string.designsystem_web_publishing_version_number, artifact.currentVersion),
                        tone = Tone.Neutral,
                    )
                    ArtifactNetworkTag(artifact.networkLevel)
                    if (artifact.allowDownloads) {
                        JTag(
                            text = stringResource(DesignR.string.designsystem_web_publishing_downloads_on),
                            tone = Tone.Caution,
                        )
                    }
                    if (isActive && artifact.autoUpdateEnabled) {
                        JTag(
                            text = stringResource(DesignR.string.designsystem_web_publishing_auto_update_on_badge),
                            tone = Tone.Positive,
                        )
                    }
                    if (artifact.ownerStateLocked) {
                        JTag(
                            text = stringResource(DesignR.string.designsystem_web_publishing_state_locked_badge),
                            tone = Tone.Caution,
                            modifier = Modifier.testTag("artifact-state-locked-${artifact.artifactId}"),
                        )
                    }
                }
            }

            artifact.summary?.takeIf(String::isNotBlank)?.let { summary ->
                Text(
                    text = summary,
                    style = PersonaTheme.type.callout,
                    color = palette.ink2,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
            }

            ArtifactOriginLine(
                sourceKind = artifact.sourceKind,
                sessionTitle = artifact.sourceSessionTitle,
                machineName = artifact.sourceMachineName,
                todoTitle = artifact.sourceTodoTitle,
                isDraft = false,
            )

            PublishedPageStatsLine(artifact)

            if (artifact.revokedByKind == "admin" && !artifact.revokedReason.isNullOrBlank()) {
                JNotice(
                    text = stringResource(
                        DesignR.string.designsystem_web_publishing_admin_revoke_reason,
                        artifact.revokedReason!!,
                    ),
                    status = Status.Offline,
                    icon = PersonaIcons.error,
                )
            }

            if (!republishedUrl.isNullOrBlank() && isActive) {
                RepublishedLinkBanner(
                    title = artifact.title,
                    url = republishedUrl,
                    onCopy = { actions.onCopyUrl(republishedUrl) },
                    onShare = { actions.onShareUrl(republishedUrl, artifact.title) },
                )
            }

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                if (isActive) {
                    JButton(
                        text = stringResource(DesignR.string.designsystem_web_publishing_open_page),
                        onClick = { actions.onOpenPage(artifact) },
                        modifier = Modifier.testTag("artifact-open-${artifact.artifactId}"),
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.openExternal,
                        enabled = !busy,
                    )
                    JButton(
                        text = stringResource(DesignR.string.designsystem_web_publishing_copy_link),
                        onClick = { actions.onCopyLink(artifact) },
                        modifier = Modifier.testTag("artifact-copy-${artifact.artifactId}"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.copy,
                        enabled = !busy,
                    )
                    JButton(
                        text = stringResource(DesignR.string.designsystem_web_publishing_share_link),
                        onClick = { actions.onShareLink(artifact) },
                        modifier = Modifier.testTag("artifact-share-${artifact.artifactId}"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.share,
                        enabled = !busy,
                    )
                }

                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_preview_action),
                    onClick = { actions.onOpenPreview(artifact) },
                    modifier = Modifier.testTag("artifact-preview-${artifact.artifactId}"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.view,
                    enabled = !busy,
                )

                if (isActive) {
                    JButton(
                        text = stringResource(DesignR.string.designsystem_web_publishing_upload_new_version_action),
                        onClick = { actions.onUploadNewVersion(artifact) },
                        modifier = Modifier.testTag("artifact-upload-new-version-${artifact.artifactId}"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.submit,
                        enabled = !busy,
                    )
                    JButton(
                        text = stringResource(DesignR.string.designsystem_web_publishing_extend_action),
                        onClick = { actions.onExtendExpiry(artifact) },
                        modifier = Modifier.testTag("artifact-extend-${artifact.artifactId}"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.time,
                        enabled = !busy,
                    )
                    if (artifact.autoUpdateEnabled) {
                        JButton(
                            text = stringResource(DesignR.string.designsystem_web_publishing_disable_auto_update),
                            onClick = { actions.onDisableAutoUpdate(artifact) },
                            modifier = Modifier.testTag("artifact-auto-off-${artifact.artifactId}"),
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            enabled = !busy,
                        )
                    }
                }

                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_versions_action),
                    onClick = { actions.onOpenVersions(artifact) },
                    modifier = Modifier.testTag("artifact-versions-${artifact.artifactId}"),
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.recent,
                    enabled = !busy,
                )

                if (isActive) {
                    JButton(
                        text = stringResource(DesignR.string.designsystem_web_publishing_revoke_action),
                        onClick = { actions.onRevoke(artifact) },
                        modifier = Modifier.testTag("artifact-revoke-${artifact.artifactId}"),
                        kind = JButtonKind.Destructive,
                        size = JButtonSize.Small,
                        enabled = !busy,
                    )
                } else {
                    JButton(
                        text = stringResource(DesignR.string.designsystem_web_publishing_republish_action),
                        onClick = { actions.onRepublish(artifact) },
                        modifier = Modifier.testTag("artifact-republish-${artifact.artifactId}"),
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.retry,
                        enabled = !busy,
                    )
                }
                val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.PublishedCard)
                val shortcuts = if (isRevoked) listOf(PageData, PageDelete) else listOf(PageData)
                SecondaryPlacementActions(placement, shortcuts, Modifier.testTag("artifact-more-${artifact.artifactId}"), enabled = !busy) { key, dismiss ->
                    when (key) {
                        PageData -> {
                            val onOpenData = {
                                dismiss()
                                actions.onOpenData(artifact)
                            }
                            val label = if (artifact.stateKeyCount > 0) {
                                stringResource(DesignR.string.designsystem_web_publishing_data_action_count, artifact.stateKeyCount)
                            } else {
                                stringResource(DesignR.string.designsystem_web_publishing_data_action)
                            }
                            JButton(
                                text = label,
                                onClick = onOpenData,
                                modifier = Modifier.testTag("artifact-data-${artifact.artifactId}"),
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Small,
                                icon = PersonaIcons.space,
                                enabled = !busy,
                            )
                        }
                        PageDelete -> {
                            val onPermanentDelete = {
                                dismiss()
                                actions.onPermanentDelete(artifact)
                            }
                            JButton(
                                text = stringResource(DesignR.string.designsystem_web_publishing_permanent_delete_action),
                                onClick = onPermanentDelete,
                                modifier = Modifier.testTag("artifact-permanent-delete-${artifact.artifactId}"),
                                kind = JButtonKind.Destructive,
                                size = JButtonSize.Small,
                                icon = PersonaIcons.delete,
                                enabled = !busy,
                            )
                        }
                        else -> Unit
                    }
                }
            }
        }
    }
}

@Composable
private fun PublishedStatusTag(status: ArtifactEffectiveStatus) {
    val (labelRes, tone) = when (status) {
        ArtifactEffectiveStatus.Active -> DesignR.string.designsystem_web_publishing_status_active to Tone.Positive
        ArtifactEffectiveStatus.Expired -> DesignR.string.designsystem_web_publishing_status_expired to Tone.Caution
        ArtifactEffectiveStatus.ForcedOffline -> DesignR.string.designsystem_web_publishing_status_forced_offline to Tone.Danger
        ArtifactEffectiveStatus.RevokedByAssistant -> DesignR.string.designsystem_web_publishing_status_revoked_assistant to Tone.Danger
        ArtifactEffectiveStatus.Revoked -> DesignR.string.designsystem_web_publishing_status_revoked to Tone.Danger
    }
    JTag(text = stringResource(labelRes), tone = tone)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PublishedPageStatsLine(artifact: Artifact) {
    val palette = PersonaTheme.palette
    val filesText = pluralStringResource(
        DesignR.plurals.designsystem_web_publishing_files_and_size,
        artifact.fileCount,
        artifact.fileCount,
        formatArtifactBytes(artifact.totalBytes),
    )
    val viewsCount = artifact.viewCount.coerceAtMost(Int.MAX_VALUE.toLong()).toInt()
    val viewsText = pluralStringResource(
        DesignR.plurals.designsystem_web_publishing_views_count,
        viewsCount,
        viewsCount,
    )
    val expiryText = if (!artifact.expiresAt.isNullOrBlank()) {
        stringResource(DesignR.string.designsystem_web_publishing_expires_at, formatArtifactTimestamp(artifact.expiresAt!!))
    } else {
        stringResource(DesignR.string.designsystem_web_publishing_expiry_long_term)
    }
    val dataSummaryText = if (artifact.stateKeyCount > 0 || artifact.stateBytes > 0L) {
        pluralStringResource(
            DesignR.plurals.designsystem_web_publishing_card_data_summary,
            artifact.stateKeyCount,
            formatArtifactBytes(artifact.stateBytes),
            artifact.stateKeyCount,
        )
    } else {
        stringResource(DesignR.string.designsystem_web_publishing_card_data_empty)
    }
    FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        Text(filesText, style = PersonaTheme.type.caption, color = palette.ink3)
        Text(viewsText, style = PersonaTheme.type.caption, color = palette.ink3)
        Text(expiryText, style = PersonaTheme.type.caption, color = palette.ink3)
        Text(
            text = dataSummaryText,
            style = PersonaTheme.type.caption,
            color = if (artifact.stateKeyCount > 0 || artifact.stateBytes > 0L) palette.ink2 else palette.ink3,
            modifier = Modifier.testTag("artifact-data-summary-${artifact.artifactId}"),
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun RepublishedLinkBanner(
    title: String,
    url: String,
    onCopy: () -> Unit,
    onShare: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.sunken)
            .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.controlShape)
            .padding(Tokens.Space.m),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JIcon(PersonaIcons.success, null, size = Tokens.Size.markS, tint = palette.positive)
            Text(
                text = stringResource(DesignR.string.designsystem_web_publishing_republished_new_link),
                style = PersonaTheme.type.caption,
                color = palette.positive,
            )
        }
        Text(
            text = url,
            style = PersonaTheme.type.code,
            color = palette.ink,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_copy_link),
                onClick = onCopy,
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.copy,
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_share_link),
                onClick = onShare,
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.share,
            )
        }
    }
}
