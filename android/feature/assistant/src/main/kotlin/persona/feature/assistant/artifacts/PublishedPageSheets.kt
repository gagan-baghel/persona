package persona.feature.assistant.artifacts

import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import java.io.ByteArrayOutputStream
import java.io.InputStream
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.contracts.ARTIFACT_EXPIRY_CHOICES
import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactConfig
import persona.core.contracts.ArtifactDraftDetailResponse
import persona.core.contracts.ArtifactNetworkLevel
import persona.core.contracts.ArtifactSourceKind
import persona.core.contracts.ArtifactVersion
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.artifacts.ArtifactOriginSecurity
import persona.core.domain.artifacts.DraftPublishOutcome
import persona.core.domain.artifacts.defaultTitleFromFileName
import persona.core.domain.artifacts.formatArtifactBytes
import persona.core.domain.artifacts.inferUploadContentType
import persona.core.domain.artifacts.isOnline
import persona.core.domain.artifacts.normalizeDraftExpiryChoice
import persona.core.domain.artifacts.normalizeExpiryDays
import persona.core.domain.artifacts.normalizeNetworkLevel
import persona.feature.chat.ArtifactAutoUpdateOptInRow
import persona.feature.chat.ArtifactDraftMetadataRow
import persona.feature.chat.ArtifactExpirySelector
import persona.feature.chat.ArtifactOriginLine
import persona.feature.chat.ArtifactPreviewFrame
import persona.feature.chat.ArtifactPreviewState
import persona.feature.chat.ArtifactWarningsBox
import persona.feature.chat.artifactApiErrorMessage
import persona.feature.chat.artifactExpiryLabel
import persona.feature.chat.artifactNetworkHint
import persona.feature.chat.artifactNetworkLabel
import persona.feature.chat.formatArtifactTimestamp
import persona.core.designsystem.R as DesignR

internal const val DEFAULT_MAX_UPLOAD_BYTES = 20L * 1024L * 1024L
internal const val HARD_MAX_UPLOAD_BYTES = 50L * 1024L * 1024L

internal fun effectiveUploadLimitBytes(config: ArtifactConfig): Long {
    val serverLimit = config.limits.maxSiteBytes
    return if (serverLimit > 0L) minOf(serverLimit, HARD_MAX_UPLOAD_BYTES) else DEFAULT_MAX_UPLOAD_BYTES
}

internal fun readBoundedBytes(input: InputStream, maxBytes: Long): ByteArray? {
    if (maxBytes <= 0L) return null
    val output = ByteArrayOutputStream()
    val buffer = ByteArray(8 * 1024)
    var total = 0L
    while (true) {
        val read = input.read(buffer)
        if (read < 0) break
        if (read == 0) continue
        total += read
        if (total > maxBytes) return null
        output.write(buffer, 0, read)
    }
    return output.toByteArray()
}

private sealed interface PickedUploadOutcome {
    data class Ok(val file: PickedUploadFile) : PickedUploadOutcome
    data object InvalidType : PickedUploadOutcome
    data class TooLarge(val maxBytes: Long) : PickedUploadOutcome
}

private val UploadNetworkOptions = listOf(
    ArtifactNetworkLevel.Offline,
    ArtifactNetworkLevel.Standard,
    ArtifactNetworkLevel.Open,
)

internal data class PickedUploadFile(
    val displayName: String,
    val contentType: String,
    val bytes: ByteArray,
)

internal enum class UploadSheetStep {
    Form,
    Preview,
    Published,
}

@Composable
internal fun RevokeArtifactDialog(
    artifact: Artifact,
    busy: Boolean,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(DesignR.string.designsystem_web_publishing_revoke_confirm_title),
        text = stringResource(DesignR.string.designsystem_web_publishing_revoke_confirm_body, artifact.title),
        confirm = stringResource(DesignR.string.designsystem_web_publishing_confirm_revoke) to onConfirm,
        dismiss = stringResource(DesignR.string.designsystem_web_publishing_cancel) to onDismiss,
        destructive = true,
        confirmLoading = busy,
    )
}

@Composable
internal fun SignOutAllPagesDialog(
    busy: Boolean,
    error: String?,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    JDialog(
        onDismiss = { if (!busy) onDismiss() },
        title = stringResource(DesignR.string.designsystem_web_publishing_sign_out_all_pages_dialog_title),
        text = stringResource(DesignR.string.designsystem_web_publishing_sign_out_all_pages_dialog_body),
        confirm = stringResource(DesignR.string.designsystem_web_publishing_sign_out_all_pages_confirm) to onConfirm,
        dismiss = stringResource(DesignR.string.designsystem_web_publishing_cancel) to {
            if (!busy) onDismiss()
        },
        destructive = true,
        confirmLoading = busy,
        content = if (!error.isNullOrBlank()) {
            {
                JNotice(
                    text = error,
                    status = Status.Offline,
                    icon = PersonaIcons.error,
                    modifier = Modifier.testTag("sign-out-all-error"),
                )
            }
        } else {
            null
        },
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PermanentDeleteArtifactDialog(
    artifact: Artifact,
    deleteBusy: Boolean,
    exportBusy: Boolean,
    exported: Boolean,
    error: String?,
    onExportFirst: () -> Unit,
    onConfirmDelete: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val hasSavedData = artifact.stateKeyCount > 0 || artifact.stateBytes > 0L
    val busy = deleteBusy || exportBusy
    val titleDisplay = artifact.title.ifBlank {
        stringResource(DesignR.string.designsystem_web_publishing_untitled_page)
    }

    JDialog(
        onDismiss = { if (!busy) onDismiss() },
        title = stringResource(DesignR.string.designsystem_web_publishing_permanent_delete_dialog_title),
        text = stringResource(DesignR.string.designsystem_web_publishing_permanent_delete_dialog_body, titleDisplay),
        confirm = stringResource(DesignR.string.designsystem_web_publishing_permanent_delete_confirm) to onConfirmDelete,
        dismiss = stringResource(DesignR.string.designsystem_web_publishing_cancel) to {
            if (!busy) onDismiss()
        },
        destructive = true,
        confirmEnabled = !busy,
        confirmLoading = deleteBusy,
        dismissEnabled = !busy,
        content = if (hasSavedData || !error.isNullOrBlank()) {
            {
                Column(
                    modifier = Modifier.fillMaxWidth(),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    if (hasSavedData) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PersonaTheme.shapes.controlShape)
                                .background(palette.tone(Tone.Caution).tint)
                                .border(Tokens.Size.line, palette.tone(Tone.Caution).dot, PersonaTheme.shapes.controlShape)
                                .padding(Tokens.Space.m)
                                .testTag("permanent-delete-data-warning"),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            Row(
                                verticalAlignment = Alignment.Top,
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            ) {
                                JIcon(
                                    icon = PersonaIcons.error,
                                    contentDescription = null,
                                    size = Tokens.Size.markS,
                                    tint = palette.tone(Tone.Caution).dot,
                                )
                                Text(
                                    text = pluralStringResource(
                                        DesignR.plurals.designsystem_web_publishing_permanent_delete_data_warning,
                                        artifact.stateKeyCount,
                                        artifact.stateKeyCount,
                                        formatArtifactBytes(artifact.stateBytes),
                                    ),
                                    style = PersonaTheme.type.caption,
                                    color = palette.ink,
                                    modifier = Modifier.weight(1f),
                                )
                            }
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                                itemVerticalAlignment = Alignment.CenterVertically,
                            ) {
                                JButton(
                                    text = stringResource(DesignR.string.designsystem_web_publishing_permanent_delete_export_first),
                                    onClick = onExportFirst,
                                    kind = JButtonKind.Secondary,
                                    size = JButtonSize.Small,
                                    icon = PersonaIcons.down,
                                    enabled = !busy,
                                    loading = exportBusy,
                                    modifier = Modifier.testTag("permanent-delete-export-first"),
                                )
                                if (exported) {
                                    JTag(
                                        text = stringResource(DesignR.string.designsystem_web_publishing_permanent_delete_exported_note),
                                        tone = Tone.Positive,
                                        modifier = Modifier.testTag("permanent-delete-exported-note"),
                                    )
                                }
                            }
                        }
                    }
                    if (!error.isNullOrBlank()) {
                        JNotice(
                            text = error,
                            status = Status.Offline,
                            icon = PersonaIcons.error,
                            modifier = Modifier.testTag("permanent-delete-error"),
                        )
                    }
                }
            }
        } else {
            null
        },
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ArtifactExpirySheet(
    artifact: Artifact,
    busy: Boolean,
    onSelectDays: (Int) -> Unit,
    onDismiss: () -> Unit,
) {
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(DesignR.string.designsystem_web_publishing_extend_title),
        dismissible = !busy,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Text(
                text = artifact.title,
                style = PersonaTheme.type.headline,
                color = PersonaTheme.palette.ink,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                for (days in ARTIFACT_EXPIRY_CHOICES) {
                    JButton(
                        text = artifactExpiryLabel(days),
                        onClick = { onSelectDays(days) },
                        modifier = Modifier.testTag("artifact-extend-choice-$days"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Medium,
                        enabled = !busy,
                    )
                }
            }
        }
    }
}

@Composable
internal fun ArtifactVersionsSheet(
    artifact: Artifact,
    loadVersions: suspend (String) -> List<ArtifactVersion>,
    onRestore: suspend (Artifact, Int) -> Unit,
    onDismiss: () -> Unit,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var versions by remember(artifact.artifactId) { mutableStateOf<List<ArtifactVersion>?>(null) }
    var loading by remember(artifact.artifactId) { mutableStateOf(true) }
    var error by remember(artifact.artifactId) { mutableStateOf<String?>(null) }
    var confirmingVersion by remember(artifact.artifactId) { mutableStateOf<ArtifactVersion?>(null) }
    var restoring by remember(artifact.artifactId) { mutableStateOf(false) }

    LaunchedEffect(artifact.artifactId, artifact.currentVersion) {
        loading = true
        error = null
        try {
            versions = loadVersions(artifact.artifactId)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            error = artifactApiErrorMessage(context, failure)
        } finally {
            loading = false
        }
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(DesignR.string.designsystem_web_publishing_versions_heading),
        scrollable = true,
        dismissible = !restoring,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().testTag("artifact-versions-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Text(
                text = artifact.title,
                style = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink2,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (artifact.isOnline()) {
                Text(
                    text = stringResource(DesignR.string.designsystem_web_publishing_restore_hint),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                    modifier = Modifier.testTag("artifact-versions-restore-hint"),
                )
            }
            when {
                loading -> JLoading()
                error != null -> JNotice(text = error!!, status = Status.Offline, icon = PersonaIcons.error)
                versions.isNullOrEmpty() -> Text(
                    text = stringResource(DesignR.string.designsystem_web_publishing_versions_empty),
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink2,
                )
                else -> {
                    val list = versions.orEmpty()
                    val canRestore = artifact.isOnline()
                    list.forEachIndexed { index, version ->
                        if (index > 0) JDivider()
                        ArtifactVersionRow(
                            version = version,
                            isCurrent = version.version == artifact.currentVersion,
                            canRestore = canRestore && !restoring,
                            onRestoreClick = { confirmingVersion = version },
                        )
                    }
                }
            }
        }
    }

    confirmingVersion?.takeIf { artifact.isOnline() }?.let { target ->
        JDialog(
            onDismiss = { if (!restoring) confirmingVersion = null },
            title = stringResource(DesignR.string.designsystem_web_publishing_restore_confirm_title, target.version),
            text = stringResource(
                DesignR.string.designsystem_web_publishing_restore_confirm_body,
                artifact.currentVersion + 1,
                target.version,
            ),
            confirm = stringResource(DesignR.string.designsystem_web_publishing_restore_confirm_action, target.version) to {
                restoring = true
                error = null
                scope.launch {
                    try {
                        onRestore(artifact, target.version)
                        confirmingVersion = null
                        onDismiss()
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (failure: Exception) {
                        error = artifactApiErrorMessage(context, failure)
                        confirmingVersion = null
                    } finally {
                        restoring = false
                    }
                }
            },
            dismiss = stringResource(DesignR.string.designsystem_web_publishing_cancel) to {
                if (!restoring) confirmingVersion = null
            },
            confirmLoading = restoring,
        )
    }
}

@Composable
private fun ArtifactVersionRow(
    version: ArtifactVersion,
    isCurrent: Boolean,
    canRestore: Boolean,
    onRestoreClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.xs)
            .testTag("artifact-version-row-${version.version}"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = stringResource(DesignR.string.designsystem_web_publishing_version_number, version.version),
                    style = PersonaTheme.type.bodyStrong,
                    color = palette.ink,
                )
                if (isCurrent) {
                    JTag(
                        text = stringResource(DesignR.string.designsystem_web_publishing_current_version),
                        tone = Tone.Positive,
                    )
                }
                Text(
                    text = versionKindLabel(version.byKind),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
            val meta = buildList {
                add(
                    pluralStringResource(
                        DesignR.plurals.designsystem_web_publishing_files_and_size,
                        version.fileCount,
                        version.fileCount,
                        formatArtifactBytes(version.totalBytes),
                    ),
                )
                version.createdAt?.takeIf(String::isNotBlank)?.let { add(formatArtifactTimestamp(it)) }
            }.joinToString(" · ")
            Text(text = meta, style = PersonaTheme.type.caption, color = palette.ink3)
            version.note?.takeIf(String::isNotBlank)?.let { note ->
                Text(text = note, style = PersonaTheme.type.caption, color = palette.ink2, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
        if (!isCurrent && canRestore) {
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_restore_action),
                onClick = onRestoreClick,
                modifier = Modifier.testTag("artifact-version-restore-${version.version}"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
            )
        }
    }
}

@Composable
private fun versionKindLabel(kind: String): String = when (kind) {
    "auto_update", "assistant_auto" -> stringResource(DesignR.string.designsystem_web_publishing_version_by_auto_update)
    "agent_auto" -> stringResource(DesignR.string.designsystem_web_publishing_version_by_agent_auto)
    "agent_confirmed" -> stringResource(DesignR.string.designsystem_web_publishing_version_by_agent)
    "assistant_confirmed" -> stringResource(DesignR.string.designsystem_web_publishing_version_by_assistant)
    "rollback", "restore" -> stringResource(DesignR.string.designsystem_web_publishing_version_by_rollback)
    else -> stringResource(DesignR.string.designsystem_web_publishing_version_by_owner)
}

@Composable
internal fun ArtifactPreviewSheet(
    title: String,
    previewUrl: String,
    safeToEmbed: Boolean,
    onOpenInBrowser: (String) -> Unit,
    onDismiss: () -> Unit,
    initialState: ArtifactPreviewState = ArtifactPreviewState.Loading,
    previewRenderer: (@Composable (
        url: String,
        attempt: Int,
        onLoaded: () -> Unit,
        onFailed: () -> Unit,
        modifier: Modifier,
    ) -> Unit)? = null,
) {
    JSheet(
        onDismiss = onDismiss,
        title = title.ifBlank { stringResource(DesignR.string.designsystem_web_publishing_preview_action) },
        scrollable = true,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().testTag("artifact-preview-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            ArtifactPreviewFrame(
                previewUrl = previewUrl,
                title = title,
                safeToEmbed = safeToEmbed,
                enabled = true,
                onOpenInBrowser = { onOpenInBrowser(previewUrl) },
                compact = false,
                initialState = initialState,
                embeddedContent = previewRenderer,
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
            ) {
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_close),
                    onClick = onDismiss,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    modifier = Modifier.testTag("artifact-preview-close"),
                )
            }
        }
    }
}

@Composable
internal fun ArtifactUploadSheet(
    config: ArtifactConfig,
    targetArtifact: Artifact? = null,
    isPreviewUrlSafe: (String) -> Boolean = { ArtifactOriginSecurity.isSafePreviewUrl(it) },
    onCreateFileDraft: suspend (
        bytes: ByteArray,
        contentType: String,
        title: String,
        summary: String?,
        networkLevel: ArtifactNetworkLevel,
        allowDownloads: Boolean,
        expiresInDays: Int?,
        targetArtifactId: String?,
        draftId: String?,
    ) -> ArtifactDraftDetailResponse,
    onCreateJsonDraft: suspend (
        html: String,
        title: String,
        summary: String?,
        networkLevel: ArtifactNetworkLevel,
        allowDownloads: Boolean,
        suggestedExpiryDays: Int?,
        targetArtifactId: String?,
        draftId: String?,
    ) -> ArtifactDraftDetailResponse,
    onPublishDraft: suspend (
        detail: ArtifactDraftDetailResponse,
        expiryChoice: Int?,
    ) -> DraftPublishOutcome,
    onDiscardDraft: (draftId: String, revision: Long) -> Unit,
    onOpenUrl: (String) -> Unit,
    onCopyUrl: (String) -> Unit,
    onShareUrl: (String, String) -> Unit,
    onPublished: (Artifact) -> Unit,
    onDismiss: () -> Unit,
    initialStep: UploadSheetStep = UploadSheetStep.Form,
    initialPickedFile: PickedUploadFile? = null,
    initialHtml: String = "",
    initialPreviewState: ArtifactPreviewState = ArtifactPreviewState.Loading,
    previewRenderer: (@Composable (
        url: String,
        attempt: Int,
        onLoaded: () -> Unit,
        onFailed: () -> Unit,
        modifier: Modifier,
    ) -> Unit)? = null,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val isUpdate = targetArtifact != null
    val stateKey = targetArtifact?.artifactId ?: "new-page"

    var picked by remember(stateKey) { mutableStateOf(initialPickedFile) }
    var htmlText by remember(stateKey) { mutableStateOf(initialHtml) }
    var title by remember(stateKey) { mutableStateOf(targetArtifact?.title.orEmpty()) }
    var summary by remember(stateKey) { mutableStateOf(targetArtifact?.summary.orEmpty()) }
    var network by remember(stateKey, config) {
        mutableStateOf(normalizeNetworkLevel(targetArtifact?.networkLevel ?: config.defaultNetwork))
    }
    var allowDownloads by remember(stateKey, config) {
        mutableStateOf(targetArtifact?.allowDownloads ?: config.defaultAllowDownloads)
    }
    var expiryChoice by remember(stateKey, config) {
        mutableStateOf<Int?>(if (isUpdate) null else normalizeExpiryDays(config.defaultExpiryDays))
    }
    var step by remember(stateKey) { mutableStateOf(initialStep) }
    var activeDraft by remember(stateKey) { mutableStateOf<ArtifactDraftDetailResponse?>(null) }
    var publishedArtifact by remember(stateKey) { mutableStateOf<Artifact?>(null) }
    var draftChanged by remember(stateKey) { mutableStateOf(false) }
    var busyAction by remember(stateKey) { mutableStateOf<String?>(null) }
    var error by remember(stateKey) { mutableStateOf<String?>(null) }

    val invalidTypeText = stringResource(DesignR.string.designsystem_web_publishing_invalid_file_type)
    val untitledFallback = stringResource(DesignR.string.designsystem_web_publishing_untitled_page)
    val maxUploadBytes = remember(config) { effectiveUploadLimitBytes(config) }

    val filePicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri: Uri? ->
        if (uri == null) return@rememberLauncherForActivityResult
        scope.launch {
            error = null
            when (val outcome = withContext(Dispatchers.IO) { readPickedUploadFile(context, uri, maxUploadBytes) }) {
                is PickedUploadOutcome.Ok -> {
                    picked = outcome.file
                    if (title.isBlank()) title = defaultTitleFromFileName(outcome.file.displayName)
                }
                PickedUploadOutcome.InvalidType -> error = invalidTypeText
                is PickedUploadOutcome.TooLarge -> {
                    error = context.getString(
                        DesignR.string.designsystem_web_publishing_file_too_large,
                        formatArtifactBytes(outcome.maxBytes),
                    )
                }
            }
        }
    }

    fun handleClose() {
        if (busyAction != null) return
        val draftToDiscard = activeDraft?.draft
        if (draftToDiscard != null && step != UploadSheetStep.Published) {
            onDiscardDraft(draftToDiscard.draftId, draftToDiscard.revision)
            activeDraft = null
        }
        onDismiss()
    }

    suspend fun saveDraft(): ArtifactDraftDetailResponse {
        val currentFile = picked
        val effectiveTitle = title.trim()
            .ifEmpty { targetArtifact?.title?.takeIf(String::isNotBlank) ?: defaultTitleFromFileName(currentFile?.displayName) }
            .ifEmpty { untitledFallback }
        val effectiveSummary = if (isUpdate) summary.trim() else summary.trim().takeIf(String::isNotEmpty)
        val reuseDraftId = activeDraft?.draft?.draftId
        return if (currentFile != null) {
            onCreateFileDraft(
                currentFile.bytes,
                currentFile.contentType,
                effectiveTitle,
                effectiveSummary,
                network,
                allowDownloads,
                expiryChoice,
                targetArtifact?.artifactId,
                reuseDraftId,
            )
        } else {
            onCreateJsonDraft(
                htmlText,
                effectiveTitle,
                effectiveSummary,
                network,
                allowDownloads,
                expiryChoice,
                targetArtifact?.artifactId,
                reuseDraftId,
            )
        }
    }

    suspend fun publishGivenDraft(detail: ArtifactDraftDetailResponse) {
        when (val outcome = onPublishDraft(detail, expiryChoice)) {
            is DraftPublishOutcome.Published -> {
                publishedArtifact = outcome.artifact
                activeDraft = null
                step = UploadSheetStep.Published
                onPublished(outcome.artifact)
            }
            is DraftPublishOutcome.DraftChanged -> {
                draftChanged = true
                outcome.refreshed?.let { activeDraft = it }
                step = UploadSheetStep.Preview
            }
            is DraftPublishOutcome.Failed -> {
                error = artifactApiErrorMessage(context, outcome.error)
            }
        }
    }

    val currentExpiresAt = targetArtifact?.expiresAt ?: activeDraft?.draft?.currentExpiresAt
    val currentExpiryLongTerm = if (targetArtifact != null) {
        targetArtifact.expiresAt.isNullOrBlank()
    } else {
        activeDraft?.draft?.currentExpiryLongTerm == true
    }

    JSheet(
        onDismiss = ::handleClose,
        title = stringResource(
            if (isUpdate) DesignR.string.designsystem_web_publishing_upload_new_version_title
            else DesignR.string.designsystem_web_publishing_upload_title,
        ),
        scrollable = true,
        dismissible = busyAction == null,
    ) {
        when (step) {
            UploadSheetStep.Published -> {
                val published = publishedArtifact
                if (published != null) {
                    UploadPublishedStep(
                        artifact = published,
                        isUpdate = isUpdate,
                        onOpenUrl = onOpenUrl,
                        onCopyUrl = onCopyUrl,
                        onShareUrl = onShareUrl,
                        onDone = onDismiss,
                    )
                }
            }
            UploadSheetStep.Preview -> {
                val detail = activeDraft
                if (detail != null) {
                    UploadPreviewStep(
                        detail = detail,
                        isUpdate = isUpdate,
                        expiryChoice = expiryChoice,
                        currentExpiresAt = currentExpiresAt,
                        currentExpiryLongTerm = currentExpiryLongTerm,
                        draftChanged = draftChanged,
                        busyAction = busyAction,
                        error = error,
                        safeToEmbed = isPreviewUrlSafe(detail.previewUrl),
                        initialPreviewState = initialPreviewState,
                        previewRenderer = previewRenderer,
                        onExpiryChange = { expiryChoice = it },
                        onOpenPreview = { onOpenUrl(detail.previewUrl) },
                        onBack = {
                            error = null
                            draftChanged = false
                            step = UploadSheetStep.Form
                        },
                        onPublish = {
                            busyAction = "publish"
                            error = null
                            draftChanged = false
                            scope.launch {
                                try {
                                    publishGivenDraft(detail)
                                } catch (cancelled: CancellationException) {
                                    throw cancelled
                                } catch (failure: Exception) {
                                    error = artifactApiErrorMessage(context, failure)
                                } finally {
                                    busyAction = null
                                }
                            }
                        },
                    )
                }
            }
            UploadSheetStep.Form -> {
                UploadFormStep(
                    isUpdate = isUpdate,
                    picked = picked,
                    htmlText = htmlText,
                    title = title,
                    summary = summary,
                    network = network,
                    allowDownloads = allowDownloads,
                    expiryChoice = expiryChoice,
                    currentExpiresAt = currentExpiresAt,
                    currentExpiryLongTerm = currentExpiryLongTerm,
                    busyAction = busyAction,
                    error = error,
                    onPickFile = {
                        filePicker.launch(arrayOf("text/html", "application/zip", "application/x-zip-compressed", "*/*"))
                    },
                    onRemoveFile = {
                        picked = null
                        error = null
                    },
                    onHtmlChange = { htmlText = it },
                    onTitleChange = { title = it },
                    onSummaryChange = { summary = it },
                    onNetworkChange = { network = it },
                    onAllowDownloadsChange = { allowDownloads = it },
                    onExpiryChange = { expiryChoice = it },
                    onCancel = ::handleClose,
                    onPreview = {
                        busyAction = "draft"
                        error = null
                        draftChanged = false
                        scope.launch {
                            try {
                                val detail = saveDraft()
                                activeDraft = detail
                                step = UploadSheetStep.Preview
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (failure: Exception) {
                                error = artifactApiErrorMessage(context, failure)
                            } finally {
                                busyAction = null
                            }
                        }
                    },
                    onDirectPublish = {
                        busyAction = "publish"
                        error = null
                        draftChanged = false
                        scope.launch {
                            try {
                                val detail = saveDraft()
                                activeDraft = detail
                                if (detail.draft.warnings.isNotEmpty()) {
                                    step = UploadSheetStep.Preview
                                } else {
                                    publishGivenDraft(detail)
                                }
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (failure: Exception) {
                                error = artifactApiErrorMessage(context, failure)
                            } finally {
                                busyAction = null
                            }
                        }
                    },
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun UploadFormStep(
    isUpdate: Boolean,
    picked: PickedUploadFile?,
    htmlText: String,
    title: String,
    summary: String,
    network: ArtifactNetworkLevel,
    allowDownloads: Boolean,
    expiryChoice: Int?,
    currentExpiresAt: String?,
    currentExpiryLongTerm: Boolean,
    busyAction: String?,
    error: String?,
    onPickFile: () -> Unit,
    onRemoveFile: () -> Unit,
    onHtmlChange: (String) -> Unit,
    onTitleChange: (String) -> Unit,
    onSummaryChange: (String) -> Unit,
    onNetworkChange: (ArtifactNetworkLevel) -> Unit,
    onAllowDownloadsChange: (Boolean) -> Unit,
    onExpiryChange: (Int?) -> Unit,
    onCancel: () -> Unit,
    onPreview: () -> Unit,
    onDirectPublish: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val canSubmit = picked != null || htmlText.isNotBlank()
    val enabled = busyAction == null

    Column(
        modifier = Modifier.fillMaxWidth().testTag("artifact-upload-sheet"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        if (isUpdate) {
            JNotice(
                text = stringResource(DesignR.string.designsystem_web_publishing_upload_new_version_hint),
                status = Status.Unknown,
                icon = PersonaIcons.info,
                modifier = Modifier.testTag("artifact-upload-update-hint"),
            )
        }

        UploadFilePickerCard(
            picked = picked,
            enabled = enabled,
            onPickFile = onPickFile,
            onRemoveFile = onRemoveFile,
        )

        if (picked == null) {
            JTextField(
                value = htmlText,
                onValueChange = onHtmlChange,
                label = stringResource(DesignR.string.designsystem_web_publishing_field_html),
                placeholder = stringResource(DesignR.string.designsystem_web_publishing_field_html_placeholder),
                singleLine = false,
                minLines = 4,
                maxLines = 8,
                monospace = true,
                autofill = false,
                enabled = enabled,
                modifier = Modifier.fillMaxWidth().testTag("artifact-upload-html-input"),
            )
        }

        JTextField(
            value = title,
            onValueChange = onTitleChange,
            label = stringResource(DesignR.string.designsystem_web_publishing_field_title),
            placeholder = stringResource(DesignR.string.designsystem_web_publishing_field_title_placeholder),
            singleLine = true,
            enabled = enabled,
            modifier = Modifier.fillMaxWidth().testTag("artifact-upload-title-input"),
        )

        JTextField(
            value = summary,
            onValueChange = onSummaryChange,
            label = stringResource(DesignR.string.designsystem_web_publishing_field_summary),
            placeholder = stringResource(DesignR.string.designsystem_web_publishing_field_summary_placeholder),
            singleLine = false,
            enabled = enabled,
            modifier = Modifier.fillMaxWidth().testTag("artifact-upload-summary-input"),
        )

        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            Text(
                text = stringResource(DesignR.string.designsystem_web_publishing_network_label),
                style = PersonaTheme.type.labelSmall,
                color = palette.ink,
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                for (option in UploadNetworkOptions) {
                    JChip(
                        text = artifactNetworkLabel(option),
                        selected = network == option,
                        onClick = if (enabled) ({ onNetworkChange(option) }) else null,
                        modifier = Modifier.testTag("artifact-upload-network-${option.wire}"),
                    )
                }
            }
            Text(
                text = artifactNetworkHint(network),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
            )
        }

        ArtifactExpirySelector(
            isUpdate = isUpdate,
            selected = expiryChoice,
            currentExpiresAt = currentExpiresAt,
            currentExpiryLongTerm = currentExpiryLongTerm,
            enabled = enabled,
            onSelect = { chosen ->
                onExpiryChange(if (isUpdate) chosen else normalizeExpiryDays(chosen))
            },
        )

        JSwitchRow(
            title = stringResource(DesignR.string.designsystem_web_publishing_allow_downloads_label),
            checked = allowDownloads,
            onCheckedChange = onAllowDownloadsChange,
            enabled = enabled,
        )

        error?.let { err ->
            Text(
                text = err,
                style = PersonaTheme.type.caption,
                color = palette.danger.text,
                modifier = Modifier.testTag("artifact-upload-error"),
            )
        }

        if (!canSubmit) {
            Text(
                text = stringResource(DesignR.string.designsystem_web_publishing_upload_missing_content_hint),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
                modifier = Modifier.testTag("artifact-upload-missing-hint"),
            )
        }

        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_cancel),
                onClick = onCancel,
                modifier = Modifier.testTag("artifact-upload-cancel"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
                enabled = enabled,
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_preview_action),
                onClick = onPreview,
                modifier = Modifier.testTag("artifact-upload-preview"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Medium,
                icon = PersonaIcons.view,
                enabled = canSubmit && enabled,
                loading = busyAction == "draft",
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_publish_action),
                onClick = onDirectPublish,
                modifier = Modifier.testTag("artifact-upload-publish"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                icon = PersonaIcons.servedPage,
                enabled = canSubmit && enabled,
                loading = busyAction == "publish",
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun UploadFilePickerCard(
    picked: PickedUploadFile?,
    enabled: Boolean,
    onPickFile: () -> Unit,
    onRemoveFile: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Text(
            text = stringResource(DesignR.string.designsystem_web_publishing_field_file),
            style = PersonaTheme.type.labelSmall,
            color = palette.ink,
        )
        if (picked != null) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PersonaTheme.shapes.controlShape)
                    .background(palette.sunken)
                    .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.controlShape)
                    .padding(Tokens.Space.m)
                    .testTag("artifact-upload-selected-file"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JIcon(PersonaIcons.file, null, size = Tokens.Size.iconXS, tint = palette.ink2)
                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            text = picked.displayName,
                            style = PersonaTheme.type.bodyStrong,
                            color = palette.ink,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = formatArtifactBytes(picked.bytes.size.toLong()),
                            style = PersonaTheme.type.caption,
                            color = palette.ink3,
                        )
                    }
                }
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JButton(
                        text = stringResource(DesignR.string.designsystem_web_publishing_replace_file),
                        onClick = onPickFile,
                        modifier = Modifier.testTag("artifact-upload-pick"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.file,
                        enabled = enabled,
                    )
                    JButton(
                        text = stringResource(DesignR.string.designsystem_web_publishing_dropzone_remove),
                        onClick = onRemoveFile,
                        modifier = Modifier.testTag("artifact-upload-remove-file"),
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        enabled = enabled,
                    )
                }
            }
        } else {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PersonaTheme.shapes.controlShape)
                    .background(palette.sunken)
                    .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.controlShape)
                    .clickable(enabled = enabled, role = Role.Button, onClick = onPickFile)
                    .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.l)
                    .testTag("artifact-upload-pick"),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JIcon(PersonaIcons.file, null, size = Tokens.Size.icon, tint = palette.ink2)
                Text(
                    text = stringResource(DesignR.string.designsystem_web_publishing_dropzone_prompt),
                    style = PersonaTheme.type.bodyStrong,
                    color = palette.ink,
                    textAlign = TextAlign.Center,
                )
                Text(
                    text = stringResource(DesignR.string.designsystem_web_publishing_field_file_hint),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                    textAlign = TextAlign.Center,
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun UploadPreviewStep(
    detail: ArtifactDraftDetailResponse,
    isUpdate: Boolean,
    expiryChoice: Int?,
    currentExpiresAt: String?,
    currentExpiryLongTerm: Boolean,
    draftChanged: Boolean,
    busyAction: String?,
    error: String?,
    safeToEmbed: Boolean,
    initialPreviewState: ArtifactPreviewState,
    previewRenderer: (@Composable (
        url: String,
        attempt: Int,
        onLoaded: () -> Unit,
        onFailed: () -> Unit,
        modifier: Modifier,
    ) -> Unit)?,
    onExpiryChange: (Int?) -> Unit,
    onOpenPreview: () -> Unit,
    onBack: () -> Unit,
    onPublish: () -> Unit,
) {
    val enabled = busyAction == null
    Column(
        modifier = Modifier.fillMaxWidth().testTag("artifact-upload-preview-step"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (isUpdate) {
            JNotice(
                text = stringResource(DesignR.string.designsystem_web_publishing_upload_new_version_hint),
                status = Status.Unknown,
                icon = PersonaIcons.info,
            )
        }
        Text(
            text = detail.draft.title,
            style = PersonaTheme.type.headline,
            color = PersonaTheme.palette.ink,
        )
        detail.draft.summary?.takeIf(String::isNotBlank)?.let { summary ->
            Text(text = summary, style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
        }
        ArtifactDraftMetadataRow(
            networkLevel = detail.draft.networkLevel,
            fileCount = detail.draft.fileCount,
            totalBytes = detail.draft.totalBytes,
            allowDownloads = detail.draft.allowDownloads,
        )
        if (draftChanged) {
            JNotice(
                text = stringResource(DesignR.string.designsystem_web_publishing_draft_changed),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
            )
        }
        if (detail.draft.warnings.isNotEmpty()) {
            ArtifactWarningsBox(warnings = detail.draft.warnings)
        }
        ArtifactExpirySelector(
            isUpdate = isUpdate,
            selected = expiryChoice,
            currentExpiresAt = currentExpiresAt,
            currentExpiryLongTerm = currentExpiryLongTerm,
            enabled = enabled,
            onSelect = { chosen ->
                onExpiryChange(if (isUpdate) chosen else normalizeExpiryDays(chosen))
            },
        )
        ArtifactPreviewFrame(
            previewUrl = detail.previewUrl,
            title = detail.draft.title,
            safeToEmbed = safeToEmbed,
            enabled = enabled,
            onOpenInBrowser = onOpenPreview,
            compact = false,
            initialState = initialPreviewState,
            embeddedContent = previewRenderer,
        )
        error?.let { err ->
            Text(
                text = err,
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.danger.text,
                modifier = Modifier.testTag("artifact-upload-error"),
            )
        }
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_back),
                onClick = onBack,
                modifier = Modifier.testTag("artifact-upload-back"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
                enabled = enabled,
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_publish_action),
                onClick = onPublish,
                modifier = Modifier.testTag("artifact-upload-confirm-publish"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                icon = PersonaIcons.servedPage,
                enabled = enabled,
                loading = busyAction == "publish",
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun UploadPublishedStep(
    artifact: Artifact,
    isUpdate: Boolean,
    onOpenUrl: (String) -> Unit,
    onCopyUrl: (String) -> Unit,
    onShareUrl: (String, String) -> Unit,
    onDone: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val url = artifact.url?.takeIf(String::isNotBlank)
    Column(
        modifier = Modifier.fillMaxWidth().testTag("artifact-upload-published-step"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JIcon(PersonaIcons.success, null, size = Tokens.Size.markS, tint = palette.positive)
            Text(
                text = if (isUpdate) {
                    stringResource(DesignR.string.designsystem_web_publishing_version_published_success, artifact.currentVersion)
                } else {
                    stringResource(DesignR.string.designsystem_web_publishing_published_success)
                },
                style = PersonaTheme.type.bodyStrong,
                color = palette.positive,
            )
        }
        if (url != null) {
            Text(
                text = url,
                style = PersonaTheme.type.code,
                color = palette.ink,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PersonaTheme.shapes.controlShape)
                    .background(palette.sunken)
                    .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.controlShape)
                    .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s),
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_open_page),
                    onClick = { onOpenUrl(url) },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.openExternal,
                )
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_copy_link),
                    onClick = { onCopyUrl(url) },
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.copy,
                )
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_share_link),
                    onClick = { onShareUrl(url, artifact.title) },
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.share,
                )
            }
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.End,
        ) {
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_done),
                onClick = onDone,
                modifier = Modifier.testTag("artifact-upload-done"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
            )
        }
    }
}

private fun readPickedUploadFile(
    context: android.content.Context,
    uri: Uri,
    maxBytes: Long,
): PickedUploadOutcome {
    val resolver = context.contentResolver
    var displayName: String? = null
    var reportedSize: Long? = null
    try {
        resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { cursor ->
            if (cursor.moveToFirst()) {
                val nameIdx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                if (nameIdx >= 0 && !cursor.isNull(nameIdx)) displayName = cursor.getString(nameIdx)
                val sizeIdx = cursor.getColumnIndex(OpenableColumns.SIZE)
                if (sizeIdx >= 0 && !cursor.isNull(sizeIdx)) reportedSize = cursor.getLong(sizeIdx)
            }
        }
    } catch (_: Exception) {
        // File metadata columns are optional across document providers.
    }
    val mime = runCatching { resolver.getType(uri) }.getOrNull()
    val contentType = inferUploadContentType(displayName, mime) ?: return PickedUploadOutcome.InvalidType
    val knownSize = reportedSize
    if (knownSize != null && knownSize > maxBytes) {
        return PickedUploadOutcome.TooLarge(maxBytes)
    }
    val stream = runCatching { resolver.openInputStream(uri) }.getOrNull() ?: return PickedUploadOutcome.InvalidType
    val bytes = try {
        stream.use { readBoundedBytes(it, maxBytes) }
    } catch (_: Exception) {
        return PickedUploadOutcome.InvalidType
    } ?: return PickedUploadOutcome.TooLarge(maxBytes)
    if (bytes.isEmpty()) return PickedUploadOutcome.InvalidType
    val name = displayName?.takeIf(String::isNotBlank)
        ?: if (contentType == "application/zip") "site.zip" else "index.html"
    return PickedUploadOutcome.Ok(PickedUploadFile(displayName = name, contentType = contentType, bytes = bytes))
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PendingDraftReviewSheet(
    initialDetail: ArtifactDraftDetailResponse,
    isPreviewUrlSafe: (String) -> Boolean = { ArtifactOriginSecurity.isSafePreviewUrl(it) },
    onOpenPreview: (String) -> Unit,
    onPublish: suspend (ArtifactDraftDetailResponse, Int?, Boolean) -> DraftPublishOutcome,
    onDecline: suspend (ArtifactDraftDetailResponse) -> Unit,
    onPublished: (Artifact) -> Unit,
    onDeclined: () -> Unit,
    onDismiss: () -> Unit,
    initialPreviewState: ArtifactPreviewState = ArtifactPreviewState.Loading,
    previewRenderer: (@Composable (
        url: String,
        attempt: Int,
        onLoaded: () -> Unit,
        onFailed: () -> Unit,
        modifier: Modifier,
    ) -> Unit)? = null,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var detail by remember(initialDetail.draft.draftId) { mutableStateOf(initialDetail) }
    val isUpdate = !detail.draft.targetArtifactId.isNullOrBlank()
    var expiryChoice by remember(initialDetail.draft.draftId) {
        mutableStateOf(normalizeDraftExpiryChoice(initialDetail.draft.suggestedExpiryDays, isUpdate))
    }
    var autoUpdate by remember(initialDetail.draft.draftId) { mutableStateOf(false) }
    var busy by remember { mutableStateOf<String?>(null) }
    var draftChanged by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(
            if (isUpdate) DesignR.string.designsystem_web_publishing_card_update_kicker
            else DesignR.string.designsystem_web_publishing_card_kicker,
        ),
        scrollable = true,
        dismissible = busy == null,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().testTag("pending-draft-review-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Text(
                text = detail.draft.title,
                style = PersonaTheme.type.headline,
                color = PersonaTheme.palette.ink,
            )
            detail.draft.summary?.takeIf(String::isNotBlank)?.let { summary ->
                Text(text = summary, style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
            }
            ArtifactOriginLine(
                sourceKind = detail.draft.sourceKind,
                sessionTitle = detail.draft.sourceSessionTitle,
                machineName = detail.draft.sourceMachineName,
                todoTitle = detail.draft.sourceTodoTitle,
                isDraft = true,
            )
            ArtifactDraftMetadataRow(
                networkLevel = detail.draft.networkLevel,
                fileCount = detail.draft.fileCount,
                totalBytes = detail.draft.totalBytes,
                allowDownloads = detail.draft.allowDownloads,
            )
            if (draftChanged) {
                JNotice(
                    text = stringResource(DesignR.string.designsystem_web_publishing_draft_changed),
                    status = Status.NeedsYou,
                    icon = PersonaIcons.error,
                )
            }
            if (detail.draft.warnings.isNotEmpty()) {
                ArtifactWarningsBox(warnings = detail.draft.warnings)
            }
            ArtifactExpirySelector(
                isUpdate = isUpdate,
                selected = expiryChoice,
                currentExpiresAt = detail.draft.currentExpiresAt,
                currentExpiryLongTerm = detail.draft.currentExpiryLongTerm,
                enabled = busy == null,
                onSelect = { expiryChoice = it },
            )
            if (detail.draft.allowAutoUpdateOptIn) {
                ArtifactAutoUpdateOptInRow(
                    checked = autoUpdate,
                    isAgentSession = detail.draft.sourceKind == ArtifactSourceKind.AgentSession,
                    enabled = busy == null,
                    onCheckedChange = { autoUpdate = it },
                )
            }
            ArtifactPreviewFrame(
                previewUrl = detail.previewUrl,
                title = detail.draft.title,
                safeToEmbed = isPreviewUrlSafe(detail.previewUrl),
                enabled = busy == null,
                onOpenInBrowser = { onOpenPreview(detail.previewUrl) },
                compact = false,
                initialState = initialPreviewState,
                embeddedContent = previewRenderer,
            )
            error?.let { err ->
                Text(text = err, style = PersonaTheme.type.caption, color = PersonaTheme.palette.danger.text)
            }
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_decline_action),
                    onClick = {
                        busy = "decline"
                        error = null
                        scope.launch {
                            try {
                                onDecline(detail)
                                onDeclined()
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (failure: Exception) {
                                error = artifactApiErrorMessage(context, failure)
                            } finally {
                                busy = null
                            }
                        }
                    },
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = busy == null,
                    loading = busy == "decline",
                )
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_publish_action),
                    onClick = {
                        busy = "publish"
                        error = null
                        draftChanged = false
                        scope.launch {
                            try {
                                when (val outcome = onPublish(detail, expiryChoice, detail.draft.allowAutoUpdateOptIn && autoUpdate)) {
                                    is DraftPublishOutcome.Published -> onPublished(outcome.artifact)
                                    is DraftPublishOutcome.DraftChanged -> {
                                        draftChanged = true
                                        outcome.refreshed?.let {
                                            detail = it
                                            if (!it.draft.allowAutoUpdateOptIn) autoUpdate = false
                                        }
                                    }
                                    is DraftPublishOutcome.Failed -> {
                                        error = artifactApiErrorMessage(context, outcome.error)
                                    }
                                }
                            } finally {
                                busy = null
                            }
                        }
                    },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.servedPage,
                    enabled = busy == null,
                    loading = busy == "publish",
                )
            }
        }
    }
}
