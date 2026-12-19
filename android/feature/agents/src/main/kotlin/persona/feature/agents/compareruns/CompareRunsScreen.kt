package persona.feature.agents.compareruns

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import java.time.Clock
import java.time.Instant
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewScope
import persona.core.contracts.GitReviewTargetSpec
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.SessionFiles
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSpinner
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.operationFeedback
import persona.core.domain.compareruns.CompareChangesState
import persona.core.domain.compareruns.CompareGroup
import persona.core.domain.compareruns.CompareLaunch
import persona.core.domain.compareruns.CompareRun
import persona.core.domain.compareruns.CompareRunContext
import persona.core.domain.compareruns.CompareRunStatus
import persona.core.domain.compareruns.CompareRunnerState
import persona.core.domain.compareruns.compareChangesReady
import persona.core.domain.compareruns.runStatus
import persona.core.domain.sort.AgentPreferences
import persona.feature.agents.R
import persona.feature.agents.relativeTime
import persona.feature.agents.shortPath

private data class ReviewTarget(val run: CompareRun, val session: Session)

/**
 * Stateful Compare Runs screen (`web/src/views/CompareRuns.tsx`).
 * Observes live sessions, runner launches, and branch diffs (`git/review?scope=branch`) when supported.
 */
@Composable
fun CompareRunsScreen(
    groupId: String,
    store: CompareRunsStore,
    runner: CompareRunsRunner?,
    files: SessionFiles?,
    reviewsSupported: Boolean? = null,
    machines: List<Machine>,
    sessions: List<Session>,
    mutes: AgentPreferences,
    onBack: (() -> Unit)? = null,
    onOpenSession: (Session) -> Unit,
    onSelectGroup: (String) -> Unit,
    onGoAgents: () -> Unit,
    clock: Clock = Clock.systemUTC(),
) {
    val context = LocalContext.current
    val groups by store.groups.collectAsStateWithLifecycle()
    val loaded by store.loaded.collectAsStateWithLifecycle()
    val emptyLaunches = remember { emptyMap<String, CompareLaunch>() }
    val emptyRunnerStates = remember { emptyMap<String, CompareRunnerState>() }
    val launches by runner?.launches?.collectAsStateWithLifecycle() ?: remember { mutableStateOf(emptyLaunches) }
    val runnerStates by runner?.runnerStates?.collectAsStateWithLifecycle() ?: remember { mutableStateOf(emptyRunnerStates) }

    val group = remember(groups, groupId) { groups.firstOrNull { it.id == groupId } }
    val runnerState = remember(runnerStates, groupId) { runnerStates[groupId] ?: CompareRunnerState() }
    val runContext = remember(sessions, launches, runnerState) {
        CompareRunContext(
            sessions = sessions,
            launches = launches,
            active = runnerState.active,
            holds = runnerState.holds,
        )
    }
    val statuses = remember(group, runContext) {
        group?.runs?.associate { run -> run.n to runStatus(run, group, runContext) }.orEmpty()
    }
    val canReview = remember(group, files, reviewsSupported) {
        group != null && files != null && (reviewsSupported ?: files.reviewsChanges(group.machineId))
    }

    var refreshNonce by remember(groupId) { mutableIntStateOf(0) }
    val changesByRun = remember(groupId) { mutableStateMapOf<Int, CompareChangesState>() }

    // Fetch branch-scope git/review per started run on appear, session state/update changes, and explicit refresh.
    if (group != null && canReview && files != null) {
        group.runs.forEach { run ->
            val started = statuses[run.n] as? CompareRunStatus.Started
            val session = started?.session
            val cwd = run.path?.takeIf(String::isNotBlank)
                ?: session?.worktree?.takeIf(String::isNotBlank)
                ?: session?.cwd?.takeIf(String::isNotBlank)
            val triggerKey = session?.let { "${it.sessionId}|${it.status}|${it.state}|${it.updatedAt.orEmpty()}" }
            LaunchedEffect(group.id, run.n, cwd, triggerKey, refreshNonce) {
                if (session == null || cwd == null) return@LaunchedEffect
                if (changesByRun[run.n] !is CompareChangesState.Ready) {
                    changesByRun[run.n] = CompareChangesState.Loading
                }
                val result = try {
                    val review = files.review(
                        machineId = group.machineId,
                        cwd = cwd,
                        target = GitReviewTargetSpec(scope = GitReviewScope.BRANCH, session = session.sessionId),
                    )
                    compareChangesReady(review)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    CompareChangesState.Error(operationFeedback(e).text.resolve(context))
                }
                changesByRun[run.n] = result
            }
        }
    }

    var now by remember { mutableStateOf(Instant.now(clock)) }
    LaunchedEffect(clock) {
        while (true) {
            delay(60_000L)
            now = Instant.now(clock)
        }
    }

    var reviewTarget by remember(groupId) { mutableStateOf<ReviewTarget?>(null) }
    var uncertainRun by remember(groupId) { mutableStateOf<CompareRun?>(null) }
    var historyOpen by remember(groupId) { mutableStateOf(false) }

    CompareRunsContent(
        group = group,
        allGroups = groups,
        loaded = loaded,
        statuses = statuses,
        changesByRun = changesByRun,
        machines = machines,
        mutes = mutes,
        reviewsSupported = canReview,
        now = now,
        onBack = onBack,
        onRefresh = { refreshNonce += 1 },
        onOpenHistory = { historyOpen = true },
        onOpenSession = onOpenSession,
        onOpenUncertain = { uncertainRun = it },
        onReview = { run, session, _ -> reviewTarget = ReviewTarget(run, session) },
        onRetry = { run -> runner?.retryRun(groupId, run.n, sessions) },
        onGoAgents = onGoAgents,
    )

    reviewTarget?.let { target ->
        val currentChanges = changesByRun[target.run.n] ?: CompareChangesState.Loading
        CompareRunsReviewSheet(
            run = target.run,
            session = target.session,
            changes = currentChanges,
            onRefresh = { refreshNonce += 1 },
            onOpenSession = onOpenSession,
            onDismiss = { reviewTarget = null },
        )
    }

    uncertainRun?.let { targetRun ->
        CompareUncertainLaunchSheet(
            run = targetRun,
            onCheckReceipt = {
                runner?.checkLaunchReceipt(groupId, targetRun.n) ?: CompareReceiptCheck.StillUnknown
            },
            onConfirmed = { session ->
                uncertainRun = null
                onOpenSession(session)
            },
            onGoAgents = {
                uncertainRun = null
                onGoAgents()
            },
            onDismiss = { uncertainRun = null },
        )
    }

    if (historyOpen) {
        CompareHistorySheet(
            groups = groups,
            selectedId = groupId,
            machines = machines,
            now = now,
            onSelect = { id ->
                historyOpen = false
                if (id != groupId) onSelectGroup(id)
            },
            onDismiss = { historyOpen = false },
        )
    }
}

/** Pure view of Compare Runs for direct rendering and Compose UI tests. */
@Composable
internal fun CompareRunsContent(
    group: CompareGroup?,
    allGroups: List<CompareGroup>,
    loaded: Boolean,
    statuses: Map<Int, CompareRunStatus>,
    changesByRun: Map<Int, CompareChangesState>,
    machines: List<Machine>,
    mutes: AgentPreferences,
    reviewsSupported: Boolean,
    now: Instant,
    onBack: (() -> Unit)?,
    onRefresh: () -> Unit,
    onOpenHistory: () -> Unit,
    onOpenSession: (Session) -> Unit,
    onOpenUncertain: (CompareRun) -> Unit,
    onReview: (CompareRun, Session, GitReview?) -> Unit,
    onRetry: (CompareRun) -> Unit,
    onGoAgents: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val machine = remember(group, machines) { group?.let { g -> machines.firstOrNull { it.id == g.machineId } } }
    val computerName = machine?.displayName?.takeIf(String::isNotBlank) ?: group?.machineId.orEmpty()
    val hasStartedRuns = remember(statuses) { statuses.values.any { it is CompareRunStatus.Started } }
    val isReadingChanges = remember(changesByRun) { changesByRun.values.any { it is CompareChangesState.Loading } }
    val subtitle = group?.let { g ->
        pluralStringResource(R.plurals.agents_compare_summary, g.runs.size, g.runs.size, computerName)
    }

    JListPage(
        title = stringResource(R.string.agents_compare_title),
        subtitle = subtitle,
        onBack = onBack,
        actions = {
            if (allGroups.size > 1) {
                JIconButton(
                    icon = PersonaIcons.recent,
                    contentDescription = stringResource(R.string.agents_compare_history),
                    onClick = onOpenHistory,
                    modifier = Modifier.testTag("compareRuns.history"),
                )
            }
            if (group != null && reviewsSupported && hasStartedRuns) {
                JIconButton(
                    icon = PersonaIcons.retry,
                    contentDescription = stringResource(R.string.agents_compare_refresh),
                    onClick = onRefresh,
                    enabled = !isReadingChanges,
                    modifier = Modifier.testTag("compareRuns.refresh"),
                )
            }
        },
        modifier = Modifier.testTag("compareRuns.screen"),
    ) {
        if (group == null) {
            item("empty") {
                if (!loaded) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(Tokens.Space.l),
                        horizontalArrangement = Arrangement.Center,
                    ) {
                        JSpinner()
                    }
                } else {
                    JEmptyState(
                        title = stringResource(R.string.agents_compare_not_found_title),
                        description = stringResource(R.string.agents_compare_not_found_body),
                        icon = PersonaIcons.pullRequest,
                        action = {
                            JButton(
                                text = stringResource(R.string.agents_compare_go_agents),
                                onClick = onGoAgents,
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Medium,
                                modifier = Modifier.testTag("compareRuns.goAgents"),
                            )
                        },
                        modifier = Modifier.testTag("compareRuns.empty"),
                    )
                }
            }
            return@JListPage
        }

        item("header") {
            Column(
                modifier = Modifier.fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = shortPath(group.cwd, machine?.home),
                    style = type.codeSmall,
                    color = palette.ink2,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = stringResource(R.string.agents_compare_description),
                    style = type.caption,
                    color = palette.ink2,
                )
            }
        }

        item("grid") {
            BoxWithConstraints(modifier = Modifier.fillMaxWidth()) {
                val twoColumns = maxWidth >= Tokens.Android.Size.assistantSplitMin
                if (twoColumns) {
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                        group.runs.chunked(2).forEach { pair ->
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                            ) {
                                pair.forEach { run ->
                                    CompareRunCard(
                                        run = run,
                                        status = statuses[run.n] ?: CompareRunStatus.Waiting,
                                        changes = changesByRun[run.n],
                                        mutes = mutes,
                                        reviewsSupported = reviewsSupported,
                                        now = now,
                                        onOpenSession = onOpenSession,
                                        onOpenUncertain = onOpenUncertain,
                                        onReview = onReview,
                                        onRetry = onRetry,
                                        modifier = Modifier.weight(1f),
                                    )
                                }
                                if (pair.size == 1) Spacer(Modifier.weight(1f))
                            }
                        }
                    }
                } else {
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                        group.runs.forEach { run ->
                            CompareRunCard(
                                run = run,
                                status = statuses[run.n] ?: CompareRunStatus.Waiting,
                                changes = changesByRun[run.n],
                                mutes = mutes,
                                reviewsSupported = reviewsSupported,
                                now = now,
                                onOpenSession = onOpenSession,
                                onOpenUncertain = onOpenUncertain,
                                onReview = onReview,
                                onRetry = onRetry,
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun CompareUncertainLaunchSheet(
    run: CompareRun,
    onCheckReceipt: suspend () -> CompareReceiptCheck,
    onConfirmed: (Session) -> Unit,
    onGoAgents: () -> Unit,
    onDismiss: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    var checking by remember(run.n) { mutableStateOf(false) }
    var feedback by remember(run.n) { mutableStateOf<String?>(null) }
    val pendingText = stringResource(R.string.agents_compare_uncertain_still_pending)
    val unknownText = stringResource(R.string.agents_compare_uncertain_still_unknown)

    JSheet(onDismiss = onDismiss, title = stringResource(R.string.agents_compare_uncertain_title)) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)
                .testTag("compareRuns.uncertainSheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Text(
                text = stringResource(R.string.agents_compare_uncertain_body, run.n),
                style = PersonaTheme.type.body,
                color = PersonaTheme.palette.ink,
            )
            feedback?.let { message ->
                JNotice(text = message, status = Status.Waiting, icon = PersonaIcons.error)
            }
            JButton(
                text = stringResource(
                    if (checking) R.string.agents_compare_uncertain_checking
                    else R.string.agents_compare_uncertain_check,
                ),
                onClick = {
                    if (checking) return@JButton
                    checking = true
                    feedback = null
                    scope.launch {
                        try {
                            when (val result = onCheckReceipt()) {
                                is CompareReceiptCheck.Confirmed -> onConfirmed(result.session)
                                is CompareReceiptCheck.Rejected -> onDismiss()
                                CompareReceiptCheck.StillPending -> feedback = pendingText
                                CompareReceiptCheck.StillUnknown -> feedback = unknownText
                            }
                        } finally {
                            checking = false
                        }
                    }
                },
                loading = checking,
                enabled = !checking,
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("compareRuns.uncertainSheet.check"),
            )
            JButton(
                text = stringResource(R.string.agents_compare_go_agents),
                onClick = onGoAgents,
                kind = JButtonKind.Secondary,
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("compareRuns.uncertainSheet.goAgents"),
            )
            JButton(
                text = stringResource(R.string.agents_compare_uncertain_dismiss),
                onClick = onDismiss,
                kind = JButtonKind.Quiet,
                modifier = Modifier.fillMaxWidth(),
            )
        }
    }
}

@Composable
private fun CompareHistorySheet(
    groups: List<CompareGroup>,
    selectedId: String,
    machines: List<Machine>,
    now: Instant,
    onSelect: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val resources = LocalContext.current.resources

    JSheet(onDismiss = onDismiss, title = stringResource(R.string.agents_compare_history)) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)
                .testTag("compareRuns.historySheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            groups.forEach { item ->
                val machine = machines.firstOrNull { it.id == item.machineId }
                val computer = machine?.displayName?.takeIf(String::isNotBlank) ?: item.machineId
                val selected = item.id == selectedId
                val age = relativeTime(resources, Instant.ofEpochMilli(item.at), now)
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = Tokens.MinTouch.android)
                        .clip(PersonaTheme.shapes.controlShape)
                        .background(if (selected) palette.accentSoft else palette.surface)
                        .border(
                            Tokens.Size.hairline,
                            if (selected) palette.accent else palette.line,
                            PersonaTheme.shapes.controlShape,
                        )
                        .clickable(role = Role.Button, onClick = { onSelect(item.id) })
                        .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                        .testTag("compareRuns.historySheet.item.${item.id}"),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JIcon(
                        icon = PersonaIcons.pullRequest,
                        contentDescription = null,
                        tint = if (selected) palette.accent else palette.ink2,
                        modifier = Modifier.size(Tokens.Size.markS),
                    )
                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        Text(
                            text = shortPath(item.cwd, machine?.home),
                            style = type.codeSmall,
                            color = palette.ink,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = pluralStringResource(
                                R.plurals.agents_compare_history_item,
                                item.runs.size,
                                item.runs.size,
                                computer,
                            ),
                            style = type.caption,
                            color = palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    if (age.isNotEmpty()) {
                        Text(text = age, style = type.micro, color = palette.ink3, maxLines = 1)
                    }
                    if (selected) {
                        JIcon(
                            icon = PersonaIcons.done,
                            contentDescription = null,
                            tint = palette.accent,
                            modifier = Modifier.size(Tokens.Size.markS),
                        )
                    }
                }
            }
        }
    }
}
