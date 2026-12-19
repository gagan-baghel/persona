package persona.feature.assistant.watches

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import persona.core.contracts.AssistantWatchesEvent
import persona.core.contracts.ExternalWatch
import persona.core.contracts.ExternalWatchStatus
import persona.core.contracts.Hello
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.SocketHello
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JAvatar
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JDialog
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSwitch
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentAssistant
import persona.core.designsystem.failureReasonText
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.stableAlpha
import persona.core.designsystem.text
import persona.feature.assistant.LocalAssistantHost
import persona.feature.assistant.R
import persona.feature.assistant.proactive.ProactiveText
import persona.feature.assistant.proactive.SectionNote
import persona.feature.assistant.proactive.rememberProactiveText
import java.time.Instant
import java.time.ZoneId

private const val NOTICE_DISMISS_MILLIS = 4_000L
private const val CLOCK_TICK_MILLIS = 30_000L

/**
 * Watching for you (#22694, #21594): plain-language screen to view, pause, resume, and delete
 * external watches kept by the shown assistant.
 *
 * Scopes all reads and mutations to the shown assistant (`X-Persona-Manager` via `forManager`),
 * resets cleanly when the active assistant switches, and reloads on matching `assistant_watches`
 * WebSocket pushes and unresumed reconnects.
 */
@Composable
fun AssistantWatchesScreen(
    onBack: () -> Unit,
    modifier: Modifier = Modifier,
    management: AssistantManagement? = LocalAssistantHost.current?.management,
    owner: String? = null,
    connection: HubConnection? = LocalAssistantHost.current?.connection,
    hello: StateFlow<SocketHello?>? = LocalAssistantHost.current?.hello,
    now: Instant? = null,
    zone: ZoneId = ZoneId.systemDefault(),
) {
    if (management == null) {
        JListPage(
            title = stringResource(R.string.assistant_watches_title),
            onBack = onBack,
            modifier = modifier.testTag("watches-page"),
        ) {
            item("unconnected") {
                JEmptyState(
                    title = stringResource(R.string.assistant_watches_unconnected_title),
                    description = stringResource(R.string.assistant_watches_unconnected_body),
                    modifier = Modifier.testTag("watches-unconnected"),
                    icon = PersonaIcons.view,
                )
            }
        }
        return
    }
    val current = currentAssistant()
    val resolvedOwner = owner?.takeIf(String::isNotBlank) ?: current.id
    val defaultManager = LocalManagerRoster.current?.defaultManagerId
        ?: current.choice.defaultId.ifBlank { ManagerRoster.ASSISTANT_MANAGER }

    key(management, resolvedOwner) {
        val pinned = remember(management, resolvedOwner) { management.forManager(resolvedOwner) }
        val model = remember(pinned, resolvedOwner, defaultManager) {
            AssistantWatchesModel(pinned.watchesApi(), resolvedOwner, defaultManager)
        }
        AssistantWatchesContent(
            model = model,
            connection = connection,
            hello = hello,
            onBack = onBack,
            modifier = modifier,
            fixedNow = now,
            zone = zone,
        )
    }
}

@Composable
internal fun AssistantWatchesContent(
    model: AssistantWatchesModel,
    onBack: () -> Unit,
    modifier: Modifier = Modifier,
    connection: HubConnection? = null,
    hello: StateFlow<SocketHello?>? = null,
    fixedNow: Instant? = null,
    zone: ZoneId = ZoneId.systemDefault(),
    initialConfirmDelete: ExternalWatch? = null,
) {
    val state by model.state.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()
    val resources = LocalResources.current
    val say = rememberProactiveText()
    val feedback = LocalAppFeedback.current
    var confirmingDelete by remember(model) { mutableStateOf(initialConfirmDelete) }
    var menuWatch by remember(model) { mutableStateOf<ExternalWatch?>(null) }

    val tickingNow by produceState(fixedNow ?: Instant.now(), fixedNow) {
        if (fixedNow != null) {
            value = fixedNow
        } else {
            while (true) {
                delay(CLOCK_TICK_MILLIS)
                value = Instant.now()
            }
        }
    }
    val effectiveNow = fixedNow ?: tickingNow

    LaunchedEffect(model) { model.load() }

    LaunchedEffect(model, connection) {
        connection?.events?.collect { event ->
            when (event) {
                is AssistantWatchesEvent -> model.onWatchesEvent(event.manager)
                is Hello -> if (event.resumed != true) model.load()
                else -> Unit
            }
        }
    }

    LaunchedEffect(model, hello) {
        var seenGeneration: Long? = null
        hello?.collect { currentHello ->
            val generation = currentHello?.generation ?: return@collect
            val previous = seenGeneration
            seenGeneration = generation
            if (previous != null && generation != previous && currentHello.hello.resumed != true) {
                model.load()
            }
        }
    }

    val noticeText = state.notice?.let { notice -> resolveWatchNotice(notice) }
    LaunchedEffect(state.notice, noticeText, feedback) {
        val notice = state.notice ?: return@LaunchedEffect
        val text = noticeText ?: return@LaunchedEffect
        if (feedback != null) {
            val style = if (notice.isError) FeedbackStyle.Error else FeedbackStyle.Info
            if (feedback.notice(text, style)) {
                model.dismissNotice()
                return@LaunchedEffect
            }
        }
        if (!notice.isError) {
            delay(NOTICE_DISMISS_MILLIS)
            model.dismissNotice()
        }
    }

    val watches = state.watches
    val countsLine = remember(state.counts, resources) {
        AssistantWatchesText.countsLine(state.counts, resources)
    }

    JListPage(
        title = stringResource(R.string.assistant_watches_title),
        onBack = onBack,
        modifier = modifier.fillMaxSize().testTag("watches-page"),
        refreshing = state.loading && watches != null,
        onRefresh = if (watches != null) ({ scope.launch { model.load() } }) else null,
    ) {
        if (feedback == null && state.notice != null && noticeText != null) {
            val notice = requireNotNull(state.notice)
            item("notice") {
                JNotice(
                    text = noticeText,
                    modifier = Modifier.testTag("watches-notice"),
                    status = if (notice.isError) Status.NeedsYou else Status.Unknown,
                    icon = if (notice.isError) PersonaIcons.error else PersonaIcons.info,
                    actionLabel = if (notice is WatchNotice.RefreshFailed) {
                        stringResource(R.string.assistant_watches_retry)
                    } else null,
                    onAction = if (notice is WatchNotice.RefreshFailed) {
                        { scope.launch { model.load() } }
                    } else null,
                )
            }
        }

        when {
            watches != null && watches.isEmpty() -> item("empty") {
                JEmptyState(
                    title = stringResource(R.string.assistant_watches_empty_title),
                    description = stringResource(R.string.assistant_watches_empty_body),
                    modifier = Modifier.testTag("watches-empty"),
                    icon = PersonaIcons.view,
                )
            }

            watches != null -> {
                if (countsLine != null) {
                    item("counts") {
                        JSectionHeader(countsLine, modifier = Modifier.testTag("watches-counts"))
                    }
                }
                itemsIndexed(watches, key = { _, watch -> "watch-${watch.id}" }) { index, watch ->
                    WatchRow(
                        watch = watch,
                        busy = watch.id in state.busyIds,
                        position = GroupPosition.of(index, watches.size),
                        say = say,
                        now = effectiveNow,
                        zone = zone,
                        onToggle = { on -> scope.launch { model.setWatching(watch, on) } },
                        onDelete = { confirmingDelete = watch },
                        onLongClick = { menuWatch = watch },
                    )
                }
                item("footer") {
                    SectionNote(stringResource(R.string.assistant_watches_footer))
                }
            }

            state.failure != null -> when (val failure = requireNotNull(state.failure)) {
                WatchFailure.Forbidden -> item("forbidden") {
                    JEmptyState(
                        title = stringResource(R.string.assistant_watches_forbidden_title),
                        description = stringResource(R.string.assistant_watches_forbidden_body),
                        modifier = Modifier.testTag("watches-forbidden"),
                        icon = PersonaIcons.locked,
                    )
                }

                WatchFailure.Unsupported -> item("unsupported") {
                    JEmptyState(
                        title = stringResource(R.string.assistant_watches_unsupported_title),
                        description = stringResource(R.string.assistant_watches_unsupported_body),
                        modifier = Modifier.testTag("watches-unsupported"),
                        icon = PersonaIcons.view,
                    )
                }

                is WatchFailure.Unavailable -> item("error") {
                    JEmptyState(
                        title = stringResource(R.string.assistant_watches_load_failed_title),
                        description = failureReasonText(failure.error).text(),
                        modifier = Modifier.testTag("watches-error"),
                        icon = PersonaIcons.error,
                        action = {
                            JButton(
                                text = stringResource(R.string.assistant_watches_retry),
                                onClick = { scope.launch { model.load() } },
                                kind = JButtonKind.Secondary,
                            )
                        },
                    )
                }
            }

            else -> item("loading") {
                JLoading(text = stringResource(R.string.assistant_watches_loading))
            }
        }
    }

    menuWatch?.let { watch ->
        val busy = watch.id in state.busyIds
        JActionSheet(
            actions = listOf(
                JAction(
                    label = AssistantWatchesText.switchActionLabel(watch, resources),
                    icon = if (watch.isActive) PersonaIcons.pause else PersonaIcons.run,
                    enabled = !busy,
                ) { scope.launch { model.setWatching(watch, !watch.isActive) } },
                JAction(
                    label = stringResource(R.string.assistant_watches_delete_ellipsis),
                    icon = PersonaIcons.delete,
                    destructive = true,
                    enabled = !busy,
                ) { confirmingDelete = watch },
            ),
            onDismiss = { menuWatch = null },
            title = watch.title,
            note = AssistantWatchesText.matchSummary(watch, resources),
        )
    }

    confirmingDelete?.let { watch ->
        JDialog(
            onDismiss = { confirmingDelete = null },
            title = stringResource(R.string.assistant_watches_delete_title),
            text = stringResource(R.string.assistant_watches_delete_body, watch.title),
            destructive = true,
            confirm = stringResource(R.string.assistant_watches_delete_confirm) to {
                confirmingDelete = null
                scope.launch { model.delete(watch) }
            },
            dismiss = stringResource(R.string.assistant_watches_cancel) to {
                confirmingDelete = null
            },
        )
    }
}

@Composable
private fun resolveWatchNotice(notice: WatchNotice): String = when (notice) {
    is WatchNotice.Paused -> stringResource(R.string.assistant_watches_paused_toast, notice.title)
    is WatchNotice.Resumed -> stringResource(R.string.assistant_watches_resumed_toast, notice.title)
    is WatchNotice.Deleted -> stringResource(R.string.assistant_watches_deleted_toast, notice.title)
    WatchNotice.AlreadyCompleted -> stringResource(R.string.assistant_watches_already_completed)
    is WatchNotice.DeleteFailed -> stringResource(R.string.assistant_watches_delete_failed, notice.title)
    is WatchNotice.ActionFailed -> failureReasonText(notice.error).text()
    is WatchNotice.RefreshFailed -> stringResource(
        R.string.assistant_watches_refresh_failed,
        failureReasonText(notice.error).text(),
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun WatchRow(
    watch: ExternalWatch,
    busy: Boolean,
    position: GroupPosition,
    say: ProactiveText,
    now: Instant,
    zone: ZoneId,
    onToggle: (Boolean) -> Unit,
    onDelete: () -> Unit,
    onLongClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val matchLine = AssistantWatchesText.matchSummary(watch, resources)
    val actionAndLifecycle = "${AssistantWatchesText.onMatchLabel(watch, resources)} · ${AssistantWatchesText.lifecycleLabel(watch, resources)}"
    val statusText = AssistantWatchesText.statusLabel(watch, resources)
    val lastMatched = AssistantWatchesText.lastMatchedLine(watch, say, now, zone, resources)
    val switchDesc = AssistantWatchesText.switchContentDescription(watch, resources)
    val statusTone = when (watch.status) {
        ExternalWatchStatus.Active -> Status.Unread
        ExternalWatchStatus.Completed -> Status.NeedsYou
        ExternalWatchStatus.Paused, is ExternalWatchStatus.Other -> null
    }
    val rowAlpha = if (watch.isActive) 1f else 0.75f

    JGroupItem(position) {
        JRow(
            modifier = Modifier.testTag("watch-row-${watch.id}"),
            trailing = {
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JSwitch(
                        checked = watch.isActive,
                        onCheckedChange = onToggle,
                        enabled = !busy,
                        modifier = Modifier
                            .testTag("watch-switch-${watch.id}")
                            .semantics { contentDescription = switchDesc },
                    )
                    JIconButton(
                        icon = PersonaIcons.delete,
                        contentDescription = stringResource(R.string.assistant_watches_delete_label, watch.title),
                        onClick = onDelete,
                        enabled = !busy,
                        modifier = Modifier.testTag("watch-delete-${watch.id}"),
                    )
                }
            },
            onLongClick = onLongClick,
            chevron = false,
        ) {
            Box(Modifier.align(Alignment.Top).stableAlpha(if (watch.isActive) 1f else 0.55f)) {
                JAvatar(watch.title, icon = AssistantWatchesText.sourceIcon(watch.source))
            }
            Spacer(Modifier.width(Tokens.Space.m))
            Column(
                Modifier.weight(1f).stableAlpha(rowAlpha),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                Text(
                    text = watch.title,
                    style = PersonaTheme.type.body,
                    color = palette.ink,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    JTag(
                        text = statusText,
                        modifier = Modifier.testTag("watch-status-${watch.id}"),
                        status = statusTone,
                    )
                    watch.spaceLabel?.let { space ->
                        JTag(
                            text = space,
                            modifier = Modifier.testTag("watch-space-${watch.id}"),
                        )
                    }
                }
                Text(
                    text = matchLine,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
                Text(
                    text = actionAndLifecycle,
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
                watch.instruction?.let { instruction ->
                    Text(
                        text = instruction,
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                    )
                }
                Text(
                    text = lastMatched,
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }
        }
    }
}
