package persona.feature.chat

import android.content.Context
import android.content.Intent
import android.net.http.SslError
import android.webkit.RenderProcessGoneDetail
import android.webkit.SslErrorHandler
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.viewinterop.AndroidView
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import persona.core.contracts.ARTIFACT_EXPIRY_CHOICES
import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactConfirmCardPayload
import persona.core.contracts.ArtifactDraftPublishRequest
import persona.core.contracts.ArtifactNetworkLevel
import persona.core.contracts.ArtifactSourceKind
import persona.core.contracts.ArtifactWarning
import persona.core.contracts.ArtifactsApiException
import persona.core.contracts.api.ArtifactsApi
import persona.core.contracts.toConfirmCardPayload
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCheckbox
import persona.core.designsystem.JChip
import persona.core.designsystem.JIcon
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberCopy
import persona.core.domain.artifacts.ArtifactOriginSecurity
import persona.core.domain.artifacts.formatArtifactBytes
import persona.core.domain.artifacts.normalizeDraftExpiryChoice
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import persona.core.designsystem.R as DesignR

/**
 * Host bindings supplied to chat cards for Web Publishing confirmation previews.
 */
data class ArtifactsChatHost(
    val api: ArtifactsApi,
    val hubOrigin: String = "",
    val hubOrigins: () -> Set<String> = { emptySet() },
    val hubScopePath: String = "",
    val publishingOrigin: String = "",
    val onOpenPublishedPages: () -> Unit = {},
    val onOpenExternalUrl: ((String) -> Unit)? = null,
) {
    /** All normalized Hub origins known for this pairing (primary + LAN/WAN alternates). */
    fun currentHubOrigins(): Set<String> = buildSet {
        if (hubOrigin.isNotBlank()) add(hubOrigin)
        addAll(hubOrigins())
    }
}

/** Ambient Web Publishing host provided by the active Hub group's chat and shell scopes. */
val LocalArtifactsChatHost = staticCompositionLocalOf<ArtifactsChatHost?> { null }

/** Loading lifecycle of an embedded isolated page preview. */
enum class ArtifactPreviewState {
    Loading,
    Ready,
    Error,
}

private const val PREVIEW_LOAD_TIMEOUT_MS = 10_000L

/**
 * Formats a Hub Web Publishing failure into a localized, hub-role-agnostic message.
 */
fun artifactApiErrorMessage(
    context: Context,
    error: Throwable,
    fallback: String? = null,
): String = when {
    error is ArtifactsApiException && error.isNotActive ->
        context.getString(DesignR.string.designsystem_web_publishing_error_not_active)
    error is ArtifactsApiException && error.isNotFound ->
        context.getString(DesignR.string.designsystem_web_publishing_error_not_found)
    error is ArtifactsApiException && error.isLinkKeyUnavailable ->
        context.getString(DesignR.string.designsystem_web_publishing_link_key_unavailable)
    error is ArtifactsApiException ->
        error.serverMessage?.takeIf(String::isNotBlank)
            ?: error.message?.takeIf(String::isNotBlank)
            ?: fallback
            ?: error::class.simpleName.orEmpty()
    else ->
        error.message?.takeIf(String::isNotBlank)
            ?: fallback
            ?: error::class.simpleName.orEmpty()
}

/**
 * Rich native confirmation card for `web_publish` interactions in chat, mirroring
 * `web/src/views/artifacts/ArtifactDraftCard.tsx`.
 *
 * Security invariants:
 * - Preview always validates [ArtifactOriginSecurity.isSafePreviewUrl] against [ArtifactsChatHost.hubOrigin]
 *   and opens strictly on the Hub's dedicated publishing origin, never the App/Hub origin.
 * - Publishing binds `expected_revision`, `content_sha256`, and `confirmed = true`.
 * - On `409 draft_changed` / `409 revision_conflict`, shows an explicit alert banner, reloads the
 *   draft from `/api/v1/artifact-drafts/{draft_id}`, and requires renewed confirmation.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ArtifactDraftCard(
    interactionId: String,
    initialPayload: ArtifactConfirmCardPayload,
    full: Boolean = false,
    modifier: Modifier = Modifier,
    hostOverride: ArtifactsChatHost? = null,
    initialPreviewState: ArtifactPreviewState = ArtifactPreviewState.Loading,
    previewRenderer: (@Composable (
        url: String,
        attempt: Int,
        onLoaded: () -> Unit,
        onFailed: () -> Unit,
        modifier: Modifier,
    ) -> Unit)? = null,
    onPublished: ((Artifact) -> Unit)? = null,
    onDeclined: (() -> Unit)? = null,
) {
    val host = hostOverride ?: LocalArtifactsChatHost.current
    val scope = rememberCoroutineScope()
    val uriHandler = LocalUriHandler.current
    val feedback = LocalAppFeedback.current
    val copy = rememberCopy()
    val context = LocalContext.current

    var draft by remember(interactionId) { mutableStateOf(initialPayload) }
    var expiryChoice by remember(interactionId) {
        mutableStateOf(normalizeDraftExpiryChoice(initialPayload.suggestedExpiryDays, initialPayload.isUpdate))
    }
    var autoUpdate by remember(interactionId) { mutableStateOf(false) }
    var busyAction by remember(interactionId) { mutableStateOf<String?>(null) }
    var errorMessage by remember(interactionId) { mutableStateOf<String?>(null) }
    var draftChangedNotice by remember(interactionId) { mutableStateOf(false) }
    var publishedArtifact by remember(interactionId) { mutableStateOf<Artifact?>(null) }
    var declined by remember(interactionId) { mutableStateOf(false) }
    var resolvedPublishingOrigin by remember(host?.api, host?.publishingOrigin) {
        mutableStateOf(host?.publishingOrigin.orEmpty())
    }
    var publishingOriginResolved by remember(host?.api, host?.publishingOrigin) {
        mutableStateOf(host == null || host.publishingOrigin.isNotBlank())
    }

    LaunchedEffect(host?.api, host?.publishingOrigin) {
        if (host != null && resolvedPublishingOrigin.isBlank()) {
            try {
                val cfg = host.api.getConfig()
                if (cfg.enabled) {
                    ArtifactOriginSecurity.normalizeOrigin(cfg.publicOrigin)?.let { origin ->
                        resolvedPublishingOrigin = origin
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                // Older hubs (404/405) or transient failures still enforce Hub origin isolation.
            } finally {
                publishingOriginResolved = true
            }
        }
    }

    LaunchedEffect(interactionId, initialPayload) {
        draft = initialPayload
        expiryChoice = normalizeDraftExpiryChoice(initialPayload.suggestedExpiryDays, initialPayload.isUpdate)
        autoUpdate = false
        busyAction = null
        errorMessage = null
        draftChangedNotice = false
        publishedArtifact = null
        declined = false
    }

    val unsafeOriginText = stringResource(DesignR.string.designsystem_web_publishing_preview_unsafe_origin)
    val previewUnavailableText = stringResource(DesignR.string.designsystem_web_publishing_preview_unavailable)
    val draftUnavailableText = stringResource(DesignR.string.designsystem_web_publishing_draft_unavailable)
    val publishedToastText = stringResource(DesignR.string.designsystem_web_publishing_published_toast)
    val linkCopiedText = stringResource(DesignR.string.designsystem_web_publishing_link_copied)

    fun openValidatedUrl(rawUrl: String, allowedOrigin: String) {
        val hubOrigins = host?.currentHubOrigins().orEmpty()
        if (!ArtifactOriginSecurity.isSafePreviewUrl(rawUrl, hubOrigins = hubOrigins, allowedPublishingOrigin = allowedOrigin)) {
            errorMessage = unsafeOriginText
            return
        }
        errorMessage = null
        val customOpener = host?.onOpenExternalUrl
        if (customOpener != null) {
            customOpener(rawUrl)
        } else {
            runCatching { uriHandler.openUri(rawUrl) }
                .onFailure { errorMessage = it.message ?: previewUnavailableText }
        }
    }

    fun openSafeUrl(rawUrl: String) {
        if (rawUrl.isBlank()) {
            errorMessage = previewUnavailableText
            return
        }
        if (host != null && !publishingOriginResolved && resolvedPublishingOrigin.isBlank()) {
            scope.launch {
                try {
                    val cfg = host.api.getConfig()
                    if (cfg.enabled) {
                        ArtifactOriginSecurity.normalizeOrigin(cfg.publicOrigin)?.let { origin ->
                            resolvedPublishingOrigin = origin
                        }
                    }
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (_: Exception) {
                    // Fall back to Hub origin isolation when config cannot be fetched.
                } finally {
                    publishingOriginResolved = true
                }
                openValidatedUrl(rawUrl, resolvedPublishingOrigin)
            }
            return
        }
        openValidatedUrl(rawUrl, resolvedPublishingOrigin)
    }

    val published = publishedArtifact
    if (published != null) {
        ArtifactDraftPublishedBody(
            artifact = published,
            isUpdate = draft.isUpdate,
            onCopyLink = { url ->
                copy(url, linkCopiedText)
            },
            onShareLink = { url ->
                val shareIntent = Intent(Intent.ACTION_SEND).apply {
                    type = "text/plain"
                    putExtra(Intent.EXTRA_TEXT, url)
                    putExtra(Intent.EXTRA_SUBJECT, published.title)
                }
                try {
                    context.startActivity(Intent.createChooser(shareIntent, published.title))
                } catch (_: RuntimeException) {
                    // No share target available in headless environments.
                }
            },
            onOpenPage = { url -> openSafeUrl(url) },
            onManagePages = { host?.onOpenPublishedPages?.invoke() },
            modifier = modifier,
        )
        return
    }

    if (declined) {
        ArtifactDraftDeclinedBody(modifier = modifier)
        return
    }

    val bodyScroll = rememberScrollState()
    LaunchedEffect(draftChangedNotice) {
        if (draftChangedNotice) bodyScroll.animateScrollTo(0)
    }

    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(top = Tokens.Space.s)
            .testTag("artifact-draft-card-${draft.draftId}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .weight(1f, fill = full)
                .verticalScroll(bodyScroll),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
        ArtifactOriginLine(
            sourceKind = draft.sourceKind,
            sessionTitle = draft.sourceSessionTitle,
            machineName = draft.sourceMachineName,
            todoTitle = draft.sourceTodoTitle,
            isDraft = true,
        )

        draft.summary?.takeIf(String::isNotBlank)?.let { summary ->
            Text(
                text = summary,
                style = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink2,
            )
        }

        ArtifactDraftMetadataRow(
            networkLevel = draft.networkLevel,
            fileCount = draft.fileCount,
            totalBytes = draft.totalBytes,
            allowDownloads = draft.allowDownloads,
        )

        draft.fallbackReason?.takeIf(String::isNotBlank)?.let { reason ->
            JNotice(
                text = artifactFallbackReasonLabel(reason),
                status = Status.Unknown,
                icon = PersonaIcons.info,
            )
        }

        if (draftChangedNotice) {
            JNotice(
                text = stringResource(DesignR.string.designsystem_web_publishing_draft_changed),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
                modifier = Modifier.testTag("artifact-draft-changed-notice"),
            )
        }

        if (draft.warnings.isNotEmpty()) {
            ArtifactWarningsBox(warnings = draft.warnings)
        }

        ArtifactExpirySelector(
            isUpdate = draft.isUpdate,
            selected = expiryChoice,
            currentExpiresAt = draft.currentExpiresAt,
            currentExpiryLongTerm = draft.currentExpiryLongTerm,
            enabled = busyAction == null,
            onSelect = { expiryChoice = it },
        )

        if (draft.allowAutoUpdateOptIn) {
            ArtifactAutoUpdateOptInRow(
                checked = autoUpdate,
                isAgentSession = draft.sourceKind == ArtifactSourceKind.AgentSession,
                enabled = busyAction == null,
                onCheckedChange = { autoUpdate = it },
            )
        }

        val canEmbedPreview = publishingOriginResolved && ArtifactOriginSecurity.isSafePreviewUrl(
            rawUrl = draft.previewUrl,
            hubOrigins = host?.currentHubOrigins().orEmpty(),
            allowedPublishingOrigin = resolvedPublishingOrigin,
        )
        ArtifactPreviewFrame(
            previewUrl = draft.previewUrl,
            title = draft.title,
            safeToEmbed = canEmbedPreview,
            enabled = busyAction == null,
            onOpenInBrowser = { openSafeUrl(draft.previewUrl) },
            compact = true,
            initialState = initialPreviewState,
            embeddedContent = previewRenderer,
        )

        errorMessage?.takeIf(String::isNotBlank)?.let { err ->
            Text(
                text = err,
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.danger.text,
                modifier = Modifier.testTag("artifact-draft-error"),
            )
        }
        }

        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_decline_action),
                onClick = {
                    val api = host?.api ?: run {
                        errorMessage = draftUnavailableText
                        return@JButton
                    }
                    busyAction = "decline"
                    errorMessage = null
                    scope.launch {
                        try {
                            api.declineDraft(draft.draftId, draft.revision)
                            declined = true
                            onDeclined?.invoke()
                        } catch (cancelled: CancellationException) {
                            throw cancelled
                        } catch (error: Exception) {
                            errorMessage = artifactApiErrorMessage(context, error, draftUnavailableText)
                        } finally {
                            busyAction = null
                        }
                    }
                },
                modifier = Modifier.testTag("artifact-draft-decline"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
                enabled = busyAction == null,
                loading = busyAction == "decline",
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_publish_action),
                onClick = {
                    val api = host?.api ?: run {
                        errorMessage = draftUnavailableText
                        return@JButton
                    }
                    busyAction = "publish"
                    errorMessage = null
                    draftChangedNotice = false
                    scope.launch {
                        try {
                            val result = api.publishDraft(
                                draftId = draft.draftId,
                                request = ArtifactDraftPublishRequest(
                                    expectedRevision = draft.revision,
                                    contentSha256 = draft.contentSha256,
                                    confirmed = true,
                                    expiresInDays = expiryChoice,
                                    autoUpdate = draft.allowAutoUpdateOptIn && autoUpdate,
                                ),
                            )
                            publishedArtifact = result
                            val toastText = if (draft.isUpdate) {
                                context.getString(
                                    DesignR.string.designsystem_web_publishing_version_published_toast,
                                    result.currentVersion,
                                )
                            } else {
                                publishedToastText
                            }
                            feedback?.notice(toastText, FeedbackStyle.Success)
                            onPublished?.invoke(result)
                        } catch (cancelled: CancellationException) {
                            throw cancelled
                        } catch (error: ArtifactsApiException) {
                            if (error.isDraftChanged) {
                                draftChangedNotice = true
                                try {
                                    val latest = api.getDraft(draft.draftId)
                                    val refreshed = latest.toConfirmCardPayload()
                                    draft = refreshed
                                    if (!refreshed.allowAutoUpdateOptIn) autoUpdate = false
                                } catch (cancelled: CancellationException) {
                                    throw cancelled
                                } catch (reloadErr: Exception) {
                                    errorMessage = artifactApiErrorMessage(context, reloadErr, error.message)
                                }
                            } else {
                                errorMessage = artifactApiErrorMessage(context, error, draftUnavailableText)
                            }
                        } catch (error: Exception) {
                            errorMessage = artifactApiErrorMessage(context, error, draftUnavailableText)
                        } finally {
                            busyAction = null
                        }
                    }
                },
                modifier = Modifier.testTag("artifact-draft-publish"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                icon = PersonaIcons.servedPage,
                enabled = busyAction == null,
                loading = busyAction == "publish",
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ArtifactDraftPublishedBody(
    artifact: Artifact,
    isUpdate: Boolean,
    onCopyLink: (String) -> Unit,
    onShareLink: (String) -> Unit,
    onOpenPage: (String) -> Unit,
    onManagePages: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val url = artifact.url?.takeIf(String::isNotBlank)
    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(top = Tokens.Space.s)
            .testTag("artifact-draft-published"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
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
        ArtifactOriginLine(
            sourceKind = artifact.sourceKind,
            sessionTitle = artifact.sourceSessionTitle,
            machineName = artifact.sourceMachineName,
            todoTitle = artifact.sourceTodoTitle,
            isDraft = false,
        )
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
        }
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            if (url != null) {
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_open_page),
                    onClick = { onOpenPage(url) },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.openExternal,
                )
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_copy_link),
                    onClick = { onCopyLink(url) },
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.copy,
                )
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_share_link),
                    onClick = { onShareLink(url) },
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.share,
                )
            }
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_manage_pages),
                onClick = onManagePages,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
            )
        }
    }
}

@Composable
private fun ArtifactDraftDeclinedBody(modifier: Modifier = Modifier) {
    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(top = Tokens.Space.s)
            .testTag("artifact-draft-declined"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        JTag(
            text = stringResource(DesignR.string.designsystem_web_publishing_draft_declined_badge),
            tone = Tone.Neutral,
        )
        Text(
            text = stringResource(DesignR.string.designsystem_web_publishing_draft_declined),
            style = PersonaTheme.type.callout,
            color = PersonaTheme.palette.ink2,
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ArtifactDraftMetadataRow(
    networkLevel: ArtifactNetworkLevel,
    fileCount: Int,
    totalBytes: Long,
    allowDownloads: Boolean,
    modifier: Modifier = Modifier,
) {
    FlowRow(
        modifier = modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        ArtifactNetworkTag(networkLevel)
        JTag(
            text = pluralStringResource(
                DesignR.plurals.designsystem_web_publishing_files_and_size,
                fileCount,
                fileCount,
                formatArtifactBytes(totalBytes),
            ),
            tone = Tone.Neutral,
        )
        JTag(
            text = stringResource(
                if (allowDownloads) DesignR.string.designsystem_web_publishing_downloads_on
                else DesignR.string.designsystem_web_publishing_downloads_off,
            ),
            tone = if (allowDownloads) Tone.Caution else Tone.Neutral,
        )
    }
}

@Composable
fun ArtifactNetworkTag(level: ArtifactNetworkLevel, modifier: Modifier = Modifier) {
    val tone = when (level) {
        ArtifactNetworkLevel.Open -> Tone.Caution
        ArtifactNetworkLevel.Offline -> Tone.Neutral
        else -> Tone.Positive
    }
    JTag(text = artifactNetworkLabel(level), tone = tone, modifier = modifier)
}

/**
 * Isolated embedded preview frame with a clear failure fallback ("Preview couldn't load" with
 * Open in browser and Retry actions) and non-blocking loading, mirroring Web `ArtifactPreviewFrame`.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ArtifactPreviewFrame(
    previewUrl: String,
    title: String,
    safeToEmbed: Boolean,
    enabled: Boolean,
    onOpenInBrowser: () -> Unit,
    modifier: Modifier = Modifier,
    compact: Boolean = true,
    initialState: ArtifactPreviewState = ArtifactPreviewState.Loading,
    embeddedContent: (@Composable (
        url: String,
        attempt: Int,
        onLoaded: () -> Unit,
        onFailed: () -> Unit,
        modifier: Modifier,
    ) -> Unit)? = null,
) {
    val palette = PersonaTheme.palette
    var previewState by remember(previewUrl, initialState) { mutableStateOf(initialState) }
    var attempt by remember(previewUrl) { mutableIntStateOf(0) }

    LaunchedEffect(previewUrl, attempt, previewState, safeToEmbed) {
        if (safeToEmbed && previewState == ArtifactPreviewState.Loading) {
            delay(PREVIEW_LOAD_TIMEOUT_MS)
            if (previewState == ArtifactPreviewState.Loading) {
                previewState = ArtifactPreviewState.Error
            }
        }
    }

    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.sunken)
            .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.controlShape),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(palette.surface)
                .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JIcon(PersonaIcons.servedPage, null, size = Tokens.Size.iconXS, tint = palette.ink2)
            val originLabel = previewUrl.takeIf(String::isNotBlank)?.let {
                ArtifactOriginSecurity.normalizeOrigin(it) ?: it
            }.orEmpty()
            Text(
                text = originLabel.ifBlank {
                    stringResource(DesignR.string.designsystem_web_publishing_preview_isolated_hint)
                },
                style = PersonaTheme.type.caption,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_preview_action),
                onClick = onOpenInBrowser,
                modifier = Modifier.testTag("artifact-draft-preview"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.openExternal,
                enabled = enabled,
            )
        }

        if (safeToEmbed) {
            when (previewState) {
                ArtifactPreviewState.Error -> {
                    ArtifactPreviewErrorFallback(
                        enabled = enabled,
                        onOpenInBrowser = onOpenInBrowser,
                        onRetry = {
                            attempt += 1
                            previewState = ArtifactPreviewState.Loading
                        },
                    )
                }
                ArtifactPreviewState.Loading, ArtifactPreviewState.Ready -> {
                    val frameHeight = if (compact) Tokens.Size.box150 else Tokens.Size.box280
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(frameHeight)
                            .testTag("artifact-preview-frame"),
                        contentAlignment = Alignment.Center,
                    ) {
                        if (embeddedContent != null) {
                            embeddedContent(
                                previewUrl,
                                attempt,
                                { previewState = ArtifactPreviewState.Ready },
                                { previewState = ArtifactPreviewState.Error },
                                Modifier.fillMaxSize(),
                            )
                        } else {
                            EmbeddedArtifactWebView(
                                previewUrl = previewUrl,
                                title = title,
                                attempt = attempt,
                                onLoaded = { previewState = ArtifactPreviewState.Ready },
                                onFailed = { previewState = ArtifactPreviewState.Error },
                                modifier = Modifier.fillMaxSize(),
                            )
                        }
                        if (previewState == ArtifactPreviewState.Loading) {
                            JLoading()
                        }
                    }
                }
            }
        } else if (previewUrl.isNotBlank()) {
            Text(
                text = stringResource(DesignR.string.designsystem_web_publishing_preview_isolated_hint),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
                modifier = Modifier.padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s),
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ArtifactPreviewErrorFallback(
    enabled: Boolean,
    onOpenInBrowser: () -> Unit,
    onRetry: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(Tokens.Space.m)
            .testTag("artifact-preview-error"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Row(
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JIcon(PersonaIcons.servedPage, null, size = Tokens.Size.iconXS, tint = palette.ink3)
            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                Text(
                    text = stringResource(DesignR.string.designsystem_web_publishing_preview_load_failed_title),
                    style = PersonaTheme.type.bodyStrong,
                    color = palette.ink,
                )
                Text(
                    text = stringResource(DesignR.string.designsystem_web_publishing_preview_load_failed_hint),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
        }
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_open_in_browser),
                onClick = onOpenInBrowser,
                modifier = Modifier.testTag("artifact-preview-open-browser"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Small,
                icon = PersonaIcons.openExternal,
                enabled = enabled,
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_retry),
                onClick = onRetry,
                modifier = Modifier.testTag("artifact-preview-retry"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.retry,
                enabled = enabled,
            )
        }
    }
}

@Composable
private fun EmbeddedArtifactWebView(
    previewUrl: String,
    title: String,
    attempt: Int,
    onLoaded: () -> Unit,
    onFailed: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val allowedOrigin = remember(previewUrl) { ArtifactOriginSecurity.normalizeOrigin(previewUrl).orEmpty() }
    key(previewUrl, attempt) {
        var webViewRef by remember { mutableStateOf<WebView?>(null) }
        DisposableEffect(Unit) {
            onDispose {
                webViewRef?.let { view ->
                    view.stopLoading()
                    view.destroy()
                }
                webViewRef = null
            }
        }
        AndroidView(
            modifier = modifier,
            factory = { ctx ->
                var mainFrameFailed = false
                WebView(ctx).apply {
                    contentDescription = title
                    settings.javaScriptEnabled = true
                    settings.domStorageEnabled = true
                    settings.allowFileAccess = false
                    settings.allowContentAccess = false
                    settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                    webViewClient = object : WebViewClient() {
                        override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                            val target = request?.url?.toString() ?: return true
                            val targetOrigin = ArtifactOriginSecurity.normalizeOrigin(target)
                            return allowedOrigin.isEmpty() || targetOrigin != allowedOrigin
                        }

                        override fun onPageFinished(view: WebView?, url: String?) {
                            if (!mainFrameFailed) {
                                val loadedOrigin = ArtifactOriginSecurity.normalizeOrigin(url)
                                if (allowedOrigin.isNotEmpty() && loadedOrigin == allowedOrigin) {
                                    onLoaded()
                                }
                            }
                        }

                        override fun onReceivedError(
                            view: WebView?,
                            request: WebResourceRequest?,
                            error: WebResourceError?,
                        ) {
                            if (request?.isForMainFrame == true) {
                                mainFrameFailed = true
                                onFailed()
                            }
                        }

                        override fun onReceivedHttpError(
                            view: WebView?,
                            request: WebResourceRequest?,
                            errorResponse: WebResourceResponse?,
                        ) {
                            if (request?.isForMainFrame == true && (errorResponse?.statusCode ?: 0) >= 400) {
                                mainFrameFailed = true
                                onFailed()
                            }
                        }

                        override fun onReceivedSslError(
                            view: WebView?,
                            handler: SslErrorHandler?,
                            error: SslError?,
                        ) {
                            handler?.cancel()
                            mainFrameFailed = true
                            onFailed()
                        }

                        override fun onRenderProcessGone(
                            view: WebView?,
                            detail: RenderProcessGoneDetail?,
                        ): Boolean {
                            mainFrameFailed = true
                            onFailed()
                            return true
                        }
                    }
                    webViewRef = this
                    loadUrl(previewUrl)
                }
            },
        )
    }
}

@Composable
fun ArtifactPreviewBar(
    previewUrl: String,
    enabled: Boolean,
    onOpenPreview: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.sunken)
            .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.controlShape)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JIcon(PersonaIcons.servedPage, null, size = Tokens.Size.iconXS, tint = palette.ink2)
            val originLabel = previewUrl.takeIf(String::isNotBlank)?.let {
                ArtifactOriginSecurity.normalizeOrigin(it) ?: it
            }.orEmpty()
            Text(
                text = originLabel.ifBlank {
                    stringResource(DesignR.string.designsystem_web_publishing_preview_isolated_hint)
                },
                style = PersonaTheme.type.caption,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_preview_action),
                onClick = onOpenPreview,
                modifier = Modifier.testTag("artifact-draft-preview"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.openExternal,
                enabled = enabled,
            )
        }
        if (previewUrl.isNotBlank()) {
            Text(
                text = stringResource(DesignR.string.designsystem_web_publishing_preview_isolated_hint),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ArtifactExpirySelector(
    isUpdate: Boolean,
    selected: Int?,
    currentExpiresAt: String?,
    currentExpiryLongTerm: Boolean,
    enabled: Boolean,
    onSelect: (Int?) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.sunken)
            .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.controlShape)
            .padding(Tokens.Space.m),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Text(
            text = stringResource(DesignR.string.designsystem_web_publishing_lifetime_label),
            style = PersonaTheme.type.labelSmall,
            color = palette.ink,
        )
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            if (isUpdate) {
                JChip(
                    text = stringResource(DesignR.string.designsystem_web_publishing_keep_current_lifetime),
                    selected = selected == null,
                    onClick = if (enabled) ({ onSelect(null) }) else null,
                    modifier = Modifier.testTag("artifact-expiry-keep"),
                )
            }
            for (days in ARTIFACT_EXPIRY_CHOICES) {
                JChip(
                    text = artifactExpiryLabel(days),
                    selected = selected == days,
                    onClick = if (enabled) ({ onSelect(days) }) else null,
                    modifier = Modifier.testTag("artifact-expiry-$days"),
                )
            }
        }
        if (isUpdate) {
            ArtifactExpiryUpdateNote(
                selected = selected,
                currentExpiresAt = currentExpiresAt,
                currentExpiryLongTerm = currentExpiryLongTerm,
            )
        }
    }
}

@Composable
private fun ArtifactExpiryUpdateNote(
    selected: Int?,
    currentExpiresAt: String?,
    currentExpiryLongTerm: Boolean,
) {
    val palette = PersonaTheme.palette
    val currentText = when {
        currentExpiryLongTerm -> stringResource(DesignR.string.designsystem_web_publishing_expiry_long_term)
        !currentExpiresAt.isNullOrBlank() -> formatArtifactTimestamp(currentExpiresAt)
        else -> ""
    }
    val keepsCurrent = selected == null || (currentExpiryLongTerm && selected == 0)
    if (keepsCurrent) {
        Text(
            text = if (currentText.isNotEmpty()) {
                stringResource(DesignR.string.designsystem_web_publishing_expiry_keeps_current, currentText)
            } else {
                stringResource(DesignR.string.designsystem_web_publishing_expiry_keeps_current_generic)
            },
            style = PersonaTheme.type.caption,
            color = palette.ink3,
            modifier = Modifier.testTag("artifact-expiry-note-keep"),
        )
    } else {
        val target = artifactExpiryLabel(selected)
        val message = if (currentText.isNotEmpty()) {
            stringResource(DesignR.string.designsystem_web_publishing_expiry_changes_from_to, currentText, target)
        } else {
            stringResource(DesignR.string.designsystem_web_publishing_expiry_changes_to, target)
        }
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(PersonaTheme.shapes.controlShape)
                .background(palette.surface)
                .border(Tokens.Size.line, palette.caution, PersonaTheme.shapes.controlShape)
                .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                .testTag("artifact-expiry-note-change"),
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JIcon(PersonaIcons.info, null, size = Tokens.Size.markS, tint = palette.cautionText)
            Text(
                text = message,
                style = PersonaTheme.type.caption,
                color = palette.cautionText,
                modifier = Modifier.weight(1f),
            )
        }
    }
}

@Composable
fun ArtifactAutoUpdateOptInRow(
    checked: Boolean,
    isAgentSession: Boolean,
    enabled: Boolean,
    onCheckedChange: (Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    Row(
        modifier = modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .clickable(enabled = enabled, role = Role.Checkbox) { onCheckedChange(!checked) }
            .padding(vertical = Tokens.Space.xs)
            .testTag("artifact-draft-auto-update"),
        verticalAlignment = Alignment.Top,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JCheckbox(checked = checked, onCheckedChange = null, enabled = enabled)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            Text(
                text = stringResource(
                    if (isAgentSession) DesignR.string.designsystem_web_publishing_auto_update_opt_in_agent
                    else DesignR.string.designsystem_web_publishing_auto_update_opt_in,
                ),
                style = PersonaTheme.type.callout,
                color = palette.ink,
            )
            Text(
                text = stringResource(
                    if (isAgentSession) DesignR.string.designsystem_web_publishing_auto_update_opt_in_agent_hint
                    else DesignR.string.designsystem_web_publishing_auto_update_opt_in_hint,
                ),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
        }
    }
}

@Composable
fun ArtifactWarningsBox(
    warnings: List<ArtifactWarning>,
    modifier: Modifier = Modifier,
) {
    if (warnings.isEmpty()) return
    val palette = PersonaTheme.palette
    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.sunken)
            .border(Tokens.Size.line, palette.caution, PersonaTheme.shapes.controlShape)
            .padding(Tokens.Space.m)
            .testTag("artifact-warnings-box"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JIcon(PersonaIcons.error, null, size = Tokens.Size.markS, tint = palette.cautionText)
            Text(
                text = stringResource(DesignR.string.designsystem_web_publishing_warnings_heading),
                style = PersonaTheme.type.labelSmall,
                color = palette.cautionText,
            )
        }
        warnings.take(8).forEach { warning ->
            val lineText = if (warning.kind == "secret_suspected") {
                val file = warning.file?.takeIf(String::isNotBlank) ?: "index.html"
                val line = warning.line ?: 0
                stringResource(DesignR.string.designsystem_web_publishing_warning_secret_line, file, line)
            } else {
                val prefix = warning.file?.takeIf(String::isNotBlank)?.let { "$it: " }.orEmpty()
                "$prefix${warning.message?.takeIf(String::isNotBlank) ?: warning.kind}"
            }
            Text(
                text = lineText,
                style = PersonaTheme.type.caption,
                color = palette.ink,
            )
            warning.snippet?.takeIf(String::isNotBlank)?.let { snippet ->
                Text(
                    text = snippet,
                    style = PersonaTheme.type.code,
                    color = palette.ink2,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
fun ArtifactOriginLine(
    sourceKind: ArtifactSourceKind,
    sessionTitle: String?,
    machineName: String?,
    todoTitle: String?,
    isDraft: Boolean,
    modifier: Modifier = Modifier,
) {
    if (sourceKind != ArtifactSourceKind.AgentSession) return
    val sessionLabel = sessionTitle?.trim()?.takeIf(String::isNotEmpty)
        ?: stringResource(DesignR.string.designsystem_web_publishing_origin_agent_fallback)
    val machineLabel = machineName?.trim().orEmpty()
    val base = when {
        isDraft && machineLabel.isNotEmpty() -> stringResource(
            DesignR.string.designsystem_web_publishing_origin_drafted_agent_on,
            sessionLabel,
            machineLabel,
        )
        isDraft -> stringResource(
            DesignR.string.designsystem_web_publishing_origin_drafted_agent,
            sessionLabel,
        )
        machineLabel.isNotEmpty() -> stringResource(
            DesignR.string.designsystem_web_publishing_origin_published_agent_on,
            sessionLabel,
            machineLabel,
        )
        else -> stringResource(
            DesignR.string.designsystem_web_publishing_origin_published_agent,
            sessionLabel,
        )
    }
    val todoSuffix = todoTitle?.trim()?.takeIf(String::isNotEmpty)?.let {
        " · ${stringResource(DesignR.string.designsystem_web_publishing_origin_task, it)}"
    }.orEmpty()
    Row(
        modifier = modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        JIcon(PersonaIcons.agents, null, size = Tokens.Size.markS, tint = PersonaTheme.palette.ink3)
        Text(
            text = "$base$todoSuffix",
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
fun artifactNetworkLabel(level: ArtifactNetworkLevel): String = when (level) {
    ArtifactNetworkLevel.Offline -> stringResource(DesignR.string.designsystem_web_publishing_net_offline)
    ArtifactNetworkLevel.Open -> stringResource(DesignR.string.designsystem_web_publishing_net_open)
    else -> stringResource(DesignR.string.designsystem_web_publishing_net_standard)
}

@Composable
fun artifactNetworkHint(level: ArtifactNetworkLevel): String = when (level) {
    ArtifactNetworkLevel.Offline -> stringResource(DesignR.string.designsystem_web_publishing_net_offline_hint)
    ArtifactNetworkLevel.Open -> stringResource(DesignR.string.designsystem_web_publishing_net_open_hint)
    else -> stringResource(DesignR.string.designsystem_web_publishing_net_standard_hint)
}

@Composable
fun artifactExpiryLabel(days: Int): String = when (days) {
    1 -> stringResource(DesignR.string.designsystem_web_publishing_expiry_1d)
    30 -> stringResource(DesignR.string.designsystem_web_publishing_expiry_30d)
    0 -> stringResource(DesignR.string.designsystem_web_publishing_expiry_long_term)
    else -> stringResource(DesignR.string.designsystem_web_publishing_expiry_7d)
}

@Composable
fun artifactFallbackReasonLabel(reason: String): String = when (reason) {
    "conversation_changed" -> stringResource(DesignR.string.designsystem_web_publishing_fallback_conversation_changed)
    "network_widened", "network_escalated" ->
        stringResource(DesignR.string.designsystem_web_publishing_fallback_network_widened)
    "downloads_enabled", "downloads_escalated" ->
        stringResource(DesignR.string.designsystem_web_publishing_fallback_downloads_enabled)
    "secret_suspected", "secret_warning" ->
        stringResource(DesignR.string.designsystem_web_publishing_fallback_secret_suspected)
    "auto_update_off" -> stringResource(DesignR.string.designsystem_web_publishing_fallback_auto_update_off)
    else -> stringResource(DesignR.string.designsystem_web_publishing_fallback_generic)
}

/** Formats an ISO-8601 timestamp into the device's localized medium date + short time. */
fun formatArtifactTimestamp(raw: String): String {
    val instant = runCatching { Instant.parse(raw) }.getOrNull() ?: return raw
    return DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM, FormatStyle.SHORT)
        .withZone(ZoneId.systemDefault())
        .format(instant)
}
