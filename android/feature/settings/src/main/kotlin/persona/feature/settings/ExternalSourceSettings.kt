package persona.feature.settings

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import persona.core.contracts.api.ExternalBindingMatch
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryPage
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import persona.core.contracts.api.ExternalTargetStatus
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.isExternalSourcesUnsupported
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.externalsources.ChannelChoice
import persona.core.domain.externalsources.ExternalSourcesDraft
import persona.core.domain.externalsources.NormalizedBindingSummary

private const val INITIAL_VISIBLE_BINDINGS = 5
private const val EXPAND_BINDINGS_STEP = 10

internal data class PolicySummaryEntry(
    val externalRef: ExternalRef,
    val label: String,
    val fixedProvider: String? = null,
    val fixedChannel: String? = null,
)

internal class PolicySummaryState {
    var loading by mutableStateOf(true)
    var unsupported by mutableStateOf(false)
    var error by mutableStateOf<String?>(null)
    var policies by mutableStateOf<Map<String, ExternalPolicy>>(emptyMap())
    var editing by mutableStateOf<PolicySummaryEntry?>(null)
    var refreshTick by mutableIntStateOf(0)

    fun applySaved(ref: ExternalRef, policy: ExternalPolicy) {
        policies = policies + (ExternalSourcesDraft.refKey(ref) to policy)
        refreshTick++
    }
}

@Composable
internal fun rememberPolicySummaryState(
    api: ExternalSourcesApi?,
    entries: List<PolicySummaryEntry>,
    reloadKey: Int = 0,
): PolicySummaryState {
    val res = LocalResources.current
    val keysSignature = remember(entries) { entries.joinToString("|") { ExternalSourcesDraft.refKey(it.externalRef) } }
    val state = remember(api, keysSignature) { PolicySummaryState() }

    LaunchedEffect(api, keysSignature, reloadKey, state.refreshTick) {
        if (api == null || entries.isEmpty()) {
            state.loading = false
            return@LaunchedEffect
        }
        state.loading = true
        state.error = null
        state.unsupported = false
        try {
            val refs = entries.map { it.externalRef }
            val rows = if (refs.size == 1) {
                listOf(api.readPolicy(refs.first()))
            } else {
                api.readPoliciesBatch(refs).policies
            }
            val next = LinkedHashMap<String, ExternalPolicy>(rows.size)
            rows.forEach { row ->
                next[ExternalSourcesDraft.refKey(row.externalRef)] = row.policy
            }
            state.policies = next
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (isExternalSourcesUnsupported(e)) {
                state.unsupported = true
            } else {
                state.error = ExternalSourcesText.writeErrorText(res, e)
            }
        } finally {
            state.loading = false
        }
    }
    return state
}

internal fun LazyListScope.policySummaryItems(
    entries: List<PolicySummaryEntry>,
    state: PolicySummaryState,
    title: String? = null,
    footer: String? = null,
) {
    if (entries.isEmpty() || state.unsupported) return
    item("ext-policy-summary-header") {
        JSectionHeader(title ?: stringResource(R.string.settings_ext_src_channel_defaults))
    }
    itemsIndexed(entries, key = { _, entry -> "ext-policy-${ExternalSourcesDraft.refKey(entry.externalRef)}" }) { index, entry ->
        val res = LocalResources.current
        val key = ExternalSourcesDraft.refKey(entry.externalRef)
        val policy = state.policies[key]
        val summaryText = when {
            policy != null -> ExternalSourcesText.formatPolicySummary(res, policy)
            state.loading -> stringResource(R.string.settings_ext_src_summary_loading)
            else -> stringResource(R.string.settings_ext_src_summary_unavailable)
        }
        JGroupItem(GroupPosition.of(index, entries.size)) {
            JRow(
                title = entry.label,
                subtitle = summaryText,
                leadingIcon = providerIcon(entry.externalRef.provider),
                modifier = Modifier.testTag(
                    if (entry.externalRef.channel.isNullOrBlank()) {
                        "ext-policy-row-${entry.externalRef.provider}"
                    } else {
                        "ext-policy-row-${entry.externalRef.provider}-${entry.externalRef.channel}"
                    },
                ),
                onClick = { state.editing = entry },
            )
        }
    }
    item("ext-policy-summary-footer") {
        SettingsCaption(
            footer ?: stringResource(R.string.settings_ext_src_channel_hint),
            Modifier.padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.s),
        )
    }
}

private fun providerIcon(provider: String) = when (ExternalSourcesDraft.providerOf(provider)) {
    "mail" -> PersonaIcons.mail
    "lark" -> PersonaIcons.channels
    "github" -> PersonaIcons.forkChat
    else -> PersonaIcons.link
}

internal class ConnectedWorkState {
    var loading by mutableStateOf(true)
    var unsupported by mutableStateOf(false)
    var error by mutableStateOf<String?>(null)
    var rawSummary by mutableStateOf<ExternalBindingSummary?>(null)

    var extraActiveBindings by mutableStateOf<List<ExternalBindingMatch>>(emptyList())
    var activeExtraPage by mutableStateOf<ExternalSummaryPage?>(null)
    var activeNextOffset by mutableIntStateOf(0)
    var loadingMoreActive by mutableStateOf(false)
    var loadMoreError by mutableStateOf<String?>(null)

    var includeDone by mutableStateOf(false)
    var visibleCount by mutableIntStateOf(INITIAL_VISIBLE_BINDINGS)

    var finishedLoading by mutableStateOf(false)
    var finishedError by mutableStateOf<String?>(null)
    var finishedBase by mutableStateOf<NormalizedBindingSummary?>(null)
    var extraFinishedBindings by mutableStateOf<List<ExternalBindingMatch>>(emptyList())
    var finishedExtraPage by mutableStateOf<ExternalSummaryPage?>(null)
    var finishedNextOffset by mutableIntStateOf(0)
    var loadingMoreFinished by mutableStateOf(false)

    var directionTitles by mutableStateOf<Map<String, String>>(emptyMap())
    var todoTitles by mutableStateOf<Map<String, String>>(emptyMap())

    var attempt by mutableIntStateOf(0)
    var finishedAttempt by mutableIntStateOf(0)

    fun reload() {
        attempt++
    }
}

@Composable
internal fun rememberConnectedWorkState(
    api: ExternalSourcesApi?,
    provider: String? = null,
    channel: String? = null,
    reloadKey: Int = 0,
): ConnectedWorkState {
    val res = LocalResources.current
    val state = remember(api, provider, channel) { ConnectedWorkState() }

    LaunchedEffect(api, provider, channel, reloadKey, state.attempt) {
        if (api == null) {
            state.loading = false
            return@LaunchedEffect
        }
        state.loading = true
        state.error = null
        state.unsupported = false
        state.extraActiveBindings = emptyList()
        state.activeExtraPage = null
        state.loadMoreError = null
        try {
            val summary = api.bindingSummary(
                provider = provider,
                channel = channel,
                range = ExternalSummaryRange.Active,
                window = ExternalSummaryWindow(limit = INITIAL_VISIBLE_BINDINGS, offset = 0),
            )
            state.rawSummary = summary
            state.activeNextOffset = ExternalSourcesDraft.normalizeExternalBindingSummary(summary).nextOffset
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (isExternalSourcesUnsupported(e)) {
                state.unsupported = true
            } else {
                state.error = ExternalSourcesText.writeErrorText(res, e)
            }
        } finally {
            state.loading = false
        }
    }

    val normalized = remember(state.rawSummary) { ExternalSourcesDraft.normalizeExternalBindingSummary(state.rawSummary) }

    LaunchedEffect(api, provider, channel, state.includeDone, state.rawSummary, state.finishedAttempt) {
        if (api == null || !state.includeDone || state.rawSummary == null) {
            state.finishedLoading = false
            if (!state.includeDone) {
                state.finishedBase = null
                state.extraFinishedBindings = emptyList()
                state.finishedExtraPage = null
                state.finishedError = null
            }
            return@LaunchedEffect
        }
        state.finishedLoading = true
        state.finishedError = null
        state.extraFinishedBindings = emptyList()
        state.finishedExtraPage = null
        try {
            val finished = ExternalSourcesDraft.fetchFinishedBindingSummary(
                api = api,
                provider = provider,
                channel = channel,
                doneOnlySupported = normalized.doneOnlySupported,
                window = ExternalSummaryWindow(limit = INITIAL_VISIBLE_BINDINGS, offset = 0),
            )
            state.finishedBase = finished
            state.finishedNextOffset = finished.nextOffset
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            state.finishedError = ExternalSourcesText.writeErrorText(res, e)
        } finally {
            state.finishedLoading = false
        }
    }

    val needsDirectionTitle = remember(normalized.bindings, state.extraActiveBindings, state.finishedBase, state.extraFinishedBindings) {
        val all = normalized.bindings + state.extraActiveBindings + state.finishedBase?.bindings.orEmpty() + state.extraFinishedBindings
        all.any { it.targetKind == "direction" && it.targetTitle.isNullOrBlank() }
    }
    LaunchedEffect(api, needsDirectionTitle) {
        if (api == null || !needsDirectionTitle) return@LaunchedEffect
        try {
            state.directionTitles = api.directions().associate { it.id to it.displayTitle }.filterValues { it.isNotBlank() }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
        }
    }

    val needsTodoTitle = remember(normalized.bindings, state.extraActiveBindings, state.finishedBase, state.extraFinishedBindings) {
        val all = normalized.bindings + state.extraActiveBindings + state.finishedBase?.bindings.orEmpty() + state.extraFinishedBindings
        all.any { it.targetKind == "todo" && it.targetTitle.isNullOrBlank() }
    }
    LaunchedEffect(api, needsTodoTitle) {
        if (api == null || !needsTodoTitle) return@LaunchedEffect
        try {
            state.todoTitles = api.todos().associate { it.id to it.title }.filterValues { it.isNotBlank() }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
        }
    }

    return state
}

internal fun LazyListScope.connectedWorkItems(
    api: ExternalSourcesApi,
    scope: CoroutineScope,
    state: ConnectedWorkState,
    provider: String? = null,
    channel: String? = null,
    title: String? = null,
    hideEmpty: Boolean = false,
    onOpenDirection: (String) -> Unit,
    onOpenTodo: ((String) -> Unit)? = null,
) {
    if (state.unsupported) return
    val normalized = ExternalSourcesDraft.normalizeExternalBindingSummary(state.rawSummary)
    val allActiveRaw = if (state.extraActiveBindings.isEmpty()) {
        normalized.bindings
    } else {
        ExternalSourcesDraft.dedupeExternalBindings(normalized.bindings + state.extraActiveBindings)
    }
    val finishedBase = state.finishedBase
    val finishedBindings = if (state.extraFinishedBindings.isEmpty()) {
        finishedBase?.bindings.orEmpty()
    } else {
        ExternalSourcesDraft.dedupeExternalBindings(finishedBase?.bindings.orEmpty() + state.extraFinishedBindings)
    }
    val finishedKeys = finishedBindings.map { ExternalSourcesDraft.externalBindingSummaryKey(it) }.toSet()
    val activeBindings = if (finishedKeys.isEmpty()) {
        allActiveRaw
    } else {
        allActiveRaw.filter { ExternalSourcesDraft.externalBindingSummaryKey(it) !in finishedKeys }
    }
    val showSection = !hideEmpty || state.loading || state.error != null ||
        activeBindings.isNotEmpty() || normalized.omittedDoneCount > 0 || state.includeDone
    if (!showSection) return

    val activePage = state.activeExtraPage ?: normalized.page
    val activePaged = normalized.page != null
    val activeHasMore = activePage?.hasMore == true
    val overlap = allActiveRaw.size - activeBindings.size
    val totalActiveExpected = if (activePaged) {
        maxOf(activeBindings.size, (activePage?.total ?: normalized.totalCount) - overlap)
    } else {
        activeBindings.size
    }

    val finishedPage = state.finishedExtraPage ?: finishedBase?.page
    val finishedPaged = finishedBase?.page != null
    val finishedHasMore = finishedPage?.hasMore == true
    val totalFinishedExpected = if (state.includeDone) {
        if (finishedPaged) maxOf(finishedBindings.size, finishedPage?.total ?: finishedBase.totalCount)
        else finishedBindings.size
    } else 0

    val visibleActive = activeBindings.take(state.visibleCount)
    val finishedLimit = INITIAL_VISIBLE_BINDINGS + maxOf(0, state.visibleCount - maxOf(INITIAL_VISIBLE_BINDINGS, totalActiveExpected))
    val visibleFinished = if (state.includeDone) finishedBindings.take(finishedLimit) else emptyList()

    val remainingActive = maxOf(0, totalActiveExpected - visibleActive.size)
    val remainingFinished = if (state.includeDone) maxOf(0, totalFinishedExpected - visibleFinished.size) else 0
    val remainingCount = remainingActive + remainingFinished
    val canShowMore = remainingCount > 0 || (activePaged && activeHasMore) || (state.includeDone && finishedPaged && finishedHasMore)
    val nextExpandCount = if (remainingCount > 0) minOf(remainingCount, EXPAND_BINDINGS_STEP) else EXPAND_BINDINGS_STEP
    val canShowFewer = state.visibleCount > INITIAL_VISIBLE_BINDINGS &&
        (visibleActive.size + visibleFinished.size) >
        minOf(activeBindings.size, INITIAL_VISIBLE_BINDINGS) + minOf(if (state.includeDone) finishedBindings.size else 0, INITIAL_VISIBLE_BINDINGS)
    val loadingMore = state.loadingMoreActive || state.loadingMoreFinished
    val showFinishedToggle = state.rawSummary != null && (state.includeDone || normalized.omittedDoneCount > 0)

    val activeHeaderTotal = if (activePaged) totalActiveExpected else maxOf(activeBindings.size, normalized.totalCount - overlap)
    val visibleTotal = activeHeaderTotal + if (state.includeDone && finishedBase != null) totalFinishedExpected else 0

    item("connected-work-header") {
        val trailingText = if (state.rawSummary != null && visibleTotal > 0) {
            if (!(state.includeDone && finishedBase != null) && normalized.hasServerCounts) {
                stringResource(R.string.settings_ext_src_flows_count_active, visibleTotal)
            } else {
                pluralStringResource(R.plurals.settings_ext_src_flows_count_total, visibleTotal, visibleTotal)
            }
        } else null
        JSectionHeader(
            title = title ?: stringResource(R.string.settings_ext_src_flows),
            trailing = trailingText,
        )
    }

    if (state.loading && state.rawSummary == null) {
        item("connected-work-loading") { JLoading() }
    }
    state.error?.let { err ->
        item("connected-work-error") {
            JNotice(
                text = err,
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.settings_ext_src_retry),
                onAction = { state.reload() },
            )
        }
    }

    if (state.rawSummary != null && visibleActive.isEmpty()) {
        item("connected-work-empty-active") {
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(
                        if (showFinishedToggle) R.string.settings_ext_src_no_active_flows
                        else R.string.settings_ext_src_no_flows,
                    ),
                )
            }
        }
    }

    if (visibleActive.isNotEmpty()) {
        itemsIndexed(visibleActive, key = { _, b -> "active-${ExternalSourcesDraft.externalBindingSummaryKey(b)}" }) { index, binding ->
            ConnectedWorkBindingRow(
                binding = binding,
                position = GroupPosition.of(index, visibleActive.size),
                directionTitles = state.directionTitles,
                todoTitles = state.todoTitles,
                onOpenDirection = onOpenDirection,
                onOpenTodo = onOpenTodo,
            )
        }
    }

    if (state.includeDone) {
        item("connected-work-finished-header") {
            JSectionHeader(
                title = stringResource(R.string.settings_ext_src_finished_section),
                count = totalFinishedExpected.takeIf { finishedBase != null && it > 0 },
            )
        }
        if (state.finishedLoading && finishedBase == null) {
            item("connected-work-finished-loading") { JLoading() }
        }
        state.finishedError?.let { err ->
            item("connected-work-finished-error") {
                JNotice(
                    text = err,
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_ext_src_retry),
                    onAction = { state.finishedAttempt++ },
                )
            }
        }
        if (visibleFinished.isNotEmpty()) {
            itemsIndexed(visibleFinished, key = { _, b -> "finished-${ExternalSourcesDraft.externalBindingSummaryKey(b)}" }) { index, binding ->
                ConnectedWorkBindingRow(
                    binding = binding,
                    position = GroupPosition.of(index, visibleFinished.size),
                    directionTitles = state.directionTitles,
                    todoTitles = state.todoTitles,
                    onOpenDirection = onOpenDirection,
                    onOpenTodo = onOpenTodo,
                )
            }
        }
    }

    state.loadMoreError?.let { err ->
        item("connected-work-load-more-error") {
            val res = LocalResources.current
            JNotice(
                text = err,
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.settings_ext_src_retry),
                onAction = {
                    loadMoreConnectedWork(
                        api = api,
                        scope = scope,
                        state = state,
                        provider = provider,
                        channel = channel,
                        remainingActive = remainingActive,
                        activePaged = activePaged,
                        activeHasMore = activeHasMore,
                        activeSize = activeBindings.size,
                        totalActiveExpected = totalActiveExpected,
                        remainingFinished = remainingFinished,
                        finishedPaged = finishedPaged,
                        finishedHasMore = finishedHasMore,
                        finishedSize = finishedBindings.size,
                        finishedLimit = finishedLimit,
                        doneOnlySupported = normalized.doneOnlySupported,
                        errorFormatter = { ExternalSourcesText.writeErrorText(res, it) },
                    )
                },
            )
        }
    }

    if (canShowMore || canShowFewer || showFinishedToggle) {
        item("connected-work-controls") {
            val res = LocalResources.current
            ConnectedWorkControlsRow(
                canShowMore = canShowMore,
                nextExpandCount = nextExpandCount,
                canShowFewer = canShowFewer,
                loadingMore = loadingMore,
                showFinishedToggle = showFinishedToggle,
                includeDone = state.includeDone,
                omittedDoneCount = normalized.omittedDoneCount,
                onShowMore = {
                    loadMoreConnectedWork(
                        api = api,
                        scope = scope,
                        state = state,
                        provider = provider,
                        channel = channel,
                        remainingActive = remainingActive,
                        activePaged = activePaged,
                        activeHasMore = activeHasMore,
                        activeSize = activeBindings.size,
                        totalActiveExpected = totalActiveExpected,
                        remainingFinished = remainingFinished,
                        finishedPaged = finishedPaged,
                        finishedHasMore = finishedHasMore,
                        finishedSize = finishedBindings.size,
                        finishedLimit = finishedLimit,
                        doneOnlySupported = normalized.doneOnlySupported,
                        errorFormatter = { ExternalSourcesText.writeErrorText(res, it) },
                    )
                },
                onShowFewer = { state.visibleCount = INITIAL_VISIBLE_BINDINGS },
                onToggleFinished = { state.includeDone = !state.includeDone },
            )
        }
    }
}

private fun loadMoreConnectedWork(
    api: ExternalSourcesApi,
    scope: CoroutineScope,
    state: ConnectedWorkState,
    provider: String?,
    channel: String?,
    remainingActive: Int,
    activePaged: Boolean,
    activeHasMore: Boolean,
    activeSize: Int,
    totalActiveExpected: Int,
    remainingFinished: Int,
    finishedPaged: Boolean,
    finishedHasMore: Boolean,
    finishedSize: Int,
    finishedLimit: Int,
    doneOnlySupported: Boolean,
    errorFormatter: (Throwable) -> String,
) {
    if (state.loadingMoreActive || state.loadingMoreFinished) return
    state.loadMoreError = null
    if (remainingActive > 0 || (activePaged && activeHasMore)) {
        val targetVisible = state.visibleCount + EXPAND_BINDINGS_STEP
        if (activePaged && activeHasMore && activeSize < targetVisible) {
            state.loadingMoreActive = true
            val offset = state.activeNextOffset
            scope.launch {
                try {
                    val raw = api.bindingSummary(
                        provider = provider,
                        channel = channel,
                        range = ExternalSummaryRange.Active,
                        window = ExternalSummaryWindow(limit = EXPAND_BINDINGS_STEP, offset = offset),
                    )
                    val pageData = ExternalSourcesDraft.normalizeExternalBindingSummary(raw)
                    state.extraActiveBindings = ExternalSourcesDraft.dedupeExternalBindings(
                        state.extraActiveBindings + pageData.bindings,
                    )
                    state.activeExtraPage = pageData.page?.let { p -> p.copy(hasMore = pageData.rawCount > 0 && p.hasMore) }
                    state.activeNextOffset = pageData.page?.let { it.offset + pageData.rawCount } ?: (offset + pageData.rawCount)
                    state.visibleCount = maxOf(state.visibleCount, targetVisible)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    state.loadMoreError = errorFormatter(e)
                } finally {
                    state.loadingMoreActive = false
                }
            }
        } else {
            state.visibleCount = targetVisible
        }
        return
    }
    if (state.includeDone && (remainingFinished > 0 || (finishedPaged && finishedHasMore))) {
        val nextVisible = maxOf(state.visibleCount, totalActiveExpected) + EXPAND_BINDINGS_STEP
        val targetFinished = finishedLimit + EXPAND_BINDINGS_STEP
        if (finishedPaged && finishedHasMore && finishedSize < targetFinished) {
            state.loadingMoreFinished = true
            val offset = state.finishedNextOffset
            scope.launch {
                try {
                    val pageData = ExternalSourcesDraft.fetchFinishedBindingSummary(
                        api = api,
                        provider = provider,
                        channel = channel,
                        doneOnlySupported = doneOnlySupported,
                        window = ExternalSummaryWindow(limit = EXPAND_BINDINGS_STEP, offset = offset),
                    )
                    state.extraFinishedBindings = ExternalSourcesDraft.dedupeExternalBindings(
                        state.extraFinishedBindings + pageData.bindings,
                    )
                    state.finishedExtraPage = pageData.page?.let { p -> p.copy(hasMore = pageData.rawCount > 0 && p.hasMore) }
                    state.finishedNextOffset = pageData.page?.let { it.offset + pageData.rawCount } ?: (offset + pageData.rawCount)
                    state.visibleCount = maxOf(state.visibleCount, nextVisible)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    state.loadMoreError = errorFormatter(e)
                } finally {
                    state.loadingMoreFinished = false
                }
            }
        } else {
            state.visibleCount = nextVisible
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ConnectedWorkControlsRow(
    canShowMore: Boolean,
    nextExpandCount: Int,
    canShowFewer: Boolean,
    loadingMore: Boolean,
    showFinishedToggle: Boolean,
    includeDone: Boolean,
    omittedDoneCount: Int,
    onShowMore: () -> Unit,
    onShowFewer: () -> Unit,
    onToggleFinished: () -> Unit,
) {
    FlowRow(
        modifier = Modifier
            .fillMaxWidth()
            .padding(top = Tokens.Space.xs)
            .testTag("connected-work-controls"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (canShowMore) {
            JButton(
                text = stringResource(R.string.settings_ext_src_show_more, nextExpandCount),
                onClick = onShowMore,
                modifier = Modifier.testTag("connected-work-show-more"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                enabled = !loadingMore,
                loading = loadingMore,
            )
        }
        if (canShowFewer) {
            JButton(
                text = stringResource(R.string.settings_ext_src_show_fewer),
                onClick = onShowFewer,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                enabled = !loadingMore,
            )
        }
        if (showFinishedToggle) {
            JButton(
                text = if (includeDone) stringResource(R.string.settings_ext_src_hide_finished)
                else stringResource(R.string.settings_ext_src_show_finished, omittedDoneCount),
                onClick = onToggleFinished,
                modifier = Modifier.testTag("connected-work-toggle-finished"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
            )
        }
    }
}

@Composable
private fun ConnectedWorkBindingRow(
    binding: ExternalBindingMatch,
    position: GroupPosition,
    directionTitles: Map<String, String>,
    todoTitles: Map<String, String>,
    onOpenDirection: (String) -> Unit,
    onOpenTodo: ((String) -> Unit)?,
) {
    val res = LocalResources.current
    val label = binding.targetTitle?.trim()?.takeIf { it.isNotEmpty() }
        ?: (if (binding.targetKind == "direction") directionTitles[binding.targetId] else todoTitles[binding.targetId])?.takeIf { it.isNotBlank() }
        ?: stringResource(if (binding.targetKind == "direction") R.string.settings_ext_src_direction else R.string.settings_ext_src_todo)
    val refText = ExternalSourcesText.externalRefLabel(res, binding.externalRef)
    val status = ExternalSourcesDraft.externalTargetStatus(binding)
    val done = status == ExternalTargetStatus.Completed || status == ExternalTargetStatus.Cancelled
    val click: (() -> Unit)? = if (binding.targetKind == "direction") {
        { onOpenDirection(binding.targetId) }
    } else {
        onOpenTodo?.let { open -> { open(binding.targetId) } }
    }

    JGroupItem(position) {
        JRow(
            title = label,
            subtitle = refText,
            leadingIcon = if (binding.targetKind == "direction") PersonaIcons.goal else PersonaIcons.todo,
            trailing = if (done || binding.source == "repository_link") {
                {
                    Row(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        if (done) {
                            JTag(
                                text = stringResource(
                                    if (status == ExternalTargetStatus.Cancelled) R.string.settings_ext_src_cancelled
                                    else R.string.settings_ext_src_completed,
                                ),
                                tone = if (status == ExternalTargetStatus.Completed) Tone.Positive else Tone.Neutral,
                            )
                        }
                        if (binding.source == "repository_link") {
                            JTag(text = stringResource(R.string.settings_ext_src_repository_link))
                        }
                    }
                }
            } else null,
            chevron = click != null,
            onClick = click,
        )
    }
}

/**
 * Full-loop External Sources management screen in Settings:
 * - Channel default policies (`PolicySummarySection` + `ChannelDefaultsDialog`)
 * - Connected work (`ConnectedWorkSection` with active/finished pagination)
 * - Direct binding creation (`BindingDialog`) and per-direction `DirectionDetailPage`
 */
/** Wires live role, direction tree, and session navigation from [SettingsServices] into [ExternalSourcesSettingsPage]. */
@Composable
internal fun ExternalSourcesSettingsEntry(
    services: SettingsServices,
    api: ExternalSourcesApi?,
    assistantId: String,
    onBack: () -> Unit,
    onOpenTodo: ((String) -> Unit)? = null,
    onNavigate: ((androidx.navigation3.runtime.NavKey) -> Unit)? = null,
) {
    val scope = rememberCoroutineScope()
    val managerGroup = persona.core.designsystem.LocalManagerGroup.current
    val currentHello by services.connection.currentHello.collectAsState()
    val canWrite = !((currentHello?.hello ?: services.connection.lastHello)?.readOnly == true)
    val assistantSnapshot = services.assistant?.assistant?.collectAsState()?.value
    val directionTree = assistantSnapshot?.takeIf { it.managerId == assistantId }?.directionTree
    val openSession: ((String, String, Boolean) -> Unit)? = onNavigate?.let { nav ->
        { machineId, sessionId, assistantSession ->
            val targetMachine = if (!managerGroup.isNullOrEmpty() && persona.core.contracts.GroupKeys.namespaceOf(machineId) == null) {
                persona.core.contracts.GroupKeys.machine(machineId, managerGroup)
            } else {
                machineId
            }
            nav(
                persona.core.navigation.ChatRoute(
                    machineId = targetMachine,
                    sessionId = sessionId,
                    kind = if (assistantSession) persona.core.navigation.ConversationKind.Assistant else persona.core.navigation.ConversationKind.Agent,
                ),
            )
        }
    }
    ExternalSourcesSettingsPage(
        api = api,
        onBack = onBack,
        onOpenTodo = onOpenTodo,
        onOpenSession = openSession,
        canWrite = canWrite,
        directionTree = directionTree,
        onDirectionChanged = { scope.launch { services.assistant?.refresh() } },
    )
}

@Composable
internal fun ExternalSourcesSettingsPage(
    api: ExternalSourcesApi?,
    onBack: () -> Unit,
    onOpenTodo: ((String) -> Unit)? = null,
    onOpenSession: ((machineId: String, sessionId: String, assistant: Boolean) -> Unit)? = null,
    canWrite: Boolean = true,
    directionTree: persona.core.contracts.DirectionTree? = null,
    onDirectionChanged: (() -> Unit)? = null,
) {
    if (api == null) {
        BackHandler(onBack = onBack)
        JListPage(title = stringResource(R.string.settings_ext_src_section), onBack = onBack) {
            item("ext-src-unavailable") {
                JEmptyState(
                    title = stringResource(R.string.settings_ext_src_section),
                    description = stringResource(R.string.settings_ext_src_unsupported),
                    icon = PersonaIcons.link,
                )
            }
        }
        return
    }

    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    var reloadKey by remember { mutableIntStateOf(0) }
    var selectedDirectionId by rememberSaveable { mutableStateOf<String?>(null) }
    var addingBinding by remember { mutableStateOf(false) }
    var directions by remember(api) { mutableStateOf<List<ExternalDirectionInfo>>(emptyList()) }

    LaunchedEffect(api, reloadKey) {
        directions = try {
            api.directions().filter { !it.ended }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            emptyList()
        }
    }

    val activeDirection = selectedDirectionId
    if (activeDirection != null) {
        DirectionDetailPage(
            api = api,
            directionId = activeDirection,
            onBack = { selectedDirectionId = null },
            onOpenTodo = onOpenTodo,
            onOpenSession = onOpenSession,
            onBindingsChanged = { reloadKey++ },
            onDirectionChanged = {
                reloadKey++
                onDirectionChanged?.invoke()
            },
            canWrite = canWrite,
            directionTree = directionTree,
        )
        return
    }

    val workState = rememberConnectedWorkState(api = api, reloadKey = reloadKey)
    val summaryBindings = remember(workState.rawSummary) {
        ExternalSourcesDraft.normalizeExternalBindingSummary(workState.rawSummary).bindings
    }
    val channelChoices = remember(summaryBindings, res) {
        ExternalSourcesDraft.channelChoices(
            provider = null,
            accounts = emptyList(),
            refs = summaryBindings.map { it.externalRef },
            labelFor = { ExternalSourcesText.externalRefLabel(res, it) },
        )
    }
    val policyEntries = remember(channelChoices) {
        channelChoices.map { PolicySummaryEntry(externalRef = it.ref, label = it.label) }
    }
    val policyState = rememberPolicySummaryState(api = api, entries = policyEntries, reloadKey = reloadKey)
    val untitled = stringResource(R.string.settings_ext_src_untitled)

    BackHandler(onBack = onBack)

    JListPage(
        title = stringResource(R.string.settings_ext_src_section),
        onBack = onBack,
        refreshing = workState.loading && workState.rawSummary != null,
        onRefresh = { reloadKey++ },
        actions = {
            if (!workState.unsupported) {
                JIconButton(
                    icon = PersonaIcons.add,
                    contentDescription = stringResource(R.string.settings_ext_src_add_binding),
                    onClick = { addingBinding = true },
                    modifier = Modifier.testTag("ext-src-add-binding-action"),
                )
            }
        },
        modifier = Modifier.testTag("ext-src-settings-page"),
    ) {
        if (workState.unsupported && policyState.unsupported) {
            item("ext-src-hub-unsupported") {
                JEmptyState(
                    title = stringResource(R.string.settings_ext_src_section),
                    description = stringResource(R.string.settings_ext_src_unsupported),
                    icon = PersonaIcons.link,
                )
            }
        } else {
            policySummaryItems(entries = policyEntries, state = policyState)
            connectedWorkItems(
                api = api,
                scope = scope,
                state = workState,
                onOpenDirection = { selectedDirectionId = it },
                onOpenTodo = onOpenTodo,
            )
            if (directions.isNotEmpty()) {
                item("ext-src-directions-header") {
                    JSectionHeader(stringResource(R.string.settings_ext_src_directions), count = directions.size)
                }
                itemsIndexed(directions, key = { _, d -> "ext-dir-${d.id}" }) { index, direction ->
                    JGroupItem(GroupPosition.of(index, directions.size)) {
                        JRow(
                            title = direction.displayTitle.ifBlank { untitled },
                            leadingIcon = PersonaIcons.goal,
                            onClick = { selectedDirectionId = direction.id },
                        )
                    }
                }
            }
        }
    }

    policyState.editing?.let { entry ->
        val orderedChoices = remember(entry, channelChoices) {
            val ordered = LinkedHashMap<String, ChannelChoice>()
            ordered[ExternalSourcesDraft.refKey(entry.externalRef)] = ChannelChoice(entry.externalRef, entry.label)
            channelChoices.forEach { c ->
                val k = ExternalSourcesDraft.refKey(c.ref)
                if (k !in ordered) ordered[k] = c
            }
            ordered.values.toList()
        }
        ChannelDefaultsDialog(
            api = api,
            fixedProvider = entry.fixedProvider,
            fixedChannel = entry.fixedChannel,
            channels = orderedChoices,
            onClose = { policyState.editing = null },
            onSaved = { savedRef, savedPolicy -> policyState.applySaved(savedRef, savedPolicy) },
        )
    }

    if (addingBinding) {
        BindingDialog(
            api = api,
            onClose = { addingBinding = false },
            onSaved = { reloadKey++ },
        )
    }
}

/**
 * Reusable provider-scoped External Sources state + overlays for connector/channel detail pages
 * (`HubConnectorPage`, `MailAccountsPage`, `LarkPage`, `ChannelPage`), aligned with `ExternalSourceSettings.tsx`.
 */
internal class EmbeddedExternalSourcesHost(
    val api: ExternalSourcesApi,
    val provider: String,
    val channel: String?,
    val entries: List<PolicySummaryEntry>,
    val choices: List<ChannelChoice>,
    val policyState: PolicySummaryState,
    val workState: ConnectedWorkState,
) {
    var directionId by mutableStateOf<String?>(null)
}

@Composable
internal fun rememberEmbeddedExternalSourcesHost(
    api: ExternalSourcesApi?,
    connectorId: String,
    channel: String? = null,
    accounts: List<Pair<String, String>> = emptyList(),
): EmbeddedExternalSourcesHost? {
    if (api == null) return null
    val res = LocalResources.current
    val provider = remember(connectorId) { ExternalSourcesDraft.externalProviderForConnector(connectorId) }
    val workState = rememberConnectedWorkState(api = api, provider = provider, channel = channel)
    val summaryBindings = remember(workState.rawSummary) {
        ExternalSourcesDraft.normalizeExternalBindingSummary(workState.rawSummary).bindings
    }
    val choices = remember(provider, accounts, summaryBindings, res) {
        ExternalSourcesDraft.channelChoices(
            provider = provider,
            accounts = accounts,
            refs = summaryBindings.map { it.externalRef },
            labelFor = { ExternalSourcesText.externalRefLabel(res, it) },
        )
    }
    val entries = remember(provider, channel, choices, res) {
        if (!channel.isNullOrBlank()) {
            val ref = ExternalSourcesDraft.channelInput(provider, channel)
            listOfNotNull(
                ref?.let {
                    PolicySummaryEntry(
                        externalRef = it,
                        label = ExternalSourcesText.externalRefLabel(res, it),
                        fixedProvider = provider,
                        fixedChannel = channel,
                    )
                },
            )
        } else if (choices.isNotEmpty()) {
            choices.map {
                PolicySummaryEntry(
                    externalRef = it.ref,
                    label = it.label,
                    fixedProvider = provider,
                )
            }
        } else {
            listOfNotNull(
                ExternalSourcesDraft.channelInput(provider, "")?.let {
                    PolicySummaryEntry(
                        externalRef = it,
                        label = ExternalSourcesText.providerLabel(res, provider),
                        fixedProvider = provider,
                    )
                },
            )
        }
    }
    val policyState = rememberPolicySummaryState(api = api, entries = entries)
    return remember(api, provider, channel, entries, choices, policyState, workState) {
        EmbeddedExternalSourcesHost(api, provider, channel, entries, choices, policyState, workState)
    }
}

internal fun LazyListScope.embeddedExternalSourcesItems(
    host: EmbeddedExternalSourcesHost?,
    scope: CoroutineScope,
    onOpenTodo: ((String) -> Unit)? = null,
) {
    if (host == null) return
    if (host.workState.unsupported && host.policyState.unsupported) return
    policySummaryItems(entries = host.entries, state = host.policyState)
    connectedWorkItems(
        api = host.api,
        scope = scope,
        state = host.workState,
        provider = host.provider,
        channel = host.channel,
        hideEmpty = true,
        onOpenDirection = { host.directionId = it },
        onOpenTodo = onOpenTodo,
    )
}

@Composable
internal fun EmbeddedExternalSourcesOverlays(
    host: EmbeddedExternalSourcesHost?,
    onOpenTodo: ((String) -> Unit)? = null,
    onOpenSession: ((machineId: String, sessionId: String, assistant: Boolean) -> Unit)? = null,
    canWrite: Boolean = true,
    directionTree: persona.core.contracts.DirectionTree? = null,
) {
    if (host == null) return
    host.policyState.editing?.let { entry ->
        val ordered = remember(entry, host.choices) {
            val map = LinkedHashMap<String, ChannelChoice>()
            map[ExternalSourcesDraft.refKey(entry.externalRef)] = ChannelChoice(entry.externalRef, entry.label)
            host.choices.forEach { c ->
                val k = ExternalSourcesDraft.refKey(c.ref)
                if (k !in map) map[k] = c
            }
            map.values.toList()
        }
        ChannelDefaultsDialog(
            api = host.api,
            fixedProvider = entry.fixedProvider,
            fixedChannel = entry.fixedChannel,
            channels = ordered,
            onClose = { host.policyState.editing = null },
            onSaved = { savedRef, savedPolicy -> host.policyState.applySaved(savedRef, savedPolicy) },
        )
    }
    host.directionId?.let { dirId ->
        persona.core.designsystem.JFullScreen(onDismiss = { host.directionId = null }) {
            DirectionDetailPage(
                api = host.api,
                directionId = dirId,
                onBack = { host.directionId = null },
                onOpenTodo = onOpenTodo,
                onOpenSession = onOpenSession,
                onBindingsChanged = { host.workState.reload() },
                onDirectionChanged = { host.workState.reload() },
                canWrite = canWrite,
                directionTree = directionTree,
            )
        }
    }
}
