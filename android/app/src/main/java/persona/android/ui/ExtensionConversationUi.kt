package persona.android.ui

import android.view.View
import androidx.activity.compose.BackHandler
import androidx.annotation.StringRes
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.paneTitle
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.launch
import persona.android.R
import persona.core.contracts.GroupKeys
import persona.core.contracts.SessionKey
import persona.core.designsystem.ChromeInsets
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JChip
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextField
import persona.core.designsystem.LocalChromeInsets
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.SharedMotion
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentAssistant
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.feature.chat.ChatChromeBindings
import persona.feature.chat.ChatRenderStyle
import persona.feature.chat.ChatScreen
import persona.feature.chat.LocalAssistantChatPlaceholder
import persona.feature.chat.LocalMainChatGuidance
import persona.feature.chat.LocalWaitingElsewhere

/** Stable test tags for Android extension collaboration UI (C22). */
internal object ExtensionConversationTags {
    const val PANEL = "ext_collab_panel"
    const val SHEET = "ext_collab_sheet"
    const val HEADER = "ext_collab_header"
    const val CLOSE_BUTTON = "ext_collab_close"
    const val OPEN_FULL_BUTTON = "ext_collab_open_full"
    const val SCOPE_TOGGLE = "ext_collab_scope_toggle"
    const val SCOPE_DETAILS = "ext_collab_scope_details"
    const val STATE_ACTIVE = "ext_collab_state_active"
    const val STATE_ARCHIVED = "ext_collab_state_archived"
    const val STATE_UNBOUND = "ext_collab_state_unbound"
    const val STATE_INVALIDATED = "ext_collab_state_invalidated"
    const val STATE_UNSUPPORTED = "ext_collab_state_unsupported"
    const val SUGGESTION_CARD = "ext_collab_suggestion"
    const val COMPOSER_DOCK = "ext_collab_composer_dock"
    const val DRAFT_INPUT = "ext_collab_draft_input"
    const val DRAFT_PRESERVED = "ext_collab_draft_preserved"
    const val SEND_BUTTON = "ext_collab_send"
    const val START_NEW_BUTTON = "ext_collab_start_new"
    const val RECONNECT_BUTTON = "ext_collab_reconnect"
    const val RETRY_BUTTON = "ext_collab_retry"
    const val FEEDBACK = "ext_collab_feedback"
    const val EMBEDDED_CHAT = "ext_collab_embedded_chat"
}

/** Set true while a modal settings dialog sheet is in front so collaboration opens above it as a sheet. */
internal val LocalExtensionConversationPanelSuppression = compositionLocalOf<MutableState<Boolean>?> { null }

private const val SHEET_HEIGHT_FRACTION = 0.88f

/**
 * Production `:app` host around [PersonaShell] that mounts [LocalExtensionConversationHost] and embeds
 * [ChatScreen] when a host-verified binding is active or archived. Preserves any outer test host override.
 */
@Composable
internal fun ShellExtensionConversationHost(
    session: ShellSession,
    content: @Composable () -> Unit,
) {
    if (LocalExtensionConversationHost.current != null) {
        content()
        return
    }
    val scope = rememberCoroutineScope()
    val suppressPanel = remember { mutableStateOf(false) }
    val presenter = remember(session.identity, scope) {
        ExtensionConversationPresenter(
            canPresent = { session.demo == null },
            scope = scope,
        )
    }
    DisposableEffect(presenter) {
        onDispose { presenter.dismiss() }
    }
    val namespace = currentAssistant().group
    CompositionLocalProvider(LocalExtensionConversationPanelSuppression provides suppressPanel) {
        ExtensionConversationHostContainer(
            presenter = presenter,
            allowPanel = !suppressPanel.value,
            renderEmbeddedChat = { boundKey, archived ->
                EmbeddedExtensionChat(
                    boundKey = boundKey,
                    namespace = namespace,
                    session = session,
                    archived = archived,
                    onDismiss = presenter::dismiss,
                )
            },
            content = content,
        )
    }
}

/**
 * Adaptive Android collaboration host container (C22).
 *
 * Keeps [content] permanently inside the same primary slot so opening or closing the tablet side panel never
 * unmounts the extension page or resets its scroll position. Automatically falls back to a native [JSheet] when
 * horizontal width is below [ExtensionConversationLayout.PANEL_MIN_WINDOW_WIDTH_DP] or when [allowPanel] is false.
 */
@Composable
internal fun ExtensionConversationHostContainer(
    presenter: ExtensionConversationPresenter,
    allowPanel: Boolean = true,
    renderEmbeddedChat: @Composable (SessionKey, Boolean) -> Unit = { _, _ -> },
    content: @Composable () -> Unit,
) {
    val uiState by presenter.uiState.collectAsState()
    val palette = PersonaTheme.palette
    val focusManager = LocalFocusManager.current
    val keyboardController = LocalSoftwareKeyboardController.current
    val rootView = LocalView.current
    var previousVisible by remember { mutableStateOf(false) }
    var savedFocusView by remember { mutableStateOf<View?>(null) }

    LaunchedEffect(uiState.visible) {
        if (uiState.visible && !previousVisible) {
            savedFocusView = rootView.findFocus()
        } else if (!uiState.visible && previousVisible) {
            keyboardController?.hide()
            focusManager.clearFocus(force = false)
            savedFocusView?.takeIf { it.isAttachedToWindow && it.isFocusable }?.requestFocus()
            savedFocusView = null
        }
        previousVisible = uiState.visible
    }

    val showSidePanel = uiState.visible && uiState.layoutMode == ExtensionConversationLayoutMode.Panel
    val showSheet = uiState.visible && uiState.layoutMode == ExtensionConversationLayoutMode.Sheet

    BackHandler(enabled = showSidePanel) {
        presenter.dismiss()
    }

    CompositionLocalProvider(LocalExtensionConversationHost provides presenter.host) {
        BoxWithConstraints(Modifier.fillMaxSize()) {
            val widthDp = maxWidth.value
            SideEffect {
                presenter.syncLayout(widthDp, allowPanel = allowPanel)
            }
            Row(Modifier.fillMaxSize()) {
                Box(Modifier.weight(1f).fillMaxHeight()) {
                    content()
                }
                if (showSidePanel) {
                    Box(Modifier.width(Tokens.Size.line).fillMaxHeight().background(palette.line))
                    Box(
                        Modifier
                            .width(Tokens.Size.splitPageMin)
                            .fillMaxHeight()
                            .background(palette.surfaceOpaque)
                            .navigationBarsPadding()
                            .imePadding()
                            .testTag(ExtensionConversationTags.PANEL),
                    ) {
                        ExtensionConversationSurface(
                            state = uiState,
                            presenter = presenter,
                            renderEmbeddedChat = renderEmbeddedChat,
                        )
                    }
                }
            }
            if (showSheet) {
                JSheet(
                    onDismiss = presenter::dismiss,
                    skipPartiallyExpanded = true,
                    contentPadding = Tokens.Space.flush,
                    bottomPadding = Tokens.Space.flush,
                    showDragHandle = true,
                ) {
                    BackHandler(enabled = true) {
                        presenter.dismiss()
                    }
                    Box(
                        Modifier
                            .fillMaxWidth()
                            .fillMaxHeight(SHEET_HEIGHT_FRACTION)
                            .navigationBarsPadding()
                            .imePadding()
                            .testTag(ExtensionConversationTags.SHEET),
                    ) {
                        ExtensionConversationSurface(
                            state = uiState,
                            presenter = presenter,
                            renderEmbeddedChat = renderEmbeddedChat,
                        )
                    }
                }
            }
        }
    }
}

/**
 * Native embedded [ChatScreen] for verified active or archived extension discussions.
 * Never inherits parent-child side-question permissions or main-chat guidance banners.
 */
@Composable
internal fun EmbeddedExtensionChat(
    boundKey: SessionKey,
    namespace: String?,
    session: ShellSession,
    archived: Boolean,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val resolvedKey = remember(boundKey, namespace) {
        if (GroupKeys.namespaceOf(boundKey.machineId) != null) boundKey else GroupKeys.key(boundKey, namespace)
    }
    CompositionLocalProvider(
        LocalMainChatGuidance provides null,
        LocalAssistantChatPlaceholder provides null,
        LocalWaitingElsewhere provides null,
        LocalChromeInsets provides ChromeInsets(),
    ) {
        Box(modifier.fillMaxSize().testTag(ExtensionConversationTags.EMBEDDED_CHAT)) {
            ChatScreen(
                sessionKey = resolvedKey,
                repository = session.chats,
                sender = session.sender,
                interactions = session.interactions,
                sessions = session.sessions,
                onBack = onDismiss,
                onTerminal = null,
                onResumeInTerminal = null,
                chrome = ChatChromeBindings(
                    connection = session.connection,
                    collaborationRolesEnabled = false,
                ),
                renderStyle = ChatRenderStyle.Assistant,
                embedded = true,
                showTopBar = false,
                historyReadOnly = archived,
            )
        }
    }
}

/**
 * Five-state everyday-user collaboration surface shared between the mobile [JSheet] and tablet split panel.
 */
@Composable
internal fun ExtensionConversationSurface(
    state: ExtensionConversationUiState,
    presenter: ExtensionConversationPresenter,
    modifier: Modifier = Modifier,
    renderEmbeddedChat: @Composable (SessionKey, Boolean) -> Unit = { _, _ -> },
) {
    val scope = rememberCoroutineScope()
    val boundSession = state.boundSession
    Column(modifier.fillMaxSize()) {
        ExtensionConversationHeader(
            title = state.headerTitle ?: stringResource(R.string.app_ext_collab_title),
            subtitle = state.subtitle,
            showOpenFull = boundSession != null,
            openFullEnabled = state.busyAction == null,
            onOpenFull = { scope.launch { presenter.openBoundSession() } },
            onClose = presenter::dismiss,
        )
        ExtensionConversationScopeBar(
            expanded = state.scopeExpanded,
            includedItems = state.includedItems,
            excludedItems = state.excludedItems,
            onToggle = presenter::toggleScopeDetails,
        )
        if (boundSession != null) {
            if (state.isArchived) {
                ExtensionConversationArchivedBanner(
                    busyAction = state.busyAction,
                    feedback = state.feedback,
                    onStartNew = { scope.launch { presenter.startNew() } },
                )
            }
            Box(
                Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .testTag(if (state.isArchived) ExtensionConversationTags.STATE_ARCHIVED else ExtensionConversationTags.STATE_ACTIVE),
            ) {
                renderEmbeddedChat(boundSession, state.isArchived)
            }
            if (!state.isArchived && state.feedback != null) {
                Box(Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)) {
                    ExtensionConversationInlineFeedback(state.feedback)
                }
            }
        } else {
            Column(
                Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.l),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                when (val binding = state.binding) {
                    is ExtensionConversationBinding.Unbound -> ExtensionConversationUnboundStage(
                        suggestedPrompt = binding.suggestedPrompt,
                        onUseSuggestion = presenter::useSuggestedStarter,
                    )
                    is ExtensionConversationBinding.Invalidated -> ExtensionConversationInvalidatedCard(
                        reason = binding.reason,
                        busyAction = state.busyAction,
                        feedback = state.feedback,
                        onReconnect = { scope.launch { presenter.reconnect() } },
                        onStartNew = { scope.launch { presenter.startNew() } },
                    )
                    else -> ExtensionConversationUnsupportedCard(
                        reason = (binding as? ExtensionConversationBinding.Unsupported)?.reason,
                        busyAction = state.busyAction,
                        feedback = state.feedback,
                        onRetry = { scope.launch { presenter.retry() } },
                    )
                }
            }
            ExtensionConversationComposerDock(
                state = state,
                onDraftChange = presenter::setDraft,
                onSendDraft = { scope.launch { presenter.sendDraft() } },
            )
        }
    }
}

@Composable
private fun ExtensionConversationHeader(
    title: String,
    subtitle: String?,
    showOpenFull: Boolean,
    openFullEnabled: Boolean,
    onOpenFull: () -> Unit,
    onClose: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Row(
        Modifier
            .fillMaxWidth()
            .padding(start = Tokens.Space.page, end = Tokens.Space.s, top = Tokens.Space.xs, bottom = Tokens.Space.s)
            .testTag(ExtensionConversationTags.HEADER),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Box(
            Modifier
                .size(Tokens.Size.wellXS)
                .clip(PersonaTheme.shapes.controlShape)
                .background(palette.accentSoft),
            contentAlignment = Alignment.Center,
        ) {
            JIcon(PersonaIcons.conversation, contentDescription = null, size = Tokens.Size.markS, tint = palette.accent)
        }
        Column(Modifier.weight(1f)) {
            Text(
                text = title,
                style = PersonaTheme.type.headline,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.semantics { heading() },
            )
            if (!subtitle.isNullOrBlank()) {
                Text(
                    text = subtitle,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (showOpenFull) {
            JIconButton(
                icon = PersonaIcons.openExternal,
                contentDescription = stringResource(R.string.app_ext_collab_open_full),
                onClick = onOpenFull,
                enabled = openFullEnabled,
                raised = false,
                modifier = Modifier.testTag(ExtensionConversationTags.OPEN_FULL_BUTTON),
            )
        }
        JIconButton(
            icon = PersonaIcons.close,
            contentDescription = stringResource(R.string.app_ext_collab_close),
            onClick = onClose,
            raised = false,
            modifier = Modifier.testTag(ExtensionConversationTags.CLOSE_BUTTON),
        )
    }
    JDivider()
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ExtensionConversationScopeBar(
    expanded: Boolean,
    includedItems: List<String>,
    excludedItems: List<String>,
    onToggle: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val reduceMotion = PersonaTheme.reduceMotion
    val regionLabel = stringResource(R.string.app_ext_collab_scope_region)
    val selectedOnly = stringResource(R.string.app_ext_collab_scope_selected_only)
    val detailsLabel = stringResource(R.string.app_ext_collab_scope_toggle)
    val included = includedItems.ifEmpty { listOf(stringResource(R.string.app_ext_collab_scope_included_default)) }
    val excluded = excludedItems.ifEmpty { listOf(stringResource(R.string.app_ext_collab_scope_excluded_default)) }

    Column(Modifier.fillMaxWidth().background(palette.sunken).semantics { paneTitle = regionLabel }) {
        Row(
            Modifier
                .fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .clickable(role = Role.Button, onClickLabel = detailsLabel, onClick = onToggle)
                .semantics(mergeDescendants = true) {}
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)
                .testTag(ExtensionConversationTags.SCOPE_TOGGLE),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JIcon(PersonaIcons.privacy, contentDescription = null, size = Tokens.Size.markS, tint = palette.accent)
            Text(
                text = selectedOnly,
                style = PersonaTheme.type.caption,
                color = palette.ink,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = detailsLabel,
                    style = PersonaTheme.type.micro,
                    color = palette.ink2,
                    maxLines = 1,
                )
                JIcon(
                    icon = if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
                    contentDescription = null,
                    size = Tokens.Size.markXS,
                    tint = palette.ink2,
                )
            }
        }
        AnimatedVisibility(
            visible = expanded,
            enter = expandVertically(
                animationSpec = if (reduceMotion) SharedMotion.instant() else SharedMotion.expand(),
            ) + fadeIn(
                animationSpec = if (reduceMotion) SharedMotion.instant() else SharedMotion.reveal(),
            ),
            exit = shrinkVertically(
                animationSpec = if (reduceMotion) SharedMotion.instant() else SharedMotion.expand(),
            ) + fadeOut(
                animationSpec = if (reduceMotion) SharedMotion.instant() else SharedMotion.conceal(),
            ),
        ) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .padding(start = Tokens.Space.page, end = Tokens.Space.page, bottom = Tokens.Space.m)
                    .testTag(ExtensionConversationTags.SCOPE_DETAILS),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                ScopeChipSection(
                    label = stringResource(R.string.app_ext_collab_scope_included_label),
                    items = included,
                    accent = true,
                    muted = false,
                )
                ScopeChipSection(
                    label = stringResource(R.string.app_ext_collab_scope_excluded_label),
                    items = excluded,
                    accent = false,
                    muted = true,
                )
                Text(
                    text = stringResource(R.string.app_ext_collab_scope_reassurance),
                    style = PersonaTheme.type.micro,
                    color = palette.ink2,
                )
            }
        }
        JDivider()
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ScopeChipSection(
    label: String,
    items: List<String>,
    accent: Boolean,
    muted: Boolean,
) {
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Text(text = label, style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink2)
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
        ) {
            items.forEach { item ->
                JChip(text = item, accent = accent, muted = muted)
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ExtensionConversationArchivedBanner(
    busyAction: ExtensionConversationActionKind?,
    feedback: ExtensionConversationFeedback?,
    onStartNew: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(
        Modifier
            .fillMaxWidth()
            .background(palette.surface)
            .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.m),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JIcon(PersonaIcons.archive, contentDescription = null, size = Tokens.Size.markS, tint = palette.ink2)
                Text(
                    text = stringResource(R.string.app_ext_collab_archived_notice),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
            JButton(
                text = stringResource(R.string.app_ext_collab_start_new),
                onClick = onStartNew,
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.compose,
                loading = busyAction == ExtensionConversationActionKind.StartNew,
                enabled = busyAction == null || busyAction == ExtensionConversationActionKind.StartNew,
                modifier = Modifier.testTag(ExtensionConversationTags.START_NEW_BUTTON),
            )
        }
        if (feedback != null) {
            ExtensionConversationInlineFeedback(feedback)
        }
    }
    JDivider()
}

@Composable
private fun ExtensionConversationUnboundStage(
    suggestedPrompt: String?,
    onUseSuggestion: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(
        Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.m)
            .testTag(ExtensionConversationTags.STATE_UNBOUND),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        StateMedallion(icon = PersonaIcons.conversation, tint = palette.accent, fill = palette.accentSoft)
        Text(
            text = stringResource(R.string.app_ext_collab_unbound_title),
            style = PersonaTheme.type.headline,
            color = palette.ink,
            textAlign = TextAlign.Center,
        )
        Text(
            text = stringResource(R.string.app_ext_collab_unbound_body),
            style = PersonaTheme.type.callout,
            color = palette.ink2,
            textAlign = TextAlign.Center,
            modifier = Modifier.widthIn(max = Tokens.Size.readable),
        )
        if (!suggestedPrompt.isNullOrBlank()) {
            JCard(
                modifier = Modifier.testTag(ExtensionConversationTags.SUGGESTION_CARD),
                onClick = { onUseSuggestion(suggestedPrompt) },
                padding = Tokens.Space.l,
            ) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = stringResource(R.string.app_ext_collab_suggestion_label),
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                        )
                        Text(
                            text = stringResource(R.string.app_ext_collab_suggestion_use),
                            style = PersonaTheme.type.caption,
                            color = palette.accent,
                        )
                    }
                    Text(
                        text = suggestedPrompt,
                        style = PersonaTheme.type.body,
                        color = palette.ink,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ExtensionConversationInvalidatedCard(
    reason: String?,
    busyAction: ExtensionConversationActionKind?,
    feedback: ExtensionConversationFeedback?,
    onReconnect: () -> Unit,
    onStartNew: () -> Unit,
) {
    val palette = PersonaTheme.palette
    JCard(
        modifier = Modifier.testTag(ExtensionConversationTags.STATE_INVALIDATED),
        padding = Tokens.Space.l,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            Row(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                verticalAlignment = Alignment.Top,
            ) {
                StateMedallion(icon = PersonaIcons.link, tint = palette.working.dot, fill = palette.working.tint)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(
                        text = stringResource(R.string.app_ext_collab_invalidated_title),
                        style = PersonaTheme.type.headline,
                        color = palette.ink,
                    )
                    Text(
                        text = stringResource(R.string.app_ext_collab_invalidated_body),
                        style = PersonaTheme.type.callout,
                        color = palette.ink2,
                    )
                    if (!reason.isNullOrBlank()) {
                        Text(
                            text = reason,
                            style = PersonaTheme.type.caption,
                            color = palette.cautionText,
                        )
                    }
                }
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.app_ext_collab_reconnect),
                    onClick = onReconnect,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.retry,
                    loading = busyAction == ExtensionConversationActionKind.Reconnect,
                    enabled = busyAction == null || busyAction == ExtensionConversationActionKind.Reconnect,
                    modifier = Modifier.testTag(ExtensionConversationTags.RECONNECT_BUTTON),
                )
                JButton(
                    text = stringResource(R.string.app_ext_collab_start_new),
                    onClick = onStartNew,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.compose,
                    loading = busyAction == ExtensionConversationActionKind.StartNew,
                    enabled = busyAction == null || busyAction == ExtensionConversationActionKind.StartNew,
                    modifier = Modifier.testTag(ExtensionConversationTags.START_NEW_BUTTON),
                )
            }
            if (feedback != null) {
                ExtensionConversationInlineFeedback(feedback)
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ExtensionConversationUnsupportedCard(
    reason: String?,
    busyAction: ExtensionConversationActionKind?,
    feedback: ExtensionConversationFeedback?,
    onRetry: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val isError = !reason.isNullOrBlank()
    JCard(
        modifier = Modifier.testTag(ExtensionConversationTags.STATE_UNSUPPORTED),
        padding = Tokens.Space.l,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            Row(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                verticalAlignment = Alignment.Top,
            ) {
                StateMedallion(
                    icon = if (isError) PersonaIcons.error else PersonaIcons.info,
                    tint = if (isError) palette.danger.dot else palette.ink2,
                    fill = if (isError) palette.danger.tint else palette.surfaceStrong,
                )
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(
                        text = stringResource(
                            if (isError) R.string.app_ext_collab_error_title else R.string.app_ext_collab_unsupported_title,
                        ),
                        style = PersonaTheme.type.headline,
                        color = palette.ink,
                    )
                    Text(
                        text = reason ?: stringResource(R.string.app_ext_collab_local_draft),
                        style = PersonaTheme.type.callout,
                        color = palette.ink2,
                    )
                }
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.app_ext_collab_retry),
                    onClick = onRetry,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.retry,
                    loading = busyAction == ExtensionConversationActionKind.Retry,
                    enabled = busyAction == null || busyAction == ExtensionConversationActionKind.Retry,
                    modifier = Modifier.testTag(ExtensionConversationTags.RETRY_BUTTON),
                )
            }
            if (feedback != null) {
                ExtensionConversationInlineFeedback(feedback)
            }
        }
    }
}

@Composable
private fun ExtensionConversationComposerDock(
    state: ExtensionConversationUiState,
    onDraftChange: (String) -> Unit,
    onSendDraft: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val isUnbound = state.binding is ExtensionConversationBinding.Unbound
    Column(
        Modifier
            .fillMaxWidth()
            .background(palette.surfaceOpaque)
            .testTag(ExtensionConversationTags.COMPOSER_DOCK),
    ) {
        JDivider()
        Column(
            Modifier
                .fillMaxWidth()
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.m),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            if (isUnbound && state.feedback != null) {
                ExtensionConversationInlineFeedback(state.feedback)
            }
            if (!isUnbound) {
                Row(
                    modifier = Modifier.testTag(ExtensionConversationTags.DRAFT_PRESERVED),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JIcon(PersonaIcons.edit, contentDescription = null, size = Tokens.Size.markXS, tint = palette.ink2)
                    Text(
                        text = stringResource(R.string.app_ext_collab_draft_preserved),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                }
            }
            JTextField(
                value = state.draft,
                onValueChange = onDraftChange,
                label = stringResource(R.string.app_ext_collab_draft_label),
                placeholder = stringResource(R.string.app_ext_collab_draft_placeholder),
                minLines = 3,
                maxLines = 6,
                enabled = state.busyAction != ExtensionConversationActionKind.SendDraft,
                autofill = false,
                readingContent = true,
                modifier = Modifier.fillMaxWidth().testTag(ExtensionConversationTags.DRAFT_INPUT),
            )
            if (isUnbound) {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                ) {
                    Text(
                        text = stringResource(
                            if (state.canSendDraft) R.string.app_ext_collab_draft_ready else R.string.app_ext_collab_draft_saved_local,
                        ),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        modifier = Modifier.weight(1f),
                    )
                    JButton(
                        text = stringResource(R.string.app_ext_collab_send),
                        onClick = onSendDraft,
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Medium,
                        icon = PersonaIcons.send,
                        loading = state.busyAction == ExtensionConversationActionKind.SendDraft,
                        enabled = state.draft.trim().isNotEmpty() && state.busyAction == null,
                        modifier = Modifier.testTag(ExtensionConversationTags.SEND_BUTTON),
                    )
                }
            }
        }
    }
}

@Composable
private fun ExtensionConversationInlineFeedback(feedback: ExtensionConversationFeedback) {
    val palette = PersonaTheme.palette
    val isError = feedback.tone == ExtensionConversationFeedbackTone.Error
    Row(
        Modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(if (isError) palette.danger.tint else palette.accentSoft)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .semantics { liveRegion = LiveRegionMode.Polite }
            .testTag(ExtensionConversationTags.FEEDBACK),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JIcon(
            icon = if (isError) PersonaIcons.error else PersonaIcons.info,
            contentDescription = null,
            size = Tokens.Size.markS,
            tint = if (isError) palette.danger.dot else palette.accent,
        )
        Text(
            text = stringResource(feedback.message.stringRes()),
            style = PersonaTheme.type.caption,
            color = if (isError) palette.danger.text else palette.ink,
            modifier = Modifier.weight(1f),
        )
    }
}

@Composable
private fun StateMedallion(
    icon: PhIcon,
    tint: Color,
    fill: Color,
) {
    Box(
        Modifier
            .size(Tokens.Size.slimBar)
            .clip(PersonaTheme.shapes.cardShape)
            .background(fill),
        contentAlignment = Alignment.Center,
    ) {
        JIcon(icon, contentDescription = null, size = Tokens.Size.iconXS, tint = tint)
    }
}

@StringRes
private fun ExtensionConversationFeedbackMessage.stringRes(): Int = when (this) {
    ExtensionConversationFeedbackMessage.SendNotConnected -> R.string.app_ext_collab_send_not_connected
    ExtensionConversationFeedbackMessage.ActionUnavailable -> R.string.app_ext_collab_action_unavailable
    ExtensionConversationFeedbackMessage.ActionFailed -> R.string.app_ext_collab_action_failed
    ExtensionConversationFeedbackMessage.OpenFullFailed -> R.string.app_ext_collab_open_failed
}
