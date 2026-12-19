package persona.feature.assistant.overview

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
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
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.ExtensionUiEvent
import persona.core.contracts.api.ExtensionUi
import persona.core.contracts.api.ExtensionUiContext
import persona.core.contracts.api.ExtensionUiNotFound
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.ExtensionUiResult
import persona.core.contracts.api.ExtensionUiUnsupported
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionViewAction
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.api.ExtensionViewSection
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JLinearProgress
import persona.core.designsystem.JLoading
import persona.core.designsystem.JRow
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JStat
import persona.core.designsystem.JStatGrid
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalViewBlocks
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.ExtensionUiRoute
import persona.feature.assistant.R

/** State of one declarative `overview_card` loaded through [ExtensionUi]. */
data class OverviewCardUiState(
    val view: ExtensionView? = null,
    val loading: Boolean = true,
    val actingActionId: String? = null,
    val error: String? = null,
    val unsupported: Boolean = false,
) {
    val busy: Boolean get() = loading || actingActionId != null
}

/** Result of executing an interactive action on an `overview_card`. */
data class OverviewCardActionOutcome(
    val toast: String? = null,
    val openUrl: String? = null,
    val openRoute: ExtensionUiRoute? = null,
    val error: String? = null,
)

/** Stateful controller for a single extension `overview_card` (loads, refreshes, executes interactive actions). */
class OverviewExtensionCardController(
    private val api: ExtensionUi,
    val place: ExtensionUiPlace,
) {
    private val context = ExtensionUiContext(size = "compact", platform = "android")
    private val mutable = MutableStateFlow(OverviewCardUiState())
    val state: StateFlow<OverviewCardUiState> = mutable.asStateFlow()

    suspend fun load() {
        mutable.update { it.copy(loading = true, error = null) }
        try {
            val view = api.renderUi(place.extension, place.id, context = context, state = mutable.value.view?.state)
            mutable.value = OverviewCardUiState(view = view, loading = false)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: ExtensionUiUnsupported) {
            mutable.value = OverviewCardUiState(loading = false, unsupported = true)
        } catch (_: ExtensionUiNotFound) {
            mutable.value = OverviewCardUiState(loading = false, unsupported = true)
        } catch (failure: Exception) {
            mutable.update {
                it.copy(loading = false, error = failure.message?.takeIf(String::isNotBlank) ?: "")
            }
        }
    }

    suspend fun press(
        action: ExtensionViewAction,
        values: Map<String, String>? = null,
    ): OverviewCardActionOutcome {
        action.push?.let { push ->
            val route = ExtensionUiRoute(
                extensionId = place.extension,
                uiId = push.ui?.takeIf { it.isNotBlank() } ?: place.id,
                title = push.title?.takeIf { it.isNotBlank() } ?: place.title.ifBlank { place.id },
                state = push.state.orEmpty(),
                depth = 1,
            )
            return OverviewCardActionOutcome(openRoute = route)
        }
        val currentState = mutable.value.view?.state
        mutable.update { it.copy(actingActionId = action.id, error = null) }
        return try {
            val result = api.uiAction(
                extension = place.extension,
                ui = place.id,
                action = action.id,
                context = context,
                state = currentState,
                values = values,
            )
            applyResult(result)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            mutable.update { it.copy(actingActionId = null) }
            OverviewCardActionOutcome(error = failure.message?.takeIf(String::isNotBlank) ?: "")
        }
    }

    private suspend fun applyResult(result: ExtensionUiResult): OverviewCardActionOutcome {
        when {
            result.view != null -> mutable.update { it.copy(view = result.view, actingActionId = null, error = null) }
            result.items.isNotEmpty() -> {
                val patched = patchItems(mutable.value.view, result.items)
                mutable.update { it.copy(view = patched, actingActionId = null, error = null) }
            }
            result.pop -> {
                mutable.update { it.copy(actingActionId = null) }
                load()
            }
            result.push == null && result.toast.isNullOrBlank() && result.openUrl.isNullOrBlank() -> {
                mutable.update { it.copy(actingActionId = null) }
                load()
            }
            else -> mutable.update { it.copy(actingActionId = null) }
        }
        val pushRoute = result.push?.let { push ->
            ExtensionUiRoute(
                extensionId = place.extension,
                uiId = push.ui?.takeIf { it.isNotBlank() } ?: place.id,
                title = push.title?.takeIf { it.isNotBlank() } ?: place.title.ifBlank { place.id },
                state = push.state.orEmpty(),
                depth = 1,
            )
        }
        return OverviewCardActionOutcome(
            toast = result.toast?.takeIf { it.isNotBlank() },
            openUrl = result.openUrl?.takeIf { it.isNotBlank() },
            openRoute = pushRoute,
        )
    }

    companion object {
        internal fun patchItems(view: ExtensionView?, updated: List<ExtensionViewItem>): ExtensionView? {
            if (view == null || updated.isEmpty()) return view
            val byKey = updated.filter { !it.key.isNullOrBlank() }.associateBy { it.key!! }
            if (byKey.isEmpty()) return view
            return view.copy(
                sections = view.sections.map { section ->
                    section.copy(items = section.items.map { item -> item.key?.let(byKey::get) ?: item })
                },
            )
        }
    }
}

internal fun overviewExtensionSubtitle(extensionName: String?, title: String): String? {
    val clean = extensionName?.trim()?.takeIf { it.isNotEmpty() } ?: return null
    return if (clean.equals(title.trim(), ignoreCase = true)) null else clean
}

private fun isHttpsUrl(url: String): Boolean = url.startsWith("https://", ignoreCase = true)

private fun isInteractiveCardItem(item: ExtensionViewItem): Boolean = when (item.type) {
    "button" -> item.action != null
    "segmented" -> item.action != null && !item.choices.isNullOrEmpty()
    "row" -> item.action != null && (item.action!!.id.isNotEmpty() || item.action!!.push != null)
    "link" -> !item.url.isNullOrBlank()
    else -> false
}

private sealed interface SectionChunk {
    data class Declarative(val items: List<ExtensionViewItem>) : SectionChunk
    data class Interactive(val item: ExtensionViewItem) : SectionChunk
}

private fun partitionSectionItems(items: List<ExtensionViewItem>): List<SectionChunk> {
    val chunks = mutableListOf<SectionChunk>()
    val buffer = mutableListOf<ExtensionViewItem>()
    fun flush() {
        if (buffer.isNotEmpty()) {
            chunks += SectionChunk.Declarative(buffer.toList())
            buffer.clear()
        }
    }
    for (item in items) {
        if (isInteractiveCardItem(item)) {
            flush()
            chunks += SectionChunk.Interactive(item)
        } else {
            buffer += item
        }
    }
    flush()
    return chunks
}

private data class PendingCardConfirmation(
    val title: String,
    val message: String,
    val destructive: Boolean,
    val action: ExtensionViewAction,
    val values: Map<String, String>? = null,
)

/**
 * Renders one extension `overview_card` inside Overview, reusing Android's existing `persona-view` declarative
 * renderer ([LocalViewBlocks]) for display items while wiring interactive actions directly to [ExtensionUi].
 */
/** Whether [this] `extension_ui` event invalidates the card described by [place] (id-scoped or extension-wide broadcast). */
internal fun ExtensionUiEvent.invalidatesCard(place: ExtensionUiPlace): Boolean =
    invalidate && extension == place.extension && (id.isNullOrEmpty() || id == place.id)

@Composable
fun OverviewExtensionCard(
    api: ExtensionUi,
    place: ExtensionUiPlace,
    onOpenRoute: (ExtensionUiRoute) -> Unit,
    modifier: Modifier = Modifier,
    invalidations: Flow<ExtensionUiEvent> = emptyFlow(),
) {
    val controller = remember(api, place.extension, place.id) { OverviewExtensionCardController(api, place) }
    val state by controller.state.collectAsState()
    val scope = rememberCoroutineScope()
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val feedback = LocalAppFeedback.current
    val uriHandler = LocalUriHandler.current
    val actionFailedFallback = stringResource(R.string.assistant_overview_ext_action_failed)
    var pendingConfirm by remember(place.extension, place.id) { mutableStateOf<PendingCardConfirmation?>(null) }

    LaunchedEffect(controller) { controller.load() }
    LaunchedEffect(controller, invalidations) {
        invalidations.collect { ev ->
            if (ev.invalidatesCard(place)) controller.load()
        }
    }
    val refreshSeconds = state.view?.refreshAfter?.takeIf { it > 0 }
    LaunchedEffect(controller, refreshSeconds, lifecycle) {
        if (refreshSeconds == null) return@LaunchedEffect
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            while (true) {
                delay(refreshSeconds * 1000L)
                controller.load()
            }
        }
    }

    if (state.unsupported) return

    fun handleOutcome(outcome: OverviewCardActionOutcome) {
        outcome.toast?.let { feedback?.notice(it, FeedbackStyle.Success) }
        outcome.error?.let { err ->
            feedback?.notice(err.ifBlank { actionFailedFallback }, FeedbackStyle.Error)
        }
        outcome.openRoute?.let(onOpenRoute)
        outcome.openUrl?.takeIf(::isHttpsUrl)?.let { url -> val _ = runCatching { uriHandler.openUri(url) } }
    }

    fun triggerAction(
        label: String,
        action: ExtensionViewAction,
        destructive: Boolean = false,
        values: Map<String, String>? = null,
    ) {
        val confirmText = action.confirm?.takeIf { it.isNotBlank() }
        if (confirmText != null) {
            pendingConfirm = PendingCardConfirmation(label, confirmText, destructive, action, values)
        } else {
            scope.launch { handleOutcome(controller.press(action, values)) }
        }
    }

    val title = state.view?.title?.takeIf { it.isNotBlank() } ?: place.title.ifBlank { place.id }
    val subtitle = overviewExtensionSubtitle(place.extensionName, title)
    val opensId = place.opens?.takeIf { it.isNotBlank() }

    JCard(modifier = modifier.testTag("overview-ext-card-${place.extension}-${place.id}")) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            OverviewCardHeader(
                title = title,
                subtitle = subtitle,
                opensPage = opensId != null,
                onOpen = opensId?.let { target ->
                    { onOpenRoute(ExtensionUiRoute(place.extension, target, title)) }
                },
            )
            when {
                state.view != null -> OverviewCardBody(
                    view = state.view!!,
                    state = state,
                    onAction = ::triggerAction,
                    onOpenUrl = { url -> if (isHttpsUrl(url)) { val _ = runCatching { uriHandler.openUri(url) } } },
                )
                state.error != null -> OverviewCardError(
                    detail = state.error.orEmpty(),
                    loading = state.loading,
                    onRetry = { scope.launch { controller.load() } },
                )
                else -> JLoading(text = stringResource(R.string.assistant_overview_ext_loading))
            }
        }
    }

    pendingConfirm?.let { confirm ->
        JDialog(
            onDismiss = { pendingConfirm = null },
            title = confirm.title.ifBlank { stringResource(R.string.assistant_overview_ext_confirm_title) },
            text = confirm.message,
            destructive = confirm.destructive,
            confirm = stringResource(R.string.assistant_overview_ext_confirm_ok) to {
                val chosen = confirm
                pendingConfirm = null
                scope.launch { handleOutcome(controller.press(chosen.action, chosen.values)) }
            },
            dismiss = stringResource(R.string.assistant_overview_ext_confirm_cancel) to { pendingConfirm = null },
        )
    }
}

@Composable
private fun OverviewCardHeader(
    title: String,
    subtitle: String?,
    opensPage: Boolean,
    onOpen: (() -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val openLabel = if (opensPage) stringResource(R.string.assistant_overview_ext_open_page, title) else null
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .then(
                if (onOpen != null) Modifier.clickable(role = Role.Button, onClickLabel = openLabel, onClick = onOpen)
                else Modifier,
            ),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(title, style = type.headline, color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (subtitle != null) {
                Text(subtitle, style = type.caption, color = palette.ink3, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
        if (opensPage) {
            Spacer(Modifier.width(Tokens.Space.s))
            JIcon(PersonaIcons.disclosure, null, size = Tokens.Space.l, tint = palette.ink3)
        }
    }
}

@Composable
private fun OverviewCardError(detail: String, loading: Boolean, onRetry: () -> Unit) {
    val message = detail.ifBlank { stringResource(R.string.assistant_overview_ext_load_failed) }
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JInlineStatus(message, Modifier.weight(1f), tone = InlineTone.Failed)
        JButton(
            text = stringResource(R.string.assistant_overview_ext_retry),
            onClick = onRetry,
            kind = JButtonKind.Secondary,
            size = JButtonSize.Small,
            enabled = !loading,
        )
    }
}

@Composable
private fun OverviewCardBody(
    view: ExtensionView,
    state: OverviewCardUiState,
    onAction: (String, ExtensionViewAction, Boolean, Map<String, String>?) -> Unit,
    onOpenUrl: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val viewBlocks = LocalViewBlocks.current
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        view.sections.forEach { section ->
            if (section.items.isEmpty() && section.footer.isNullOrBlank()) return@forEach
            section.title?.takeIf { it.isNotBlank() }?.let { heading ->
                Text(heading, style = type.caption, color = palette.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            val chunks = remember(section.items) { partitionSectionItems(section.items) }
            chunks.forEach { chunk ->
                when (chunk) {
                    is SectionChunk.Declarative -> {
                        val slice = remember(chunk.items) { ExtensionView(sections = listOf(ExtensionViewSection(items = chunk.items))) }
                        if (viewBlocks != null) {
                            viewBlocks.toolView(slice)
                        } else {
                            FallbackDeclarativeItems(chunk.items)
                        }
                    }
                    is SectionChunk.Interactive -> InteractiveCardItem(chunk.item, state, onAction, onOpenUrl)
                }
            }
            section.footer?.takeIf { it.isNotBlank() }?.let { footer ->
                Text(footer, style = type.caption, color = palette.ink3)
            }
        }
    }
}

@Composable
private fun InteractiveCardItem(
    item: ExtensionViewItem,
    state: OverviewCardUiState,
    onAction: (String, ExtensionViewAction, Boolean, Map<String, String>?) -> Unit,
    onOpenUrl: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    when (item.type) {
        "button" -> item.action?.let { action ->
            val label = item.title.orEmpty()
            val destructive = item.role == "destructive"
            JButton(
                text = label,
                onClick = { onAction(label, action, destructive, null) },
                kind = if (destructive) JButtonKind.Destructive else JButtonKind.Secondary,
                size = JButtonSize.Small,
                loading = state.actingActionId == action.id,
                enabled = !state.busy,
            )
        }
        "segmented" -> {
            val choices = item.choices.orEmpty()
            val action = item.action ?: return
            val selectedIdx = choices.indexOfFirst { it.value == item.value }.coerceAtLeast(0)
            JSegmented(
                options = choices.map { JSegment(it.label) },
                selected = selectedIdx,
                onSelect = { idx ->
                    val chosen = choices.getOrNull(idx) ?: return@JSegmented
                    val values = item.name?.takeIf { it.isNotBlank() }?.let { mapOf(it to chosen.value) }
                    onAction(chosen.label, action, false, values)
                },
                compact = true,
            )
        }
        "row" -> {
            val action = item.action ?: return
            val title = item.title.orEmpty()
            val busy = state.actingActionId == action.id
            JRow(
                title = title,
                subtitle = item.subtitle?.takeIf { it.isNotBlank() },
                value = item.value?.takeIf { it.isNotBlank() },
                onClick = if (!state.busy) ({ onAction(title, action, item.role == "destructive", null) }) else null,
                chevron = !busy,
                trailing = {
                    if (busy) JSpinner()
                    else item.badge?.text?.takeIf { it.isNotBlank() }?.let { badgeText ->
                        JTag(badgeText, toneOf(item.badge?.tone))
                    }
                },
            )
        }
        "link" -> {
            val url = item.url.orEmpty()
            val title = item.title?.takeIf { it.isNotBlank() } ?: url
            JRow(
                title = title,
                onClick = { onOpenUrl(url) },
                chevron = false,
                trailing = { JIcon(PersonaIcons.openExternal, null, size = Tokens.Space.l, tint = palette.ink3) },
            )
        }
    }
}

/** Lightweight fallback renderer when [LocalViewBlocks] is absent (isolated unit tests / previews). */
@Composable
private fun FallbackDeclarativeItems(items: List<ExtensionViewItem>) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        items.forEach { item ->
            when (item.type) {
                "text", "markdown" -> Text(
                    text = item.text.orEmpty(),
                    style = when (item.style) {
                        "caption" -> type.caption
                        "secondary" -> type.callout
                        "code" -> type.code
                        "title", "headline" -> type.headline
                        else -> type.body
                    },
                    color = when (item.style) {
                        "caption" -> palette.ink3
                        "secondary" -> palette.ink2
                        else -> palette.ink
                    },
                )
                "metric" -> JStatGrid(
                    listOf(JStat(item.label.orEmpty(), item.value.orEmpty(), item.detail, toneOf(item.tone))),
                )
                "stat_grid" -> JStatGrid(
                    item.stats.orEmpty().map { JStat(it.label, it.value, it.detail, toneOf(it.tone)) },
                )
                "progress" -> Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(item.label.orEmpty(), style = type.callout, color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    JLinearProgress(item.ratio?.toFloat()?.coerceIn(0f, 1f), tone = toneOf(item.tone))
                }
                "row" -> Row(
                    Modifier.fillMaxWidth().padding(vertical = Tokens.Space.xxs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(Modifier.weight(1f)) {
                        Text(item.title.orEmpty(), style = type.body, color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        item.subtitle?.takeIf { it.isNotBlank() }?.let {
                            Text(it, style = type.caption, color = palette.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                    item.value?.takeIf { it.isNotBlank() }?.let {
                        Spacer(Modifier.width(Tokens.Space.s))
                        Text(it, style = type.callout, color = palette.ink3, maxLines = 1)
                    }
                    item.badge?.text?.takeIf { it.isNotBlank() }?.let { badgeText ->
                        Spacer(Modifier.width(Tokens.Space.s))
                        JTag(badgeText, toneOf(item.badge?.tone))
                    }
                }
                "divider" -> JDivider()
                "empty" -> Text(item.title.orEmpty(), style = type.callout, color = palette.ink2)
                "loading" -> JLoading(text = item.title)
            }
        }
    }
}

private fun toneOf(raw: String?): Tone = when (raw) {
    "positive" -> Tone.Positive
    "caution" -> Tone.Caution
    "danger" -> Tone.Danger
    else -> Tone.Neutral
}
