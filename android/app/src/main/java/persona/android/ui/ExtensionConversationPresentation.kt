package persona.android.ui

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ExtensionConversationHost
import persona.core.contracts.api.ExtensionConversationOrigin
import persona.core.contracts.api.ExtensionConversationVisit
import persona.core.contracts.generated.ExtensionWorkspacePresentation

/** Container mode for Android extension collaboration (C22). */
internal enum class ExtensionConversationLayoutMode {
    Sheet,
    Panel,
}

/** Width policy for tablet side-by-side collaboration vs phone/narrow bottom sheet. */
internal object ExtensionConversationLayout {
    /** Matches `Tokens.Android.Size.assistantSplitMin` (840dp), leaving >= 440dp for the extension page beside a 400dp panel. */
    const val PANEL_MIN_WINDOW_WIDTH_DP: Float = 840f

    fun resolve(
        availableWidthDp: Float,
        requested: ExtensionWorkspacePresentation?,
        supportsPanel: Boolean = true,
    ): ExtensionConversationLayoutMode {
        if (!supportsPanel || !availableWidthDp.isFinite() || availableWidthDp < PANEL_MIN_WINDOW_WIDTH_DP) {
            return ExtensionConversationLayoutMode.Sheet
        }
        if (requested == ExtensionWorkspacePresentation.Sheet) {
            return ExtensionConversationLayoutMode.Sheet
        }
        return ExtensionConversationLayoutMode.Panel
    }
}

/** Five everyday-user collaboration states aligned with Web and HarmonyOS. */
internal enum class ExtensionConversationStatus {
    Active,
    Unbound,
    Archived,
    Invalidated,
    Unsupported,
}

internal sealed interface ExtensionConversationBinding {
    val status: ExtensionConversationStatus

    data class Active(
        val sessionKey: SessionKey,
        val title: String? = null,
    ) : ExtensionConversationBinding {
        override val status: ExtensionConversationStatus = ExtensionConversationStatus.Active
    }

    data class Unbound(
        val suggestedPrompt: String? = null,
    ) : ExtensionConversationBinding {
        override val status: ExtensionConversationStatus = ExtensionConversationStatus.Unbound
    }

    data class Archived(
        val sessionKey: SessionKey,
        val title: String? = null,
    ) : ExtensionConversationBinding {
        override val status: ExtensionConversationStatus = ExtensionConversationStatus.Archived
    }

    data class Invalidated(
        val reason: String? = null,
    ) : ExtensionConversationBinding {
        override val status: ExtensionConversationStatus = ExtensionConversationStatus.Invalidated
    }

    data class Unsupported(
        val reason: String? = null,
    ) : ExtensionConversationBinding {
        override val status: ExtensionConversationStatus = ExtensionConversationStatus.Unsupported
    }
}

internal fun ExtensionConversationBinding.normalize(): ExtensionConversationBinding = when (this) {
    is ExtensionConversationBinding.Active -> {
        val machine = sessionKey.machineId.trim()
        val session = sessionKey.sessionId.trim()
        if (machine.isEmpty() || session.isEmpty()) ExtensionConversationBinding.Unsupported()
        else ExtensionConversationBinding.Active(SessionKey(machine, session), title?.trim()?.takeIf(String::isNotEmpty))
    }
    is ExtensionConversationBinding.Archived -> {
        val machine = sessionKey.machineId.trim()
        val session = sessionKey.sessionId.trim()
        if (machine.isEmpty() || session.isEmpty()) ExtensionConversationBinding.Unsupported()
        else ExtensionConversationBinding.Archived(SessionKey(machine, session), title?.trim()?.takeIf(String::isNotEmpty))
    }
    is ExtensionConversationBinding.Unbound ->
        ExtensionConversationBinding.Unbound(suggestedPrompt?.trim()?.takeIf(String::isNotEmpty))
    is ExtensionConversationBinding.Invalidated ->
        ExtensionConversationBinding.Invalidated(reason?.trim()?.takeIf(String::isNotEmpty))
    is ExtensionConversationBinding.Unsupported ->
        ExtensionConversationBinding.Unsupported(reason?.trim()?.takeIf(String::isNotEmpty))
}

/** Returns the host-verified bound session key only for active/archived bindings with non-blank identifiers. */
internal fun ExtensionConversationBinding.verifiedBoundSession(): SessionKey? = when (this) {
    is ExtensionConversationBinding.Active ->
        sessionKey.takeIf { it.machineId.isNotBlank() && it.sessionId.isNotBlank() }
    is ExtensionConversationBinding.Archived ->
        sessionKey.takeIf { it.machineId.isNotBlank() && it.sessionId.isNotBlank() }
    else -> null
}

/** Plain-language summary of what the discussion can and cannot access. Never synthesized from internal identifiers. */
internal data class ExtensionConversationContextSummary(
    val title: String? = null,
    val focus: String? = null,
    val included: List<String> = emptyList(),
    val excluded: List<String> = emptyList(),
) {
    fun sanitized(): ExtensionConversationContextSummary = ExtensionConversationContextSummary(
        title = title?.trim()?.takeIf(String::isNotEmpty),
        focus = focus?.trim()?.takeIf(String::isNotEmpty),
        included = included.mapNotNull { it.trim().takeIf(String::isNotEmpty) },
        excluded = excluded.mapNotNull { it.trim().takeIf(String::isNotEmpty) },
    )
}

internal enum class ExtensionConversationActionKind {
    SendDraft,
    StartNew,
    Reconnect,
    Retry,
    OpenFull,
}

internal enum class ExtensionConversationFeedbackTone {
    Info,
    Error,
}

internal enum class ExtensionConversationFeedbackMessage {
    SendNotConnected,
    ActionUnavailable,
    ActionFailed,
    OpenFullFailed,
}

internal data class ExtensionConversationFeedback(
    val tone: ExtensionConversationFeedbackTone,
    val message: ExtensionConversationFeedbackMessage,
)

/** Optional host actions wired when server binding RPCs exist. Unwired actions keep local draft state without faking success. */
internal data class ExtensionConversationActions(
    val sendDraft: (suspend (draft: String, visit: ExtensionConversationVisit) -> ExtensionConversationBinding?)? = null,
    val startNew: (suspend (draft: String, visit: ExtensionConversationVisit) -> ExtensionConversationBinding?)? = null,
    val reconnect: (suspend (draft: String, visit: ExtensionConversationVisit) -> ExtensionConversationBinding?)? = null,
    val retry: (suspend (visit: ExtensionConversationVisit) -> ExtensionConversationBinding?)? = null,
)

/** Immutable presentation snapshot observed by the Compose host container. */
internal data class ExtensionConversationUiState(
    val visible: Boolean = false,
    val layoutMode: ExtensionConversationLayoutMode = ExtensionConversationLayoutMode.Sheet,
    val hasVisit: Boolean = false,
    val visitSequence: Long = 0L,
    val binding: ExtensionConversationBinding = ExtensionConversationBinding.Unsupported(),
    val boundSession: SessionKey? = null,
    val draft: String = "",
    val scopeExpanded: Boolean = false,
    val headerTitle: String? = null,
    val titleShownInHeader: Boolean = false,
    val subtitle: String? = null,
    val includedItems: List<String> = emptyList(),
    val excludedItems: List<String> = emptyList(),
    val busyAction: ExtensionConversationActionKind? = null,
    val feedback: ExtensionConversationFeedback? = null,
    val canSendDraft: Boolean = false,
    val showComposerDock: Boolean = false,
) {
    val isArchived: Boolean get() = binding is ExtensionConversationBinding.Archived
    val isErrorVariant: Boolean get() = binding is ExtensionConversationBinding.Unsupported && !binding.reason.isNullOrBlank()
}

/** Appends a suggested starter into the editable draft without discarding text the user already wrote. */
internal fun appendSuggestedStarter(currentDraft: String, suggestion: String): String {
    val clean = suggestion.trim()
    if (clean.isEmpty()) return currentDraft
    return if (currentDraft.isBlank()) clean else "${currentDraft.trimEnd()}\n$clean"
}

/**
 * Pure presentation controller for Android extension collaboration (C22).
 *
 * Bridges C21's scoped [ExtensionConversationVisit] lifecycle to adaptive Sheet/Panel layout and five everyday-user
 * states. Strictly checks `visit.isCurrent()` on every mutation and async callback, keeps drafts across state changes
 * and same-object reopens, and never fakes sending when server binding RPCs are not connected.
 */
internal class ExtensionConversationPresenter(
    initialWidthDp: Float = 0f,
    private val availablePresentations: Set<ExtensionWorkspacePresentation> = DEFAULT_PRESENTATIONS,
    private val supportsPanel: () -> Boolean = { true },
    private val canPresent: (ExtensionConversationOrigin) -> Boolean = { true },
    private val initialBinding: (ExtensionConversationVisit) -> ExtensionConversationBinding = {
        ExtensionConversationBinding.Unsupported()
    },
    private val resolveBinding: (suspend (ExtensionConversationVisit) -> ExtensionConversationBinding)? = null,
    private val resolveContext: (ExtensionConversationVisit) -> ExtensionConversationContextSummary? = { null },
    actions: ExtensionConversationActions = ExtensionConversationActions(),
    private val scope: CoroutineScope? = null,
) {
    private var availableWidthDp: Float = initialWidthDp
    private var allowPanelOverlay: Boolean = true
    private var actions: ExtensionConversationActions = actions
    private var visit: ExtensionConversationVisit? = null
    private var visible: Boolean = false
    private var layoutMode: ExtensionConversationLayoutMode = ExtensionConversationLayoutMode.Sheet
    private var binding: ExtensionConversationBinding = ExtensionConversationBinding.Unsupported()
    private var context: ExtensionConversationContextSummary = ExtensionConversationContextSummary()
    private var scopeExpanded: Boolean = false
    private var busyAction: ExtensionConversationActionKind? = null
    private var feedback: ExtensionConversationFeedback? = null
    private var visitSequence: Long = 0L
    private var bindingSequence: Long = 0L
    private var resolveJob: Job? = null

    private val mutableState = MutableStateFlow(snapshot())
    val uiState: StateFlow<ExtensionConversationUiState> = mutableState.asStateFlow()

    private val bindingConnected: Boolean
        get() = scope != null && resolveBinding != null && actions.sendDraft != null

    val host: ExtensionConversationHost = object : ExtensionConversationHost {
        override val presentations: Set<ExtensionWorkspacePresentation>
            get() = if (bindingConnected) availablePresentations else emptySet()

        override fun available(origin: ExtensionConversationOrigin): Boolean =
            isAvailable(origin)

        override fun open(visit: ExtensionConversationVisit): Boolean =
            openVisit(visit)

        override fun close(visit: ExtensionConversationVisit) =
            closeVisit(visit)

        override suspend fun verifiedSession(visit: ExtensionConversationVisit): SessionKey? =
            verifiedSessionFor(visit)
    }

    private fun isAvailable(origin: ExtensionConversationOrigin): Boolean {
        if (origin.account.isBlank() || origin.manager.isBlank() || origin.extension.isBlank() || origin.ui.isBlank()) {
            return false
        }
        return canPresent(origin)
    }

    private fun panelAllowed(): Boolean =
        allowPanelOverlay && supportsPanel() && ExtensionWorkspacePresentation.Panel in availablePresentations

    private fun resetInternal() {
        resolveJob?.cancel()
        resolveJob = null
        visitSequence++
        bindingSequence++
        visit = null
        visible = false
        binding = ExtensionConversationBinding.Unsupported()
        context = ExtensionConversationContextSummary()
        scopeExpanded = false
        busyAction = null
        feedback = null
    }

    private fun publish() {
        mutableState.value = snapshot()
    }

    private fun ensureCurrentVisit(): ExtensionConversationVisit? {
        val active = visit ?: return null
        if (!active.isCurrent()) {
            resetInternal()
            publish()
            return null
        }
        return active
    }

    internal fun openVisit(nextVisit: ExtensionConversationVisit): Boolean {
        if (!isAvailable(nextVisit.origin) || !nextVisit.isCurrent()) return false
        resolveJob?.cancel()
        resolveJob = null

        val seq = ++visitSequence
        bindingSequence++
        visit = nextVisit
        visible = true
        scopeExpanded = false
        busyAction = null
        feedback = null
        layoutMode = ExtensionConversationLayout.resolve(
            availableWidthDp = availableWidthDp,
            requested = nextVisit.intent.presentation,
            supportsPanel = panelAllowed(),
        )
        context = (resolveContext(nextVisit) ?: ExtensionConversationContextSummary()).sanitized()
        binding = initialBinding(nextVisit).normalize()
        publish()

        val resolver = resolveBinding
        val coroutineScope = scope
        if (resolver != null && coroutineScope != null) {
            val resolveSeq = ++bindingSequence
            resolveJob = coroutineScope.launch {
                val resolved = try {
                    resolver(nextVisit).normalize()
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (_: Exception) {
                    ExtensionConversationBinding.Unsupported()
                }
                if (seq != visitSequence || resolveSeq != bindingSequence || visit !== nextVisit || !nextVisit.isCurrent()) {
                    if (visit === nextVisit && !nextVisit.isCurrent()) {
                        resetInternal()
                        publish()
                    }
                    return@launch
                }
                binding = resolved
                feedback = null
                publish()
            }
        }
        return true
    }

    internal fun closeVisit(target: ExtensionConversationVisit) {
        if (visit !== target) return
        resetInternal()
        publish()
    }

    internal fun verifiedSessionFor(target: ExtensionConversationVisit): SessionKey? {
        if (visit !== target || !target.isCurrent()) return null
        return binding.verifiedBoundSession()
    }

    /**
     * Dismisses the visible sheet or panel and retires the current visit on the page.
     * C21's `ExtensionConversationPage` retains the user's draft for the same object until page departure or object switch.
     */
    fun dismiss() {
        val active = visit
        if (active == null) {
            if (visible || feedback != null) {
                visible = false
                feedback = null
                publish()
            }
            return
        }
        if (!active.isCurrent()) {
            resetInternal()
            publish()
            return
        }
        active.dismiss()
        if (visit === active) {
            resetInternal()
            publish()
        }
    }

    /** Updates the measured container width and panel availability, degrading Panel to Sheet automatically when narrow. */
    fun syncLayout(widthDp: Float, allowPanel: Boolean = true) {
        availableWidthDp = widthDp
        allowPanelOverlay = allowPanel
        val active = ensureCurrentVisit() ?: return
        val nextMode = ExtensionConversationLayout.resolve(
            availableWidthDp = availableWidthDp,
            requested = active.intent.presentation,
            supportsPanel = panelAllowed(),
        )
        if (nextMode != layoutMode) {
            layoutMode = nextMode
            publish()
        }
    }

    fun setDraft(text: String) {
        val active = ensureCurrentVisit() ?: return
        if (active.draft == text) return
        active.draft = text
        publish()
    }

    fun useSuggestedStarter(suggestion: String) {
        val active = ensureCurrentVisit() ?: return
        val next = appendSuggestedStarter(active.draft, suggestion)
        if (next == active.draft) return
        active.draft = next
        publish()
    }

    fun toggleScopeDetails() {
        if (ensureCurrentVisit() == null) return
        scopeExpanded = !scopeExpanded
        publish()
    }

    fun setContext(next: ExtensionConversationContextSummary?) {
        if (ensureCurrentVisit() == null) return
        context = (next ?: ExtensionConversationContextSummary()).sanitized()
        publish()
    }

    fun setActions(next: ExtensionConversationActions) {
        actions = next
        publish()
    }

    /** Updates the active visit's binding state while keeping the user's editable local draft intact. */
    fun applyBinding(next: ExtensionConversationBinding) {
        if (ensureCurrentVisit() == null) return
        resolveJob?.cancel()
        resolveJob = null
        bindingSequence++
        binding = next.normalize()
        busyAction = null
        feedback = null
        publish()
    }

    private suspend fun runAction(
        kind: ExtensionConversationActionKind,
        handler: (suspend (ExtensionConversationVisit) -> ExtensionConversationBinding?)?,
        unavailable: ExtensionConversationFeedbackMessage,
    ): Boolean {
        val active = ensureCurrentVisit() ?: return false
        if (busyAction != null) return false
        if (handler == null) {
            feedback = ExtensionConversationFeedback(ExtensionConversationFeedbackTone.Info, unavailable)
            publish()
            return false
        }

        val seq = visitSequence
        val sentDraft = active.draft
        busyAction = kind
        feedback = null
        publish()

        try {
            val next = handler(active)
            if (seq != visitSequence || visit !== active || !active.isCurrent()) {
                if (visit === active && !active.isCurrent()) {
                    resetInternal()
                    publish()
                }
                return false
            }
            if (next != null) {
                resolveJob?.cancel()
                resolveJob = null
                bindingSequence++
                val normalized = next.normalize()
                binding = normalized
                if (kind == ExtensionConversationActionKind.SendDraft &&
                    normalized is ExtensionConversationBinding.Active &&
                    active.draft == sentDraft
                ) {
                    active.draft = ""
                }
            }
            return true
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            if (seq != visitSequence || visit !== active || !active.isCurrent()) {
                if (visit === active && !active.isCurrent()) {
                    resetInternal()
                    publish()
                }
                return false
            }
            feedback = ExtensionConversationFeedback(
                ExtensionConversationFeedbackTone.Error,
                ExtensionConversationFeedbackMessage.ActionFailed,
            )
            return false
        } finally {
            if (seq == visitSequence && visit === active) {
                busyAction = null
                publish()
            }
        }
    }

    suspend fun sendDraft(): Boolean {
        val active = ensureCurrentVisit() ?: return false
        if (binding !is ExtensionConversationBinding.Unbound) return false
        val trimmed = active.draft.trim()
        if (trimmed.isEmpty()) return false
        val sendHandler = actions.sendDraft
        return runAction(
            kind = ExtensionConversationActionKind.SendDraft,
            handler = sendHandler?.let { fn -> { v -> fn(trimmed, v) } },
            unavailable = ExtensionConversationFeedbackMessage.SendNotConnected,
        )
    }

    suspend fun startNew(): Boolean {
        val startHandler = actions.startNew
        return runAction(
            kind = ExtensionConversationActionKind.StartNew,
            handler = startHandler?.let { fn -> { v -> fn(v.draft, v) } },
            unavailable = ExtensionConversationFeedbackMessage.ActionUnavailable,
        )
    }

    suspend fun reconnect(): Boolean {
        val reconnectHandler = actions.reconnect
        return runAction(
            kind = ExtensionConversationActionKind.Reconnect,
            handler = reconnectHandler?.let { fn -> { v -> fn(v.draft, v) } },
            unavailable = ExtensionConversationFeedbackMessage.ActionUnavailable,
        )
    }

    suspend fun retry(): Boolean {
        val retryHandler = actions.retry ?: resolveBinding
        return runAction(
            kind = ExtensionConversationActionKind.Retry,
            handler = retryHandler,
            unavailable = ExtensionConversationFeedbackMessage.ActionUnavailable,
        )
    }

    /** Hands off a host-verified active or archived binding to the full Assistant route on explicit user gesture. */
    suspend fun openBoundSession(): Boolean {
        val active = ensureCurrentVisit() ?: return false
        if (busyAction != null || binding.verifiedBoundSession() == null) return false

        val seq = visitSequence
        busyAction = ExtensionConversationActionKind.OpenFull
        feedback = null
        publish()

        try {
            val opened = active.openBoundSession()
            if (opened) {
                if (seq == visitSequence && visit === active) {
                    visible = false
                    feedback = null
                }
                return true
            }
            if (seq != visitSequence || visit !== active || !active.isCurrent()) {
                if (visit === active && !active.isCurrent()) {
                    resetInternal()
                    publish()
                }
                return false
            }
            feedback = ExtensionConversationFeedback(
                ExtensionConversationFeedbackTone.Error,
                ExtensionConversationFeedbackMessage.OpenFullFailed,
            )
            return false
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            if (seq != visitSequence || visit !== active || !active.isCurrent()) {
                if (visit === active && !active.isCurrent()) {
                    resetInternal()
                    publish()
                }
                return false
            }
            feedback = ExtensionConversationFeedback(
                ExtensionConversationFeedbackTone.Error,
                ExtensionConversationFeedbackMessage.OpenFullFailed,
            )
            return false
        } finally {
            if (seq == visitSequence && visit === active) {
                busyAction = null
                publish()
            }
        }
    }

    fun snapshot(): ExtensionConversationUiState {
        val active = visit?.takeIf { it.isCurrent() }
        val activeBinding = if (active != null) binding else ExtensionConversationBinding.Unsupported()
        val boundKey = if (active != null) activeBinding.verifiedBoundSession() else null
        val contextTitle = if (active != null) context.title else null
        val bindingTitle = when (activeBinding) {
            is ExtensionConversationBinding.Active -> activeBinding.title
            is ExtensionConversationBinding.Archived -> activeBinding.title
            else -> null
        }
        return ExtensionConversationUiState(
            visible = active != null && visible,
            layoutMode = layoutMode,
            hasVisit = active != null,
            visitSequence = visitSequence,
            binding = activeBinding,
            boundSession = boundKey,
            draft = active?.draft.orEmpty(),
            scopeExpanded = active != null && scopeExpanded,
            headerTitle = contextTitle ?: bindingTitle,
            titleShownInHeader = contextTitle != null,
            subtitle = if (active != null) context.focus else null,
            includedItems = if (active != null) context.included else emptyList(),
            excludedItems = if (active != null) context.excluded else emptyList(),
            busyAction = if (active != null) busyAction else null,
            feedback = if (active != null) feedback else null,
            canSendDraft = actions.sendDraft != null,
            showComposerDock = active != null && boundKey == null,
        )
    }

    companion object {
        val DEFAULT_PRESENTATIONS: Set<ExtensionWorkspacePresentation> = setOf(
            ExtensionWorkspacePresentation.Adaptive,
            ExtensionWorkspacePresentation.Panel,
            ExtensionWorkspacePresentation.Sheet,
        )
    }
}
