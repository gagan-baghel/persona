package persona.feature.assistant.artifacts

import android.content.ActivityNotFoundException
import android.content.Intent
import android.net.Uri
import androidx.activity.compose.LocalActivityResultRegistryOwner
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactDraft
import persona.core.contracts.ArtifactDraftDetailResponse
import persona.core.contracts.ArtifactStateExportResult
import persona.core.contracts.ArtifactStateScopeTarget
import persona.core.contracts.ArtifactsApiException
import persona.core.contracts.api.ArtifactsApi
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JChip
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberCopy
import persona.core.domain.artifacts.ArtifactFilter
import persona.core.domain.artifacts.ArtifactOriginSecurity
import persona.core.domain.artifacts.PublishedPagesState
import persona.core.domain.artifacts.PublishedPagesStore
import persona.core.domain.artifacts.formatArtifactBytes
import persona.feature.chat.ArtifactNetworkTag
import persona.feature.chat.ArtifactOriginLine
import persona.feature.chat.artifactApiErrorMessage
import persona.core.designsystem.R as DesignR

/**
 * Full native Published Pages management screen, mirroring `web/src/views/artifacts/PublishedPages.tsx`.
 */
@Composable
fun PublishedPagesScreen(
    api: ArtifactsApi?,
    hubOrigin: String = "",
    hubOrigins: () -> Set<String> = { emptySet() },
    onBack: (() -> Unit)? = null,
    onOpenExternalUrl: ((String) -> Unit)? = null,
    onOpenOwnerUrl: ((String) -> Unit)? = null,
    onExportJsonFile: (suspend (ArtifactStateExportResult) -> Boolean)? = null,
) {
    if (api == null) {
        JListPage(
            title = stringResource(DesignR.string.designsystem_web_publishing_page_title),
            onBack = onBack,
        ) {
            item(key = "demo-unavailable") {
                JEmptyState(
                    title = stringResource(DesignR.string.designsystem_web_publishing_disabled_title),
                    description = stringResource(DesignR.string.designsystem_web_publishing_demo_unavailable),
                    icon = PersonaIcons.servedPage,
                )
            }
        }
        return
    }

    val store = remember(api) { PublishedPagesStore(api) }
    val state by store.state.collectAsStateWithLifecycle()
    LaunchedEffect(store) { store.load(isRefresh = false) }

    PublishedPagesScreenContent(
        api = api,
        store = store,
        state = state,
        hubOrigin = hubOrigin,
        hubOrigins = hubOrigins,
        onBack = onBack,
        onOpenExternalUrl = onOpenExternalUrl,
        onOpenOwnerUrl = onOpenOwnerUrl,
        onExportJsonFile = onExportJsonFile,
    )
}

@Composable
internal fun PublishedPagesScreenContent(
    api: ArtifactsApi,
    store: PublishedPagesStore,
    state: PublishedPagesState,
    hubOrigin: String = "",
    hubOrigins: () -> Set<String> = { emptySet() },
    onBack: (() -> Unit)? = null,
    onOpenExternalUrl: ((String) -> Unit)? = null,
    onOpenOwnerUrl: ((String) -> Unit)? = null,
    onExportJsonFile: (suspend (ArtifactStateExportResult) -> Boolean)? = null,
) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val uriHandler = LocalUriHandler.current
    val feedback = LocalAppFeedback.current
    val copy = rememberCopy()
    val toolbarColor = PersonaTheme.palette.surfaceOpaque.toArgb()

    var actionError by remember { mutableStateOf<String?>(null) }
    var extendingArtifact by remember { mutableStateOf<Artifact?>(null) }
    var versionsArtifact by remember { mutableStateOf<Artifact?>(null) }
    var revokingArtifact by remember { mutableStateOf<Artifact?>(null) }
    var dataArtifactId by remember { mutableStateOf<String?>(null) }
    var deletingArtifactId by remember { mutableStateOf<String?>(null) }
    var deleteBusy by remember { mutableStateOf(false) }
    var deleteExportBusy by remember { mutableStateOf(false) }
    var deleteExported by remember { mutableStateOf(false) }
    var deleteError by remember { mutableStateOf<String?>(null) }
    var signOutAllOpen by remember { mutableStateOf(false) }
    var signOutAllBusy by remember { mutableStateOf(false) }
    var signOutAllError by remember { mutableStateOf<String?>(null) }
    var uploadOpen by remember { mutableStateOf(false) }
    var updatingArtifact by remember { mutableStateOf<Artifact?>(null) }
    var previewTarget by remember { mutableStateOf<Pair<String, String>?>(null) }
    var reviewDraft by remember { mutableStateOf<ArtifactDraftDetailResponse?>(null) }

    var pendingExportPayload by remember { mutableStateOf<ArtifactStateExportResult?>(null) }
    var pendingExportDeferred by remember { mutableStateOf<CompletableDeferred<Boolean>?>(null) }

    val exportDocumentLauncher = if (LocalActivityResultRegistryOwner.current != null) {
        rememberLauncherForActivityResult(
            ActivityResultContracts.CreateDocument("application/json"),
        ) { uri: Uri? ->
            val payload = pendingExportPayload
            val deferred = pendingExportDeferred
            pendingExportPayload = null
            pendingExportDeferred = null
            if (payload == null || deferred == null) return@rememberLauncherForActivityResult
            if (uri == null) {
                val _ = deferred.complete(false)
                return@rememberLauncherForActivityResult
            }
            scope.launch {
                try {
                    withContext(Dispatchers.IO) {
                        val out = context.contentResolver.openOutputStream(uri)
                            ?: throw java.io.IOException("Unable to open output stream")
                        out.use { it.write(payload.bytes) }
                    }
                    val _ = deferred.complete(true)
                } catch (cancelled: CancellationException) {
                    deferred.cancel(cancelled)
                    throw cancelled
                } catch (error: Exception) {
                    val _ = deferred.completeExceptionally(error)
                }
            }
        }
    } else {
        null
    }

    val linkCopiedText = stringResource(DesignR.string.designsystem_web_publishing_link_copied)
    val unsafeOriginText = stringResource(DesignR.string.designsystem_web_publishing_preview_unsafe_origin)
    val unsafeSignInUrlText = stringResource(DesignR.string.designsystem_web_publishing_sign_in_unsafe_url)
    val previewUnavailableText = stringResource(DesignR.string.designsystem_web_publishing_preview_unavailable)
    val autoUpdateOffText = stringResource(DesignR.string.designsystem_web_publishing_auto_update_disabled_toast)
    val republishedToastText = stringResource(DesignR.string.designsystem_web_publishing_republished_toast)
    val draftDeclinedText = stringResource(DesignR.string.designsystem_web_publishing_draft_declined)
    val signedOutAllToastText = stringResource(DesignR.string.designsystem_web_publishing_sign_out_all_pages_toast)
    val permanentDeletedToastText = stringResource(DesignR.string.designsystem_web_publishing_permanent_deleted_toast)
    val exportedToastText = stringResource(DesignR.string.designsystem_web_publishing_state_exported_toast)

    fun reportFailure(error: Throwable) {
        val message = publishedPageErrorMessage(context, error)
        actionError = message
        feedback?.notice(message, FeedbackStyle.Error)
    }

    fun isSafePreviewUrl(rawUrl: String): Boolean {
        if (rawUrl.isBlank()) return false
        return ArtifactOriginSecurity.isSafePreviewUrl(
            rawUrl,
            hubOrigin = hubOrigin,
            allowedPublishingOrigin = state.config?.publicOrigin.orEmpty(),
            hubOrigins = hubOrigins(),
        )
    }

    suspend fun exportJsonFile(export: ArtifactStateExportResult): Boolean {
        if (onExportJsonFile != null) {
            return onExportJsonFile(export)
        }
        val launcher = exportDocumentLauncher
        if (launcher == null) {
            return withContext(Dispatchers.IO) {
                shareExportedJsonViaFileProvider(context, export)
            }
        }
        val previous = pendingExportDeferred
        if (previous != null && !previous.isCompleted) {
            val _ = previous.complete(false)
        }
        val deferred = CompletableDeferred<Boolean>()
        pendingExportPayload = export
        pendingExportDeferred = deferred
        return try {
            try {
                launcher.launch(sanitizeExportFileName(export.filename))
            } catch (_: ActivityNotFoundException) {
                if (pendingExportDeferred === deferred) {
                    pendingExportPayload = null
                    pendingExportDeferred = null
                }
                val _ = deferred.complete(false)
                return withContext(Dispatchers.IO) {
                    shareExportedJsonViaFileProvider(context, export)
                }
            }
            deferred.await()
        } finally {
            if (pendingExportDeferred === deferred) {
                pendingExportPayload = null
                pendingExportDeferred = null
            }
        }
    }

    fun launchAction(block: suspend () -> Unit) {
        scope.launch {
            try {
                block()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                reportFailure(error)
            }
        }
    }

    fun openSafeUrl(rawUrl: String, isClaimUrl: Boolean) {
        if (rawUrl.isBlank()) {
            actionError = previewUnavailableText
            return
        }
        val allowedOrigin = state.config?.publicOrigin.orEmpty()
        val allHubOrigins = hubOrigins()
        val safe = if (isClaimUrl) {
            ArtifactOriginSecurity.isSafeClaimUrl(
                rawUrl,
                hubOrigin = hubOrigin,
                allowedPublishingOrigin = allowedOrigin,
                hubOrigins = allHubOrigins,
            )
        } else {
            ArtifactOriginSecurity.isSafePreviewUrl(
                rawUrl,
                hubOrigin = hubOrigin,
                allowedPublishingOrigin = allowedOrigin,
                hubOrigins = allHubOrigins,
            )
        }
        if (!safe) {
            val message = if (isClaimUrl) unsafeSignInUrlText else unsafeOriginText
            actionError = message
            feedback?.notice(message, FeedbackStyle.Error)
            return
        }
        actionError = null
        if (isClaimUrl) {
            val ownerHandler = onOpenOwnerUrl ?: onOpenExternalUrl
            if (ownerHandler != null) {
                ownerHandler(rawUrl)
            } else {
                try {
                    openUrlInCustomTabOrBrowser(
                        context = context,
                        url = rawUrl,
                        toolbarColor = toolbarColor,
                        disableShare = true,
                    )
                } catch (error: Exception) {
                    reportFailure(error)
                }
            }
        } else if (onOpenExternalUrl != null) {
            onOpenExternalUrl(rawUrl)
        } else {
            try {
                uriHandler.openUri(rawUrl)
            } catch (error: Exception) {
                reportFailure(error)
            }
        }
    }

    fun shareUrl(url: String, title: String) {
        val intent = Intent(Intent.ACTION_SEND).apply {
            type = "text/plain"
            putExtra(Intent.EXTRA_TEXT, url)
            putExtra(Intent.EXTRA_SUBJECT, title)
        }
        try {
            context.startActivity(Intent.createChooser(intent, title))
        } catch (error: Exception) {
            reportFailure(error)
        }
    }

    val cardActions = remember(store, state.config, hubOrigin, hubOrigins, onOpenExternalUrl, onOpenOwnerUrl, toolbarColor) {
        PublishedPageCardActions(
            onOpenPage = { artifact ->
                launchAction {
                    val target = store.fetchOwnerOpenTarget(artifact)
                    openSafeUrl(target.url, isClaimUrl = target.isClaimUrl)
                }
            },
            onCopyLink = { artifact ->
                launchAction {
                    val url = store.fetchShareLink(artifact.artifactId)
                    actionError = null
                    copy(url, linkCopiedText)
                }
            },
            onShareLink = { artifact ->
                launchAction {
                    val url = store.fetchShareLink(artifact.artifactId)
                    actionError = null
                    shareUrl(url, artifact.title)
                }
            },
            onOpenPreview = { artifact ->
                launchAction {
                    val url = store.fetchPreviewUrl(artifact.artifactId)
                    if (url.isBlank()) {
                        actionError = previewUnavailableText
                    } else if (!isSafePreviewUrl(url)) {
                        actionError = unsafeOriginText
                        feedback?.notice(unsafeOriginText, FeedbackStyle.Error)
                    } else {
                        actionError = null
                        previewTarget = artifact.title to url
                    }
                }
            },
            onOpenData = { artifact ->
                actionError = null
                dataArtifactId = artifact.artifactId
            },
            onUploadNewVersion = { artifact ->
                actionError = null
                updatingArtifact = artifact
            },
            onExtendExpiry = { artifact -> extendingArtifact = artifact },
            onDisableAutoUpdate = { artifact ->
                launchAction {
                    store.disableAutoUpdate(artifact)
                    actionError = null
                    feedback?.notice(autoUpdateOffText, FeedbackStyle.Success)
                }
            },
            onOpenVersions = { artifact -> versionsArtifact = artifact },
            onRevoke = { artifact -> revokingArtifact = artifact },
            onRepublish = { artifact ->
                launchAction {
                    store.republish(artifact, 7)
                    actionError = null
                    feedback?.notice(republishedToastText, FeedbackStyle.Success)
                }
            },
            onPermanentDelete = { artifact ->
                actionError = null
                deleteError = null
                deleteExported = false
                deletingArtifactId = artifact.artifactId
            },
            onCopyUrl = { url -> copy(url, linkCopiedText) },
            onShareUrl = { url, title -> shareUrl(url, title) },
        )
    }

    JListPage(
        title = stringResource(DesignR.string.designsystem_web_publishing_page_title),
        subtitle = state.config?.takeIf { state.enabled }?.publicOrigin?.takeIf(String::isNotBlank),
        onBack = onBack,
        refreshing = state.refreshing,
        onRefresh = { scope.launch { store.load(isRefresh = true) } },
        actions = {
            if (state.enabled) {
                JIconButton(
                    icon = PersonaIcons.add,
                    contentDescription = stringResource(DesignR.string.designsystem_web_publishing_upload_action),
                    onClick = { uploadOpen = true },
                    modifier = Modifier.testTag("published-pages-upload"),
                )
            }
            JIconButton(
                icon = PersonaIcons.retry,
                contentDescription = stringResource(DesignR.string.designsystem_web_publishing_refresh),
                onClick = { scope.launch { store.load(isRefresh = true) } },
                enabled = !state.loading && !state.refreshing,
                modifier = Modifier.testTag("published-pages-refresh"),
            )
        },
    ) {
        when {
            state.loading -> {
                item(key = "loading") { JLoading() }
            }
            state.needsApproval -> {
                item(key = "needs-approval") {
                    JEmptyState(
                        title = stringResource(DesignR.string.designsystem_web_publishing_owner_enrollment_title),
                        description = stringResource(DesignR.string.designsystem_web_publishing_owner_enrollment_detail),
                        icon = PersonaIcons.locked,
                        action = {
                            JButton(
                                text = stringResource(DesignR.string.designsystem_web_publishing_retry),
                                onClick = { scope.launch { store.load(isRefresh = true) } },
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Medium,
                            )
                        },
                    )
                }
            }
            state.unsupportedHub || (state.config != null && !state.enabled) -> {
                item(key = "disabled") {
                    JEmptyState(
                        title = stringResource(DesignR.string.designsystem_web_publishing_disabled_title),
                        description = stringResource(DesignR.string.designsystem_web_publishing_disabled_detail),
                        icon = PersonaIcons.servedPage,
                    )
                }
            }
            state.error != null -> {
                val loadError = state.error.orEmpty()
                item(key = "load-error") {
                    JNotice(
                        text = loadError,
                        status = Status.Offline,
                        icon = PersonaIcons.error,
                        actionLabel = stringResource(DesignR.string.designsystem_web_publishing_retry),
                        onAction = { scope.launch { store.load(isRefresh = true) } },
                    )
                }
            }
            else -> {
                if (state.globallyPaused) {
                    item(key = "globally-paused") {
                        JNotice(
                            text = stringResource(DesignR.string.designsystem_web_publishing_paused_banner),
                            status = Status.NeedsYou,
                            icon = PersonaIcons.error,
                            modifier = Modifier.testTag("published-pages-paused-banner"),
                        )
                    }
                }
                actionError?.let { err ->
                    item(key = "action-error") {
                        JNotice(text = err, status = Status.Offline, icon = PersonaIcons.error)
                    }
                }
                if (state.pendingDrafts.isNotEmpty()) {
                    item(key = "pending-drafts-header") {
                        JSectionHeader(
                            title = stringResource(DesignR.string.designsystem_web_publishing_pending_drafts_heading),
                            count = state.pendingDrafts.size,
                        )
                    }
                    items(state.pendingDrafts.size, key = { "draft-${state.pendingDrafts[it].draftId}" }) { index ->
                        val draft = state.pendingDrafts[index]
                        PendingDraftRowCard(
                            draft = draft,
                            onReview = {
                                launchAction {
                                    reviewDraft = store.loadDraftDetail(draft.draftId)
                                }
                            },
                            onDecline = {
                                launchAction {
                                    store.declineDraft(draft)
                                    feedback?.notice(draftDeclinedText, FeedbackStyle.Info)
                                }
                            },
                        )
                    }
                }
                item(key = "search-and-filters") {
                    PublishedPagesFilters(
                        query = state.query,
                        filter = state.filter,
                        counts = state.counts,
                        origin = state.config?.publicOrigin.orEmpty(),
                        onQueryChange = store::setQuery,
                        onFilterChange = store::setFilter,
                        onSignOutAllPages = {
                            signOutAllError = null
                            signOutAllOpen = true
                        },
                    )
                }
                val visible = state.filteredArtifacts
                if (visible.isEmpty()) {
                    item(key = "empty") {
                        val filteredEmpty = state.query.isNotBlank() || state.filter != ArtifactFilter.All
                        JEmptyState(
                            title = stringResource(
                                if (filteredEmpty) DesignR.string.designsystem_web_publishing_empty_filtered
                                else DesignR.string.designsystem_web_publishing_empty_title,
                            ),
                            description = if (filteredEmpty) "" else stringResource(DesignR.string.designsystem_web_publishing_empty_detail),
                            icon = if (filteredEmpty) PersonaIcons.search else PersonaIcons.servedPage,
                        )
                    }
                } else {
                    items(visible.size, key = { visible[it].artifactId }) { index ->
                        val artifact = visible[index]
                        PublishedPageCard(
                            artifact = artifact,
                            busy = state.busyArtifactId == artifact.artifactId,
                            republishedUrl = state.republishedLinks[artifact.artifactId],
                            actions = cardActions,
                            modifier = Modifier.padding(bottom = Tokens.Space.s),
                        )
                    }
                }
            }
        }
    }

    val dataArtifact = dataArtifactId?.let { id -> state.artifacts.firstOrNull { it.artifactId == id } }
    val deletingArtifact = deletingArtifactId?.let { id -> state.artifacts.firstOrNull { it.artifactId == id } }

    PublishedPagesOverlays(
        api = api,
        store = store,
        state = state,
        extendingArtifact = extendingArtifact,
        versionsArtifact = versionsArtifact,
        revokingArtifact = revokingArtifact,
        dataArtifact = dataArtifact,
        deletingArtifact = deletingArtifact,
        deleteBusy = deleteBusy,
        deleteExportBusy = deleteExportBusy,
        deleteExported = deleteExported,
        deleteError = deleteError,
        signOutAllOpen = signOutAllOpen,
        signOutAllBusy = signOutAllBusy,
        signOutAllError = signOutAllError,
        previewTarget = previewTarget,
        uploadOpen = uploadOpen,
        updatingArtifact = updatingArtifact,
        reviewDraft = reviewDraft,
        isSafePreviewUrl = ::isSafePreviewUrl,
        onOpenSafeUrl = ::openSafeUrl,
        onCopyUrl = { url -> copy(url, linkCopiedText) },
        onShareUrl = ::shareUrl,
        onExportJson = ::exportJsonFile,
        onLaunchAction = ::launchAction,
        onDismissExtend = { extendingArtifact = null },
        onDismissVersions = { versionsArtifact = null },
        onDismissRevoke = { revokingArtifact = null },
        onDismissData = { dataArtifactId = null },
        onExportBeforeDelete = { target ->
            if (!deleteExportBusy && !deleteBusy) {
                deleteExportBusy = true
                deleteError = null
                scope.launch {
                    try {
                        val exported = store.exportState(target.artifactId, ArtifactStateScopeTarget.All)
                        val saved = exportJsonFile(exported)
                        if (saved) {
                            deleteExported = true
                            feedback?.notice(exportedToastText, FeedbackStyle.Success)
                        }
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        deleteError = publishedPageExportErrorMessage(context, error)
                    } finally {
                        deleteExportBusy = false
                    }
                }
            }
        },
        onConfirmPermanentDelete = { target ->
            if (!deleteBusy && !deleteExportBusy) {
                deleteBusy = true
                deleteError = null
                scope.launch {
                    try {
                        val _ = store.permanentDelete(target)
                        deletingArtifactId = null
                        deleteExported = false
                        feedback?.notice(permanentDeletedToastText, FeedbackStyle.Success)
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        deleteError = publishedPageErrorMessage(context, error)
                        if (error is ArtifactsApiException &&
                            (error.isRevisionConflict || error.isNotRevoked || error.isNotFound)
                        ) {
                            store.load(isRefresh = true)
                        }
                    } finally {
                        deleteBusy = false
                    }
                }
            }
        },
        onDismissPermanentDelete = {
            if (!deleteBusy && !deleteExportBusy) {
                deletingArtifactId = null
                deleteError = null
            }
        },
        onConfirmSignOutAll = {
            if (!signOutAllBusy) {
                signOutAllBusy = true
                signOutAllError = null
                scope.launch {
                    try {
                        val _ = store.revokeAllOwnerSessions()
                        signOutAllOpen = false
                        feedback?.notice(signedOutAllToastText, FeedbackStyle.Success)
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        signOutAllError = publishedPageErrorMessage(context, error)
                    } finally {
                        signOutAllBusy = false
                    }
                }
            }
        },
        onDismissSignOutAll = {
            if (!signOutAllBusy) {
                signOutAllOpen = false
                signOutAllError = null
            }
        },
        onDismissPreview = { previewTarget = null },
        onDismissUpload = {
            uploadOpen = false
            updatingArtifact = null
        },
        onDismissReview = { reviewDraft = null },
    )
}

@Composable
private fun PublishedPagesOverlays(
    api: ArtifactsApi,
    store: PublishedPagesStore,
    state: PublishedPagesState,
    extendingArtifact: Artifact?,
    versionsArtifact: Artifact?,
    revokingArtifact: Artifact?,
    dataArtifact: Artifact?,
    deletingArtifact: Artifact?,
    deleteBusy: Boolean,
    deleteExportBusy: Boolean,
    deleteExported: Boolean,
    deleteError: String?,
    signOutAllOpen: Boolean,
    signOutAllBusy: Boolean,
    signOutAllError: String?,
    previewTarget: Pair<String, String>?,
    uploadOpen: Boolean,
    updatingArtifact: Artifact?,
    reviewDraft: ArtifactDraftDetailResponse?,
    isSafePreviewUrl: (String) -> Boolean,
    onOpenSafeUrl: (String, Boolean) -> Unit,
    onCopyUrl: (String) -> Unit,
    onShareUrl: (String, String) -> Unit,
    onExportJson: suspend (ArtifactStateExportResult) -> Boolean,
    onLaunchAction: (suspend () -> Unit) -> Unit,
    onDismissExtend: () -> Unit,
    onDismissVersions: () -> Unit,
    onDismissRevoke: () -> Unit,
    onDismissData: () -> Unit,
    onExportBeforeDelete: (Artifact) -> Unit,
    onConfirmPermanentDelete: (Artifact) -> Unit,
    onDismissPermanentDelete: () -> Unit,
    onConfirmSignOutAll: () -> Unit,
    onDismissSignOutAll: () -> Unit,
    onDismissPreview: () -> Unit,
    onDismissUpload: () -> Unit,
    onDismissReview: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val feedback = LocalAppFeedback.current
    val expiryUpdatedText = stringResource(DesignR.string.designsystem_web_publishing_expiry_updated)
    val revokedToastText = stringResource(DesignR.string.designsystem_web_publishing_revoked_toast)
    val publishedToastText = stringResource(DesignR.string.designsystem_web_publishing_published_toast)
    val draftDeclinedText = stringResource(DesignR.string.designsystem_web_publishing_draft_declined)

    extendingArtifact?.let { target ->
        ArtifactExpirySheet(
            artifact = target,
            busy = state.busyArtifactId == target.artifactId,
            onSelectDays = { days ->
                onLaunchAction {
                    store.extendExpiry(target, days)
                    onDismissExtend()
                    feedback?.notice(expiryUpdatedText, FeedbackStyle.Success)
                }
            },
            onDismiss = onDismissExtend,
        )
    }

    versionsArtifact?.let { target ->
        ArtifactVersionsSheet(
            artifact = target,
            loadVersions = store::loadVersions,
            onRestore = { art, version ->
                store.restoreVersion(art, version)
                val restoredText = context.getString(DesignR.string.designsystem_web_publishing_restored_toast, version)
                feedback?.notice(restoredText, FeedbackStyle.Success)
            },
            onDismiss = onDismissVersions,
        )
    }

    revokingArtifact?.let { target ->
        RevokeArtifactDialog(
            artifact = target,
            busy = state.busyArtifactId == target.artifactId,
            onConfirm = {
                onLaunchAction {
                    store.revoke(target)
                    onDismissRevoke()
                    feedback?.notice(revokedToastText, FeedbackStyle.Success)
                }
            },
            onDismiss = onDismissRevoke,
        )
    }

    dataArtifact?.let { target ->
        PublishedPageDataSheet(
            api = api,
            artifact = target,
            onArtifactUpdated = store::syncArtifact,
            onUsageChanged = store::updateArtifactStateSummary,
            onRefreshArtifacts = { store.load(isRefresh = true) },
            onExportJson = onExportJson,
            onDismiss = onDismissData,
        )
    }

    deletingArtifact?.let { target ->
        PermanentDeleteArtifactDialog(
            artifact = target,
            deleteBusy = deleteBusy,
            exportBusy = deleteExportBusy,
            exported = deleteExported,
            error = deleteError,
            onExportFirst = { onExportBeforeDelete(target) },
            onConfirmDelete = { onConfirmPermanentDelete(target) },
            onDismiss = onDismissPermanentDelete,
        )
    }

    if (signOutAllOpen) {
        SignOutAllPagesDialog(
            busy = signOutAllBusy,
            error = signOutAllError,
            onConfirm = onConfirmSignOutAll,
            onDismiss = onDismissSignOutAll,
        )
    }

    previewTarget?.let { (previewTitle, previewUrl) ->
        ArtifactPreviewSheet(
            title = previewTitle,
            previewUrl = previewUrl,
            safeToEmbed = isSafePreviewUrl(previewUrl),
            onOpenInBrowser = { url -> onOpenSafeUrl(url, false) },
            onDismiss = onDismissPreview,
        )
    }

    val uploadConfig = state.config
    if ((uploadOpen || updatingArtifact != null) && uploadConfig != null) {
        val target = updatingArtifact
        key(target?.artifactId ?: "new-page") {
            ArtifactUploadSheet(
                config = uploadConfig,
                targetArtifact = target,
                isPreviewUrlSafe = isSafePreviewUrl,
                onCreateFileDraft = { bytes, contentType, title, summary, network, allowDownloads, expiresInDays, targetId, draftId ->
                    store.createUploadDraft(
                        bytes = bytes,
                        contentType = contentType,
                        title = title,
                        summary = summary,
                        networkLevel = network,
                        allowDownloads = allowDownloads,
                        expiresInDays = expiresInDays,
                        targetArtifactId = targetId,
                        draftId = draftId,
                    )
                },
                onCreateJsonDraft = { html, title, summary, network, allowDownloads, suggestedExpiryDays, targetId, draftId ->
                    store.createJsonDraft(
                        html = html,
                        title = title,
                        summary = summary,
                        networkLevel = network,
                        allowDownloads = allowDownloads,
                        suggestedExpiryDays = suggestedExpiryDays,
                        targetArtifactId = targetId,
                        draftId = draftId,
                    )
                },
                onPublishDraft = { detail, expiryChoice ->
                    store.publishDraft(detail.draft, expiryChoice, autoUpdate = false)
                },
                onDiscardDraft = { draftId, revision ->
                    scope.launch { store.discardOwnerDraft(draftId, revision) }
                },
                onOpenUrl = { url -> onOpenSafeUrl(url, false) },
                onCopyUrl = onCopyUrl,
                onShareUrl = onShareUrl,
                onPublished = { published ->
                    val toastText = if (target != null) {
                        context.getString(
                            DesignR.string.designsystem_web_publishing_version_published_toast,
                            published.currentVersion,
                        )
                    } else {
                        publishedToastText
                    }
                    feedback?.notice(toastText, FeedbackStyle.Success)
                },
                onDismiss = onDismissUpload,
            )
        }
    }

    reviewDraft?.let { detail ->
        PendingDraftReviewSheet(
            initialDetail = detail,
            isPreviewUrlSafe = isSafePreviewUrl,
            onOpenPreview = { url -> onOpenSafeUrl(url, false) },
            onPublish = { current, choice, autoUpdate ->
                store.publishDraft(current.draft, choice, autoUpdate = autoUpdate)
            },
            onDecline = { current ->
                store.declineDraft(current.draft)
            },
            onPublished = { published ->
                val wasUpdate = !detail.draft.targetArtifactId.isNullOrBlank()
                onDismissReview()
                val toastText = if (wasUpdate) {
                    context.getString(
                        DesignR.string.designsystem_web_publishing_version_published_toast,
                        published.currentVersion,
                    )
                } else {
                    publishedToastText
                }
                feedback?.notice(toastText, FeedbackStyle.Success)
            },
            onDeclined = {
                onDismissReview()
                feedback?.notice(draftDeclinedText, FeedbackStyle.Info)
            },
            onDismiss = onDismissReview,
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PublishedPagesFilters(
    query: String,
    filter: ArtifactFilter,
    counts: persona.core.domain.artifacts.ArtifactStatusCounts,
    origin: String,
    onQueryChange: (String) -> Unit,
    onFilterChange: (ArtifactFilter) -> Unit,
    onSignOutAllPages: () -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxWidth().padding(bottom = Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            if (origin.isNotBlank()) {
                JTag(text = origin, tone = Tone.Neutral)
            }
            JButton(
                text = stringResource(DesignR.string.designsystem_web_publishing_sign_out_all_pages_action),
                onClick = onSignOutAllPages,
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.locked,
                modifier = Modifier.testTag("published-pages-revoke-all"),
            )
        }
        JSearchField(
            query = query,
            onQueryChange = onQueryChange,
            placeholder = stringResource(DesignR.string.designsystem_web_publishing_search_placeholder),
            modifier = Modifier.fillMaxWidth().testTag("published-pages-search"),
        )
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            JChip(
                text = stringResource(DesignR.string.designsystem_web_publishing_filter_all),
                count = counts.all,
                selected = filter == ArtifactFilter.All,
                onClick = { onFilterChange(ArtifactFilter.All) },
                modifier = Modifier.testTag("published-filter-all"),
            )
            JChip(
                text = stringResource(DesignR.string.designsystem_web_publishing_status_active),
                count = counts.active,
                selected = filter == ArtifactFilter.Active,
                onClick = { onFilterChange(ArtifactFilter.Active) },
                modifier = Modifier.testTag("published-filter-active"),
            )
            JChip(
                text = stringResource(DesignR.string.designsystem_web_publishing_status_expired),
                count = counts.expired,
                selected = filter == ArtifactFilter.Expired,
                onClick = { onFilterChange(ArtifactFilter.Expired) },
                modifier = Modifier.testTag("published-filter-expired"),
            )
            JChip(
                text = stringResource(DesignR.string.designsystem_web_publishing_status_revoked),
                count = counts.revoked,
                selected = filter == ArtifactFilter.Revoked,
                onClick = { onFilterChange(ArtifactFilter.Revoked) },
                modifier = Modifier.testTag("published-filter-revoked"),
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PendingDraftRowCard(
    draft: ArtifactDraft,
    onReview: () -> Unit,
    onDecline: () -> Unit,
) {
    val palette = PersonaTheme.palette
    JCard(
        modifier = Modifier
            .padding(bottom = Tokens.Space.s)
            .testTag("pending-draft-card-${draft.draftId}"),
        padding = Tokens.Space.m,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            Text(
                text = draft.title.ifBlank { stringResource(DesignR.string.designsystem_web_publishing_untitled_page) },
                style = PersonaTheme.type.bodyStrong,
                color = palette.ink,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                ArtifactNetworkTag(draft.networkLevel)
                Text(
                    text = pluralStringResource(
                        DesignR.plurals.designsystem_web_publishing_files_and_size,
                        draft.fileCount,
                        draft.fileCount,
                        formatArtifactBytes(draft.totalBytes),
                    ),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
            draft.summary?.takeIf(String::isNotBlank)?.let { summary ->
                Text(
                    text = summary,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            ArtifactOriginLine(
                sourceKind = draft.sourceKind,
                sessionTitle = draft.sourceSessionTitle,
                machineName = draft.sourceMachineName,
                todoTitle = draft.sourceTodoTitle,
                isDraft = true,
            )
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_review_draft),
                    onClick = onReview,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                )
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_decline_action),
                    onClick = onDecline,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                )
            }
        }
    }
}
